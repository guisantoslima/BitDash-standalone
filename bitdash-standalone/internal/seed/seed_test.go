package seed

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/database"
)

func TestRunCreatesDataOnceAndNeverNegative(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "bitdash.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.ApplyMigrations(db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()

	a, n, err := Run(ctx, db, now)
	if err != nil || a != 3 || n != 30 {
		t.Fatalf("Run = %d, %d, %v", a, n, err)
	}
	if _, _, err := Run(ctx, db, now); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("segunda execução devia retornar ErrNotEmpty, veio %v", err)
	}
	var count int
	db.QueryRow(`SELECT COUNT(*) FROM transactions`).Scan(&count)
	if count != 30 {
		t.Fatalf("transações = %d após 2 execuções, quer 30", count)
	}

	rows, err := db.Query(`SELECT a.symbol, t.transaction_type, CAST(t.quantity AS TEXT), t.transaction_date
		FROM transactions t JOIN assets a ON a.id = t.asset_id ORDER BY t.transaction_date`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	bal := map[string]decimal.Decimal{}
	oldest := now
	for rows.Next() {
		var sym, kind, qty, date string
		rows.Scan(&sym, &kind, &qty, &date)
		dt, err := time.Parse(time.RFC3339, date)
		if err != nil {
			t.Fatalf("data fora de RFC 3339: %q", date)
		}
		if dt.After(now) {
			t.Errorf("transação no futuro: %s", date)
		}
		if dt.Before(oldest) {
			oldest = dt
		}
		q := decimal.RequireFromString(qty)
		if kind == "WITHDRAWAL" {
			q = q.Neg()
		}
		bal[sym] = bal[sym].Add(q)
		if bal[sym].IsNegative() {
			t.Errorf("saldo de %s ficou negativo em %s", sym, date)
		}
	}
	if now.Sub(oldest) > 366*24*time.Hour {
		t.Errorf("transação mais antiga %s passa de 12 meses", oldest)
	}
}
