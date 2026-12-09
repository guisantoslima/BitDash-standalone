// Package dashboard implementa o painel da carteira (épico #34).
//
// No v0 o cálculo é feito em Go (#35), com o mesmo formato de saída do
// analytics/scripts/calc_dashboard.py, para o motor Python poder assumir na
// v1 (#37) sem mudar a tela. Valores usam shopspring/decimal, nunca float.
package dashboard

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// Tipos de transação (espelham domain.TransactionType).
const (
	TypeEntry      = "ENTRY"
	TypeWithdrawal = "WITHDRAWAL"
)

const dateLayout = "2006-01-02"

// Tx é a visão mínima de uma transação ATIVA que o painel precisa.
type Tx struct {
	AssetID  string
	Symbol   string
	Name     string
	Type     string
	Date     time.Time
	Quantity decimal.Decimal
	// Value é total_value; se ausente, quantity × unit_price; senão zero.
	Value decimal.Decimal
}

// Asset identifica um ativo cadastrado (para cores estáveis por ativo).
type Asset struct {
	ID     string
	Symbol string
	Name   string
}

// Num serializa um decimal como número JSON (sem aspas), como o Python faz.
type Num struct{ decimal.Decimal }

// MarshalJSON implementa json.Marshaler.
func (n Num) MarshalJSON() ([]byte, error) { return []byte(n.Decimal.String()), nil }

func money(d decimal.Decimal) Num { return Num{d.Round(2)} }

// Payload é o contrato do painel (Blueprint seção 15, issue #35).
type Payload struct {
	Period             Period          `json:"period"`
	Summary            Summary         `json:"summary"`
	ByAsset            []AssetPosition `json:"by_asset"`
	MonthlyEntries     []MonthValue    `json:"monthly_entries"`
	MonthlyWithdrawals []MonthValue    `json:"monthly_withdrawals"`
	// InvestedOverTime é o saldo investido acumulado (entradas − retiradas)
	// no fim de cada mês, considerando todo o histórico até aquele mês.
	InvestedOverTime []MonthValue `json:"invested_over_time"`
}

// Period é o intervalo efetivamente calculado (datas inclusivas).
type Period struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Summary são os KPIs do período.
type Summary struct {
	TotalEntries     Num `json:"total_entries"`
	TotalWithdrawals Num `json:"total_withdrawals"`
	NetBalance       Num `json:"net_balance"`
	TransactionCount int `json:"transaction_count"`
}

// AssetPosition é a posição de um ativo na data final do período.
type AssetPosition struct {
	AssetID string `json:"asset_id"`
	Symbol  string `json:"symbol"`
	Name    string `json:"name"`
	// Quantity = entradas − retiradas.
	Quantity Num `json:"quantity"`
	// AvgPrice é o preço médio de compra (custo médio ponderado; retirada
	// não altera o preço médio).
	AvgPrice Num `json:"avg_price"`
	// TotalInvested = soma das entradas; TotalWithdrawn = soma das retiradas.
	TotalInvested  Num `json:"total_invested"`
	TotalWithdrawn Num `json:"total_withdrawn"`
	// PositionCost = Quantity × AvgPrice (base da distribuição da carteira).
	PositionCost Num `json:"position_cost"`
	SharePct     Num `json:"share_pct"`
}

// MonthValue é um ponto mensal ("2026-03").
type MonthValue struct {
	Month string `json:"month"`
	Value Num    `json:"value"`
}

type position struct {
	asset              Asset
	qty, cost, in, out decimal.Decimal
}

func (p *position) apply(t Tx) {
	if t.Type == TypeEntry {
		p.qty = p.qty.Add(t.Quantity)
		p.cost = p.cost.Add(t.Value)
		p.in = p.in.Add(t.Value)
		return
	}
	p.out = p.out.Add(t.Value)
	if p.qty.IsPositive() {
		ratio := decimal.Min(t.Quantity.Div(p.qty), decimal.NewFromInt(1))
		p.cost = p.cost.Sub(p.cost.Mul(ratio))
	}
	p.qty = p.qty.Sub(t.Quantity)
	if !p.qty.IsPositive() {
		p.qty, p.cost = decimal.Zero, decimal.Zero
	}
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Compute calcula o painel para [from, to] (datas inclusivas). Um `from`
// zero significa "desde a primeira transação". Transações fora do período
// contam para posição e acumulado, mas não para os KPIs do período.
func Compute(txs []Tx, from, to time.Time) Payload {
	to = dateOnly(to)
	sorted := append([]Tx(nil), txs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Date.Before(sorted[j].Date) })

	if from.IsZero() && len(sorted) > 0 {
		from = sorted[0].Date
	}
	if from.IsZero() {
		from = to
	}
	from = dateOnly(from)

	p := Payload{
		Period:             Period{From: from.Format(dateLayout), To: to.Format(dateLayout)},
		ByAsset:            []AssetPosition{},
		MonthlyEntries:     []MonthValue{},
		MonthlyWithdrawals: []MonthValue{},
		InvestedOverTime:   []MonthValue{},
	}

	// Séries começam no mês de `from`, ou no da primeira transação se for
	// posterior; sem transação até `to`, as listas ficam vazias.
	var first time.Time
	for _, t := range sorted {
		if !dateOnly(t.Date).After(to) {
			first = t.Date
			break
		}
	}
	if first.IsZero() {
		p.Summary = Summary{TotalEntries: money(decimal.Zero), TotalWithdrawals: money(decimal.Zero), NetBalance: money(decimal.Zero)}
		return p
	}
	seriesStart := monthStart(from)
	if ms := monthStart(first); ms.After(seriesStart) {
		seriesStart = ms
	}

	positions := map[string]*position{}
	var order []string
	in, out := decimal.Zero, decimal.Zero
	netAll := decimal.Zero
	count := 0
	monthIn := map[string]decimal.Decimal{}
	monthOut := map[string]decimal.Decimal{}

	i := 0
	applyUntil := func(limit time.Time) {
		for ; i < len(sorted) && !dateOnly(sorted[i].Date).After(limit); i++ {
			t := sorted[i]
			key := t.AssetID
			if key == "" {
				key = t.Symbol
			}
			pos, ok := positions[key]
			if !ok {
				pos = &position{asset: Asset{ID: t.AssetID, Symbol: t.Symbol, Name: t.Name}}
				positions[key] = pos
				order = append(order, key)
			}
			pos.apply(t)
			if t.Type == TypeEntry {
				netAll = netAll.Add(t.Value)
			} else {
				netAll = netAll.Sub(t.Value)
			}
			if dateOnly(t.Date).Before(from) {
				continue
			}
			count++
			m := t.Date.Format("2006-01")
			if t.Type == TypeEntry {
				in = in.Add(t.Value)
				monthIn[m] = monthIn[m].Add(t.Value)
			} else {
				out = out.Add(t.Value)
				monthOut[m] = monthOut[m].Add(t.Value)
			}
		}
	}

	// Histórico anterior ao início das séries.
	applyUntil(seriesStart.AddDate(0, 0, -1))
	for m := seriesStart; !m.After(to); m = m.AddDate(0, 1, 0) {
		end := m.AddDate(0, 1, -1)
		if end.After(to) {
			end = to
		}
		applyUntil(end)
		key := m.Format("2006-01")
		p.MonthlyEntries = append(p.MonthlyEntries, MonthValue{key, money(monthIn[key])})
		p.MonthlyWithdrawals = append(p.MonthlyWithdrawals, MonthValue{key, money(monthOut[key])})
		p.InvestedOverTime = append(p.InvestedOverTime, MonthValue{key, money(netAll)})
	}
	applyUntil(to)

	p.Summary = Summary{
		TotalEntries:     money(in),
		TotalWithdrawals: money(out),
		NetBalance:       money(in.Sub(out)),
		TransactionCount: count,
	}

	totalCost := decimal.Zero
	for _, k := range order {
		totalCost = totalCost.Add(positions[k].cost)
	}
	for _, k := range order {
		pos := positions[k]
		ap := AssetPosition{
			AssetID:        pos.asset.ID,
			Symbol:         pos.asset.Symbol,
			Name:           pos.asset.Name,
			Quantity:       Num{pos.qty.Round(8)},
			AvgPrice:       money(decimal.Zero),
			TotalInvested:  money(pos.in),
			TotalWithdrawn: money(pos.out),
			PositionCost:   money(pos.cost),
			SharePct:       money(decimal.Zero),
		}
		if pos.qty.IsPositive() {
			ap.AvgPrice = money(pos.cost.DivRound(pos.qty, 8))
		}
		if totalCost.IsPositive() {
			ap.SharePct = money(pos.cost.Mul(decimal.NewFromInt(100)).DivRound(totalCost, 8))
		}
		p.ByAsset = append(p.ByAsset, ap)
	}
	sort.SliceStable(p.ByAsset, func(a, b int) bool {
		return p.ByAsset[a].PositionCost.GreaterThan(p.ByAsset[b].PositionCost.Decimal)
	})
	return p
}
