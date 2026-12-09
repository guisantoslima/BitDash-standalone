package web

import (
	"bytes"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	_ "modernc.org/sqlite"

	webassets "bitdash-standalone/web"

	"bitdash-standalone/internal/vault"
)

const pw = "senha-forte-123"

type harness struct {
	t      *testing.T
	h      http.Handler
	v      *vault.Vault
	cookie *http.Cookie
	logBuf *bytes.Buffer
}

func newHarness(t *testing.T, modules ...Module) *harness {
	t.Helper()
	ws := t.TempDir()
	logBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logBuf, nil))
	v := vault.New(vault.Options{
		VaultPath: filepath.Join(ws, "bitdash.vault.zip"),
		TempDir:   filepath.Join(ws, "temp"),
		OpenDB: func(p string) (*sql.DB, error) {
			db, err := sql.Open("sqlite", "file:"+p)
			if err == nil {
				_, err = db.Exec("CREATE TABLE IF NOT EXISTS app_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL)")
			}
			return db, err
		},
		Logger: logger,
	})
	t.Cleanup(func() { v.Seal() })
	h := NewRouter(Deps{Logger: logger, Renderer: NewRenderer(webassets.FS), Vault: v, Static: webassets.FS}, modules...)
	return &harness{t: t, h: h, v: v, logBuf: logBuf}
}

func (hs *harness) do(method, path string, form url.Values, hx bool) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	if hs.cookie != nil {
		req.AddCookie(hs.cookie)
	}
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			hs.cookie = c
		}
	}
	return rec
}

func (hs *harness) setup() {
	rec := hs.do("POST", "/setup-password", url.Values{"password": {pw}, "confirm": {pw}, "currency": {"USD"}}, false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		hs.t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBaseLayoutRendersHead(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := NewRenderer(webassets.FS).Render(rec, "dashboard/index.html", nil); err != nil {
		t.Fatal(err)
	}
	html := rec.Body.String()
	for _, want := range []string{"<!DOCTYPE html>", "<head>", `charset="UTF-8"`, "<title>", `src="/static/js/htmx.min.js"`, "/static/css/base.css"} {
		if !strings.Contains(html, want) {
			t.Errorf("layout sem %q", want)
		}
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		t.Error("layout não pode carregar recursos externos")
	}
}

func TestStaticServed(t *testing.T) {
	hs := newHarness(t)
	for _, p := range []string{"/static/js/htmx.min.js", "/static/css/base.css"} {
		if rec := hs.do("GET", p, nil, false); rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

func TestLockedRoutes(t *testing.T) {
	hs := newHarness(t, func(r chi.Router) {
		r.Get("/assets", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("dados")) })
		r.Get("/api/assets", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("dados")) })
	})

	// Sem cofre: vai para a criação de senha.
	if rec := hs.do("GET", "/assets", nil, false); rec.Code != 303 || rec.Header().Get("Location") != "/setup-password" {
		t.Fatalf("sem cofre: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	hs.setup()
	if rec := hs.do("GET", "/assets", nil, false); rec.Code != 200 || rec.Body.String() != "dados" {
		t.Fatalf("aberto: %d", rec.Code)
	}
	if rec := hs.do("GET", "/", nil, false); rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("/ deveria ir para /dashboard")
	}
	if rec := hs.do("GET", "/dashboard", nil, false); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Bloquear") {
		t.Fatalf("dashboard: %d", rec.Code)
	}

	// Bloquear sela o cofre e volta para /unlock.
	if rec := hs.do("POST", "/lock", nil, false); rec.Code != 303 || rec.Header().Get("Location") != "/unlock" {
		t.Fatalf("lock: %d", rec.Code)
	}
	if hs.v.IsUnlocked() {
		t.Fatal("deveria estar selado")
	}
	if rec := hs.do("GET", "/assets", nil, false); rec.Code != 303 || rec.Header().Get("Location") != "/unlock" {
		t.Fatalf("bloqueado /assets: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := hs.do("GET", "/api/assets", nil, false); rec.Code != 401 || strings.Contains(rec.Body.String(), "dados") {
		t.Fatalf("bloqueado /api/assets: %d", rec.Code)
	}
	if rec := hs.do("GET", "/qualquer-coisa", nil, false); rec.Code != 303 {
		t.Fatalf("rota desconhecida bloqueada: %d", rec.Code)
	}
	if rec := hs.do("GET", "/healthz", nil, false); rec.Code != 200 {
		t.Fatalf("healthz: %d", rec.Code)
	}
}

func TestSessionCookieRequired(t *testing.T) {
	hs := newHarness(t)
	hs.setup()
	hs.cookie = nil // outro programa local, sem o cookie
	if rec := hs.do("GET", "/dashboard", nil, false); rec.Code != 303 {
		t.Fatalf("sem cookie deveria redirecionar: %d", rec.Code)
	}
}

func TestSetupValidation(t *testing.T) {
	hs := newHarness(t)
	if rec := hs.do("GET", "/unlock", nil, false); rec.Header().Get("Location") != "/setup-password" {
		t.Fatal("sem cofre, /unlock deveria ir para /setup-password")
	}
	rec := hs.do("GET", "/setup-password", nil, false)
	if !strings.Contains(rec.Body.String(), "Não há recuperação de senha") {
		t.Fatal("tela de criação sem aviso de recuperação")
	}
	if strings.Contains(rec.Body.String(), `action="/lock"`) {
		t.Fatal("tela de senha não deve ter o botão Bloquear")
	}
	rec = hs.do("POST", "/setup-password", url.Values{"password": {"1234567"}, "confirm": {"1234567"}, "currency": {"BRL"}}, true)
	if !strings.Contains(rec.Body.String(), "pelo menos 8") || hs.v.Exists() {
		t.Fatalf("senha curta aceita: %s", rec.Body.String())
	}
	rec = hs.do("POST", "/setup-password", url.Values{"password": {pw}, "confirm": {pw + "x"}, "currency": {"BRL"}}, true)
	if !strings.Contains(rec.Body.String(), "não conferem") || hs.v.Exists() {
		t.Fatalf("confirmação diferente aceita: %s", rec.Body.String())
	}
}

func TestWrongPasswordHTMXAndThrottle(t *testing.T) {
	hs := newHarness(t)
	hs.setup()
	hs.do("POST", "/lock", nil, false)

	// A Auth real está dentro do router; usamos um relógio controlado via
	// uma nova Auth para não esperar 30 s de verdade.
	now := time.Now()
	auth := NewAuth(hs.v, NewRenderer(webassets.FS), slog.New(slog.NewTextHandler(io.Discard, nil)))
	auth.now = func() time.Time { return now }
	r := chi.NewRouter()
	r.Post("/unlock", auth.HandleUnlock)
	post := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/unlock", strings.NewReader(url.Values{"password": {p}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	rec := post("errada-errada")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Senha incorreta") || strings.Contains(body, "<html") {
		t.Fatalf("HTMX deveria receber só o fragmento de erro: %d %q", rec.Code, body)
	}
	for i := 0; i < 4; i++ {
		post("errada-errada")
	}
	if rec := post(pw); !strings.Contains(rec.Body.String(), "Aguarde") || hs.v.IsUnlocked() {
		t.Fatalf("6ª tentativa deveria esperar 30 s: %q", rec.Body.String())
	}
	now = now.Add(31 * time.Second)
	if rec := post(pw); rec.Header().Get("HX-Redirect") != "/dashboard" {
		t.Fatalf("após a espera deveria abrir: %q", rec.Body.String())
	}
}

func TestPasswordNeverLogged(t *testing.T) {
	hs := newHarness(t)
	hs.h = LoggingMiddleware(slog.New(slog.NewJSONHandler(hs.logBuf, nil)))(hs.h)
	hs.setup()
	hs.do("POST", "/lock", nil, false)
	hs.do("POST", "/unlock", url.Values{"password": {"errada-errada"}}, false)
	hs.do("POST", "/unlock", url.Values{"password": {pw}}, false)
	logs := hs.logBuf.String()
	if strings.Contains(logs, pw) || strings.Contains(logs, "errada-errada") {
		t.Fatal("senha apareceu no log")
	}
	for _, ev := range []string{"vault_created", "vault_sealed", "vault_unlocked"} {
		if !strings.Contains(logs, ev) {
			t.Errorf("log sem evento %s", ev)
		}
	}
}

func TestLocalOnly(t *testing.T) {
	hs := newHarness(t)
	req := httptest.NewRequest("GET", "http://evil.example/healthz", nil)
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("Host externo deveria dar 403: %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "http://127.0.0.1:8080/unlock", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	hs.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("POST de outra origem deveria dar 403: %d", rec.Code)
	}
}

func TestBaseCurrencyChosenOnSetup(t *testing.T) {
	hs := newHarness(t)
	rec := hs.do("GET", "/setup-password", nil, false)
	for _, c := range []string{"BRL", "USD", "EUR"} {
		if !strings.Contains(rec.Body.String(), `value="`+c+`"`) {
			t.Errorf("tela de criação sem a moeda %s", c)
		}
	}
	// #42: nenhuma moeda vem pré-marcada; o grupo é obrigatório.
	if strings.Contains(rec.Body.String(), "checked") {
		t.Error("tela de criação não deveria trazer moeda pré-marcada")
	}
	if !strings.Contains(rec.Body.String(), `name="currency" value="BRL" required`) {
		t.Error("grupo de moeda deveria ser obrigatório")
	}
	// Sem moeda: recusa com 400 e não cria o cofre.
	rec = hs.do("POST", "/setup-password", url.Values{"password": {pw}, "confirm": {pw}}, false)
	if rec.Code != http.StatusBadRequest || hs.v.Exists() {
		t.Fatalf("criação sem moeda deveria dar 400: %d", rec.Code)
	}
	rec = hs.do("POST", "/setup-password", url.Values{"password": {pw}, "confirm": {pw}, "currency": {"JPY"}}, true)
	if !strings.Contains(rec.Body.String(), "moeda base") || hs.v.Exists() {
		t.Fatalf("moeda inválida aceita: %s", rec.Body.String())
	}
	hs.setup() // escolhe USD
	if got := BaseCurrency(hs.v.DB()); got != "USD" {
		t.Fatalf("moeda = %s, quer USD", got)
	}
	// Persistida no cofre: sobrevive a selar e abrir de novo.
	hs.do("POST", "/lock", nil, false)
	hs.do("POST", "/unlock", url.Values{"password": {pw}}, false)
	if got := BaseCurrency(hs.v.DB()); got != "USD" {
		t.Fatalf("após reabrir, moeda = %s", got)
	}
}

func TestThemeSetting(t *testing.T) {
	hs := newHarness(t)

	// Bloqueado: a API não responde (o tema vale só pelo localStorage).
	if rec := hs.do("GET", "/api/settings/theme", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bloqueado: %d", rec.Code)
	}
	// Tela de desbloqueio também tem o seletor e o script anti-flash.
	page := hs.do("GET", "/setup-password", nil, false).Body.String()
	for _, want := range []string{`data-theme-choice="light"`, `data-theme-choice="dark"`, `data-theme-choice="system"`, `aria-label="Tema"`, "bitdash.theme", "/static/js/theme.js"} {
		if !strings.Contains(page, want) {
			t.Errorf("tela de criação sem %q", want)
		}
	}

	hs.setup()
	get := func() string {
		rec := hs.do("GET", "/api/settings/theme", nil, false)
		if rec.Code != 200 {
			t.Fatalf("GET tema: %d", rec.Code)
		}
		return rec.Body.String()
	}
	if got := get(); !strings.Contains(got, `"theme":"system"`) {
		t.Fatalf("padrão = %s, quer system", got)
	}
	if rec := hs.do("POST", "/api/settings/theme", url.Values{"theme": {"dark"}}, false); rec.Code != http.StatusNoContent {
		t.Fatalf("POST dark: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hs.do("POST", "/api/settings/theme", url.Values{"theme": {"roxo"}}, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("tema inválido aceito: %d", rec.Code)
	}
	// Persistido no cofre: sobrevive a fechar e reabrir.
	hs.do("POST", "/lock", nil, false)
	hs.do("POST", "/unlock", url.Values{"password": {pw}}, false)
	if got := get(); !strings.Contains(got, `"theme":"dark"`) {
		t.Fatalf("após reabrir = %s, quer dark", got)
	}
	// Valor inválido gravado direto no banco cai em "system".
	if _, err := hs.v.DB().Exec(`UPDATE app_settings SET value = 'xyz' WHERE key = 'theme'`); err != nil {
		t.Fatal(err)
	}
	if got := Theme(hs.v.DB()); got != ThemeSystem {
		t.Fatalf("inválido = %s, quer system", got)
	}
}

func TestThemeStatic(t *testing.T) {
	hs := newHarness(t)
	if rec := hs.do("GET", "/static/js/theme.js", nil, false); rec.Code != 200 || !strings.Contains(rec.Body.String(), "bd:themechange") {
		t.Fatalf("theme.js: %d", rec.Code)
	}
}
