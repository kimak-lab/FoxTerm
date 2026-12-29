package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var files embed.FS

//go:embed grants.sql
var grants string

type migration struct {
	version int
	sql     string
}

func migrations() []migration {
	names, _ := fs.Glob(files, "migrations/*.sql")
	var out []migration
	for _, n := range names {
		v, err := strconv.Atoi(strings.TrimSuffix(path.Base(n), ".sql"))
		if err != nil {
			panic(n)
		}
		body, _ := files.ReadFile(n)
		out = append(out, migration{v, string(body)})
	}
	slices.SortFunc(out, func(a, b migration) int { return a.version - b.version })
	return out
}

func latest() int { m := migrations(); return m[len(m)-1].version }

// Migrate brings the tables to this version, and gives the role in the address api what the API needs. All of it happens
// or nothing: when it is interrupted, it can run again.
func Migrate(ctx context.Context, owner, api string) (from, to int, err error) {
	c, err := connect(ctx, owner)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close(context.WithoutCancel(ctx))
	to = latest()
	return from, to, migrate(ctx, c, api, func(tx pgx.Tx, at int) error {
		if from = at; from > to {
			return fmt.Errorf("the database has version %d, and this program only knows %d: use the newer program", from, to)
		}
		return upTo(ctx, tx, from, to)
	})
}

// migrate runs fn with the version that the database has, or 0 if it is empty, and sets up the role of the API after it.
func migrate(ctx context.Context, conn *pgx.Conn, api string, fn func(tx pgx.Tx, from int) error) error {
	c, err := pgx.ParseConfig(api)
	if err != nil {
		return fmt.Errorf("FOXTERM_DATABASE: %w", hidden(err))
	}
	if c.User == conn.Config().User {
		return errors.New("FOXTERM_DATABASE and FOXTERM_DATABASE_OWNER have the same role: the API needs one of its own")
	}
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		// Two at once would do everything twice. The number only has to be the same each time.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7046837362)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_version (version int PRIMARY KEY, at timestamptz NOT NULL DEFAULT now())"); err != nil {
			return err
		}
		var from int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM schema_version").Scan(&from); err != nil {
			return err
		}
		if err := fn(tx, from); err != nil {
			return err
		}
		return role(ctx, tx, c)
	})
}

func upTo(ctx context.Context, tx pgx.Tx, from, to int) error {
	for _, m := range migrations() {
		if m.version <= from || m.version > to {
			continue
		}
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			return fmt.Errorf("version %d: %w", m.version, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_version (version) VALUES ($1)", m.version); err != nil {
			return err
		}
	}
	return nil
}

// role makes the role of the API, or gives it the password that is set now.
func role(ctx context.Context, tx pgx.Tx, c *pgx.ConnConfig) error {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)", c.User).Scan(&exists); err != nil {
		return err
	}
	do := "CREATE"
	if exists {
		do = "ALTER"
	}
	var q string // a password cannot be a parameter here, so PostgreSQL quotes it
	if err := tx.QueryRow(ctx, "SELECT format('%s ROLE %I LOGIN PASSWORD %L', $1::text, $2::text, $3::text)", do, c.User, c.Password).Scan(&q); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, q); err != nil {
		return fmt.Errorf("cannot set up the role %s", c.User) // the error can have the password in it
	}
	_, err := tx.Exec(ctx, strings.ReplaceAll(grants, "api_role", pgx.Identifier{c.User}.Sanitize()))
	return err
}
