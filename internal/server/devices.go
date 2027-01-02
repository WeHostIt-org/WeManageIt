package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/devices"
	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/modules/remote"
	"wemanageit/internal/platform"
)

// deviceSources wires device management (docs/DEVICES.md) to the modules
// that do the work: agents, package updates, Actions, Compliance, Remote
// Access and Approvals.
type deviceSources struct {
	db         *pgxpool.Pool
	auth       *auth.Module
	agents     *agents.Module
	hosts      *hosts.Module
	actions    *actions.Module
	compliance *compliance.Module
	remote     *remote.Module
	approvals  *approvals.Module
	has        func(string) bool
}

func (s deviceSources) wire(m *devices.Module) {
	m.StepUp = s.auth.Recent
	m.Online, m.Asleep, m.Wake = s.agents.Online, s.agents.Asleep, s.agents.Wake
	m.Ask = func(ctx context.Context, device, command string, args, out any) error {
		res, err := s.agents.Device(ctx, device, command, args)
		if err != nil {
			return err
		}
		if res.State != agentprotocol.DeviceOK {
			return &devices.Refused{State: res.State, Code: res.Code, Message: res.Message}
		}
		if out != nil && json.Unmarshal(res.Data, out) != nil {
			return errors.New("The agent answered in a form Core does not read")
		}
		return nil
	}
	m.Install = func(ctx context.Context, actor platform.User, in devices.InstallAsk) (devices.InstallCommand, error) {
		// The module has already held somebody who is not an administrator
		// to a workstation of their own that offers nothing but updates and
		// assistance. The key only enrols: an administrator approves the
		// device before it receives work.
		actor.Role = "admin"
		method := "systemd"
		if in.Windows {
			method = agentprotocol.InstallWindows
		}
		out, err := s.agents.InstallFor(ctx, actor, agents.InstallRequest{Name: in.Name, Method: method, Hours: in.Hours, HostManagement: true, HostScripts: in.Scripts, Terminal: in.Terminal,
			Core: in.Core, Tags: in.Tags, OSUpdates: in.Updates, Profile: in.Profile, Shares: in.Shares, RemoteAssistance: in.Assist})
		return devices.InstallCommand(out), err
	}
	s.agents.OnEnroll = m.Enrolled
	m.Personal = func(ctx context.Context, device string) error {
		return errors.Join(s.agents.BecamePersonal(ctx, device), s.hosts.DropServer(ctx, device), s.actions.DropServer(ctx, device))
	}
	m.May = func(ctx context.Context, u platform.User, device string) bool {
		return s.auth.Permits(ctx, u.ID, "server:"+device+":execute:terminal")
	}
	if s.has("fleets") {
		m.Groups = s.groups
	}
	if s.has("compliance") {
		m.Drift = func(ctx context.Context) (map[string]devices.Drift, error) {
			list, err := s.compliance.HostDrifts(ctx)
			out := make(map[string]devices.Drift, len(list))
			for id, d := range list {
				out[id] = devices.Drift{Open: d.Open, At: d.At}
			}
			return out, err
		}
	}
	if s.has("actions") {
		m.Script = func(ctx context.Context, id string) (devices.Script, error) {
			name, version, runs, err := s.actions.DeviceScript(ctx, id)
			out := devices.Script{ID: id, Name: name, Version: version, Runs: make(map[string]devices.ScriptRun, len(runs))}
			for server, r := range runs {
				out.Runs[server] = devices.ScriptRun(r)
			}
			return out, err
		}
		m.RunScript = s.actions.RunOnDevices
	}
	if s.has("hosts") {
		m.Patch = func(ctx context.Context, u platform.User, device string, in devices.PatchAsk) (devices.PatchStarted, error) {
			// Whether a window applies was decided for the whole run.
			out, err := s.hosts.PatchDevice(ctx, u, device, hosts.DevicePatch{SecurityOnly: in.SecurityOnly, Reboot: in.Restart, ProcedureID: in.ProcedureID, Reason: in.Reason, Windowed: true})
			var later *hosts.ErrLater
			if errors.As(err, &later) {
				err = &devices.Later{Reason: later.Reason}
			}
			return devices.PatchStarted{Run: out.Run, UpToDate: out.UpToDate, Packages: out.Packages}, err
		}
		m.PatchState = s.hosts.PatchState
	}
	if s.has("remote") {
		m.Records = s.remote.AssistRecords
		m.Gateway = s.remote.GatewayProblem
		m.Close = func(_ context.Context, session, reason string) { s.remote.CloseAssist(session, reason) }
		s.remote.Tunnel = s.agents.AssistTunnel
		s.remote.Assist = func(ctx context.Context, u platform.User, id string) (remote.Assistance, bool, error) {
			v, err := m.View(ctx, u, id)
			if devices.Missing(err) {
				return remote.Assistance{}, false, nil
			}
			return remote.Assistance(v), err == nil, err
		}
	}
	if s.has("approvals") {
		m.OpenApproval = s.approvals.Open
	}
	s.approvals.RegisterKind(devices.ApprovalKind, approvals.Kind{StepUp: true, Resolved: m.ApprovalResolved})
}

// personalDevice reports whether a server is a personal device. It reads the
// table itself, so the protection does not depend on the Devices module
// being part of the edition.
func personalDevice(db *pgxpool.Pool) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, id string) (yes bool, err error) {
		err = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE environment_id::text=$1 AND ownership='personal')`, id).Scan(&yes)
		return yes, err
	}
}

// groups lists the Edge Groups of Servers with who is in them now.
func (s deviceSources) groups(ctx context.Context) ([]devices.Group, error) {
	rows, err := s.db.Query(ctx, `SELECT g.id::text,g.name,COALESCE(string_agg(a.id::text,',' ORDER BY a.id),'') FROM fleet_groups g LEFT JOIN `+fleets.MemberRows+` gm ON gm.group_id=g.id
 LEFT JOIN agents a ON a.id=gm.environment_id AND NOT a.revoked GROUP BY g.id,g.name ORDER BY lower(g.name),g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []devices.Group{}
	for rows.Next() {
		var g devices.Group
		var members string
		if err := rows.Scan(&g.ID, &g.Name, &members); err != nil {
			return nil, err
		}
		if members != "" {
			g.Devices = strings.Split(members, ",")
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
