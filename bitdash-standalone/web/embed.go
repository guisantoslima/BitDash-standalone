// Package web embute templates e arquivos estáticos no binário, para que o
// executável rode em qualquer pasta e totalmente offline.
package web

import "embed"

// FS contém web/templates e web/static.
//
//go:embed templates static
var FS embed.FS
