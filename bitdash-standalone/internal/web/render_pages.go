package web

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// TemplateFuncs são as funções disponíveis nas telas de cadastro.
var TemplateFuncs = template.FuncMap{
	"dec":      FormatDecimal,
	"decp":     FormatDecimalPtr,
	"datetime": func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") },
}

// FormatDecimal formata no padrão brasileiro (1.234,56), sem arredondar.
func FormatDecimal(d decimal.Decimal) string {
	s := d.String()
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		out += "," + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// FormatDecimalPtr formata um decimal opcional ("—" quando ausente).
func FormatDecimalPtr(d *decimal.Decimal) string {
	if d == nil {
		return "—"
	}
	return FormatDecimal(*d)
}

func (r *Renderer) parsePages(files ...string) (*template.Template, error) {
	paths := []string{"templates/layouts/base.html"}
	for _, f := range files {
		paths = append(paths, "templates/"+f)
	}
	return template.New("base.html").Funcs(TemplateFuncs).ParseFS(r.fsys, paths...)
}

func writeBuffered(w http.ResponseWriter, status int, tmpl *template.Template, name string, data any) error {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

// RenderPage renderiza a página completa (layout base + arquivos). O primeiro
// arquivo define "content"; os demais podem definir parciais.
func (r *Renderer) RenderPage(w http.ResponseWriter, status int, data any, files ...string) error {
	tmpl, err := r.parsePages(files...)
	if err != nil {
		return err
	}
	return writeBuffered(w, status, tmpl, "base", data)
}

// RenderFragment renderiza só um template nomeado (resposta parcial HTMX).
func (r *Renderer) RenderFragment(w http.ResponseWriter, status int, name string, data any, files ...string) error {
	tmpl, err := r.parsePages(files...)
	if err != nil {
		return err
	}
	return writeBuffered(w, status, tmpl, name, data)
}
