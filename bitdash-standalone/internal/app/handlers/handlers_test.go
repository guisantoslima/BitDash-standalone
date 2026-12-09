package handlers_test

import (
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/app"
	"bitdash-standalone/internal/app/testutil"
	"bitdash-standalone/internal/web"
	webassets "bitdash-standalone/web"
)

type env struct {
	t   *testing.T
	srv http.Handler
	db  *sql.DB
}

func newEnv(t *testing.T) *env {
	db := testutil.NewDB(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	renderer := web.NewRenderer(webassets.FS)
	r := chi.NewRouter()
	app.NewModule(func(*http.Request) *sql.DB { return db }, renderer, logger)(r)
	return &env{t: t, srv: r, db: db}
}

func (e *env) do(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if strings.HasPrefix(body, "{") {
		req.Header.Set("Content-Type", "application/json")
	} else if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, req)
	return rec
}

var htmx = map[string]string{"HX-Request": "true"}

func (e *env) createAsset(symbol string) string {
	e.t.Helper()
	rec := e.do("POST", "/api/assets", `{"symbol":"`+symbol+`","name":"`+symbol+` coin"}`, nil)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("criar ativo: %d %s", rec.Code, rec.Body)
	}
	var out struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.ID
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, code int, contains ...string) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status = %d, esperado %d: %s", rec.Code, code, rec.Body)
	}
	for _, c := range contains {
		if !strings.Contains(rec.Body.String(), c) {
			t.Fatalf("resposta não contém %q:\n%s", c, rec.Body)
		}
	}
}

func TestAssetAPI(t *testing.T) {
	e := newEnv(t)
	id := e.createAsset("btc")

	expect(t, e.do("POST", "/api/assets", `{"symbol":"BTC","name":"Outro"}`, nil), 409, "Já existe um ativo com este símbolo")
	expect(t, e.do("POST", "/api/assets", `{"symbol":"B","name":""}`, nil), 400, `"symbol"`, `"name"`)
	expect(t, e.do("PUT", "/api/assets/nope", `{"symbol":"XYZ","name":"Xyz"}`, nil), 404)
	expect(t, e.do("PUT", "/api/assets/"+id, `{"symbol":"BTC","name":"Bitcoin"}`, nil), 200, `"name":"Bitcoin"`)
	expect(t, e.do("GET", "/api/assets/"+id, "", nil), 200, `"symbol":"BTC"`)
	expect(t, e.do("POST", "/api/assets/"+id+"/deactivate", "", nil), 204)
	expect(t, e.do("GET", "/api/assets", "", nil), 200, "[]")
	expect(t, e.do("GET", "/api/assets?includeInactive=true", "", nil), 200, `"is_active":false`)
	expect(t, e.do("POST", "/api/assets/"+id+"/reactivate", "", nil), 204)
	expect(t, e.do("GET", "/api/assets", "", nil), 200, `"BTC"`)
	expect(t, e.do("POST", "/api/assets/nope/deactivate", "", nil), 404)
}

func TestAssetScreens(t *testing.T) {
	e := newEnv(t)

	expect(t, e.do("GET", "/assets", "", nil), 200, "<!DOCTYPE html>", "Nenhum ativo cadastrado", "htmx.min.js")
	expect(t, e.do("GET", "/assets/new", "", htmx), 200, `name="symbol"`, "Novo ativo")

	// Criar via HTMX devolve só o painel com a tabela atualizada.
	rec := e.do("POST", "/assets", "symbol=btc&name=Bitcoin", htmx)
	expect(t, rec, 200, `id="assets-panel"`, "BTC", "Ativo cadastrado.")
	if strings.Contains(rec.Body.String(), "<!DOCTYPE") {
		t.Fatal("resposta HTMX não deveria trazer o layout")
	}

	// Duplicado: mensagem ao lado do campo e formulário mantém o digitado.
	expect(t, e.do("POST", "/assets", "symbol=BTC&name=Bit+2", htmx), 200, "Já existe um ativo com este símbolo", `value="Bit 2"`)
	expect(t, e.do("POST", "/assets", "symbol=B-1&name=X", htmx), 200, "Use de 2 a 10 letras ou números", "Use de 2 a 60 caracteres")

	// Sem HTMX: redirect com mensagem.
	rec = e.do("POST", "/assets", "symbol=eth&name=Ethereum", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}

	var id string
	_ = e.db.QueryRow("SELECT id FROM assets WHERE symbol = 'ETH'").Scan(&id)
	expect(t, e.do("GET", "/assets/"+id+"/edit", "", htmx), 200, "Editar ETH", `value="Ethereum"`)
	expect(t, e.do("POST", "/assets/"+id, "symbol=ETH&name=Ether", htmx), 200, "Ether", "Ativo atualizado.")
	expect(t, e.do("POST", "/assets/"+id+"/deactivate", "", htmx), 200, "Ativo inativado")
	rec = e.do("GET", "/assets?inactive=1", "", htmx)
	expect(t, rec, 200, "Inativo", "Reativar")
	expect(t, e.do("POST", "/assets/"+id+"/reactivate?inactive=1", "", htmx), 200, "Ativo reativado.")
	expect(t, e.do("GET", "/assets/nope/edit", "", nil), 404, "Ativo não encontrado")
}

func TestTransactionAPIAndScreens(t *testing.T) {
	e := newEnv(t)
	btc := e.createAsset("BTC")
	date := time.Now().Add(-time.Hour).Format("2006-01-02T15:04")

	expect(t, e.do("GET", "/transactions", "", nil), 200, "<!DOCTYPE html>", "Nenhuma transação registrada")
	expect(t, e.do("GET", "/transactions/new?type=WITHDRAWAL", "", htmx), 200, "Nova transação", `value="WITHDRAWAL" checked`)

	// Criar pela tela (HTMX) atualiza a tabela, com formato pt-BR.
	form := url.Values{"asset_id": {btc}, "transaction_type": {"ENTRY"}, "transaction_date": {date},
		"quantity": {"1,5"}, "unit_price": {"300000"}}
	expect(t, e.do("POST", "/transactions", form.Encode(), htmx), 200, `id="tx-panel"`, "Transação registrada.", "1,5", "450.000", "300.000")

	// Campo obrigatório vazio: mensagem ao lado do campo.
	expect(t, e.do("POST", "/transactions", "transaction_type=ENTRY&asset_id="+btc+"&transaction_date="+url.QueryEscape(date), htmx),
		200, "Informe a quantidade")

	// Retirada maior que o saldo.
	form.Set("transaction_type", "WITHDRAWAL")
	form.Set("quantity", "5")
	expect(t, e.do("POST", "/transactions", form.Encode(), htmx), 200, "Saldo insuficiente")

	// API
	rec := e.do("POST", "/api/transactions", `{"asset_id":"`+btc+`","transaction_type":"WITHDRAWAL","transaction_date":"`+date+`","quantity":"0.5"}`, nil)
	expect(t, rec, 201, `"quantity":"0.5"`)
	var tx struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &tx)
	expect(t, e.do("POST", "/api/transactions", `{"asset_id":"`+btc+`","transaction_type":"ENTRY","transaction_date":"`+date+`","quantity":"0"}`, nil), 400, `"quantity"`)
	expect(t, e.do("POST", "/api/transactions", `{"asset_id":"nope","transaction_type":"ENTRY","transaction_date":"`+date+`","quantity":"1"}`, nil), 404)
	expect(t, e.do("GET", "/api/transactions?type=WITHDRAWAL", "", nil), 200, tx.ID)
	expect(t, e.do("GET", "/api/positions", "", nil), 200, `"balance":"1"`)

	// Cancelar pela tela: linha continua visível com "Cancelada" quando o filtro pede.
	expect(t, e.do("POST", "/transactions/"+tx.ID+"/cancel", "", htmx), 200, "Transação cancelada")
	expect(t, e.do("POST", "/api/transactions/"+tx.ID+"/cancel", "", nil), 422)
	expect(t, e.do("GET", "/transactions?f_canceled=1", "", htmx), 200, "Cancelada", "bd-row-canceled")
	expect(t, e.do("GET", "/api/positions", "", nil), 200, `"balance":"1.5"`)
}
