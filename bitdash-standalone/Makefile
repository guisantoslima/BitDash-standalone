
.PHONY: dev test migrate seed package

# Sobe a aplicação em modo desenvolvimento
dev:
	go run ./cmd/bitdash

# Executa a suite de testes Go
test:
	go test ./... -v

# Aplica migrations manualmente (útil para debug; o app já aplica no startup)
migrate:
	go run ./cmd/bitdash --migrate-only

# Cria dados de exemplo (BTC, ETH, SOL e 30 transações) no cofre vazio.
# Uso: BITDASH_VAULT_PASSWORD=suasenha make seed
seed:
	go run ./cmd/bitdash --seed

# Gera o binário de distribuição
package:
	go build -o bin/bitdash ./cmd/bitdash

