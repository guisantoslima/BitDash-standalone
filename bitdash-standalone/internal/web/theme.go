package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
)

// SettingTheme é a chave em app_settings com o tema escolhido pelo usuário
// (#47): "light", "dark" ou "system". O navegador também guarda a escolha no
// localStorage ("bitdash.theme") para aplicá-la antes do primeiro desenho da
// página, inclusive na tela de desbloqueio, quando o banco ainda está fechado.
const SettingTheme = "theme"

// ThemeSystem é o padrão: acompanha o tema do sistema operacional.
const ThemeSystem = "system"

// ValidTheme diz se o valor é um tema aceito.
func ValidTheme(t string) bool {
	return t == "light" || t == "dark" || t == ThemeSystem
}

// Theme devolve o tema salvo; ausente ou inválido cai em "system".
func Theme(db *sql.DB) string {
	var t string
	if err := db.QueryRow("SELECT value FROM app_settings WHERE key = ?", SettingTheme).Scan(&t); err != nil || !ValidTheme(t) {
		return ThemeSystem
	}
	return t
}

// SaveTheme grava o tema em app_settings.
func SaveTheme(db *sql.DB, t string) error {
	_, err := db.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, datetime('now'))
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, SettingTheme, t)
	return err
}

// handleGetTheme responde {"theme": "..."} com o tema salvo no cofre.
func handleGetTheme(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"theme": Theme(DB(r))})
}

// handleSaveTheme grava o tema enviado no campo "theme" (form).
func (a *Auth) handleSaveTheme(w http.ResponseWriter, r *http.Request) {
	t := r.FormValue("theme")
	if !ValidTheme(t) {
		http.Error(w, "Tema inválido.", http.StatusBadRequest)
		return
	}
	if err := SaveTheme(DB(r), t); err != nil {
		a.logger.Error("theme_save_failed", "error", err)
		http.Error(w, "Erro ao salvar o tema.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
