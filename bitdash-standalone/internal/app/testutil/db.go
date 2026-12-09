// Package testutil traz helpers de teste compartilhados.
package testutil

import (
	"database/sql"
	"path/filepath"
	"testing"

	"bitdash-standalone/internal/database"
)

// NewDB cria um SQLite temporário com as migrations reais aplicadas.
func NewDB(t testing.TB) *sql.DB {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("abrir banco: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.ApplyMigrations(db); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	return db
}
