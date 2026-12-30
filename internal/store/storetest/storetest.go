// Package storetest gives each test its own empty database schema.
package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"os"
	"strings"
	"testing"

	"boxdbot/internal/store"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Open skips the test unless TEST_DATABASE_URL points at a Postgres server.
func Open(t *testing.T) *store.Store {
	t.Helper()
	s, _ := OpenRaw(t)
	return s
}

// OpenRaw also returns a way to run a statement on the database directly. It
// replaces SCHEMA with the name of the test's schema.
func OpenRaw(t *testing.T) (*store.Store, func(query string)) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set, see README.md")
	}
	name := "test_" + strings.ToLower(rand.Text())
	s, err := store.OpenSchema(context.Background(), url, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		db, err := sql.Open("pgx", url)
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		if _, err := db.Exec("DROP SCHEMA " + name + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	return s, func(query string) {
		t.Helper()
		db, err := sql.Open("pgx", url)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(strings.ReplaceAll(query, "SCHEMA", name)); err != nil {
			t.Fatal(err)
		}
	}
}
