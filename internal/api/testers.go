package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/mail"
	"github.com/shipbeta/shipbeta/internal/store"
)

type Tester struct {
	ID            uuid.UUID  `json:"id"`
	Email         string     `json:"email"`
	Name          string     `json:"name,omitempty"`
	Unsubscribed  bool       `json:"unsubscribed" doc:"They turned off emails about new builds"`
	LastInstall   string     `json:"lastInstall,omitempty" doc:"The app and version they installed last"`
	LastInstallAt *time.Time `json:"lastInstallAt,omitempty"`
}

type Group struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Testers []Tester  `json:"testers"`
}

type groupOutput struct{ Body Group }

func (a *API) testerRoutes(h huma.API) {
	register(h, op{"list-groups", http.MethodGet, "/groups", "List tester groups with their testers", auth.Developer, 0}, a.listGroups)
	register(h, op{"create-group", http.MethodPost, "/groups", "Create a tester group", auth.Developer, http.StatusCreated}, a.createGroup)
	register(h, op{"rename-group", http.MethodPut, "/groups/{id}", "Rename a tester group", auth.Developer, 0}, a.renameGroup)
	register(h, op{"delete-group", http.MethodDelete, "/groups/{id}", "Delete a tester group and its links", auth.Developer, 0}, a.deleteGroup)
	register(h, op{"add-testers", http.MethodPost, "/groups/{id}/testers", "Add testers to a group", auth.Developer, 0}, a.addTesters)
	register(h, op{"remove-tester", http.MethodDelete, "/groups/{id}/testers/{testerId}", "Remove a tester from a group", auth.Developer, 0}, a.removeTester)
}

func (a *API) listGroups(ctx context.Context, _ *struct{}) (*struct{ Body []Group }, error) {
	org := callerFrom(ctx).OrgID
	groups, err := a.Store.ListGroups(ctx, org)
	if err != nil {
		return nil, a.fail("listing groups", err)
	}
	rows, err := a.Store.ListGroupTesters(ctx, org)
	if err != nil {
		return nil, a.fail("listing testers", err)
	}
	out := &struct{ Body []Group }{make([]Group, len(groups))}
	index := make(map[uuid.UUID]int, len(groups))
	for i, g := range groups {
		out.Body[i] = Group{ID: g.ID, Name: g.Name, Testers: []Tester{}}
		index[g.ID] = i
	}
	for _, r := range rows {
		i, ok := index[r.GroupID]
		if !ok {
			continue // created between the two queries
		}
		g := &out.Body[i]
		t := Tester{ID: r.Tester.ID, Email: r.Tester.Email, Name: r.Tester.Name, Unsubscribed: r.Unsubscribed}
		if r.LastInstall != "" {
			t.LastInstall, t.LastInstallAt = r.LastInstall, &r.LastInstallAt
		}
		g.Testers = append(g.Testers, t)
	}
	return out, nil
}

type groupNameBody struct {
	Name string `json:"name" minLength:"1" maxLength:"100"`
}

func (b groupNameBody) clean() (string, error) {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		return "", huma.Error422UnprocessableEntity("Enter a name.")
	}
	return name, nil
}

var errGroupExists = huma.Error409Conflict("There's already a group with this name.")

func (a *API) createGroup(ctx context.Context, in *struct{ Body groupNameBody }) (*groupOutput, error) {
	name, err := in.Body.clean()
	if err != nil {
		return nil, err
	}
	g, err := a.Store.CreateGroup(ctx, store.CreateGroupParams{ID: store.NewID(), OrgID: callerFrom(ctx).OrgID, Name: name})
	if isDuplicate(err) {
		return nil, errGroupExists
	} else if err != nil {
		return nil, a.fail("creating group", err)
	}
	return &groupOutput{Group{ID: g.ID, Name: g.Name, Testers: []Tester{}}}, nil
}

type renameGroupInput struct {
	ID   uuid.UUID `path:"id"`
	Body groupNameBody
}

func (a *API) renameGroup(ctx context.Context, in *renameGroupInput) (*struct{}, error) {
	name, err := in.Body.clean()
	if err != nil {
		return nil, err
	}
	n, err := a.Store.RenameGroup(ctx, store.RenameGroupParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID, Name: name})
	if isDuplicate(err) {
		return nil, errGroupExists
	}
	return nil, a.changed("renaming group", n, err)
}

// changed reports "not found" when a change matched nothing.
func (a *API) changed(doing string, n int64, err error) error {
	if err == nil && n == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return a.fail(doing, err)
	}
	return nil
}

func (a *API) deleteGroup(ctx context.Context, in *idInput) (*struct{}, error) {
	org := callerFrom(ctx).OrgID
	var n int64
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) (err error) {
		if err := q.LockOrganization(ctx, org); err != nil { // see addTesters
			return err
		}
		if n, err = q.DeleteGroup(ctx, store.DeleteGroupParams{OrgID: org, ID: in.ID}); err != nil {
			return err
		}
		return q.DeleteUngroupedTesters(ctx, org)
	})
	return nil, a.changed("deleting group", n, err)
}

type addTestersInput struct {
	ID   uuid.UUID `path:"id"`
	Body struct {
		Emails []string `json:"emails" minItems:"1" maxItems:"500" doc:"Addresses, or \"Name <user@example.com>\""`
	}
}

type addTestersOutput struct {
	Body struct {
		Added int `json:"added"`
	}
}

func (a *API) addTesters(ctx context.Context, in *addTestersInput) (*addTestersOutput, error) {
	org := callerFrom(ctx).OrgID
	type person struct{ name, email string }
	people := make([]person, 0, len(in.Body.Emails))
	for _, s := range in.Body.Emails {
		name, email, err := mail.ParseAddress(s)
		if err != nil { // add everyone or no one, so nobody is left out unnoticed
			return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("%.100q isn't an email address. Nobody was added.", s))
		}
		if rs := []rune(name); len(rs) > 100 {
			name = string(rs[:100])
		}
		people = append(people, person{name, email})
	}
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		// Removing someone from their last group deletes them. The lock keeps that
		// from happening while they are being added to another group.
		if err := q.LockOrganization(ctx, org); err != nil {
			return err
		}
		if _, err := q.GetGroup(ctx, store.GetGroupParams{OrgID: org, ID: in.ID}); err != nil {
			return err
		}
		for _, p := range people {
			t, err := q.UpsertTester(ctx, store.UpsertTesterParams{ID: store.NewID(), OrgID: org, Email: p.email, Name: p.name})
			if err != nil {
				return err
			}
			if err := q.AddToGroup(ctx, store.AddToGroupParams{OrgID: org, GroupID: in.ID, TesterID: t.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, a.fail("adding testers", err)
	}
	out := &addTestersOutput{}
	out.Body.Added = len(people)
	return out, nil
}

type removeTesterInput struct {
	ID       uuid.UUID `path:"id"`
	TesterID uuid.UUID `path:"testerId"`
}

func (a *API) removeTester(ctx context.Context, in *removeTesterInput) (*struct{}, error) {
	org := callerFrom(ctx).OrgID
	var n int64
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) (err error) {
		if err := q.LockOrganization(ctx, org); err != nil { // see addTesters
			return err
		}
		if n, err = q.RemoveFromGroup(ctx, store.RemoveFromGroupParams{OrgID: org, GroupID: in.ID, TesterID: in.TesterID}); err != nil {
			return err
		}
		return q.DeleteUngroupedTesters(ctx, org)
	})
	return nil, a.changed("removing tester", n, err)
}
