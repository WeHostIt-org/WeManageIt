package ipam

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Register adds the routes. The API contract asks for any signed-in person;
// what they may read and change is decided per object here (access).
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ipam/kinds", m.serveKinds)
	mux.HandleFunc("GET /api/ipam/objects/{kind}", m.serveList)
	mux.HandleFunc("POST /api/ipam/objects/{kind}", m.serveSave)
	mux.HandleFunc("GET /api/ipam/objects/{kind}/{id}", m.serveOne)
	mux.HandleFunc("PUT /api/ipam/objects/{kind}/{id}", m.serveSave)
	mux.HandleFunc("DELETE /api/ipam/objects/{kind}/{id}", m.serveDelete)
	mux.HandleFunc("GET /api/ipam/objects/{kind}/{id}/dependants", m.serveDependants)
	mux.HandleFunc("GET /api/ipam/tree", m.serveTree)
	mux.HandleFunc("GET /api/ipam/search", m.serveSearch)
	mux.HandleFunc("GET /api/ipam/racks/{id}/elevation", m.serveElevation)
	mux.HandleFunc("GET /api/ipam/topology", m.serveTopology)
	mux.HandleFunc("POST /api/ipam/reservations", m.serveReserve)
	mux.HandleFunc("DELETE /api/ipam/reservations", m.serveRelease)
	mux.HandleFunc("GET /api/ipam/export", m.serveExport)
	mux.HandleFunc("POST /api/ipam/import", m.serveImport)
	mux.HandleFunc("GET /api/ipam/discovery", m.serveDiscovery)
	mux.HandleFunc("PUT /api/ipam/settings", m.serveSettings)
	mux.HandleFunc("PUT /api/ipam/sources", m.serveSource)
	mux.HandleFunc("POST /api/ipam/discovery/run", m.serveRun)
	mux.HandleFunc("POST /api/ipam/findings/{id}", m.serveFinding)
	mux.HandleFunc("GET /api/ipam/dns", m.serveDNS)
	mux.HandleFunc("GET /api/ipam/dns/providers", m.serveProviders)
	mux.HandleFunc("GET /api/ipam/dns/drift", m.serveDrift)
	mux.HandleFunc("PUT /api/ipam/dns/zones", m.serveZone)
	mux.HandleFunc("DELETE /api/ipam/dns/zones/{id}", m.serveZoneDelete)
	mux.HandleFunc("POST /api/ipam/dns/changes", m.serveDNSChange)
}

// begin loads the caller's access and the kind in the path.
func (m *Module) begin(w http.ResponseWriter, r *http.Request) (*access, Kind, bool) {
	k := Kind{}
	if key := r.PathValue("kind"); key != "" {
		var ok bool
		if k, ok = kindOf(key); !ok {
			platform.Error(w, 404, "There is no such kind of object")
			return nil, k, false
		}
	}
	a, err := m.access(r.Context(), platform.CurrentUser(r))
	if err != nil {
		answer(w, err)
		return nil, k, false
	}
	return a, k, true
}

// whole lets only someone who manages the whole network inventory pass: for
// discovery, sources and DNS, which are about the platform.
func (m *Module) whole(w http.ResponseWriter, r *http.Request) (*access, bool) {
	a, _, ok := m.begin(w, r)
	if ok && !a.all {
		platform.Error(w, 403, "This needs the Inventory management right")
		return nil, false
	}
	return a, ok
}

func (m *Module) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (m *Module) serveKinds(w http.ResponseWriter, _ *http.Request) { platform.JSON(w, 200, kinds) }

func (m *Module) serveList(w http.ResponseWriter, r *http.Request) {
	a, k, ok := m.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	in := Query{Q: q.Get("q"), Tag: q.Get("tag"), Status: q.Get("status"), Within: q.Get("within"), Refs: map[string]string{}, Limit: 100}
	if v := q.Get("limit"); v != "" {
		in.Limit, _ = strconv.Atoi(v)
	}
	in.Offset, _ = strconv.Atoi(q.Get("offset"))
	for _, f := range k.Fields {
		if v := q.Get(f.Key); f.Type == "ref" && v != "" {
			in.Refs[f.Key] = v
		}
	}
	out, err := m.list(r.Context(), a, k, in)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveOne(w http.ResponseWriter, r *http.Request) {
	a, k, ok := m.begin(w, r)
	if !ok {
		return
	}
	o, err := m.get(r.Context(), m.DB, a, k, r.PathValue("id"))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) serveSave(w http.ResponseWriter, r *http.Request) {
	a, k, ok := m.begin(w, r)
	if !ok {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if id != "" && !uuidPattern.MatchString(id) {
		answer(w, errMissing)
		return
	}
	var saved *Object
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		if err := lock(ctx, tx); err != nil {
			return err
		}
		before, after, err := m.save(ctx, tx, writer{name: platform.CurrentUser(r).Username, source: "manual", access: a}, k, id, in)
		if err != nil {
			return err
		}
		after.CanWrite = true
		saved = after
		action := "create"
		if before != nil {
			action = "update"
		}
		return m.audit(ctx, tx, platform.Entry(r, "ipam."+k.Key+"."+action, after.Name, "success", nil), record(before), record(after))
	})
	if err != nil {
		answer(w, err)
		return
	}
	status := 200
	if id == "" {
		status = 201
	}
	platform.JSON(w, status, saved)
}

func (m *Module) serveDependants(w http.ResponseWriter, r *http.Request) {
	a, k, ok := m.begin(w, r)
	if !ok {
		return
	}
	o, err := m.get(r.Context(), m.DB, a, k, r.PathValue("id"))
	var list []Dependant
	if err == nil {
		list, err = m.dependants(r.Context(), m.DB, a, k, o)
	}
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) serveDelete(w http.ResponseWriter, r *http.Request) {
	a, k, ok := m.begin(w, r)
	if !ok {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		if err := lock(ctx, tx); err != nil {
			return err
		}
		o, uses, err := m.remove(ctx, tx, a, k, r.PathValue("id"), r.URL.Query().Get("confirm"))
		if err != nil {
			return err
		}
		before := record(&o).(map[string]any)
		if len(uses) > 0 {
			before["dependants"] = uses
		}
		return m.audit(ctx, tx, platform.Entry(r, "ipam."+k.Key+".delete", o.Name, "success", nil), before, nil)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) serveTree(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	out, err := m.tree(r.Context(), a, r.URL.Query().Get("routingDomain"))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveSearch(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	out, err := m.search(r.Context(), a, r.URL.Query().Get("q"))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveReserve(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	var in ReserveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var out Reservation
	err := m.tx(r.Context(), func(tx pgx.Tx) (err error) {
		out, err = m.reserve(r.Context(), tx, writer{name: platform.CurrentUser(r).Username, access: a}, in, platform.Entry(r, "", "", "success", nil))
		return err
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveRelease(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	n := 0
	err := m.tx(r.Context(), func(tx pgx.Tx) (err error) {
		n, err = m.release(r.Context(), tx, a, r.URL.Query().Get("key"), platform.Entry(r, "", "", "success", nil))
		return err
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, map[string]int{"released": n})
}

func (m *Module) serveExport(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	only := r.URL.Query().Get("kind")
	k, known := kindOf(only)
	if only != "" && !known {
		platform.Error(w, 400, "There is no such kind of object")
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" || format == "csv" && only == "" {
		platform.Error(w, 400, "The format is json, or csv for one kind")
		return
	}
	doc, err := m.document(r.Context(), a, only)
	if err != nil {
		answer(w, err)
		return
	}
	what := only
	if what == "" {
		what = "everything"
	}
	if err := m.tx(r.Context(), func(tx pgx.Tx) error {
		return m.audit(r.Context(), tx, platform.Entry(r, "ipam.export", what, "success", map[string]any{"format": format}), nil, nil)
	}); err != nil {
		answer(w, err)
		return
	}
	name := "network-" + strings.ReplaceAll(what, " ", "-")
	if format == "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		platform.JSON(w, 200, doc)
		return
	}
	b, err := csvOf(k, doc.Objects[only])
	if err != nil {
		answer(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	_, _ = w.Write(b)
}

var errPreview = errors.New("preview")

func (m *Module) serveImport(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	var in ImportInput
	if !platform.DecodeLimit(w, r, &in, 16<<20) {
		return
	}
	var out ImportResult
	err := m.tx(r.Context(), func(tx pgx.Tx) (err error) {
		out, err = m.take(r.Context(), tx, writer{name: platform.CurrentUser(r).Username, access: a}, in, platform.Entry(r, "", "", "success", nil))
		if err == nil && in.Preview {
			return errPreview
		}
		return err
	})
	if err != nil && !errors.Is(err, errPreview) {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// Slot is a device in a rack.
type Slot struct {
	Object
	Unit   int    `json:"unit"`
	Height int    `json:"height"`
	Face   string `json:"face"`
}

// Elevation is a rack with what is in it.
type Elevation struct {
	Rack  Object `json:"rack"`
	Units int    `json:"units"`
	Slots []Slot `json:"slots"`
	// Loose are devices in the rack without a unit, such as power strips.
	Loose []Object `json:"loose"`
	Power []Object `json:"power"`
	// Used is how many units are taken, on either side.
	Used int `json:"used"`
}

func (m *Module) serveElevation(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	rk, _ := kindOf(kindRacks)
	rack, err := m.get(ctx, m.DB, a, rk, r.PathValue("id"))
	if err != nil {
		answer(w, err)
		return
	}
	out := Elevation{Rack: rack, Slots: []Slot{}, Loose: []Object{}}
	units, _ := rack.Values["units"].(float64)
	out.Units = int(units)
	dk, _ := kindOf(kindDevices)
	devices, err := m.list(ctx, a, dk, Query{Refs: map[string]string{"rack": rack.ID}, Limit: 1000})
	if err != nil {
		answer(w, err)
		return
	}
	taken := map[int]bool{}
	for _, d := range devices.Items {
		if d.Values["status"] == "retired" {
			continue
		}
		unit, placed := d.Values["unit"].(float64)
		if !placed {
			out.Loose = append(out.Loose, d)
			continue
		}
		height, _ := d.Values["height"].(float64)
		face, _ := d.Values["face"].(string)
		out.Slots = append(out.Slots, Slot{Object: d, Unit: int(unit), Height: int(height), Face: face})
		for u := int(unit); u < int(unit)+int(height); u++ {
			taken[u] = true
		}
	}
	out.Used = len(taken)
	pk, _ := kindOf(kindPower)
	power, err := m.list(ctx, a, pk, Query{Refs: map[string]string{"rack": rack.ID}, Limit: 100})
	if err != nil {
		answer(w, err)
		return
	}
	out.Power = power.Items
	platform.JSON(w, 200, out)
}

// Node is a device in the topology.
type Node struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Site   string `json:"site"`
	Status string `json:"status"`
}

// Link joins two devices: by a cable, or because one saw the other on the
// same network.
type Link struct {
	A          string `json:"a"`
	B          string `json:"b"`
	AInterface string `json:"aInterface"`
	BInterface string `json:"bInterface"`
	// Kind is cable or seen.
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// Topology is what is connected to what.
type Topology struct {
	Nodes     []Node `json:"nodes"`
	Links     []Link `json:"links"`
	Truncated bool   `json:"truncated"`
}

const mostNodes = 500

func (m *Module) topology(ctx context.Context, a *access, site string) (Topology, error) {
	out := Topology{Nodes: []Node{}, Links: []Link{}}
	dk, _ := kindOf(kindDevices)
	q := Query{Limit: mostNodes, Refs: map[string]string{}}
	if site != "" {
		q.Refs["site"] = site
	}
	page, err := m.list(ctx, a, dk, q)
	if err != nil {
		return out, err
	}
	out.Truncated = page.Total > len(page.Items)
	ids := []string{}
	for _, d := range page.Items {
		n := Node{ID: d.ID, Name: d.Name, Site: d.Refs["site"].Name}
		n.Role, _ = d.Values["role"].(string)
		n.Status, _ = d.Values["status"].(string)
		out.Nodes = append(out.Nodes, n)
		ids = append(ids, d.ID)
	}
	t := int64(tenant.Of(ctx))
	links := func(kind, sql string, args ...any) error {
		rows, err := m.DB.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			l := Link{Kind: kind}
			if err := rows.Scan(&l.A, &l.B, &l.AInterface, &l.BInterface, &l.Label); err != nil {
				return err
			}
			out.Links = append(out.Links, l)
		}
		return rows.Err()
	}
	if err := links("cable", `SELECT x.device_id::text,y.device_id::text,x.name,y.name,c.name FROM ipam_cables c JOIN ipam_interfaces x ON x.id=c.a_id JOIN ipam_interfaces y ON y.id=c.b_id
 WHERE c.tenant_id=$1 AND x.device_id::text=ANY($2) AND y.device_id::text=ANY($2) AND c.status='connected' ORDER BY c.id LIMIT 2000`, t, ids); err != nil {
		return out, err
	}
	if tenant.Of(ctx) == tenant.Platform {
		// Seen by an agent: a neighbour whose hardware address is another
		// device's. A cable between the two says more.
		if err := links("seen", `SELECT DISTINCT ON (LEAST(d.id,y.device_id),GREATEST(d.id,y.device_id)) d.id::text,y.device_id::text,g.interface,y.name,'' FROM ipam_sightings g
 JOIN ipam_devices d ON d.environment_id::text=g.source JOIN ipam_interfaces y ON y.mac=g.mac AND y.tenant_id=1 AND y.device_id<>d.id
 WHERE g.mac<>'' AND g.network IS NULL AND d.id::text=ANY($1) AND y.device_id::text=ANY($1) AND g.last_seen>$2
 AND NOT EXISTS(SELECT 1 FROM ipam_cables c JOIN ipam_interfaces a ON a.id=c.a_id JOIN ipam_interfaces b ON b.id=c.b_id WHERE a.device_id IN (d.id,y.device_id) AND b.device_id IN (d.id,y.device_id))
 ORDER BY LEAST(d.id,y.device_id),GREATEST(d.id,y.device_id),g.last_seen DESC LIMIT 2000`, ids, m.now().Add(-7*24*time.Hour)); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (m *Module) serveTopology(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.begin(w, r)
	if !ok {
		return
	}
	out, err := m.topology(r.Context(), a, r.URL.Query().Get("site"))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// Discovery is what discovery reads and what it found.
type Discovery struct {
	Settings Settings   `json:"settings"`
	RanAt    *time.Time `json:"ranAt"`
	Sources  []Source   `json:"sources"`
	Findings []Finding  `json:"findings"`
}

func (m *Module) discovery(ctx context.Context) (Discovery, error) {
	var out Discovery
	var err error
	if out.Settings, out.RanAt, err = m.settings(ctx); err != nil {
		return out, err
	}
	if out.Sources, err = m.sources(ctx, out.Settings); err != nil {
		return out, err
	}
	out.Findings, err = m.findings(ctx)
	return out, err
}

func (m *Module) serveDiscovery(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.whole(w, r); !ok {
		return
	}
	out, err := m.discovery(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		answer(w, err)
		return
	}
	old, _, err := m.settings(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	if old.ApproveDNS && !in.ApproveDNS && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	err = m.tx(r.Context(), func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `UPDATE ipam_settings SET discovery=$1,cloud=$2,minutes=$3,stale_days=$4,approve_dns=$5,approval_groups=$6,version=version+1,ran_at=NULL WHERE version=$7 RETURNING version`,
			in.Discovery, in.Cloud, in.Minutes, in.StaleDays, in.ApproveDNS, in.ApprovalGroups, in.Version).Scan(&in.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return clash("The settings changed since you opened them. Load them again")
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "ipam.settings", "settings", "success", old, in)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, in)
}

// SourceInput turns a source on or off and says where its addresses belong.
type SourceInput struct {
	Kind            string `json:"kind"`
	Ref             string `json:"ref"`
	Enabled         bool   `json:"enabled"`
	RoutingDomainID string `json:"routingDomainId"`
}

func (m *Module) serveSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var vrf any
	if in.RoutingDomainID != "" {
		if !uuidPattern.MatchString(in.RoutingDomainID) || in.Kind == "agent" {
			answer(w, bad("Name a routing domain by its ID; a Server's is set on its device"))
			return
		}
		vrf = in.RoutingDomainID
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		if vrf != nil {
			var there bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM ipam_vrfs WHERE id=$1::uuid AND tenant_id=1)`, vrf).Scan(&there); err != nil {
				return err
			}
			if !there {
				return bad("The routing domain was not found")
			}
		}
		var name string
		if err := tx.QueryRow(r.Context(), `UPDATE ipam_sources SET enabled=$3,vrf_id=$4::uuid WHERE kind=$1 AND ref=$2 RETURNING name`, in.Kind, in.Ref, in.Enabled, vrf).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "ipam.source", name, "success", nil, in)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) serveRun(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.whole(w, r); !ok {
		return
	}
	// It goes on when the browser leaves, and ends by itself.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer cancel()
	if err := m.discover(ctx, runPause); err != nil {
		answer(w, err)
		return
	}
	platform.Audit(m.DB, r, "ipam.discovery.run", "discovery", "success")
	out, err := m.discovery(ctx)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// FindingInput puts a finding aside, or takes it back.
type FindingInput struct {
	Ignored bool   `json:"ignored"`
	Reason  string `json:"reason"`
}

func (m *Module) serveFinding(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.whole(w, r); !ok {
		return
	}
	var in FindingInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Ignored && in.Reason == "" || len(in.Reason) > 500 || control(in.Reason, true) {
		answer(w, bad("Give a reason of at most 500 characters"))
		return
	}
	if !in.Ignored {
		in.Reason = ""
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		var subject string
		if err := tx.QueryRow(r.Context(), `UPDATE ipam_findings SET ignored=$2,reason=$3,decided_by=$4 WHERE id::text=$1 RETURNING kind||' '||subject`, r.PathValue("id"), in.Ignored, in.Reason, platform.CurrentUser(r).Username).Scan(&subject); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "ipam.finding", subject, "success", nil, in)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// DNS is the zones that follow the plan and the last requests.
type DNS struct {
	Zones   []DNSZone   `json:"zones"`
	Changes []DNSChange `json:"changes"`
	// Approve says whether changes wait for an approval.
	Approve bool `json:"approve"`
}

func (m *Module) serveDNS(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.whole(w, r); !ok {
		return
	}
	var out DNS
	s, _, err := m.settings(r.Context())
	if err == nil {
		out.Approve = s.ApproveDNS
		out.Zones, err = m.zones(r.Context())
	}
	if err == nil {
		out.Changes, err = m.changes(r.Context())
	}
	if err != nil {
		answer(w, err)
		return
	}
	if out.Zones == nil {
		out.Zones = []DNSZone{}
	}
	platform.JSON(w, 200, out)
}

// ProviderZones is a DNS provider with the zones it lists.
type ProviderZones struct {
	Provider
	Zones []Zone `json:"zones"`
	Error string `json:"error"`
}

func (m *Module) serveProviders(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := []ProviderZones{}
	if m.Providers != nil {
		list, err := m.Providers(r.Context())
		if err != nil {
			answer(w, err)
			return
		}
		for _, p := range list {
			if !p.DNS {
				continue
			}
			x := ProviderZones{Provider: p, Zones: []Zone{}}
			zones, err := m.Records(r.Context(), p.ID)
			if err != nil {
				x.Error = clip(err.Error(), 500)
			}
			for _, z := range zones {
				x.Zones = append(x.Zones, Zone{ID: z.ID, Name: bareName(z.Name), Records: []Record{}})
			}
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveDrift(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.whole(w, r); !ok {
		return
	}
	out, err := m.drift(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serveZone(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DNSZone
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.TTL == 0 {
		in.TTL = 3600
	}
	if in.TTL < 60 || in.TTL > 604800 || in.RoutingDomainID != "" && !uuidPattern.MatchString(in.RoutingDomainID) {
		answer(w, bad("A record is kept for 60 to 604,800 seconds"))
		return
	}
	if m.Records == nil {
		answer(w, bad("No plugin that keeps DNS records is installed"))
		return
	}
	zones, err := m.Records(r.Context(), in.Provider)
	if err != nil {
		answer(w, bad("%s", err))
		return
	}
	in.Name = ""
	for _, z := range zones {
		if z.ID == in.Zone {
			in.Name = bareName(z.Name)
		}
	}
	if in.Name == "" || !dnsPattern.MatchString(in.Name) {
		answer(w, bad("The provider does not list this zone"))
		return
	}
	err = m.tx(r.Context(), func(tx pgx.Tx) error {
		var vrf any
		if in.RoutingDomainID != "" {
			vrf = in.RoutingDomainID
			var there bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM ipam_vrfs WHERE id=$1::uuid AND tenant_id=1)`, vrf).Scan(&there); err != nil {
				return err
			}
			if !there {
				return bad("The routing domain was not found")
			}
		}
		if err := tx.QueryRow(r.Context(), `INSERT INTO ipam_zones(id,name,provider,zone,vrf_id,ttl,created_by) VALUES($1::uuid,$2,$3,$4,$5::uuid,$6,$7)
 ON CONFLICT(name) DO UPDATE SET provider=$3,zone=$4,vrf_id=$5::uuid,ttl=$6 RETURNING id::text`, platform.ID(), in.Name, in.Provider, in.Zone, vrf, in.TTL, platform.CurrentUser(r).Username).Scan(&in.ID); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "ipam.dns.zone", in.Name, "success", nil, in)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, in)
}

func (m *Module) serveZoneDelete(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(r.Context(), `DELETE FROM ipam_zones WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "ipam.dns.zone.remove", name, "success", nil, nil)
	})
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// DNSChangeInput names the differences to put right.
type DNSChangeInput struct {
	Records []string `json:"records"`
}

func (m *Module) serveDNSChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DNSChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, _, err := m.settings(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	if !s.ApproveDNS && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	out, err := m.request(r.Context(), platform.CurrentUser(r), s, in.Records, platform.Entry(r, "", "", "success", nil))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}
