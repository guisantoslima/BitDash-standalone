package validators

import (
	"testing"
	"time"

	"bitdash-standalone/internal/app/dto"
)

func TestValidateAsset(t *testing.T) {
	cases := []struct {
		name, symbol, assetName string
		wantField               string // "" = válido
	}{
		{"válido", "BTC", "Bitcoin", ""},
		{"com números", "1INCH", "1inch", ""},
		{"minúsculo com espaços é normalizado", " usdt ", "Tether", ""},
		{"símbolo vazio", "", "Bitcoin", "symbol"},
		{"símbolo de 1 caractere", "B", "Bitcoin", "symbol"},
		{"símbolo com hífen", "BTC-USD", "Bitcoin", "symbol"},
		{"símbolo com 11 caracteres", "ABCDEFGHIJK", "Bitcoin", "symbol"},
		{"nome vazio", "BTC", "", "name"},
		{"nome curto", "BTC", "B", "name"},
		{"nome longo", "BTC", string(make([]byte, 61)), "name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sym, n := c.symbol, c.assetName
			if c.name == "nome longo" {
				n = ""
				for i := 0; i < 61; i++ {
					n += "a"
				}
			}
			err := ValidateAsset(&sym, &n)
			if c.wantField == "" {
				if err != nil {
					t.Fatalf("esperava válido, veio %v", err)
				}
				return
			}
			ve, ok := AsValidationError(err)
			if !ok || ve.Fields[c.wantField] == "" {
				t.Fatalf("esperava erro no campo %q, veio %v", c.wantField, err)
			}
		})
	}
}

func TestValidateAssetNormalizes(t *testing.T) {
	sym, n := " btc ", " Bitcoin "
	if err := ValidateAsset(&sym, &n); err != nil {
		t.Fatal(err)
	}
	if sym != "BTC" || n != "Bitcoin" {
		t.Fatalf("normalização: %q %q", sym, n)
	}
}

func TestParseDecimal(t *testing.T) {
	for in, want := range map[string]string{"1,5": "1.5", "0.00000001": "0.00000001", " 300000 ": "300000"} {
		d, ok := ParseDecimal(in)
		if !ok || d.String() != want {
			t.Errorf("ParseDecimal(%q) = %s, %v", in, d, ok)
		}
	}
	for _, in := range []string{"", "abc", "1.000,50", "1..2"} {
		if _, ok := ParseDecimal(in); ok {
			t.Errorf("ParseDecimal(%q) deveria falhar", in)
		}
	}
}

func TestValidateCreateTransaction(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local)
	ok := dto.CreateTransactionInput{AssetID: "a", TransactionType: "entry", TransactionDate: "2026-12-01T10:00", Quantity: "1,5", UnitPrice: "300000"}
	p, err := ValidateCreateTransaction(ok, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.Quantity.String() != "1.5" || p.Type != "ENTRY" {
		t.Fatalf("parse: %+v", p)
	}

	cases := map[string]func(*dto.CreateTransactionInput){
		"asset_id":         func(in *dto.CreateTransactionInput) { in.AssetID = "" },
		"transaction_type": func(in *dto.CreateTransactionInput) { in.TransactionType = "BUY" },
		"transaction_date": func(in *dto.CreateTransactionInput) { in.TransactionDate = "2027-02-01" },
		"quantity":         func(in *dto.CreateTransactionInput) { in.Quantity = "0" },
		"unit_price":       func(in *dto.CreateTransactionInput) { in.UnitPrice = "-1" },
	}
	for field, mutate := range cases {
		in := ok
		mutate(&in)
		_, err := ValidateCreateTransaction(in, now)
		ve, isVE := AsValidationError(err)
		if !isVE || ve.Fields[field] == "" {
			t.Errorf("%s: esperava erro no campo, veio %v", field, err)
		}
	}
}
