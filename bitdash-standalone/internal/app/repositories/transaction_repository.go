package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/domain"
)

// TransactionRepository persiste movimentações. Valores decimais são gravados
// como TEXT (migration 005) para manter a precisão exata.
type TransactionRepository struct {
	db *sql.DB
}

func NewTransactionRepository(db *sql.DB) *TransactionRepository {
	return &TransactionRepository{db: db}
}

const transactionColumns = `t.id, t.asset_id, t.transaction_type, t.transaction_date, t.quantity,
	t.unit_price, t.total_value, t.fee_amount, t.fee_currency, t.notes, t.source,
	t.status, t.created_at, t.updated_at`

// TransactionRow é a movimentação acompanhada do símbolo e nome do ativo,
// para exibição em listas.
type TransactionRow struct {
	domain.Transaction
	AssetSymbol string `json:"asset_symbol"`
	AssetName   string `json:"asset_name"`
}

func decimalPtrToNull(d *decimal.Decimal) sql.NullString {
	if d == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: d.String(), Valid: true}
}

func strPtrToNull(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func nullToDecimalPtr(n sql.NullString) (*decimal.Decimal, error) {
	if !n.Valid || n.String == "" {
		return nil, nil
	}
	d, err := decimal.NewFromString(n.String)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func nullToStrPtr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	s := n.String
	return &s
}

func scanTransaction(row rowScanner, extra ...any) (domain.Transaction, error) {
	var (
		t                                     domain.Transaction
		txType, status, date, qty             string
		createdAt, updatedAt                  string
		price, total, fee, feeCur, notes, src sql.NullString
	)
	dest := []any{&t.ID, &t.AssetID, &txType, &date, &qty, &price, &total, &fee, &feeCur, &notes, &src, &status, &createdAt, &updatedAt}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return t, err
	}
	t.TransactionType = domain.TransactionType(txType)
	t.Status = domain.TransactionStatus(status)
	var err error
	if t.TransactionDate, err = parseTime(date); err != nil {
		return t, fmt.Errorf("transaction_date inválido: %w", err)
	}
	if t.Quantity, err = decimal.NewFromString(qty); err != nil {
		return t, fmt.Errorf("quantity inválido: %w", err)
	}
	if t.UnitPrice, err = nullToDecimalPtr(price); err != nil {
		return t, err
	}
	if t.TotalValue, err = nullToDecimalPtr(total); err != nil {
		return t, err
	}
	if t.FeeAmount, err = nullToDecimalPtr(fee); err != nil {
		return t, err
	}
	t.FeeCurrency, t.Notes, t.Source = nullToStrPtr(feeCur), nullToStrPtr(notes), nullToStrPtr(src)
	if t.CreatedAt, err = parseTime(createdAt); err != nil {
		return t, err
	}
	if t.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return t, err
	}
	return t, nil
}

func (r *TransactionRepository) Create(ctx context.Context, t domain.Transaction) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO transactions (id, asset_id, transaction_type,
		transaction_date, quantity, unit_price, total_value, fee_amount, fee_currency, notes,
		source, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.AssetID, string(t.TransactionType), formatTime(t.TransactionDate), t.Quantity.String(),
		decimalPtrToNull(t.UnitPrice), decimalPtrToNull(t.TotalValue), decimalPtrToNull(t.FeeAmount),
		strPtrToNull(t.FeeCurrency), strPtrToNull(t.Notes), strPtrToNull(t.Source),
		string(t.Status), formatTime(t.CreatedAt), formatTime(t.UpdatedAt))
	return err
}

func (r *TransactionRepository) FindByID(ctx context.Context, id string) (TransactionRow, error) {
	var row TransactionRow
	t, err := scanTransaction(r.db.QueryRowContext(ctx,
		"SELECT "+transactionColumns+", a.symbol, a.name FROM transactions t JOIN assets a ON a.id = t.asset_id WHERE t.id = ?", id),
		&row.AssetSymbol, &row.AssetName)
	if errors.Is(err, sql.ErrNoRows) {
		return row, domain.ErrTransactionNotFound
	}
	row.Transaction = t
	return row, err
}

// List devolve as movimentações da mais recente para a mais antiga.
func (r *TransactionRepository) List(ctx context.Context, f dto.TransactionFilter) ([]TransactionRow, error) {
	var (
		where []string
		args  []any
	)
	if !f.IncludeCanceled {
		where = append(where, "t.status = 'ACTIVE'")
	}
	if f.AssetID != "" {
		where = append(where, "t.asset_id = ?")
		args = append(args, f.AssetID)
	}
	if !f.From.IsZero() {
		where = append(where, "t.transaction_date >= ?")
		args = append(args, formatTime(f.From))
	}
	if !f.To.IsZero() {
		where = append(where, "t.transaction_date <= ?")
		args = append(args, formatTime(f.To))
	}
	if f.TransactionType != "" {
		where = append(where, "t.transaction_type = ?")
		args = append(args, f.TransactionType)
	}
	q := "SELECT " + transactionColumns + ", a.symbol, a.name FROM transactions t JOIN assets a ON a.id = t.asset_id"
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY t.transaction_date DESC, t.created_at DESC"

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TransactionRow
	for rows.Next() {
		var row TransactionRow
		t, err := scanTransaction(rows, &row.AssetSymbol, &row.AssetName)
		if err != nil {
			return nil, err
		}
		row.Transaction = t
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListActiveByAsset devolve as movimentações ativas de um ativo, em ordem
// cronológica (usado no cálculo de saldo).
func (r *TransactionRepository) ListActiveByAsset(ctx context.Context, assetID string) ([]domain.Transaction, error) {
	rows, err := r.db.QueryContext(ctx,
		"SELECT "+transactionColumns+" FROM transactions t WHERE t.asset_id = ? AND t.status = 'ACTIVE' ORDER BY t.transaction_date, t.created_at",
		assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Transaction
	for rows.Next() {
		t, err := scanTransaction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Cancel marca a movimentação como CANCELED (nunca apaga o registro).
func (r *TransactionRepository) Cancel(ctx context.Context, id string, now time.Time) error {
	res, err := r.db.ExecContext(ctx,
		"UPDATE transactions SET status = 'CANCELED', updated_at = ? WHERE id = ? AND status = 'ACTIVE'",
		formatTime(now), id)
	if err != nil {
		return err
	}
	return requireOneRow(res, domain.ErrTransactionCanceled)
}
