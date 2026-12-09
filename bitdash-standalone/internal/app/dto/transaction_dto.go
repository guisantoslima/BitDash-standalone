package dto

import "time"

// CreateTransactionInput é o payload para registrar uma movimentação.
//
// Quantidades e valores chegam como texto (ex: "0.015" ou "0,015") para não
// passar por float em nenhum momento. A data aceita "2006-01-02",
// "2006-01-02T15:04" (input datetime-local) ou RFC 3339.
type CreateTransactionInput struct {
	AssetID         string `json:"asset_id"`
	TransactionType string `json:"transaction_type"`
	TransactionDate string `json:"transaction_date"`
	Quantity        string `json:"quantity"`
	UnitPrice       string `json:"unit_price"`
	TotalValue      string `json:"total_value"`
	FeeAmount       string `json:"fee_amount"`
	FeeCurrency     string `json:"fee_currency"`
	Notes           string `json:"notes"`
	Source          string `json:"source"`
}

// TransactionFilter filtra a listagem de movimentações.
type TransactionFilter struct {
	AssetID         string
	TransactionType string
	From, To        time.Time // período (inclusive); zero = sem limite
	IncludeCanceled bool
}
