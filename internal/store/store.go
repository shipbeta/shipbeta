// Package store is the Postgres layer. Queries live in queries.sql; run
// "make generate" after changing them.
package store

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	*Queries
	pool *pgxpool.Pool
}

// Open connects, waiting briefly for Postgres to start, and applies migrations.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if attempt == 30 || ctx.Err() != nil {
			pool.Close()
			return nil, err
		}
		time.Sleep(time.Second)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{Queries: New(pool), pool: pool}, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	// Stops two servers starting together from migrating at the same time.
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) InTx(ctx context.Context, fn func(*Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.WithTx(tx)) })
}

// DefaultOrganization returns the first organization, creating it if needed.
func (s *Store) DefaultOrganization(ctx context.Context) (Organization, error) {
	org, err := s.FirstOrganization(ctx)
	if IsNotFound(err) {
		return s.CreateOrganization(ctx, CreateOrganizationParams{ID: NewID(), Name: "Default"})
	}
	return org, err
}

func IsNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// NewID returns a time-ordered ID.
func NewID() uuid.UUID { return uuid.Must(uuid.NewV7()) }
