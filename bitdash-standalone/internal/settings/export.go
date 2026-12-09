package settings

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/dashboard"
)

// utf8BOM faz o Excel pt-BR abrir o CSV com os acentos corretos.
const utf8BOM = "\uFEFF"

var csvHeader = []string{
	"Data", "Ativo", "Nome do ativo", "Tipo", "Quantidade", "Preço unitário",
	"Valor total", "Taxa", "Moeda da taxa", "Observações", "Origem", "Status", "ID",
}

const exportTxQuery = `
SELECT t.transaction_date, a.symbol, a.name, t.transaction_type,
       CAST(t.quantity AS TEXT), CAST(t.unit_price AS TEXT), CAST(t.total_value AS TEXT),
       CAST(t.fee_amount AS TEXT), t.fee_currency, t.notes, t.source, t.status, t.id
FROM transactions t
JOIN assets a ON a.id = t.asset_id
ORDER BY t.transaction_date, t.created_at`

// WriteTransactionsCSV escreve todas as transações (inclusive canceladas) em
// CSV para o Excel pt-BR: UTF-8 com BOM, separador ";", decimal com vírgula
// e sem separador de milhar. Devolve o número de linhas.
func WriteTransactionsCSV(ctx context.Context, db *sql.DB, w io.Writer) (int, error) {
	if _, err := io.WriteString(w, utf8BOM); err != nil {
		return 0, err
	}
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	cw.UseCRLF = true
	if err := cw.Write(csvHeader); err != nil {
		return 0, err
	}

	rows, err := db.QueryContext(ctx, exportTxQuery)
	if err != nil {
		return 0, fmt.Errorf("listar transações: %w", err)
	}
	defer rows.Close()

	n := 0
	for rows.Next() {
		var date, symbol, name, typ, qty, status, id string
		var price, total, fee, feeCur, notes, source sql.NullString
		if err := rows.Scan(&date, &symbol, &name, &typ, &qty, &price, &total, &fee, &feeCur, &notes, &source, &status, &id); err != nil {
			return n, err
		}
		rec := []string{
			formatDate(date), cell(symbol), cell(name), typeLabel(typ), decimalBR(qty),
			decimalBR(price.String), decimalBR(total.String), decimalBR(fee.String),
			cell(feeCur.String), cell(notes.String), cell(source.String), statusLabel(status), id,
		}
		if err := cw.Write(rec); err != nil {
			return n, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	cw.Flush()
	return n, cw.Error()
}

// cell evita que um texto digitado pelo usuário vire fórmula no Excel
// (injeção de CSV): conteúdo que começa com = + - @ ganha um apóstrofo.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func decimalBR(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return cell(s)
	}
	return strings.Replace(d.String(), ".", ",", 1)
}

func formatDate(s string) string {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(s)); err == nil {
		return t.Local().Format("02/01/2006 15:04")
	}
	if t, err := dashboard.ParseDate(s); err == nil {
		return t.Format("02/01/2006")
	}
	return cell(s)
}

func typeLabel(t string) string {
	switch t {
	case dashboard.TypeEntry:
		return "Entrada"
	case dashboard.TypeWithdrawal:
		return "Retirada"
	}
	return cell(t)
}

func statusLabel(s string) string {
	switch s {
	case "ACTIVE":
		return "Ativa"
	case "CANCELED":
		return "Cancelada"
	}
	return cell(s)
}

// DashboardExport é o conteúdo de exports/dashboard-AAAA-MM-DD.json.
type DashboardExport struct {
	GeneratedAt  string            `json:"generated_at"`
	BaseCurrency string            `json:"base_currency"`
	Dashboard    dashboard.Payload `json:"dashboard"`
}

// WriteDashboardJSON escreve o painel de todo o período (até hoje) em JSON.
func WriteDashboardJSON(ctx context.Context, db *sql.DB, now time.Time, w io.Writer) error {
	src := dashboard.SQLSource{DB: db}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	payload, err := dashboard.Service{Source: src}.Summary(ctx, time.Time{}, today)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(DashboardExport{
		GeneratedAt:  now.UTC().Format(time.RFC3339),
		BaseCurrency: src.BaseCurrency(ctx),
		Dashboard:    payload,
	})
}
