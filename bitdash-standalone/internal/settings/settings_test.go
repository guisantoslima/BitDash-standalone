package settings

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/database"
	"bitdash-standalone/internal/vault"
	"bitdash-standalone/internal/web"
	"bitdash-standalone/internal/workspace"
	webassets "bitdash-standalone/web"
)

const pw = "senha-forte-123"

type env struct {
	t  *testing.T
	ws string
	v  *vault.Vault
	h  http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "BitDashData")
	if err := workspace.CreateDefaultStructure(ws); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	v := vault.New(vault.Options{
		VaultPath: workspace.VaultPath(ws),
		TempDir:   workspace.TempPath(ws),
		OpenDB: func(p string) (*sql.DB, error) {
			db, err := database.Open(p)
			if err == nil {
				err = database.ApplyMigrations(db)
			}
			return db, err
		},
		Logger: logger,
	})
	if err := v.Create(pw); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Seal() })

	h := NewHandler(v, ws, func(*http.Request) *sql.DB { return v.DB() }, web.NewRenderer(webassets.FS), logger)
	h.now = func() time.Time { return time.Date(2026, 12, 9, 15, 0, 0, 0, time.Local) }
	r := chi.NewRouter()
	h.Register(r)
	return &env{t: t, ws: ws, v: v, h: r}
}

func (e *env) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.v.DB().Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) seed() {
	e.exec(`INSERT INTO assets (id, symbol, name, is_active, created_at, updated_at) VALUES
		('a1', 'BTC', 'Bitcoin', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
		('a2', 'ÉTH', 'Ethéreo Ção', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	e.exec(`INSERT INTO transactions (id, asset_id, transaction_type, transaction_date, quantity, unit_price, total_value,
		fee_amount, fee_currency, notes, source, status, created_at, updated_at) VALUES
		('t1', 'a1', 'ENTRY', '2026-03-10', '0.00012345', '350000.5', '43.21', '1.5', 'BRL', 'compra; mensal', 'manual', 'ACTIVE', '2026-03-10T00:00:00Z', '2026-03-10T00:00:00Z'),
		('t2', 'a2', 'WITHDRAWAL', '2026-04-01', '2', NULL, '1234.56', NULL, NULL, '=1+1 ação', NULL, 'CANCELED', '2026-04-01T00:00:00Z', '2026-04-01T00:00:00Z')`)
}

func (e *env) count(table string) int {
	var n int
	e.v.DB().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n)
	return n
}

func TestTransactionsCSVForExcelPTBR(t *testing.T) {
	e := newEnv(t)
	e.seed()
	var buf bytes.Buffer
	n, err := WriteTransactionsCSV(context.Background(), e.v.DB(), &buf)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	raw := buf.String()
	if !strings.HasPrefix(raw, "\uFEFF") {
		t.Fatal("CSV sem BOM UTF-8")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\uFEFF")))
	r.Comma = ';'
	recs, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(recs[0], "|"); !strings.HasPrefix(got, "Data|Ativo|Nome do ativo|Tipo|Quantidade|Preço unitário") {
		t.Fatalf("cabeçalho: %s", got)
	}
	row1, row2 := recs[1], recs[2]
	want1 := []string{"10/03/2026", "BTC", "Bitcoin", "Entrada", "0,00012345", "350000,5", "43,21", "1,5", "BRL", "compra; mensal", "manual", "Ativa", "t1"}
	if strings.Join(row1, "|") != strings.Join(want1, "|") {
		t.Fatalf("linha 1:\n got %q\nwant %q", row1, want1)
	}
	if row2[1] != "ÉTH" || row2[2] != "Ethéreo Ção" || row2[3] != "Retirada" || row2[11] != "Cancelada" || row2[5] != "" {
		t.Fatalf("linha 2: %q", row2)
	}
	if row2[9] != "'=1+1 ação" {
		t.Fatalf("injeção de fórmula não neutralizada: %q", row2[9])
	}
}

func TestExportsWriteFilesWithWarning(t *testing.T) {
	e := newEnv(t)
	e.seed()

	rec := e.do("POST", "/settings/export/transactions", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("csv: %d %s", rec.Code, rec.Body)
	}
	csvPath := filepath.Join(workspace.ExportsPath(e.ws), "transactions-2026-12-09.csv")
	if _, err := os.Stat(csvPath); err != nil {
		t.Fatal(err)
	}
	page := e.do("GET", rec.Header().Get("Location"), nil).Body.String()
	if !strings.Contains(page, "não é protegido por senha") {
		t.Fatal("exportação sem aviso de arquivo em claro")
	}

	// Segunda exportação no mesmo dia não sobrescreve a primeira.
	e.do("POST", "/settings/export/transactions", nil)
	if _, err := os.Stat(filepath.Join(workspace.ExportsPath(e.ws), "transactions-2026-12-09-2.csv")); err != nil {
		t.Fatal(err)
	}

	if rec := e.do("POST", "/settings/export/dashboard", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("json: %d %s", rec.Code, rec.Body)
	}
	data, err := os.ReadFile(filepath.Join(workspace.ExportsPath(e.ws), "dashboard-2026-12-09.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		BaseCurrency string `json:"base_currency"`
		Dashboard    struct {
			Summary struct {
				TotalEntries     json.Number `json:"total_entries"`
				TransactionCount int         `json:"transaction_count"`
			} `json:"summary"`
		} `json:"dashboard"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Dashboard.Summary.TransactionCount != 1 || out.Dashboard.Summary.TotalEntries.String() != "43.21" {
		t.Fatalf("painel exportado: %+v", out.Dashboard.Summary)
	}
}

func TestBackupDeleteRestoreRoundTrip(t *testing.T) {
	e := newEnv(t)
	e.seed()

	rec := e.do("POST", "/settings/backup", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("backup: %d %s", rec.Code, rec.Body)
	}
	name := "backup-2026-12-09.vault.zip"
	if _, err := os.Stat(filepath.Join(workspace.BackupsPath(e.ws), name)); err != nil {
		t.Fatal(err)
	}
	cfg, _ := workspace.LoadWorkspaceConfig(e.ws)
	if cfg.LastBackupAt == "" {
		t.Fatal("last_backup_at não foi gravado")
	}
	if page := e.do("GET", "/settings", nil).Body.String(); !strings.Contains(page, name) || strings.Contains(page, "<strong>nunca</strong>") {
		t.Fatal("tela não lista o backup ou a data do último backup")
	}

	e.exec("DELETE FROM transactions")
	e.exec("DELETE FROM assets")

	// Sem confirmação: recusa e não mexe em nada.
	if rec := e.do("POST", "/settings/restore", url.Values{"file": {name}, "password": {pw}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("sem confirmação: %d", rec.Code)
	}
	// Arquivo fora da lista (path traversal) é recusado.
	if rec := e.do("POST", "/settings/restore", url.Values{"file": {"../bitdash.vault.zip"}, "password": {pw}, "confirm": {"1"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("arquivo fora da lista: %d", rec.Code)
	}
	if rec := e.do("POST", "/settings/restore", url.Values{"file": {name}, "password": {"errada-123"}, "confirm": {"1"}}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("senha errada: %d", rec.Code)
	}
	if e.count("transactions") != 0 {
		t.Fatal("restauração recusada alterou os dados")
	}

	rec = e.do("POST", "/settings/restore", url.Values{"file": {name}, "password": {pw}, "confirm": {"1"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("restaurar: %d %s", rec.Code, rec.Body)
	}
	if e.count("transactions") != 2 || e.count("assets") != 2 {
		t.Fatalf("restaurado: %d transações, %d ativos", e.count("transactions"), e.count("assets"))
	}
	var notes string
	e.v.DB().QueryRow("SELECT notes FROM transactions WHERE id = 't2'").Scan(&notes)
	if notes != "=1+1 ação" {
		t.Fatalf("registro diferente após restaurar: %q", notes)
	}
}

func TestSettingsPageRenders(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/settings", nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Configurações") || !strings.Contains(body, "Nenhum backup encontrado") {
		t.Fatalf("%d %s", rec.Code, body)
	}
}

func TestChangePasswordFlow(t *testing.T) {
	e := newEnv(t)
	const newPW = "nova-senha-456"
	post := func(cur, next, confirm string) int {
		return e.do("POST", "/settings/password", url.Values{"current": {cur}, "password": {next}, "confirm": {confirm}}).Code
	}

	if c := post("errada-1234", newPW, newPW); c != http.StatusUnauthorized {
		t.Fatalf("senha atual errada: %d", c)
	}
	if c := post(pw, newPW, "outra-coisa-1"); c != http.StatusBadRequest {
		t.Fatalf("confirmação diferente: %d", c)
	}
	if c := post(pw, "curta", "curta"); c != http.StatusBadRequest {
		t.Fatalf("senha fraca: %d", c)
	}
	if c := post(pw, newPW, newPW); c != http.StatusSeeOther {
		t.Fatalf("troca: %d", c)
	}
	if body := e.do("GET", "/settings/password?ok=password", nil).Body.String(); !strings.Contains(body, "Senha do cofre alterada") {
		t.Fatal("sem mensagem de sucesso")
	}

	if err := e.v.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := e.v.Open(pw); err == nil {
		t.Fatal("a senha antiga ainda abre o cofre")
	}
	if err := e.v.Open(newPW); err != nil {
		t.Fatalf("a senha nova não abre o cofre: %v", err)
	}
}

func TestSettingsSectionsMenu(t *testing.T) {
	e := newEnv(t)
	want := map[string]string{
		"/settings/backup":     "Fazer backup agora",
		"/settings/export":     "Exportar transações (CSV)",
		"/settings/password":   "Trocar senha",
		"/settings/appearance": "Seguir o sistema</span>",
	}
	for path, text := range want {
		rec := e.do("GET", path, nil)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, text) {
			t.Fatalf("%s: %d, sem %q", path, rec.Code, text)
		}
		if !strings.Contains(body, `href="`+path+`" aria-current="page"`) {
			t.Fatalf("%s: item do menu não marcado como atual", path)
		}
		// Cada seção mostra só o seu conteúdo.
		for other, otherText := range want {
			if other != path && strings.Contains(body, otherText) {
				t.Fatalf("%s mostra conteúdo de %s", path, other)
			}
		}
	}
	if rec := e.do("GET", "/settings/nao-existe", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("seção inexistente: %d", rec.Code)
	}
	// Ações voltam para a própria seção.
	if loc := e.do("POST", "/settings/backup", nil).Header().Get("Location"); !strings.HasPrefix(loc, "/settings/backup?ok=backup") {
		t.Fatalf("backup redireciona para %q", loc)
	}
	if loc := e.do("POST", "/settings/export/transactions", nil).Header().Get("Location"); !strings.HasPrefix(loc, "/settings/export?ok=csv") {
		t.Fatalf("exportação redireciona para %q", loc)
	}
}
