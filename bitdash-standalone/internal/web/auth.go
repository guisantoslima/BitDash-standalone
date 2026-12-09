package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitdash-standalone/internal/vault"
)

const sessionCookie = "bitdash_session"

type dbCtxKey struct{}

// DB retorna o banco do cofre desbloqueado para a requisição atual.
// Só é válido em rotas protegidas (registradas via Module), onde
// RequireUnlocked garante que nunca é nil.
func DB(r *http.Request) *sql.DB {
	db, _ := r.Context().Value(dbCtxKey{}).(*sql.DB)
	return db
}

// Auth cuida da tela de desbloqueio e da sessão do navegador.
//
// O cofre é desbloqueado para o processo inteiro, mas cada requisição
// protegida também precisa do cookie de sessão emitido no desbloqueio, para
// que outros programas/sites que acessem 127.0.0.1 não leiam os dados.
type Auth struct {
	vault    *vault.Vault
	renderer *Renderer
	logger   *slog.Logger

	mu          sync.Mutex
	token       string
	failures    int
	lastFailure time.Time
	now         func() time.Time
}

func NewAuth(v *vault.Vault, r *Renderer, logger *slog.Logger) *Auth {
	return &Auth{vault: v, renderer: r, logger: logger, now: time.Now}
}

func (a *Auth) validSession(r *http.Request) bool {
	if !a.vault.IsUnlocked() {
		return false
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.token)) == 1
}

// RequireUnlocked bloqueia o acesso enquanto o cofre estiver fechado ou sem
// sessão válida, e injeta o *sql.DB no contexto (ver DB).
//   - /api/* e requisições HTMX: 401 (HTMX recebe HX-Redirect)
//   - demais páginas: 303 para /unlock (ou /setup-password sem cofre)
func (a *Auth) RequireUnlocked(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		db := a.vault.DB()
		if db == nil || !a.validSession(r) {
			target := a.entryPath()
			switch {
			case r.Header.Get("HX-Request") == "true":
				w.Header().Set("HX-Redirect", target)
				w.WriteHeader(http.StatusUnauthorized)
			case strings.HasPrefix(r.URL.Path, "/api/"):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"error":"cofre bloqueado"}`))
			default:
				http.Redirect(w, r, target, http.StatusSeeOther)
			}
			return
		}
		a.vault.Touch()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), dbCtxKey{}, db)))
	})
}

// entryPath é a tela de entrada: criar senha (sem cofre) ou desbloquear.
func (a *Auth) entryPath() string {
	if a.vault.Exists() {
		return "/unlock"
	}
	return "/setup-password"
}

// SettingBaseCurrency é a chave em app_settings com a moeda base escolhida
// na primeira abertura. Leia com BaseCurrency(web.DB(r)).
const SettingBaseCurrency = "base_currency"

// BaseCurrencies são as moedas base aceitas no piloto. Na criação do cofre
// nenhuma vem marcada (#42); BRL é só o valor de leitura quando não há escolha salva.
var BaseCurrencies = []string{"BRL", "USD", "EUR"}

// BaseCurrency devolve a moeda base salva, ou BRL se não houver.
func BaseCurrency(db *sql.DB) string {
	var c string
	if err := db.QueryRow("SELECT value FROM app_settings WHERE key = ?", SettingBaseCurrency).Scan(&c); err != nil || !validCurrency(c) {
		return BaseCurrencies[0]
	}
	return c
}

func validCurrency(c string) bool {
	for _, x := range BaseCurrencies {
		if x == c {
			return true
		}
	}
	return false
}

func saveBaseCurrency(db *sql.DB, c string) error {
	_, err := db.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, datetime('now'))
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, SettingBaseCurrency, c)
	return err
}

type authPage struct {
	Currencies []string
	FirstRun   bool
	HasLegacy  bool
	Recovery   bool
	MinLen     int
	Error      string
}

func (a *Auth) render(w http.ResponseWriter, r *http.Request, status int, firstRun bool, errMsg string) {
	// HTMX: devolve só a mensagem de erro, sem recarregar a página.
	if r.Header.Get("HX-Request") == "true" && errMsg != "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<p class="bd-alert-error" role="alert">` + template.HTMLEscapeString(errMsg) + `</p>`))
		return
	}
	data := authPage{
		Currencies: BaseCurrencies,
		FirstRun:   firstRun,
		HasLegacy:  a.vault.HasLegacyDB(),
		Recovery:   !firstRun && a.vault.HasPendingRecovery(),
		MinLen:     vault.MinPasswordLen,
		Error:      errMsg,
	}
	if err := a.renderer.RenderStatus(w, status, "auth/unlock.html", data); err != nil {
		a.logger.Error("render_failed", "page", "auth/unlock.html", "error", err)
		http.Error(w, "Erro interno.", http.StatusInternalServerError)
	}
}

// HandleSetupPage: GET /setup-password (primeira execução).
func (a *Auth) HandleSetupPage(w http.ResponseWriter, r *http.Request) {
	if a.vault.Exists() {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}
	a.render(w, r, http.StatusOK, true, "")
}

// HandleSetup: POST /setup-password
func (a *Auth) HandleSetup(w http.ResponseWriter, r *http.Request) {
	if a.vault.Exists() {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}
	password := r.PostFormValue("password")
	currency := r.PostFormValue("currency")
	if !validCurrency(currency) {
		a.render(w, r, http.StatusBadRequest, true, "Escolha a moeda base: "+strings.Join(BaseCurrencies, ", ")+".")
		return
	}
	if password != r.PostFormValue("confirm") {
		a.render(w, r, http.StatusBadRequest, true, "As senhas não conferem.")
		return
	}
	switch err := a.vault.Create(password); {
	case err == nil:
		if err := saveBaseCurrency(a.vault.DB(), currency); err != nil {
			a.logger.Error("save_base_currency_failed", "error", err)
		} else if err := a.vault.Save(); err != nil {
			a.logger.Error("vault_save_failed", "error", err)
		}
		a.logger.Info("base_currency_set", "currency", currency)
		a.startSession(w, r, false)
	case errors.Is(err, vault.ErrWeakPassword):
		a.render(w, r, http.StatusBadRequest, true, "A senha precisa ter pelo menos "+strconv.Itoa(vault.MinPasswordLen)+" caracteres.")
	default:
		a.logger.Error("vault_create_failed", "error", err)
		a.render(w, r, http.StatusInternalServerError, true, "Não foi possível criar o cofre. Verifique os logs.")
	}
}

// HandleUnlockPage: GET /unlock
func (a *Auth) HandleUnlockPage(w http.ResponseWriter, r *http.Request) {
	if !a.vault.Exists() {
		http.Redirect(w, r, "/setup-password", http.StatusSeeOther)
		return
	}
	if a.validSession(r) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	a.render(w, r, http.StatusOK, false, "")
}

// HandleUnlock: POST /unlock
func (a *Auth) HandleUnlock(w http.ResponseWriter, r *http.Request) {
	if !a.vault.Exists() {
		http.Redirect(w, r, "/setup-password", http.StatusSeeOther)
		return
	}
	if wait := a.throttle(); wait > 0 {
		a.render(w, r, http.StatusTooManyRequests, false,
			"Muitas tentativas erradas. Aguarde "+strconv.Itoa(int(wait.Seconds()+0.999))+" s e tente de novo.")
		return
	}

	wasUnlocked := a.vault.IsUnlocked()
	switch err := a.vault.Open(r.PostFormValue("password")); {
	case err == nil:
		a.recordAttempt(true)
		a.startSession(w, r, wasUnlocked)
	case errors.Is(err, vault.ErrVaultWrongPassword):
		a.recordAttempt(false)
		a.render(w, r, http.StatusUnauthorized, false, "Senha incorreta.")
	case errors.Is(err, vault.ErrVaultCorrupted):
		a.logger.Error("vault_open_failed", "error", err)
		a.render(w, r, http.StatusInternalServerError, false, "O arquivo do cofre está corrompido. Ele não foi alterado; restaure o .bak se houver.")
	default:
		a.logger.Error("vault_open_failed", "error", err)
		a.render(w, r, http.StatusInternalServerError, false, "Não foi possível abrir o cofre. Verifique os logs.")
	}
}

// Limite de tentativas: após maxFailures erros seguidos, espera lockoutWait.
const (
	maxFailures = 5
	lockoutWait = 30 * time.Second
)

func (a *Auth) throttle() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failures < maxFailures {
		return 0
	}
	return a.lastFailure.Add(lockoutWait).Sub(a.now())
}

func (a *Auth) recordAttempt(ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ok {
		a.failures = 0
		return
	}
	if a.failures >= maxFailures {
		a.failures = 0 // a espera já passou: novo ciclo de 5 tentativas
	}
	a.failures++
	a.lastFailure = a.now()
}

// startSession emite o cookie de sessão e manda para o dashboard.
func (a *Auth) startSession(w http.ResponseWriter, r *http.Request, keepToken bool) {
	a.mu.Lock()
	if !keepToken || a.token == "" {
		a.token = newToken()
	}
	token := a.token
	a.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/dashboard")
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// HandleLock: POST /lock (rota protegida). Sela o cofre.
func (a *Auth) HandleLock(w http.ResponseWriter, r *http.Request) {
	if err := a.vault.Seal(); err != nil {
		a.logger.Error("vault_seal_failed", "error", err)
		http.Error(w, "Falha ao gravar o cofre. Os dados continuam abertos; verifique os logs.", http.StatusInternalServerError)
		return
	}
	a.mu.Lock()
	a.token = ""
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/unlock")
		return
	}
	http.Redirect(w, r, "/unlock", http.StatusSeeOther)
}

// LocalOnlyMiddleware recusa requisições cujo Host não seja local (proteção
// contra DNS rebinding) e POST/PUT/DELETE vindos de outra origem (CSRF).
func LocalOnlyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			http.Error(w, "Host não permitido.", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					http.Error(w, "Origem não permitida.", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
