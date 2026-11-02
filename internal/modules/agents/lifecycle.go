package agents

import (
	"context"
	"crypto/rand"
	"encoding/base64"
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
