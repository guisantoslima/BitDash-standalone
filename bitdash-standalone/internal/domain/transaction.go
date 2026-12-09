package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// TransactionType — domínio simplificado da V1 (Blueprint 10.2).
type TransactionType string

const (
	TransactionTypeEntry      TransactionType = "ENTRY"
	TransactionTypeWithdrawal TransactionType = "WITHDRAWAL"
)

// Label devolve o nome do tipo em português, para exibição.
func (t TransactionType) Label() string {
	switch t {
	case TransactionTypeEntry:
		return "Entrada"
	case TransactionTypeWithdrawal:
		return "Retirada"
	}
	return string(t)
}

// TransactionStatus — soft-delete via status, nunca hard delete (ADR de
// segurança / regra 11.2.6 do Blueprint).
type TransactionStatus string

const (
	TransactionStatusActive   TransactionStatus = "ACTIVE"
	TransactionStatusCanceled TransactionStatus = "CANCELED"
)

// Transaction representa uma movimentação financeira do usuário.
//
// Quantidades e valores usam decimal.Decimal (precisão exata) e são gravados
// no SQLite como TEXT (migration 005), nunca como float.
type Transaction struct {
	ID              string            `json:"id"`
	AssetID         string            `json:"asset_id"`
	TransactionType TransactionType   `json:"transaction_type"`
	TransactionDate time.Time         `json:"transaction_date"`
	Quantity        decimal.Decimal   `json:"quantity"`
	UnitPrice       *decimal.Decimal  `json:"unit_price,omitempty"`
	TotalValue      *decimal.Decimal  `json:"total_value,omitempty"`
	FeeAmount       *decimal.Decimal  `json:"fee_amount,omitempty"`
	FeeCurrency     *string           `json:"fee_currency,omitempty"`
	Notes           *string           `json:"notes,omitempty"`
	Source          *string           `json:"source,omitempty"`
	Status          TransactionStatus `json:"status"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// Validate verifica as invariantes mínimas (Blueprint 11.2: quantity > 0,
// tipo deve ser ENTRY/WITHDRAWAL).
func (t *Transaction) Validate() error {
	if t.TransactionType != TransactionTypeEntry && t.TransactionType != TransactionTypeWithdrawal {
		return ErrInvalidTransactionType
	}
	if !t.Quantity.IsPositive() {
		return ErrInvalidQuantity
	}
	if t.AssetID == "" {
		return ErrInvalidTransactionInput
	}
	return nil
}

// CalculateTotalValue aplica a regra: total_value = quantity * unit_price,
// quando total_value não foi informado explicitamente (Blueprint 11.2.4).
func (t *Transaction) CalculateTotalValue() {
	if t.TotalValue == nil && t.UnitPrice != nil {
		v := t.Quantity.Mul(*t.UnitPrice)
		t.TotalValue = &v
	}
}

// Position é o saldo consolidado de um ativo, considerando apenas
// movimentações ativas.
type Position struct {
	AssetID         string          `json:"asset_id"`
	Symbol          string          `json:"symbol"`
	Name            string          `json:"name"`
	IsActive        bool            `json:"is_active"`
	TotalEntries    decimal.Decimal `json:"total_entries"`
	TotalWithdrawn  decimal.Decimal `json:"total_withdrawn"`
	Balance         decimal.Decimal `json:"balance"`
	InvestedValue   decimal.Decimal `json:"invested_value"`
	WithdrawnValue  decimal.Decimal `json:"withdrawn_value"`
	TotalFees       decimal.Decimal `json:"total_fees"`
	TransactionsQty int             `json:"transactions_count"`
}
