package stepca

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"time"

	ca "wemanageit/internal/stepca"
)

// Alert keys this module raises (Instance health).
const (
	alertUnreachable = "stepca:unreachable"
	alertExpiring    = "stepca:agent-certificates-expiring"
	alertSSHHosts    = "stepca:ssh-hosts"
)

// unreachableAfter is how long step-ca may fail before a warning.
const unreachableAfter = 5 * time.Minute

// Issuing reports whether agent certificates come from step-ca
// (agents.Issuer).
func (m *Module) Issuing(ctx context.Context) bool {
	s, err := m.load(ctx)
	return err == nil && s.UseAgents
}

// Issue signs an agent's CSR through the wmi-agents provisioner
// (agents.Issuer). The certificate's common name is the agent ID; its URI
// names this WeManageIt.
func (m *Module) Issue(ctx context.Context, agentID string, csr []byte) (*x509.Certificate, []*x509.Certificate, error) {
	s, c, err := m.current(ctx)
	if err != nil {
		return nil, nil, err
	}
	p, err := m.agentsProvisioner(s)
	if err != nil {
		return nil, nil, err
	}
	sans := []string{agentID, agentURI(m.Instance, agentID)}
	var out ca.Signed
	err = m.retry(ctx, func(ctx context.Context) error {
		var err error
		out, err = c.Sign(ctx, p, csr, agentID, sans, time.Duration(s.AgentLifetimeDays)*24*time.Hour)
		return err
	})
	if err != nil {
		m.wake()
		return nil, nil, err
	}
	return out.Leaf, out.Intermediates, nil
}

func agentURI(instance, agentID string) string {
	if instance == "" {
		instance = "core"
	}
	return "urn:wemanageit:" + instance + ":agent:" + agentID
}

// Revoked queues certificates of revoked or removed Servers for step-ca
// (agents.Issuer); Run reports them. Core refuses them itself at once.
func (m *Module) Revoked(ctx context.Context, serials []string) {
	if len(serials) == 0 {
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO stepca_revocations(serial) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, serials); err != nil {
		slog.ErrorContext(ctx, "step-ca: could not queue revocations", "error", err)
		return
	}
	m.wake()
}

// Run checks step-ca every minute on the leader: health and its alert,
// revocation reports, SSH host certificate renewals and the alert for
// agent certificates about to expire.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Tick runs one round of Run.
func (m *Module) Tick(ctx context.Context) {
	s, err := m.load(ctx)
	if err != nil {
		m.resolve(ctx, alertUnreachable, "step-ca is not initialised")
		m.resolve(ctx, alertExpiring, "step-ca is not initialised")
		m.resolve(ctx, alertSSHHosts, "step-ca is not initialised")
		return
	}
	healthy := m.check(ctx, s) == nil
	m.mu.Lock()
	switch {
	case healthy:
		m.down = time.Time{}
	case m.down.IsZero():
		m.down = time.Now()
	}
	down := m.down
	m.mu.Unlock()
	switch {
	case healthy:
		m.resolve(ctx, alertUnreachable, "step-ca answers again")
	case time.Since(down) >= unreachableAfter && (s.UseAgents || s.UseSSH):
		m.raise(ctx, alertUnreachable, "warning", "step-ca is unreachable",
			"Core has not reached step-ca since "+down.UTC().Format(time.RFC3339)+". Servers keep their certificates until they expire; check the step-ca add-on.")
	}
	if healthy {
		m.reportRevocations(ctx, s)
		if s.UseSSH {
			m.renewHosts(ctx)
		}
	}
	m.watchExpiry(ctx)
}

// reportRevocations tells step-ca about queued revocations.
func (m *Module) reportRevocations(ctx context.Context, s state) {
	rows, err := m.DB.Query(ctx, `SELECT serial FROM stepca_revocations WHERE reported_at IS NULL AND attempts<10 ORDER BY queued_at LIMIT 100`)
	if err != nil {
		return
	}
	var serials []string
	for rows.Next() {
		var serial string
		if rows.Scan(&serial) == nil {
			serials = append(serials, serial)
		}
	}
	rows.Close()
	if len(serials) == 0 {
		return
	}
	c, err := m.clientOf(ctx, s)
	if err != nil {
		return
	}
	p, err := m.agentsProvisioner(s)
	if err != nil {
		return
	}
	for _, serial := range serials {
		rc, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := c.Revoke(rc, p, serial, ca.ReasonCessationOfOperation, "Server revoked or removed in WeManageIt")
		cancel()
		var refused *ca.Error
		switch {
		case err == nil:
			_, _ = m.DB.Exec(ctx, `UPDATE stepca_revocations SET reported_at=now(),attempts=attempts+1,last_error='' WHERE serial=$1`, serial)
		case errors.As(err, &refused) && refused.Status < 500:
			// Already revoked, or not step-ca's: nothing to retry.
			_, _ = m.DB.Exec(ctx, `UPDATE stepca_revocations SET reported_at=now(),attempts=attempts+1,last_error=$2 WHERE serial=$1`, serial, err.Error())
		default:
			_, _ = m.DB.Exec(ctx, `UPDATE stepca_revocations SET attempts=attempts+1,last_error=$2 WHERE serial=$1`, serial, err.Error())
			return
		}
	}
}

// watchExpiry raises a critical alert while a Server's newest agent
// certificate expires within 3 days: renewals are failing.
func (m *Module) watchExpiry(ctx context.Context) {
	var n int
	var first string
	err := m.DB.QueryRow(ctx, `WITH latest AS (SELECT c.agent_id,max(c.expires_at) AS expires FROM agent_certificates c JOIN agents a ON a.id=c.agent_id WHERE NOT a.revoked GROUP BY c.agent_id)
 SELECT count(*),coalesce(min(e.name),'') FROM latest l JOIN environments e ON e.id=l.agent_id WHERE l.expires<now()+interval '3 days'`).Scan(&n, &first)
	if err != nil {
		return
	}
	if n == 0 {
		m.resolve(ctx, alertExpiring, "Every Server's agent certificate has more than 3 days left")
		return
	}
	title := fmt.Sprintf("%d Servers' agent certificates expire within 3 days", n)
	if n == 1 {
		title = "Server " + first + "'s agent certificate expires within 3 days"
	}
	m.raise(ctx, alertExpiring, "critical", title,
		"Renewals are failing. Check the step-ca add-on and the Servers' agents; a Server whose certificate expires cannot reconnect until it is enrolled again.")
}

func (m *Module) raise(ctx context.Context, key, level, title, message string) {
	if m.Raise == nil {
		return
	}
	if err := m.Raise(ctx, key, level, title, message); err != nil {
		slog.ErrorContext(ctx, "step-ca: could not raise an alert", "alert", key, "error", err)
	}
}

func (m *Module) resolve(ctx context.Context, key, message string) {
	if m.Resolve != nil {
		_ = m.Resolve(ctx, key, message)
	}
}
