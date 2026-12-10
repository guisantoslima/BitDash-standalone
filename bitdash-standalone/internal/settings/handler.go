// Package settings implementa a tela de Configurações: backup, restauração,
// exportações (#38) e troca de senha do cofre (#28).
package settings

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"bitdash-standalone/internal/vault"
	"bitdash-standalone/internal/workspace"
)

// Vault é o pedaço do cofre que a tela usa.
type Vault interface {
	Backup(dst string) error
	Restore(src, password string) error
	ChangePassword(current, next string) error
}

// Renderer é implementado por web.Renderer.
type Renderer interface {
	RenderPage(w http.ResponseWriter, status int, data any, files ...string) error
}

// Handler serve /settings.
type Handler struct {
	vault     Vault
	workspace string
	db        func(*http.Request) *sql.DB
	render    Renderer
	logger    *slog.Logger
	now       func() time.Time
}

// NewHandler cria o handler. workspacePath é a pasta BitDashData ativa.
func NewHandler(v Vault, workspacePath string, db func(*http.Request) *sql.DB, render Renderer, logger *slog.Logger) *Handler {
	return &Handler{vault: v, workspace: workspacePath, db: db, render: render, logger: logger, now: time.Now}
}

// Register adiciona as rotas (assinatura de web.Module).
func (h *Handler) Register(r chi.Router) {
	r.Get("/settings", h.page)
	r.Get("/settings/{section}", h.page)
	r.Post("/settings/backup", h.backup)
	r.Post("/settings/restore", h.restore)
	r.Post("/settings/password", h.changePassword)
	r.Post("/settings/export/transactions", h.exportTransactions)
	r.Post("/settings/export/dashboard", h.exportDashboard)
}

var pageFiles = []string{"settings/index.html", "partials/ui.html"}

// BackupFile é um backup listado na tela.
type BackupFile struct {
	Name     string
	Size     string
	Modified string
}

// Section é um item do menu lateral da tela.
type Section struct {
	Slug  string // na URL: /settings/{slug}
	Title string
	Group string // título do grupo no menu
	Icon  string // ícone SVG definido em settings/index.html
}

// sections na ordem do menu. A primeira é a que abre em /settings.
var sections = []Section{
	{"backup", "Backup e restauração", "Dados", "archive"},
	{"export", "Exportar", "Dados", "download"},
	{"password", "Senha do cofre", "Segurança", "key"},
	{"appearance", "Aparência", "Preferências", "appearance"},
}

// findSection devolve a seção do slug; vazio é a primeira.
func findSection(slug string) (Section, bool) {
	if slug == "" {
		return sections[0], true
	}
	for _, s := range sections {
		if s.Slug == slug {
			return s, true
		}
	}
	return Section{}, false
}

// Page são os dados da tela.
type Page struct {
	Section    Section   // seção aberta à direita
	Sections   []Section // menu lateral
	Flash      string
	Error      string
	BackupsDir string
	ExportsDir string
	LastBackup string
	Backups    []BackupFile
	MinLen     int
}

const backupSuffix = ".vault.zip"

var flashes = map[string]string{
	"backup":    "Backup criado: %s. Ele abre com a senha atual do cofre.",
	"restored":  "Dados restaurados de %s. A partir de agora, a senha do cofre é a senha desse backup.",
	"csv":       "Transações exportadas para %s. Atenção: o arquivo não é protegido por senha.",
	"dashboard": "Painel exportado para %s. Atenção: o arquivo não é protegido por senha.",
	"password":  "Senha do cofre alterada. Backups feitos antes da troca continuam abrindo com a senha antiga.",
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	sec, ok := findSection(chi.URLParam(r, "section"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	p := h.pageData(sec.Slug)
	q := r.URL.Query()
	if msg, ok := flashes[q.Get("ok")]; ok {
		p.Flash = msg
		if strings.Contains(msg, "%s") {
			p.Flash = fmt.Sprintf(msg, q.Get("f"))
		}
	}
	h.renderPage(w, http.StatusOK, p)
}

func (h *Handler) pageData(section string) Page {
	sec, _ := findSection(section)
	p := Page{
		Section:    sec,
		Sections:   sections,
		BackupsDir: workspace.BackupsPath(h.workspace),
		ExportsDir: workspace.ExportsPath(h.workspace),
		MinLen:     vault.MinPasswordLen,
	}
	if cfg, err := workspace.LoadWorkspaceConfig(h.workspace); err == nil && cfg.LastBackupAt != "" {
		if t, err := time.Parse(time.RFC3339, cfg.LastBackupAt); err == nil {
			p.LastBackup = t.Local().Format("02/01/2006 15:04")
		}
	}
	p.Backups = h.listBackups()
	return p
}

func (h *Handler) renderPage(w http.ResponseWriter, status int, p Page) {
	if err := h.render.RenderPage(w, status, p, pageFiles...); err != nil {
		h.logger.Error("settings_render_failed", "error", err)
		http.Error(w, "Erro ao renderizar a página. Verifique os logs.", http.StatusInternalServerError)
	}
}

// fail mostra a seção de novo com a mensagem de erro.
func (h *Handler) fail(w http.ResponseWriter, section string, status int, msg string) {
	p := h.pageData(section)
	p.Error = msg
	h.renderPage(w, status, p)
}

// done volta para a seção com a mensagem de sucesso (PRG).
func (h *Handler) done(w http.ResponseWriter, r *http.Request, section, key, file string) {
	http.Redirect(w, r, "/settings/"+section+"?ok="+key+"&f="+url.QueryEscape(file), http.StatusSeeOther)
}

// listBackups lista os *.vault.zip de backups/, do mais novo para o mais antigo.
func (h *Handler) listBackups() []BackupFile {
	entries, err := os.ReadDir(workspace.BackupsPath(h.workspace))
	if err != nil {
		return nil
	}
	type item struct {
		BackupFile
		mod time.Time
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), backupSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{BackupFile{
			Name:     e.Name(),
			Size:     humanSize(info.Size()),
			Modified: info.ModTime().Local().Format("02/01/2006 15:04"),
		}, info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.After(items[j].mod) })
	out := make([]BackupFile, len(items))
	for i, it := range items {
		out[i] = it.BackupFile
	}
	return out
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// uniquePath devolve dir/prefixo-AAAA-MM-DD+ext, com -2, -3... se já existir.
func uniquePath(dir, prefix string, day time.Time, ext string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := prefix + "-" + day.Format("2006-01-02")
	for i := 1; i < 1000; i++ {
		name := base + ext
		if i > 1 {
			name = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p, nil
		}
	}
	return "", errors.New("muitos arquivos com a mesma data")
}

// writeAtomic grava data em path via arquivo temporário + rename.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// POST /settings/backup
func (h *Handler) backup(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	dst, err := uniquePath(workspace.BackupsPath(h.workspace), "backup", now.Local(), backupSuffix)
	if err == nil {
		err = h.vault.Backup(dst)
	}
	if err != nil {
		h.logger.Error("backup_failed", "error", err)
		h.fail(w, "backup", http.StatusInternalServerError, "Não foi possível criar o backup. Verifique os logs.")
		return
	}
	if err := workspace.SetLastBackupAt(h.workspace, now); err != nil {
		h.logger.Warn("backup_last_backup_at_failed", "error", err)
	}
	h.done(w, r, "backup", "backup", filepath.Join(workspace.BackupsDir, filepath.Base(dst)))
}

// POST /settings/restore (file, password, confirm=1)
func (h *Handler) restore(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("file")
	password := r.PostFormValue("password")
	if r.PostFormValue("confirm") != "1" {
		h.fail(w, "backup", http.StatusBadRequest, "Confirme que os dados atuais serão substituídos pelos do backup.")
		return
	}
	var found bool
	for _, b := range h.listBackups() {
		if b.Name == name {
			found = true
			break
		}
	}
	if !found {
		h.fail(w, "backup", http.StatusBadRequest, "Escolha um backup da lista.")
		return
	}
	if password == "" {
		h.fail(w, "backup", http.StatusBadRequest, "Digite a senha do backup.")
		return
	}

	src := filepath.Join(workspace.BackupsPath(h.workspace), name)
	switch err := h.vault.Restore(src, password); {
	case err == nil:
		h.done(w, r, "backup", "restored", name)
	case errors.Is(err, vault.ErrVaultWrongPassword):
		h.fail(w, "backup", http.StatusUnauthorized, "Senha do backup incorreta. Nada foi alterado.")
	case errors.Is(err, vault.ErrVaultCorrupted):
		h.logger.Error("restore_failed", "error", err)
		h.fail(w, "backup", http.StatusUnprocessableEntity, "O arquivo de backup está corrompido ou não é um backup do BitDash. Nada foi alterado.")
	default:
		h.logger.Error("restore_failed", "error", err)
		h.fail(w, "backup", http.StatusInternalServerError, "Não foi possível restaurar. Verifique os logs.")
	}
}

// POST /settings/export/transactions
func (h *Handler) exportTransactions(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	if _, err := WriteTransactionsCSV(r.Context(), h.db(r), &buf); err != nil {
		h.logger.Error("export_csv_failed", "error", err)
		h.fail(w, "export", http.StatusInternalServerError, "Não foi possível exportar as transações. Verifique os logs.")
		return
	}
	h.saveExport(w, r, "transactions", ".csv", "csv", buf.Bytes())
}

// POST /settings/export/dashboard
func (h *Handler) exportDashboard(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	if err := WriteDashboardJSON(r.Context(), h.db(r), h.now(), &buf); err != nil {
		h.logger.Error("export_dashboard_failed", "error", err)
		h.fail(w, "export", http.StatusInternalServerError, "Não foi possível exportar o painel. Verifique os logs.")
		return
	}
	h.saveExport(w, r, "dashboard", ".json", "dashboard", buf.Bytes())
}

func (h *Handler) saveExport(w http.ResponseWriter, r *http.Request, prefix, ext, key string, data []byte) {
	dst, err := uniquePath(workspace.ExportsPath(h.workspace), prefix, h.now().Local(), ext)
	if err == nil {
		err = writeAtomic(dst, data)
	}
	if err != nil {
		h.logger.Error("export_write_failed", "error", err)
		h.fail(w, "export", http.StatusInternalServerError, "Não foi possível gravar o arquivo em exports/. Verifique os logs.")
		return
	}
	h.logger.Info("export_written", "file", filepath.Base(dst))
	h.done(w, r, "export", key, filepath.Join(workspace.ExportsDir, filepath.Base(dst)))
}

// POST /settings/password (current, password, confirm) (#28)
func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	current := r.PostFormValue("current")
	next := r.PostFormValue("password")
	if next != r.PostFormValue("confirm") {
		h.fail(w, "password", http.StatusBadRequest, "A nova senha e a confirmação não conferem.")
		return
	}
	if next == current {
		h.fail(w, "password", http.StatusBadRequest, "A nova senha precisa ser diferente da atual.")
		return
	}
	switch err := h.vault.ChangePassword(current, next); {
	case err == nil:
		http.Redirect(w, r, "/settings/password?ok=password", http.StatusSeeOther)
	case errors.Is(err, vault.ErrVaultWrongPassword):
		h.fail(w, "password", http.StatusUnauthorized, "Senha atual incorreta. A senha não foi trocada.")
	case errors.Is(err, vault.ErrWeakPassword):
		h.fail(w, "password", http.StatusBadRequest, fmt.Sprintf("A nova senha precisa ter pelo menos %d caracteres.", vault.MinPasswordLen))
	default:
		h.logger.Error("change_password_failed", "error", err)
		h.fail(w, "password", http.StatusInternalServerError, "Não foi possível trocar a senha. O cofre continua com a senha antiga.")
	}
}
