package crowdsec

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/alerts"
)

// protected are the ranges never banned: the shared Never Ban list,
// WeManageIt's own public address, the addresses of the machine Core runs
// on, and the requester's address (client) when there is one.
func (m *Module) protected(ctx context.Context, client string) []netip.Prefix {
	var never []string
	if m.NeverBan != nil {
		never, _ = m.NeverBan(ctx)
	}
	public := ""
	if m.PublicURL != nil {
		public = m.PublicURL(ctx)
	}
	out := intrusion.Protected(ctx, never, client, public)
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && !ip.Unmap().IsLoopback() && !ip.Unmap().IsLinkLocalUnicast() {
					out = append(out, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
				}
			}
		}
	}
	return out
}

// hits reports whether banning a decision's value would ban a protected
// address: an address inside, or a range overlapping, a protected range.
func hits(ranges []netip.Prefix, scope, value string) bool {
	p, err := intrusion.ParsePrefix(value)
	if err != nil {
		return false
	}
	if strings.EqualFold(scope, "range") || strings.Contains(value, "/") {
		return intrusion.Overlaps(ranges, p)
	}
	return intrusion.Covers(ranges, p.Addr())
}

// Spike is a source's recent count of new decisions against its usual one.
type Spike struct {
	Recent, Baseline int
	// Level is "" (no spike), warning or critical; Clear reports that no
	// 15-minute window of the last hour reached the threshold.
	Level string
	Clear bool
}

// spike judges counts, newest bucket first (one per 5 minutes), over 7
// days: at least the minimum in 15 minutes and the factor times the
// median 15-minute count.
func spike(counts []int, s Settings) Spike {
	window := func(i int) int {
		n := 0
		for k := i; k < i+spikeBuckets && k < len(counts); k++ {
			n += counts[k]
		}
		return n
	}
	var windows []int
	for i := 0; i+spikeBuckets <= len(counts); i += spikeBuckets {
		windows = append(windows, window(i))
	}
	sort.Ints(windows)
	baseline := 0
	if len(windows) > 0 {
		baseline = windows[len(windows)/2]
	}
	threshold := float64(s.SpikeMinimum)
	if f := s.SpikeFactor * float64(max(baseline, 1)); f > threshold {
		threshold = f
	}
	res := Spike{Recent: window(0), Baseline: baseline, Clear: true}
	if float64(res.Recent) >= threshold {
		res.Level = "warning"
		if float64(res.Recent) >= 4*threshold {
			res.Level = "critical"
		}
	}
	for i := 0; i < 12 && i < len(counts); i++ {
		if float64(window(i)) >= threshold {
			res.Clear = false
		}
	}
	return res
}

func (m *Module) counts(ctx context.Context, key string) ([]int, error) {
	slots := int(7 * 24 * time.Hour / bucket)
	counts := make([]int, slots)
	newest := m.now().UTC().Truncate(bucket)
	rows, err := m.DB.Query(ctx, `SELECT bucket,decisions FROM crowdsec_buckets WHERE source=$1 AND bucket>$2`, key, newest.Add(-7*24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var at time.Time
		var n int
		if rows.Scan(&at, &n) == nil {
			if i := int(newest.Sub(at) / bucket); i >= 0 && i < slots {
				counts[i] += n
			}
		}
	}
	return counts, rows.Err()
}

func (m *Module) raise(ctx context.Context, e alerts.Event) error {
	if m.Raise == nil {
		return nil
	}
	return m.Raise(ctx, e)
}

func (m *Module) resolve(ctx context.Context, key, message string) {
	if m.Resolve != nil {
		_ = m.Resolve(ctx, key, message)
	}
}

// evaluateSource raises or resolves a source's decision spike and
// protected-address alerts.
func (m *Module) evaluateSource(ctx context.Context, src source, s Settings, kind, id string) error {
	counts, err := m.counts(ctx, src.Key)
	if err != nil {
		return err
	}
	sp := spike(counts, s)
	key := "crowdsec:spike:" + src.Key
	switch {
	case sp.Level != "":
		if err := m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecDecisionSpike, Level: sp.Level, EnvironmentID: src.Env, ResourceKind: kind, ResourceID: id, ResourceName: src.Name,
			Title:   "CrowdSec decision spike on " + src.Name,
			Message: fmt.Sprintf("%d new decisions in the last 15 minutes; usually %d.", sp.Recent, sp.Baseline),
			Details: map[string]string{"decisions": strconv.Itoa(sp.Recent), "baseline": strconv.Itoa(sp.Baseline)}}); err != nil {
			return err
		}
	case sp.Clear:
		m.resolve(ctx, key, "New decisions are back to normal")
	}
	ranges := m.protected(ctx, "")
	rows, err := m.DB.Query(ctx, `SELECT scope,value,scenario FROM crowdsec_decisions WHERE source=$1 AND type='ban' AND NOT simulated`, src.Key)
	if err != nil {
		return err
	}
	var found []string
	for rows.Next() {
		var scope, value, scenario string
		if rows.Scan(&scope, &value, &scenario) == nil && hits(ranges, scope, value) {
			found = append(found, value+" ("+scenario+")")
		}
	}
	rows.Close()
	key = "crowdsec:protected:" + src.Key
	if len(found) == 0 {
		m.resolve(ctx, key, "No protected address is banned")
		return nil
	}
	sort.Strings(found)
	if len(found) > 20 {
		found = append(found[:20], "and more")
	}
	return m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecProtectedBanned, Level: "critical", EnvironmentID: src.Env, ResourceKind: kind, ResourceID: id, ResourceName: src.Name,
		Title: "CrowdSec banned a protected address on " + src.Name, Message: "Unban it from the CrowdSec page, and check why it was banned; add it to an allowlist if it should never be banned.",
		Details: map[string]string{"decisions": strconv.Itoa(len(found)), "addresses": strings.Join(found, ", ")}})
}

// evaluateServer raises and resolves a Server's CrowdSec alerts.
func (m *Module) evaluateServer(ctx context.Context, t target, prevState string, st agentprotocol.CrowdSecStatus, _ []agentprotocol.CrowdSecDecision) error {
	if m.Raise == nil || m.Resolve == nil {
		return nil
	}
	downKey := "crowdsec:down:" + t.ID
	switch {
	case st.State == agentprotocol.CrowdSecOK:
		m.resolve(ctx, downKey, "CrowdSec answers again")
	case (st.State == agentprotocol.CrowdSecNotRunning || st.State == agentprotocol.CrowdSecError) && prevState == agentprotocol.CrowdSecOK:
		if err := m.raise(ctx, alerts.Event{Key: downKey, Type: alerts.CrowdSecDown, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
			Title: "CrowdSec stopped answering on " + t.Name, Message: st.Message, Details: map[string]string{"state": st.State}}); err != nil {
			return err
		}
	case st.State == agentprotocol.CrowdSecNotInstalled || st.State == agentprotocol.CrowdSecUnavailable:
		m.resolve(ctx, downKey, "CrowdSec is no longer read on this Server")
	}
	if st.State != agentprotocol.CrowdSecOK {
		return nil
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	if err := m.evaluateSource(ctx, serverSource(t), s, "environment", t.ID); err != nil {
		return err
	}
	now := m.now()
	// Bouncers that stopped pulling are not enforcing decisions.
	var stale []string
	for _, b := range st.Bouncers {
		if b.Valid && b.LastPull != nil && now.Sub(*b.LastPull) > time.Duration(s.BouncerStaleMinutes)*time.Minute {
			stale = append(stale, b.Name)
		}
	}
	key := "crowdsec:bouncers:" + t.ID
	if len(stale) == 0 {
		m.resolve(ctx, key, "Every bouncer pulls decisions")
	} else if err := m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecBouncerStale, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
		Title:   fmt.Sprintf("%d CrowdSec bouncers stopped pulling on %s", len(stale), t.Name),
		Message: fmt.Sprintf("No pull for over %d minutes, so they are not enforcing decisions: %s.", s.BouncerStaleMinutes, strings.Join(stale, ", ")),
		Details: map[string]string{"bouncers": strings.Join(stale, ", ")}}); err != nil {
		return err
	}
	stale = nil
	for _, x := range st.Machines {
		if x.Validated && x.LastHeartbeat != nil && now.Sub(*x.LastHeartbeat) > time.Duration(s.MachineStaleMinutes)*time.Minute {
			stale = append(stale, x.MachineID)
		}
	}
	key = "crowdsec:machines:" + t.ID
	if len(stale) == 0 {
		m.resolve(ctx, key, "Every machine sends its heartbeat")
	} else if err := m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecMachineStale, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
		Title:   fmt.Sprintf("%d CrowdSec machines stopped their heartbeat on %s", len(stale), t.Name),
		Message: fmt.Sprintf("No heartbeat for over %d minutes: %s.", s.MachineStaleMinutes, strings.Join(stale, ", ")),
		Details: map[string]string{"machines": strings.Join(stale, ", ")}}); err != nil {
		return err
	}
	var updates, heldUpdates []string
	held := m.holds(ctx, t.ID)
	for _, h := range st.Hub {
		switch {
		case h.UpdateAvailable && held[h.Kind+":"+h.Name]:
			heldUpdates = append(heldUpdates, h.Name)
		case h.UpdateAvailable:
			updates = append(updates, h.Name)
		}
	}
	// Held items with updates are told apart, so a hold is not forgotten.
	key = "crowdsec:held:" + t.ID
	if len(heldUpdates) == 0 {
		m.resolve(ctx, key, "No held hub item has an update")
	} else {
		sort.Strings(heldUpdates)
		if len(heldUpdates) > 20 {
			heldUpdates = append(heldUpdates[:20:20], "and more")
		}
		if err := m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecHeldUpdates, Level: "info", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
			Title:   fmt.Sprintf("Held CrowdSec hub items on %s have updates", t.Name),
			Message: "These are held against upgrades and have updates: " + strings.Join(heldUpdates, ", ") + ". Let them go or renew the hold from the Server's CrowdSec tab."}); err != nil {
			return err
		}
	}
	key = "crowdsec:hub:" + t.ID
	if len(updates) == 0 || !s.HubAlerts {
		m.resolve(ctx, key, "The hub is up to date")
		return nil
	}
	sort.Strings(updates)
	shown := updates
	if len(shown) > 20 {
		shown = append(shown[:20:20], "and more")
	}
	return m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecHubUpdates, Level: "info", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
		Title: fmt.Sprintf("%d CrowdSec hub updates on %s", len(updates), t.Name), Message: "Update them from the Server's CrowdSec tab: " + strings.Join(shown, ", ") + ".",
		Details: map[string]string{"updates": strconv.Itoa(len(updates))}})
}
