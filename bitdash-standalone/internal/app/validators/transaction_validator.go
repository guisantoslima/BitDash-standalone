package validators

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"bitdash-standalone/internal/app/dto"
	"bitdash-standalone/internal/domain"
)

const MaxNotesLen = 500

// ParsedTransaction é o resultado de um payload validado, já convertido para
// tipos de domínio.
type ParsedTransaction struct {
	AssetID     string
	Type        domain.TransactionType
	Date        time.Time
	Quantity    decimal.Decimal
	UnitPrice   *decimal.Decimal
	TotalValue  *decimal.Decimal
	FeeAmount   *decimal.Decimal
	FeeCurrency *string
	Notes       *string
	Source      *string
}

var dateLayouts = []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"}

// ParseDate aceita os formatos de data mais comuns de formulários e APIs.
func ParseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseDecimal converte texto em decimal exato. Aceita vírgula como separador
// decimal ("1,5") e ignora espaços. Não aceita separador de milhar.
func ParseDecimal(s string) (decimal.Decimal, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" || strings.Count(s, ".") > 1 {
		return decimal.Zero, false
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, false
	}
	return d, true
}

func optionalDecimal(ve *ValidationError, field, raw, label string) *decimal.Decimal {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	d, ok := ParseDecimal(raw)
	if !ok {
		ve.add(field, label+" inválido, use números (ex: 1234,56)")
		return nil
	}
	if d.IsNegative() {
		ve.add(field, label+": não pode ser negativo")
		return nil
	}
	return &d
}

func optionalText(raw string) *string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	return &s
}

// ValidateCreateTransaction valida o formato do payload e o converte. Regras
// que dependem do banco (ativo existe, saldo suficiente) ficam no service.
func ValidateCreateTransaction(in dto.CreateTransactionInput, now time.Time) (ParsedTransaction, error) {
	ve := &ValidationError{}
	out := ParsedTransaction{AssetID: strings.TrimSpace(in.AssetID)}

	if out.AssetID == "" {
		ve.add("asset_id", "Selecione o ativo")
	}

	switch domain.TransactionType(strings.ToUpper(strings.TrimSpace(in.TransactionType))) {
	case domain.TransactionTypeEntry:
		out.Type = domain.TransactionTypeEntry
	case domain.TransactionTypeWithdrawal:
		out.Type = domain.TransactionTypeWithdrawal
	default:
		ve.add("transaction_type", "Escolha Entrada ou Retirada")
	}

	if strings.TrimSpace(in.TransactionDate) == "" {
		ve.add("transaction_date", "Informe a data")
	} else if d, ok := ParseDate(in.TransactionDate); !ok {
		ve.add("transaction_date", "Data inválida")
	} else if d.After(now.Add(24 * time.Hour)) {
		ve.add("transaction_date", "A data não pode estar no futuro")
	} else {
		out.Date = d
	}

	if strings.TrimSpace(in.Quantity) == "" {
		ve.add("quantity", "Informe a quantidade")
	} else if q, ok := ParseDecimal(in.Quantity); !ok {
		ve.add("quantity", "Quantidade inválida, use números (ex: 0,015)")
	} else if !q.IsPositive() {
		ve.add("quantity", "A quantidade deve ser maior que zero")
	} else {
		out.Quantity = q
	}

	out.UnitPrice = optionalDecimal(ve, "unit_price", in.UnitPrice, "Preço unitário")
	out.TotalValue = optionalDecimal(ve, "total_value", in.TotalValue, "Valor total")
	out.FeeAmount = optionalDecimal(ve, "fee_amount", in.FeeAmount, "Taxa")

	if c := optionalText(in.FeeCurrency); c != nil {
		up := strings.ToUpper(*c)
		if utf8.RuneCountInString(up) > 10 {
			ve.add("fee_currency", "Moeda da taxa muito longa")
		}
		out.FeeCurrency = &up
	}
	out.Notes = optionalText(in.Notes)
	if out.Notes != nil && utf8.RuneCountInString(*out.Notes) > MaxNotesLen {
		ve.add("notes", "Observações podem ter no máximo 500 caracteres")
	}
	out.Source = optionalText(in.Source)
	if out.Source != nil && utf8.RuneCountInString(*out.Source) > MaxNameLen {
		ve.add("source", "Origem pode ter no máximo 100 caracteres")
	}

	return out, ve.orNil()
}
