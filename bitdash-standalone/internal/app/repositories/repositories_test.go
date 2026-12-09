package repositories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/app/repositories"
	"bitdash-standalone/internal/app/testutil"
	"bitdash-standalone/internal/domain"
)

var ctx = context.Background()

func newAsset(symbol string, active bool) domain.Asset {
	now := time.Now().Truncate(time.Second)
	return domain.Asset{ID: uuid.NewString(), Symbol: symbol, Name: symbol + " coin", IsActive: active, CreatedAt: now, UpdatedAt: now}
}

func TestAssetRepository(t *testing.T) {
	repo := repositories.NewAssetRepository(testutil.NewDB(t))
	btc, eth, old := newAsset("BTC", true), newAsset("ETH", true), newAsset("ADA", false)
	for _, a := range []domain.Asset{eth, btc, old} {
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("FindBySymbol sem diferenciar maiúsculas", func(t *testing.T) {
		got, err := repo.FindBySymbol(ctx, "btc")
		if err != nil || got.ID != btc.ID {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("List filtra inativos e ordena por símbolo", func(t *testing.T) {
		active, _ := repo.List(ctx, false)
		if len(active) != 2 || active[0].Symbol != "BTC" || active[1].Symbol != "ETH" {
			t.Fatalf("List(false) = %+v", active)
		}
		all, _ := repo.List(ctx, true)
		if len(all) != 3 || all[0].Symbol != "ADA" {
			t.Fatalf("List(true) = %+v", all)
		}
	})

	t.Run("FindByID inexistente", func(t *testing.T) {
		if _, err := repo.FindByID(ctx, "nope"); !errors.Is(err, domain.ErrAssetNotFound) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("Update altera updated_at e preserva created_at", func(t *testing.T) {
		upd := btc
		upd.Name = "Bitcoin"
		upd.UpdatedAt = btc.UpdatedAt.Add(time.Hour)
		upd.CreatedAt = time.Time{} // não deve ser gravado
		if err := repo.Update(ctx, upd); err != nil {
			t.Fatal(err)
		}
		got, _ := repo.FindByID(ctx, btc.ID)
		if got.Name != "Bitcoin" || !got.UpdatedAt.Equal(upd.UpdatedAt) || !got.CreatedAt.Equal(btc.CreatedAt) {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("Deactivate e Reactivate", func(t *testing.T) {
		if err := repo.Deactivate(ctx, eth.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := repo.FindByID(ctx, eth.ID); got.IsActive {
			t.Fatal("deveria estar inativo")
		}
		if err := repo.Reactivate(ctx, eth.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := repo.FindByID(ctx, eth.ID); !got.IsActive {
			t.Fatal("deveria estar ativo")
		}
		if err := repo.Deactivate(ctx, "nope", time.Now()); !errors.Is(err, domain.ErrAssetNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestTransactionRepository(t *testing.T) {
	db := testutil.NewDB(t)
	assets := repositories.NewAssetRepository(db)
	repo := repositories.NewTransactionRepository(db)
	btc := newAsset("BTC", true)
	if err := assets.Create(ctx, btc); err != nil {
		t.Fatal(err)
	}

	price := decimal.RequireFromString("300000.12345678")
	mk := func(typ domain.TransactionType, qty string, day int) domain.Transaction {
		now := time.Now()
		return domain.Transaction{ID: uuid.NewString(), AssetID: btc.ID, TransactionType: typ,
			TransactionDate: time.Date(2026, 1, day, 10, 0, 0, 0, time.UTC), Quantity: decimal.RequireFromString(qty),
			UnitPrice: &price, Status: domain.TransactionStatusActive, CreatedAt: now, UpdatedAt: now}
	}
	e1, e2, w1 := mk(domain.TransactionTypeEntry, "0.1", 1), mk(domain.TransactionTypeEntry, "0.2", 5), mk(domain.TransactionTypeWithdrawal, "0.05", 10)
	for _, tx := range []domain.Transaction{e1, e2, w1} {
		if err := repo.Create(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("valores decimais voltam exatos", func(t *testing.T) {
		got, err := repo.FindByID(ctx, e1.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Quantity.String() != "0.1" || got.UnitPrice.String() != "300000.12345678" || got.AssetSymbol != "BTC" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("0,1 + 0,2 = 0,3 exatamente", func(t *testing.T) {
		rows, _ := repo.List(ctx, dto.TransactionFilter{TransactionType: "ENTRY"})
		sum := decimal.Zero
		for _, r := range rows {
			sum = sum.Add(r.Quantity)
		}
		if !sum.Equal(decimal.RequireFromString("0.3")) {
			t.Fatalf("soma = %s", sum)
		}
	})

	t.Run("filtros", func(t *testing.T) {
		rows, _ := repo.List(ctx, dto.TransactionFilter{TransactionType: "WITHDRAWAL"})
		if len(rows) != 1 || rows[0].ID != w1.ID {
			t.Fatalf("tipo: %+v", rows)
		}
		rows, _ = repo.List(ctx, dto.TransactionFilter{From: time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)})
		if len(rows) != 1 || rows[0].ID != e2.ID {
			t.Fatalf("período: %+v", rows)
		}
		rows, _ = repo.List(ctx, dto.TransactionFilter{})
		if len(rows) != 3 || rows[0].ID != w1.ID {
			t.Fatalf("ordem: mais recente primeiro: %+v", rows)
		}
	})

	t.Run("Cancel e incluir canceladas", func(t *testing.T) {
		if err := repo.Cancel(ctx, w1.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := repo.Cancel(ctx, w1.ID, time.Now()); !errors.Is(err, domain.ErrTransactionCanceled) {
			t.Fatalf("cancelar duas vezes: %v", err)
		}
		rows, _ := repo.List(ctx, dto.TransactionFilter{})
		if len(rows) != 2 {
			t.Fatalf("sem canceladas: %d", len(rows))
		}
		rows, _ = repo.List(ctx, dto.TransactionFilter{IncludeCanceled: true})
		if len(rows) != 3 {
			t.Fatalf("com canceladas: %d", len(rows))
		}
	})

	t.Run("HasTransactions", func(t *testing.T) {
		if has, _ := assets.HasTransactions(ctx, btc.ID); !has {
			t.Fatal("BTC tem transações")
		}
		eth := newAsset("ETH", true)
		_ = assets.Create(ctx, eth)
		if has, _ := assets.HasTransactions(ctx, eth.ID); has {
			t.Fatal("ETH não tem transações")
		}
	})
}
