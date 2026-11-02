package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/observability"
	"wemanageit/internal/modules/teleport"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// newTeleport wires the optional Teleport integration: Teleport
// Terminals, access requests as Approvals, nodes matched to Servers by the
// inventory's host names and addresses, and Teleport's audit log in Audit
// and Observe. It does nothing until a cluster is connected.
func newTeleport(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, mux *http.ServeMux, approvalModule *approvals.Module, terminalModule *terminals.Module,
	obs *observability.Module, alertModule *alerts.Module, stepUp func(w http.ResponseWriter, r *http.Request) bool) (*teleport.Module, error) {
	m, err := teleport.New(ctx, db, vault)
	if err != nil {
		return nil, err
	}
	m.StepUp = stepUp
	m.Servers = func(ctx context.Context) ([]teleport.ServerFacts, error) { return teleportServers(ctx, db) }
	m.Write = func(ctx context.Context, source, environment string, logs []teleport.Log) error {
		var b ingest.Batch
		for _, l := range logs {
			b.Logs = append(b.Logs, model.LogLine{T: l.T.UnixNano(), Labels: model.FromMap(l.Labels), Severity: strings.ToLower(l.Severity), Body: l.Body})
		}
		return obs.WriteOn(ctx, source, environment, b)
	}
	m.Raise = func(ctx context.Context, key, level, title, message string) error {
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.InstanceHealth, Level: level, Title: title, Message: message, ResourceKind: "teleport", ResourceName: "Teleport"})
	}
	m.Resolve = alertModule.Resolve
	m.RegisterApprovals(approvalModule)
	m.Register(mux)
	terminalModule.Teleport = m
	return m, nil
}

// teleportServers lists Docker-engine Servers with the host names and
// addresses the inventory knows for them.
func teleportServers(ctx context.Context, db *pgxpool.Pool) ([]teleport.ServerFacts, error) {
	rows, err := db.Query(ctx, `SELECT e.id::text,e.name,
 COALESCE(array_agg(DISTINCT i.value) FILTER (WHERE i.scheme IN ('hostname','fqdn')),'{}'),
 COALESCE(array_agg(DISTINCT i.value) FILTER (WHERE i.scheme='ip'),'{}')
 FROM environments e LEFT JOIN inventory_assets a ON a.key='server:'||e.id::text LEFT JOIN inventory_identifiers i ON i.asset_id=a.id
 WHERE e.kind='docker' GROUP BY e.id,e.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []teleport.ServerFacts
	for rows.Next() {
		var s teleport.ServerFacts
		if err := rows.Scan(&s.ID, &s.Name, &s.Hostnames, &s.Addresses); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
