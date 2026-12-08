package model

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("object not found")

// Connection is the part of pgxpool.Pool the repositories use, so they can be
// tested with pgxmock.
type Connection interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type DatabaseError struct {
	Err error
}

func (e *DatabaseError) Error() string {
	return "Database error: " + e.Err.Error()
}

func (e *DatabaseError) Unwrap() error {
	return e.Err
}

// Connect creates a pool and checks that the database answers.
func Connect(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := NewPool(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// NewPool creates a pool without connecting; connections are made on first
// use. The HTTP server uses this so it can start (and report not ready) while
// the database is unavailable.
func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	config.ConnConfig.Tracer = newQueryTracer()
	return pgxpool.NewWithConfig(ctx, config)
}

// hubSlug follows the hub slug rules of kik_oidc.hubs.
var hubSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// HubSchema returns the PostgreSQL schema holding the data of organization
// slug, following kik_os.tenancy.Schemas: "org_" + slug with every "-"
// replaced by "_". It returns false for a slug that is not a valid hub slug,
// or whose schema name would exceed PostgreSQL's 63 byte identifier limit
// (PostgreSQL would truncate it, possibly to another hub's schema).
func HubSchema(slug string) (string, bool) {
	if !hubSlug.MatchString(slug) {
		return "", false
	}
	schema := "org_" + strings.ReplaceAll(slug, "-", "_")
	if len(schema) > 63 {
		return "", false
	}
	return schema, true
}
