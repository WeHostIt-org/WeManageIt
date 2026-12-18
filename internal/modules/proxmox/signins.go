package proxmox

// Proxmox sign-in events: each node's pvedaemon and pveproxy log, read
// through its agent, becomes security events in Firewall Management, with
// alerts for failures from a new address and sign-ins outside expected
// hours.

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const signInSchema = `CREATE TABLE IF NOT EXISTS proxmox_signin_addresses(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 address text NOT NULL,first_at timestamptz NOT NULL DEFAULT now(),last_at timestamptz NOT NULL DEFAULT now(),failures bigint NOT NULL DEFAULT 0,UNIQUE(integration_id,address));`

// SignInEvent is a Proxmox sign-in, failed or successful.
type SignInEvent struct {
	At      time.Time `json:"at"`
	Node    string    `json:"node"`
	Server  string    `json:"server"`
	User    string    `json:"user"`
	Address string    `json:"address"`
	OK      bool      `json:"ok"`
}

var (
	failLine    = regexp.MustCompile(`authentication failure; rhost=(\S+) user=(\S+)`)
	successLine = regexp.MustCompile(`successful auth for user '([^']{1,140})'`)
)

func signInScript(since int64) string {
	return fmt.Sprintf(`journalctl -u pvedaemon -u pveproxy --since @%d -o short-unix --no-pager -q 2>/dev/null | grep -E 'authentication failure|successful auth' | tail -n 5000`, since)
}

// parseSignIns reads journalctl's short-unix lines.
func parseSignIns(out, node, server string) []SignInEvent {
	list := []SignInEvent{}
	for _, l := range strings.Split(out, "\n") {
		ts, rest, ok := strings.Cut(strings.TrimSpace(l), " ")
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(ts, 64)
		if err != nil || f <= 0 {
			continue
		}
		e := SignInEvent{At: time.Unix(int64(f), 0).UTC(), Node: node, Server: server}
		if mm := failLine.FindStringSubmatch(rest); mm != nil {
			a, err := netip.ParseAddr(strings.TrimPrefix(mm[1], "::ffff:"))
			if err != nil {
				continue
			}
			e.Address, e.User = a.Unmap().String(), clean(mm[2], 140)
		} else if mm := successLine.FindStringSubmatch(rest); mm != nil {
			e.User, e.OK = clean(mm[1], 140), true
		} else {
			continue
		}
		list = append(list, e)
	}
	return list
}

// outsideHours says whether t (in the server's zone) is outside "08-18".
func outsideHours(t time.Time, hours string) bool {
	from, to, ok := strings.Cut(hours, "-")
	if !ok {
		return false
	}
	a, _ := strconv.Atoi(from)
	b, _ := strconv.Atoi(to)
	h := t.Local().Hour()
	if a <= b {
		return h < a || h >= b
	}
	return h < a && h >= b
}

// signInsDue reads new sign-ins from every covered node.
func (m *Module) signInsDue(ctx context.Context, cluster, name string, s AdminSettings) {
	if !s.SignIns || m.HostRun == nil {
		return
	}
	var at *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT login_at FROM proxmox_admin_settings WHERE integration_id::text=$1`, cluster).Scan(&at)
	now := m.now()
	if at != nil && now.Sub(*at) < 5*time.Minute {
		return
	}
	since := now.Add(-time.Hour)
	if at != nil && at.After(now.Add(-24*time.Hour)) {
		since = *at
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings(integration_id,login_at) VALUES($1,$2) ON CONFLICT (integration_id) DO UPDATE SET login_at=$2`, cluster, now)
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return
	}
	set, _ := m.provisionSettings(ctx)
	all := []SignInEvent{}
	for _, n := range inv.Nodes {
		server := set.NodeServers[n.Name]
		if server == "" || n.Status != "online" {
			continue
		}
		exit, out, err := m.HostRun(ctx, server, signInScript(since.Unix()), 60)
		if err != nil || exit > 1 { // grep exits 1 when nothing matched
			continue
		}
		all = append(all, parseSignIns(out, n.Name, server)...)
	}
	if len(all) == 0 {
		return
	}
	if m.SignIns != nil {
		_ = m.SignIns(ctx, cluster, all)
	}
	newAddr, late := []string{}, []string{}
	for _, e := range all {
		if !e.OK {
			// The row is new when the insert, not the update, wrote it.
			var fresh bool
			if m.DB.QueryRow(ctx, `INSERT INTO proxmox_signin_addresses(integration_id,address,failures) VALUES($1,$2,1)
 ON CONFLICT (integration_id,address) DO UPDATE SET last_at=now(),failures=proxmox_signin_addresses.failures+1 RETURNING (xmax = 0)`, cluster, e.Address).Scan(&fresh) == nil &&
				fresh && len(newAddr) < 20 {
				newAddr = append(newAddr, e.Address+" ("+e.User+" on "+e.Node+")")
			}
		} else if s.ExpectedHours != "" && outsideHours(e.At, s.ExpectedHours) && len(late) < 20 {
			late = append(late, e.User+" on "+e.Node+" at "+e.At.Local().Format("2006-01-02 15:04"))
		}
	}
	if len(newAddr) > 0 {
		m.alert(ctx, "proxmox-signin:"+cluster+":new:"+now.Format("20060102T1504"), cluster, name, "warning", "Failed Proxmox sign-ins from a new address on "+name,
			"Failed sign-ins came from addresses not seen before: "+strings.Join(newAddr, ", ")+".", true)
	}
	if len(late) > 0 {
		m.alert(ctx, "proxmox-signin:"+cluster+":hours:"+now.Format("20060102T1504"), cluster, name, "warning", "Proxmox sign-ins outside expected hours on "+name,
			"Sign-ins outside "+s.ExpectedHours+": "+strings.Join(late, ", ")+".", true)
	}
}
