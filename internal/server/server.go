// Package server connects every part of the application.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/builds"
	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

type Server struct {
	http.Handler
	store  *store.Store
	builds *builds.Service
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
	bs := builds.New(st, files, cfg.TempDir, cfg.MaxUploadBytes, log)
	if err := bs.Resume(ctx); err != nil {
		bs.Close()
		st.Close()
		return nil, err
	}
	pages := install.New(st, files, cfg.PublicURL, cfg.SecretKey, log)
	pages.Routes(r)
	(&api.API{Store: st, Builds: bs, Install: pages, OrgID: org.ID, AdminToken: cfg.AdminToken, Log: log}).Routes(r)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := st.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	return &Server{Handler: r, store: st, builds: bs}, nil
}

func (s *Server) Close() {
	s.builds.Close()
	s.store.Close()
}
