package dashboard

import (
	"database/sql"
	"encoding/json"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// renderer de teste: usa o template real do painel com um layout mínimo.
type testRenderer struct{ t *testing.T }

func (r testRenderer) Render(w http.ResponseWriter, page string, data any) error {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "web", "templates")
	tmpl, err := template.New("base").Parse(`<!DOCTYPE html><html><body>{{template "content" .}}</body></html>`)
	if err != nil {
		return err
	}
	if _, err := tmpl.ParseFiles(filepath.Join(root, page)); err != nil {
		return err
	}
	return tmpl.ExecuteTemplate(w, "base", data)
}

func newTestServer(t *testing.T, db *sql.DB) *httptest.Server {
	h := NewHandler(func(*http.Request) *sql.DB { return db }, testRenderer{t}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.now = func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	r := chi.NewRouter()
	h.Register(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func seedTwoBTC(t *testing.T, db *sql.DB) {
	exec(t, db, `INSERT INTO assets VALUES ('a1','BTC','Bitcoin',1,'x','x')`)
	exec(t, db, `INSERT INTO transactions (id, asset_id, transaction_type, transaction_date, quantity, unit_price, total_value, status, created_at, updated_at) VALUES
	  ('t1','a1','ENTRY','2026-10-01T13:00:00Z','1','100','100','ACTIVE','x','x'),
	  ('t2','a1','ENTRY','2026-11-01T13:00:00Z','1','200','200','ACTIVE','x','x')`)
}

func TestAPIDashboard(t *testing.T) {
	db := testDB(t)
	seedTwoBTC(t, db)
	srv := newTestServer(t, db)

	code, body := get(t, srv.URL+"/api/dashboard?from=2026-01-01&to=2026-12-31")
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"summary", "by_asset", "monthly_entries", "monthly_withdrawals"} {
		if _, ok := p[k]; !ok {
			t.Errorf("campo %q ausente", k)
		}
	}
	btc := p["by_asset"].([]any)[0].(map[string]any)
	if btc["avg_price"].(float64) != 150 {
		t.Errorf("avg_price = %v", btc["avg_price"])
	}

	if code, _ := get(t, srv.URL+"/api/dashboard?from=2026-13-01"); code != 400 {
		t.Errorf("data inválida devia dar 400, deu %d", code)
	}
	if code, _ := get(t, srv.URL+"/api/dashboard?from=2026-05-01&to=2026-01-01"); code != 400 {
		t.Errorf("from > to devia dar 400, deu %d", code)
	}
}

func TestPageEmptyState(t *testing.T) {
	srv := newTestServer(t, testDB(t))
	code, body := get(t, srv.URL+"/dashboard")
	if code != 200 || !strings.Contains(body, "Seu painel ainda está vazio") ||
		!strings.Contains(body, `href="/assets/new"`) || !strings.Contains(body, `href="/transactions/new"`) {
		t.Fatalf("estado vazio ausente (status %d)", code)
	}
}

func TestPageWithData(t *testing.T) {
	db := testDB(t)
	seedTwoBTC(t, db)
	exec(t, db, `INSERT INTO app_settings VALUES ('base_currency','USD','x')`)
	srv := newTestServer(t, db)

	for _, q := range []string{"", "?periodo=30d", "?periodo=tudo", "?periodo=personalizado&de=2026-10-01&ate=2026-11-30"} {
		code, body := get(t, srv.URL+"/dashboard"+q)
		if code != 200 {
			t.Fatalf("%s: status %d", q, code)
		}
		for _, want := range []string{"chart-invested", "chart-allocation", "chart-flows", `id="dash-data"`, "BTC"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: falta %q", q, want)
			}
		}
	}
	_, body := get(t, srv.URL+"/dashboard?periodo=tudo")
	if !strings.Contains(body, "US$ 300,00") || !strings.Contains(body, "US$ 150,00") {
		t.Errorf("valores em USD pt-BR ausentes")
	}
	_, body = get(t, srv.URL+"/dashboard?periodo=personalizado&de=2026-12-01&ate=2026-01-01")
	if !strings.Contains(body, "A data inicial deve ser anterior") {
		t.Errorf("erro de período invertido ausente")
	}
}
