// Package vault guarda os dados sensíveis do BitDash (o banco SQLite) dentro
// de um arquivo .zip cifrado com AES-256 e protegido por senha.
//
// Ciclo de vida:
//
//	sem cofre  -> Create(senha) -> aberto   (primeira execução)
//	fechado    -> Open(senha)   -> aberto
//	aberto     -> Seal()        -> fechado  (botão "Bloquear", inatividade ou fechar o app)
//
// Enquanto desbloqueado, o banco é extraído para uma pasta de sessão
// temporária dentro de <workspace>/temp e aberto normalmente via SQLite. A
// cada alteração (autosave) e ao bloquear, um snapshot consistente do banco
// (VACUUM INTO, que equivale a um checkpoint do WAL) é recifrado e gravado de
// forma atômica no .zip. Ao selar, a pasta de sessão (bitdash.db, -wal, -shm)
// é apagada.
//
// Recuperação após queda: se o processo morrer sem selar, a pasta de sessão
// fica em temp/. No próximo Open, depois de validar a senha contra o cofre,
// esse banco (o mais recente) é usado, o cofre é regravado com ele e a cópia
// em claro antiga é apagada.
//
// Formato: zip padrão com cifra WinZip AES-256 (AE-2), que pode ser aberto
// pelo 7-Zip/WinZip com a mesma senha. Não usamos ZipCrypto, que é quebrável.
// A derivação de chave do padrão WinZip é PBKDF2-HMAC-SHA1 com 1000 iterações,
// por isso exigimos senha com no mínimo MinPasswordLen caracteres.
package vault

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yeka/zip"
)

// DBEntryName é o nome do banco dentro do .zip.
const DBEntryName = "bitdash.db"

// MinPasswordLen é o tamanho mínimo aceito para a senha do cofre.
const MinPasswordLen = 8

const sessionPrefix = "session-"

var (
	ErrVaultWrongPassword = errors.New("senha incorreta")
	ErrWeakPassword       = fmt.Errorf("a senha precisa ter pelo menos %d caracteres", MinPasswordLen)
	ErrVaultExists        = errors.New("o cofre já existe")
	ErrVaultNotFound      = errors.New("cofre não encontrado")
	ErrVaultLocked        = errors.New("cofre bloqueado")
	ErrVaultCorrupted     = errors.New("arquivo do cofre inválido ou corrompido")
)

// OpenDBFunc abre o banco de trabalho já extraído (e aplica migrations).
type OpenDBFunc func(path string) (*sql.DB, error)

// Options configura um Vault.
type Options struct {
	// VaultPath é o arquivo .zip cifrado (ex: <workspace>/bitdash.vault.zip).
	VaultPath string
	// LegacyDBPath é um bitdash.db em texto puro de versões anteriores. Se
	// existir na criação do cofre, é importado e depois apagado.
	LegacyDBPath string
	// TempDir é onde as pastas de sessão são criadas (<workspace>/temp).
	TempDir string
	// OpenDB abre o banco extraído. Obrigatório.
	OpenDB OpenDBFunc
	Logger *slog.Logger
	// AutosaveInterval: de quanto em quanto tempo alterações são gravadas no
	// cofre. 0 desliga o autosave (só grava ao bloquear).
	AutosaveInterval time.Duration
	// IdleTimeout: bloqueia sozinho após esse tempo sem Touch(). 0 desliga.
	IdleTimeout time.Duration
	// IdleTimeoutFromDB, se definido, é chamado logo após abrir o banco e
	// pode sobrescrever IdleTimeout com um valor salvo (ex: app_settings).
	// Retornar um valor negativo mantém IdleTimeout.
	IdleTimeoutFromDB func(db *sql.DB) time.Duration
}

// Vault controla o cofre cifrado e o banco de trabalho enquanto desbloqueado.
type Vault struct {
	opts Options

	mu           sync.Mutex
	password     string // mantida em memória só enquanto desbloqueado, para recifrar
	sessionDir   string
	db           *sql.DB
	lastSig      string
	lastSave     time.Time
	lastActivity time.Time
	idleTimeout  time.Duration
	stop         chan struct{}
	done         chan struct{}
}

// New cria um Vault. Não toca no disco.
func New(opts Options) *Vault {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Vault{opts: opts}
}

// Exists indica se o arquivo do cofre já existe (false = primeira execução).
func (v *Vault) Exists() bool {
	_, err := os.Stat(v.opts.VaultPath)
	return err == nil
}

// HasLegacyDB indica se há um bitdash.db sem criptografia a ser importado.
func (v *Vault) HasLegacyDB() bool {
	if v.opts.LegacyDBPath == "" {
		return false
	}
	_, err := os.Stat(v.opts.LegacyDBPath)
	return err == nil
}

// IsUnlocked indica se o banco está disponível.
func (v *Vault) IsUnlocked() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.db != nil
}

// DB retorna o banco aberto, ou nil se o cofre estiver bloqueado.
func (v *Vault) DB() *sql.DB {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.db
}

// WorkingDBPath retorna o caminho do banco extraído (ex: para a engine
// Python), ou "" se bloqueado.
func (v *Vault) WorkingDBPath() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return ""
	}
	return filepath.Join(v.sessionDir, DBEntryName)
}

// Touch registra atividade do usuário (reinicia o contador de inatividade).
func (v *Vault) Touch() {
	v.mu.Lock()
	v.lastActivity = time.Now()
	v.mu.Unlock()
}

// HasPendingRecovery indica se uma execução anterior terminou sem selar o
// cofre (há banco em claro em temp/ esperando a senha para ser regravado).
func (v *Vault) HasPendingRecovery() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.findRecoveryDir() != ""
}

// findRecoveryDir retorna a pasta de sessão órfã com o banco mais recente.
// Chamar com v.mu travado.
func (v *Vault) findRecoveryDir() string {
	var best string
	var bestTime time.Time
	for _, dir := range v.staleSessionDirs() {
		fi, err := os.Stat(filepath.Join(dir, DBEntryName))
		if err != nil {
			continue
		}
		mt := fi.ModTime()
		if wal, err := os.Stat(filepath.Join(dir, DBEntryName+"-wal")); err == nil && wal.ModTime().After(mt) {
			mt = wal.ModTime()
		}
		if best == "" || mt.After(bestTime) {
			best, bestTime = dir, mt
		}
	}
	return best
}

func (v *Vault) staleSessionDirs() []string {
	entries, err := os.ReadDir(v.opts.TempDir)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		dir := filepath.Join(v.opts.TempDir, e.Name())
		if e.IsDir() && strings.HasPrefix(e.Name(), sessionPrefix) && dir != v.sessionDir {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// removeStaleExcept apaga pastas de sessão órfãs, exceto keep.
func (v *Vault) removeStaleExcept(keep string) {
	for _, dir := range v.staleSessionDirs() {
		if dir != keep {
			os.RemoveAll(dir)
		}
	}
	os.Remove(v.opts.VaultPath + ".tmp")
}

// Create cria o cofre na primeira execução, com a senha informada. Se houver
// um banco legado sem criptografia, ele é importado e então apagado.
func (v *Vault) Create(password string) error {
	if len([]rune(password)) < MinPasswordLen {
		return ErrWeakPassword
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.Exists() {
		return ErrVaultExists
	}

	v.removeStaleExcept("")
	dir, err := v.newSessionDir()
	if err != nil {
		return err
	}
	working := filepath.Join(dir, DBEntryName)

	imported := false
	if v.HasLegacyDB() {
		for _, suffix := range []string{"", "-wal"} {
			if err := copyFileIfExists(v.opts.LegacyDBPath+suffix, working+suffix); err != nil {
				os.RemoveAll(dir)
				return fmt.Errorf("falha ao importar banco existente: %w", err)
			}
		}
		imported = true
	}

	if err := v.openLocked(dir, password); err != nil {
		return err
	}
	if err := v.saveLocked(); err != nil {
		v.closeLocked()
		os.Remove(v.opts.VaultPath)
		return fmt.Errorf("falha ao gravar o cofre: %w", err)
	}

	if imported {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			os.Remove(v.opts.LegacyDBPath + suffix)
		}
		v.opts.Logger.Info("vault_legacy_db_imported")
	}
	v.opts.Logger.Info("vault_created")
	v.startLoopLocked()
	return nil
}

// Open abre o cofre com a senha. Se já estiver aberto, apenas confere a
// senha (ex: segunda aba do navegador). Se houver banco órfão de uma queda
// anterior, ele é recuperado (ver doc do pacote).
func (v *Vault) Open(password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.db != nil {
		if subtle.ConstantTimeCompare([]byte(password), []byte(v.password)) != 1 {
			return ErrVaultWrongPassword
		}
		v.lastActivity = time.Now()
		return nil
	}
	if !v.Exists() {
		return ErrVaultNotFound
	}

	stale := v.findRecoveryDir() // antes de criar a nova pasta de sessão
	dir, err := v.newSessionDir()
	if err != nil {
		return err
	}
	// Sempre decifra o cofre: é o que valida a senha, inclusive antes de
	// recuperar um banco órfão.
	if err := extractDB(v.opts.VaultPath, password, filepath.Join(dir, DBEntryName)); err != nil {
		os.RemoveAll(dir)
		if errors.Is(err, ErrVaultWrongPassword) {
			v.opts.Logger.Warn("vault_wrong_password")
		}
		return err
	}

	recovered := false
	if stale != "" {
		os.RemoveAll(dir)
		dir, recovered = stale, true
	}
	v.removeStaleExcept(dir)

	if err := v.openLocked(dir, password); err != nil {
		return err
	}
	if recovered {
		if err := v.saveLocked(); err != nil {
			v.opts.Logger.Error("vault_recovery_save_failed", "error", err)
		} else {
			v.opts.Logger.Info("vault_recovered")
		}
	}
	v.opts.Logger.Info("vault_unlocked")
	v.startLoopLocked()
	return nil
}

// Save grava o estado atual do banco no cofre.
func (v *Vault) Save() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return ErrVaultLocked
	}
	return v.saveLocked()
}

// Seal grava o banco no cofre, fecha a conexão e apaga a pasta de sessão
// (bitdash.db, -wal e -shm em claro). Chamar Seal com o cofre já fechado não
// faz nada. Se a gravação falhar, o cofre continua aberto e nada é apagado.
func (v *Vault) Seal() error {
	v.mu.Lock()
	stop, done := v.stop, v.done
	v.stop, v.done = nil, nil
	v.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	return v.sealLocked()
}

func (v *Vault) sealLocked() error {
	if v.db == nil {
		return nil
	}
	saveErr := v.saveLocked()
	if saveErr != nil {
		// Não apaga a sessão: os dados não chegaram ao cofre e serão
		// recuperados no próximo Open.
		v.opts.Logger.Error("vault_seal_failed", "error", saveErr)
		return saveErr
	}
	v.closeLocked()
	v.opts.Logger.Info("vault_sealed")
	return nil
}

func (v *Vault) closeLocked() {
	if v.db != nil {
		v.db.Close()
	}
	if v.sessionDir != "" {
		os.RemoveAll(v.sessionDir)
	}
	v.db = nil
	v.sessionDir = ""
	v.password = ""
	v.lastSig = ""
}

func (v *Vault) newSessionDir() (string, error) {
	if err := os.MkdirAll(v.opts.TempDir, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(v.opts.TempDir, sessionPrefix)
}

func (v *Vault) openLocked(dir, password string) error {
	db, err := v.opts.OpenDB(filepath.Join(dir, DBEntryName))
	if err != nil {
		os.RemoveAll(dir)
		return fmt.Errorf("falha ao abrir o banco: %w", err)
	}
	v.db = db
	v.sessionDir = dir
	v.password = password
	v.lastActivity = time.Now()
	v.idleTimeout = v.opts.IdleTimeout
	if v.opts.IdleTimeoutFromDB != nil {
		if d := v.opts.IdleTimeoutFromDB(db); d >= 0 {
			v.idleTimeout = d
		}
	}
	return nil
}

// saveLocked tira um snapshot consistente do banco e o grava cifrado.
func (v *Vault) saveLocked() error {
	snap := filepath.Join(v.sessionDir, "snapshot.db")
	os.Remove(snap)
	defer os.Remove(snap)

	if _, err := v.db.Exec("VACUUM INTO ?", snap); err != nil {
		return fmt.Errorf("snapshot do banco: %w", err)
	}
	if err := writeVault(v.opts.VaultPath, v.password, snap); err != nil {
		return err
	}
	v.lastSig = v.signatureLocked()
	v.lastSave = time.Now()
	return nil
}

// signatureLocked muda sempre que o banco de trabalho (ou seu WAL) muda.
func (v *Vault) signatureLocked() string {
	var b strings.Builder
	for _, suffix := range []string{"", "-wal"} {
		if fi, err := os.Stat(filepath.Join(v.sessionDir, DBEntryName+suffix)); err == nil {
			fmt.Fprintf(&b, "%d:%d;", fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return b.String()
}

// startLoopLocked inicia o loop de autosave e bloqueio por inatividade.
func (v *Vault) startLoopLocked() {
	tick := v.opts.AutosaveInterval
	idle := v.idleTimeout
	if tick <= 0 && idle <= 0 {
		return
	}
	// Checa a inatividade com folga de no máximo 1/10 do tempo configurado.
	if idle > 0 && (tick <= 0 || idle/10 < tick) {
		tick = max(idle/10, 10*time.Millisecond)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	v.stop, v.done = stop, done

	go func() {
		defer close(done)
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if v.tick() {
					return
				}
			}
		}
	}()
}

// tick roda uma iteração do loop; retorna true se o cofre foi bloqueado.
func (v *Vault) tick() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return true
	}
	if v.idleTimeout > 0 && time.Since(v.lastActivity) >= v.idleTimeout {
		v.opts.Logger.Info("vault_idle_timeout")
		if err := v.sealLocked(); err == nil {
			v.stop, v.done = nil, nil
			return true
		}
		return false
	}
	if v.opts.AutosaveInterval > 0 && time.Since(v.lastSave) >= v.opts.AutosaveInterval && v.signatureLocked() != v.lastSig {
		if err := v.saveLocked(); err != nil {
			v.opts.Logger.Error("vault_autosave_failed", "error", err)
		} else {
			v.opts.Logger.Debug("vault_autosaved")
		}
	}
	return false
}

// writeVault cifra o arquivo src em um novo .zip e substitui o cofre de
// forma atômica, guardando a versão anterior em <cofre>.bak.
func writeVault(vaultPath, password, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := vaultPath + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	w, err := zw.Encrypt(DBEntryName, password, zip.AES256Encryption)
	if err == nil {
		_, err = io.Copy(w, in)
	}
	if err == nil {
		err = zw.Close()
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("falha ao cifrar o cofre: %w", err)
	}

	if _, err := os.Stat(vaultPath); err == nil {
		if err := copyFileIfExists(vaultPath, vaultPath+".bak"); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("falha ao criar backup do cofre: %w", err)
		}
	}
	return os.Rename(tmp, vaultPath)
}

// extractDB decifra o banco do cofre para dst.
func extractDB(vaultPath, password, dst string) error {
	zr, err := zip.OpenReader(vaultPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrVaultCorrupted, err)
	}
	defer zr.Close()

	var entry *zip.File
	for _, f := range zr.File {
		if f.Name == DBEntryName {
			entry = f
			break
		}
	}
	if entry == nil || !entry.IsEncrypted() {
		return ErrVaultCorrupted
	}
	entry.SetPassword(password)

	rc, err := entry.Open()
	if err != nil {
		return mapZipErr(err)
	}
	defer rc.Close()

	// Decifra em memória primeiro: só grava no disco se a autenticação
	// (HMAC) do AES confirmar senha e integridade.
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, rc); err != nil {
		return mapZipErr(err)
	}
	return os.WriteFile(dst, buf.Bytes(), 0o600)
}

func mapZipErr(err error) error {
	switch {
	case errors.Is(err, zip.ErrPassword), errors.Is(err, zip.ErrAuthentication), errors.Is(err, zip.ErrDecryption):
		return ErrVaultWrongPassword
	default:
		return fmt.Errorf("%w: %v", ErrVaultCorrupted, err)
	}
}

func copyFileIfExists(src, dst string) error {
	in, err := os.Open(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
