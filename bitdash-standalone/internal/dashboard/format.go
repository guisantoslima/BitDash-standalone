package dashboard

import (
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

var monthNames = [...]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}

// groupThousands formata um decimal em pt-BR ("12.345,67") com `places`
// casas.
func groupThousands(d decimal.Decimal, places int32) string {
	neg := d.IsNegative()
	s := d.Abs().StringFixed(places)
	intPart, frac, _ := strings.Cut(s, ".")

	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += "," + frac
	}
	if neg && strings.Trim(out, "0.,") != "" {
		out = "-" + out
	}
	return out
}

// Moedas base aceitas no piloto (settings.base_currency).
var currencySymbols = map[string]string{"BRL": "R$", "USD": "US$", "EUR": "€"}

// DefaultCurrency é usada quando base_currency não foi definida.
const DefaultCurrency = "BRL"

// NormalizeCurrency devolve um código suportado (BRL, USD ou EUR).
func NormalizeCurrency(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if _, ok := currencySymbols[code]; ok {
		return code
	}
	return DefaultCurrency
}

// Money formata no padrão pt-BR com o símbolo da moeda base:
// "R$ 12.345,67", "US$ 12.345,67", "€ 12.345,67".
func Money(d decimal.Decimal, currency string) string {
	sym := currencySymbols[NormalizeCurrency(currency)]
	if d.Round(2).IsNegative() {
		return "-" + sym + " " + groupThousands(d.Neg(), 2)
	}
	return sym + " " + groupThousands(d, 2)
}

// BRL formata valores em reais: "R$ 12.345,67".
func BRL(d decimal.Decimal) string { return Money(d, "BRL") }

// Quantity formata quantidades de cripto com até 8 casas, sem zeros à direita.
func Quantity(d decimal.Decimal) string {
	s := groupThousands(d, 8)
	if strings.Contains(s, ",") {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ",")
	}
	return s
}

// Pct formata percentuais: "54,8%".
func Pct(d decimal.Decimal) string { return groupThousands(d, 1) + "%" }

// Int formata inteiros com separador de milhar.
func Int(n int) string { return groupThousands(decimal.NewFromInt(int64(n)), 0) }

// MonthLabel converte "2026-03" em "mar/26".
func MonthLabel(key string) string {
	y, m, ok := strings.Cut(key, "-")
	mi, err := strconv.Atoi(m)
	if !ok || err != nil || mi < 1 || mi > 12 || len(y) != 4 {
		return key
	}
	return monthNames[mi-1] + "/" + y[2:]
}

// DateBR converte "2026-03-05" em "05/03/2026".
func DateBR(iso string) string {
	if len(iso) != 10 {
		return iso
	}
	return iso[8:10] + "/" + iso[5:7] + "/" + iso[0:4]
}
