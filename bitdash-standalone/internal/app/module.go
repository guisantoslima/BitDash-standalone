// Package app monta os módulos de cadastro (ativos e transações) para o router.
package app

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/app/handlers"
	"bitdash-standalone/internal/app/repositories"
	"bitdash-standalone/internal/app/services"
)

// DBFunc devolve o banco da requisição (com o cofre: web.DB).
type DBFunc func(r *http.Request) *sql.DB

// NewServices monta repositórios e serviços sobre um banco.
func NewServices(db *sql.DB) handlers.Services {
	assets := repositories.NewAssetRepository(db)
	txs := repositories.NewTransactionRepository(db)
	return handlers.Services{
		Assets:       services.NewAssetService(assets),
		Transactions: services.NewTransactionService(assets, txs),
	}
}

// NewModule devolve a função que registra /assets, /transactions e /api/*.
func NewModule(dbFor DBFunc, render handlers.Renderer, logger *slog.Logger) func(r chi.Router) {
	svc := func(r *http.Request) handlers.Services { return NewServices(dbFor(r)) }
	assets := handlers.NewAssetHandler(svc, render, logger)
	txs := handlers.NewTransactionHandler(svc, render, logger)
	return func(r chi.Router) {
		assets.Routes(r)
		txs.Routes(r)
	}
}
