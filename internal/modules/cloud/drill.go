package cloud

import (
	"context"
	"errors"
	"strings"

	"wemanageit/internal/platform"
)

// DrillServerSpec is the ephemeral server a recovery drill target asks
// for (Recovery's cloud drill targets, WMI-1483).
type DrillServerSpec struct {
	Connection, Type, Location, Image, Name string
	// RunID is the drill's run, for the audit trail.
	RunID string
}

// DrillServer is where an ephemeral drill server stands.
type DrillServer struct {
	// State is preparing (asked for, being created or booting), ready
	// (its agent enrolled as a Server), failed, removing or gone.
	State string
	// ServerID is the Server its agent enrolled as, once ready.
	ServerID string
	Message  string
	// Monthly is the estimated monthly price in micros of Currency, from
	// the catalog when it was asked for.
	Monthly  int64
	Currency string
	// Operation is the newest change of the server, and its state.
	Operation, OperationState string
}

// RequestDrillServer asks for an ephemeral server for a recovery drill, as
// the person the drill runs as. It goes through every rail of the
// connection (sizes, server count, monthly cost), the Change Calendar and
// the create Approval, as a create from the API does; the person needs
// both the Create and the Destroy Cloud Servers rights, so the drill can
// remove it again. The drill asked for the recent sign-in when it started.
func (m *Module) RequestDrillServer(ctx context.Context, u platform.User, spec DrillServerSpec) (string, error) {
	if !m.may(ctx, u, ProvisionRight) || !m.may(ctx, u, DestroyRight) {
		return "", errors.New("A drill on an ephemeral cloud server needs the Create Cloud Servers and Destroy Cloud Servers rights, so it can remove the server again")
	}
	in := CreateInput{Connection: spec.Connection, Name: spec.Name, Type: spec.Type, Location: spec.Location, Image: spec.Image}
	o, code, msg := m.requestCreate(ctx, u, in, func() bool { return true }, func(serverID string, details map[string]any) platform.AuditEntry {
		details["recoveryDrill"] = spec.RunID
		return platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "cloud.server.create", Resource: serverID, Outcome: "success", Category: "change", Details: details}
	})
	if code != 0 {
		if msg == "" {
			msg = "Could not ask for the server"
		}
		return "", errors.New(msg)
	}
	return o.ServerID, nil
}

// DrillServerState reads an ephemeral drill server.
func (m *Module) DrillServerState(ctx context.Context, id string) (DrillServer, bool) {
	var d DrillServer
	var state string
	err := m.DB.QueryRow(ctx, `SELECT s.state,COALESCE(s.environment_id::text,''),s.message,s.monthly,p.currency,
 COALESCE((SELECT o.id::text||' '||o.state FROM cloud_operations o WHERE o.server_id=s.id ORDER BY o.created_at DESC LIMIT 1),'')
 FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id WHERE s.id::text=$1`, id).Scan(&state, &d.ServerID, &d.Message, &d.Monthly, &d.Currency, &d.Operation)
	if err != nil {
		return d, false
	}
	if op, st, ok := cut(d.Operation); ok {
		d.Operation, d.OperationState = op, st
	}
	switch state {
	case "requested", "creating", "booting":
		d.State = "preparing"
	case "enrolled":
		d.State = "ready"
		if d.ServerID == "" {
			// Enrolled but not linked to its Server yet.
			d.State = "preparing"
		}
	case "destroying":
		d.State = "removing"
	case "gone":
		d.State = "gone"
	default:
		d.State = "failed"
		if d.Message == "" {
			d.Message = "The server is " + state
		}
	}
	return d, true
}

// drillServerName is the name Recovery gives a run's ephemeral server
// (recovery.ephemeralName).
func drillServerName(runID string) string {
	id := strings.ReplaceAll(runID, "-", "")
	if len(id) < 12 {
		return ""
	}
	return "wmi-drill-" + id[:12]
}

func cut(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// RemoveDrillServer asks to destroy an ephemeral drill server, as the
// person the drill ran as. WeManageIt must have made it and the destroy
// Approval applies; the drill's own server is exempt from the hourly cap,
// the Change Calendar and a pause (requestDestroy's teardown). A server
// that never came up is cancelled instead. It answers whether the server is
// gone or its removal is under way.
func (m *Module) RemoveDrillServer(ctx context.Context, u platform.User, id, runID string) (bool, error) {
	sv, err := m.server(ctx, id)
	if err != nil {
		return false, errors.New("The drill's cloud server is no longer known to Cloud")
	}
	switch sv.State {
	case "gone", "failed":
		return true, nil
	case "destroying":
		return false, nil
	case "requested":
		// Not created yet: withdraw the create, which sends nothing.
		tag, err := m.DB.Exec(ctx, `UPDATE cloud_operations SET state='cancelled',answered_by=$2,finished_at=$3,message='Cancelled: the recovery drill ended' WHERE server_id::text=$1 AND kind='create' AND state IN ('approval','queued')`,
			id, u.Username, m.now().UTC())
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() > 0 {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state='failed',message='Cancelled: the recovery drill ended' WHERE id::text=$1 AND state='requested'`, id)
			if m.CloseApproval != nil {
				// The create's Approval names its operation.
				var op string
				if m.DB.QueryRow(ctx, `SELECT id::text FROM cloud_operations WHERE server_id::text=$1 AND kind='create' ORDER BY created_at DESC LIMIT 1`, id).Scan(&op) == nil {
					m.CloseApproval(ctx, ApprovalKind, op)
				}
			}
			return true, nil
		}
		return false, nil
	case "creating":
		return false, nil
	}
	var waiting bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_operations WHERE server_id::text=$1 AND kind='destroy' AND state IN ('approval','queued','sending','sent'))`, id).Scan(&waiting)
	if waiting {
		return false, nil
	}
	// The drill's own server (named for its run) is torn down with the
	// automatic exemption; any other server keeps every check.
	teardown := runID != "" && sv.Name == drillServerName(runID)
	_, code, msg := m.requestDestroy(ctx, u, sv, sv.Name, teardown, func() bool { return true }, func(details map[string]any) platform.AuditEntry {
		details["recoveryDrill"] = runID
		return platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "cloud.server.destroy", Resource: sv.ID, Outcome: "success", Category: "change", Details: details}
	})
	if code != 0 {
		return false, errors.New(msg)
	}
	return false, nil
}

// DrillConnection names a Cloud connection for a cloud drill target and
// says why drills cannot use it: it must allow both creating servers and
// destroying them, so a drill can remove its server again.
func (m *Module) DrillConnection(ctx context.Context, id string) (name, problem string, ok bool) {
	c, err := m.connection(ctx, id)
	if err != nil {
		return "", "", false
	}
	switch {
	case !c.Actions:
		problem = "The Cloud connection " + c.Name + " does not allow changes, so drills cannot create servers there"
	case !c.Destroy:
		problem = "The Cloud connection " + c.Name + " does not allow destroying servers, so a drill could not remove its server again"
	}
	return c.Name, problem, true
}

// DrillConnections lists the Cloud connections, for choosing one.
func (m *Module) DrillConnections(ctx context.Context) (ids, names []string) {
	list, err := m.connections(ctx)
	if err != nil {
		return nil, nil
	}
	for _, c := range list {
		ids, names = append(ids, c.ID), append(names, c.Name)
	}
	return ids, names
}

// DrillPrice is a server type's monthly price at a location on a
// connection, in micros of its currency, from the stored catalog: what a
// recovery drill's cost cap is checked against before it starts.
func (m *Module) DrillPrice(ctx context.Context, connection, typ, location string) (int64, string, bool) {
	c, err := m.connection(ctx, connection)
	if err != nil {
		return 0, "", false
	}
	monthly, _, _, known := m.priceOf(ctx, m.DB, c.ID, typ, location)
	return monthly, c.Currency, known
}

// FindDrillServer finds the server Cloud created for a recovery drill by
// its name, on the connection, when Recovery did not get to record its ID
// (Core stopped between the create and the record).
func (m *Module) FindDrillServer(ctx context.Context, connection, name string) (string, bool) {
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM cloud_servers WHERE provider_id::text=$1 AND name=$2 AND origin='created' ORDER BY created_at DESC LIMIT 1`, connection, name).Scan(&id)
	return id, err == nil
}
