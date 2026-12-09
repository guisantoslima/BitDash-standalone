package web

import (
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/vault"
)

// Deps são as dependências compartilhadas pelos handlers.
type Deps struct {
	Logger   *slog.Logger
	Renderer *Renderer
	Vault    *vault.Vault
	// Static é o FS com a pasta "static" (normalmente web.FS).
	Static fs.FS
}

// Module registra rotas de um módulo (assets, transactions, dashboard...).
// Todas as rotas de um Module ficam atrás do cofre: só respondem com o cofre
// desbloqueado, e o handler obtém o banco com web.DB(r).
//
// Exemplo (em cmd/bitdash/main.go):
//
//	router := web.NewRouter(deps, assets.Routes(deps), transactions.Routes(deps))
type Module func(r chi.Router)

// NewRouter monta o router com middlewares globais, rotas públicas
// (/unlock, /healthz, /static) e o grupo protegido pelo cofre.
func NewRouter(d Deps, modules ...Module) http.Handler {
	r := chi.NewRouter()

	r.Use(LoggingMiddleware(d.Logger))
	r.Use(RecoverMiddleware(d.Logger))
	r.Use(LocalOnlyMiddleware)

	auth := NewAuth(d.Vault, d.Renderer, d.Logger)

	// Públicas
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		w.Write([]byte("ok"))
	})
	if staticFS, err := fs.Sub(d.Static, "static"); err == nil {
		r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	}
	r.Get("/setup-password", auth.HandleSetupPage)
	r.Post("/setup-password", auth.HandleSetup)
	r.Get("/unlock", auth.HandleUnlockPage)
	r.Post("/unlock", auth.HandleUnlock)

	// Protegidas pelo cofre: tudo que não está acima.
	r.Group(func(pr chi.Router) {
		pr.Use(auth.RequireUnlocked)

		pr.Post("/lock", auth.HandleLock)
		pr.Get("/api/settings/theme", handleGetTheme)
		pr.Post("/api/settings/theme", auth.handleSaveTheme)
		pr.Get("/", func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/dashboard", http.StatusSeeOther)
		})

		for _, m := range modules {
			m(pr)
		}

		// Placeholder até o módulo do dashboard (Sprint 3) registrar a rota.
		if !pr.Match(chi.NewRouteContext(), http.MethodGet, "/dashboard") {
			pr.Get("/dashboard", func(w http.ResponseWriter, req *http.Request) {
				if err := d.Renderer.Render(w, "dashboard/index.html", nil); err != nil {
					d.Logger.Error("render_failed", "error", err)
					http.Error(w, "Erro interno.", http.StatusInternalServerError)
				}
			})
		}
	})

	// Qualquer outra rota (ex: /assets antes do módulo existir) também fica
	// atrás do cofre: bloqueado redireciona para /unlock, aberto dá 404.
	r.NotFound(auth.RequireUnlocked(http.NotFoundHandler()).ServeHTTP)

	return r
}
