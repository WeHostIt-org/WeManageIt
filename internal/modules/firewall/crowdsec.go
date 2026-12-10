package firewall

import (
	"context"
	"net/netip"
	"strings"

	"wemanageit/internal/modules/crowdsec"
)

// CrowdSecSource makes CrowdSec's active decisions a block source and an
// event source, read through crowdsec.DecisionService only: it never bans
// or unbans (those stay on the CrowdSec module's guarded paths). Simulated
// decisions, which block nothing, and community blocklists, which come and
// go in thousands, are left out, as on Intrusion Protection. Core
// registers it only in editions that run the CrowdSec module.
func CrowdSecSource(svc crowdsec.DecisionService) interface {
	BlockSource
	EventSource
} {
	return crowdsecSource{svc}
}

type crowdsecSource struct{ svc crowdsec.DecisionService }

func (crowdsecSource) Name() string { return "crowdsec" }

// communityOrigin reports a decision from a community or subscribed
// blocklist (CrowdSec's origins CAPI and lists).
func communityOrigin(origin string) bool {
	o := strings.ToLower(origin)
	return o == "capi" || o == "lists"
}

// active lists the decisions this source counts.
func (c crowdsecSource) active(ctx context.Context) ([]crowdsec.Decision, error) {
	// A nil user: every source; the firewall module keeps what the person
	// may read.
	list, err := c.svc.ActiveDecisions(ctx, nil, crowdsec.DecisionFilter{Limit: 5000})
	if err != nil {
		return nil, err
	}
	kept := list[:0]
	for _, d := range list {
		if d.Simulated || communityOrigin(d.Origin) || d.Value == "" {
			continue
		}
		if s := strings.ToLower(d.Scope); s != "" && s != "ip" && s != "range" {
			// Countries, AS numbers and usernames are not addresses.
			continue
		}
		kept = append(kept, d)
	}
	return kept, nil
}

func decisionDetail(d crowdsec.Decision) string {
	detail := "scenario " + d.Scenario
	if d.Scenario == "" {
		detail = "decision"
	}
	if d.Type != "" && d.Type != "ban" {
		detail += " (" + d.Type + ")"
	}
	return detail
}

// Blocks implements BlockSource: one block per active decision. A Local
// API connection has no Server; only administrators see its blocks.
func (c crowdsecSource) Blocks(ctx context.Context) ([]Block, error) {
	list, err := c.active(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Block, 0, len(list))
	for _, d := range list {
		since := d.FirstSeen
		b := Block{Address: d.Value, Source: "crowdsec", EnvironmentID: d.EnvironmentID, Server: d.Place, Detail: decisionDetail(d), Until: d.Until}
		if !since.IsZero() {
			b.Since = &since
		}
		out = append(out, b)
	}
	return out, nil
}

// Since implements EventSource: a ban event for each decision first seen
// at or after cursor (Unix milliseconds of FirstSeen). The event's Ref
// names the decision, so one seen twice is stored once.
func (c crowdsecSource) Since(ctx context.Context, cursor int64, limit int) ([]Event, int64, error) {
	list, err := c.active(ctx)
	if err != nil {
		return nil, cursor, err
	}
	next := cursor
	var out []Event
	// Oldest first, so a limit keeps the earliest and the cursor moves on.
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		d := list[i]
		ms := d.FirstSeen.UnixMilli()
		if d.FirstSeen.IsZero() || ms < cursor {
			continue
		}
		e := Event{At: d.FirstSeen, Action: "ban", Rule: d.Scenario, EnvironmentID: d.EnvironmentID,
			Ref: "cs:" + d.Source + ":" + itoa(d.ID)}
		if a, err := netip.ParseAddr(d.Value); err == nil {
			e.SrcIP = a.Unmap().String()
		} else if p, err := netip.ParsePrefix(d.Value); err == nil {
			e.SrcIP = p.Masked().String()
		}
		out = append(out, e)
		if ms > next {
			next = ms
		}
	}
	return out, next, nil
}
