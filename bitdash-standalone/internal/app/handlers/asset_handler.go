package handlers

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/domain"
)

// AssetHandler atende as telas e a API de ativos.
type AssetHandler struct {
	s      ServicesFunc
	render Renderer
	logger *slog.Logger
}

func NewAssetHandler(s ServicesFunc, render Renderer, logger *slog.Logger) *AssetHandler {
	return &AssetHandler{s: s, render: render, logger: logger}
}

// Routes registra as rotas HTML (/assets) e JSON (/api/assets).
func (h *AssetHandler) Routes(r chi.Router) {
	r.Get("/assets", h.index)
	r.Get("/assets/new", h.newForm)
	r.Post("/assets", h.create)
	r.Get("/assets/{id}/edit", h.editForm)
	r.Post("/assets/{id}", h.update)
	r.Post("/assets/{id}/deactivate", h.deactivate)
	r.Post("/assets/{id}/reactivate", h.reactivate)

	r.Get("/api/assets", h.apiList)
	r.Post("/api/assets", h.apiCreate)
	r.Get("/api/assets/{id}", h.apiGet)
	r.Put("/api/assets/{id}", h.apiUpdate)
	r.Post("/api/assets/{id}/deactivate", h.apiDeactivate)
	r.Post("/api/assets/{id}/reactivate", h.apiReactivate)
}

var assetFiles = []string{"assets/index.html", "assets/form.html", "partials/ui.html"}

// AssetRow é uma linha da tabela de ativos, com o saldo atual.
type AssetRow struct {
	domain.Asset
	Position domain.Position
}

// AssetForm alimenta o formulário parcial de criação e edição.
type AssetForm struct {
	Show         bool
	Enter        bool // anima a entrada (só quando aberto pelo botão)
	Action       string
	Title        string
	Submit       string
	Symbol, Name string
	Errors       map[string]string
}

// AssetsPage alimenta a página e o painel de ativos.
type AssetsPage struct {
	Active          string
	Flash, Error    string
	IncludeInactive bool
	Rows            []AssetRow
	Form            AssetForm
}

func createForm() AssetForm {
	return AssetForm{Show: true, Action: "/assets", Title: "Novo ativo", Submit: "Cadastrar"}
}

func editForm(a domain.Asset) AssetForm {
	return AssetForm{Show: true, Action: "/assets/" + a.ID, Title: "Editar " + a.Symbol, Submit: "Salvar", Symbol: a.Symbol, Name: a.Name}
}

func includeInactive(r *http.Request) bool { return r.FormValue("inactive") == "1" }

func (h *AssetHandler) loadPage(r *http.Request) (AssetsPage, error) {
	page := AssetsPage{Active: "assets", IncludeInactive: includeInactive(r), Flash: flash(r)}
	assets, err := h.s(r).Assets.ListAssets(r.Context(), page.IncludeInactive)
	if err != nil {
		return page, err
	}
	positions, err := h.s(r).Transactions.Positions(r.Context())
	if err != nil {
		return page, err
	}
	byID := map[string]domain.Position{}
	for _, p := range positions {
		byID[p.AssetID] = p
	}
	for _, a := range assets {
		page.Rows = append(page.Rows, AssetRow{Asset: a, Position: byID[a.ID]})
	}
	return page, nil
}

// respond devolve o painel (HTMX) ou a página completa.
func (h *AssetHandler) respond(w http.ResponseWriter, r *http.Request, page AssetsPage) {
	if isHTMX(r) {
		renderOrLog(h.logger, w, h.render.RenderFragment(w, http.StatusOK, "assets-panel", page, assetFiles...))
		return
	}
	renderOrLog(h.logger, w, h.render.RenderPage(w, http.StatusOK, page, assetFiles...))
}

// afterAction responde a uma ação concluída: painel atualizado (HTMX) ou
// redirect com mensagem (navegação sem JavaScript).
func (h *AssetHandler) afterAction(w http.ResponseWriter, r *http.Request, ok string) {
	if !isHTMX(r) {
		target := "/assets?ok=" + ok
		if includeInactive(r) {
			target += "&inactive=1"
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

func (h *AssetHandler) index(w http.ResponseWriter, r *http.Request) {
	page, err := h.loadPage(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respond(w, r, page)
}

func (h *AssetHandler) showForm(w http.ResponseWriter, r *http.Request, form AssetForm) {
	form.Enter = true
	if isHTMX(r) {
		data := AssetsPage{IncludeInactive: includeInactive(r), Form: form}
		renderOrLog(h.logger, w, h.render.RenderFragment(w, http.StatusOK, "asset-form", data, assetFiles...))
		return
	}
	page, err := h.loadPage(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page.Form = form
	h.respond(w, r, page)
}

func (h *AssetHandler) newForm(w http.ResponseWriter, r *http.Request) {
	h.showForm(w, r, createForm())
}

func (h *AssetHandler) editForm(w http.ResponseWriter, r *http.Request) {
	a, err := h.s(r).Assets.GetAsset(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.showForm(w, r, editForm(a))
}

// formError mostra o painel com o formulário preenchido e os erros.
func (h *AssetHandler) formError(w http.ResponseWriter, r *http.Request, form AssetForm, err error) {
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
	form.Errors = fieldErrors(err)
	if form.Errors == nil && err == domain.ErrAssetSymbolTaken {
		form.Errors = map[string]string{"symbol": err.Error()}
	}
	page.Form = form
	h.respond(w, r, page)
}

func (h *AssetHandler) create(w http.ResponseWriter, r *http.Request) {
	in := dto.CreateAssetInput{Symbol: r.FormValue("symbol"), Name: r.FormValue("name")}
	if _, err := h.s(r).Assets.CreateAsset(r.Context(), in); err != nil {
		form := createForm()
		form.Symbol, form.Name = in.Symbol, in.Name
		h.formError(w, r, form, err)
		return
	}
	h.afterAction(w, r, "asset_created")
}

func (h *AssetHandler) update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	in := dto.UpdateAssetInput{Symbol: r.FormValue("symbol"), Name: r.FormValue("name")}
	if _, err := h.s(r).Assets.UpdateAsset(r.Context(), id, in); err != nil {
		a, gerr := h.s(r).Assets.GetAsset(r.Context(), id)
		if gerr != nil {
			h.fail(w, r, gerr)
			return
		}
		form := editForm(a)
		form.Symbol, form.Name = in.Symbol, in.Name
		h.formError(w, r, form, err)
		return
	}
	h.afterAction(w, r, "asset_updated")
}

func (h *AssetHandler) deactivate(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Assets.DeactivateAsset(r.Context(), chi.URLParam(r, "id")); err != nil {
		h.fail(w, r, err)
		return
	}
	h.afterAction(w, r, "asset_deactivated")
}

func (h *AssetHandler) reactivate(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Assets.ReactivateAsset(r.Context(), chi.URLParam(r, "id")); err != nil {
		h.fail(w, r, err)
		return
	}
	h.afterAction(w, r, "asset_reactivated")
}

func (h *AssetHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	failPage(h.render, h.logger, w, r, err)
}

// --- API JSON ---

func toAssetOutput(a domain.Asset) dto.AssetOutput {
	return dto.AssetOutput{
		ID: a.ID, Symbol: a.Symbol, Name: a.Name, IsActive: a.IsActive,
		CreatedAt: a.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt: a.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}

func (h *AssetHandler) apiList(w http.ResponseWriter, r *http.Request) {
	assets, err := h.s(r).Assets.ListAssets(r.Context(), r.URL.Query().Get("includeInactive") == "true")
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	out := make([]dto.AssetOutput, 0, len(assets))
	for _, a := range assets {
		out = append(out, toAssetOutput(a))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *AssetHandler) apiGet(w http.ResponseWriter, r *http.Request) {
	a, err := h.s(r).Assets.GetAsset(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toAssetOutput(a))
}

func (h *AssetHandler) apiCreate(w http.ResponseWriter, r *http.Request) {
	var in dto.CreateAssetInput
	if err := decodeJSON(r, &in); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	a, err := h.s(r).Assets.CreateAsset(r.Context(), in)
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toAssetOutput(a))
}

func (h *AssetHandler) apiUpdate(w http.ResponseWriter, r *http.Request) {
	var in dto.UpdateAssetInput
	if err := decodeJSON(r, &in); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	a, err := h.s(r).Assets.UpdateAsset(r.Context(), chi.URLParam(r, "id"), in)
	if err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toAssetOutput(a))
}

func (h *AssetHandler) apiDeactivate(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Assets.DeactivateAsset(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AssetHandler) apiReactivate(w http.ResponseWriter, r *http.Request) {
	if err := h.s(r).Assets.ReactivateAsset(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeAPIError(w, h.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
