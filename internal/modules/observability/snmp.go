package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/snmp"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// SNMP devices are switches, routers, UPSs, printers and hosts read over
// SNMP on a schedule (internal/snmp), by the active Core or by an agent on
// their network, and kept as metrics. An agent gets them, with their
// secrets, in its signed collection settings
// (docs/OBSERVABILITY.md#snmp-devices).

const snmpPurpose = "observability.snmp"

// maxSNMPDevices is how many devices one agent, or Core, reads.
const maxSNMPDevices = 200

// SNMPSignIn is how a device lets itself be read; its secrets are set apart.
type SNMPSignIn struct {
	Version  string `json:"version"` // 1, 2c or 3
	Username string `json:"username,omitempty"`
	// AuthProtocol is md5, sha or sha256; PrivProtocol des or aes.
	AuthProtocol string `json:"authProtocol,omitempty"`
	PrivProtocol string `json:"privProtocol,omitempty"`
}

// SNMPStatus is how a device's readings go.
type SNMPStatus struct {
	// State is off, waiting (for the first reading), answering, failing or
	// late (its agent has sent nothing for a while).
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Failures counts the readings that failed since the last good one.
	Failures int        `json:"failures"`
	LastRead *time.Time `json:"lastRead,omitempty"`
	LastTry  *time.Time `json:"lastTry,omitempty"`
	// Values is how many the last good reading had; Notes say what the
	// device lacks.
	Values int      `json:"values"`
	Notes  []string `json:"notes,omitempty"`
}

// SNMPDevice is a device as the Ingestion page shows it.
type SNMPDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// Reader is core, or agent with AgentServer.
	Reader      string     `json:"reader"`
	AgentServer string     `json:"agentServer"`
	SignIn      SNMPSignIn `json:"signIn"`
	// Auth says which secrets are set: community, authPassword,
	// privacyPassword.
	Auth map[string]bool `json:"auth"`
	// Groups are the usual tables read: system, interfaces, processor, ups
	// and printer.
	Groups       []string   `json:"groups"`
	OIDs         []snmp.OID `json:"oids"`
	IntervalS    int        `json:"intervalSeconds"`
	AllowPrivate bool       `json:"allowPrivate"`
	// EnvironmentID labels what Core reads with a server; what an agent
	// reads is its own server's.
	EnvironmentID string     `json:"environmentId"`
	Enabled       bool       `json:"enabled"`
	Status        SNMPStatus `json:"status"`
	CreatedBy     string     `json:"createdBy"`
	Version       int        `json:"version"`

	sealed  map[string]string
	updated time.Time
}

// SNMPDeviceInput creates or replaces a device; a secret left out keeps the
// stored one, and "" clears it.
type SNMPDeviceInput struct {
	Name            string     `json:"name"`
	Address         string     `json:"address"`
	Reader          string     `json:"reader"`
	AgentServer     string     `json:"agentServer"`
	SignIn          SNMPSignIn `json:"signIn"`
	Community       *string    `json:"community"`
	AuthPassword    *string    `json:"authPassword"`
	PrivacyPassword *string    `json:"privacyPassword"`
	Groups          []string   `json:"groups"`
	OIDs            []snmp.OID `json:"oids"`
	IntervalS       int        `json:"intervalSeconds"`
	AllowPrivate    bool       `json:"allowPrivate"`
	EnvironmentID   string     `json:"environmentId"`
	Enabled         bool       `json:"enabled"`
	Version         int        `json:"version"`
}

// SNMPReadInput asks what a device answers now, without storing it.
type SNMPReadInput struct {
	SNMPDeviceInput
	// ID is the device being edited, whose stored secrets are used.
	ID string `json:"id"`
}

// SNMPReadResult is what a device answered: the first rows of all its
// values.
type SNMPReadResult struct {
	Rows   []PreviewRow `json:"rows"`
	Values int          `json:"values"`
	Notes  []string     `json:"notes"`
}

func (m *Module) registerSNMP(private *http.ServeMux) {
	private.HandleFunc("GET /api/observe/snmp-devices", m.listSNMP)
	private.HandleFunc("POST /api/observe/snmp-devices", m.createSNMP)
	private.HandleFunc("POST /api/observe/snmp-devices/read", m.readSNMP)
	private.HandleFunc("PUT /api/observe/snmp-devices/{id}", m.updateSNMP)
	private.HandleFunc("DELETE /api/observe/snmp-devices/{id}", m.deleteSNMP)
}

func (m *Module) loadSNMP(ctx context.Context, where string, args ...any) ([]SNMPDevice, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, name, address, reader, coalesce(agent_server::text,''), sign_in, sealed, groups, oids, interval_s,
		allow_private, coalesce(environment_id::text,''), enabled, status, created_by, version, updated_at FROM obs_snmp_devices `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SNMPDevice{}
	for rows.Next() {
		var d SNMPDevice
		var signIn, sealed, oids, status []byte
		if err := rows.Scan(&d.ID, &d.Name, &d.Address, &d.Reader, &d.AgentServer, &signIn, &sealed, &d.Groups, &oids, &d.IntervalS,
			&d.AllowPrivate, &d.EnvironmentID, &d.Enabled, &status, &d.CreatedBy, &d.Version, &d.updated); err != nil {
			return nil, err
		}
		for _, x := range []struct {
			from []byte
			to   any
		}{{signIn, &d.SignIn}, {sealed, &d.sealed}, {oids, &d.OIDs}, {status, &d.Status}} {
			if err := json.Unmarshal(x.from, x.to); err != nil {
				return nil, err
			}
		}
		d.Auth = map[string]bool{}
		for k := range d.sealed {
			d.Auth[k] = true
		}
		d.Status.settle(d, time.Now())
		out = append(out, d)
	}
	return out, rows.Err()
}

// settle fills in the states no reading sets.
func (s *SNMPStatus) settle(d SNMPDevice, now time.Time) {
	if !d.Enabled {
		*s = SNMPStatus{State: "off", LastRead: s.LastRead}
		return
	}
	since := d.updated
	if s.State == "" {
		s.State = "waiting"
	} else if s.LastTry != nil && s.LastTry.After(since) {
		since = *s.LastTry
	}
	if d.Reader == "agent" && now.Sub(since) > 3*time.Duration(d.IntervalS)*time.Second+2*time.Minute {
		s.State = "late"
	}
}

func (m *Module) listSNMP(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	list, err := m.loadSNMP(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "SNMP devices could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

// check validates everything but the name and the secrets.
func (in *SNMPDeviceInput) check() error {
	switch in.Reader {
	case "core":
		in.AgentServer = ""
		if in.EnvironmentID != "" {
			if _, err := uuid.Parse(in.EnvironmentID); err != nil {
				return errors.New("environmentId: a Server's ID")
			}
		}
	case "agent":
		if _, err := uuid.Parse(in.AgentServer); err != nil {
			return errors.New("agentServer: choose the Server whose agent reads it")
		}
		in.EnvironmentID, in.AllowPrivate = "", false
	default:
		return errors.New("reader: core or agent")
	}
	if in.SignIn.Version != "3" {
		in.SignIn = SNMPSignIn{Version: in.SignIn.Version}
	}
	d := snmp.Device{Address: in.Address, Config: in.SignIn.config(), Groups: in.Groups, OIDs: in.OIDs, Interval: in.IntervalS}
	if err := d.Check(); err != nil {
		return err
	}
	in.Address, in.Groups, in.OIDs = d.Address, d.Groups, d.OIDs
	if in.Groups == nil {
		in.Groups = []string{}
	}
	if in.OIDs == nil {
		in.OIDs = []snmp.OID{}
	}
	return nil
}

func (s SNMPSignIn) config() snmp.Config {
	return snmp.Config{Version: s.Version, Username: s.Username, AuthProtocol: s.AuthProtocol, PrivProtocol: s.PrivProtocol}
}

// snmpSecret is where a config keeps a secret.
func snmpSecret(c *snmp.Config, name string) *string {
	return map[string]*string{"community": &c.Community, "authPassword": &c.AuthKey, "privacyPassword": &c.PrivKey}[name]
}

// snmpSecrets returns the sealed secrets after in, given the stored ones,
// and whether any is new. Stored secrets stay with the address, user and
// reader they were entered for, or saving the device with an address of
// one's own would send them there.
func (m *Module) snmpSecrets(in *SNMPDeviceInput, id string, old *SNMPDevice) (map[string]string, bool, error) {
	given := map[string]*string{"authPassword": in.AuthPassword, "privacyPassword": in.PrivacyPassword}
	if in.SignIn.Version != "3" {
		given = map[string]*string{"community": in.Community}
	}
	sealed, changed := map[string]string{}, false
	for _, name := range slices.Sorted(maps.Keys(given)) {
		switch v := given[name]; {
		case v != nil && *v != "":
			if len(*v) > 255 {
				return nil, false, fmt.Errorf("%s: at most 255 characters", name)
			}
			sealed[name], changed = m.Vault.SealFor(snmpPurpose+"."+name, id, *v), true
		case v != nil || old == nil || old.sealed[name] == "":
		case old.Address != in.Address || old.Reader != in.Reader || old.AgentServer != in.AgentServer || old.SignIn.Username != in.SignIn.Username:
			return nil, false, fmt.Errorf("%s: enter it again, because the device it was saved for changed", name)
		default:
			sealed[name] = old.sealed[name]
		}
	}
	if in.SignIn.Version != "3" {
		if sealed["community"] == "" {
			return nil, false, errors.New("community: enter the device's community")
		}
	} else if _, err := m.snmpConfig(SNMPDevice{ID: id, SignIn: in.SignIn, sealed: sealed}); err != nil {
		return nil, false, err
	}
	return sealed, changed, nil
}

// snmpConfig is a device's sign-in with its secrets opened.
func (m *Module) snmpConfig(d SNMPDevice) (snmp.Config, error) {
	c := d.SignIn.config()
	for name, v := range d.sealed {
		plain, _, err := m.Vault.OpenFor(snmpPurpose+"."+name, d.ID, v)
		if err != nil {
			return c, fmt.Errorf("the stored %s could not be opened; enter it again", name)
		}
		*snmpSecret(&c, name) = plain
	}
	return c, c.Check()
}

func (m *Module) snmpDevice(d SNMPDevice) (snmp.Device, error) {
	c, err := m.snmpConfig(d)
	return snmp.Device{ID: d.ID, Address: d.Address, Config: c, Groups: d.Groups, OIDs: d.OIDs, Interval: d.IntervalS}, err
}

// reaches reports whether saving or reading in makes a machine reach
// somewhere on a private network that it did not before.
func (in *SNMPDeviceInput) reaches(old *SNMPDevice) bool {
	if in.Reader == "core" && !in.AllowPrivate {
		return false
	}
	return old == nil || old.Address != in.Address || old.Reader != in.Reader || old.AgentServer != in.AgentServer || old.AllowPrivate != in.AllowPrivate
}

func (m *Module) saveSNMP(w http.ResponseWriter, r *http.Request, old *SNMPDevice) {
	var in SNMPDeviceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		platform.Error(w, 400, "name: 1–80 letters, digits, spaces and . _ - ( ) /")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := uuid.NewString()
	if old != nil {
		id = old.ID
	}
	sealed, secretChange, err := m.snmpSecrets(&in, id, old)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if (secretChange || in.reaches(old)) && !m.stepUp(w, r) {
		return
	}
	var others int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM obs_snmp_devices WHERE reader=$1 AND coalesce(agent_server::text,'')=$2 AND id<>$3`, in.Reader, in.AgentServer, id).Scan(&others); err != nil {
		platform.Error(w, 500, "SNMP devices could not be read")
		return
	}
	if others >= maxSNMPDevices {
		platform.Error(w, 400, fmt.Sprintf("reader: it reads %d devices, the most it may; choose another", others))
		return
	}
	signIn, _ := json.Marshal(in.SignIn)
	sb, _ := json.Marshal(sealed)
	oids, _ := json.Marshal(in.OIDs)
	u := user(r)
	if old == nil {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO obs_snmp_devices(id,name,address,reader,agent_server,sign_in,sealed,groups,oids,interval_s,allow_private,environment_id,enabled,created_by)
			VALUES($1,$2,$3,$4,nullif($5,'')::uuid,$6,$7,$8,$9,$10,$11,nullif($12,'')::uuid,$13,$14)`,
			id, in.Name, in.Address, in.Reader, in.AgentServer, signIn, sb, in.Groups, oids, in.IntervalS, in.AllowPrivate, in.EnvironmentID, in.Enabled, u.Username)
	} else {
		// The status starts over, keeping when it was last read.
		ct, uerr := m.DB.Exec(r.Context(), `UPDATE obs_snmp_devices SET name=$2,address=$3,reader=$4,agent_server=nullif($5,'')::uuid,sign_in=$6,sealed=$7,groups=$8,oids=$9,
			interval_s=$10,allow_private=$11,environment_id=nullif($12,'')::uuid,enabled=$13,version=version+1,updated_at=now(),
			status=CASE WHEN status ? 'lastRead' THEN jsonb_build_object('lastRead',status->'lastRead') ELSE '{}' END WHERE id=$1 AND version=$14`,
			id, in.Name, in.Address, in.Reader, in.AgentServer, signIn, sb, in.Groups, oids, in.IntervalS, in.AllowPrivate, in.EnvironmentID, in.Enabled, in.Version)
		if err = uerr; err == nil && ct.RowsAffected() == 0 {
			platform.Error(w, 409, "The device changed elsewhere; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 400, "The device could not be saved (names are unique)")
		return
	}
	action, status := "observability.snmp_device.update", 200
	if old == nil {
		action, status = "observability.snmp_device.create", 201
	}
	m.audit(r, action, "snmp-device:"+id, "success", map[string]any{"name": in.Name, "address": in.Address, "reader": in.Reader, "agentServer": in.AgentServer,
		"version": in.SignIn.Version, "groups": in.Groups, "oids": len(in.OIDs), "allowPrivate": in.AllowPrivate, "credentialsChanged": secretChange, "enabled": in.Enabled})
	agents := []string{in.AgentServer}
	if old != nil {
		agents = append(agents, old.AgentServer)
	}
	m.pushSNMP(r.Context(), agents)
	if list, err := m.loadSNMP(r.Context(), `WHERE id=$1`, id); err == nil && len(list) == 1 {
		platform.JSON(w, status, list[0])
		return
	}
	platform.JSON(w, status, map[string]string{"id": id})
}

// pushSNMP sends agents their new settings.
func (m *Module) pushSNMP(ctx context.Context, servers []string) {
	slices.Sort(servers)
	for _, id := range slices.Compact(servers) {
		if id != "" && m.PushAgentConfig != nil {
			_ = m.PushAgentConfig(ctx, id)
		}
	}
}

func (m *Module) createSNMP(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	m.saveSNMP(w, r, nil)
}

func (m *Module) updateSNMP(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	list, err := m.loadSNMP(r.Context(), `WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "SNMP device not found")
		return
	}
	m.saveSNMP(w, r, &list[0])
}

func (m *Module) deleteSNMP(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var name, agent string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM obs_snmp_devices WHERE id::text=$1 RETURNING name, coalesce(agent_server::text,'')`, r.PathValue("id")).Scan(&name, &agent); err != nil {
		platform.Error(w, 404, "SNMP device not found")
		return
	}
	m.audit(r, "observability.snmp_device.delete", "snmp-device:"+r.PathValue("id"), "success", map[string]any{"name": name})
	m.pushSNMP(r.Context(), []string{agent})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// readSNMP reads a device once and shows what it answers. Nothing is stored.
func (m *Module) readSNMP(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in SNMPReadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var old *SNMPDevice
	id := uuid.NewString()
	if in.ID != "" {
		list, err := m.loadSNMP(r.Context(), `WHERE id::text=$1`, in.ID)
		if err != nil || len(list) == 0 {
			platform.Error(w, 404, "SNMP device not found")
			return
		}
		old, id = &list[0], list[0].ID
	}
	sealed, secretChange, err := m.snmpSecrets(&in.SNMPDeviceInput, id, old)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if (secretChange || in.reaches(old)) && !m.stepUp(w, r) {
		return
	}
	d, err := m.snmpDevice(SNMPDevice{ID: id, Address: in.Address, SignIn: in.SignIn, Groups: in.Groups, OIDs: in.OIDs, IntervalS: in.IntervalS, sealed: sealed})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A person waits for it.
	d.Interval = min(d.Interval, 30)
	var got snmp.Reading
	if in.Reader == "agent" {
		if m.AgentSNMP == nil {
			err = errors.New("agents are not part of this edition")
		} else {
			got, err = m.AgentSNMP(r.Context(), in.AgentServer, d)
		}
	} else {
		got, err = collectSNMP(r.Context(), d, in.AllowPrivate)
	}
	if err != nil {
		if r.Context().Err() == nil {
			platform.Error(w, 502, "The device could not be read: "+guard.Scrub(err.Error()))
		}
		return
	}
	b, err := ingest.ParseExposition("text/plain", []byte(got.Text), time.Now().UnixMilli())
	if err != nil {
		platform.Error(w, 502, "The device's answer could not be understood: "+err.Error())
		return
	}
	out := SNMPReadResult{Rows: previewRows(b), Values: len(b.Series), Notes: got.Notes}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	platform.JSON(w, 200, out)
}

// collectSNMP reads a device from Core.
func collectSNMP(ctx context.Context, d snmp.Device, private bool) (snmp.Reading, error) {
	ctx, cancel := context.WithTimeout(ctx, d.Timeout())
	defer cancel()
	conn, err := guard.DialContext(guard.Options{AllowPrivate: private})(ctx, "udp", d.Address)
	if err != nil {
		return snmp.Reading{}, err
	}
	defer conn.Close()
	return snmp.Collect(ctx, conn, d)
}

// snmpLoop reads the devices that are Core's own on the active Core.
func (m *Module) snmpLoop(ctx context.Context) {
	type run struct {
		version int
		next    time.Time
		busy    bool
	}
	var mu sync.Mutex
	runs := map[string]*run{}
	at := make(chan struct{}, 32) // devices read at once
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !m.Current().Enabled {
			continue
		}
		list, err := m.loadSNMP(ctx, `WHERE enabled AND reader='core'`)
		if err != nil {
			continue
		}
		now := time.Now()
		mu.Lock()
		present := map[string]bool{}
		for _, d := range list {
			present[d.ID] = true
			x := runs[d.ID]
			if x == nil {
				x = &run{}
				runs[d.ID] = x
			}
			if x.busy || (x.version == d.Version && now.Before(x.next)) {
				continue
			}
			every := time.Duration(d.IntervalS) * time.Second
			if x.version != d.Version || now.Sub(x.next) > every {
				x.next = now // new, changed or far behind: start from now
			}
			x.version, x.next, x.busy = d.Version, x.next.Add(every), true
			go func() {
				defer func() { mu.Lock(); x.busy = false; mu.Unlock() }()
				select {
				case at <- struct{}{}:
					defer func() { <-at }()
				case <-ctx.Done():
					return
				}
				dev, err := m.snmpDevice(d)
				var got snmp.Reading
				taken := time.Now()
				if err == nil {
					got, err = collectSNMP(ctx, dev, d.AllowPrivate)
				}
				if ctx.Err() == nil {
					m.keepSNMP(ctx, d, ingest.Sender{Environment: d.EnvironmentID}, got, err, taken)
				}
			}()
		}
		for id := range runs {
			if !present[id] {
				delete(runs, id)
			}
		}
		mu.Unlock()
	}
}

// keepSNMP stores a reading, with up for whether there was one, and the
// device's status.
func (m *Module) keepSNMP(ctx context.Context, d SNMPDevice, from ingest.Sender, got snmp.Reading, failed error, taken time.Time) {
	b, err := ingest.ParseExposition("text/plain", []byte(got.Text), taken.UnixMilli())
	if failed == nil && err != nil {
		failed = err
	}
	values, up := len(b.Series), 1.0
	if failed != nil {
		b, up = ingest.Batch{}, 0
	}
	b.Series = append(b.Series, model.Series{Labels: model.FromMap(map[string]string{model.MetricName: "up"}), Samples: []model.Sample{{T: taken.UnixMilli(), V: up}}})
	b = ingest.ApplyTarget(b, map[string]string{"job": "snmp", "device": d.Name, "instance": d.Address}, false, nil)
	from.Source = "snmp:" + d.Name
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := m.write(ctx, from, b); err != nil && failed == nil {
		failed = errors.New("storage is unavailable")
	}
	at := taken.UTC().Truncate(time.Second)
	st := SNMPStatus{State: "answering", LastRead: &at, LastTry: &at, Values: values, Notes: got.Notes}
	if failed != nil {
		st = SNMPStatus{State: "failing", Error: guard.Scrub(failed.Error()), Failures: d.Status.Failures + 1, LastRead: d.Status.LastRead, LastTry: &at}
	}
	raw, _ := json.Marshal(st)
	if ct, err := m.DB.Exec(ctx, `UPDATE obs_snmp_devices SET status=$2 WHERE id=$1 AND version=$3`, d.ID, raw, d.Version); err == nil && ct.RowsAffected() > 0 {
		m.publishSoon("/observe/snmp-devices")
	}
}

// agentSNMP keeps a reading an agent made, of a device it was given.
func (m *Module) agentSNMP(ctx context.Context, environmentID string, s AgentScrape) {
	list, err := m.loadSNMP(ctx, `WHERE enabled AND reader='agent' AND id::text=$1 AND agent_server::text=$2`, strings.TrimPrefix(s.Job, agentprotocol.SNMPJob), environmentID)
	if err != nil || len(list) == 0 || list[0].Address != s.Instance {
		return
	}
	// What waited on the agent keeps its time; a clock far off does not
	// count.
	taken := time.UnixMilli(s.Millis)
	if age := time.Since(taken); age < -time.Minute || age > time.Hour {
		taken = time.Now()
	}
	var failed error
	if s.Error != "" {
		failed = errors.New(s.Error[:min(len(s.Error), 500)])
	}
	notes := s.Notes[:min(len(s.Notes), 20)]
	m.keepSNMP(ctx, list[0], ingest.Sender{Environment: environmentID, Agent: environmentID}, snmp.Reading{Text: s.Text, Notes: notes}, failed, taken)
}

// agentDevices are the devices a server's agent reads.
func (m *Module) agentDevices(ctx context.Context, environmentID string) []snmp.Device {
	list, err := m.loadSNMP(ctx, `WHERE enabled AND reader='agent' AND agent_server::text=$1`, environmentID)
	if err != nil {
		return nil
	}
	var out []snmp.Device
	for _, d := range list {
		// One whose secrets cannot be opened would stop all the others.
		if dev, err := m.snmpDevice(d); err == nil {
			out = append(out, dev)
		}
	}
	return out
}
