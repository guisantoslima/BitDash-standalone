// Package services contém as regras de negócio da aplicação.
package services

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/app/repositories"
	"bitdash-standalone/internal/app/validators"
	"bitdash-standalone/internal/domain"
)

// AssetService aplica as regras de cadastro de ativos.
type AssetService struct {
	repo *repositories.AssetRepository
	now  func() time.Time
}

func NewAssetService(repo *repositories.AssetRepository) *AssetService {
	return &AssetService{repo: repo, now: time.Now}
}

// symbolTaken verifica se o símbolo já pertence a outro ativo (ignorando
// maiúsculas/minúsculas). exceptID permite editar o próprio ativo.
func (s *AssetService) symbolTaken(ctx context.Context, symbol, exceptID string) error {
	existing, err := s.repo.FindBySymbol(ctx, symbol)
	switch {
	case errors.Is(err, domain.ErrAssetNotFound):
		return nil
	case err != nil:
		return err
	case existing.ID != exceptID:
		return domain.ErrAssetSymbolTaken
	}
	return nil
}

// CreateAsset normaliza o símbolo para maiúsculas, garante unicidade e grava
// o ativo como ativo.
func (s *AssetService) CreateAsset(ctx context.Context, in dto.CreateAssetInput) (domain.Asset, error) {
	if err := validators.ValidateCreateAsset(&in); err != nil {
		return domain.Asset{}, err
	}
	if err := s.symbolTaken(ctx, in.Symbol, ""); err != nil {
		return domain.Asset{}, err
	}
	now := s.now()
	a := domain.Asset{ID: uuid.NewString(), Symbol: in.Symbol, Name: in.Name, IsActive: true, CreatedAt: now, UpdatedAt: now}
	if err := a.Validate(); err != nil {
		return domain.Asset{}, err
	}
	if err := s.repo.Create(ctx, a); err != nil {
		return domain.Asset{}, err
	}
	return a, nil
}

// UpdateAsset edita símbolo e nome. A unicidade só é revalidada quando o
// símbolo muda.
func (s *AssetService) UpdateAsset(ctx context.Context, id string, in dto.UpdateAssetInput) (domain.Asset, error) {
	a, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return domain.Asset{}, err
	}
	if err := validators.ValidateUpdateAsset(&in); err != nil {
		return domain.Asset{}, err
	}
	if in.Symbol != a.Symbol {
		if err := s.symbolTaken(ctx, in.Symbol, a.ID); err != nil {
			return domain.Asset{}, err
		}
	}
	a.Symbol, a.Name, a.UpdatedAt = in.Symbol, in.Name, s.now()
	if err := s.repo.Update(ctx, a); err != nil {
		return domain.Asset{}, err
	}
	return a, nil
}

// DeactivateAsset faz soft delete: o ativo some das listas padrão e não
// aceita novas movimentações, mas continua no histórico.
func (s *AssetService) DeactivateAsset(ctx context.Context, id string) error {
	return s.repo.Deactivate(ctx, id, s.now())
}

// ReactivateAsset desfaz a inativação.
func (s *AssetService) ReactivateAsset(ctx context.Context, id string) error {
	return s.repo.Reactivate(ctx, id, s.now())
}

func (s *AssetService) ListAssets(ctx context.Context, includeInactive bool) ([]domain.Asset, error) {
	return s.repo.List(ctx, includeInactive)
}

func (s *AssetService) GetAsset(ctx context.Context, id string) (domain.Asset, error) {
	return s.repo.FindByID(ctx, id)
}
