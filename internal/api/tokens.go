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
	"github.com/shipbeta/shipbeta/internal/store"
)

type Token struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Role       string     `json:"role" enum:"developer,viewer"`
	Secret     string     `json:"secret,omitempty" doc:"Shown only once, when the token is created"`
	CreatedBy  string     `json:"createdBy,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

func toToken(t store.ApiToken) Token {
	return Token{ID: t.ID, Name: t.Name, Role: t.Role, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt}
}

func (a *API) tokenRoutes(h huma.API) {
	register(h, op{"list-tokens", http.MethodGet, "/tokens", "List API tokens", auth.Admin, 0}, a.listTokens)
	register(h, op{"create-token", http.MethodPost, "/tokens", "Create an API token", auth.Admin, http.StatusCreated}, a.createToken)
	register(h, op{"delete-token", http.MethodDelete, "/tokens/{id}", "Delete an API token", auth.Admin, 0}, a.deleteToken)
}

func (a *API) listTokens(ctx context.Context, _ *struct{}) (*struct{ Body []Token }, error) {
	rows, err := a.Store.ListAPITokens(ctx, callerFrom(ctx).OrgID)
	if err != nil {
		return nil, a.fail("listing tokens", err)
	}
	out := &struct{ Body []Token }{[]Token{}}
	for _, r := range rows {
		t := toToken(r.ApiToken)
		t.CreatedBy = r.Creator
		out.Body = append(out.Body, t)
	}
	return out, nil
}

type createTokenInput struct {
	Body struct {
		Name      string     `json:"name" minLength:"1" maxLength:"100"`
		Role      string     `json:"role" enum:"developer,viewer" doc:"developer can upload and share, viewer can only read"`
		ExpiresAt *time.Time `json:"expiresAt,omitempty" doc:"Leave out for a token that doesn't expire"`
	}
}

func (a *API) createToken(ctx context.Context, in *createTokenInput) (*struct{ Body Token }, error) {
	if in.Body.ExpiresAt != nil && !in.Body.ExpiresAt.After(time.Now()) {
		return nil, huma.Error422UnprocessableEntity("Choose an expiry date in the future.")
	}
	c := callerFrom(ctx)
	secret, hash := auth.NewAPIToken()
	t, err := a.Store.CreateAPIToken(ctx, store.CreateAPITokenParams{ID: store.NewID(), OrgID: c.OrgID, TokenHash: hash,
		Name: strings.TrimSpace(in.Body.Name), Role: in.Body.Role, CreatedBy: c.UserID, ExpiresAt: in.Body.ExpiresAt})
	if err != nil {
		return nil, a.fail("creating token", err)
	}
	out := toToken(t)
	out.Secret = secret
	return &struct{ Body Token }{out}, nil
}

func (a *API) deleteToken(ctx context.Context, in *idInput) (*struct{}, error) {
	n, err := a.Store.DeleteAPIToken(ctx, store.DeleteAPITokenParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID})
	if err == nil && n == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return nil, a.fail("deleting token", err)
	}
	return nil, nil
}
