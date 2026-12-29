// Package testdb gives tests an empty database. It uses the PostgreSQL in FOXTERM_TEST_DATABASE, the address of a
// superuser, or one in a container of its own that is removed after the tests.
package testdb

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const image = "postgres:18-alpine"

var server string

// Main runs the tests of a package: func TestMain(m *testing.M) { testdb.Main(m) }
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if server = os.Getenv("FOXTERM_TEST_DATABASE"); server != "" {
		return m.Run()
	}
	name := "foxterm-test-" + strings.ToLower(rand.Text())
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--tmpfs", "/var/lib/postgresql", "-e", "POSTGRES_PASSWORD=test", "-p", "127.0.0.1::5432", image, "-c", "fsync=off").CombinedOutput()
	if err != nil {
		fmt.Printf("No PostgreSQL, so the tests that need one are skipped. Start Docker or set FOXTERM_TEST_DATABASE. (%v: %s)\n", err, out)
		return m.Run()
	}
	defer exec.Command("docker", "rm", "-f", name).Run()
	out, err = exec.Command("docker", "port", name, "5432/tcp").Output()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	address := "postgres://postgres:test@" + strings.TrimSpace(strings.Split(string(out), "\n")[0]) + "/postgres?sslmode=disable"
	for range 100 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		c, err := pgx.Connect(ctx, address)
		if err == nil {
			err = c.Ping(ctx)
			c.Close(ctx)
		}
		cancel()
		if err == nil {
			server = address
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if server == "" {
		fmt.Println("PostgreSQL does not start")
		return 1
	}
	return m.Run()
}

// New makes a database, and returns the address of its owner and the one for the API, whose role does not exist yet.
func New(t testing.TB) (owner, api string) {
	t.Helper()
	if server == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no PostgreSQL")
		}
		t.Skip("no PostgreSQL")
	}
	name := "t" + strings.ToLower(rand.Text())
	do := func(q string) {
		c, err := pgx.Connect(context.Background(), server)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(context.Background())
		if _, err := c.Exec(context.Background(), q); err != nil {
			t.Error(err)
		}
	}
	do("CREATE DATABASE " + name)
	t.Cleanup(func() {
		do("DROP DATABASE " + name + " WITH (FORCE)")
		do("DROP ROLE IF EXISTS api_" + name)
	})
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	owner = u.String()
	u.User = url.UserPassword("api_"+name, "it's a \"test\"")
	return owner, u.String()
}
