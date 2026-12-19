package proxmox

// Proxmox sign-in events: each node's pvedaemon and pveproxy log, read
// through its agent, becomes security events in Firewall Management, with
// alerts for failures from a new address and sign-ins outside expected
// hours.
//
// The journal is read as JSON and treated as hostile: only entries whose
// journald-set unit (_SYSTEMD_UNIT) is pvedaemon or pveproxy, with a
// matching identifier, count; only the first line of a message is parsed,
// against anchored patterns; user names are bounded. Each node keeps its
// own journal cursor, which moves only to the last entry read, after a
// read that succeeded.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const signInSchema = `CREATE TABLE IF NOT EXISTS proxmox_signin_addresses(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 address text NOT NULL,first_at timestamptz NOT NULL DEFAULT now(),last_at timestamptz NOT NULL DEFAULT now(),failures bigint NOT NULL DEFAULT 0,UNIQUE(integration_id,address));
ALTER TABLE proxmox_admin_settings ADD COLUMN IF NOT EXISTS login_cursors jsonb NOT NULL DEFAULT '{}';`

// SignInEvent is a Proxmox sign-in, failed or successful.
type SignInEvent struct {
	At      time.Time `json:"at"`
	Node    string    `json:"node"`
	Server  string    `json:"server"`
	User    string    `json:"user"`
	Address string    `json:"address"`
	OK      bool      `json:"ok"`
	cursor  string
}

var (
	failLine     = regexp.MustCompile(`^authentication failure; rhost=(\S{1,80}) user=(\S{1,64}) msg=[^\n]{0,300}$`)
	successLine  = regexp.MustCompile(`^<[A-Za-z0-9._@!-]{1,64}> successful auth for user '([A-Za-z0-9._@!-]{1,64})'$`)
	signInUnits  = map[string]string{"pvedaemon.service": "pvedaemon", "pveproxy.service": "pveproxy"}
	journalCurs  = regexp.MustCompile(`^[A-Za-z0-9=;_-]{1,400}$`)
	signInsLimit = 5000
)

// signInScript reads matching journal entries as JSON, oldest first, at
// most signInsLimit of them: the rest are read next time from the cursor.
func signInScript(since int64, cursor string) string {
	from := fmt.Sprintf("--since @%d", since)
	if journalCurs.MatchString(cursor) {
		from = "--after-cursor='" + cursor + "'"
	}
	return fmt.Sprintf(`journalctl -u pvedaemon -u pveproxy %s -o json --output-fields=MESSAGE,_SYSTEMD_UNIT,SYSLOG_IDENTIFIER --no-pager -q 2>/dev/null | grep -E 'authentication failure|successful auth' | head -n %d`, from, signInsLimit)
}

// parseSignIns reads journalctl's JSON lines. own lists addresses that are
// Core's or the cluster's own: no event is made for them.
func parseSignIns(out, node, server string, own map[netip.Addr]bool) []SignInEvent {
	list := []SignInEvent{}
	for _, l := range strings.Split(out, "\n") {
		var e struct {
			Message    any    `json:"MESSAGE"`
			Unit       string `json:"_SYSTEMD_UNIT"`
			Identifier string `json:"SYSLOG_IDENTIFIER"`
			Realtime   string `json:"__REALTIME_TIMESTAMP"`
			Cursor     string `json:"__CURSOR"`
		}
		if len(l) > 8192 || json.Unmarshal([]byte(strings.TrimSpace(l)), &e) != nil {
			continue
		}
		msg, ok := e.Message.(string)
		if want, known := signInUnits[e.Unit]; !ok || !known || e.Identifier != want {
			continue
		}
		us, err := strconv.ParseInt(e.Realtime, 10, 64)
		if err != nil || us <= 0 {
			continue
		}
		first, _, _ := strings.Cut(msg, "\n")
		ev := SignInEvent{At: time.UnixMicro(us).UTC(), Node: node, Server: server, cursor: e.Cursor}
		if mm := failLine.FindStringSubmatch(first); mm != nil {
			a, err := netip.ParseAddr(strings.TrimPrefix(mm[1], "::ffff:"))
			if err != nil {
				continue
			}
			a = a.Unmap()
			if own[a] || a.IsLoopback() || a.IsUnspecified() {
				continue
			}
			ev.Address, ev.User = a.String(), cleanUser(mm[2])
		} else if mm := successLine.FindStringSubmatch(first); mm != nil {
			ev.User, ev.OK = cleanUser(mm[1]), true
		} else {
			continue
		}
		list = append(list, ev)
	}
	return list
}

// cleanUser bounds a user name for events and alerts.
func cleanUser(s string) string {
	s = strings.Map(func(r rune) rune {
		if r <= 32 || r == 127 || r == '<' || r == '>' || r == '"' || r == '\'' || r == '`' {
			return -1
		}
		return r
	}, s)
	if len(s) > 64 {
		s = s[:64]
	}
	return s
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

// ownAddresses are the cluster's node addresses and Core's own, which
// never make sign-in events.
func (m *Module) ownAddresses(ctx context.Context, cluster string) map[netip.Addr]bool {
	own := map[netip.Addr]bool{}
	if c, _, err := m.Connect(ctx, cluster); err == nil {
		var status []struct {
			Type string `json:"type"`
			IP   string `json:"ip"`
		}
		if c.Get(ctx, "/cluster/status", &status) == nil {
			for _, s := range status {
				if a, err := netip.ParseAddr(s.IP); err == nil && s.Type == "node" {
					own[a.Unmap()] = true
				}
			}
		}
	}
	if m.CoreAddresses != nil {
		for _, a := range m.CoreAddresses(ctx) {
			own[a.Unmap()] = true
		}
	}
	for _, a := range m.ProvisionedCoreAddresses(ctx) {
		own[a] = true
	}
	// Only the exact front proxies set for this cluster; never Core's
	// trusted proxy ranges, which may cover whole private networks.
	for _, p := range m.adminSettings(ctx, cluster).FrontProxies {
		if a, err := netip.ParseAddr(p); err == nil {
			own[a.Unmap()] = true
		}
	}
	return own
}

// ProvisionedCoreAddresses are the addresses guests and Proxmox reach Core
// on, from Provisioning settings: Core's address, and what its URL's host
// name resolves to.
func (m *Module) ProvisionedCoreAddresses(ctx context.Context) []netip.Addr {
	set, err := m.provisionSettings(ctx)
	if err != nil {
		return nil
	}
	out := []netip.Addr{}
	if a, err := netip.ParseAddr(set.CoreAddress); err == nil {
		out = append(out, a.Unmap())
	}
	if u, err := url.Parse(set.CoreURL); err == nil && u.Hostname() != "" {
		if a, err := netip.ParseAddr(u.Hostname()); err == nil {
			out = append(out, a.Unmap())
		} else {
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			ips, _ := net.DefaultResolver.LookupNetIP(rctx, "ip", u.Hostname())
			cancel()
			for _, a := range ips {
				out = append(out, a.Unmap())
			}
		}
	}
	return out
}

// signInsDue reads new sign-ins from every covered node.
func (m *Module) signInsDue(ctx context.Context, cluster, name string, s AdminSettings) {
	if !s.SignIns || m.HostRun == nil {
		return
	}
	var at *time.Time
	cursors := map[string]string{}
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT login_at,login_cursors FROM proxmox_admin_settings WHERE integration_id::text=$1`, cluster).Scan(&at, &raw)
	_ = json.Unmarshal(raw, &cursors)
	now := m.now()
	if at != nil && now.Sub(*at) < 5*time.Minute {
		return
	}
	// login_at only paces the reads; where each node's read starts is its
	// cursor.
	_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings(integration_id,login_at) VALUES($1,$2) ON CONFLICT (integration_id) DO UPDATE SET login_at=$2`, cluster, now)
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return
	}
	set, _ := m.provisionSettings(ctx)
	own := m.ownAddresses(ctx, cluster)
	all := []SignInEvent{}
	since := now.Add(-time.Hour).Unix()
	for _, n := range inv.Nodes {
		server := m.nodeServer(set, cluster, n.Name)
		if server == "" || n.Status != "online" {
			continue
		}
		exit, out, err := m.nodeRun(ctx, server, signInScript(since, cursors[n.Name]), 60)
		if err != nil || exit > 1 { // grep exits 1 when nothing matched
			continue
		}
		got := parseSignIns(out, n.Name, server, own)
		all = append(all, got...)
		// The cursor moves to the last entry of a read that succeeded;
		// entries that did not parse still move it past them.
		last := ""
		for _, l := range strings.Split(out, "\n") {
			var e struct {
				Cursor string `json:"__CURSOR"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(l)), &e) == nil && journalCurs.MatchString(e.Cursor) {
				last = e.Cursor
			}
		}
		if last != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_admin_settings SET login_cursors=login_cursors||jsonb_build_object($2::text,$3::text) WHERE integration_id::text=$1`, cluster, n.Name, last)
		}
	}
	// Address state is kept for 90 days and at most 10,000 addresses.
	_, _ = m.DB.Exec(ctx, `DELETE FROM proxmox_signin_addresses WHERE integration_id::text=$1 AND (last_at<$2 OR id IN
 (SELECT id FROM proxmox_signin_addresses WHERE integration_id::text=$1 ORDER BY last_at DESC OFFSET 10000))`, cluster, now.Add(-90*24*time.Hour))
	if len(all) == 0 {
		return
	}
	if m.SignIns != nil {
		_ = m.SignIns(ctx, cluster, all)
	}
	day := now.Format("20060102")
	late := []string{}
	alerted := map[string]bool{}
	for _, e := range all {
		if !e.OK {
			// The row is new when the insert, not the update, wrote it.
			var fresh bool
			if m.DB.QueryRow(ctx, `INSERT INTO proxmox_signin_addresses(integration_id,address,failures) VALUES($1,$2,1)
 ON CONFLICT (integration_id,address) DO UPDATE SET last_at=now(),failures=proxmox_signin_addresses.failures+1 RETURNING (xmax = 0)`, cluster, e.Address).Scan(&fresh) == nil &&
				fresh && !alerted[e.Address] && len(alerted) < 20 {
				alerted[e.Address] = true
				m.alert(ctx, "proxmox-signin:"+cluster+":new:"+e.Address+":"+day, cluster, name, "warning", "Failed Proxmox sign-ins from a new address on "+name,
					"Failed sign-ins came from "+e.Address+", not seen before, for "+e.User+" on "+e.Node+".", true)
			}
		} else if s.ExpectedHours != "" && outsideHours(e.At, s.ExpectedHours) && len(late) < 20 {
			late = append(late, e.User+" on "+e.Node+" at "+e.At.Local().Format("2006-01-02 15:04"))
		}
	}
	if len(late) > 0 {
		m.alert(ctx, "proxmox-signin:"+cluster+":hours:"+day, cluster, name, "warning", "Proxmox sign-ins outside expected hours on "+name,
			"Sign-ins outside "+s.ExpectedHours+": "+strings.Join(late, ", ")+".", true)
	}
}
