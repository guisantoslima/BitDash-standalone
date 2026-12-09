# ADR 0002: cálculo do painel só em Go

- Status: aceita (09/12/2026)
- Issue: #58 (substitui o #37)

## Contexto
O plano original era uma arquitetura "dual runtime": Go como host e um motor
analítico em Python (`analytics/scripts/calc_dashboard.py`) para o painel e os
relatórios (#37). Na prática:

- Todo o cálculo do painel já é feito em Go (`internal/dashboard`), com
  decimais exatos (ADR 0001) e testes.
- O script Python era um stub que devolvia um JSON vazio, e o esboço usava
  `float`, o que conflita com a ADR 0001.
- Exigir Python instalado quebra a proposta de executável único e offline:
  o usuário teria de instalar e manter um interpretador e dependências.

## Decisão
O BitDash fica 100% em Go. O motor Python é removido (pasta `analytics/`,
`BITDASH_PYTHON_PATH`, erros de domínio, job `python` do CI) e o #37 é
cancelado. Indicadores, consolidações, exportações e backups futuros são
implementados em Go.

## Consequências
- Um executável único, sem runtime externo, que roda offline em qualquer pasta.
- Uma só implementação de decimal (`shopspring/decimal`) e um só conjunto de
  testes para o cálculo.
- O CI fica com dois checks: `go` e `build`.
- Se um dia houver análises que só fazem sentido em outra linguagem, elas
  entram como ferramenta separada que lê uma exportação, nunca como requisito
  para abrir o app.
