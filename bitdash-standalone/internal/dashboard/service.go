package dashboard

import (
	"context"
	"time"
)

// Service calcula o painel a partir de uma TransactionSource (#35).
type Service struct {
	Source TransactionSource
}

// Summary devolve o contrato do painel para [from, to]. `from` zero
// significa "desde a primeira transação".
func (s Service) Summary(ctx context.Context, from, to time.Time) (Payload, error) {
	txs, err := s.Source.ActiveTransactions(ctx)
	if err != nil {
		return Payload{}, err
	}
	return Compute(txs, from, to), nil
}
