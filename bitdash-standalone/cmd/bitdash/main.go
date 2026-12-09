package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	webassets "bitdash-standalone/web"

	"bitdash-standalone/internal/app"
	"bitdash-standalone/internal/config"
	"bitdash-standalone/internal/dashboard"
	"bitdash-standalone/internal/database"
	"bitdash-standalone/internal/logging"
	"bitdash-standalone/internal/seed"
	"bitdash-standalone/internal/settings"
	"bitdash-standalone/internal/vault"
	"bitdash-standalone/internal/web"
	"bitdash-standalone/internal/workspace"
)

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "abre o cofre (senha em BITDASH_VAULT_PASSWORD), aplica migrations e sai")
	seedOnly := flag.Bool("seed", false, "abre o cofre (senha em BITDASH_VAULT_PASSWORD), cria dados de exemplo se estiver vazio e sai")
	flag.Parse()

	cfg := config.LoadAppConfig()

	// Passo 1 (Blueprint 7.1) — carregar configuração local do host e
	// localizar último workspace usado.
	runtimeCfg, err := config.LoadRuntimeConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "falha ao carregar runtime config: %v\n", err)
		os.Exit(1)
	}

	workspacePath := resolveWorkspacePath(cfg, runtimeCfg)

	// Passo 2/3 (Blueprint 7.1) — validar/criar a estrutura do workspace.
	// O workspace guarda apenas config, logs e o cofre cifrado; o banco em
	// si só existe em texto puro dentro de temp/ enquanto desbloqueado.
	mgr := workspace.NewManager()
	if err := mgr.InitializeWorkspace(workspacePath); err != nil {
		fmt.Fprintf(os.Stderr, "falha ao inicializar workspace em %q: %v\n", workspacePath, err)
		os.Exit(1)
	}

	runtimeCfg.LastWorkspacePath = workspacePath
	if err := config.SaveRuntimeConfig(runtimeCfg); err != nil {
		fmt.Fprintf(os.Stderr, "aviso: falha ao salvar runtime config: %v\n", err)
	}

	logger, err := logging.New(workspace.LogsPath(workspacePath), cfg.Debug)
	if err != nil {
		fmt.Fprintf(os.Stderr, "falha ao inicializar logger: %v\n", err)
		os.Exit(1)
	}
	logger.Info("workspace_loaded", "path", workspacePath)

	// Passo 4 (Blueprint 7.1) — o banco fica no cofre. Ele é aberto (e as
	// migrations aplicadas) só depois que o usuário digita a senha.
	v := vault.New(vault.Options{
		VaultPath:        workspace.VaultPath(workspacePath),
		LegacyDBPath:     workspace.DBPath(workspacePath),
		TempDir:          workspace.TempPath(workspacePath),
		OpenDB:           openAndMigrate(logger),
		Logger:           logger,
		AutosaveInterval: time.Duration(cfg.AutosaveMinutes) * time.Minute,
		IdleTimeout:      time.Duration(cfg.IdleLockMinutes) * time.Minute,
		// Valor salvo pelo usuário em app_settings tem prioridade sobre o .env.
		IdleTimeoutFromDB: idleTimeoutFromSettings,
	})
	if v.HasPendingRecovery() {
		logger.Warn("vault_recovery_pending", "detail", "execução anterior terminou sem selar; dados serão recuperados após a senha")
	}

	if *migrateOnly {
		runMigrateOnly(v, logger)
		return
	}
	if *seedOnly {
		runSeed(v, logger)
		return
	}

	// Passo 5 (Blueprint 7.1) — subir servidor local, bind apenas em
	// 127.0.0.1 (ADR de segurança / README seção 19).
	renderer := web.NewRenderer(webassets.FS)
	cadastros := app.NewModule(web.DB, renderer, logger)
	router := web.NewRouter(web.Deps{
		Logger:   logger,
		Renderer: renderer,
		Vault:    v,
		Static:   webassets.FS,
	}, cadastros,
		dashboard.NewHandler(web.DB, renderer, logger).Register,
		settings.NewHandler(v, workspacePath, web.DB, renderer, logger).Register,
	)

	addr := fmt.Sprintf("127.0.0.1:%s", cfg.Port)
	srv := &http.Server{Addr: addr, Handler: router, ReadHeaderTimeout: 10 * time.Second}

	// Fechar o app (Ctrl+C, fechar a janela do console) grava e bloqueia o cofre.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("server_starting", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server_failed", "error", err)
			stop()
		}
	}()

	url := "http://" + addr + "/"
	fmt.Printf("\nBitDash rodando em %s\nFeche esta janela ou pressione Ctrl+C para bloquear o cofre e sair.\n\n", url)
	if cfg.OpenBrowser {
		openBrowser(url)
	}

	<-ctx.Done()
	logger.Info("shutdown_started")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)

	if err := v.Seal(); err != nil {
		logger.Error("vault_lock_on_exit_failed", "error", err)
		os.Exit(1)
	}
	logger.Info("shutdown_complete")
}

// openAndMigrate abre o banco extraído do cofre e aplica as migrations.
func openAndMigrate(logger *slog.Logger) vault.OpenDBFunc {
	return func(path string) (*sql.DB, error) {
		db, err := database.Open(path)
		if err != nil {
			return nil, err
		}
		if err := database.ApplyMigrations(db); err != nil {
			db.Close()
			return nil, err
		}
		logger.Info("migrations_applied")
		return db, nil
	}
}

// idleTimeoutFromSettings lê app_settings.idle_lock_minutes (0 = nunca
// bloquear). Retorna -1 se não houver valor salvo.
func idleTimeoutFromSettings(db *sql.DB) time.Duration {
	var value string
	err := db.QueryRow("SELECT value FROM app_settings WHERE key = 'idle_lock_minutes'").Scan(&value)
	if err != nil {
		return -1
	}
	minutes, err := strconv.Atoi(value)
	if err != nil || minutes < 0 {
		return -1
	}
	return time.Duration(minutes) * time.Minute
}

func runMigrateOnly(v *vault.Vault, logger *slog.Logger) {
	password := os.Getenv("BITDASH_VAULT_PASSWORD")
	if password == "" {
		fmt.Fprintln(os.Stderr, "--migrate-only precisa da senha do cofre em BITDASH_VAULT_PASSWORD")
		os.Exit(1)
	}
	var err error
	if v.Exists() {
		err = v.Open(password)
	} else {
		err = v.Create(password)
	}
	if err == nil {
		err = v.Seal()
	}
	if err != nil {
		logger.Error("migrate_only_failed", "error", err)
		os.Exit(1)
	}
	logger.Info("migrate_only_flag_set_exiting")
}

// runSeed cria os dados de exemplo da demo (#39) dentro do cofre. Só roda
// com o cofre vazio; rodar de novo não duplica nada.
func runSeed(v *vault.Vault, logger *slog.Logger) {
	password := os.Getenv("BITDASH_VAULT_PASSWORD")
	if password == "" {
		fmt.Fprintln(os.Stderr, "--seed precisa da senha do cofre em BITDASH_VAULT_PASSWORD")
		os.Exit(1)
	}
	var err error
	if v.Exists() {
		err = v.Open(password)
	} else {
		err = v.Create(password)
	}
	if err != nil {
		logger.Error("seed_vault_open_failed", "error", err)
		os.Exit(1)
	}
	nAssets, nTx, seedErr := seed.Run(context.Background(), v.DB(), time.Now())
	if err := v.Seal(); err != nil {
		logger.Error("seed_vault_seal_failed", "error", err)
		os.Exit(1)
	}
	switch {
	case errors.Is(seedErr, seed.ErrNotEmpty):
		fmt.Println("seed: " + seedErr.Error())
	case seedErr != nil:
		logger.Error("seed_failed", "error", seedErr)
		os.Exit(1)
	default:
		logger.Info("seed_done", "assets", nAssets, "transactions", nTx)
		fmt.Printf("seed: %d ativos e %d transações de exemplo criados no cofre\n", nAssets, nTx)
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

// resolveWorkspacePath decide qual pasta usar como workspace, na seguinte
// ordem de prioridade (Blueprint 7.1 Passo 1 + README 13):
//  1. variável de ambiente BITDASH_WORKSPACE_PATH (override explícito)
//  2. último workspace usado, persistido em runtime config
//  3. pasta padrão do sistema operacional (~/BitDashData)
func resolveWorkspacePath(cfg config.AppConfig, runtimeCfg config.RuntimeConfig) string {
	if cfg.WorkspacePath != "" {
		return cfg.WorkspacePath
	}
	if runtimeCfg.LastWorkspacePath != "" {
		return runtimeCfg.LastWorkspacePath
	}

	defaultPath, err := workspace.DefaultWorkspacePath()
	if err != nil {
		return "./BitDashData"
	}
	return defaultPath
}
