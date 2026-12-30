package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// What a create may ask for beyond the server itself. Labels (role,
// customer and game) stay in WeManageIt: they are not sent to the
// provider. Tags are, beside WeManageIt's own.

const (
	maxCount    = 10
	maxTTLHours = 24 * 30
	maxOwnTags  = 10
)

var ownTag = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$`)

// checkTags checks a person's own tags in the letters every provider
// takes; names starting with wmi are WeManageIt's.
func checkTags(tags map[string]string) error {
	if len(tags) > maxOwnTags {
		return fmt.Errorf("Give at most %d tags", maxOwnTags)
	}
	for k, v := range tags {
		if !ownTag.MatchString(k) || v != "" && !ownTag.MatchString(v) {
			return errors.New("A tag's name and value are up to 32 lower-case letters, digits, hyphens and underscores")
		}
		if strings.HasPrefix(k, "wmi") {
			return errors.New("Tag names starting with wmi are WeManageIt's own")
		}
	}
	return nil
}

func label(s string) string { return clip(s, 80) }

// Extras are the parts of a create that a person and a pool share.
type Extras struct {
	// FirewallTemplate is a template's ID: the provider's firewall made
	// from it covers the server from its first boot, and the server's own
	// firewall lets in the same.
	FirewallTemplate string            `json:"firewallTemplate"`
	Network          string            `json:"network"`
	SSHKeys          []string          `json:"sshKeys"`
	Tags             map[string]string `json:"tags"`
	Role             string            `json:"role"`
	Customer         string            `json:"customer"`
	Game             string            `json:"game"`
	// FlowID is the Flow that finishes the server once its agent enrolled,
	// and that is told before it leaves (lifecycleflow.go).
	FlowID string `json:"flowId"`
}

func (e *Extras) clean() error {
	if err := checkTags(e.Tags); err != nil {
		return err
	}
	if len(e.SSHKeys) > 20 {
		return errors.New("Choose at most 20 SSH keys")
	}
	e.Role, e.Customer, e.Game = label(e.Role), label(e.Customer), label(e.Game)
	return nil
}

// fields resolves the extras on a connection into a create's request.
func (m *Module) fields(ctx context.Context, c Connection, location, userID string, e Extras, req map[string]string) error {
	if err := e.clean(); err != nil {
		return err
	}
	if len(e.SSHKeys) > 0 {
		if c.Provider == OVH && len(e.SSHKeys) > 1 {
			return errors.New("OVHcloud takes one SSH key for a new server")
		}
		keys, err := m.resourceIDs(ctx, c.ID, "ssh-key", location, e.SSHKeys)
		if err != nil {
			return err
		}
		req["sshKeys"] = strings.Join(keys, ",")
	}
	if e.Network != "" {
		nets, err := m.resourceIDs(ctx, c.ID, "network", location, []string{e.Network})
		if err != nil {
			return err
		}
		req["network"] = nets[0]
	}
	if e.FirewallTemplate != "" {
		t, err := m.firewallTemplate(ctx, e.FirewallTemplate)
		if err != nil {
			return errors.New("Choose a firewall template that still exists")
		}
		req["firewallTemplate"], req["firewallName"] = t.ID, t.Name
	}
	if len(e.Tags) > 0 {
		b, _ := json.Marshal(e.Tags)
		req["tags"] = string(b)
	}
	if e.FlowID != "" {
		if m.Flows.May == nil {
			return errors.New("Flows are not available in this edition")
		}
		name, err := m.Flows.May(ctx, userID, e.FlowID)
		if err != nil {
			return err
		}
		req["flowId"], req["flowName"], req["flowBy"] = e.FlowID, name, userID
	}
	for k, v := range map[string]string{"role": e.Role, "customer": e.Customer, "game": e.Game} {
		if v != "" {
			req[k] = v
		}
	}
	return nil
}

// labelsOf gives a new record its labels, its Flow and its time to live.
const labelsSQL = `UPDATE cloud_servers SET role=$2,customer=$3,game=$4,flow_id=$5,flow_by=$6 WHERE id::text=$1`

func labelArgs(server string, req map[string]string) []any {
	return []any{server, req["role"], req["customer"], req["game"], req["flowId"], req["flowBy"]}
}

// createRequest is what a create sends, from its stored request.
func createRequest(req map[string]string, tags map[string]string) CreateRequest {
	in := CreateRequest{Name: req["name"], Type: req["type"], Location: req["location"], Image: req["image"], Network: req["network"], Tags: tags}
	if k := req["sshKeys"]; k != "" {
		in.SSHKeys = strings.Split(k, ",")
	}
	var own map[string]string
	_ = json.Unmarshal([]byte(req["tags"]), &own)
	for k, v := range own {
		if !strings.HasPrefix(k, "wmi") {
			in.Tags[k] = v
		}
	}
	return in
}

// LabelInput changes what WeManageIt itself notes about a server.
type LabelInput struct {
	Role     string `json:"role"`
	Customer string `json:"customer"`
	Game     string `json:"game"`
	// TTLHours is a new time to live from now; 0 ends it, -1 leaves it.
	TTLHours int `json:"ttlHours"`
	// SnapshotHours is how often a snapshot is taken: 0 never, 24 or 168;
	// SnapshotKeep how many scheduled ones are kept.
	SnapshotHours int `json:"snapshotHours"`
	SnapshotKeep  int `json:"snapshotKeep"`
	Version       int `json:"version"`
}

// labelServer changes a server's labels, time to live and snapshot
// schedule. A time to live destroys the server by itself, so it needs the
// Destroy right and a recent sign-in, as a destroy does.
func (m *Module) labelServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Changing cloud servers needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var in LabelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	sv, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	if in.SnapshotKeep == 0 {
		in.SnapshotKeep = 7
	}
	switch {
	case in.TTLHours < -1 || in.TTLHours > maxTTLHours:
		platform.Error(w, 400, "A time to live is 1 hour to 30 days")
		return
	case !slices.Contains([]int{0, 24, 168}, in.SnapshotHours) || in.SnapshotKeep < 1 || in.SnapshotKeep > 30:
		platform.Error(w, 400, "Take a snapshot every day or every week, and keep 1 to 30 of them")
		return
	}
	c, err := m.connection(ctx, sv.ProviderID)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	own := sv.Origin == "created" && sv.Ownership == "this"
	if in.SnapshotHours > 0 && sv.SnapshotHours != in.SnapshotHours {
		if !own || !c.Actions {
			platform.Error(w, 409, "Snapshots are scheduled for servers WeManageIt created, on connections that allow changes")
			return
		}
		if _, known := m.snapshotMonthly(ctx, sv); !known {
			platform.Error(w, 409, "The price of a snapshot is not known; read the catalog again")
			return
		}
	}
	expires := sv.ExpiresAt
	switch {
	case in.TTLHours == 0:
		expires = nil
	case in.TTLHours > 0:
		if !m.may(ctx, u, DestroyRight) {
			platform.Error(w, 403, "A time to live destroys the server by itself, so it needs the Destroy Cloud Servers right")
			return
		}
		if !own || !c.Destroy || sv.PoolID != "" {
			platform.Error(w, 409, "A time to live needs a server WeManageIt created outside a pool, on a connection that allows destroying")
			return
		}
		if m.StepUp != nil && !m.StepUp(w, r) {
			return
		}
		t := m.now().UTC().Add(time.Duration(in.TTLHours) * time.Hour)
		expires = &t
	}
	var next *time.Time
	if in.SnapshotHours > 0 {
		next = sv.SnapshotNext
		if next == nil || in.SnapshotHours != sv.SnapshotHours {
			t := m.now().UTC().Add(time.Duration(in.SnapshotHours) * time.Hour)
			next = &t
		}
	}
	const failed = "Could not save the server's details"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, failed)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_servers SET role=$2,customer=$3,game=$4,expires_at=$5,snapshot_hours=$6,snapshot_keep=$7,snapshot_next=$8,version=version+1 WHERE id::text=$1 AND version=$9`,
		sv.ID, label(in.Role), label(in.Customer), label(in.Game), expires, in.SnapshotHours, in.SnapshotKeep, next, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The server changed since you opened it; reload and try again")
		return
	}
	details := func(role, customer, game string, expires *time.Time, hours, keep int) map[string]any {
		return map[string]any{"name": sv.Name, "role": role, "customer": customer, "game": game, "expiresAt": expires, "snapshotHours": hours, "snapshotKeep": keep}
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.server.label", sv.ID, "success", details(sv.Role, sv.Customer, sv.Game, sv.ExpiresAt, sv.SnapshotHours, sv.SnapshotKeep),
		details(label(in.Role), label(in.Customer), label(in.Game), expires, in.SnapshotHours, in.SnapshotKeep)); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, failed)
		return
	}
	out, _ := m.server(ctx, sv.ID)
	platform.JSON(w, 200, out)
}

// upkeep runs on the active Core after the changes: servers past their
// time to live are asked to be destroyed, servers that never enrolled are
// cleaned up as Settings say, due snapshots are taken, and older scheduled
// ones removed.
func (m *Module) upkeep(ctx context.Context) {
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return
	}
	now := m.now().UTC()
	m.expire(ctx, now)
	if st.EnrolCleanup != "leave" {
		m.cleanUnenrolled(ctx, st.EnrolCleanup == "ask")
	}
	m.scheduledSnapshots(ctx, now)
	m.pruneSnapshots(ctx, now)
}

func (m *Module) serverIDs(ctx context.Context, where string, args ...any) []string {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text FROM cloud_servers s WHERE s.origin='created' AND s.ownership='this' AND `+where+`
 AND NOT EXISTS(SELECT 1 FROM cloud_operations o WHERE o.server_id=s.id AND o.state IN ('approval','queued','sending','sent')) ORDER BY s.id LIMIT 20`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// expire destroys servers past their time to live. The person who gave it
// held the Destroy right and signed in for it, so no approval is asked
// again; the hourly cap, the calendar and every other check still hold,
// and a refusal is tried again later.
func (m *Module) expire(ctx context.Context, now time.Time) {
	for _, id := range m.serverIDs(ctx, `s.expires_at<$1 AND s.pool_id IS NULL AND s.state IN ('booting','enrolled','enrol_failed')`, now) {
		m.destroyItself(ctx, id, "expiry", "Its time to live ended", false)
	}
}

func (m *Module) cleanUnenrolled(ctx context.Context, ask bool) {
	// One the person was asked about and refused is left as it is.
	for _, id := range m.serverIDs(ctx, `s.state='enrol_failed' AND s.environment_id IS NULL AND NOT EXISTS(SELECT 1 FROM cloud_operations x WHERE x.server_id=s.id AND x.origin='cleanup')`) {
		m.destroyItself(ctx, id, "cleanup", "Its agent never enrolled", ask)
	}
}

// automatic is who WeManageIt's own scheduled changes are audited as.
var automatic = platform.User{ID: "cloud", Username: "cloud schedule"}

func (m *Module) destroyItself(ctx context.Context, id, origin, why string, ask bool) {
	sv, err := m.server(ctx, id)
	if err != nil {
		return
	}
	_, code, msg := m.requestDestroy(ctx, automatic, sv, sv.Name, destroyOptions{Origin: origin, Ask: ask, Reason: why}, nil, func(details map[string]any) platform.AuditEntry {
		details["reason"] = why
		return platform.AuditEntry{Actor: automatic.Username, ActorID: automatic.ID, Action: "cloud.server.destroy", Resource: sv.ID, Outcome: "success", Category: "change", Details: details}
	})
	if code != 0 {
		m.alert(ctx, "cloud-"+origin+":"+id, "warning", "Cloud server "+sv.Name+" was not removed", clip(why+", but it could not be destroyed: "+msg, 300))
	}
}

func (m *Module) scheduledSnapshots(ctx context.Context, now time.Time) {
	for _, id := range m.serverIDs(ctx, `s.snapshot_hours>0 AND s.snapshot_next<=$1 AND s.state='enrolled'`, now) {
		sv, err := m.server(ctx, id)
		if err != nil {
			continue
		}
		// The next one is due from now, whatever becomes of this one: a
		// refusal raises an alert and is not repeated every round.
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET snapshot_next=$2 WHERE id::text=$1`, id, now.Add(time.Duration(sv.SnapshotHours)*time.Hour))
		_, code, msg := m.requestChange(ctx, automatic, sv, ChangeInput{Kind: "snapshot"}, changeOptions{Origin: "schedule"}, func(details map[string]any) platform.AuditEntry {
			return platform.AuditEntry{Actor: automatic.Username, ActorID: automatic.ID, Action: "cloud.server.snapshot", Resource: sv.ID, Outcome: "success", Category: "change", Details: details}
		})
		if code != 0 {
			m.alert(ctx, "cloud-snapshot:"+id, "warning", "Cloud server "+sv.Name+" has no scheduled snapshot", clip(msg, 300))
		} else if m.Resolve != nil {
			_ = m.Resolve(ctx, "cloud-snapshot:"+id, "Taken")
		}
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
