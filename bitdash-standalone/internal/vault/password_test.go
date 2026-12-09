package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreUsesBackupPassword(t *testing.T) {
	v, ws := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "x")
	backup := filepath.Join(ws, "b.vault.zip")
	if err := v.Backup(backup); err != nil {
		t.Fatal(err)
	}
	const newPW = "nova-senha-456"
	if err := v.ChangePassword(testPW, newPW); err != nil {
		t.Fatal(err)
	}
	if err := v.Restore(backup, newPW); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("backup deveria pedir a senha antiga: %v", err)
	}
	if err := v.Restore(backup, testPW); err != nil {
		t.Fatal(err)
	}
	v.Seal()
	if err := v.Open(testPW); err != nil {
		t.Fatalf("depois de restaurar, vale a senha do backup: %v", err)
	}
	v.Seal()
}

func TestChangePassword(t *testing.T) {
	v, _ := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "x")
	const newPW = "nova-senha-456"

	if err := v.ChangePassword("senha-errada-1", newPW); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("senha atual errada: %v", err)
	}
	if err := v.ChangePassword(testPW, "curta"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("senha fraca: %v", err)
	}
	if err := v.ChangePassword(testPW, newPW); err != nil {
		t.Fatal(err)
	}
	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := v.Open(testPW); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("senha antiga ainda abre: %v", err)
	}
	if err := v.Open(newPW); err != nil {
		t.Fatalf("senha nova não abre: %v", err)
	}
	if got := values(t, v); got != "x" {
		t.Fatalf("dados: %q", got)
	}
	v.Seal()

	// O .bak também não pode abrir com a senha antiga.
	if err := extractDB(v.opts.VaultPath+".bak", testPW, filepath.Join(t.TempDir(), "x.db")); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf(".bak abre com a senha antiga: %v", err)
	}
}

func TestChangePasswordFailureKeepsOldPassword(t *testing.T) {
	v, _ := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "x")

	// Uma pasta no lugar do .tmp faz a gravação falhar no meio da troca.
	tmp := v.opts.VaultPath + ".tmp"
	os.MkdirAll(filepath.Join(tmp, "trava"), 0o755)
	if err := v.ChangePassword(testPW, "nova-senha-456"); err == nil {
		t.Fatal("a troca deveria falhar")
	}
	os.RemoveAll(tmp)

	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := v.Open("nova-senha-456"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("senha nova não deveria valer: %v", err)
	}
	if err := v.Open(testPW); err != nil {
		t.Fatalf("senha antiga deveria continuar valendo: %v", err)
	}
	v.Seal()
}
