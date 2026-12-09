package handlers

import (
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/app/repositories"
	"bitdash-standalone/internal/app/validators"
	"bitdash-standalone/internal/domain"
)

// TransactionHandler atende as telas e a API de transações.
type TransactionHandler struct {
	s      ServicesFunc
	render Renderer
	logger *slog.Logger
	now    func() time.Time
}

func NewTransactionHandler(s ServicesFunc, render Renderer, logger *slog.Logger) *TransactionHandler {
	return &TransactionHandler{s: s, render: render, logger: logger, now: time.Now}
}

func (h *TransactionHandler) Routes(r chi.Router) {
	r.Get("/transactions", h.index)
	r.Get("/transactions/new", h.newForm)
	r.Post("/transactions", h.create)
	r.Post("/transactions/{id}/cancel", h.cancel)

	r.Get("/api/transactions", h.apiList)
	r.Post("/api/transactions", h.apiCreate)
	r.Get("/api/transactions/{id}", h.apiGet)
	r.Post("/api/transactions/{id}/cancel", h.apiCancel)
	r.Get("/api/positions", h.apiPositions)
}

var transactionFiles = []string{"transactions/index.html", "transactions/form.html", "partials/ui.html"}

// TxFilters é o estado dos filtros da tela (campos f_*).
type TxFilters struct {
	Asset, Type, From, To string
	Canceled              bool
}

// Query devolve os filtros como query string, para links e redirects.
func (f TxFilters) Query() template.URL {
	return template.URL(f.query())
}

func (f TxFilters) query() string {
	v := url.Values{}
	for k, val := range map[string]string{"f_asset": f.Asset, "f_type": f.Type, "f_from": f.From, "f_to": f.To} {
		if val != "" {
			v.Set(k, val)
		}
	}
	if f.Canceled {
		v.Set("f_canceled", "1")
	}
	return v.Encode()
}

func (f TxFilters) Any() bool { return f.Asset != "" || f.Type != "" || f.From != "" || f.To != "" }

func readFilters(r *http.Request) TxFilters {
	return TxFilters{
		Asset: r.FormValue("f_asset"), Type: r.FormValue("f_type"),
		From: r.FormValue("f_from"), To: r.FormValue("f_to"), Canceled: r.FormValue("f_canceled") == "1",
	}
}

func (f TxFilters) toDTO() dto.TransactionFilter {
	out := dto.TransactionFilter{AssetID: f.Asset, IncludeCanceled: f.Canceled}
	if f.Type == string(domain.TransactionTypeEntry) || f.Type == string(domain.TransactionTypeWithdrawal) {
		out.TransactionType = f.Type
	}
	if t, ok := validators.ParseDate(f.From); ok {
		out.From = t
	}
	if t, ok := validators.ParseDate(f.To); ok {
		if len(f.To) == len("2006-01-02") {
			t = t.Add(24*time.Hour - time.Nanosecond) // até o fim do dia
		}
		out.To = t
	}
	return out
}

// TxForm alimenta o formulário parcial de nova transação.
type TxForm struct {
	Show   bool
	Enter  bool // anima a entrada (só quando aberto pelo botão)
	Input  dto.CreateTransactionInput
	Errors map[string]string
}

// TransactionsPage alimenta a página e o painel de transações.
type TransactionsPage struct {
	Active       string
	Flash, Error string
	Filters      TxFilters
	Assets       []domain.Asset // todos, para o filtro
	ActiveAssets []domain.Asset // só ativos, para o formulário
	Rows         []repositories.TransactionRow
	Form         TxForm
}

func (h *TransactionHandler) blankForm(r *http.Request) TxForm {
	typ := r.FormValue("type")
	if typ != string(domain.TransactionTypeWithdrawal) {
		typ = string(domain.TransactionTypeEntry)
	}
	return TxForm{Show: true, Input: dto.CreateTransactionInput{
		TransactionType: typ, TransactionDate: h.now().Format("2006-01-02T15:04"), AssetID: r.FormValue("asset"),
	}}
}

func (h *TransactionHandler) loadPage(r *http.Request) (TransactionsPage, error) {
	svc := h.s(r)
	page := TransactionsPage{Active: "transactions", Filters: readFilters(r), Flash: flash(r)}
	assets, err := svc.Assets.ListAssets(r.Context(), true)
	if err != nil {
		return page, err
	}
	page.Assets = assets
	for _, a := range assets {
		if a.IsActive {
			page.ActiveAssets = append(page.ActiveAssets, a)
		}
	}
	page.Rows, err = svc.Transactions.ListTransactions(r.Context(), page.Filters.toDTO())
	return page, err
}

func (h *TransactionHandler) respond(w http.ResponseWriter, r *http.Request, page TransactionsPage) {
	if isHTMX(r) {
		renderOrLog(h.logger, w, h.render.RenderFragment(w, http.StatusOK, "tx-panel", page, transactionFiles...))
		return
	}
	renderOrLog(h.logger, w, h.render.RenderPage(w, http.StatusOK, page, transactionFiles...))
}

func (h *TransactionHandler) afterAction(w http.ResponseWriter, r *http.Request, ok string) {
	if !isHTMX(r) {
		target := "/transactions?ok=" + ok
		if q := readFilters(r).query(); q != "" {
			target += "&" + q
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	page, err := h.loadPage(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page.Flash = flashMessages[ok]
	h.respond(w, r, page)
}

func (h *TransactionHandler) index(w http.ResponseWriter, r *http.Request) {
	page, err := h.loadPage(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respond(w, r, page)
}

func (h *TransactionHandler) newForm(w http.ResponseWriter, r *http.Request) {
	page, err := h.loadPage(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page.Form = h.blankForm(r)
	page.Form.Enter = true
	if isHTMX(r) {
		renderOrLog(h.logger, w, h.render.RenderFragment(w, http.StatusOK, "tx-form", page, transactionFiles...))
		return
	}
	h.respond(w, r, page)
}

func formInput(r *http.Request) dto.CreateTransactionInput {
	return dto.CreateTransactionInput{
		AssetID: r.FormValue("asset_id"), TransactionType: r.FormValue("transaction_type"),
		TransactionDate: r.FormValue("transaction_date"), Quantity: r.FormValue("quantity"),
		UnitPrice: r.FormValue("unit_price"), TotalValue: r.FormValue("total_value"),
		FeeAmount: r.FormValue("fee_amount"), FeeCurrency: r.FormValue("fee_currency"),
		Notes: r.FormValue("notes"), Source: r.FormValue("source"),
	}
}

func (h *TransactionHandler) create(w http.ResponseWriter, r *http.Request) {
	in := formInput(r)
	if _, err := h.s(r).Transactions.CreateTransaction(r.Context(), in); err != nil {
		if statusFor(err) == http.StatusInternalServerError {
			h.fail(w, r, err)
			return
		}
		page, lerr := h.loadPage(r)
		if lerr != nil {
			h.fail(w, r, lerr)
			return
		}
		page.Flash = ""
		page.Error = userMessage(err)
		page.Form = TxForm{Show: true, Input: in, Errors: fieldErrors(err)}
		if page.Form.Errors == nil {
			switch err {
			case domain.ErrInsufficientBalance:
				page.Form.Errors = map[string]string{"quantity": err.Error()}
			case domain.ErrAssetInactive, domain.ErrAssetNotFound:
				page.Form.Errors = map[string]string{"asset_id": err.Error()}
			}
		}
		h.respond(w, r, page)
		return
	}
	h.afterAction(w, r, "transaction_created")
}

func (h *TransactionHandler) cancel(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Transactions.CancelTransaction(r.Context(), chi.URLParam(r, "id")); err != nil {
		if statusFor(err) == http.StatusInternalServerError || !isHTMX(r) {
			h.fail(w, r, err)
			return
		}
		page, lerr := h.loadPage(r)
		if lerr != nil {
			h.fail(w, r, lerr)
			return
		}
		page.Flash = ""
		page.Error = userMessage(err)
		h.respond(w, r, page)
		return
	}
	h.afterAction(w, r, "transaction_canceled")
}

func (h *TransactionHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	failPage(h.render, h.logger, w, r, err)
}

// --- API JSON ---

func (h *TransactionHandler) apiList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := TxFilters{Asset: q.Get("asset_id"), Type: q.Get("type"), From: q.Get("from"), To: q.Get("to"),
		Canceled: q.Get("includeCanceled") == "true"}
	rows, err := h.s(r).Transactions.ListTransactions(r.Context(), f.toDTO())
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	if rows == nil {
		rows = []repositories.TransactionRow{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (h *TransactionHandler) apiGet(w http.ResponseWriter, r *http.Request) {
	row, err := h.s(r).Transactions.GetTransaction(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (h *TransactionHandler) apiCreate(w http.ResponseWriter, r *http.Request) {
	var in dto.CreateTransactionInput
	if err := decodeJSON(r, &in); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	t, err := h.s(r).Transactions.CreateTransaction(r.Context(), in)
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (h *TransactionHandler) apiCancel(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Transactions.CancelTransaction(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *TransactionHandler) apiPositions(w http.ResponseWriter, r *http.Request) {
	ps, err := h.s(r).Transactions.Positions(r.Context())
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	if ps == nil {
		ps = []domain.Position{}
	}
	writeJSON(w, http.StatusOK, ps)
}
