package web

import (
	"bytes"
	"html/template"
	"io/fs"
	"net/http"
)

// Renderer renderiza os templates html/template embutidos no binário
// (ADR-006: server-side templates + HTMX, sem SPA).
type Renderer struct {
	fsys fs.FS
}

// NewRenderer cria um Renderer a partir de um FS que contém a pasta
// "templates" (normalmente web.FS, embutido via go:embed).
func NewRenderer(fsys fs.FS) *Renderer {
	return &Renderer{fsys: fsys}
}

// Render combina templates/layouts/base.html com a página informada
// (relativa a templates/, ex: "dashboard/index.html") e escreve o HTML.
//
// A página define {{define "content"}} e, opcionalmente, {{define "title"}}
// e {{define "nav"}} para sobrescrever os blocos padrão do layout.
func (r *Renderer) Render(w http.ResponseWriter, page string, data any) error {
	return r.RenderStatus(w, http.StatusOK, page, data)
}

// RenderStatus é igual a Render, mas com status HTTP explícito.
func (r *Renderer) RenderStatus(w http.ResponseWriter, status int, page string, data any) error {
	tmpl, err := template.ParseFS(r.fsys, "templates/layouts/base.html", "templates/"+page)
	if err != nil {
		return err
	}
	// Renderiza em buffer para não enviar HTML pela metade em caso de erro.
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err = buf.WriteTo(w)
	return err
}
