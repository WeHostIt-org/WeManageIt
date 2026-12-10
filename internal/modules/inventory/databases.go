package inventory

import (
	"context"
	"fmt"
)

// collectDatabases projects the Databases page's instances: each is a
// database asset that runs on its container (or, added by address
// through an agent, on that server) and belongs to its stack. Core's own
// instances are for administrators only.
func (m *Module) collectDatabases(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	var exists bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('database_instances') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return b, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,engine,source,environment_id,container,stack_id,host,port,through_agent,version,role,password<>'' OR (engine<>'postgres' AND username<>''),gone
 FROM database_instances ORDER BY name`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, engine, source, env, container, stack, host, version, role string
		var port int
		var agent, login, gone bool
		if err := rows.Scan(&id, &name, &engine, &source, &env, &container, &stack, &host, &port, &agent, &version, &role, &login, &gone); err != nil {
			return b, err
		}
		if gone {
			continue
		}
		status := "found"
		switch {
		case source == "core":
			status = "core"
		case login:
			status = "monitored"
		}
		key := "database:" + id
		a := Asset{Key: key, Kind: "database", Name: name, Ref: id, PermKind: "database", PermID: id,
			Facts: map[string]any{"engine": engine, "source": source, "status": status, "address": fmt.Sprintf("%s:%d", host, port)}}
		if source == "core" {
			a.PermKind = "core-database"
		}
		if version != "" {
			a.Facts["version"] = version
		}
		if role != "" {
			a.Facts["role"] = role
		}
		if env != "" {
			a.Scope = env
		}
		b.Assets = append(b.Assets, a)
		switch {
		case container != "" && env != "":
			b.Edges = append(b.Edges, Edge{From: key, To: "container:" + env + "/" + container, Type: RunsOn, Rule: "database.container"})
		case agent && env != "":
			b.Edges = append(b.Edges, Edge{From: key, To: "server:" + env, Type: RunsOn, Rule: "database.agent"})
		}
		if stack != "" {
			b.Edges = append(b.Edges, Edge{From: key, To: "stack:" + stack, Type: PartOf, Rule: "database.stack"})
		}
	}
	return b, rows.Err()
}
