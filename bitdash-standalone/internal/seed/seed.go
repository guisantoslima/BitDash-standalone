// Package seed cria dados de exemplo para a demo do painel (#39).
package seed

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ErrNotEmpty indica que o workspace já tem dados; o seed não roda de novo,
// então executar duas vezes nunca duplica nada.
var ErrNotEmpty = errors.New("o workspace já tem ativos ou transações; seed não executado")

type asset struct {
	symbol, name string
	price        int64 // preço aproximado em BRL no início da série
	monthlyDrift string
}

var assets = []asset{
	{"BTC", "Bitcoin", 330000, "0.025"},
	{"ETH", "Ethereum", 14500, "0.02"},
	{"SOL", "Solana", 780, "0.03"},
}

// plan: mês relativo (0 = há 11 meses ... 11 = mês atual), ativo, tipo,
// valor em BRL. 30 transações no total.
var plan = []struct {
	month  int
	asset  int
	kind   string
	amount int64
}{
	{0, 0, "ENTRY", 3000}, {0, 1, "ENTRY", 1500},
	{1, 0, "ENTRY", 1000}, {1, 2, "ENTRY", 800},
	{2, 0, "ENTRY", 1000}, {2, 1, "ENTRY", 700},
	{3, 0, "ENTRY", 1200}, {3, 2, "ENTRY", 600},
	{4, 0, "ENTRY", 1000}, {4, 1, "WITHDRAWAL", 900},
	{5, 0, "ENTRY", 1500}, {5, 1, "ENTRY", 800}, {5, 2, "ENTRY", 500},
	{6, 0, "WITHDRAWAL", 2000}, {6, 2, "ENTRY", 700},
	{7, 0, "ENTRY", 1000}, {7, 1, "ENTRY", 1000},
	{8, 0, "ENTRY", 1300}, {8, 2, "WITHDRAWAL", 500},
	{9, 0, "ENTRY", 1000}, {9, 1, "ENTRY", 600}, {9, 2, "ENTRY", 900},
	{10, 0, "ENTRY", 2000}, {10, 1, "WITHDRAWAL", 1200},
	{11, 0, "ENTRY", 1000}, {11, 1, "ENTRY", 900}, {11, 2, "ENTRY", 600},
	{3, 1, "ENTRY", 400}, {7, 2, "ENTRY", 450}, {10, 2, "ENTRY", 350},
}

// Run cria 3 ativos (BTC, ETH, SOL) e 30 transações nos últimos 12 meses,
// terminando em `now`. Só roda em workspace vazio.
func Run(ctx context.Context, db *sql.DB, now time.Time) (assetsCreated, txCreated int, err error) {
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM assets) + (SELECT COUNT(*) FROM transactions)`).Scan(&n); err != nil {
		return 0, 0, fmt.Errorf("verificar workspace: %w", err)
	}
	if n > 0 {
		return 0, 0, ErrNotEmpty
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	now = now.UTC()
	stamp := now.Format(time.RFC3339)
	ids := make([]string, len(assets))
	for i, a := range assets {
		ids[i] = uuid.NewString()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO assets (id, symbol, name, is_active, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?)`,
			ids[i], a.symbol, a.name, stamp, stamp); err != nil {
			return 0, 0, fmt.Errorf("inserir ativo %s: %w", a.symbol, err)
		}
	}

	start := time.Date(now.Year(), now.Month(), 1, 13, 0, 0, 0, time.UTC).AddDate(0, -11, 0)
	for i, p := range plan {
		a := assets[p.asset]
		day := 3 + (i*5)%22
		date := start.AddDate(0, p.month, day-1)
		if date.After(now) {
			date = now.Add(-time.Hour)
		}
		drift := decimal.RequireFromString(a.monthlyDrift)
		price := decimal.NewFromInt(a.price).Mul(decimal.NewFromInt(1).Add(drift).Pow(decimal.NewFromInt(int64(p.month)))).Round(2)
		amount := decimal.NewFromInt(p.amount)
		qty := amount.DivRound(price, 8)
		total := qty.Mul(price).Round(2)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO transactions (id, asset_id, transaction_type, transaction_date, quantity, unit_price,
			  total_value, notes, source, status, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'seed', 'ACTIVE', ?, ?)`,
			uuid.NewString(), ids[p.asset], p.kind, date.Format(time.RFC3339),
			qty.String(), price.String(), total.String(), "Dado de exemplo", stamp, stamp); err != nil {
			return 0, 0, fmt.Errorf("inserir transação: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return len(assets), len(plan), nil
}
