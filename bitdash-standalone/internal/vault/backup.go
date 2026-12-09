package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Backup grava o estado atual no cofre e copia o .zip cifrado para dst (#38).
// O backup usa a mesma senha do cofre no momento da cópia. A cópia é atômica:
// dst só aparece completo.
func (v *Vault) Backup(dst string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return ErrVaultLocked
	}
	if err := v.saveLocked(); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := copyFile(v.opts.VaultPath, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("falha ao copiar o cofre: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	v.opts.Logger.Info("vault_backup_created", "file", filepath.Base(dst))
	return nil
}

// Restore substitui os dados do cofre aberto pelos de um backup (#38).
//
// O backup é decifrado com a senha informada (que passa a ser a senha do
// cofre) e aberto (aplicando migrations) antes de qualquer mudança: senha
// errada ou arquivo inválido não alteram nada. Os dados atuais são gravados
// no cofre antes da troca, então a versão anterior fica no .bak.
func (v *Vault) Restore(src, password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return ErrVaultLocked
	}

	dir, err := v.newSessionDir()
	if err != nil {
		return err
	}
	working := filepath.Join(dir, DBEntryName)
	if err := extractDB(src, password, working); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err := v.saveLocked(); err != nil {
		os.RemoveAll(dir)
		return err
	}
	db, err := v.opts.OpenDB(working)
	if err != nil {
		os.RemoveAll(dir)
		return fmt.Errorf("%w: %v", ErrVaultCorrupted, err)
	}

	oldDB, oldDir, oldPW, oldIdle := v.db, v.sessionDir, v.password, v.idleTimeout
	v.db, v.sessionDir, v.password = db, dir, password
	if v.opts.IdleTimeoutFromDB != nil {
		if d := v.opts.IdleTimeoutFromDB(db); d >= 0 {
			v.idleTimeout = d
		}
	}
	if err := v.saveLocked(); err != nil {
		db.Close()
		os.RemoveAll(dir)
		v.db, v.sessionDir, v.password, v.idleTimeout = oldDB, oldDir, oldPW, oldIdle
		return err
	}
	oldDB.Close()
	os.RemoveAll(oldDir)
	v.lastActivity = time.Now()
	v.opts.Logger.Info("vault_restored", "file", filepath.Base(src))
	return nil
}

func copyFile(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if err := copyFileIfExists(src, dst); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
