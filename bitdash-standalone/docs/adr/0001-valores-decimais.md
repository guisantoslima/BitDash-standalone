# ADR 0001: quantidades e valores como decimal exato

- Status: aceita (09/12/2026)
- Issue: #33

## Contexto
`quantity`, `unit_price`, `total_value` e `fee_amount` eram `REAL` no SQLite e
`float64` no Go. Somas e preço médio acumulam erro de arredondamento
(`0.1 + 0.2 = 0.30000000000000004`), o que é inaceitável para saldo de cripto
com até 8 casas (satoshis) e valores em reais.

## Decisão
Opção 2 da issue: `TEXT` com o decimal escrito em notação simples
(ex: `"0.00012345"`) e `github.com/shopspring/decimal` no Go.

- Migration `005_transactions_decimal_text.sql` recria `transactions` com as
  colunas em `TEXT` e converte os dados existentes (`CAST(... AS TEXT)`).
  Nomes de colunas não mudam.
- `domain.Transaction` usa `decimal.Decimal`; a API JSON devolve os valores
  como string (`"quantity": "0.5"`), sem perda.
- Entrada aceita ponto ou vírgula decimal (`"1,5"`); telas exibem no padrão
  pt-BR (`1.234,56`) sem arredondar.
- O cálculo é feito só em Go, sem outro runtime lendo o banco ([ADR 0002](0002-calculo-somente-em-go.md)).

## Consequências
- Ordenação e somas devem ser feitas no Go, não com `SUM()` do SQLite
  (que converte para float). Hoje `TransactionService.Positions()` faz isso.
- Teste `0,1 + 0,2 = 0,3 exatamente` em
  `internal/app/repositories/repositories_test.go`.
