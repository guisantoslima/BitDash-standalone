// Package repositories concentra o acesso ao SQLite. Todas as consultas usam
// parâmetros (?) e nunca concatenação de strings (ADR de segurança).
package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"bitdash-standalone/internal/domain"
)

const timeLayout = time.RFC3339Nano

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) { return time.Parse(timeLayout, s) }

// AssetRepository persiste ativos na tabela assets.
type AssetRepository struct {
	db *sql.DB
}

func NewAssetRepository(db *sql.DB) *AssetRepository {
	return &AssetRepository{db: db}
}

const assetColumns = "id, symbol, name, is_active, created_at, updated_at"

type rowScanner interface{ Scan(dest ...any) error }

func scanAsset(row rowScanner) (domain.Asset, error) {
	var (
		a                    domain.Asset
		active               int
		createdAt, updatedAt string
	)
	if err := row.Scan(&a.ID, &a.Symbol, &a.Name, &active, &createdAt, &updatedAt); err != nil {
		return a, err
	}
	a.IsActive = active == 1
	var err error
	if a.CreatedAt, err = parseTime(createdAt); err != nil {
		return a, fmt.Errorf("created_at inválido: %w", err)
	}
	if a.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return a, fmt.Errorf("updated_at inválido: %w", err)
	}
	return a, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (r *AssetRepository) Create(ctx context.Context, a domain.Asset) error {
	_, err := r.db.ExecContext(ctx,
		"INSERT INTO assets ("+assetColumns+") VALUES (?, ?, ?, ?, ?, ?)",
		a.ID, a.Symbol, a.Name, boolToInt(a.IsActive), formatTime(a.CreatedAt), formatTime(a.UpdatedAt))
	return err
}

func (r *AssetRepository) FindByID(ctx context.Context, id string) (domain.Asset, error) {
	a, err := scanAsset(r.db.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrAssetNotFound
	}
	return a, err
}

// FindBySymbol busca sem diferenciar maiúsculas/minúsculas.
func (r *AssetRepository) FindBySymbol(ctx context.Context, symbol string) (domain.Asset, error) {
	a, err := scanAsset(r.db.QueryRowContext(ctx,
		"SELECT "+assetColumns+" FROM assets WHERE symbol = ? COLLATE NOCASE", symbol))
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrAssetNotFound
	}
	return a, err
}

// List devolve os ativos ordenados por símbolo. Inativos só entram quando
// includeInactive é true.
func (r *AssetRepository) List(ctx context.Context, includeInactive bool) ([]domain.Asset, error) {
	q := "SELECT " + assetColumns + " FROM assets"
	if !includeInactive {
		q += " WHERE is_active = 1"
	}
	q += " ORDER BY symbol"
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *AssetRepository) Update(ctx context.Context, a domain.Asset) error {
	res, err := r.db.ExecContext(ctx,
		"UPDATE assets SET symbol = ?, name = ?, is_active = ?, updated_at = ? WHERE id = ?",
		a.Symbol, a.Name, boolToInt(a.IsActive), formatTime(a.UpdatedAt), a.ID)
	if err != nil {
		return err
	}
	return requireOneRow(res, domain.ErrAssetNotFound)
}

// SetActive ativa ou inativa um ativo (soft delete: o registro nunca é removido).
func (r *AssetRepository) SetActive(ctx context.Context, id string, active bool, now time.Time) error {
	res, err := r.db.ExecContext(ctx,
		"UPDATE assets SET is_active = ?, updated_at = ? WHERE id = ?",
		boolToInt(active), formatTime(now), id)
	if err != nil {
		return err
	}
	return requireOneRow(res, domain.ErrAssetNotFound)
}

// Deactivate inativa o ativo.
func (r *AssetRepository) Deactivate(ctx context.Context, id string, now time.Time) error {
	return r.SetActive(ctx, id, false, now)
}

// Reactivate reativa o ativo.
func (r *AssetRepository) Reactivate(ctx context.Context, id string, now time.Time) error {
	return r.SetActive(ctx, id, true, now)
}

// HasTransactions informa se há movimentações (ativas ou canceladas) do ativo.
func (r *AssetRepository) HasTransactions(ctx context.Context, id string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM transactions WHERE asset_id = ?", id).Scan(&n)
	return n > 0, err
}

func requireOneRow(res sql.Result, notFound error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound
	}
	return nil
}
