package validators

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"bitdash-standalone/internal/app/dto"
)

const (
	MinNameLen = 2
	MaxNameLen = 60
)

// Símbolo: 2 a 10 letras A-Z ou números (ex: BTC, USDT, 1INCH).
var symbolPattern = regexp.MustCompile(`^[A-Z0-9]{2,10}$`)

// NormalizeSymbol remove espaços e converte para maiúsculas ("btc " -> "BTC").
func NormalizeSymbol(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// ValidateAsset valida símbolo (obrigatório, 2 a 10 letras ou números) e
// nome (obrigatório, 2 a 60 caracteres). Os campos são normalizados in-place.
func ValidateAsset(symbol, name *string) error {
	ve := &ValidationError{}
	*symbol = NormalizeSymbol(*symbol)
	*name = strings.TrimSpace(*name)

	switch {
	case *symbol == "":
		ve.add("symbol", "Informe o símbolo do ativo")
	case !symbolPattern.MatchString(*symbol):
		ve.add("symbol", "Use de 2 a 10 letras ou números (ex: BTC)")
	}
	switch {
	case *name == "":
		ve.add("name", "Informe o nome do ativo")
	case utf8.RuneCountInString(*name) < MinNameLen || utf8.RuneCountInString(*name) > MaxNameLen:
		ve.add("name", "Use de 2 a 60 caracteres")
	}
	return ve.orNil()
}

// ValidateCreateAsset valida e normaliza o payload de criação.
func ValidateCreateAsset(in *dto.CreateAssetInput) error {
	return ValidateAsset(&in.Symbol, &in.Name)
}

// ValidateUpdateAsset valida e normaliza o payload de edição.
func ValidateUpdateAsset(in *dto.UpdateAssetInput) error {
	return ValidateAsset(&in.Symbol, &in.Name)
}
