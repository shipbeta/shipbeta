// Command e2eserver runs ShipBeta for browser tests, on a database and folder
// that are removed when it stops.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/mail"
	"github.com/shipbeta/shipbeta/internal/sandbox"
	"github.com/shipbeta/shipbeta/internal/server"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

// tb lets the test file builders run outside a test.
type tb struct{ testing.TB }

func (tb) Helper()           {}
func (tb) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

func main() {
	if len(os.Args) > 2 && os.Args[1] == sandbox.Command {
		sandbox.Main(os.Args[2])
	}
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
		TempDir: dir, StorageDriver: "local", StoragePath: dir, SourceURL: "https://github.com/shipbeta/shipbeta"}
	if bucket := os.Getenv("SHIPBETA_TEST_S3_BUCKET"); bucket != "" {
		cfg.StorageDriver = "s3"
		cfg.S3 = config.S3{Endpoint: os.Getenv("SHIPBETA_TEST_S3_ENDPOINT"), Region: "auto", Bucket: bucket, UsePathStyle: true,
			AccessKey: os.Getenv("SHIPBETA_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("SHIPBETA_TEST_S3_SECRET_KEY")}
	}
	box := testfiles.NewMailbox()
	defer box.Close()
	cfg.Mail = mail.Config{Host: "127.0.0.1", Port: box.Port, From: "ShipBeta <builds@example.com>", Insecure: true}
	side := http.NewServeMux()
	// An iPhone app limited to the given device. It has no code, so it only shows up in the dashboard.
	side.HandleFunc("GET /ipa", func(w http.ResponseWriter, r *http.Request) {
		w.Write(testfiles.IPA{Info: map[string]any{"CFBundleDisplayName": "Harbor", "CFBundleIdentifier": "dev.shipbeta.harbor"},
			Profile: map[string]any{"ProvisionedDevices": []string{r.FormValue("device")}, "ExpirationDate": time.Now().Add(time.Hour)}}.Bytes(tb{}))
	})
	// Registers a device directly. Real registration needs HTTPS and is covered by the server's tests.
	side.HandleFunc("POST /device", func(w http.ResponseWriter, r *http.Request) {
		c, err := pgx.Connect(r.Context(), u.String())
		if err == nil {
			defer c.Close(context.Background())
			_, err = c.Exec(r.Context(), "INSERT INTO devices (id, org_id, udid, name, product) SELECT gen_random_uuid(), id, $1, $2, 'iPhone18,3' FROM organizations",
				r.FormValue("udid"), r.FormValue("name"))
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	side.HandleFunc("GET /mail", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(box.All()) })
	sideServer := &http.Server{Addr: "127.0.0.1:8098", Handler: side, ReadHeaderTimeout: 10 * time.Second}
	go sideServer.ListenAndServe()
	defer sideServer.Close()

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
