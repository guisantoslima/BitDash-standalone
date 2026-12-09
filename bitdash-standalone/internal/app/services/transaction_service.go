package services

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/app/repositories"
	"bitdash-standalone/internal/app/validators"
	"bitdash-standalone/internal/domain"
)

// TransactionService aplica as regras de entradas e retiradas.
type TransactionService struct {
	assets *repositories.AssetRepository
	repo   *repositories.TransactionRepository
	now    func() time.Time
}

func NewTransactionService(assets *repositories.AssetRepository, repo *repositories.TransactionRepository) *TransactionService {
	return &TransactionService{assets: assets, repo: repo, now: time.Now}
}

// CreateTransaction registra uma entrada ou retirada. Regras:
//   - o ativo precisa existir e estar ativo;
//   - quantidade > 0 e valores não negativos (validator);
//   - total_value = quantity * unit_price quando não informado;
//   - uma retirada nunca pode deixar o saldo negativo em nenhum momento da
//     linha do tempo (considerando a data da movimentação).
func (s *TransactionService) CreateTransaction(ctx context.Context, in dto.CreateTransactionInput) (domain.Transaction, error) {
	now := s.now()
	p, err := validators.ValidateCreateTransaction(in, now)
	if err != nil {
		return domain.Transaction{}, err
	}
	asset, err := s.assets.FindByID(ctx, p.AssetID)
	if err != nil {
		return domain.Transaction{}, err
	}
	if !asset.IsActive {
		return domain.Transaction{}, domain.ErrAssetInactive
	}

	t := domain.Transaction{
		ID: uuid.NewString(), AssetID: asset.ID, TransactionType: p.Type, TransactionDate: p.Date,
		Quantity: p.Quantity, UnitPrice: p.UnitPrice, TotalValue: p.TotalValue, FeeAmount: p.FeeAmount,
		FeeCurrency: p.FeeCurrency, Notes: p.Notes, Source: p.Source,
		Status: domain.TransactionStatusActive, CreatedAt: now, UpdatedAt: now,
	}
	t.CalculateTotalValue()
	if err := t.Validate(); err != nil {
		return domain.Transaction{}, err
	}

	if t.TransactionType == domain.TransactionTypeWithdrawal {
		existing, err := s.repo.ListActiveByAsset(ctx, asset.ID)
		if err != nil {
			return domain.Transaction{}, err
		}
		if !balanceNeverNegative(append(existing, t)) {
			return domain.Transaction{}, domain.ErrInsufficientBalance
		}
	}

	if err := s.repo.Create(ctx, t); err != nil {
		return domain.Transaction{}, err
	}
	return t, nil
}

// CancelTransaction faz soft delete. Cancelar uma entrada é bloqueado se
// isso deixar o saldo negativo por causa de retiradas posteriores.
func (s *TransactionService) CancelTransaction(ctx context.Context, id string) error {
	row, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if row.Status == domain.TransactionStatusCanceled {
		return domain.ErrTransactionCanceled
	}
	if row.TransactionType == domain.TransactionTypeEntry {
		existing, err := s.repo.ListActiveByAsset(ctx, row.AssetID)
		if err != nil {
			return err
		}
		remaining := existing[:0]
		for _, t := range existing {
			if t.ID != id {
				remaining = append(remaining, t)
			}
		}
		if !balanceNeverNegative(remaining) {
			return domain.ErrInsufficientBalance
		}
	}
	return s.repo.Cancel(ctx, id, s.now())
}

func (s *TransactionService) GetTransaction(ctx context.Context, id string) (repositories.TransactionRow, error) {
	return s.repo.FindByID(ctx, id)
}

func (s *TransactionService) ListTransactions(ctx context.Context, f dto.TransactionFilter) ([]repositories.TransactionRow, error) {
	return s.repo.List(ctx, f)
}

// Positions devolve o saldo consolidado por ativo (inclui ativos inativos que
// ainda tenham histórico). Pensado para ser reutilizado pelo dashboard.
func (s *TransactionService) Positions(ctx context.Context) ([]domain.Position, error) {
	assets, err := s.assets.List(ctx, true)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.List(ctx, dto.TransactionFilter{})
	if err != nil {
		return nil, err
	}
	byAsset := map[string]*domain.Position{}
	out := make([]domain.Position, 0, len(assets))
	for _, a := range assets {
		out = append(out, domain.Position{AssetID: a.ID, Symbol: a.Symbol, Name: a.Name, IsActive: a.IsActive})
	}
	for i := range out {
		byAsset[out[i].AssetID] = &out[i]
	}
	for _, r := range rows {
		p := byAsset[r.AssetID]
		if p == nil {
			continue
		}
		p.TransactionsQty++
		value := decimal.Zero
		if r.TotalValue != nil {
			value = *r.TotalValue
		}
		if r.FeeAmount != nil {
			p.TotalFees = p.TotalFees.Add(*r.FeeAmount)
		}
		if r.TransactionType == domain.TransactionTypeEntry {
			p.TotalEntries = p.TotalEntries.Add(r.Quantity)
			p.InvestedValue = p.InvestedValue.Add(value)
		} else {
			p.TotalWithdrawn = p.TotalWithdrawn.Add(r.Quantity)
			p.WithdrawnValue = p.WithdrawnValue.Add(value)
		}
	}
	filtered := out[:0]
	for _, p := range out {
		p.Balance = p.TotalEntries.Sub(p.TotalWithdrawn)
		if p.IsActive || p.TransactionsQty > 0 {
			filtered = append(filtered, p)
		}
	}
	return filtered, nil
}

// balanceNeverNegative percorre as movimentações em ordem cronológica e
// confirma que o saldo nunca fica abaixo de zero.
func balanceNeverNegative(ts []domain.Transaction) bool {
	sorted := append([]domain.Transaction(nil), ts...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].TransactionDate.Equal(sorted[j].TransactionDate) {
			// No mesmo instante, entradas contam antes das retiradas.
			return sorted[i].TransactionType == domain.TransactionTypeEntry &&
				sorted[j].TransactionType != domain.TransactionTypeEntry
		}
		return sorted[i].TransactionDate.Before(sorted[j].TransactionDate)
	})
	balance := decimal.Zero
	for _, t := range sorted {
		if t.TransactionType == domain.TransactionTypeEntry {
			balance = balance.Add(t.Quantity)
		} else {
			balance = balance.Sub(t.Quantity)
		}
		if balance.IsNegative() {
			return false
		}
	}
	return true
}
