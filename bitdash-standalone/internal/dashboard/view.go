package dashboard

import (
	"fmt"

	"github.com/shopspring/decimal"
	"html/template"
	"sort"
)

// paletteSize é o número de cores categóricas por ativo (--bd-series-1..7).
// A cor de um ativo vem da ordem alfabética do símbolo entre TODOS os ativos
// cadastrados, então é a mesma em todos os gráficos e em qualquer período.
const paletteSize = 7

// ViewModel é o que dashboard/index.html recebe.
type ViewModel struct {
	Selection Selection
	Currency  string
	Periods   []PeriodOption
	Error     string
	// Empty = nenhum ativo e nenhuma transação: mostra o estado vazio.
	Empty bool
	// NoTxInPeriod = há dados, mas nada no período escolhido.
	NoTxInPeriod bool
	PeriodText   string
	Cards        []Card
	Assets       []AssetRow
	Allocation   []LegendItem
	Charts       ChartData
}

// Card é um KPI.
type Card struct {
	Label, Value, Hint string
	Tone               string // "", "positive", "negative"
}

// AssetRow é uma linha da tabela por ativo.
type AssetRow struct {
	Symbol, Name, Quantity, AvgPrice, Invested, Withdrawn, Position, Share string
	SharePct                                                               string
	Color                                                                  template.CSS
}

// LegendItem é um item da legenda da rosca.
type LegendItem struct {
	Symbol, Value, Share string
	Color                template.CSS
}

// ChartData vai como JSON para web/static/js/dashboard.js.
type ChartData struct {
	Currency    string   `json:"currency"`
	Months      []string `json:"months"`
	Entries     []Num    `json:"entries"`
	Withdrawals []Num    `json:"withdrawals"`
	Invested    []Num    `json:"invested"`
	Allocation  []Slice  `json:"allocation"`
}

// Slice é uma fatia da rosca; Slot indexa --bd-series-N.
type Slice struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	Value  Num    `json:"value"`
	Share  Num    `json:"share"`
	Slot   int    `json:"slot"`
}

func colorSlots(assets []Asset, payload Payload) map[string]int {
	symbols := map[string]bool{}
	for _, a := range assets {
		symbols[a.Symbol] = true
	}
	for _, a := range payload.ByAsset {
		symbols[a.Symbol] = true
	}
	list := make([]string, 0, len(symbols))
	for s := range symbols {
		list = append(list, s)
	}
	sort.Strings(list)
	out := make(map[string]int, len(list))
	for i, s := range list {
		out[s] = i%paletteSize + 1
	}
	return out
}

func slotColor(slot int) template.CSS {
	return template.CSS(fmt.Sprintf("var(--bd-series-%d)", slot))
}

func buildView(vm *ViewModel, p Payload, assets []Asset) {
	cur := NormalizeCurrency(vm.Currency)
	vm.Currency = cur
	vm.Charts.Currency = cur
	money := func(d decimal.Decimal) string { return Money(d, cur) }
	if len(assets) == 0 && len(p.ByAsset) == 0 {
		vm.Empty = true
		return
	}
	vm.NoTxInPeriod = p.Summary.TransactionCount == 0
	if vm.Selection.Key == "tudo" && len(p.MonthlyEntries) > 0 {
		vm.PeriodText = DateBR(p.Period.From) + " a " + DateBR(p.Period.To)
	} else if !vm.Selection.From.IsZero() {
		vm.PeriodText = DateBR(vm.Selection.FromStr) + " a " + DateBR(vm.Selection.ToStr)
	}

	s := p.Summary
	netTone := ""
	if s.NetBalance.IsNegative() {
		netTone = "negative"
	}
	vm.Cards = []Card{
		{Label: "Total investido", Value: money(s.TotalEntries.Decimal), Hint: "Entradas no período"},
		{Label: "Total retirado", Value: money(s.TotalWithdrawals.Decimal), Hint: "Retiradas no período"},
		{Label: "Saldo líquido", Value: money(s.NetBalance.Decimal), Hint: "Investido − retirado", Tone: netTone},
		{Label: "Transações", Value: Int(s.TransactionCount), Hint: "Movimentações ativas no período"},
	}

	slots := colorSlots(assets, p)
	for _, a := range p.ByAsset {
		color := slotColor(slots[a.Symbol])
		vm.Assets = append(vm.Assets, AssetRow{
			Symbol: a.Symbol, Name: a.Name,
			Quantity: Quantity(a.Quantity.Decimal), AvgPrice: money(a.AvgPrice.Decimal),
			Invested: money(a.TotalInvested.Decimal), Withdrawn: money(a.TotalWithdrawn.Decimal),
			Position: money(a.PositionCost.Decimal), Share: Pct(a.SharePct.Decimal),
			SharePct: a.SharePct.Decimal.StringFixed(1), Color: color,
		})
		if a.PositionCost.IsPositive() {
			vm.Allocation = append(vm.Allocation, LegendItem{
				Symbol: a.Symbol, Value: money(a.PositionCost.Decimal), Share: Pct(a.SharePct.Decimal), Color: color,
			})
			vm.Charts.Allocation = append(vm.Charts.Allocation, Slice{
				Symbol: a.Symbol, Name: a.Name, Value: a.PositionCost, Share: a.SharePct, Slot: slots[a.Symbol],
			})
		}
	}

	vm.Charts.Months = []string{}
	vm.Charts.Entries, vm.Charts.Withdrawals, vm.Charts.Invested = []Num{}, []Num{}, []Num{}
	for i, m := range p.MonthlyEntries {
		vm.Charts.Months = append(vm.Charts.Months, MonthLabel(m.Month))
		vm.Charts.Entries = append(vm.Charts.Entries, m.Value)
		vm.Charts.Withdrawals = append(vm.Charts.Withdrawals, p.MonthlyWithdrawals[i].Value)
		vm.Charts.Invested = append(vm.Charts.Invested, p.InvestedOverTime[i].Value)
	}
	if vm.Charts.Allocation == nil {
		vm.Charts.Allocation = []Slice{}
	}
}
