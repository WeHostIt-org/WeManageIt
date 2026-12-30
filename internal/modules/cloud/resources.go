package cloud

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// The rest of a provider account: snapshots, volumes, addresses,
// firewalls, networks and SSH keys. WeManageIt lists them all, and creates
// some. It deletes one only when a person with the Destroy right asks by
// typing its name and an administrator approves it, whatever Settings say,
// and only while nothing uses it at that moment. The one exception is its
// own scheduled snapshots, of which it keeps the number asked for.

var resourceKinds = []string{"snapshot", "volume", "ip", "firewall", "network", "ssh-key"}

// resourcesEvery is how often they are read; a change reads them sooner.
const resourcesEvery = 30 * time.Minute

// resourceCap is the most deletes per connection in an hour.
const resourceCap = 20

// ResourceView is a resource as WeManageIt records it.
type ResourceView struct {
	ID         string            `json:"id"`
	ProviderID string            `json:"providerId"`
	Provider   string            `json:"provider"`
	Connection string            `json:"connection"`
	Kind       string            `json:"kind"`
	ExternalID string            `json:"externalId"`
	Name       string            `json:"name"`
	Location   string            `json:"location"`
	Detail     string            `json:"detail"`
	SizeGB     float64           `json:"sizeGb"`
	Monthly    string            `json:"monthly"`
	Currency   string            `json:"currency"`
	InUse      bool              `json:"inUse"`
	Status     string            `json:"status"`
	Tags       map[string]string `json:"tags"`
	Protected  bool              `json:"protected"`
	// Origin is created (by this WeManageIt) or found. Purpose is why a
	// snapshot was taken: manual, schedule or final.
	Origin     string `json:"origin"`
	Purpose    string `json:"purpose"`
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	// UnusedSince is when WeManageIt first saw nothing using it.
	UnusedSince *time.Time `json:"unusedSince"`
	Created     *time.Time `json:"created"`
	SeenAt      *time.Time `json:"seenAt"`
	// Waiting says a delete of it waits or runs.
	Waiting bool `json:"waiting"`
}

const resourceColumns = `r.id::text,r.provider_id::text,p.provider,p.name,r.kind,r.external_id,r.name,r.location,r.detail,r.size_gb,r.monthly,p.currency,r.in_use,r.status,r.tags,r.protected,
 r.origin,r.purpose,COALESCE(s.id::text,''),COALESCE(s.name,''),r.unused_since,r.provider_created,r.seen_at,
 EXISTS(SELECT 1 FROM cloud_resource_operations o WHERE o.resource_id=r.id AND o.state IN ('approval','queued','sending','sent'))`

const resourceFrom = ` FROM cloud_resources r JOIN cloud_providers p ON p.id=r.provider_id LEFT JOIN cloud_servers s ON s.id=r.server_id`

func scanResource(row pgx.Row) (ResourceView, error) {
	var r ResourceView
	var monthly int64
	var tags []byte
	err := row.Scan(&r.ID, &r.ProviderID, &r.Provider, &r.Connection, &r.Kind, &r.ExternalID, &r.Name, &r.Location, &r.Detail, &r.SizeGB, &monthly, &r.Currency, &r.InUse, &r.Status, &tags, &r.Protected,
		&r.Origin, &r.Purpose, &r.ServerID, &r.ServerName, &r.UnusedSince, &r.Created, &r.SeenAt, &r.Waiting)
	r.Monthly = formatMicros(monthly)
	r.Tags = map[string]string{}
	_ = json.Unmarshal(tags, &r.Tags)
	return r, err
}

func (m *Module) resources(ctx context.Context, where string, args ...any) ([]ResourceView, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+resourceColumns+resourceFrom+` WHERE r.gone_at IS NULL AND p.archived_at IS NULL`+where+` ORDER BY r.kind,lower(r.name),r.id LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResourceView{}
	for rows.Next() {
		r, err := scanResource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) resource(ctx context.Context, id string) (ResourceView, error) {
	return scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+` WHERE r.id::text=$1 AND r.gone_at IS NULL AND p.archived_at IS NULL`, id))
}

// resourceIDs turns IDs here into the provider's, for a create. OVHcloud
// keeps keys and networks per region, and names a key without its region.
func (m *Module) resourceIDs(ctx context.Context, connection, kind, location string, ids []string) ([]string, error) {
	what := map[string]string{"ssh-key": "SSH key", "network": "network"}[kind]
	out := []string{}
	for _, id := range ids {
		var ext, at, provider string
		if m.DB.QueryRow(ctx, `SELECT r.external_id,r.location,p.provider FROM cloud_resources r JOIN cloud_providers p ON p.id=r.provider_id WHERE r.id::text=$1 AND r.provider_id::text=$2 AND r.kind=$3 AND r.gone_at IS NULL`,
			id, connection, kind).Scan(&ext, &at, &provider) != nil {
			return nil, errors.New("Choose a " + what + " of this connection")
		}
		if location != "" && at != "" && at != location && provider != Hetzner {
			return nil, errors.New("The " + what + " is in " + at + ", not in " + location)
		}
		if provider == OVH && kind == "ssh-key" {
			_, ext, _ = strings.Cut(ext, "/")
		}
		out = append(out, ext)
	}
	return out, nil
}

// syncResources reads the account's other resources and limits. A token
// that may not read them does not keep its servers from being read: the
// connection only says why.
func (m *Module) syncResources(ctx context.Context, p Provider, id string, now bool) {
	var last *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT resources_at FROM cloud_providers WHERE id::text=$1`, id).Scan(&last)
	if !now && last != nil && m.now().Sub(*last) < resourcesEvery {
		return
	}
	list, err := p.Resources(ctx)
	if err == nil {
		err = m.storeResources(ctx, id, list)
	}
	if err == nil {
		var quotas []Quota
		if quotas, err = p.Quotas(ctx); err == nil {
			err = m.storeQuotas(ctx, id, quotas)
		}
	}
	msg := ""
	if err != nil {
		msg = clip(err.Error(), 300)
		slog.WarnContext(ctx, "Cloud: reading a provider's snapshots, volumes and limits failed", "connection", id, "error", err)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_providers SET resources_at=$2,resources_message=$3 WHERE id::text=$1`, id, m.now().UTC(), msg)
}

// monthlyOf is what a resource costs a month, by its kind and size.
func monthlyOf(r Resource, prices map[string]int64) int64 {
	switch r.Kind {
	case "snapshot":
		return int64(float64(prices[priceSnapshotGB])*r.SizeGB + 0.5)
	case "volume":
		return int64(float64(prices[priceVolumeGB])*r.SizeGB + 0.5)
	case "ip":
		// An address a server uses is part of what the server costs.
		if !r.InUse {
			return prices[priceIP]
		}
	}
	return 0
}

func (m *Module) storeResources(ctx context.Context, id string, list []Resource) error {
	prices := map[string]int64{}
	for _, n := range []string{priceSnapshotGB, priceVolumeGB, priceIP} {
		prices[n] = m.unitPrice(ctx, m.DB, id, n)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, id); err != nil {
		return err
	}
	now := m.now().UTC()
	seen := map[string][]string{}
	for _, r := range list {
		if r.ID == "" || !slicesContains(resourceKinds, r.Kind) {
			continue
		}
		seen[r.Kind] = append(seen[r.Kind], r.ID)
		tags, _ := json.Marshal(r.Tags)
		// A snapshot is WeManageIt's own when it names an operation here that
		// asked for one, was taken of that operation's server, and is no
		// older than the request: tags or names alone prove nothing.
		var server, purpose *string
		if r.Kind == "snapshot" && r.Tags[tagOp] != "" && r.Created != nil {
			var s, why string
			if tx.QueryRow(ctx, `SELECT s.id::text,CASE WHEN o.kind='destroy' THEN 'final' WHEN o.origin='schedule' THEN 'schedule' ELSE 'manual' END FROM cloud_operations o JOIN cloud_servers s ON s.id=o.server_id
 WHERE o.id::text=$1 AND o.provider_id::text=$2 AND s.external_id=$3 AND s.external_id<>'' AND
 (o.kind='snapshot' AND o.sent_at IS NOT NULL AND $4::timestamptz >= o.sent_at - interval '10 minutes' OR o.kind='destroy' AND o.request ? 'snapshotAt' AND $4::timestamptz >= (o.request->>'snapshotAt')::timestamptz - interval '10 minutes')`,
				r.Tags[tagOp], id, r.Attached, r.Created).Scan(&s, &why) == nil {
				server, purpose = &s, &why
			}
		}
		if server == nil && r.Attached != "" {
			var s string
			if tx.QueryRow(ctx, `SELECT id::text FROM cloud_servers WHERE provider_id::text=$1 AND external_id=$2`, id, r.Attached).Scan(&s) == nil {
				server = &s
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_resources(id,provider_id,kind,external_id,name,location,detail,size_gb,monthly,attached,in_use,status,tags,protected,origin,purpose,server_id,provider_created,first_seen,unused_since,seen_at)
 VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,CASE WHEN $15::text IS NULL THEN 'found' ELSE 'created' END,COALESCE($15,''),$16::uuid,$17,$18,CASE WHEN $11 THEN NULL ELSE $18::timestamptz END,$18)
 ON CONFLICT(provider_id,kind,external_id) DO UPDATE SET name=EXCLUDED.name,location=EXCLUDED.location,detail=EXCLUDED.detail,size_gb=EXCLUDED.size_gb,monthly=EXCLUDED.monthly,attached=EXCLUDED.attached,
 in_use=EXCLUDED.in_use,status=EXCLUDED.status,tags=EXCLUDED.tags,protected=EXCLUDED.protected,server_id=COALESCE(EXCLUDED.server_id,cloud_resources.server_id),
 origin=CASE WHEN EXCLUDED.origin='created' THEN 'created' ELSE cloud_resources.origin END,purpose=CASE WHEN EXCLUDED.purpose<>'' THEN EXCLUDED.purpose ELSE cloud_resources.purpose END,
 unused_since=CASE WHEN EXCLUDED.in_use THEN NULL ELSE COALESCE(cloud_resources.unused_since,EXCLUDED.unused_since) END,provider_created=EXCLUDED.provider_created,seen_at=EXCLUDED.seen_at,gone_at=NULL`,
			platform.ID(), id, r.Kind, clip(r.ID, 200), r.Name, r.Location, r.Detail, r.SizeGB, monthlyOf(r, prices), clip(r.Attached, 200), r.InUse, r.Status, tags, r.Protected, purpose, server, r.Created, now); err != nil {
			return err
		}
	}
	for _, k := range resourceKinds {
		ids := seen[k]
		if ids == nil {
			ids = []string{}
		}
		if _, err = tx.Exec(ctx, `UPDATE cloud_resources SET gone_at=$4 WHERE provider_id::text=$1 AND kind=$2 AND NOT (external_id = ANY($3)) AND gone_at IS NULL`, id, k, ids, now); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (m *Module) registerResources(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cloud/resources", m.listResources)
	mux.HandleFunc("POST /api/cloud/resources", m.createResource)
	mux.HandleFunc("POST /api/cloud/resources/{id}/delete", m.deleteResource)
	mux.HandleFunc("GET /api/cloud/resource-operations", m.listResourceOperations)
	mux.HandleFunc("POST /api/cloud/resource-operations/{id}/cancel", m.cancelResourceOperation)
	mux.HandleFunc("GET /api/cloud/firewall-templates", m.listTemplates)
	mux.HandleFunc("POST /api/cloud/firewall-templates", m.addTemplate)
	mux.HandleFunc("PUT /api/cloud/firewall-templates/{id}", m.changeTemplate)
	mux.HandleFunc("POST /api/cloud/firewall-templates/{id}/archive", m.archiveTemplate)
}

// listResources lists the account's resources; people who are not
// administrators see those of the Servers they may read.
// ResourceList is what a person may see of the accounts' resources.
type ResourceList struct {
	Resources  []ResourceView `json:"resources"`
	Restricted bool           `json:"restricted"`
}

func (m *Module) listResources(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	where, args := "", []any{}
	if readable := m.readable(r.Context(), v); readable != nil {
		args = append(args, readable)
		where += ` AND s.environment_id::text = ANY($1)`
	}
	for param, column := range map[string]string{"provider": "r.provider_id::text", "kind": "r.kind", "server": "r.server_id::text"} {
		if x := r.URL.Query().Get(param); x != "" {
			args = append(args, x)
			where += ` AND ` + column + `=$` + itoa(len(args))
		}
	}
	list, err := m.resources(r.Context(), where, args...)
	if err != nil {
		platform.Error(w, 500, "Could not read the account's resources")
		return
	}
	platform.JSON(w, 200, ResourceList{Resources: list, Restricted: !v.admin})
}

// ResourceInput asks for a new resource. SSHKey is a public key; Range a
// private network such as 10.0.0.0/16.
type ResourceInput struct {
	Connection string `json:"connection"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Location   string `json:"location"`
	SizeGB     int    `json:"sizeGb"`
	ServerID   string `json:"serverId"`
	PublicKey  string `json:"publicKey"`
	Range      string `json:"range"`
	TemplateID string `json:"templateId"`
}

var resourceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// publicKey checks an OpenSSH public key and keeps its type and key only.
func publicKey(s string) (string, error) {
	bad := errors.New("Paste an OpenSSH public key, such as one starting with ssh-ed25519")
	f := strings.Fields(s)
	if len(f) < 2 || len(s) > 8<<10 || !regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com)$`).MatchString(f[0]) {
		return "", bad
	}
	raw, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil || len(raw) < 4+len(f[0]) || string(raw[4:4+len(f[0])]) != f[0] {
		return "", bad
	}
	return f[0] + " " + f[1], nil
}

// privateRange checks a network's range: private, from /8 to /28, without
// host bits.
func privateRange(s string) (string, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Masked() != p || p.Bits() < 8 || p.Bits() > 28 {
		return "", errors.New("The range is a private network from /8 to /28, such as 10.0.0.0/16")
	}
	return p.String(), nil
}

func (m *Module) createResource(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Adding to a cloud account needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in ResourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !resourceName.MatchString(in.Name) {
		platform.Error(w, 400, "The name has lower-case letters, digits and hyphens, up to 63")
		return
	}
	st, _, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloud settings")
		return
	}
	if st.Paused {
		platform.Error(w, 409, errPaused.Error())
		return
	}
	c, err := m.connection(ctx, in.Connection)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if !c.Actions {
		platform.Error(w, 409, "This connection does not allow changes; an administrator turns them on")
		return
	}
	req := map[string]string{"name": in.Name}
	needsPlace := c.Provider == OVH
	var monthly int64
	switch in.Kind {
	case "ssh-key":
		if req["publicKey"], err = publicKey(in.PublicKey); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	case "network":
		needsPlace = needsPlace || c.Provider == DigitalOcean
		if req["range"], err = privateRange(in.Range); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	case "firewall":
		t, err := m.firewallTemplate(ctx, in.TemplateID)
		if err != nil {
			platform.Error(w, 400, "Choose a firewall template")
			return
		}
		req["templateId"], req["templateName"] = t.ID, t.Name
	case "volume":
		needsPlace = true
		if in.SizeGB < 10 || in.SizeGB > 10000 {
			platform.Error(w, 400, "A volume is 10 to 10000 GB")
			return
		}
		if in.ServerID != "" {
			sv, err := m.server(ctx, in.ServerID)
			if err != nil || sv.ProviderID != c.ID || sv.Origin != "created" || sv.Ownership != "this" || sv.ExternalID == "" {
				platform.Error(w, 400, "Attach the volume to a server WeManageIt created on this connection")
				return
			}
			in.Location, req["server"], req["serverId"], req["serverName"] = sv.Location, sv.ExternalID, sv.ID, sv.Name
		}
		req["sizeGb"] = itoa(in.SizeGB)
		if monthly = m.unitPrice(ctx, m.DB, c.ID, priceVolumeGB) * int64(in.SizeGB); monthly <= 0 {
			platform.Error(w, 409, "The price of a volume is not known; read the catalog again")
			return
		}
	default:
		platform.Error(w, 400, "Add an SSH key, a firewall, a network or a volume")
		return
	}
	if needsPlace {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='location' AND item=$2)`, c.ID, in.Location).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose a location from the connection's catalog")
			return
		}
		req["location"] = in.Location
	}
	label := "Add " + kindLabel(in.Kind) + " " + in.Name + " to " + c.Name
	if err := m.gate(ctx, u, "cloud.resource.create", label, nil, false); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	const failed = "Could not ask for it"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, failed)
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if monthly > 0 {
		if err := m.monthlyRail(ctx, tx, c, monthly, ""); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	// What costs money waits for an approval as a server does.
	state := "queued"
	if monthly > 0 && st.ApproveCreate {
		state = "approval"
	}
	o, err := m.askResource(ctx, tx, r, st, u, c, resourceAsk{Kind: "create", ResourceKind: in.Kind, Name: in.Name, State: state, Monthly: monthly, Request: req, Label: label})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 202, o)
}

func kindLabel(kind string) string {
	return map[string]string{"snapshot": "snapshot", "volume": "volume", "ip": "IP address", "firewall": "firewall", "network": "network", "ssh-key": "SSH key"}[kind]
}

// deletable says why a resource may not be deleted now, or "".
func deletable(r ResourceView, c Connection) string {
	switch {
	case !c.Destroy:
		return "This connection does not allow destroying"
	case r.Protected:
		return "The provider protects this " + kindLabel(r.Kind)
	case r.InUse:
		return "This " + kindLabel(r.Kind) + " is in use"
	}
	return ""
}

func (m *Module) deleteResource(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "Deleting from a cloud account needs the Destroy Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	x, err := m.resource(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "It is no longer in the account")
		return
	}
	st, _, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloud settings")
		return
	}
	if st.Paused {
		platform.Error(w, 409, errPaused.Error())
		return
	}
	c, err := m.connection(ctx, x.ProviderID)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if why := deletable(x, c); why != "" {
		platform.Error(w, 409, why)
		return
	}
	name := firstNonEmpty(x.Name, x.ExternalID)
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type its name, "+name+", to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	label := "Delete " + kindLabel(x.Kind) + " " + name + " from " + c.Name
	if err := m.gate(ctx, u, "cloud.resource.delete", label, nil, false); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not ask for the delete")
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		platform.Error(w, 500, "Could not ask for the delete")
		return
	}
	// Always an approval: some of these WeManageIt did not create.
	text := ""
	if x.Origin == "found" {
		text = " WeManageIt did not create it."
	}
	o, err := m.askResource(ctx, tx, r, st, u, c, resourceAsk{Kind: "delete", ResourceKind: x.Kind, ResourceID: x.ID, Name: name, State: "approval",
		Request: map[string]string{"name": name, "externalId": x.ExternalID, "location": x.Location}, Label: label, Text: text + " It cannot be undone."})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 202, o)
}

// ResourceOperation is one create or delete of a resource.
type ResourceOperation struct {
	ID           string     `json:"id"`
	ProviderID   string     `json:"providerId"`
	Connection   string     `json:"connection"`
	Kind         string     `json:"kind"`
	ResourceKind string     `json:"resourceKind"`
	Name         string     `json:"name"`
	Origin       string     `json:"origin"`
	State        string     `json:"state"`
	ApprovalID   string     `json:"approvalId"`
	Monthly      string     `json:"monthly"`
	Currency     string     `json:"currency"`
	RequestedBy  string     `json:"requestedBy"`
	AnsweredBy   string     `json:"answeredBy"`
	Message      string     `json:"message"`
	CreatedAt    time.Time  `json:"createdAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
}

const resourceOpSelect = `SELECT o.id::text,o.provider_id::text,p.name,o.kind,o.resource_kind,o.name,o.origin,o.state,o.approval_id,o.monthly,p.currency,o.requested_by,o.answered_by,o.message,o.created_at,o.finished_at
 FROM cloud_resource_operations o JOIN cloud_providers p ON p.id=o.provider_id`

func scanResourceOp(row pgx.Row) (ResourceOperation, error) {
	var o ResourceOperation
	var monthly int64
	err := row.Scan(&o.ID, &o.ProviderID, &o.Connection, &o.Kind, &o.ResourceKind, &o.Name, &o.Origin, &o.State, &o.ApprovalID, &monthly, &o.Currency, &o.RequestedBy, &o.AnsweredBy, &o.Message, &o.CreatedAt, &o.FinishedAt)
	o.Monthly = formatMicros(monthly)
	return o, err
}

// resourceAsk is one create or delete to record.
type resourceAsk struct {
	Kind, ResourceKind, ResourceID, Name, State string
	Monthly                                     int64
	Request                                     map[string]string
	Label, Text                                 string
}

// askResource records a create or delete with its approval and its audit
// entry, and commits.
func (m *Module) askResource(ctx context.Context, tx pgx.Tx, r *http.Request, st Settings, u platform.User, c Connection, q resourceAsk) (ResourceOperation, error) {
	failed := errors.New("Could not ask for it")
	id := platform.ID()
	raw, _ := json.Marshal(q.Request)
	if _, err := tx.Exec(ctx, `INSERT INTO cloud_resource_operations(id,provider_id,resource_id,kind,resource_kind,name,state,request,monthly,requested_by,requested_by_id,created_at)
 VALUES($1::uuid,$2::uuid,NULLIF($3,'')::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, c.ID, q.ResourceID, q.Kind, q.ResourceKind, q.Name, q.State, raw, q.Monthly, u.Username, u.ID, m.now().UTC()); err != nil {
		if strings.Contains(err.Error(), "cloud_resource_operations_one_open") {
			return ResourceOperation{}, errors.New("A change of it is already waiting")
		}
		return ResourceOperation{}, failed
	}
	if q.State == "approval" {
		text := u.Username + " asks to " + strings.ToLower(q.Label[:1]) + q.Label[1:] + "."
		if q.Monthly > 0 {
			text += fmt.Sprintf(" About %s %s a month.", formatMicros(q.Monthly), c.Currency)
		}
		a, err := m.approval(ctx, st, u, id, q.Label, text+q.Text)
		if err != nil {
			return ResourceOperation{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE cloud_resource_operations SET approval_id=$2 WHERE id::text=$1`, id, a); err != nil {
			return ResourceOperation{}, failed
		}
	}
	if err := platform.AuditTx(ctx, tx, r, "cloud.resource."+q.Kind, firstNonEmpty(q.ResourceID, id), "success", nil, map[string]any{"operation": id, "kind": q.ResourceKind, "name": q.Name, "connection": c.Name,
		"monthly": formatMicros(q.Monthly) + " " + c.Currency, "approval": q.State == "approval"}); err != nil {
		return ResourceOperation{}, failed
	}
	if err := live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return ResourceOperation{}, failed
	}
	m.syncSoon("")
	return scanResourceOp(m.DB.QueryRow(ctx, resourceOpSelect+` WHERE o.id::text=$1`, id))
}

func (m *Module) listResourceOperations(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	out := []ResourceOperation{}
	if v.admin {
		rows, err := m.DB.Query(r.Context(), resourceOpSelect+` ORDER BY o.created_at DESC LIMIT 200`)
		if err != nil {
			platform.Error(w, 500, "Could not read Cloud activity")
			return
		}
		defer rows.Close()
		for rows.Next() {
			o, err := scanResourceOp(rows)
			if err != nil {
				platform.Error(w, 500, "Could not read Cloud activity")
				return
			}
			out = append(out, o)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) cancelResourceOperation(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var by, name, approval string
	id := r.PathValue("id")
	if m.DB.QueryRow(ctx, `SELECT requested_by_id,name,approval_id FROM cloud_resource_operations WHERE id::text=$1`, id).Scan(&by, &name, &approval) != nil {
		platform.Error(w, 404, "There is no such Cloud change")
		return
	}
	if u.Role != "admin" && by != u.ID {
		platform.Error(w, 403, "Only the person who asked or an administrator cancels a change")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET state='cancelled',answered_by=$2,finished_at=$3,message='Cancelled' WHERE id::text=$1 AND state IN ('approval','queued')`, id, u.Username, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only a change that has not started can be cancelled")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.operation.cancel", id, "success", nil, map[string]string{"name": name})
	_ = live.Publish(ctx, m.DB, "/cloud")
	if approval != "" && m.CloseApproval != nil {
		m.CloseApproval(ctx, ApprovalKind, id)
	}
	o, _ := scanResourceOp(m.DB.QueryRow(ctx, resourceOpSelect+` WHERE o.id::text=$1`, id))
	platform.JSON(w, 200, o)
}

// resourceRow is what the executor needs of one.
type resourceRow struct {
	id, provider, resource, kind, resourceKind, name, origin, byID, by, state string
	request                                                                   map[string]string
	attempts                                                                  int
	sentAt                                                                    *time.Time
}

// executeResources runs the queued creates and deletes, and settles those
// whose answer was lost: a delete is safe to send again, a create never
// is.
func (m *Module) executeResources(ctx context.Context) {
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM cloud_resource_operations WHERE state IN ('queued','sending','sent') ORDER BY created_at LIMIT 20`)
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
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		m.runResource(c, id)
		cancel()
	}
}

func (m *Module) endResource(ctx context.Context, o resourceRow, state, message string) {
	message = clip(message, 300)
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET state=$2,message=$3,finished_at=$4 WHERE id::text=$1 AND state IN ('queued','sending','sent')`, o.id, state, message, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	outcome := "success"
	if state != "done" {
		outcome = "failure"
		m.alert(ctx, "cloud-resource:"+o.id, "warning", "Cloud: "+o.kind+" of "+kindLabel(o.resourceKind)+" "+o.name+" "+map[string]string{"failed": "failed", "unknown": "is not confirmed"}[state], message)
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: o.by, ActorID: o.byID, Action: "cloud.resource." + o.kind + "." + state, Resource: firstNonEmpty(o.resource, o.id), Outcome: outcome,
		Details: map[string]any{"operation": o.id, "kind": o.resourceKind, "name": o.name, "message": message}})
	_ = live.Publish(ctx, m.DB, "/cloud")
}

func (m *Module) runResource(ctx context.Context, id string) {
	var o resourceRow
	var raw []byte
	if m.DB.QueryRow(ctx, `UPDATE cloud_resource_operations o SET state='sending',attempts=attempts+1,sent_at=COALESCE(sent_at,$2) FROM (SELECT id,state FROM cloud_resource_operations WHERE id::text=$1 AND state IN ('queued','sending','sent') FOR UPDATE) b
 WHERE o.id=b.id RETURNING o.id::text,o.provider_id::text,COALESCE(o.resource_id::text,''),o.kind,o.resource_kind,o.name,o.origin,o.requested_by_id,o.requested_by,o.request,o.attempts,o.sent_at,b.state`, id, m.now().UTC()).
		Scan(&o.id, &o.provider, &o.resource, &o.kind, &o.resourceKind, &o.name, &o.origin, &o.byID, &o.by, &raw, &o.attempts, &o.sentAt, &o.state) != nil {
		return
	}
	_ = json.Unmarshal(raw, &o.request)
	c, err := m.connection(ctx, o.provider)
	if err != nil {
		m.endResource(ctx, o, "failed", "The connection is gone; nothing was sent")
		return
	}
	p, _, err := m.provider(ctx, o.provider)
	if err != nil {
		m.endResource(ctx, o, "failed", err.Error()+"; nothing was sent")
		return
	}
	if o.kind == "delete" {
		m.runDelete(ctx, p, c, o)
		return
	}
	m.runAdd(ctx, p, c, o)
}

func (m *Module) runAdd(ctx context.Context, p Provider, c Connection, o resourceRow) {
	if o.state != "queued" {
		// Sent before, its answer lost: looked for by its name, never sent
		// again.
		list, err := p.Resources(ctx)
		if err == nil {
			for _, r := range list {
				if r.Kind == o.resourceKind && r.Name == o.name && r.Created != nil && o.sentAt != nil && !r.Created.Before(o.sentAt.Add(-tagSkew)) {
					m.keepCreated(ctx, o, r)
					m.endResource(ctx, o, "done", "Found by its name after the answer was lost")
					return
				}
			}
		}
		if o.sentAt != nil && m.now().Sub(*o.sentAt) > recoveryWindow {
			m.endResource(ctx, o, "unknown", "The provider's answer did not arrive; it was not created again. Check the provider account")
		}
		return
	}
	if !c.Actions {
		m.endResource(ctx, o, "failed", "The connection no longer allows changes; nothing was sent")
		return
	}
	if err := m.gate(ctx, platform.User{ID: o.byID, Username: o.by}, "cloud.resource.create", "Add "+kindLabel(o.resourceKind)+" "+o.name+" to "+c.Name, nil, false); err != nil {
		m.endResource(ctx, o, "failed", "The change calendar refuses it now: "+err.Error()+"; nothing was sent")
		return
	}
	_, installation, err := m.settings(ctx)
	if err != nil {
		return
	}
	in := ResourceRequest{Kind: o.resourceKind, Name: o.name, Location: o.request["location"], SizeGB: atoi(o.request["sizeGb"]), Server: o.request["server"], PublicKey: o.request["publicKey"], Range: o.request["range"],
		Tags: map[string]string{tagInstall: installation, tagOp: o.id}}
	if t := o.request["templateId"]; t != "" {
		if in.Rules = m.templateRules(ctx, t); in.Rules == nil {
			m.endResource(ctx, o, "failed", "The firewall template is gone; nothing was sent")
			return
		}
	}
	r, err := p.CreateResource(ctx, in)
	if r.ID != "" {
		// Created, though a later step of it may have failed.
		m.keepCreated(ctx, o, r)
	}
	var pe *ProviderError
	switch {
	case err == nil:
		m.endResource(ctx, o, "done", "")
	case errors.As(err, &pe) && pe.Definite, r.ID != "":
		m.endResource(ctx, o, "failed", err.Error())
	default:
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET state='sent',message=$2 WHERE id::text=$1 AND state='sending'`, o.id, clip(err.Error(), 300))
	}
}

// keepCreated records what a create made, so it is WeManageIt's own from
// the start and counts in the rails.
func (m *Module) keepCreated(ctx context.Context, o resourceRow, r Resource) {
	tags, _ := json.Marshal(r.Tags)
	prices := map[string]int64{priceVolumeGB: m.unitPrice(ctx, m.DB, o.provider, priceVolumeGB)}
	now := m.now().UTC()
	_, _ = m.DB.Exec(ctx, `INSERT INTO cloud_resources(id,provider_id,kind,external_id,name,location,detail,size_gb,monthly,attached,in_use,status,tags,origin,purpose,server_id,first_seen,unused_since,seen_at)
 VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'created',$14,NULLIF($15,'')::uuid,$16,CASE WHEN $11 THEN NULL ELSE $16::timestamptz END,$16)
 ON CONFLICT(provider_id,kind,external_id) DO UPDATE SET origin='created',purpose=EXCLUDED.purpose,gone_at=NULL`,
		platform.ID(), o.provider, r.Kind, r.ID, r.Name, r.Location, r.Detail, r.SizeGB, monthlyOf(r, prices), r.Attached, r.InUse, r.Status, tags, o.request["purpose"], o.request["serverId"], now)
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET resource_id=(SELECT id FROM cloud_resources WHERE provider_id::text=$2 AND kind=$3 AND external_id=$4) WHERE id::text=$1`, o.id, o.provider, r.Kind, r.ID)
}

// runDelete deletes one resource after reading the account again: it must
// still be the one asked about, unused and unprotected.
func (m *Module) runDelete(ctx context.Context, p Provider, c Connection, o resourceRow) {
	refuse := func(why string) { m.endResource(ctx, o, "failed", why+"; nothing was deleted") }
	if o.attempts > 3 {
		m.endResource(ctx, o, "failed", "The provider did not confirm the delete after three tries. Check the provider account")
		return
	}
	x, err := m.resource(ctx, o.resource)
	if err != nil {
		m.endResource(ctx, o, "done", "It is no longer in the account")
		return
	}
	if why := deletable(x, c); why != "" {
		refuse(why)
		return
	}
	if x.ExternalID != o.request["externalId"] || (o.origin == "retention") != (x.Origin == "created" && x.Purpose == "schedule") && o.origin == "retention" {
		refuse("Its record changed since this was asked for")
		return
	}
	var sent int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_resource_operations WHERE provider_id::text=$1 AND kind='delete' AND id::text<>$2 AND state IN ('sending','sent','done') AND sent_at > $3`, o.provider, o.id, m.now().UTC().Add(-time.Hour)).Scan(&sent)
	if sent >= resourceCap {
		refuse(fmt.Sprintf("At most %d are deleted on a connection in an hour", resourceCap))
		return
	}
	if err := m.gate(ctx, platform.User{ID: o.byID, Username: o.by}, "cloud.resource.delete", "Delete "+kindLabel(o.resourceKind)+" "+o.name+" from "+c.Name, nil, o.origin == "retention"); err != nil {
		refuse("The change calendar refuses it now: " + err.Error())
		return
	}
	later := func(err error) {
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET state='sent',message=$2 WHERE id::text=$1 AND state='sending'`, o.id, clip(err.Error(), 300))
	}
	// Past the performance layer: what the account holds right now.
	list, err := p.Resources(fresh(ctx))
	if err != nil {
		later(err)
		return
	}
	var now *Resource
	for i := range list {
		if list[i].Kind == o.resourceKind && list[i].ID == x.ExternalID {
			now = &list[i]
		}
	}
	switch {
	case now == nil:
		m.gone(ctx, x.ID)
		m.endResource(ctx, o, "done", "The provider no longer has it")
		return
	case now.InUse:
		refuse("It is in use now")
		return
	case now.Protected:
		refuse("The provider protects it now")
		return
	case firstNonEmpty(now.Name, now.ID) != o.request["name"]:
		refuse("Its name changed since this was asked for")
		return
	}
	if err := p.DeleteResource(ctx, x.Kind, x.ExternalID); err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) && pe.Definite {
			m.endResource(ctx, o, "failed", err.Error())
			return
		}
		later(err)
		return
	}
	m.gone(ctx, x.ID)
	m.endResource(ctx, o, "done", "")
}

func (m *Module) gone(ctx context.Context, id string) {
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_resources SET gone_at=$2 WHERE id::text=$1`, id, m.now().UTC())
}

// pruneSnapshots asks to delete the oldest scheduled snapshots beyond the
// number a server keeps. Only WeManageIt's own scheduled snapshots, proved
// by the operation that took them, are ever chosen, and never the newest.
func (m *Module) pruneSnapshots(ctx context.Context, now time.Time) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,provider_id::text,external_id,name,location FROM (SELECT r.*,row_number() OVER (PARTITION BY r.server_id ORDER BY r.provider_created DESC NULLS LAST,r.id) AS n,s.snapshot_keep
 FROM cloud_resources r JOIN cloud_servers s ON s.id=r.server_id JOIN cloud_providers p ON p.id=r.provider_id
 WHERE r.kind='snapshot' AND r.origin='created' AND r.purpose='schedule' AND r.gone_at IS NULL AND r.status='available' AND NOT r.protected AND p.destroy AND p.archived_at IS NULL AND s.snapshot_hours>0) x
 WHERE n>GREATEST(snapshot_keep,1) AND NOT EXISTS(SELECT 1 FROM cloud_resource_operations o WHERE o.resource_id=x.id AND (o.state IN ('approval','queued','sending','sent') OR o.created_at>$1)) LIMIT 10`, now.Add(-24*time.Hour))
	if err != nil {
		return
	}
	type old struct{ id, provider, ext, name, location string }
	var list []old
	for rows.Next() {
		var x old
		if rows.Scan(&x.id, &x.provider, &x.ext, &x.name, &x.location) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		raw, _ := json.Marshal(map[string]string{"name": firstNonEmpty(x.name, x.ext), "externalId": x.ext, "location": x.location})
		_, _ = m.DB.Exec(ctx, `INSERT INTO cloud_resource_operations(id,provider_id,resource_id,kind,resource_kind,name,origin,state,request,requested_by,requested_by_id,created_at) VALUES($1::uuid,$2::uuid,$3::uuid,'delete','snapshot',$4,'retention','queued',$5,$6,$7,$8)`,
			platform.ID(), x.provider, x.id, firstNonEmpty(x.name, x.ext), raw, automatic.Username, automatic.ID, now)
	}
}

// fresh reads past the performance layer.
func fresh(ctx context.Context) context.Context { return perfcache.Fresh(ctx) }
