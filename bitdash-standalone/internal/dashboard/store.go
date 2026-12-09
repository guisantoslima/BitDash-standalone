package dashboard

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// TransactionSource entrega as transações ATIVAS ao painel. A implementação
// SQL abaixo lê o banco diretamente; quando o TransactionRepository (#30)
// estiver em main, basta um adaptador para esta interface.
type TransactionSource interface {
	ActiveTransactions(ctx context.Context) ([]Tx, error)
	Assets(ctx context.Context) ([]Asset, error)
}

// SQLSource lê de um *sql.DB (ou de um resolvedor por requisição, como o
// cofre faz).
type SQLSource struct {
	DB *sql.DB
}

const activeTxQuery = `
SELECT t.asset_id, a.symbol, a.name, t.transaction_type, t.transaction_date,
       CAST(t.quantity AS TEXT), CAST(t.unit_price AS TEXT), CAST(t.total_value AS TEXT)
FROM transactions t
JOIN assets a ON a.id = t.asset_id
WHERE t.status = 'ACTIVE'
ORDER BY t.transaction_date, t.created_at`

// ActiveTransactions lê as transações ativas. Os valores são lidos como texto
// para funcionar tanto com colunas REAL quanto TEXT (migration 005).
func (s SQLSource) ActiveTransactions(ctx context.Context) ([]Tx, error) {
	rows, err := s.DB.QueryContext(ctx, activeTxQuery)
	if err != nil {
		return nil, fmt.Errorf("listar transações: %w", err)
	}
	defer rows.Close()

	var out []Tx
	for rows.Next() {
		var (
			t                  Tx
			date               string
			qty                string
			unitPrice, totalVl sql.NullString
		)
		if err := rows.Scan(&t.AssetID, &t.Symbol, &t.Name, &t.Type, &date, &qty, &unitPrice, &totalVl); err != nil {
			return nil, err
		}
		if t.Date, err = ParseDate(date); err != nil {
			return nil, fmt.Errorf("transação com data inválida %q: %w", date, err)
		}
		if t.Quantity, err = parseDecimal(qty); err != nil {
			return nil, fmt.Errorf("quantidade inválida %q: %w", qty, err)
		}
		t.Value, err = txValue(t.Quantity, unitPrice, totalVl)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Assets lista os ativos cadastrados, em ordem alfabética de símbolo.
func (s SQLSource) Assets(ctx context.Context) ([]Asset, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, symbol, name FROM assets ORDER BY symbol`)
	if err != nil {
		return nil, fmt.Errorf("listar ativos: %w", err)
	}
	defer rows.Close()
	var out []Asset
	for rows.Next() {
		var a Asset
		if err := rows.Scan(&a.ID, &a.Symbol, &a.Name); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func txValue(qty decimal.Decimal, unitPrice, total sql.NullString) (decimal.Decimal, error) {
	if total.Valid && strings.TrimSpace(total.String) != "" {
		return parseDecimal(total.String)
	}
	if unitPrice.Valid && strings.TrimSpace(unitPrice.String) != "" {
		p, err := parseDecimal(unitPrice.String)
		if err != nil {
			return decimal.Zero, err
		}
		return qty.Mul(p), nil
	}
	return decimal.Zero, nil
}

// parseDecimal aceita "0.015" e também notação científica vinda de REAL
// ("1.5e-05").
func parseDecimal(s string) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	if d, err := decimal.NewFromString(s); err == nil {
		return d, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.NewFromFloat(f), nil
}

// ParseDate aceita "AAAA-MM-DD" e RFC 3339 ("2026-01-15T13:00:00Z").
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if len(s) < 10 {
		return time.Time{}, fmt.Errorf("data curta demais")
	}
	return time.Parse(dateLayout, s[:10])
}

// BaseCurrency lê a moeda base escolhida na abertura do app
// (app_settings.base_currency). Sem valor, usa BRL.
func (s SQLSource) BaseCurrency(ctx context.Context) string {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'base_currency'`).Scan(&v)
	if err != nil {
		return DefaultCurrency
	}
	return NormalizeCurrency(v)
}
