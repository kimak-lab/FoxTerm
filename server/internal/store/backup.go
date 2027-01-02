package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// tables are what a backup has, in an order in which each only refers to the ones before. hosts and what
// they share are not among them: each computer reports that again by itself.
var tables = []string{"persons", "devices", "operators", "claim", "organizations", "members", "invitations", "revoked", "groups", "group_members", "policies", "log",
	"directories", "directory_users", "directory_groups", "directory_group_members", "wiki_pages", "wiki_revisions",
	"bot_owners", "bots", "bot_chats", "bot_items", "boards", "board_columns", "board_labels", "issues", "issue_comments", "issue_images", "issue_events"}

// manifest comes first in a backup, and says how to read the rest. Columns has only the tables that there were: a database
// of an older version has fewer.
type manifest struct {
	Format  int                 `json:"format"`
	Schema  int                 `json:"schema"`
	Created time.Time           `json:"created"`
	Columns map[string][]string `json:"columns"`
	// Parts is how many parts a table has that is not in one, see parts.
	Parts map[string]int `json:"parts,omitempty"`
}

// partSize is how many bytes of images one part has, with one more image at most. A part is in memory, and is twice as large as
// text there.
var partSize = 12 << 20

// parts says how many images each part of the backup has. All of them at once may not fit into memory.
func parts(ctx context.Context, tx pgx.Tx) (out []int, err error) {
	rows, err := tx.Query(ctx, "SELECT octet_length(data) FROM issue_images ORDER BY org, id")
	if err != nil {
		return nil, err
	}
	n, sum, size := 0, 0, 0
	_, err = pgx.ForEachRow(rows, []any{&size}, func() error {
		n++
		if sum += size; sum >= partSize {
			out = append(out, n)
			n, sum = 0, 0
		}
		return nil
	})
	if n > 0 || len(out) == 0 {
		out = append(out, n)
	}
	return out, err
}

const backupFormat = 1

func connect(ctx context.Context, owner string) (*pgx.Conn, error) {
	c, err := pgx.Connect(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("FOXTERM_DATABASE_OWNER: %w", hidden(err))
	}
	return c, nil
}

// Backup writes everything in the database, as it is at one moment, while the server runs. The keys of the organizations
// are not in it. It does not need a program of PostgreSQL, and can go into another version of it.
func Backup(ctx context.Context, owner string, w io.Writer) error {
	c, err := connect(ctx, owner)
	if err != nil {
		return err
	}
	defer c.Close(context.WithoutCancel(ctx))
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	put := func(name string, body []byte, at time.Time) error {
		if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), ModTime: at}); err != nil {
			return err
		}
		_, err := t.Write(body)
		return err
	}
	err = pgx.BeginTxFunc(ctx, c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		m := manifest{Format: backupFormat, Created: time.Now().UTC().Truncate(time.Second), Columns: map[string][]string{}}
		if err := tx.QueryRow(ctx, "SELECT max(version) FROM schema_version").Scan(&m.Schema); err != nil {
			return err
		}
		for _, table := range tables {
			rows, err := tx.Query(ctx, "SELECT attname::text FROM pg_attribute WHERE attrelid = to_regclass($1::text) AND attnum > 0 AND NOT attisdropped ORDER BY attnum", table)
			if err != nil {
				return err
			}
			names, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			if len(names) > 0 {
				m.Columns[table] = names
			}
		}
		var images []int
		if m.Columns["issue_images"] != nil {
			var err error
			if images, err = parts(ctx, tx); err != nil {
				return err
			}
			m.Parts = map[string]int{"issue_images": len(images)}
		}
		body, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		if err := put("manifest.json", body, m.Created); err != nil {
			return err
		}
		for _, table := range tables {
			if m.Columns[table] == nil {
				continue
			}
			from := []string{table + " (" + columns(m.Columns[table]) + ")"}
			if table == "issue_images" {
				from = nil
				skip := 0
				for _, n := range images {
					from = append(from, fmt.Sprintf("(SELECT %s FROM issue_images ORDER BY org, id OFFSET %d LIMIT %d)", columns(m.Columns[table]), skip, n))
					skip += n
				}
			}
			var b bytes.Buffer
			for _, from := range from {
				b.Reset()
				if _, err := c.PgConn().CopyTo(ctx, &b, "COPY "+from+" TO STDOUT"); err != nil {
					return err
				}
				if err := put(table, b.Bytes(), m.Created); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := t.Close(); err != nil {
		return err
	}
	return z.Close()
}

func columns(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = pgx.Identifier{n}.Sanitize()
	}
	return strings.Join(out, ", ")
}

// Restore puts a backup into an empty database, and brings it to this version. All of it happens or nothing.
//
// Whoever was removed after the backup was made is back. So each organization waits for an Owner to look at its
// members, and then for an operator to confirm the Owners. Its list of revocations begins again with a higher epoch, because
// hosts refuse an older one.
func Restore(ctx context.Context, owner, api string, r io.Reader) (time.Time, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return time.Time{}, fmt.Errorf("this is not a backup of the database: %w", err)
	}
	t := tar.NewReader(z)
	next := func(name string) error {
		h, err := t.Next()
		if err != nil || h.Name != name {
			return fmt.Errorf("the backup is not complete: %s is missing", name)
		}
		return nil
	}
	if err := next("manifest.json"); err != nil {
		return time.Time{}, err
	}
	var m manifest
	if err := json.NewDecoder(t).Decode(&m); err != nil {
		return time.Time{}, err
	}
	if m.Format != backupFormat || m.Schema > latest() {
		return time.Time{}, errors.New("this backup is from a newer version of the server: restore it with that one")
	}
	c, err := connect(ctx, owner)
	if err != nil {
		return time.Time{}, err
	}
	defer c.Close(context.WithoutCancel(ctx))
	return m.Created, migrate(ctx, c, api, func(tx pgx.Tx, from int) error {
		if from != 0 {
			return errors.New("the database is not empty. A backup only goes into a new one, so that it does not replace anything")
		}
		if err := upTo(ctx, tx, 0, m.Schema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM claim"); err != nil { // the row that a new database starts with
			return err
		}
		for _, table := range tables {
			if m.Columns[table] == nil {
				continue
			}
			for range max(m.Parts[table], 1) {
				if err := next(table); err != nil {
					return err
				}
				if _, err := c.PgConn().CopyFrom(ctx, t, "COPY "+table+" ("+columns(m.Columns[table])+") FROM STDIN"); err != nil {
					return fmt.Errorf("%s: %w", table, err)
				}
			}
		}
		if _, err := io.Copy(io.Discard, t); err != nil {
			return err
		}
		if _, err := t.Next(); !errors.Is(err, io.EOF) {
			return errors.New("the backup has more in it than expected")
		}
		if _, err := io.Copy(io.Discard, z); err != nil { // gzip only checks the contents at the very end
			return fmt.Errorf("the backup is damaged: %w", err)
		}
		if err := upTo(ctx, tx, m.Schema, latest()); err != nil {
			return err
		}
		// Among them can be some that were cancelled since, which would let somebody in for good.
		if _, err := tx.Exec(ctx, "DELETE FROM invitations WHERE EXISTS (SELECT FROM members m WHERE m.org = invitations.org)"); err != nil {
			return err
		}
		// The same for who may join because the directory of a company says so. It says that again, once an Owner has given it a new
		// token: whoever was an Owner then may know the old one. Those who were removed stay in the list, which keeps them out.
		if _, err := tx.Exec(ctx, "UPDATE directories SET token = NULL, maker = NULL, called = NULL; DELETE FROM directory_users WHERE member IS NULL AND NOT gone"); err != nil {
			return err
		}
		// Their groups may have changed since, and those certificates are not in the list. The time is higher than any generation
		// before, so the next change revokes them too, and none of them has the number of a new one.
		if _, err := tx.Exec(ctx, "UPDATE members SET generation = greatest(generation + 1, extract(epoch FROM clock_timestamp())::bigint)"); err != nil {
			return err
		}
		// Computers can have newer pages of the wiki, and newer issues, than the backup, so that they must not go on from there.
		if _, err := tx.Exec(ctx, "UPDATE organizations SET wiki_tag = replace(gen_random_uuid()::text, '-', ''), board_tag = replace(gen_random_uuid()::text, '-', '')"); err != nil {
			return err
		}
		// The same for bots. A chat may have moved since, so it belongs to the first computer that says that it holds it.
		if _, err := tx.Exec(ctx, "UPDATE bot_owners SET tag = replace(gen_random_uuid()::text, '-', ''); UPDATE bot_chats SET device = '', busy = false"); err != nil {
			return err
		}
		// The time is higher than any epoch before, also if the same backup is restored twice.
		_, err := tx.Exec(ctx, "UPDATE organizations SET epoch = greatest(epoch + 1, extract(epoch FROM clock_timestamp())::bigint), number = 1, signed = NULL, signed_epoch = 0, signed_number = 0, review = true, confirm = EXISTS (SELECT FROM members m WHERE m.org = organizations.id)")
		return err
	})
}
