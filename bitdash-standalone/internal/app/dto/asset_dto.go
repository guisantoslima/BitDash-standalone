// Package dto define os payloads de entrada e saída da camada de aplicação,
// separados das entidades de domínio.
package dto

// CreateAssetInput é o payload para cadastrar um ativo.
type CreateAssetInput struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
}

// UpdateAssetInput é o payload para editar um ativo.
type UpdateAssetInput struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
}

// AssetOutput é a representação de saída de um ativo.
type AssetOutput struct {
	ID        string `json:"id"`
	Symbol    string `json:"symbol"`
	Name      string `json:"name"`
	IsActive  bool   `json:"is_active"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}
