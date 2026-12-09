package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupDeleteRestore(t *testing.T) {
	v, ws := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	defer v.Seal()
	insert(t, v, "a")
	insert(t, v, "b")

	backup := filepath.Join(ws, "backups", "backup.vault.zip")
	os.MkdirAll(filepath.Dir(backup), 0o755)
	if err := v.Backup(backup); err != nil {
		t.Fatal(err)
	}

	if _, err := v.DB().Exec("DELETE FROM t"); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "z")

	// Senha errada não muda nada.
	if err := v.Restore(backup, "outra-senha-qualquer"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("senha errada: %v", err)
	}
	if got := values(t, v); got != "z" {
		t.Fatalf("dados mudaram após restauração recusada: %q", got)
	}

	if err := v.Restore(backup, testPW); err != nil {
		t.Fatal(err)
	}
	if got := values(t, v); got != "a,b" {
		t.Fatalf("após restaurar: %q", got)
	}

	// Persistiu no cofre: fecha e reabre.
	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := v.Open(testPW); err != nil {
		t.Fatal(err)
	}
	if got := values(t, v); got != "a,b" {
		t.Fatalf("após reabrir: %q", got)
	}
	if dbs := plaintextDBs(t, filepath.Join(ws, "backups")); len(dbs) != 0 {
		t.Fatalf("banco em claro em backups/: %v", dbs)
	}
}

func TestRestoreLockedOrCorrupted(t *testing.T) {
	v, ws := newTestVault(t)
	bad := filepath.Join(ws, "lixo.vault.zip")
	os.WriteFile(bad, []byte("não é zip"), 0o600)
	if err := v.Restore(bad, testPW); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("bloqueado: %v", err)
	}
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	defer v.Seal()
	insert(t, v, "x")
	if err := v.Restore(bad, testPW); !errors.Is(err, ErrVaultCorrupted) {
		t.Fatalf("corrompido: %v", err)
	}
	if got := values(t, v); got != "x" {
		t.Fatalf("dados mudaram: %q", got)
	}
}
