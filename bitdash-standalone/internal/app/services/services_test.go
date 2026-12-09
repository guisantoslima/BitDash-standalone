package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"bitdash-standalone/internal/app"
	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/app/handlers"
	"bitdash-standalone/internal/app/testutil"
	"bitdash-standalone/internal/domain"
)

var ctx = context.Background()

func setup(t *testing.T) handlers.Services {
	return app.NewServices(testutil.NewDB(t))
}

func mustAsset(t *testing.T, s handlers.Services, symbol string) domain.Asset {
	t.Helper()
	a, err := s.Assets.CreateAsset(ctx, dto.CreateAssetInput{Symbol: symbol, Name: symbol + " coin"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAssetService(t *testing.T) {
	s := setup(t)

	t.Run("normaliza símbolo", func(t *testing.T) {
		a, err := s.Assets.CreateAsset(ctx, dto.CreateAssetInput{Symbol: " btc ", Name: "Bitcoin"})
		if err != nil || a.Symbol != "BTC" || !a.IsActive || a.ID == "" {
			t.Fatalf("got %+v, %v", a, err)
		}
	})

	t.Run("símbolo duplicado sem diferenciar maiúsculas", func(t *testing.T) {
		for _, sym := range []string{"BTC", "btc"} {
			_, err := s.Assets.CreateAsset(ctx, dto.CreateAssetInput{Symbol: sym, Name: "Outro"})
			if !errors.Is(err, domain.ErrAssetSymbolTaken) {
				t.Fatalf("%s: err = %v", sym, err)
			}
		}
	})

	t.Run("editar só o nome não acusa duplicidade", func(t *testing.T) {
		btc, _ := s.Assets.ListAssets(ctx, false)
		a, err := s.Assets.UpdateAsset(ctx, btc[0].ID, dto.UpdateAssetInput{Symbol: "btc", Name: "Bitcoin Core"})
		if err != nil || a.Name != "Bitcoin Core" {
			t.Fatalf("got %+v, %v", a, err)
		}
	})

	t.Run("editar para símbolo de outro ativo", func(t *testing.T) {
		eth := mustAsset(t, s, "ETH")
		if _, err := s.Assets.UpdateAsset(ctx, eth.ID, dto.UpdateAssetInput{Symbol: "BTC", Name: "x y"}); !errors.Is(err, domain.ErrAssetSymbolTaken) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("inativar é idempotente e reativar volta", func(t *testing.T) {
		sol := mustAsset(t, s, "SOL")
		for i := 0; i < 2; i++ {
			if err := s.Assets.DeactivateAsset(ctx, sol.ID); err != nil {
				t.Fatalf("inativar #%d: %v", i+1, err)
			}
		}
		list, _ := s.Assets.ListAssets(ctx, false)
		for _, a := range list {
			if a.ID == sol.ID {
				t.Fatal("inativo apareceu na lista padrão")
			}
		}
		if err := s.Assets.ReactivateAsset(ctx, sol.ID); err != nil {
			t.Fatal(err)
		}
		if a, _ := s.Assets.GetAsset(ctx, sol.ID); !a.IsActive {
			t.Fatal("deveria estar ativo")
		}
	})

	t.Run("ativo inexistente", func(t *testing.T) {
		if err := s.Assets.DeactivateAsset(ctx, "nope"); !errors.Is(err, domain.ErrAssetNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func day(d int) string {
	return time.Date(2026, 1, d, 10, 0, 0, 0, time.Local).Format("2006-01-02T15:04")
}

func TestTransactionService(t *testing.T) {
	s := setup(t)
	btc := mustAsset(t, s, "BTC")

	entry, err := s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
		AssetID: btc.ID, TransactionType: "ENTRY", TransactionDate: day(1), Quantity: "1,5", UnitPrice: "300000"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("total = quantidade × preço", func(t *testing.T) {
		if entry.TotalValue == nil || entry.TotalValue.String() != "450000" {
			t.Fatalf("total = %v", entry.TotalValue)
		}
	})

	t.Run("total informado prevalece", func(t *testing.T) {
		tx, err := s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: btc.ID, TransactionType: "ENTRY", TransactionDate: day(2), Quantity: "0.5", UnitPrice: "100", TotalValue: "49.9"})
		if err != nil || tx.TotalValue.String() != "49.9" {
			t.Fatalf("got %v, %v", tx.TotalValue, err)
		}
	})

	t.Run("retirada maior que o saldo não grava", func(t *testing.T) {
		_, err := s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: btc.ID, TransactionType: "WITHDRAWAL", TransactionDate: day(3), Quantity: "2.0000001"})
		if !errors.Is(err, domain.ErrInsufficientBalance) {
			t.Fatalf("err = %v", err)
		}
		rows, _ := s.Transactions.ListTransactions(ctx, dto.TransactionFilter{TransactionType: "WITHDRAWAL"})
		if len(rows) != 0 {
			t.Fatal("retirada foi gravada")
		}
	})

	t.Run("retirada antes da entrada não é aceita", func(t *testing.T) {
		_, err := s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: btc.ID, TransactionType: "WITHDRAWAL", TransactionDate: time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local).Format("2006-01-02"), Quantity: "0.1"})
		if !errors.Is(err, domain.ErrInsufficientBalance) {
			t.Fatalf("err = %v", err)
		}
	})

	var withdrawal domain.Transaction
	t.Run("retirada igual ao saldo é aceita", func(t *testing.T) {
		withdrawal, err = s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: btc.ID, TransactionType: "WITHDRAWAL", TransactionDate: day(4), Quantity: "2", UnitPrice: "310000"})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("cancelar entrada que deixaria saldo negativo é bloqueado", func(t *testing.T) {
		if err := s.Transactions.CancelTransaction(ctx, entry.ID); !errors.Is(err, domain.ErrInsufficientBalance) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("cancelar duas vezes", func(t *testing.T) {
		if err := s.Transactions.CancelTransaction(ctx, withdrawal.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.Transactions.CancelTransaction(ctx, withdrawal.ID); !errors.Is(err, domain.ErrTransactionCanceled) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("ativo inexistente ou inativo", func(t *testing.T) {
		_, err := s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: "nope", TransactionType: "ENTRY", TransactionDate: day(5), Quantity: "1"})
		if !errors.Is(err, domain.ErrAssetNotFound) {
			t.Fatalf("inexistente: %v", err)
		}
		eth := mustAsset(t, s, "ETH")
		_ = s.Assets.DeactivateAsset(ctx, eth.ID)
		_, err = s.Transactions.CreateTransaction(ctx, dto.CreateTransactionInput{
			AssetID: eth.ID, TransactionType: "ENTRY", TransactionDate: day(5), Quantity: "1"})
		if !errors.Is(err, domain.ErrAssetInactive) {
			t.Fatalf("inativo: %v", err)
		}
	})

	t.Run("canceladas ficam fora da lista padrão e das posições", func(t *testing.T) {
		rows, _ := s.Transactions.ListTransactions(ctx, dto.TransactionFilter{})
		all, _ := s.Transactions.ListTransactions(ctx, dto.TransactionFilter{IncludeCanceled: true})
		if len(rows) != 2 || len(all) != 3 {
			t.Fatalf("ativas=%d todas=%d", len(rows), len(all))
		}
		ps, _ := s.Transactions.Positions(ctx)
		var p domain.Position
		for _, x := range ps {
			if x.Symbol == "BTC" {
				p = x
			}
		}
		if p.Balance.String() != "2" || p.InvestedValue.String() != "450049.9" || !p.TotalWithdrawn.IsZero() {
			t.Fatalf("posição: %+v", p)
		}
	})
}
