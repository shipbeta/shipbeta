// Package server connects every part of the application.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/builds"
	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
	"github.com/shipbeta/shipbeta/web"
)

type Server struct {
	http.Handler
	store  *store.Store
	builds *builds.Service
	files  storage.Storage
}

func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*Server, error) {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)

	var files storage.Storage
	if cfg.StorageDriver == "s3" {
		files = storage.NewS3(cfg.S3)
	} else {
		local, err := storage.NewLocal(cfg.StoragePath, cfg.PublicURL, cfg.SecretKey)
		if err != nil {
			return nil, err
		}
		r.Handle(storage.RoutePrefix+"*", local)
		files = local
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	org, err := st.DefaultOrganization(ctx)
	if err != nil {
		st.Close()
		return nil, err
	}
	signers := access.New(cfg.SecretKey)
	emails := &notify.Service{Store: st, Mail: cfg.Mail, PublicURL: cfg.PublicURL, Access: signers, Log: log}
	bs, err := builds.New(st, files, cfg.TempDir, cfg.MaxUploadBytes, emails, log)
	if err == nil {
		err = bs.Start(context.WithoutCancel(ctx)) // Close stops it, once requests have finished
	}
	if err != nil {
		st.Close()
		return nil, err
	}
	pages := install.New(st, files, cfg, signers, emails, log)
	pages.Routes(r)
	(&api.API{Store: st, Builds: bs, Install: pages, Files: files, Access: signers, Emails: emails, Config: cfg, DefaultOrg: org.ID, Log: log}).Routes(r)
	r.NotFound(dashboard(web.Dist(), cfg.UploadOrigin()))

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := st.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	// Stops other websites from using a signed-in person's browser to change things.
	return &Server{Handler: http.NewCrossOriginProtection().Handler(r), store: st, builds: bs, files: files}, nil
}

func (s *Server) Close() {
	s.builds.Close()
	s.store.Close()
}

// OpenAPI returns the API description without starting anything.
func OpenAPI() []byte {
	doc, err := json.MarshalIndent((&api.API{Config: config.Config{PublicURL: "https://localhost"}}).Routes(chi.NewRouter()).OpenAPI(), "", "  ")
	if err != nil {
		panic(err)
	}
	return append(doc, '\n')
}

// ResetPassword gives an account a new random password and signs it out everywhere.
func ResetPassword(ctx context.Context, cfg config.Config, email string) (string, error) {
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return "", err
	}
	defer st.Close()
	password := strings.ToLower(rand.Text())
	err = st.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		u, err := q.UserByEmail(ctx, email)
		if store.IsNotFound(err) {
			return fmt.Errorf("there is no account with the email %s", email)
		} else if err != nil {
			return err
		}
		if err := q.SetUserPassword(ctx, store.SetUserPasswordParams{ID: u.ID, PasswordHash: auth.HashPassword(password)}); err != nil {
			return err
		}
		return q.DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: u.ID, TokenHash: []byte{}})
	})
	return password, err
}
