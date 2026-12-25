package api

import (
	"context"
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

const inviteTTL = 7 * 24 * time.Hour

type Member struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Role       string    `json:"role" enum:"owner,admin,developer,viewer"`
	JoinedAt   time.Time `json:"joinedAt"`
	TokenCount int64     `json:"tokenCount" doc:"API tokens this person created"`
}

type Invite struct {
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	Role      string    `json:"role" enum:"admin,developer,viewer"`
	URL       string    `json:"url,omitempty" doc:"Shown only once, when the invite is created"`
	Emailed   bool      `json:"emailed,omitempty" doc:"Shown when the invite is created: whether the link was sent by email"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func toInvite(i store.Invite) Invite {
	return Invite{ID: i.ID, Label: i.Label, Role: i.Role, ExpiresAt: i.ExpiresAt}
}

func (a *API) teamRoutes(h huma.API) {
	register(h, op{"update-organization", http.MethodPut, "/organization", "Change the organization's name and its note for testers", auth.Admin, 0}, a.renameOrganization)
	register(h, op{"list-members", http.MethodGet, "/members", "List members", auth.Viewer, 0}, a.listMembers)
	register(h, op{"change-role", http.MethodPut, "/members/{id}", "Change a member's role", auth.Admin, 0}, a.changeRole)
	register(h, op{"remove-member", http.MethodDelete, "/members/{id}", "Remove a member", auth.Admin, 0}, a.removeMember)
	register(h, op{"leave", http.MethodDelete, "/me/membership", "Leave the organization", auth.Viewer, 0}, a.leave)
	register(h, op{"list-invites", http.MethodGet, "/invites", "List open invites", auth.Admin, 0}, a.listInvites)
	register(h, op{"create-invite", http.MethodPost, "/invites", "Create an invite link", auth.Admin, http.StatusCreated}, a.createInvite)
	register(h, op{"withdraw-invite", http.MethodDelete, "/invites/{id}", "Withdraw an invite", auth.Admin, 0}, a.withdrawInvite)
	register(h, op{"see-invite", http.MethodPost, "/join/look", "See what an invite link is for", "", 0}, a.seeInvite)
	register(h, op{"join", http.MethodPost, "/join", "Accept an invite", "", http.StatusCreated}, a.join)
}

type renameInput struct {
	Body struct {
		Name        string  `json:"name" minLength:"1" maxLength:"100"`
		InstallNote *string `json:"installNote,omitempty" maxLength:"2000" doc:"Shown to testers on every install page. Leave out to keep the current one."`
	}
}

func (a *API) renameOrganization(ctx context.Context, in *renameInput) (*struct{}, error) {
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, huma.Error422UnprocessableEntity("Enter a name.")
	}
	if err := a.Store.UpdateOrganization(ctx, store.UpdateOrganizationParams{ID: callerFrom(ctx).OrgID, Name: name, InstallNote: in.Body.InstallNote}); err != nil {
		return nil, a.fail("renaming organization", err)
	}
	return nil, nil
}

func (a *API) listMembers(ctx context.Context, _ *struct{}) (*struct{ Body []Member }, error) {
	rows, err := a.Store.ListMembers(ctx, callerFrom(ctx).OrgID)
	if err != nil {
		return nil, a.fail("listing members", err)
	}
	out := &struct{ Body []Member }{[]Member{}}
	for _, r := range rows {
		out.Body = append(out.Body, Member{ID: r.User.ID, Name: r.User.Name, Email: r.User.Email, Role: r.Role,
			JoinedAt: r.JoinedAt, TokenCount: r.TokenCount})
	}
	return out, nil
}

// currentRole reads the caller's role again after taking the organization's lock.
// They may have lost it since the request came in.
func currentRole(ctx context.Context, q *store.Queries) (auth.Role, error) {
	c := callerFrom(ctx)
	if err := q.LockOrganization(ctx, c.OrgID); err != nil {
		return "", err
	}
	if c.UserID == nil {
		return c.Role, nil
	}
	role, err := q.MemberRole(ctx, store.MemberRoleParams{OrgID: c.OrgID, UserID: *c.UserID})
	return auth.Role(role), err
}

var errRole = huma.Error403Forbidden("Your role doesn't allow this.")

// changeMember runs a change after checking who may make it: admins, except that
// anyone may leave. Only an owner may touch another owner, and one owner always
// has to remain. An empty newRole removes the member.
func (a *API) changeMember(ctx context.Context, member uuid.UUID, newRole auth.Role, change func(*store.Queries) error) error {
	c := callerFrom(ctx)
	return a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		mine, err := currentRole(ctx, q)
		if err != nil {
			return err
		}
		current, err := q.MemberRole(ctx, store.MemberRoleParams{OrgID: c.OrgID, UserID: member})
		if err != nil {
			return err
		}
		leaving := newRole == "" && c.UserID != nil && *c.UserID == member
		if !leaving && !mine.Allows(auth.Admin) {
			return errRole
		}
		if (auth.Role(current) == auth.Owner || newRole == auth.Owner) && mine != auth.Owner {
			return huma.Error403Forbidden("Only an owner can do this.")
		}
		if auth.Role(current) == auth.Owner && newRole != auth.Owner {
			n, err := q.CountOwners(ctx, c.OrgID)
			if err != nil {
				return err
			}
			if n <= 1 {
				return huma.Error409Conflict("There has to be at least one owner. Make someone else an owner first.")
			}
		}
		if !newRole.Allows(auth.Admin) {
			// Otherwise they could use an invite they made earlier to get back in.
			if err := q.DeleteInvitesBy(ctx, store.DeleteInvitesByParams{OrgID: c.OrgID, CreatedBy: &member}); err != nil {
				return err
			}
		}
		return change(q)
	})
}

type changeRoleInput struct {
	ID   uuid.UUID `path:"id"`
	Body struct {
		Role string `json:"role" enum:"owner,admin,developer,viewer"`
	}
}

func (a *API) changeRole(ctx context.Context, in *changeRoleInput) (*struct{}, error) {
	err := a.changeMember(ctx, in.ID, auth.Role(in.Body.Role), func(q *store.Queries) error {
		return q.SetMemberRole(ctx, store.SetMemberRoleParams{OrgID: callerFrom(ctx).OrgID, UserID: in.ID, Role: in.Body.Role})
	})
	if err != nil {
		return nil, a.fail("changing role", err)
	}
	return nil, nil
}

// remove also ends the person's sessions here, through the foreign key.
func (a *API) remove(ctx context.Context, member uuid.UUID) error {
	return a.changeMember(ctx, member, "", func(q *store.Queries) error {
		return q.DeleteMembership(ctx, store.DeleteMembershipParams{OrgID: callerFrom(ctx).OrgID, UserID: member})
	})
}

func (a *API) removeMember(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := a.remove(ctx, in.ID); err != nil {
		return nil, a.fail("removing member", err)
	}
	return nil, nil
}

func (a *API) leave(ctx context.Context, _ *struct{}) (*signedOutOutput, error) {
	c := callerFrom(ctx)
	if c.UserID == nil {
		return nil, huma.Error403Forbidden("Sign in with your account to do this.")
	}
	if err := a.remove(ctx, *c.UserID); err != nil {
		return nil, a.fail("leaving", err)
	}
	return &signedOutOutput{a.cookie("", 0)}, nil
}

func (a *API) listInvites(ctx context.Context, _ *struct{}) (*struct{ Body []Invite }, error) {
	rows, err := a.Store.ListInvites(ctx, callerFrom(ctx).OrgID)
	if err != nil {
		return nil, a.fail("listing invites", err)
	}
	out := &struct{ Body []Invite }{[]Invite{}}
	for _, i := range rows {
		out.Body = append(out.Body, toInvite(i))
	}
	return out, nil
}

type createInviteInput struct {
	Body struct {
		Label string `json:"label" minLength:"1" maxLength:"100" doc:"Who the invite is for, to tell invites apart"`
		Role  string `json:"role" enum:"admin,developer,viewer"`
		Email string `json:"email,omitempty" maxLength:"254" doc:"Also send the link to this address"`
	}
}

func (a *API) createInvite(ctx context.Context, in *createInviteInput) (*struct{ Body Invite }, error) {
	c := callerFrom(ctx)
	if in.Body.Email != "" {
		if !a.Emails.Enabled() {
			return nil, errNoEmail
		}
		if _, _, err := mail.ParseAddress(in.Body.Email); err != nil {
			return nil, huma.Error422UnprocessableEntity("Enter a full email address.")
		}
	}
	token, hash := auth.NewSessionToken()
	var i store.Invite
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		if role, err := currentRole(ctx, q); err != nil {
			return err
		} else if !role.Allows(auth.Admin) {
			return errRole
		}
		// Setup creates the owner, and only works while there are no accounts.
		if n, err := q.CountOwners(ctx, c.OrgID); err != nil {
			return err
		} else if n == 0 {
			return huma.Error409Conflict("Create the owner account first, by opening ShipBeta in your browser.")
		}
		var err error
		i, err = q.CreateInvite(ctx, store.CreateInviteParams{ID: store.NewID(), OrgID: c.OrgID, TokenHash: hash,
			Label: strings.TrimSpace(in.Body.Label), Role: in.Body.Role, CreatedBy: c.UserID, ExpiresAt: time.Now().Add(inviteTTL)})
		return err
	})
	if err != nil {
		return nil, a.fail("creating invite", err)
	}
	out := toInvite(i)
	// After "#", so the secret never reaches server logs or other websites.
	out.URL = a.Config.PublicURL + "/join#" + token
	if in.Body.Email != "" {
		org, err := a.Store.GetOrganization(ctx, c.OrgID)
		if err == nil {
			err = a.Emails.Invite(ctx, in.Body.Email, org.Name, out.URL)
		}
		if out.Emailed = err == nil; err != nil { // the link still works, so show it instead
			a.Log.Warn("sending invite", "err", err)
		}
	}
	return &struct{ Body Invite }{out}, nil
}

func (a *API) withdrawInvite(ctx context.Context, in *idInput) (*struct{}, error) {
	n, err := a.Store.DeleteInvite(ctx, store.DeleteInviteParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID})
	if err == nil && n == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return nil, a.fail("withdrawing invite", err)
	}
	return nil, nil
}

var errInviteGone = huma.Error404NotFound("This invite has expired or was already used. Ask for a new one.")

type seeInviteInput struct {
	Body struct {
		Token string `json:"token" maxLength:"200"`
	}
}

type seeInviteOutput struct {
	Body struct {
		Organization string `json:"organization"`
		Role         string `json:"role" enum:"admin,developer,viewer"`
	}
}

func (a *API) seeInvite(ctx context.Context, in *seeInviteInput) (*seeInviteOutput, error) {
	row, err := a.Store.InviteByToken(ctx, auth.HashToken(in.Body.Token))
	if store.IsNotFound(err) {
		return nil, errInviteGone
	} else if err != nil {
		return nil, a.fail("loading invite", err)
	}
	out := &seeInviteOutput{}
	out.Body.Organization, out.Body.Role = row.Organization.Name, row.Invite.Role
	return out, nil
}

type joinInput struct {
	clientInfo
	Body struct {
		Token    string `json:"token" maxLength:"200"`
		Name     string `json:"name" minLength:"1" maxLength:"100"`
		Email    string `json:"email" format:"email" maxLength:"254"`
		Password string `json:"password" minLength:"10" maxLength:"200"`
	}
}

func (a *API) join(ctx context.Context, in *joinInput) (*signedInOutput, error) {
	b := in.Body
	email := strings.TrimSpace(b.Email)
	token := auth.HashToken(b.Token)
	if _, err := a.Store.InviteByToken(ctx, token); store.IsNotFound(err) {
		return nil, errInviteGone // before the slow password hashing
	} else if err != nil {
		return nil, a.fail("joining", err)
	}
	// Someone who was a member before, or belongs to another organization,
	// proves the account is theirs with its password.
	user, err := a.Store.UserByEmail(ctx, email)
	exists := err == nil
	if err != nil && !store.IsNotFound(err) {
		return nil, a.fail("joining", err)
	}
	hash := ""
	if exists {
		ip := in.ip(a.Config.ClientIPHeader)
		key, account := a.attemptKeys(in.clientInfo, strings.ToLower(email), user.ID)
		if !a.addresses.Allow(ip) || !a.signIns.Allow(key) || !a.accounts.Allow(account) {
			return nil, errTooMany
		}
		if ok, err := auth.CheckPassword(ctx, user.PasswordHash, b.Password); err != nil {
			return nil, a.fail("joining", err)
		} else if !ok {
			return nil, huma.Error422UnprocessableEntity("This email already has an account. Enter that account's password to join.")
		}
		a.addresses.Undo(ip)
		a.signIns.Reset(key)
		a.accounts.Reset(account)
	} else {
		if hash, err = auth.Hash(ctx, b.Password); err != nil {
			return nil, a.fail("joining", err)
		}
	}
	out := &signedInOutput{}
	err = a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		invite, err := q.UseInvite(ctx, token)
		if store.IsNotFound(err) {
			return errInviteGone
		} else if err != nil {
			return err
		}
		if !exists {
			user, err = q.CreateUser(ctx, store.CreateUserParams{ID: store.NewID(), Email: email, Name: strings.TrimSpace(b.Name), PasswordHash: hash})
			if isDuplicate(err) {
				return huma.Error409Conflict("This email was just registered. Try again.")
			} else if err != nil {
				return err
			}
		}
		err = q.CreateMembership(ctx, store.CreateMembershipParams{OrgID: invite.OrgID, UserID: user.ID, Role: invite.Role})
		if isDuplicate(err) {
			return huma.Error409Conflict("You're already a member. Sign in instead.")
		} else if err != nil {
			return err
		}
		out.SetCookie, err = a.startSession(ctx, q, user, invite.OrgID)
		return err
	})
	if err != nil {
		return nil, a.fail("joining", err)
	}
	row, err := a.Store.SessionByToken(ctx, auth.HashToken(out.SetCookie[0].Value))
	if err != nil {
		return nil, a.fail("joining", err)
	}
	out.Body = a.session(&row.User, row.Organization, row.Role)
	return out, nil
}
