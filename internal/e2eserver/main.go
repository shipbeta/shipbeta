// Command e2eserver runs ShipBeta for browser tests, on a database and folder
// that are removed when it stops.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	base := os.Getenv("SHIPBETA_TEST_DATABASE_URL")
	db, err := pgx.Connect(ctx, base)
	if err != nil {
		return err
	}
	defer db.Close(context.Background())
	name := "e2e_" + strings.ToLower(rand.Text())
	if _, err := db.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		return err
	}
	defer db.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	u.Path = "/" + name
	dir, err := os.MkdirTemp("", "shipbeta-e2e-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	cfg := config.Config{Addr: "127.0.0.1:8099", PublicURL: "http://localhost:8099", DatabaseURL: u.String(),
		SecretKey: []byte(rand.Text() + rand.Text()), AdminToken: "e2e-setup-code-0123456789", MaxUploadBytes: 100 << 20,
		TempDir: dir, StorageDriver: "local", StoragePath: dir}
	if bucket := os.Getenv("SHIPBETA_TEST_S3_BUCKET"); bucket != "" {
		cfg.StorageDriver = "s3"
		cfg.S3 = config.S3{Endpoint: os.Getenv("SHIPBETA_TEST_S3_ENDPOINT"), Region: "auto", Bucket: bucket, UsePathStyle: true,
			AccessKey: os.Getenv("SHIPBETA_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("SHIPBETA_TEST_S3_SECRET_KEY")}
	}
	app, err := server.New(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return err
	}
	defer app.Close()
	srv := &http.Server{Addr: cfg.Addr, Handler: app, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
