package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// A server may have a Flow that finishes it and that is told before it
// leaves: it adds the DNS record and the Pangolin route, runs a playbook,
// adds the node to a game panel, puts it into maintenance or removes it.
// Cloud knows none of those systems: it runs one Flow with what happened
// (event) and the server, and waits for the run to succeed.
//
//   - ready: the agent enrolled; the server is set up.
//   - drain, undrain: a pool sets the server aside, or takes it back.
//   - leave: the server is about to be destroyed. Nothing is destroyed
//     until the run succeeds, and a run that fails ends the destroy.

// FlowHooks run Flows; the zero value has none.
type FlowHooks struct {
	// May says whether a person may run a Flow, with its name.
	May func(ctx context.Context, userID, flow string) (string, error)
	// Start queues a run as a person and answers its ID.
	Start func(ctx context.Context, userID, flow string, input map[string]any) (string, error)
	// State reads a run: running, done or failed, with why.
	State func(ctx context.Context, run string) (state, message string)
}

// Lifecycle events, and how long each run may take.
const (
	eventReady   = "ready"
	eventDrain   = "drain"
	eventUndrain = "undrain"
	eventLeave   = "leave"
	// flowLimit leaves room for a Flow whose changes each wait up to a day
	// for an Approval.
	flowLimit = 48 * time.Hour
	// snapshotLimit is how long a destroy waits for the last snapshot.
	snapshotLimit = 2 * time.Hour
)

// flowInput is what a run gets.
func flowInput(event string, s Server) map[string]any {
	tags := map[string]any{}
	for k, v := range s.Tags {
		if !strings.HasPrefix(k, "wmi-") {
			tags[k] = v
		}
	}
	return map[string]any{"event": event, "server": map[string]any{
		"id": s.ID, "name": s.Name, "serverId": s.EnvironmentID, "ipv4": s.IPv4, "ipv6": strings.SplitN(s.IPv6, "/", 2)[0], "provider": s.Provider, "connection": s.Connection,
		"type": s.Type, "location": s.Location, "vcpus": s.VCPUs, "memoryMb": s.MemoryMB, "diskGb": s.DiskGB, "role": s.Role, "customer": s.Customer, "game": s.Game,
		"pool": s.PoolName, "poolId": s.PoolID, "tags": tags}}
}

// startFlow queues a server's run for an event, once: the record is
// claimed first, so two Cores or two rounds never start it twice.
func (m *Module) startFlow(ctx context.Context, s Server, event string) error {
	if m.Flows.Start == nil {
		return errors.New("Flows are not available in this edition")
	}
	now := m.now().UTC()
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_servers SET setup='running',setup_event=$2,setup_run='',setup_message='',setup_at=$3 WHERE id::text=$1 AND setup<>'running'`, s.ID, event, now)
	if err != nil {
		return errors.New("Could not record the Flow's run")
	}
	if tag.RowsAffected() == 0 {
		return errors.New("The server's Flow is still running")
	}
	run, err := m.Flows.Start(ctx, s.flowBy, s.FlowID, flowInput(event, s))
	if err != nil {
		m.endFlow(ctx, s, event, "failed", "Its Flow could not start: "+clip(err.Error(), 200))
		return nil
	}
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET setup_run=$2 WHERE id::text=$1`, s.ID, run)
	_ = live.Publish(ctx, m.DB, "/cloud")
	return nil
}

func (m *Module) endFlow(ctx context.Context, s Server, event, state, message string) {
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET setup=$2,setup_message=$3 WHERE id::text=$1 AND setup='running'`, s.ID, state, clip(message, 300))
	_ = live.Publish(ctx, m.DB, "/cloud")
	key := "cloud-flow:" + s.ID
	if state == "failed" {
		what := map[string]string{eventReady: "was not finished", eventDrain: "was not drained", eventUndrain: "was not taken back", eventLeave: "was not destroyed"}[event]
		m.alert(ctx, key, "warning", "Cloud server "+s.Name+" "+what, clip(message, 300))
	} else if m.Resolve != nil {
		_ = m.Resolve(ctx, key, "Its Flow finished")
	}
}

// lifecycleFlows starts the runs that are due and follows those under way.
func (m *Module) lifecycleFlows(ctx context.Context) {
	// Due: a new server; one a pool set aside that was not told yet; one
	// taken back, or whose destroy ended, after it was told to go.
	rows, err := m.DB.Query(ctx, `SELECT id::text,CASE WHEN setup IN ('waiting','running') THEN '' WHEN drain_at IS NOT NULL THEN 'drain' ELSE 'undrain' END FROM cloud_servers s
 WHERE flow_id<>'' AND (setup='running' OR state='enrolled' AND environment_id IS NOT NULL AND (setup='waiting'
 OR drain_at IS NOT NULL AND setup='done' AND setup_event IN ('ready','undrain')
 OR drain_at IS NULL AND setup IN ('done','failed') AND setup_event IN ('drain','leave') AND NOT EXISTS(SELECT 1 FROM cloud_operations o WHERE o.server_id=s.id AND o.kind='destroy' AND o.state IN ('approval','queued','sending','sent')))) ORDER BY id LIMIT 100`)
	if err != nil {
		return
	}
	type due struct{ id, event string }
	var todo []due
	for rows.Next() {
		var x due
		if rows.Scan(&x.id, &x.event) == nil {
			todo = append(todo, x)
		}
	}
	rows.Close()
	st, _, err := m.settings(ctx)
	if err != nil {
		return
	}
	for _, x := range todo {
		s, err := m.server(ctx, x.id)
		if err != nil {
			continue
		}
		if s.Setup != "running" {
			if !st.Paused {
				_ = m.startFlow(ctx, s, firstNonEmpty(x.event, s.SetupEvent, eventReady))
			}
			continue
		}
		m.followFlow(ctx, s)
	}
}

func (m *Module) followFlow(ctx context.Context, s Server) {
	var at *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT setup_at FROM cloud_servers WHERE id::text=$1`, s.ID).Scan(&at)
	late := at != nil && m.now().Sub(*at) > flowLimit
	if s.SetupRun == "" {
		// Core stopped between claiming the run and learning its ID: whether
		// it started is not known, so it is not started again.
		if at != nil && m.now().Sub(*at) > 5*time.Minute {
			m.endFlow(ctx, s, s.SetupEvent, "failed", "Core stopped while its Flow started; look at the Flow's runs, then run it again")
		}
		return
	}
	state, message := "failed", "Flows are not available in this edition"
	if m.Flows.State != nil {
		state, message = m.Flows.State(ctx, s.SetupRun)
	}
	switch {
	case state == "done":
		m.endFlow(ctx, s, s.SetupEvent, "done", "")
	case state == "failed":
		m.endFlow(ctx, s, s.SetupEvent, "failed", "Its Flow failed: "+firstNonEmpty(message, "see the run"))
	case late:
		m.endFlow(ctx, s, s.SetupEvent, "failed", fmt.Sprintf("Its Flow did not finish in %s", flowLimit))
	}
}

// beforeDestroy does what comes before a destroy is sent, and says whether
// that is finished. The destroy waits in the queue meanwhile; when a step
// fails, it ends and nothing is destroyed.
func (m *Module) beforeDestroy(ctx context.Context, p Provider, o opRow) bool {
	if o.request == nil {
		o.request = map[string]string{}
	}
	sv, err := m.server(ctx, o.server)
	if err != nil || o.request["priorState"] != "" {
		// Gone, or already past this: the destroy itself judges it.
		return true
	}
	leave := sv.FlowID != "" && sv.EnvironmentID != "" && o.request["leave"] != "done"
	snapshot := o.request["finalSnapshot"] != "" && o.request["finalSnapshot"] != "done"
	if !leave && !snapshot {
		return true
	}
	// Judged first as the destroy will be, so nothing leaves a panel for a
	// destroy that would be refused.
	if why := m.mayDestroy(ctx, o, sv); why != "" {
		m.stopDestroy(ctx, o, sv, why)
		return false
	}
	stop := func(why string) bool {
		m.finish(ctx, o, "failed", "", clip(why, 250)+"; nothing was destroyed", "")
		m.alert(ctx, "cloud-operation:"+o.id, "warning", "Cloud server "+sv.Name+" was not destroyed", clip(why, 300))
		return false
	}
	wait := func(message string, note map[string]string) bool {
		if note == nil {
			// A JSON null joined to the request would make it a list.
			note = map[string]string{}
		}
		raw, _ := json.Marshal(note)
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='queued',sent_at=NULL,attempts=0,message=$2,request=request || $3::jsonb WHERE id::text=$1 AND state='sending'`, o.id, message, raw)
		_ = live.Publish(ctx, m.DB, "/cloud")
		return false
	}
	if leave {
		switch {
		case o.request["leave"] == "":
			if err := m.startFlow(ctx, sv, eventLeave); err != nil {
				return stop("The server's Flow was not told: " + err.Error())
			}
			return wait("Waiting for the server's Flow to take it out of use", map[string]string{"leave": "asked"})
		case sv.SetupEvent != eventLeave || sv.Setup == "failed":
			return stop(firstNonEmpty(sv.SetupMessage, "The server's Flow did not finish"))
		case sv.Setup != "done":
			return wait("Waiting for the server's Flow to take it out of use", nil)
		}
		return wait("The server's Flow finished", map[string]string{"leave": "done"})
	}
	return m.lastSnapshot(ctx, p, o, sv, stop, wait)
}

// lastSnapshot takes a snapshot before a destroy and waits until the
// provider has finished it.
func (m *Module) lastSnapshot(ctx context.Context, p Provider, o opRow, sv Server, stop func(string) bool, wait func(string, map[string]string) bool) bool {
	const waiting = "Waiting for the last snapshot"
	_, installation, err := m.settings(ctx)
	if err != nil {
		return wait(waiting, nil)
	}
	if o.request["finalSnapshot"] == "wanted" {
		if _, found, err := m.ownedForChange(ctx, p, sv); err != nil || !found {
			if errors.Is(err, errUncertain) {
				return wait(waiting, nil)
			}
			// The destroy itself tells a server that is gone, or not ours.
			return true
		}
		// Recorded before it is sent: a lost answer never takes two.
		at := m.now().UTC().Format(time.RFC3339)
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET request=request || jsonb_build_object('finalSnapshot','sent','snapshotAt',$2::text) WHERE id::text=$1`, o.id, at)
		err := p.Act(ctx, sv.ExternalID, "snapshot", ActInput{Name: snapshotName("Last of "+sv.Name, o.id), Tags: map[string]string{tagInstall: installation, tagServer: sv.ID, tagOp: o.id}})
		var pe *ProviderError
		if errors.As(err, &pe) && pe.Definite {
			return stop("The provider refused the last snapshot: " + pe.Error())
		}
		return wait(waiting, nil)
	}
	r, found, err := m.findSnapshot(ctx, p, o.id, sv.ExternalID)
	if err == nil && found && r.Status == "available" {
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET resources_at=NULL WHERE id::text=$1`, o.provider)
		return wait("The last snapshot is finished", map[string]string{"finalSnapshot": "done", "snapshotId": r.ID})
	}
	at, _ := time.Parse(time.RFC3339, o.request["snapshotAt"])
	if m.now().Sub(at) > snapshotLimit {
		return stop("The last snapshot did not finish in " + snapshotLimit.String())
	}
	return wait(waiting, nil)
}

// finalSnapshot says why a last snapshot cannot be asked for, or "": its
// estimated price must be known and within the cap of Settings.
func (m *Module) finalSnapshot(ctx context.Context, st Settings, sv Server, c Connection) string {
	info, _ := providerInfo(c.Provider)
	if !slicesContains(info.Abilities, "snapshot") {
		return info.Label + " has no snapshots in its API"
	}
	price, known := m.snapshotMonthly(ctx, sv)
	if !known {
		return "The price of a snapshot is not known; read the catalog again"
	}
	if most, _ := parseMicros(st.FinalSnapshotMax); price > most {
		return fmt.Sprintf("A last snapshot of %s may cost %s %s a month, above the %s Cloud settings allow", sv.Name, formatMicros(price), c.Currency, st.FinalSnapshotMax)
	}
	return ""
}

// confirmResizes gives the last word on resizes that wait for one, for
// servers WeManageIt created.
func (m *Module) confirmResizes(ctx context.Context, p Provider, id string, list []Machine) {
	c, ok := p.(confirmer)
	if !ok {
		return
	}
	for _, x := range list {
		var ours bool
		if x.Confirm && m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_servers s JOIN cloud_operations o ON o.server_id=s.id AND o.kind='resize' AND o.sent_at IS NOT NULL WHERE s.provider_id::text=$1 AND s.external_id=$2 AND s.origin='created' AND s.ownership='this')`,
			id, x.ID).Scan(&ours) == nil && ours {
			_ = c.Confirm(ctx, x.ID)
		}
	}
}

// runSetupAgain runs a server's Flow again for the event that failed. A
// failed leave is not: asking for the destroy again does that.
func (m *Module) runSetupAgain(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Running a cloud server's Flow needs the Create Cloud Servers right")
		return
	}
	s, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	if s.FlowID == "" || s.Setup != "failed" || s.SetupEvent == eventLeave || s.State != "enrolled" {
		platform.Error(w, 409, "Only a Flow that failed is run again")
		return
	}
	if err := m.startFlow(ctx, s, s.SetupEvent); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.server.setup", s.ID, "success", nil, map[string]string{"name": s.Name, "event": s.SetupEvent})
	out, _ := m.server(ctx, s.ID)
	platform.JSON(w, 200, out)
}
