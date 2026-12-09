package dashboard

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
)

// Renderer é o pedaço do web.Renderer que o painel usa.
type Renderer interface {
	Render(w http.ResponseWriter, page string, data any) error
}

// Handler serve GET /dashboard (#36) e GET /api/dashboard (#35).
type Handler struct {
	db       func(*http.Request) *sql.DB
	renderer Renderer
	logger   *slog.Logger
	now      func() time.Time
}

// NewHandler cria o handler. `db` devolve o banco da requisição (o cofre só
// abre o banco depois do desbloqueio, então ele não é fixo no startup).
func NewHandler(db func(*http.Request) *sql.DB, renderer Renderer, logger *slog.Logger) *Handler {
	return &Handler{db: db, renderer: renderer, logger: logger, now: time.Now}
}

// Register adiciona as rotas do painel (assinatura de web.Module).
func (h *Handler) Register(r chi.Router) {
	r.Get("/dashboard", h.page)
	r.Get("/api/dashboard", h.api)
}

func (h *Handler) source(r *http.Request) SQLSource { return SQLSource{DB: h.db(r)} }

func (h *Handler) today() time.Time { return dateOnly(h.now()) }

// GET /api/dashboard?from=AAAA-MM-DD&to=AAAA-MM-DD
// `from` ausente = desde a primeira transação; `to` ausente = hoje.
func (h *Handler) api(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to := h.today()
	var from time.Time
	var err error
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(dateLayout, v); err != nil {
			writeJSONError(w, http.StatusBadRequest, "parâmetro 'to' inválido, use AAAA-MM-DD")
			return
		}
	}
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(dateLayout, v); err != nil {
			writeJSONError(w, http.StatusBadRequest, "parâmetro 'from' inválido, use AAAA-MM-DD")
			return
		}
	}
	if !from.IsZero() && from.After(to) {
		writeJSONError(w, http.StatusBadRequest, "'from' deve ser anterior ou igual a 'to'")
		return
	}

	payload, err := Service{Source: h.source(r)}.Summary(r.Context(), from, to)
	if err != nil {
		h.logger.Error("dashboard_api_failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "falha ao calcular o painel")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// GET /dashboard?periodo=30d|12m|tudo|personalizado&de=...&ate=...
func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	sel := parseSelection(r.URL.Query(), h.today())
	vm := ViewModel{Selection: sel, Periods: periodOptions(sel.Key)}

	src := h.source(r)
	vm.Currency = src.BaseCurrency(r.Context())
	vm.Charts.Currency = vm.Currency
	if sel.Error == "" {
		assets, err := src.Assets(r.Context())
		if err == nil {
			var payload Payload
			payload, err = Service{Source: src}.Summary(r.Context(), sel.From, sel.To)
			if err == nil {
				buildView(&vm, payload, assets)
			}
		}
		if err != nil {
			h.logger.Error("dashboard_compute_failed", "error", err)
			vm.Error = "Não foi possível calcular o painel. Verifique os logs."
		}
	} else {
		vm.Error = sel.Error
	}

	if err := h.renderer.Render(w, "dashboard/index.html", vm); err != nil {
		h.logger.Error("dashboard_render_failed", "error", err)
		http.Error(w, "Erro ao renderizar o painel. Verifique os logs.", http.StatusInternalServerError)
	}
}

// Selection é o período escolhido no filtro.
type Selection struct {
	Key      string
	From, To time.Time // From zero = tudo
	FromStr  string    // valores dos campos de data
	ToStr    string
	Label    string
	Error    string
}

// PeriodOption é um botão do controle segmentado.
type PeriodOption struct {
	Key, Label string
	Active     bool
}

var periodKeys = []PeriodOption{
	{Key: "30d", Label: "30 dias"},
	{Key: "12m", Label: "12 meses"},
	{Key: "tudo", Label: "Tudo"},
	{Key: "personalizado", Label: "Personalizado"},
}

func periodOptions(active string) []PeriodOption {
	out := make([]PeriodOption, len(periodKeys))
	for i, p := range periodKeys {
		p.Active = p.Key == active
		out[i] = p
	}
	return out
}

func parseSelection(q url.Values, today time.Time) Selection {
	s := Selection{Key: q.Get("periodo"), To: today}
	switch s.Key {
	case "30d":
		s.From, s.Label = today.AddDate(0, 0, -29), "últimos 30 dias"
	case "tudo":
		s.Label = "todo o período"
	case "personalizado":
		s.Label = "período personalizado"
		from, errFrom := time.Parse(dateLayout, q.Get("de"))
		to, errTo := time.Parse(dateLayout, q.Get("ate"))
		switch {
		case errFrom != nil || errTo != nil:
			s.Error = "Escolha as duas datas do período personalizado."
			s.From = monthStart(today).AddDate(0, -11, 0)
		case from.After(to):
			s.Error = "A data inicial deve ser anterior à data final."
			s.From, s.To = from, to
		default:
			s.From, s.To = from, to
		}
	default:
		s.Key = "12m"
		s.From, s.Label = monthStart(today).AddDate(0, -11, 0), "últimos 12 meses"
	}
	if !s.From.IsZero() {
		s.FromStr = s.From.Format(dateLayout)
	}
	s.ToStr = s.To.Format(dateLayout)
	return s
}
