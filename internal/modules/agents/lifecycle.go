package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// IssueKey creates an onboarding key for machines Core starts itself, such
// as temporary build instances: usable maxUses times until ttl passes. The
// token is returned once; only its digest is stored.
func (m *Module) IssueKey(ctx context.Context, name string, tags []string, ttl time.Duration, maxUses int) (string, string, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", "", err
	}
	if tags == nil {
		tags = []string{}
	}
	token := base64.RawURLEncoding.EncodeToString(key)
	id := platform.ID()
	_, err := m.DB.Exec(ctx, `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses) VALUES($1,$2,$3,$4,$5,$6)`, id, name, digest(token), tags, time.Now().Add(ttl), maxUses)
	return id, token, err
}

// MachineInstall is what a server Core creates at a cloud provider needs to
// enrol: a single-use key bound to one Server name (Token, returned once;
// only its digest is stored), Core's HTTPS address, and how the server
// trusts it: CASHA256 pins Core's authority when its certificate is not
// publicly trusted; SystemRoots adds the system's authorities when it is.
type MachineInstall struct {
	KeyID       string
	Token       string
	Core        string
	CASHA256    string
	SystemRoots bool
	ExpiresAt   time.Time
}

// IssueMachineInstall issues a key that enrols exactly one server, named
// serverName, within ttl (Cloud Provisioning). It needs Core's public HTTPS
// address from Settings, as the install command does.
func (m *Module) IssueMachineInstall(ctx context.Context, keyName, serverName string, ttl time.Duration, autoApprove bool) (MachineInstall, error) {
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	core := strings.TrimRight(public, "/")
	if !httpsOrigin(core) {
		return MachineInstall{}, errors.New("New servers connect to Core over HTTPS: set Core's public HTTPS address in Settings")
	}
	if serverName == "" || len(serverName) > 80 || !printable(serverName) || ttl <= 0 || ttl > 2*time.Hour {
		return MachineInstall{}, errors.New("A machine key needs a server name and at most two hours")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return MachineInstall{}, err
	}
	in := MachineInstall{KeyID: platform.ID(), Token: base64.RawURLEncoding.EncodeToString(key), Core: core, ExpiresAt: time.Now().Add(ttl)}
	systemRoots, publicCert := m.installTrust(ctx, core)
	in.SystemRoots = systemRoots
	if ca := m.coreCA(ctx); ca != "" && !publicCert {
		sum := sha256.Sum256([]byte(ca))
		in.CASHA256 = hex.EncodeToString(sum[:])
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses,auto_approve,server_name,server_kind) VALUES($1,$2,$3,$4,$5,1,$6,$7,'docker')`,
		in.KeyID, keyName, digest(in.Token), []string{"cloud"}, in.ExpiresAt, autoApprove, serverName)
	return in, err
}

// RevokeKey revokes an onboarding key.
func (m *Module) RevokeKey(ctx context.Context, id string) error {
	_, err := m.DB.Exec(ctx, `UPDATE agent_keys SET revoked=true WHERE id=$1`, id)
	return err
}

// Forget revokes a server, cancels its pending work and removes it with its
// environment, for servers that no longer exist, such as terminated build
// instances.
func (m *Module) Forget(ctx context.Context, id string) error {
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET revoked=true WHERE id::text=$1`, id); err != nil {
		return err
	}
	m.reportRevoked(ctx, id)
	m.mu.Lock()
	for _, p := range m.tasks {
		if p.agent == id {
			p.cancel()
		}
	}
	m.mu.Unlock()
	_, err := m.DB.Exec(ctx, `DELETE FROM environments WHERE id::text=$1 AND endpoint LIKE 'agent://%'`, id)
	return err
}
