package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Server states in WeManageIt. Created servers go requested, creating,
// booting, enrolled (or enrol_failed), then destroying and destroyed;
// failed means the provider certainly has nothing, lost that a create's
// answer never came and no server carrying its tag was found (it may
// exist: it still counts against the rails). Servers found in the account
// are present, or gone once the provider no longer lists them.
var liveStates = []string{"requested", "creating", "booting", "enrolled", "enrol_failed", "destroying", "lost", "present"}

// Server is a server in a provider account.
type Server struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	Connection string `json:"connection"`
	ExternalID string `json:"externalId"`
	Name       string `json:"name"`
	// Origin is created (by this WeManageIt) or found in the account.
	Origin string `json:"origin"`
	// Kind is managed (created by this WeManageIt, its tags agree),
	// agent (found, with a WeManageIt agent), unmanaged (found, no agent)
	// or unknown (tagged as WeManageIt's but no record here proves it).
	Kind      string            `json:"kind"`
	Ownership string            `json:"ownership"`
	State     string            `json:"state"`
	Status    string            `json:"status"`
	Type      string            `json:"type"`
	Location  string            `json:"location"`
	Image     string            `json:"image"`
	VCPUs     int               `json:"vcpus"`
	MemoryMB  int               `json:"memoryMb"`
	DiskGB    int               `json:"diskGb"`
	Monthly   string            `json:"monthly"`
	Currency  string            `json:"currency"`
	IPv4      string            `json:"ipv4"`
	IPv6      string            `json:"ipv6"`
	Tags      map[string]string `json:"tags"`
	// ProviderProtected is the provider's own delete protection;
	// Protected is WeManageIt's. Either keeps the server from being
	// destroyed through WeManageIt.
	ProviderProtected bool   `json:"providerProtected"`
	Protected         bool   `json:"protected"`
	Volumes           int    `json:"volumes"`
	EnvironmentID     string `json:"environmentId"`
	EnvironmentName   string `json:"environmentName"`
	// PoolID is the pool that asked for the server, from WeManageIt's own
	// record (never from the provider's wmi-pool tag, which anyone with the
	// provider's console can edit). Bound says how the record learned the
	// provider's ID: answer (the create's own answer) or tag (recovered by
	// its tags after the answer was lost). DrainAt is when the autoscaler
	// chose it for scale-in.
	PoolID          string     `json:"poolId"`
	PoolName        string     `json:"poolName"`
	Bound           string     `json:"bound"`
	DrainAt         *time.Time `json:"drainAt"`
	ProviderCreated *time.Time `json:"providerCreated"`
	// ManagedBy is the IaC environment whose state holds the server.
	ManagedBy *IacRef    `json:"managedBy,omitempty"`
	SeenAt    *time.Time `json:"seenAt"`
	GoneAt    *time.Time `json:"goneAt"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	Version   int        `json:"version"`
	// Role, Customer and Game are WeManageIt's own notes, never sent to the
	// provider. ExpiresAt is when the server destroys itself.
	Role      string     `json:"role"`
	Customer  string     `json:"customer"`
	Game      string     `json:"game"`
	ExpiresAt *time.Time `json:"expiresAt"`
	// SnapshotHours is how often a snapshot is taken (0 never), of which
	// SnapshotKeep are kept.
	SnapshotHours int        `json:"snapshotHours"`
	SnapshotKeep  int        `json:"snapshotKeep"`
	SnapshotNext  *time.Time `json:"snapshotNext"`
	// Rescue says the server runs its provider's rescue system.
	Rescue bool `json:"rescue"`
	// Setup is where the server's own Flow stands: empty (it has none),
	// waiting, running, done or failed, for SetupEvent.
	Setup        string `json:"setup"`
	SetupEvent   string `json:"setupEvent"`
	SetupRun     string `json:"setupRun"`
	SetupMessage string `json:"setupMessage"`
	FlowID       string `json:"flowId"`
	// Revenue is what the server earned a month, as a billing Flow last
	// reported it; empty when none did.
	Revenue string `json:"revenue"`
	// Host is what a game panel reported about the server, if any did
	// lately.
	Host *HostReport `json:"host,omitempty"`

	flowBy string
}

const serverColumns = `s.id::text,s.provider_id::text,p.provider,p.name,s.external_id,s.name,s.origin,s.ownership,s.state,s.status,s.type,s.location,s.image,
 s.vcpus,s.memory_mb,s.disk_gb,s.monthly,p.currency,s.ipv4,s.ipv6,s.tags,s.provider_protected,s.protected,s.volumes,
 COALESCE(s.environment_id::text,''),COALESCE((SELECT e.name FROM environments e WHERE e.id=s.environment_id),''),COALESCE(s.pool_id::text,''),
 COALESCE((SELECT l.name FROM cloud_pools l WHERE l.id=s.pool_id),''),s.bound,s.drain_at,
 s.provider_created,s.seen_at,s.gone_at,s.created_by,s.created_at,s.version,
 s.role,s.customer,s.game,s.expires_at,s.snapshot_hours,s.snapshot_keep,s.snapshot_next,s.rescue,s.setup,s.setup_event,s.setup_run,s.setup_message,s.flow_id,s.flow_by,
 s.revenue,s.revenue_at,s.host_kind,s.host_memory_mb,s.host_used_mb,s.host_free_ports,s.host_guests,s.host_players,s.host_maintenance,s.host_at`

func scanServer(row pgx.Row) (Server, error) {
	var s Server
	var monthly, revenue int64
	var revenueAt, hostAt *time.Time
	var h HostReport
	var tags []byte
	err := row.Scan(&s.ID, &s.ProviderID, &s.Provider, &s.Connection, &s.ExternalID, &s.Name, &s.Origin, &s.Ownership, &s.State, &s.Status, &s.Type, &s.Location, &s.Image,
		&s.VCPUs, &s.MemoryMB, &s.DiskGB, &monthly, &s.Currency, &s.IPv4, &s.IPv6, &tags, &s.ProviderProtected, &s.Protected, &s.Volumes,
		&s.EnvironmentID, &s.EnvironmentName, &s.PoolID, &s.PoolName, &s.Bound, &s.DrainAt, &s.ProviderCreated, &s.SeenAt, &s.GoneAt, &s.CreatedBy, &s.CreatedAt, &s.Version,
		&s.Role, &s.Customer, &s.Game, &s.ExpiresAt, &s.SnapshotHours, &s.SnapshotKeep, &s.SnapshotNext, &s.Rescue, &s.Setup, &s.SetupEvent, &s.SetupRun, &s.SetupMessage, &s.FlowID, &s.flowBy,
		&revenue, &revenueAt, &h.Kind, &h.MemoryMB, &h.UsedMB, &h.FreePorts, &h.Guests, &h.Players, &h.Maintenance, &hostAt)
	if revenueAt != nil {
		s.Revenue = formatMicros(revenue)
	}
	if hostAt != nil {
		h.At = *hostAt
		s.Host = &h
	}
	s.Monthly = formatMicros(monthly)
	s.Tags = map[string]string{}
	_ = json.Unmarshal(tags, &s.Tags)
	s.Kind = kindOf(s.Origin, s.Ownership, s.EnvironmentID)
	return s, err
}

func kindOf(origin, ownership, env string) string {
	switch {
	case origin == "created" && ownership == "this":
		return "managed"
	case origin == "created":
		// Created here, but the tags at the provider no longer agree: it is
		// treated as unknown until they do.
		return "unknown"
	case ownership == "claimed" || ownership == "other":
		return "unknown"
	case env != "":
		return "agent"
	}
	return "unmanaged"
}

// ServerFilter narrows the list.
type ServerFilter struct {
	Provider string
	Kind     string
	Pool     string
	Gone     bool
	Limit    int
}

// servers lists cloud servers; a non-nil readable keeps the list to the
// ones linked to those Servers, in the query.
func (m *Module) servers(ctx context.Context, f ServerFilter, readable []string) ([]Server, error) {
	q := `SELECT ` + serverColumns + ` FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id WHERE p.archived_at IS NULL`
	args := []any{}
	if readable != nil {
		args = append(args, readable)
		q += ` AND s.environment_id::text = ANY($1)`
	}
	if f.Provider != "" {
		args = append(args, f.Provider)
		q += ` AND s.provider_id::text = $` + itoa(len(args))
	}
	if f.Pool != "" {
		args = append(args, f.Pool)
		q += ` AND s.pool_id::text = $` + itoa(len(args))
	}
	if !f.Gone {
		q += ` AND s.state NOT IN ('gone','destroyed','failed')`
	}
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 2000
	}
	q += ` ORDER BY lower(p.name), lower(s.name), s.id LIMIT ` + itoa(limit)
	rows, err := m.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Server{}
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		if f.Kind != "" && s.Kind != f.Kind {
			continue
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func itoa(n int) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// ServerList is the Servers tab: Restricted says some were left out
// because the caller may not read their Servers.
type ServerList struct {
	Servers    []Server `json:"servers"`
	Restricted bool     `json:"restricted"`
}

func (m *Module) listServers(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := ServerFilter{Provider: q.Get("provider"), Kind: q.Get("kind"), Pool: q.Get("pool"), Gone: q.Get("gone") == "1"}
	list, err := m.servers(r.Context(), f, m.readable(r.Context(), v))
	if err != nil {
		platform.Error(w, 500, "Could not read the cloud servers")
		return
	}
	m.markManaged(r.Context(), list)
	list = filterManaged(list, q.Get("iac"))
	platform.JSON(w, 200, ServerList{Servers: list, Restricted: !v.admin})
}

func (m *Module) server(ctx context.Context, id string) (Server, error) {
	return scanServer(m.DB.QueryRow(ctx, `SELECT `+serverColumns+` FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id WHERE s.id::text=$1`, id))
}

// visible reads one server for a viewer, or answers 404.
func (m *Module) visible(w http.ResponseWriter, r *http.Request, v viewer, id string) (Server, bool) {
	s, err := m.server(r.Context(), id)
	if err != nil || (!v.admin && (s.EnvironmentID == "" || m.CanRead == nil || !m.CanRead(r.Context(), v.user.ID, "server", s.EnvironmentID))) {
		platform.Error(w, 404, "There is no such cloud server")
		return s, false
	}
	return s, true
}

func (m *Module) getServer(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	s, ok := m.visible(w, r, v, r.PathValue("id"))
	if !ok {
		return
	}
	one := []Server{s}
	m.markManaged(r.Context(), one)
	platform.JSON(w, 200, one[0])
}

// Overview is the Overview tab.
type Overview struct {
	Settings    Settings       `json:"settings"`
	Connections []Connection   `json:"connections"`
	Kinds       map[string]int `json:"kinds"`
	// Monthly is the estimated monthly cost of every server per
	// currency, and of the ones WeManageIt created.
	Monthly        map[string]string `json:"monthly"`
	CreatedMonthly map[string]string `json:"createdMonthly"`
	Failing        int               `json:"failing"`
	Restricted     bool              `json:"restricted"`
	GeneratedAt    time.Time         `json:"generatedAt"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, _, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read Cloud")
		return
	}
	conns, err := m.connections(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read Cloud")
		return
	}
	list, err := m.servers(ctx, ServerFilter{}, m.readable(ctx, v))
	if err != nil {
		platform.Error(w, 500, "Could not read Cloud")
		return
	}
	o := Overview{Settings: s, Connections: conns, Kinds: map[string]int{"managed": 0, "agent": 0, "unmanaged": 0, "unknown": 0},
		Monthly: map[string]string{}, CreatedMonthly: map[string]string{}, Restricted: !v.admin, GeneratedAt: m.now().UTC()}
	all, created := map[string]int64{}, map[string]int64{}
	for _, x := range list {
		o.Kinds[x.Kind]++
		mo, _ := parseMicros(x.Monthly)
		all[x.Currency] += mo
		if x.Origin == "created" {
			created[x.Currency] += mo
		}
	}
	for c, v := range all {
		o.Monthly[c] = formatMicros(v)
	}
	for c, v := range created {
		o.CreatedMonthly[c] = formatMicros(v)
	}
	for _, c := range conns {
		if c.State == "failing" {
			o.Failing++
		}
	}
	platform.JSON(w, 200, o)
}

// syncSoon asks the leader loop to read a connection now.
func (m *Module) syncSoon(string) {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// syncConnection reads a connection's servers (and, when due or asked,
// its catalog) and classifies them. Only the active Core runs it.
func (m *Module) syncConnection(ctx context.Context, id string, catalog bool) error {
	m.mu.Lock()
	if m.syncing[id] {
		m.mu.Unlock()
		return errors.New("This connection is being read")
	}
	m.syncing[id] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.syncing, id); m.mu.Unlock() }()

	p, _, err := m.provider(ctx, id)
	if err == nil {
		var last *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT max(read_at) FROM cloud_catalog_cache WHERE provider_id::text=$1`, id).Scan(&last)
		if catalog || last == nil || m.now().Sub(*last) > 6*time.Hour {
			var c Catalog
			if c, err = p.Catalog(ctx); err == nil {
				err = m.storeCatalog(ctx, id, c)
			}
		}
	}
	var list []Machine
	if err == nil {
		list, err = p.List(ctx, "", "")
	}
	if err == nil {
		err = m.storeServers(ctx, id, list)
	}
	if err == nil {
		m.confirmResizes(ctx, p, id, list)
		m.syncResources(ctx, p, id, catalog)
	}
	m.noteState(ctx, id, err)
	_ = live.Publish(ctx, m.DB, "/cloud")
	return err
}

// noteState records how the last read went, and alerts after a day of
// failures.
func (m *Module) noteState(ctx context.Context, id string, err error) {
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET state='ok',message='',checked_at=$2,ok_at=$2,failing_since=NULL WHERE id::text=$1`, id, m.now().UTC())
		if m.Resolve != nil {
			_ = m.Resolve(ctx, "cloud-provider:"+id, "The provider answers again")
		}
		return
	}
	msg := clip(err.Error(), 300)
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET state='failing',message=$2,checked_at=$3,failing_since=COALESCE(failing_since,$3) WHERE id::text=$1`, id, msg, m.now().UTC())
	var name string
	var since *time.Time
	if m.DB.QueryRow(ctx, `SELECT name,failing_since FROM cloud_providers WHERE id::text=$1`, id).Scan(&name, &since) == nil && since != nil &&
		m.now().Sub(*since) >= time.Hour && m.Raise != nil {
		_ = m.Raise(ctx, alerts.Event{Key: "cloud-provider:" + id, Type: alerts.CloudProvisioning, Level: "warning",
			Title: "Cloud provider " + name + " is not answering", Message: "Reading " + name + " has failed for an hour: " + msg,
			Details: map[string]string{"connection": name, "detail": "provider"}})
	}
}

// tagSkew is how much earlier than WeManageIt's clock a provider may date
// a server it created.
const tagSkew = 10 * time.Minute

// tagProofSQL binds an unbound record s ($4 the server's name, $5 its
// wmi-op tag, $6 when the provider created it) only to a server the
// record's own create could have made: that create was sent (the record
// is creating, or lost), the server carries its wmi-op tag and the
// record's name, and the provider created it no earlier than tagSkew
// before the create was sent. A server that existed before, tagged by hand
// with copied tags, is never bound, so it can never be destroyed.
const tagProofSQL = `s.external_id='' AND s.state IN ('creating','lost') AND s.name=$4 AND EXISTS(SELECT 1 FROM cloud_operations o
 WHERE o.server_id=s.id AND o.kind='create' AND o.id::text=$5 AND o.sent_at IS NOT NULL AND $6::timestamptz >= o.sent_at - interval '10 minutes')`

// tagProof is tagProofSQL for the executor's own lookup by wmi-op tag.
func tagProof(x Machine, name string, sentAt *time.Time) bool {
	return x.Name == name && x.Created != nil && sentAt != nil && !x.Created.Before(sentAt.Add(-tagSkew))
}

// storeServers writes what the provider listed: new servers, changes,
// and servers no longer listed. A server carrying this installation's
// tags is matched to the record that created it; one whose record is
// missing is marked as claimed, never adopted.
func (m *Module) storeServers(ctx context.Context, id string, list []Machine) error {
	_, installation, err := m.settings(ctx)
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.cloud.provider:' || $1))`, id); err != nil {
		return err
	}
	now := m.now().UTC()
	seen := []string{}
	for _, x := range list {
		if x.ID == "" {
			continue
		}
		seen = append(seen, x.ID)
		ownership := "untagged"
		var rowID string
		if in := x.Tags[tagInstall]; in != "" {
			ownership = "other"
			if in == installation {
				ownership = "claimed"
				// A record this WeManageIt keeps for a server it asked for:
				// the server tag names it, on this connection, and either it
				// is already bound to this server (by the provider's ID from
				// the create's answer), or it is a create whose answer was
				// lost and the server proves it is that create (tagProof).
				// Tags alone prove nothing: anyone who can edit them in the
				// provider's console can copy them onto another server.
				if tx.QueryRow(ctx, `SELECT s.id::text FROM cloud_servers s WHERE s.id::text=$1 AND s.provider_id::text=$2 AND s.origin='created' AND (s.external_id=$3 OR (`+tagProofSQL+`))`,
					x.Tags[tagServer], id, x.ID, x.Name, x.Tags[tagOp], x.Created).Scan(&rowID) == nil {
					ownership = "this"
				} else {
					rowID = ""
				}
			}
		}
		tags, _ := json.Marshal(x.Tags)
		monthly := x.Monthly
		if monthly == 0 {
			monthly, _, _, _ = m.priceOf(ctx, tx, id, x.Type, x.Location)
		}
		if rowID != "" {
			// Created here: bind the provider's ID (the recovery after a
			// create whose answer was lost) and refresh what it reports.
			// A record bound here for the first time was recovered by its
			// tags, not by the create's own answer.
			if _, err = tx.Exec(ctx, `UPDATE cloud_servers SET bound=CASE WHEN external_id='' THEN 'tag' ELSE bound END,external_id=$2,ownership='this',status=$3,type=$4,location=$5,image=$6,vcpus=$7,memory_mb=$8,disk_gb=$9,
 monthly=CASE WHEN $10>0 THEN $10 ELSE monthly END,ipv4=$11,ipv6=$12,tags=$13,provider_protected=$14,volumes=$15,provider_created=$16,seen_at=$17,gone_at=NULL,
 state=CASE WHEN state IN ('requested','creating','lost') THEN 'booting' ELSE state END WHERE id::text=$1`,
				rowID, x.ID, x.Status, x.Type, x.Location, x.Image, x.VCPUs, x.MemoryMB, x.DiskGB, monthly, x.IPv4, x.IPv6, tags, x.Protected, x.Volumes, x.Created, now); err != nil {
				return err
			}
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_servers(id,provider_id,external_id,name,origin,ownership,state,status,type,location,image,vcpus,memory_mb,disk_gb,monthly,ipv4,ipv6,tags,provider_protected,volumes,provider_created,seen_at)
 VALUES($1::uuid,$2::uuid,$3,$4,'found',$5,'present',$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
 ON CONFLICT(provider_id,external_id) WHERE external_id <> '' DO UPDATE SET name=EXCLUDED.name,
 ownership=CASE WHEN cloud_servers.origin='created' THEN (CASE WHEN EXCLUDED.ownership='this' THEN 'this' ELSE 'claimed' END) ELSE EXCLUDED.ownership END,
 state=CASE WHEN cloud_servers.origin='found' THEN 'present' ELSE cloud_servers.state END,status=EXCLUDED.status,type=EXCLUDED.type,location=EXCLUDED.location,image=EXCLUDED.image,
 vcpus=EXCLUDED.vcpus,memory_mb=EXCLUDED.memory_mb,disk_gb=EXCLUDED.disk_gb,monthly=EXCLUDED.monthly,ipv4=EXCLUDED.ipv4,ipv6=EXCLUDED.ipv6,tags=EXCLUDED.tags,
 provider_protected=EXCLUDED.provider_protected,volumes=EXCLUDED.volumes,provider_created=EXCLUDED.provider_created,seen_at=EXCLUDED.seen_at,gone_at=NULL`,
			platform.ID(), id, x.ID, x.Name, ownership, x.Status, x.Type, x.Location, x.Image, x.VCPUs, x.MemoryMB, x.DiskGB, monthly, x.IPv4, x.IPv6, tags, x.Protected, x.Volumes, x.Created, now); err != nil {
			return err
		}
	}
	// What the provider no longer lists is gone (or, for a server
	// WeManageIt was destroying, destroyed).
	if _, err = tx.Exec(ctx, `UPDATE cloud_servers SET state=CASE WHEN state='destroying' THEN 'destroyed' ELSE 'gone' END,gone_at=$3,status='gone'
 WHERE provider_id::text=$1 AND external_id<>'' AND NOT (external_id = ANY($2)) AND state NOT IN ('gone','destroyed','failed')`, id, seen, now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.link(ctx, id)
	return nil
}

// link ties cloud servers to Servers: one WeManageIt created to the Server
// its single-use key enrolled under its name; one found to the Server the
// inventory knows by its cloud instance ID or address.
func (m *Module) link(ctx context.Context, id string) {
	// The name alone does not prove it: a Server of that name may have been
	// added by someone else while the server booted (its own agent is then
	// refused). The new server's single-use key must have been used, and
	// it enrols only a Server of that name, in the same step.
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,e.id::text,s.key_id FROM cloud_servers s JOIN environments e ON e.name=s.name AND e.endpoint LIKE 'agent://%'
 WHERE s.provider_id::text=$1 AND s.origin='created' AND s.ownership='this' AND s.environment_id IS NULL AND s.key_id<>'' LIMIT 500`, id)
	if err != nil {
		return
	}
	type pair struct{ server, env, key string }
	var pairs []pair
	for rows.Next() {
		var x pair
		if rows.Scan(&x.server, &x.env, &x.key) == nil {
			pairs = append(pairs, x)
		}
	}
	rows.Close()
	// A server rebuilt keeps its Server; its new key proves its agent is
	// back.
	rows, err = m.DB.Query(ctx, `SELECT id::text,key_id FROM cloud_servers WHERE provider_id::text=$1 AND origin='created' AND ownership='this' AND state='booting' AND environment_id IS NOT NULL AND key_id<>'' LIMIT 500`, id)
	if err != nil {
		return
	}
	back := map[string]string{}
	for rows.Next() {
		var server, key string
		if rows.Scan(&server, &key) == nil {
			back[server] = key
		}
	}
	rows.Close()
	for server, key := range back {
		if m.KeyUsed != nil && m.KeyUsed(ctx, key) {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state='enrolled',message='' WHERE id::text=$1 AND state='booting' AND key_id=$2`, server, key)
		}
	}
	for _, x := range pairs {
		if m.KeyUsed != nil && m.KeyUsed(ctx, x.key) {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET environment_id=$2::uuid,state=CASE WHEN state='booting' THEN 'enrolled' ELSE state END WHERE id::text=$1 AND environment_id IS NULL`, x.server, x.env)
		}
	}
	if m.LinkFound == nil {
		return
	}
	rows, err = m.DB.Query(ctx, `SELECT s.id::text,p.provider,s.external_id,s.ipv4 FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id
 WHERE s.provider_id::text=$1 AND s.origin='found' AND s.environment_id IS NULL AND s.state='present' LIMIT 2000`, id)
	if err != nil {
		return
	}
	type row struct{ id, provider, ext, ip string }
	var todo []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.provider, &x.ext, &x.ip) == nil {
			todo = append(todo, x)
		}
	}
	rows.Close()
	for _, x := range todo {
		if env := m.LinkFound(ctx, x.provider, x.ext, x.ip); env != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET environment_id=$2::uuid WHERE id::text=$1`, x.id, env)
		}
	}
}

// Run is the active Core's loop: it reads every connection with Sync on
// every 5 minutes (or when asked), and runs CP2's operations.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	due := map[string]time.Time{}
	for {
		m.round(ctx, due)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-m.wake:
			due = map[string]time.Time{}
		}
	}
}

func (m *Module) round(ctx context.Context, due map[string]time.Time) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM cloud_providers WHERE archived_at IS NULL AND sync`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if t, ok := due[id]; ok && m.now().Before(t) {
			continue
		}
		due[id] = m.now().Add(5 * time.Minute)
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := m.syncConnection(c, id, false); err != nil {
			slog.WarnContext(ctx, "Cloud: reading a provider failed", "connection", id, "error", err)
		}
		cancel()
	}
	m.afterSync(ctx)
}

// afterSync runs what follows a round of reads: the changes asked for,
// then the autoscaler, whose changes run in the next round.
func (m *Module) afterSync(ctx context.Context) {
	m.execute(ctx)
	m.lifecycleFlows(ctx)
	m.upkeep(ctx)
	m.executeResources(ctx)
	m.autoscale(ctx)
	m.countCosts(ctx)
}

// InventorySource gives the inventory every cloud server, with its cloud
// instance ID (which merges it with the Server its agent reports) and its
// addresses.
func (m *Module) InventorySource() inventory.Source {
	return inventory.Source{Name: "cloud", Collect: func(ctx context.Context) (inventory.Batch, error) {
		b := inventory.Batch{Complete: true}
		list, err := m.servers(ctx, ServerFilter{}, nil)
		if err != nil {
			return b, err
		}
		for _, s := range list {
			if s.ExternalID == "" {
				continue
			}
			key := "cloud-server:" + s.ID
			// A cloud server is read with the Server it runs; one without a
			// Server only by Infrastructure Administration.
			permKind, permID := "server", s.EnvironmentID
			if s.EnvironmentID == "" {
				permKind, permID = "infrastructure", ""
			}
			a := inventory.Asset{Key: key, Kind: "cloud-server", Name: s.Name, Ref: s.ID, PermKind: permKind, PermID: permID,
				Facts: map[string]any{"class": "cloud.server", "provider": s.Provider, "connection": s.Connection, "type": s.Type, "location": s.Location, "status": s.Status,
					"kind": s.Kind, "monthly": s.Monthly + " " + s.Currency, "vcpus": s.VCPUs, "memoryMb": s.MemoryMB},
				Identifiers: []inventory.Identifier{{Scheme: "cloud-instance:" + s.Provider, Value: s.ExternalID, Strength: 3, Trusted: s.Kind == "managed"}}}
			for _, ip := range []string{s.IPv4, strings.SplitN(s.IPv6, "/", 2)[0]} {
				if ip != "" {
					a.Identifiers = append(a.Identifiers, inventory.Identifier{Scheme: "ip", Value: ip, Strength: 1, Trusted: true})
				}
			}
			b.Assets = append(b.Assets, a)
			if s.EnvironmentID != "" {
				b.Edges = append(b.Edges, inventory.Edge{From: "server:" + s.EnvironmentID, To: key, Type: inventory.RunsOn, Via: "cloud", Rule: "cloud.server"})
			}
		}
		return b, nil
	}}
}
