package vault

import (
	"crypto/subtle"
	"os"
)

// ChangePassword troca a senha do cofre aberto (#28). O cofre é regravado com
// a nova senha de forma atômica (arquivo .tmp + rename): se a gravação falhar,
// o cofre em disco e a senha em memória continuam os antigos. O .bak, que
// ainda teria a senha antiga, é substituído pela versão com a nova senha.
func (v *Vault) ChangePassword(current, next string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db == nil {
		return ErrVaultLocked
	}
	if subtle.ConstantTimeCompare([]byte(current), []byte(v.password)) != 1 {
		v.opts.Logger.Warn("vault_change_password_wrong_current")
		return ErrVaultWrongPassword
	}
	if len([]rune(next)) < MinPasswordLen {
		return ErrWeakPassword
	}

	old := v.password
	v.password = next
	if err := v.saveLocked(); err != nil {
		v.password = old
		v.opts.Logger.Error("vault_change_password_failed", "error", err)
		return err
	}
	bak := v.opts.VaultPath + ".bak"
	if err := copyFile(v.opts.VaultPath, bak+".tmp"); err == nil {
		err = os.Rename(bak+".tmp", bak)
		if err != nil {
			os.Remove(bak + ".tmp")
		}
	} else {
		os.Remove(bak + ".tmp")
		os.Remove(bak) // melhor sem .bak do que um .bak com a senha antiga
	}
	v.opts.Logger.Info("vault_password_changed")
	return nil
}
