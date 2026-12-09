package web

import (
	"html/template"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// TemplateFuncs são as funções disponíveis em todos os templates das telas.
var TemplateFuncs = template.FuncMap{
	"dec":      FormatDecimal,
	"decp":     FormatDecimalPtr,
	"datetime": func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") },
	"inputdt":  func(t time.Time) string { return t.Local().Format("2006-01-02T15:04") },
}

// FormatDecimal formata no padrão brasileiro (1.234,56), sem arredondar e sem
// zeros à direita desnecessários.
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

func (r *Renderer) parse(files ...string) (*template.Template, error) {
	paths := make([]string, 0, len(files)+1)
	paths = append(paths, filepath.Join(r.templatesDir, "layouts", "base.html"))
	for _, f := range files {
		paths = append(paths, filepath.Join(r.templatesDir, f))
	}
	return template.New("base.html").Funcs(TemplateFuncs).ParseFiles(paths...)
}

// RenderPage renderiza a página completa (layout base + arquivos informados).
// O primeiro arquivo deve definir o template "content"; os demais podem
// definir parciais usados por ele.
func (r *Renderer) RenderPage(w http.ResponseWriter, status int, data any, files ...string) error {
	tmpl, err := r.parse(files...)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	return tmpl.ExecuteTemplate(w, "base", data)
}

// RenderFragment renderiza apenas um template nomeado (resposta parcial para
// requisições HTMX).
func (r *Renderer) RenderFragment(w http.ResponseWriter, status int, name string, data any, files ...string) error {
	tmpl, err := r.parse(files...)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	return tmpl.ExecuteTemplate(w, name, data)
}
