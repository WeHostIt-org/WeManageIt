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

	"github.com/jackc/pgx/v5"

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
	return m.machineInstall(ctx, keyName, serverName, "", ttl, autoApprove)
}

// IssueMachineReinstall issues a key with which a server Core rebuilt at
// its provider enrols again as the Server it was (id): the Server keeps its
// ID, and its earlier identity stops working once the key is used.
func (m *Module) IssueMachineReinstall(ctx context.Context, keyName, id string, ttl time.Duration) (MachineInstall, error) {
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT e.name FROM environments e JOIN agents a ON a.id=e.id WHERE e.id::text=$1 AND e.kind='docker' AND a.approved AND NOT a.revoked AND a.purpose=''`, id).Scan(&name); err != nil {
		return MachineInstall{}, errors.New("The Server is gone, waits for approval or was revoked, so it cannot enrol again")
	}
	return m.machineInstall(ctx, keyName, name, id, ttl, true)
}

// replaceIdentity gives a Server the identity its rebuilt machine enrolled
// with, and ends every earlier one.
func replaceIdentity(ctx context.Context, tx pgx.Tx, id, name, fp string) error {
	gone := errors.New("The Server this key was made for is gone or was revoked")
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT NOT a.revoked AND a.approved FROM agents a JOIN environments e ON e.id=a.id WHERE a.id::text=$1 AND e.name=$2 AND e.endpoint LIKE 'agent://%' FOR UPDATE OF a`, id, name).Scan(&ok); err != nil || !ok {
		return gone
	}
	if _, err := tx.Exec(ctx, `UPDATE agent_certificates SET expires_at=LEAST(expires_at,now()-interval '1 year') WHERE agent_id::text=$1`, id); err != nil {
		return gone
	}
	if _, err := tx.Exec(ctx, `UPDATE agents SET fingerprint=$2,last_seen=now() WHERE id::text=$1`, id, fp); err != nil {
		return gone
	}
	return nil
}

func (m *Module) machineInstall(ctx context.Context, keyName, serverName, replaces string, ttl time.Duration, autoApprove bool) (MachineInstall, error) {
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
	_, err := m.DB.Exec(ctx, `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses,auto_approve,server_name,server_kind,replaces) VALUES($1,$2,$3,$4,$5,1,$6,$7,'docker',$8)`,
		in.KeyID, keyName, digest(in.Token), []string{"cloud"}, in.ExpiresAt, autoApprove, serverName, replaces)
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
