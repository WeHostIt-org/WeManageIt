package proxmox

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"

	"golang.org/x/crypto/bcrypt"

	"wemanageit/internal/platform"
)

// consoleLogin is the password a new guest gets for its console when the
// create wizard asked for one. It is kept sealed as the guest's break-glass
// password and never written to the plan, the execution's log or Activity:
// revealBreakGlass alone shows it. A nil one means none was asked for.
type consoleLogin struct {
	password, sealed string
}

// randomPassword is a guest password: 144 random bits.
func randomPassword() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func newConsoleLogin(wanted bool) (*consoleLogin, error) {
	if !wanted {
		return nil, nil
	}
	pw, err := randomPassword()
	if err != nil {
		return nil, errors.New("Could not make the console password")
	}
	return &consoleLogin{password: pw}, nil
}

// userData sets root's password in cloud-init user-data. The user-data is a
// file on the node until the first boot, so it holds only a hash.
func (l *consoleLogin) userData(doc map[string]any) error {
	if l == nil {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(l.password), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("Could not make the console password")
	}
	doc["chpasswd"] = map[string]any{"expire": false, "users": []any{map[string]any{"name": "root", "password": string(hash), "type": "hash"}}}
	return nil
}

// keepConsoleLogin stores the password as the guest's break-glass password,
// in place of one left by an earlier guest with the same ID.
func (m *Module) keepConsoleLogin(ctx context.Context, l *consoleLogin, cluster string, vmid int, guest string) error {
	if l == nil {
		return nil
	}
	l.sealed = m.Vault.Seal(l.password)
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,account,created_at) VALUES($1,$2,$3,$4,$5,'root',$6)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET secret=EXCLUDED.secret,account='root',guest=EXCLUDED.guest,pending='',pending_token=NULL,created_at=EXCLUDED.created_at`,
		platform.ID(), cluster, vmid, guest, l.sealed, m.now()); err != nil {
		return errors.New("Could not store the console password")
	}
	return nil
}

// setConsoleAccount records whose password it is; empty is the image's own
// user.
func (m *Module) setConsoleAccount(ctx context.Context, l *consoleLogin, cluster string, vmid int, account string) error {
	if _, err := m.DB.Exec(ctx, `UPDATE proxmox_breakglass SET account=$4 WHERE integration_id::text=$1 AND vmid=$2 AND secret=$3`, cluster, vmid, l.sealed, account); err != nil {
		return errors.New("Could not store the console password")
	}
	return nil
}

// dropConsoleLogin forgets the password of a guest that was never made.
func (m *Module) dropConsoleLogin(ctx context.Context, l *consoleLogin, cluster string, vmid int) {
	if l != nil {
		_, _ = m.DB.Exec(ctx, `DELETE FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2 AND secret=$3`, cluster, vmid, l.sealed)
	}
}
