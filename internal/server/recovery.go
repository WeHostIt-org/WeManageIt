package server

import (
	"context"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/platform"
)

// wireRecovery connects Recovery (docs/RECOVERY.md) to what it reads: the
// backup coverage report, the inventory where the edition has it, what a
// person may see, and alerts.
func wireRecovery(m *recovery.Module, db *pgxpool.Pool, a *auth.Module, policies *backuppolicies.Module, inv *inventory.Module, alertModule *alerts.Module, has func(string) bool) {
	m.HasRight = a.HasRight
	m.Raise, m.Resolve, m.OpenAlerts = alertModule.Raise, alertModule.Resolve, alertModule.OpenKeys
	m.Publish = func(ctx context.Context, path string) { _ = live.Publish(ctx, db, path) }
	if policies != nil && has("backuppolicies") {
		m.Hosts = func(ctx context.Context, testDays int) ([]recovery.HostData, error) {
			c, err := policies.Coverage(ctx, 48, testDays)
			if err != nil {
				return nil, err
			}
			return recoveryHosts(c), nil
		}
	}
	useInventory := inv != nil && has("inventory")
	if useInventory {
		m.Inventory = func(ctx context.Context, tenantID int64) (recovery.Graph, error) {
			g, err := inv.RecoveryGraph(ctx, tenantID)
			if err != nil {
				return recovery.Graph{}, err
			}
			out := recovery.Graph{Collected: g.Collected, Assets: make([]recovery.Asset, 0, len(g.Assets)), Edges: make([]recovery.Edge, 0, len(g.Edges))}
			for _, x := range g.Assets {
				out.Assets = append(out.Assets, recovery.Asset{ID: x.ID, Key: x.Key, Kind: x.Kind, Name: x.Name, Ref: x.Ref, PermKind: x.PermKind, PermID: x.PermID,
					Scope: x.Scope, Site: x.Site, Criticality: x.Criticality})
			}
			for _, e := range g.Edges {
				out.Edges = append(out.Edges, recovery.Edge{From: e.From, To: e.To, Type: e.Type})
			}
			return out, nil
		}
	}
	// What a person sees follows the inventory's own rules where it runs
	// (each service is an inventory asset), and for Servers without it
	// the resource permissions: administrators, everyone outside resource
	// mode, transparent resource mode, or a read permission. Backup policy
	// names follow the same rules as the inventory's backup-policy assets.
	m.Viewer = func(ctx context.Context, u platform.User) recovery.Seer {
		h := a.AccessFor(ctx, u)
		if h.Admin {
			yes := func(string, string) bool { return true }
			return recovery.Seer{Admin: true, Service: func(recovery.ServiceFacts) bool { return true }, Protector: yes, Write: yes}
		}
		resource := func(kind, id string) bool {
			if h.Resources {
				if h.Transparent {
					return true
				}
			} else if kind == "server" || kind == "uptime-monitor" {
				return true
			}
			if kind == "backup-policy" && h.Rights[inventory.RightBackup] {
				return true
			}
			if kind == "server" && h.Rights[inventory.RightInfrastructure] {
				return true
			}
			return h.Permit(kind, id, "read")
		}
		var readable func(string) bool
		seen := false
		return recovery.Seer{
			Service: func(s recovery.ServiceFacts) bool {
				if s.AssetID != "" && useInventory {
					if !seen {
						// The inventory decides every asset in one pass, the
						// first time it is asked.
						seen = true
						readable = inv.ReadableBy(ctx, u)
					}
					return readable(s.AssetID)
				}
				if s.Kind == "server" {
					return resource("server", s.PermID)
				}
				// Without the inventory only Servers are listed; anything
				// else stays hidden rather than guessed.
				return false
			},
			Protector: func(kind, id string) bool {
				switch kind {
				case "backup-policy", "server", "uptime-monitor":
					return resource(kind, id)
				}
				return false
			},
			Write: func(kind, id string) bool { return h.Permit(kind, id, "write") },
		}
	}
}

// recoveryHosts turns the backup coverage report into what Recovery
// judges: per Server, its own files, its volumes and its containers, each
// part with the streams that copy it.
func recoveryHosts(c backuppolicies.Coverage) []recovery.HostData {
	out := make([]recovery.HostData, 0, len(c.Servers))
	for _, s := range c.Servers {
		h := recovery.HostData{ServerID: s.ID, Error: s.Error, Files: []recovery.PartFacts{}, Volumes: []recovery.PartFacts{}, Containers: []recovery.ContainerData{}}
		for _, res := range s.Resources {
			parts := recoveryParts(res.Parts)
			switch res.Kind {
			case "host":
				h.Files = parts
			case "volume":
				streams := []recovery.StreamFacts{}
				for _, p := range parts {
					streams = append(streams, p.Streams...)
				}
				h.Volumes = append(h.Volumes, recovery.PartFacts{Name: res.Name, Streams: streams})
			case "container":
				h.Containers = append(h.Containers, recovery.ContainerData{Name: res.Name, Stateless: res.Status == "stateless", Parts: parts})
			}
		}
		out = append(out, h)
	}
	return out
}

func recoveryParts(parts []backuppolicies.CoveredPart) []recovery.PartFacts {
	out := make([]recovery.PartFacts, 0, len(parts))
	for _, p := range parts {
		rp := recovery.PartFacts{Name: p.Name, Streams: make([]recovery.StreamFacts, 0, len(p.Streams))}
		for _, st := range p.Streams {
			detail := st.Source
			if st.Volume != "" {
				detail += " (" + st.Volume + ")"
			}
			rs := recovery.StreamFacts{Source: "policy", ID: st.PolicyID, Name: st.Policy, Detail: detail, PermKind: "backup-policy", PermID: st.PolicyID,
				LastVerified: st.LastVerified, Copies: []recovery.CopyFacts{}}
			if st.LastVerified != nil {
				rs.Evidence = "restore test"
			}
			for _, cp := range st.Copies {
				rs.Copies = append(rs.Copies, recovery.CopyFacts{Location: cp.RepositoryID, Name: cp.Repository, Kind: cp.Kind, At: cp.At, SameMachine: cp.Kind == "local"})
			}
			// A copy whose repository WeManageIt no longer knows still
			// counts as a copy, at a place of unknown site.
			if len(rs.Copies) == 0 && st.LastCopy != nil {
				rs.Copies = append(rs.Copies, recovery.CopyFacts{Location: "policy:" + st.PolicyID, Name: "Unknown repository", Kind: "unknown", At: *st.LastCopy})
			}
			rp.Streams = append(rp.Streams, rs)
		}
		out = append(out, rp)
	}
	slices.SortStableFunc(out, func(a, b recovery.PartFacts) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return out
}

// wireRecoveryReports connects the quarterly report to Compliance, where
// the edition has it: a report is recorded as a control's evidence for its
// quarter, and the report lists the controls it was recorded for to people
// who may read Compliance.
func wireRecoveryReports(m *recovery.Module, c *compliance.Module, base func(context.Context) string, has func(string) bool) {
	m.Base = base
	if c == nil || !has("compliance") {
		return
	}
	m.RecordEvidence = func(r *http.Request, framework, control, period, evidence, link string) error {
		return c.RecordEvidence(r, recovery.EvidenceSource, framework, control, period, evidence, link)
	}
	m.ReportLinks = func(ctx context.Context, u platform.User, quarter string) []recovery.ReportReference {
		if u.Role != "viewer" && u.Role != "operator" && u.Role != "admin" {
			return nil
		}
		refs, err := c.EvidenceFrom(ctx, quarter, recovery.EvidenceSource)
		if err != nil {
			return nil
		}
		out := []recovery.ReportReference{}
		for _, e := range refs {
			out = append(out, recovery.ReportReference{Kind: "Compliance", Title: e.FrameworkName + " " + e.Control + ": recorded by " + e.Actor,
				Link: "#Compliance"})
		}
		return out
	}
}
