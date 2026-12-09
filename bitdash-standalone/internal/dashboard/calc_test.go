package dashboard

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func day(s string) time.Time {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

func entry(sym, date, qty, value string) Tx {
	return Tx{AssetID: sym, Symbol: sym, Name: sym, Type: TypeEntry, Date: day(date), Quantity: d(qty), Value: d(value)}
}

func withdrawal(sym, date, qty, value string) Tx {
	t := entry(sym, date, qty, value)
	t.Type = TypeWithdrawal
	return t
}

func assertNum(t *testing.T, field string, got Num, want string) {
	t.Helper()
	if !got.Equal(d(want)) {
		t.Errorf("%s = %s, quer %s", field, got.String(), want)
	}
}

func findAsset(t *testing.T, p Payload, sym string) AssetPosition {
	t.Helper()
	for _, a := range p.ByAsset {
		if a.Symbol == sym {
			return a
		}
	}
	t.Fatalf("ativo %s não encontrado em by_asset", sym)
	return AssetPosition{}
}

// Critério de aceite #35: 2 entradas de BTC (1 a 100 e 1 a 200) => preço médio 150.
func TestAvgPriceTwoEntries(t *testing.T) {
	p := Compute([]Tx{
		entry("BTC", "2026-01-10", "1", "100"),
		entry("BTC", "2026-02-10", "1", "200"),
	}, day("2026-01-01"), day("2026-03-31"))
	btc := findAsset(t, p, "BTC")
	assertNum(t, "avg_price", btc.AvgPrice, "150")
	assertNum(t, "quantity", btc.Quantity, "2")
	assertNum(t, "total_invested", btc.TotalInvested, "300")
}

func TestSummaryFields(t *testing.T) {
	p := Compute([]Tx{
		entry("BTC", "2026-01-10", "1", "100"),
		entry("BTC", "2026-02-10", "1", "300"),
		withdrawal("BTC", "2026-03-10", "1", "500"),
		entry("ETH", "2026-03-15", "2", "200"),
	}, day("2026-01-01"), day("2026-03-31"))

	assertNum(t, "total_entries", p.Summary.TotalEntries, "600")
	assertNum(t, "total_withdrawals", p.Summary.TotalWithdrawals, "500")
	assertNum(t, "net_balance", p.Summary.NetBalance, "100")
	if p.Summary.TransactionCount != 4 {
		t.Errorf("transaction_count = %d, quer 4", p.Summary.TransactionCount)
	}
}

func TestByAssetFields(t *testing.T) {
	p := Compute([]Tx{
		entry("BTC", "2026-01-10", "1", "100"),
		entry("BTC", "2026-02-10", "1", "300"),
		withdrawal("BTC", "2026-03-10", "1", "500"),
		entry("ETH", "2026-03-15", "2", "200"),
	}, day("2026-01-01"), day("2026-03-31"))

	btc := findAsset(t, p, "BTC")
	assertNum(t, "quantity", btc.Quantity, "1")
	assertNum(t, "avg_price", btc.AvgPrice, "200") // retirada não muda o preço médio
	assertNum(t, "total_invested", btc.TotalInvested, "400")
	assertNum(t, "total_withdrawn", btc.TotalWithdrawn, "500")
	assertNum(t, "position_cost", btc.PositionCost, "200")
	assertNum(t, "share_pct", btc.SharePct, "50")

	eth := findAsset(t, p, "ETH")
	assertNum(t, "eth avg_price", eth.AvgPrice, "100")
	if p.ByAsset[0].Symbol != "BTC" && p.ByAsset[0].Symbol != "ETH" {
		t.Errorf("ordem inesperada: %+v", p.ByAsset)
	}
}

func TestMonthlySeries(t *testing.T) {
	p := Compute([]Tx{
		entry("BTC", "2025-12-20", "1", "50"), // antes do período: só entra no acumulado
		entry("BTC", "2026-01-10", "1", "100"),
		withdrawal("BTC", "2026-03-10", "1", "30"),
	}, day("2026-01-01"), day("2026-03-31"))

	months := []string{}
	for _, m := range p.MonthlyEntries {
		months = append(months, m.Month)
	}
	if len(months) != 3 || months[0] != "2026-01" || months[2] != "2026-03" {
		t.Fatalf("monthly_entries meses = %v", months)
	}
	assertNum(t, "monthly_entries[jan]", p.MonthlyEntries[0].Value, "100")
	assertNum(t, "monthly_entries[fev]", p.MonthlyEntries[1].Value, "0")
	assertNum(t, "monthly_withdrawals[mar]", p.MonthlyWithdrawals[2].Value, "30")
	assertNum(t, "invested_over_time[jan]", p.InvestedOverTime[0].Value, "150")
	assertNum(t, "invested_over_time[mar]", p.InvestedOverTime[2].Value, "120")
	assertNum(t, "total_entries", p.Summary.TotalEntries, "100")
}

// Critério de aceite #35: transação cancelada não altera nenhum número. A
// SQLSource só devolve ACTIVE; aqui garantimos o filtro na query real.
func TestCanceledIgnoredBySQLSource(t *testing.T) {
	db := testDB(t)
	exec(t, db, `INSERT INTO assets VALUES ('a1','BTC','Bitcoin',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	exec(t, db, `INSERT INTO transactions (id, asset_id, transaction_type, transaction_date, quantity, unit_price, total_value, status, created_at, updated_at)
	  VALUES ('t1','a1','ENTRY','2026-01-15T13:00:00Z','1','100','100','ACTIVE','x','x')`)

	before, err := Service{Source: SQLSource{DB: db}}.Summary(ctxT(), day("2026-01-01"), day("2026-12-31"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO transactions (id, asset_id, transaction_type, transaction_date, quantity, unit_price, total_value, status, created_at, updated_at)
	  VALUES ('t2','a1','ENTRY','2026-02-15T13:00:00Z','5','999','4995','CANCELED','x','x')`)
	after, err := Service{Source: SQLSource{DB: db}}.Summary(ctxT(), day("2026-01-01"), day("2026-12-31"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Errorf("cancelada alterou o resultado:\nantes  %s\ndepois %s", a, b)
	}
}

// Critério de aceite #35: período sem transações devolve zeros e listas
// vazias, não erro.
func TestEmptyPeriod(t *testing.T) {
	for name, txs := range map[string][]Tx{
		"sem dados":          nil,
		"dados só no futuro": {entry("BTC", "2027-01-10", "1", "100")},
	} {
		p := Compute(txs, day("2026-01-01"), day("2026-03-31"))
		assertNum(t, name+" total_entries", p.Summary.TotalEntries, "0")
		assertNum(t, name+" net_balance", p.Summary.NetBalance, "0")
		if p.Summary.TransactionCount != 0 || len(p.ByAsset) != 0 || len(p.MonthlyEntries) != 0 ||
			len(p.MonthlyWithdrawals) != 0 || len(p.InvestedOverTime) != 0 {
			t.Errorf("%s: esperava zeros e listas vazias, veio %+v", name, p)
		}
		raw, _ := json.Marshal(p)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		for _, k := range []string{"by_asset", "monthly_entries", "monthly_withdrawals"} {
			if _, ok := m[k].([]any); !ok {
				t.Errorf("%s: %s deve ser lista vazia em JSON, veio %v", name, k, m[k])
			}
		}
	}
}

func TestAllTimeStartsAtFirstTransaction(t *testing.T) {
	p := Compute([]Tx{entry("BTC", "2025-11-10", "1", "100")}, time.Time{}, day("2026-01-20"))
	if p.Period.From != "2025-11-10" || len(p.MonthlyEntries) != 3 {
		t.Errorf("período = %+v, meses = %d", p.Period, len(p.MonthlyEntries))
	}
}

func TestJSONNumbersAreUnquoted(t *testing.T) {
	p := Compute([]Tx{entry("BTC", "2026-01-10", "0.015", "4500.5")}, day("2026-01-01"), day("2026-01-31"))
	raw, _ := json.Marshal(p.Summary)
	if string(raw) != `{"total_entries":4500.5,"total_withdrawals":0,"net_balance":4500.5,"transaction_count":1}` {
		t.Errorf("summary JSON = %s", raw)
	}
}

func TestFormat(t *testing.T) {
	cases := map[string]string{
		BRL(d("1234567.891")): "R$ 1.234.567,89",
		BRL(d("-50")):         "-R$ 50,00",
		Quantity(d("0.015")):  "0,015",
		Quantity(d("1200")):   "1.200",
		Pct(d("54.75")):       "54,8%",
		MonthLabel("2026-03"): "mar/26",
		DateBR("2026-03-05"):  "05/03/2026",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, quer %q", got, want)
		}
	}
}

func TestMoneyCurrencies(t *testing.T) {
	cases := map[string]string{
		Money(d("1234.5"), "BRL"): "R$ 1.234,50",
		Money(d("1234.5"), "USD"): "US$ 1.234,50",
		Money(d("1234.5"), "eur"): "€ 1.234,50",
		Money(d("-3"), "XYZ"):     "-R$ 3,00",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, quer %q", got, want)
		}
	}
}

func TestBaseCurrencyFromSettings(t *testing.T) {
	db := testDB(t)
	src := SQLSource{DB: db}
	if got := src.BaseCurrency(ctxT()); got != "BRL" {
		t.Errorf("sem setting = %q, quer BRL", got)
	}
	exec(t, db, `INSERT INTO app_settings (key, value, updated_at) VALUES ('base_currency', 'EUR', 'x')`)
	if got := src.BaseCurrency(ctxT()); got != "EUR" {
		t.Errorf("com setting = %q, quer EUR", got)
	}
}
