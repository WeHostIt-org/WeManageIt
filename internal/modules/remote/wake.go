package remote

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// wakeEvery is the shortest time between two Wakes of one connection;
// wakesPerAgent the most Wakes one server's agent sends in a minute, over
// all its connections.
const (
	wakeEvery     = "30 seconds"
	wakesPerAgent = 10
)

// checkWakeMAC normalizes a Wake-on-LAN MAC address: empty, or a unicast,
// non-zero six-byte address, written lower case with colons. The agent
// checks it again.
func checkWakeMAC(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	mac, err := net.ParseMAC(s)
	if err != nil || len(mac) != 6 {
		return "", errors.New("Enter the Wake-on-LAN MAC address as six pairs of hex digits, such as 00:11:22:aa:bb:cc")
	}
	if mac[0]&1 == 1 {
		return "", errors.New("Enter the host's own MAC address: multicast and broadcast addresses cannot be woken")
	}
	if mac.String() == "00:00:00:00:00:00" {
		return "", errors.New("Enter the host's own MAC address, not zeros")
	}
	return mac.String(), nil
}

// wake sends a Wake-on-LAN packet for a connection's host through its
// server's agent. It needs what opening the connection needs now (Connect
// access or an approved request, the policies' hours, a recent sign-in
// where a policy asks), so it is never a way around them; a connection the
// person may not see is not found. One Wake per connection every 30
// seconds and at most wakesPerAgent a minute through one agent, kept in
// the database; every Wake is audited.
func (m *Module) wake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := person(r)
	t, err := m.Resolve(ctx, u, r.PathValue("id"))
	var re *terminals.RemoteError
	if errors.As(err, &re) {
		// Launch problems of a sleeping host (a gateway, a Credential) do
		// not stop a Wake; access refusals do.
		if re.Status == 404 || re.Status == 403 {
			platform.Error(w, re.Status, re.Message)
			return
		}
	} else if err != nil {
		platform.Error(w, 503, "Could not check access to the connection")
		return
	}
	if t.ID == "" {
		platform.Error(w, 404, "Connection not found")
		return
	}
	c, err := m.one(ctx, t.ID)
	if err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	if c.WakeMAC == "" || c.Host == "" {
		platform.Error(w, 409, "This connection has no Wake-on-LAN MAC address; an administrator adds one")
		return
	}
	if m.Wake == nil {
		platform.Error(w, 501, "Wake-on-LAN is not available here")
		return
	}
	if t.StepUp && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	// Both bounds in one transaction, under a lock per agent, so Wakes of
	// different connections cannot pass the agent's bound together.
	refusal := ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.remote.wake:' || $1::bigint || ':' || $2::text))`, int64(tenant.Of(ctx)), c.EnvironmentID); err != nil {
			return err
		}
		// Wakes, not connections, are counted: a connection wakes at most
		// every 30 seconds, so its last two Wakes are all a minute can hold.
		var recent int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum((woken_at > now() - interval '1 minute')::int + (COALESCE(prev_woken_at > now() - interval '1 minute', false))::int),0)
 FROM remote_connections WHERE tenant_id=$1 AND environment_id=$2`,
			int64(tenant.Of(ctx)), c.EnvironmentID).Scan(&recent); err != nil {
			return err
		}
		if recent >= wakesPerAgent {
			refusal = fmt.Sprintf("This server's agent sent %d Wakes in the last minute; try again shortly", wakesPerAgent)
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE remote_connections SET prev_woken_at=woken_at,woken_at=now() WHERE id::text=$1 AND tenant_id=$2
 AND (woken_at IS NULL OR woken_at < now() - interval '`+wakeEvery+`')`, c.ID, int64(tenant.Of(ctx)))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			refusal = "This host was woken in the last 30 seconds; give it time to start"
		}
		return nil
	})
	if err != nil {
		slog.Error("remote wake", "error", err)
		platform.Error(w, 500, "Could not wake the host")
		return
	}
	if refusal != "" {
		platform.Error(w, 429, refusal)
		return
	}
	sent, err := m.Wake(ctx, c.EnvironmentID, c.WakeMAC)
	if err != nil {
		platform.Audit(m.DB, r, "remote.connection.wake", "remote-connection:"+c.ID, "failure")
		platform.Error(w, 502, err.Error())
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "remote.connection.wake", "remote-connection:"+c.ID, "success", nil, map[string]any{"name": c.Name, "mac": c.WakeMAC, "sent": sent})
	platform.JSON(w, 202, map[string]any{"sent": sent})
}
