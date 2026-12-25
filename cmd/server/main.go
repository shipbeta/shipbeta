package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/sandbox"
	"github.com/shipbeta/shipbeta/internal/server"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck": // the image has no shell or curl
			os.Exit(healthcheck())
		case sandbox.Command:
			sandbox.Main(os.Args[2])
		case "openapi":
			os.Stdout.Write(server.OpenAPI())
			return
		case "reset-password":
			if err := resetPassword(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "test-email":
			if err := testEmail(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintf(os.Stderr, "Unknown command %q. Run without a command to start the server, or use \"reset-password EMAIL\" or \"test-email EMAIL\".\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration problem:\n%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app, err := server.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer app.Close()
	if !cfg.SupportsIOS() {
		log.Warn("iPhones can't install builds until SHIPBETA_PUBLIC_URL is an https:// address", "url", cfg.PublicURL)
	}

	// No overall read or write timeout: large builds on slow links take a while.
	srv := &http.Server{Addr: cfg.Addr, Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("server started", "addr", cfg.Addr, "url", cfg.PublicURL, "storage", cfg.StorageDriver)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop() // a second Ctrl-C quits immediately
	log.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

// resetPassword is for people who run the server and forgot their password.
func resetPassword(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: shipbeta reset-password EMAIL")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration problem:\n%w", err)
	}
	password, err := server.ResetPassword(context.Background(), cfg, args[0])
	if err != nil {
		return err
	}
	fmt.Printf("New password for %s: %s\nSign in with it, then change it on the Account page.\n", args[0], password)
	return nil
}

// testEmail helps people get their mail settings right.
func testEmail(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: shipbeta test-email EMAIL")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration problem:\n%w", err)
	}
	if !cfg.Mail.Enabled() {
		return errors.New("SHIPBETA_SMTP_HOST isn't set, so email is off")
	}
	emails := notify.Service{Mail: cfg.Mail, PublicURL: cfg.PublicURL}
	if err := emails.Test(context.Background(), args[0]); err != nil {
		return err
	}
	fmt.Printf("%s accepted the email for %s. Check that it arrives.\n", cfg.Mail.Host, args[0])
	return nil
}

func healthcheck() int {
	addr := os.Getenv("SHIPBETA_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 4 * time.Second}
	res, err := c.Get("http://" + addr + "/healthz")
	if err != nil || res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
