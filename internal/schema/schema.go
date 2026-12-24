// Package schema holds the database schema as numbered files and applies them.
package schema

import (
	"context"
	"embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Files are applied once each, in name order. NEVER change a released file:
// add the next number instead.
//
//go:embed migrations/*.sql
var files embed.FS

const migrateLock = 7_406_201

// Migrate applies every schema file the database does not have yet and returns
// how many it applied. Each file is one transaction.
func Migrate(ctx context.Context, conn *pgx.Conn) (int, error) {
	entries, err := files.ReadDir("migrations")
	if err != nil {
		return 0, err
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLock); err != nil {
		return 0, err
	}
	defer func() { _, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", migrateLock) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_versions (
		version INT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return 0, err
	}
	var current int
	if err := conn.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM schema_versions").Scan(&current); err != nil {
		return 0, err
	}
	if current > len(entries) {
		return 0, fmt.Errorf("the database has schema %d but this version knows only %d: run a newer version", current, len(entries))
	}
	for i, entry := range entries[current:] {
		version := current + i + 1
		if want := fmt.Sprintf("%04d_", version); entry.Name()[:len(want)] != want {
			return i, errors.New("schema files are not numbered in order: " + entry.Name())
		}
		content, err := files.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return i, err
		}
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(content)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_versions (version) VALUES ($1)", version)
			return err
		}); err != nil {
			return i, fmt.Errorf("%s: %w", entry.Name(), err)
		}
	}
	return len(entries) - current, nil
}

// EnsureAppRole creates the restricted role the API uses and sets its password.
// It must run before Migrate, which grants that role its table access.
func EnsureAppRole(ctx context.Context, conn *pgx.Conn, password string) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heliolytics_app')").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(ctx, "CREATE ROLE heliolytics_app"); err != nil {
				return err
			}
		}
		var alter string
		if err := tx.QueryRow(ctx, `SELECT format('ALTER ROLE heliolytics_app WITH LOGIN NOSUPERUSER
			NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %L', $1::text)`, password).Scan(&alter); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SET LOCAL log_statement = 'none'; SET LOCAL log_min_duration_statement = -1;"+
			"SET LOCAL log_min_error_statement = 'panic';"+alter+
			"; ALTER ROLE heliolytics_app SET statement_timeout = '30s'"+
			"; ALTER ROLE heliolytics_app SET idle_in_transaction_session_timeout = '60s'")
		return err
	})
}
