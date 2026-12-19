package tenancy

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Archived tenants' work (stage 8, docs/TENANTS.md "Archive"). Archiving a
// tenant stops its workloads and its Flows and keeps its data:
//   - Flows: the flows module refuses to queue or start a run of a Flow
//     whose tenant is archived (flows/tenant.go), whatever triggers it, so
//     its Schedules, webhooks and listeners start nothing. The Flows, their
//     history and settings stay.
//   - Containers: every running container of an archived tenant, on every
//     server ever offered to tenants (tenant_nodes keeps a row for each, so
//     a server taken back after the tenant's work started is covered), is
//     stopped, asked of its agent as the platform. Containers, volumes,
//     networks, images and Stacks stay. Stopping runs right after the
//     archive and again with every usage round (RunUsage), which also stops
//     containers a restart policy or a server's reboot brought back, and
//     reaches servers that were offline or under a Change Calendar freeze
//     when the tenant was archived.

// archiveStopTimeout bounds one round of stopping archived work.
const archiveStopTimeout = 2 * time.Minute

// maxArchiveServers bounds the servers one round visits.
const maxArchiveServers = 2000

// ArchiveRound is what one round of stopping archived tenants' work did.
type ArchiveRound struct {
	// Stopped counts containers stopped, per archived tenant.
	Stopped map[tenant.ID]int
	// Pending are servers that could not be reached or are frozen; the next
	// round tries them again.
	Pending []string
}

// StopArchivedWork stops the running containers of archived tenants (only
// the one tenant when only is not zero) on every server ever offered to
// tenants. Every container stopped is recorded in the platform's trail
// and the tenant's own Activity.
func (m *Module) StopArchivedWork(ctx context.Context, only tenant.ID) (ArchiveRound, error) {
	out := ArchiveRound{Stopped: map[tenant.ID]int{}}
	if m.NodeContainers == nil || m.StopContainer == nil {
		return out, nil
	}
	ctx = tenant.AsPlatform(ctx)
	ctx, cancel := context.WithTimeout(ctx, archiveStopTimeout)
	defer cancel()
	archived := map[int64]bool{}
	rows, err := m.DB.Query(ctx, `SELECT id FROM tenants WHERE id<>1 AND status='archived' AND ($1=0 OR id=$1)`, int64(only))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		archived[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(archived) == 0 {
		return out, err
	}
	var servers []string
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text FROM tenant_nodes ORDER BY environment_id LIMIT $1`, maxArchiveServers)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return out, err
		}
		servers = append(servers, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, server := range servers {
		if ctx.Err() != nil {
			out.Pending = append(out.Pending, server)
			continue
		}
		list, err := m.NodeContainers(ctx, server)
		if err != nil {
			out.Pending = append(out.Pending, server)
			continue
		}
		pending := false
		for _, c := range list {
			owner := workload.OwnerOf(c.Labels[workload.Label], c.Name)
			if !archived[owner] || (c.State != "running" && c.State != "restarting" && c.State != "paused") {
				continue
			}
			name := strings.TrimPrefix(c.Name, "/")
			// The Change Calendar holds this as any change on the server.
			if m.changeAllowed(ctx, "container.stop", server, name) != nil {
				pending = true
				continue
			}
			err := m.StopContainer(ctx, server, c.ID)
			short := strings.TrimPrefix(name, workload.Prefix(owner))
			details := map[string]any{"server": server, "name": short, "tenant": strconv.FormatInt(owner, 10)}
			e := platform.AuditEntry{Actor: "system", Action: "tenancy.tenant.archive.stop", Resource: "server/" + server + "/container/" + short,
				Outcome: "success", Category: "change", Details: details}
			if err != nil {
				pending = true
				e.Outcome = "failure"
				details["error"] = err.Error()
			} else {
				out.Stopped[tenant.ID(owner)]++
			}
			if aerr := both(ctx, m.DB, tenant.ID(owner), e); aerr != nil {
				slog.WarnContext(ctx, "Tenancy: could not record stopping an archived tenant's container", "error", aerr)
			}
		}
		if pending {
			out.Pending = append(out.Pending, server)
		}
	}
	return out, nil
}

// stopArchivedSoon stops tenant t's work right after it was archived,
// apart from the request, which has already answered.
func (m *Module) stopArchivedSoon(ctx context.Context, t tenant.ID) {
	if m.NodeContainers == nil || m.StopContainer == nil {
		return
	}
	go func() {
		round, err := m.StopArchivedWork(context.WithoutCancel(ctx), t)
		if err != nil {
			slog.WarnContext(ctx, "Tenancy: could not stop an archived tenant's work; the next usage round tries again", "tenant", int64(t), "error", err)
			return
		}
		if len(round.Pending) > 0 {
			slog.InfoContext(ctx, "Tenancy: some of an archived tenant's servers could not be reached or are frozen; the next usage round tries again", "tenant", int64(t), "servers", len(round.Pending))
		}
	}()
}
