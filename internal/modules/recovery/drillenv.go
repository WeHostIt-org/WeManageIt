package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Drill target kinds (WMI-1483). A server target is a Server set apart for
// drills; a cloud target creates an ephemeral server for each drill through
// Cloud and destroys it after; a Docker target gives each drill its own
// internal Docker network and sandbox container on a chosen host.
const (
	TargetServer = "server"
	TargetCloud  = "cloud"
	TargetDocker = "docker"
)

// TargetKinds are the drill target kinds.
var TargetKinds = []string{TargetServer, TargetCloud, TargetDocker}

// Drill environment states: what a cloud or Docker target made for one
// drill.
const (
	envPreparing = "preparing"
	envReady     = "ready"
	envRemoving  = "removing"
	envRemoved   = "removed"
	envFailed    = "failed"
)

// EphemeralSpec is the server a cloud drill target asks for.
type EphemeralSpec struct {
	Connection, Type, Location, Image, Name, RunID string
}

// EphemeralState is where an ephemeral drill server stands: preparing,
// ready (its agent enrolled as ServerID), removing, gone or failed.
type EphemeralState struct {
	State, ServerID, Message string
	// Monthly is its estimated monthly price in micros of Currency.
	Monthly  int64
	Currency string
}

// EphemeralServers reach Cloud for cloud drill targets. Requests and
// removals go through every rail, Change Calendar check and Approval of
// Cloud's own creates and destroys, as the person the drill runs as.
type EphemeralServers interface {
	Request(ctx context.Context, u platform.User, spec EphemeralSpec) (id string, err error)
	State(ctx context.Context, id string) (EphemeralState, bool)
	Remove(ctx context.Context, u platform.User, id, runID string) (gone bool, err error)
	// Connection names a Cloud connection, and says why it cannot create
	// servers when it cannot.
	Connection(ctx context.Context, id string) (name, problem string, ok bool)
	// Connections lists the connections an administrator may choose.
	Connections(ctx context.Context) []CatalogEntry
	// Price is a server type's monthly price at a location, in micros of
	// the connection's currency, from Cloud's catalog (WMI-1485).
	Price(ctx context.Context, connection, typ, location string) (monthly int64, currency string, ok bool)
	// Find is the server Cloud created on the connection under name, for a
	// drill that did not get to record its server's ID.
	Find(ctx context.Context, connection, name string) (id string, ok bool)
}

// SandboxState is a Docker drill target's sandbox as its host's agent
// sees it.
type SandboxState struct {
	// Isolated says the network is internal and the container runs on it
	// alone; Gone that nothing of the sandbox is left.
	Isolated, Gone bool
	Message        string
}

// SandboxFunc makes (op create), reads (inspect) or removes (remove) a
// drill's sandbox on a Docker host.
type SandboxFunc func(ctx context.Context, serverID, op, runID, image string) (SandboxState, error)

// sandboxImage is agentprotocol.DrillImage.
var sandboxImage = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*){0,4}(?::[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)

var cloudField = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`)

// pendingServer stands in for a cloud drill's Server until its ephemeral
// server enrolls, so the one-drill-per-Server index holds.
func pendingServer(runID string) string { return "pending:" + runID }

// ephemeralName is the ephemeral server's host name for a run.
func ephemeralName(runID string) string {
	return "wmi-drill-" + strings.ReplaceAll(runID, "-", "")[:12]
}

// checkTargetKind validates what a target kind needs, for saving.
func (m *Module) checkTargetKind(ctx context.Context, in *DrillTargetInput) string {
	if in.Kind == "" {
		in.Kind = TargetServer
	}
	if in.PrepareMinutes == 0 {
		in.PrepareMinutes = 30
	}
	switch {
	case in.Kind != TargetServer && in.Kind != TargetCloud && in.Kind != TargetDocker:
		return "Choose what the drill target is: a Server, an ephemeral cloud server or a Docker network on a host"
	case in.PrepareMinutes < 5 || in.PrepareMinutes > 240:
		return "Allow 5 to 240 minutes to prepare a drill's server or sandbox"
	}
	switch in.Kind {
	case TargetCloud:
		in.ServerID, in.SandboxImage = "", ""
		if m.Ephemeral == nil {
			return "Ephemeral cloud servers are not available in this edition"
		}
		for _, f := range []string{in.CloudType, in.CloudLocation, in.CloudImage} {
			if !cloudField.MatchString(f) {
				return "Give the server type, location and image from the connection's catalog"
			}
		}
		if _, problem, ok := m.Ephemeral.Connection(ctx, in.CloudConnection); !ok {
			return "Choose a Cloud connection"
		} else if problem != "" && in.Enabled {
			return problem
		}
		// A paid target needs both cost caps (WMI-1485).
		var ok1, ok2 bool
		in.drillCap, ok1 = parseMicros(in.DrillCostCap)
		in.monthCap, ok2 = parseMicros(in.MonthlyCostCap)
		switch {
		case !ok1 || !ok2 || in.drillCap <= 0 || in.monthCap <= 0:
			return "Give the cost cap per drill and per month, in the connection's currency (for example 5 or 12.50), above zero"
		case in.monthCap < in.drillCap:
			return "The cost cap per month must be at least the cap per drill"
		}
	case TargetDocker:
		in.CloudConnection, in.CloudType, in.CloudLocation, in.CloudImage = "", "", "", ""
		if m.Sandbox == nil {
			return "Docker drill sandboxes are not available in this edition"
		}
		if !sandboxImage.MatchString(in.SandboxImage) {
			return "Give the sandbox image, as it is on the host (for example alpine:3.20); a drill never pulls images"
		}
	default:
		in.CloudConnection, in.CloudType, in.CloudLocation, in.CloudImage, in.SandboxImage = "", "", "", "", ""
	}
	return ""
}

// prepareDrill makes and waits for what a cloud or Docker drill runs on,
// before any step starts. done says the drill may go on; problem stops it.
func (m *Module) prepareDrill(ctx context.Context, t int64, run *runRow) (done bool, problem string) {
	if run.DrillEnvState != envPreparing {
		return true, ""
	}
	tg, err := m.loadDrillTarget(ctx, m.DB, t, run.DrillTarget)
	if err != nil {
		return false, "the drill target is not found"
	}
	if run.StartedAt != nil && m.now().Sub(*run.StartedAt) > time.Duration(tg.PrepareMinutes)*time.Minute {
		return false, fmt.Sprintf("what it runs on was not ready within the %d minutes the drill target allows", tg.PrepareMinutes)
	}
	u := platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}
	switch run.envKind(tg) {
	case TargetCloud:
		if m.Ephemeral == nil {
			return false, "ephemeral cloud servers are not available in this edition"
		}
		if run.DrillEnv == "" {
			// A server asked for before Core stopped, but not recorded, is
			// found by its name rather than asked for twice.
			if id, ok := m.Ephemeral.Find(ctx, run.envConnection(tg), ephemeralName(run.ID)); ok {
				if _, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env=$3,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND drill_env=''`, t, run.ID, id, m.now()); err != nil {
					return false, "its ephemeral cloud server could not be recorded"
				}
				run.DrillEnv = id
				return false, ""
			}
			id, err := m.Ephemeral.Request(ctx, u, EphemeralSpec{Connection: tg.CloudConnection, Type: tg.CloudType, Location: tg.CloudLocation, Image: tg.CloudImage,
				Name: ephemeralName(run.ID), RunID: run.ID})
			if err != nil {
				return false, "its ephemeral cloud server could not be asked for: " + lowerFirst(err.Error())
			}
			if _, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env=$3,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND drill_env=''`, t, run.ID, id, m.now()); err != nil {
				return false, "its ephemeral cloud server could not be recorded"
			}
			run.DrillEnv = id
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", "Asked Cloud for the drill's ephemeral server "+ephemeralName(run.ID)+"; the drill waits until its agent enrolls")
			return false, ""
		}
		if why := m.accrue(ctx, t, run, tg); why != "" {
			return false, why
		}
		st, ok := m.Ephemeral.State(ctx, run.DrillEnv)
		switch {
		case !ok:
			return false, "its ephemeral cloud server is no longer known to Cloud"
		case st.State == "failed" || st.State == "gone" || st.State == "removing":
			msg := "its ephemeral cloud server did not come up"
			if st.Message != "" {
				msg += ": " + lowerFirst(st.Message)
			}
			return false, msg
		case st.State != "ready" || st.ServerID == "":
			return false, ""
		}
		tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_server=$3,drill_env_state='ready',updated_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND drill_env_state='preparing'`, t, run.ID, st.ServerID, m.now())
		if err != nil || tag.RowsAffected() == 0 {
			return false, ""
		}
		run.DrillServer, run.DrillEnvState = st.ServerID, envReady
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", "The drill's ephemeral server is up and its agent enrolled; the drill starts")
		return true, ""
	case TargetDocker:
		if m.Sandbox == nil {
			return false, "Docker drill sandboxes are not available in this edition"
		}
		st, err := m.Sandbox(ctx, run.DrillServer, "create", run.ID, tg.SandboxImage)
		if err != nil {
			return false, "its sandbox could not be made on the host: " + lowerFirst(err.Error())
		}
		if !st.Isolated {
			msg := "its sandbox on the host cannot be shown to be set apart (an internal network with the sandbox alone on it)"
			if st.Message != "" {
				msg += ": " + lowerFirst(st.Message)
			}
			return false, msg
		}
		if _, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env=$3,drill_env_state='ready',updated_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND drill_env_state='preparing'`, t, run.ID, ephemeralName(run.ID), m.now()); err != nil {
			return false, ""
		}
		run.DrillEnv, run.DrillEnvState = ephemeralName(run.ID), envReady
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", "Made the drill's internal Docker network and sandbox "+ephemeralName(run.ID)+" on the host; the drill starts")
		return true, ""
	}
	return true, ""
}

// envProblem checks, during a cloud or Docker drill, that what it runs on
// is still the drill's own and set apart.
func (m *Module) envProblem(ctx context.Context, run runRow, tg drillTargetRow) string {
	switch run.envKind(tg) {
	case TargetCloud:
		if m.Ephemeral == nil {
			return "ephemeral cloud servers are not available in this edition"
		}
		st, ok := m.Ephemeral.State(ctx, run.DrillEnv)
		if !ok || st.State != "ready" || st.ServerID != run.DrillServer {
			return "its ephemeral cloud server is no longer up as the Server the drill started on"
		}
		if m.BackupSource != nil && m.BackupSource(ctx, run.DrillServer) {
			return "its ephemeral cloud server became the source of a backup policy"
		}
	case TargetDocker:
		if m.Sandbox == nil {
			return "Docker drill sandboxes are not available in this edition"
		}
		st, err := m.Sandbox(ctx, run.DrillServer, "inspect", run.ID, "")
		if err != nil || !st.Isolated {
			return "its sandbox on the host can no longer be shown to be set apart"
		}
	}
	return ""
}

// envKind is what the drill made for itself, as recorded when it started
// (the target may have been changed since); envConnection its Cloud
// connection. Runs from before they were recorded fall back on the target.
func (r runRow) envKind(tg drillTargetRow) string {
	if r.DrillEnvKind != "" {
		return r.DrillEnvKind
	}
	return tg.Kind
}

func (r runRow) envConnection(tg drillTargetRow) string {
	if r.DrillEnvConn != "" {
		return r.DrillEnvConn
	}
	return tg.CloudConnection
}

// removeEnv removes what a cloud or Docker drill ran on. done is false
// while the removal is under way.
func (m *Module) removeEnv(ctx context.Context, t int64, run runRow, tg drillTargetRow) (leftover string, done bool) {
	if run.DrillEnvState == "" || run.DrillEnvState == envRemoved {
		return "", true
	}
	kind := run.envKind(tg)
	u := platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}
	set := func(state string) {
		_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env_state=$3 WHERE tenant_id=$1 AND id::text=$2`, t, run.ID, state)
	}
	switch kind {
	case TargetCloud:
		if run.DrillEnv == "" && m.Ephemeral != nil {
			// Asked for but not recorded: find it by its name.
			if id, ok := m.Ephemeral.Find(ctx, run.envConnection(tg), ephemeralName(run.ID)); ok {
				_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env=$3 WHERE tenant_id=$1 AND id::text=$2 AND drill_env=''`, t, run.ID, id)
				run.DrillEnv = id
			}
		}
		if run.DrillEnv == "" {
			set(envRemoved)
			return "", true
		}
		if m.Ephemeral == nil {
			return "The drill's ephemeral cloud server could not be removed: Cloud is not available; remove it in the provider's console", true
		}
		// Its cost keeps counting until it is gone.
		_ = m.accrue(ctx, t, &run, tg)
		gone, err := m.Ephemeral.Remove(ctx, u, run.DrillEnv, run.ID)
		if gone {
			set(envRemoved)
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", "The drill's ephemeral cloud server is gone")
			return "", true
		}
		if err != nil {
			return "The drill's ephemeral cloud server could not be removed: " + err.Error() + "; remove it in Cloud", false
		}
		if run.DrillEnvState != envRemoving {
			set(envRemoving)
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", "Asked Cloud to destroy the drill's ephemeral server, with Cloud's own checks and Approval")
		}
		return "The drill's ephemeral cloud server is not destroyed yet (its destroy may wait for an Approval); check Cloud", false
	case TargetDocker:
		if m.Sandbox == nil {
			return "The drill's sandbox could not be removed: Docker sandboxes are not available; remove the " + ephemeralName(run.ID) + " network and container on the host", true
		}
		st, err := m.Sandbox(ctx, run.DrillServer, "remove", run.ID, "")
		if err == nil && st.Gone {
			set(envRemoved)
			return "", true
		}
		msg := "The drill's sandbox " + ephemeralName(run.ID) + " on the host was not removed"
		if err != nil {
			msg += ": " + err.Error()
		} else if st.Message != "" {
			msg += ": " + st.Message
		}
		return msg, false
	}
	return "", true
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// envAlertKey is the alert of a drill's server or sandbox left behind.
func envAlertKey(runID string) string { return alerts.RecoveryDrillFailed + ":env:" + runID }

// envLeftover raises, and records on the drill, that its server or
// sandbox is still there after the hour, naming it and what it cost.
func (m *Module) envLeftover(ctx context.Context, t int64, run runRow, why string) {
	name := ephemeralName(run.ID)
	msg := "The drill's " + name + " is still there an hour after the drill ended; Recovery keeps removing it"
	if run.DrillEnv != "" && run.envKind(drillTargetRow{}) == TargetCloud {
		msg = "The drill's ephemeral cloud server " + name + " (Cloud server " + run.DrillEnv + ") is still there an hour after the drill ended; Recovery keeps asking Cloud to destroy it"
	}
	if run.DrillCost > 0 {
		msg += "; it cost " + money(run.DrillCost, run.DrillCurrency) + " so far"
	}
	if why != "" {
		msg += ". " + why
	}
	raw, _ := json.Marshal([]string{msg})
	tag, _ := m.DB.Exec(ctx, `UPDATE recovery_runs SET leftovers=$3 WHERE tenant_id=$1 AND id::text=$2 AND leftovers IS DISTINCT FROM $3::jsonb`, t, run.ID, raw)
	if m.Raise != nil {
		_ = m.Raise(ctx, alerts.Event{Key: envAlertKey(run.ID), Type: alerts.RecoveryDrillFailed, Level: "critical", Title: "A recovery drill's server is still there: " + name,
			Message: msg, Details: map[string]string{"link": "#Recovery%20runs?run=" + run.ID, "server": name, "cost": money(run.DrillCost, run.DrillCurrency)}})
	}
	if tag.RowsAffected() > 0 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.env", "", msg)
		m.notify(ctx, t, Notice{Type: "recovery.drill.leftovers", Title: "A recovery drill's server is still there", Body: msg, RunID: run.ID})
	}
}
