package vault

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const testPW = "senha-forte-123"

func openTestDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE IF NOT EXISTS t (v TEXT)"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func newTestVault(t *testing.T) (*Vault, string) {
	t.Helper()
	ws := t.TempDir()
	return New(Options{
		VaultPath:    filepath.Join(ws, "bitdash.vault.zip"),
		LegacyDBPath: filepath.Join(ws, "bitdash.db"),
		TempDir:      filepath.Join(ws, "temp"),
		OpenDB:       openTestDB,
	}), ws
}

func insert(t *testing.T, v *Vault, val string) {
	t.Helper()
	if _, err := v.DB().Exec("INSERT INTO t (v) VALUES (?)", val); err != nil {
		t.Fatal(err)
	}
}

func values(t *testing.T, v *Vault) string {
	t.Helper()
	rows, err := v.DB().Query("SELECT v FROM t ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// plaintextDBs lista qualquer bitdash.db* em claro no workspace.
func plaintextDBs(t *testing.T, ws string) []string {
	t.Helper()
	var found []string
	filepath.Walk(ws, func(p string, info os.FileInfo, err error) error {
		if err == nil && strings.HasPrefix(info.Name(), "bitdash.db") {
			found = append(found, p)
		}
		return nil
	})
	return found
}

func TestCreateOpenAlterSealReopen(t *testing.T) {
	v, ws := newTestVault(t)
	if v.Exists() {
		t.Fatal("cofre não deveria existir")
	}
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "a")
	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	if v.IsUnlocked() || v.DB() != nil {
		t.Fatal("deveria estar fechado")
	}
	if left := plaintextDBs(t, ws); len(left) > 0 {
		t.Fatalf("sobrou banco em claro: %v", left)
	}

	if err := v.Open(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "b")
	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := v.Open(testPW); err != nil {
		t.Fatal(err)
	}
	if got := values(t, v); got != "a,b" {
		t.Fatalf("valores = %q, quer a,b", got)
	}
	v.Seal()
}

func TestWrongPassword(t *testing.T) {
	v, ws := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	v.Seal()
	if err := v.Open("outra-senha-qualquer"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("err = %v, quer ErrVaultWrongPassword", err)
	}
	if v.IsUnlocked() {
		t.Fatal("não deveria abrir")
	}
	if left := plaintextDBs(t, ws); len(left) > 0 {
		t.Fatalf("senha errada extraiu dados: %v", left)
	}
}

func TestWeakPassword(t *testing.T) {
	v, _ := newTestVault(t)
	if err := v.Create("1234567"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("err = %v, quer ErrWeakPassword", err)
	}
	if v.Exists() {
		t.Fatal("não deveria criar o cofre")
	}
}

func TestCorruptedVaultIsKept(t *testing.T) {
	v, _ := newTestVault(t)
	garbage := []byte("isto não é um zip")
	os.WriteFile(v.opts.VaultPath, garbage, 0o600)

	if err := v.Open(testPW); !errors.Is(err, ErrVaultCorrupted) {
		t.Fatalf("err = %v, quer ErrVaultCorrupted", err)
	}
	got, _ := os.ReadFile(v.opts.VaultPath)
	if string(got) != string(garbage) {
		t.Fatal("o arquivo original foi alterado")
	}
}

func TestFailedWriteKeepsPreviousVault(t *testing.T) {
	v, _ := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "a")
	if err := v.Save(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(v.opts.VaultPath)

	// Simula falha no meio: o .tmp não pode ser criado (vira diretório).
	tmp := v.opts.VaultPath + ".tmp"
	os.Mkdir(tmp, 0o700)
	insert(t, v, "b")
	if err := v.Seal(); err == nil {
		t.Fatal("Seal deveria falhar")
	}
	if !v.IsUnlocked() {
		t.Fatal("com falha ao gravar, o cofre deve continuar aberto")
	}
	after, _ := os.ReadFile(v.opts.VaultPath)
	if string(before) != string(after) {
		t.Fatal("o cofre anterior foi alterado")
	}

	os.Remove(tmp)
	if err := v.Seal(); err != nil {
		t.Fatal(err)
	}
	v.Open(testPW)
	if got := values(t, v); got != "a,b" {
		t.Fatalf("valores = %q", got)
	}
	v.Seal()
}

func TestRecoveryAfterCrash(t *testing.T) {
	v, ws := newTestVault(t)
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	insert(t, v, "a")
	v.Save()
	insert(t, v, "b") // não chegou ao cofre: o processo "morre" agora
	v.mu.Lock()
	v.db.Close() // simula kill -9: nada é selado nem apagado
	v.db = nil
	v.mu.Unlock()

	v2 := New(v.opts) // novo processo
	if !v2.HasPendingRecovery() {
		t.Fatal("deveria detectar recuperação pendente")
	}
	if err := v2.Open("senha-errada-123"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("recuperação não pode pular a senha: %v", err)
	}
	if err := v2.Open(testPW); err != nil {
		t.Fatal(err)
	}
	if got := values(t, v2); got != "a,b" {
		t.Fatalf("valores = %q, quer a,b (últimas alterações)", got)
	}
	if v2.HasPendingRecovery() {
		t.Fatal("pasta órfã deveria ter sido consumida")
	}
	if err := v2.Seal(); err != nil {
		t.Fatal(err)
	}
	if left := plaintextDBs(t, ws); len(left) > 0 {
		t.Fatalf("sobrou banco em claro: %v", left)
	}
}

func TestImportLegacyDB(t *testing.T) {
	v, ws := newTestVault(t)
	db, _ := openTestDB(v.opts.LegacyDBPath)
	db.Exec("INSERT INTO t (v) VALUES ('legado')")
	db.Close()

	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	if got := values(t, v); got != "legado" {
		t.Fatalf("valores = %q", got)
	}
	v.Seal()
	if left := plaintextDBs(t, ws); len(left) > 0 {
		t.Fatalf("banco legado em claro não foi apagado: %v", left)
	}
}

func TestIdleTimeoutSeals(t *testing.T) {
	v, _ := newTestVault(t)
	v.opts.IdleTimeout = 150 * time.Millisecond
	if err := v.Create(testPW); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for v.IsUnlocked() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if v.IsUnlocked() {
		t.Fatal("deveria selar por inatividade")
	}
}

func TestOpenWhileOpenChecksPassword(t *testing.T) {
	v, _ := newTestVault(t)
	v.Create(testPW)
	defer v.Seal()
	if err := v.Open("errada-errada"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("err = %v", err)
	}
	if err := v.Open(testPW); err != nil {
		t.Fatal(err)
	}
}
