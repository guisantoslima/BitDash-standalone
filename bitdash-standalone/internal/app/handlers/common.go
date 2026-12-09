// Package handlers expõe as telas HTML (HTMX) e a API JSON dos módulos de
// ativos e movimentações.
package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"bitdash-standalone/internal/app/services"
	"bitdash-standalone/internal/app/validators"
	"bitdash-standalone/internal/domain"
)

// Services são os serviços montados para uma requisição. O banco só existe
// depois que o cofre é desbloqueado, por isso nada guarda *sql.DB no startup.
type Services struct {
	Assets       *services.AssetService
	Transactions *services.TransactionService
}

// ServicesFunc devolve os serviços ligados ao banco da requisição.
type ServicesFunc func(r *http.Request) Services

// Renderer é implementado por web.Renderer.
type Renderer interface {
	RenderPage(w http.ResponseWriter, status int, data any, files ...string) error
	RenderFragment(w http.ResponseWriter, status int, name string, data any, files ...string) error
}

// Flash são mensagens de sucesso exibidas após um redirect (?ok=...).
var flashMessages = map[string]string{
	"asset_created":        "Ativo cadastrado.",
	"asset_updated":        "Ativo atualizado.",
	"asset_deactivated":    "Ativo inativado. Ele continua no histórico.",
	"asset_reactivated":    "Ativo reativado.",
	"transaction_created":  "Transação registrada.",
	"transaction_canceled": "Transação cancelada. Ela continua no histórico.",
}

func flash(r *http.Request) string { return flashMessages[r.URL.Query().Get("ok")] }

// statusFor mapeia erros de domínio para status HTTP.
func statusFor(err error) int {
	if _, ok := validators.AsValidationError(err); ok {
		return http.StatusBadRequest
	}
	switch {
	case errors.Is(err, domain.ErrAssetNotFound), errors.Is(err, domain.ErrTransactionNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrAssetSymbolTaken), errors.Is(err, domain.ErrAssetHasTransactions):
		return http.StatusConflict
	case errors.Is(err, domain.ErrInvalidAssetInput), errors.Is(err, domain.ErrInvalidTransactionInput),
		errors.Is(err, domain.ErrInvalidTransactionType), errors.Is(err, domain.ErrInvalidQuantity):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrInsufficientBalance), errors.Is(err, domain.ErrAssetInactive),
		errors.Is(err, domain.ErrTransactionCanceled):
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

// userMessage devolve uma mensagem amigável; erros internos não vazam detalhes.
func userMessage(err error) string {
	if statusFor(err) == http.StatusInternalServerError {
		return "Erro interno. Verifique os logs."
	}
	if _, ok := validators.AsValidationError(err); ok {
		return "Corrija os campos destacados."
	}
	return err.Error()
}

func fieldErrors(err error) map[string]string {
	if ve, ok := validators.AsValidationError(err); ok {
		return ve.Fields
	}
	return nil
}

type apiError struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, logger *slog.Logger, err error) {
	status := statusFor(err)
	if status == http.StatusInternalServerError {
		logger.Error("api_error", "error", err)
	}
	writeJSON(w, status, apiError{Error: userMessage(err), Fields: fieldErrors(err)})
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &validators.ValidationError{Fields: map[string]string{"body": "JSON inválido: " + err.Error()}}
	}
	return nil
}

func renderOrLog(logger *slog.Logger, w http.ResponseWriter, err error) {
	if err != nil {
		logger.Error("render_failed", "error", err)
		http.Error(w, "Erro interno. Verifique os logs.", http.StatusInternalServerError)
	}
}

// isHTMX indica uma requisição feita pelo HTMX (resposta deve ser parcial).
func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Boosted") != "true"
}

func failPage(render Renderer, logger *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	status := statusFor(err)
	if status == http.StatusInternalServerError {
		logger.Error("request_failed", "error", err)
	}
	data := struct{ Active, Error string }{Error: userMessage(err)}
	if isHTMX(r) {
		// Mostra o erro no lugar do painel, sem trocar a página toda.
		w.Header().Set("HX-Reswap", "innerHTML")
		renderOrLog(logger, w, render.RenderFragment(w, http.StatusOK, "error-box", data, "errors/error.html"))
		return
	}
	renderOrLog(logger, w, render.RenderPage(w, status, data, "errors/error.html"))
}
