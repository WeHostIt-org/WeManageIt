package ipam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// most is how many objects of one kind a tenant may have.
const most = 50000

// access is what the caller reads and changes, as sites (with the sites in
// them) and networks per level.
type access struct {
	all, reads bool
	levels     map[string]*reach
}

type reach struct {
	sites, vrfs, nets []string
}

func (m *Module) access(ctx context.Context, u platform.User) (*access, error) {
	g := Grants{All: u.Role == "admin", Reads: true}
	if m.GrantsFor != nil {
		g = m.GrantsFor(ctx, u)
	}
	a := &access{all: g.All, reads: g.All || g.Reads, levels: map[string]*reach{}}
	if a.all || g.Permit == nil {
		return a, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(vrf_id::text,''),prefix::text FROM ipam_prefixes WHERE tenant_id=$1`, int64(tenant.Of(ctx)))
	if err != nil {
		return nil, err
	}
	type net struct{ ID, VRF, Prefix string }
	nets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[net])
	if err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,'') FROM ipam_sites WHERE tenant_id=$1`, int64(tenant.Of(ctx)))
	if err != nil {
		return nil, err
	}
	type site struct{ ID, Parent string }
	sites, err := pgx.CollectRows(rows, pgx.RowToStructByPos[site])
	if err != nil {
		return nil, err
	}
	for _, level := range []string{"read", "execute", "write"} {
		r := &reach{sites: []string{}, vrfs: []string{}, nets: []string{}}
		for _, n := range nets {
			if g.Permit("prefix", n.ID, level) {
				r.vrfs, r.nets = append(r.vrfs, n.VRF), append(r.nets, n.Prefix)
			}
		}
		in := map[string]bool{}
		for _, s := range sites {
			if g.Permit("site", s.ID, level) {
				in[s.ID] = true
			}
		}
		for grew := len(in) > 0; grew; {
			grew = false
			for _, s := range sites {
				if in[s.Parent] && !in[s.ID] {
					in[s.ID], grew = true, true
				}
			}
		}
		for id := range in {
			r.sites = append(r.sites, id)
		}
		a.levels[level] = r
	}
	return a, nil
}

// querier is a pool or transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// allows decides one row at a level.
func (a *access) allows(ctx context.Context, q querier, k Kind, id, level string) (bool, error) {
	if a.all || level == "read" && a.reads {
		return true, nil
	}
	r := a.levels[level]
	if r == nil || len(r.sites)+len(r.nets) == 0 {
		return false, nil
	}
	var ok bool
	err := q.QueryRow(ctx, `SELECT COALESCE(`+scopeSQL(k, "$3", "$4", "$5")+`,false) FROM `+k.table+` t WHERE t.id=$1::uuid AND t.tenant_id=$2 AND `+scopeArgs, id, int64(tenant.Of(ctx)), r.sites, r.vrfs, r.nets).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// scopeArgs gives the three scope parameters a type when a kind's condition
// uses only some of them.
const scopeArgs = `($3::text[] IS NOT NULL AND $4::text[] IS NOT NULL AND $5::text[] IS NOT NULL)`

// row is an object as the database has it.
type row map[string]any

func (r row) str(col string) string { s, _ := r[col].(string); return s }

func stamp(v any) *time.Time {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

func (k Kind) object(r row) Object {
	o := Object{ID: r.str("id"), Kind: k.Key, Name: r.str("name"), Values: map[string]any{}, Refs: map[string]Ref{}, Description: r.str("description"),
		Tags: []string{}, Fields: map[string]string{}, Source: r.str("source"), LastSeen: stamp(r["last_seen"]), UpdatedBy: r.str("updated_by"), ReservedUntil: stamp(r["reserved_until"])}
	if v, ok := r["version"].(float64); ok {
		o.Version = int(v)
	}
	if t := stamp(r["updated_at"]); t != nil {
		o.UpdatedAt = *t
	}
	if list, ok := r["tags"].([]any); ok {
		for _, t := range list {
			if s, ok := t.(string); ok {
				o.Tags = append(o.Tags, s)
			}
		}
	}
	if list, ok := r["fields"].(map[string]any); ok {
		for f, v := range list {
			if s, ok := v.(string); ok {
				o.Fields[f] = s
			}
		}
	}
	for _, f := range k.Fields {
		o.Values[f.Key] = r[f.col]
	}
	if o.Name == "" {
		o.Name = k.Singular
	}
	return o
}

// Query narrows a list.
type Query struct {
	Q      string
	Tag    string
	Status string
	// Within keeps prefixes, ranges and addresses in a network.
	Within string
	// Refs keep objects whose field names an object.
	Refs          map[string]string
	Limit, Offset int
}

// Page is a part of a list.
type Page struct {
	Items []Object `json:"items"`
	Total int      `json:"total"`
}

func (m *Module) list(ctx context.Context, a *access, k Kind, in Query) (Page, error) {
	out := Page{Items: []Object{}}
	args := []any{int64(tenant.Of(ctx))}
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	where := []string{"t.tenant_id=$1"}
	if !a.reads {
		r := a.levels["read"]
		if r == nil || len(r.sites)+len(r.nets) == 0 {
			return out, nil
		}
		where = append(where, `COALESCE(`+scopeSQL(k, arg(r.sites), arg(r.vrfs), arg(r.nets))+`,false)`)
		where = append(where, fmt.Sprintf(`$%d::text[] IS NOT NULL AND $%d::text[] IS NOT NULL AND $%d::text[] IS NOT NULL`, len(args)-2, len(args)-1, len(args)))
	}
	if q := strings.TrimSpace(in.Q); q != "" {
		if len(q) > 200 || control(q, false) {
			return out, bad("Search for at most 200 characters")
		}
		like := arg("%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%")
		cols := []string{"t.name ILIKE " + like, "t.description ILIKE " + like, "array_to_string(t.tags,' ') ILIKE " + like, "t.fields::text ILIKE " + like}
		for _, f := range k.Fields {
			switch f.Type {
			case "text", "dns", "ip", "cidr", "choice", "mac":
				if f.col != "name" {
					cols = append(cols, "t."+f.col+"::text ILIKE "+like)
				}
			case "number":
				cols = append(cols, "t."+f.col+"::text="+arg(q))
			}
			if f.Type == "mac" {
				if mac, err := ParseMAC(q); err == nil {
					cols = append(cols, "t."+f.col+"="+arg(mac))
				}
			}
			if f.Type == "ip" || f.Type == "cidr" {
				if ip, err := ParseAddress(q); err == nil {
					cols = append(cols, "t."+f.col+">>="+arg(ip.String())+"::inet")
				}
			}
		}
		where = append(where, "("+strings.Join(cols, " OR ")+")")
	}
	if in.Tag != "" {
		where = append(where, arg(in.Tag)+"=ANY(t.tags)")
	}
	if in.Status != "" {
		if _, ok := k.field("status"); !ok {
			return out, bad("%s have no status", k.Label)
		}
		where = append(where, "t.status="+arg(in.Status))
	}
	if in.Within != "" {
		p, err := ParseNetwork(in.Within)
		if err != nil {
			return out, bad("%s", err)
		}
		switch k.Key {
		case kindPrefixes:
			where = append(where, "t.prefix<<="+arg(p.String())+"::cidr")
		case kindAddresses:
			where = append(where, "t.address<<="+arg(p.String())+"::cidr")
		case kindRanges:
			where = append(where, "t.start_ip<<="+arg(p.String())+"::cidr")
		default:
			return out, bad("%s are not in a network", k.Label)
		}
	}
	for key, id := range in.Refs {
		f, ok := k.field(key)
		if !ok || f.Type != "ref" {
			return out, bad("%s cannot be narrowed by %s", k.Label, key)
		}
		if id == "none" {
			where = append(where, "t."+f.col+" IS NULL")
			continue
		}
		if !uuidPattern.MatchString(id) {
			return out, bad("%s must be an ID", f.Label)
		}
		where = append(where, "t."+f.col+"="+arg(id)+"::uuid")
	}
	cond := strings.Join(where, " AND ")
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM `+k.table+` t WHERE `+cond, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	in.Limit = min(max(in.Limit, 1), 1000)
	rows, err := read(ctx, m.DB, `SELECT to_jsonb(t) FROM `+k.table+` t WHERE `+cond+` ORDER BY `+k.order+fmt.Sprintf(` LIMIT %d OFFSET %d`, in.Limit, max(in.Offset, 0)), args...)
	if err != nil {
		return out, err
	}
	out.Items, err = m.objects(ctx, m.DB, a, k, rows)
	return out, err
}

func read(ctx context.Context, q querier, sql string, args ...any) ([]row, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	raw, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	out := make([]row, 0, len(raw))
	for _, b := range raw {
		var r row
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// objects shapes rows, names what they refer to and says which of them the
// caller may change.
func (m *Module) objects(ctx context.Context, q querier, a *access, k Kind, rows []row) ([]Object, error) {
	out := make([]Object, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, k.object(r))
		ids = append(ids, r.str("id"))
	}
	for _, f := range k.Fields {
		if f.Type != "ref" {
			continue
		}
		want := []string{}
		for _, o := range out {
			if id, _ := o.Values[f.Key].(string); id != "" {
				want = append(want, id)
			}
		}
		if len(want) == 0 {
			continue
		}
		names, err := m.names(ctx, q, a, f.Ref, want)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if id, _ := out[i].Values[f.Key].(string); id != "" {
				if n, ok := names[id]; ok {
					out[i].Refs[f.Key] = Ref{ID: id, Name: n}
				}
			}
		}
	}
	may, err := m.within(ctx, q, a, k, ids, "write")
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].CanWrite = may[out[i].ID]
	}
	return out, nil
}

// within finds which rows the caller holds a level on.
func (m *Module) within(ctx context.Context, q querier, a *access, k Kind, ids []string, level string) (map[string]bool, error) {
	out := map[string]bool{}
	if a.all || level == "read" && a.reads {
		for _, id := range ids {
			out[id] = true
		}
		return out, nil
	}
	r := a.levels[level]
	if r == nil || len(ids) == 0 || len(r.sites)+len(r.nets) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT t.id::text FROM `+k.table+` t WHERE t.id::text=ANY($1) AND t.tenant_id=$2 AND `+scopeArgs+` AND COALESCE(`+scopeSQL(k, "$3", "$4", "$5")+`,false)`,
		ids, int64(tenant.Of(ctx)), r.sites, r.vrfs, r.nets)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range list {
		out[id] = true
	}
	return out, err
}

// names reads the names of objects; one the caller may not read is Hidden.
// An interface is named with its device.
func (m *Module) names(ctx context.Context, q querier, a *access, key string, ids []string) (map[string]string, error) {
	k, _ := kindOf(key)
	name := "t.name"
	switch key {
	case kindInterfaces:
		name = "(SELECT d.name FROM ipam_devices d WHERE d.id=t.device_id)||' '||t.name"
	case kindVLANs:
		name = "t.vid||' '||t.name"
	}
	may, err := m.within(ctx, q, a, k, ids, "read")
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT t.id::text,`+name+` FROM `+k.table+` t WHERE t.id::text=ANY($1) AND t.tenant_id=$2`, ids, int64(tenant.Of(ctx)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, n string
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		if !may[id] {
			n = "Hidden"
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (m *Module) get(ctx context.Context, q querier, a *access, k Kind, id string) (Object, error) {
	if !uuidPattern.MatchString(id) {
		return Object{}, errMissing
	}
	ok, err := a.allows(ctx, q, k, id, "read")
	if err != nil {
		return Object{}, err
	}
	if !ok {
		return Object{}, errMissing
	}
	rows, err := read(ctx, q, `SELECT to_jsonb(t) FROM `+k.table+` t WHERE t.id=$1::uuid AND t.tenant_id=$2`, id, int64(tenant.Of(ctx)))
	if err != nil {
		return Object{}, err
	}
	if len(rows) == 0 {
		return Object{}, errMissing
	}
	list, err := m.objects(ctx, q, a, k, rows)
	if err != nil {
		return Object{}, err
	}
	return list[0], nil
}

// lock makes changes to one tenant's network inventory follow one another, so
// two reservations never take the same address.
func lock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('wmi.ipam:'||$1::text,0))`, tenant.Of(ctx).String())
	return err
}

// writer is who a change is made for.
type writer struct {
	name   string
	source string
	access *access
	// seen marks what discovery or a provider reported just now.
	seen *time.Time
	// environment is the Server a device stands for.
	environment string
	// key and until are a reservation's.
	key   string
	until *time.Time
}

// save creates an object, or changes the one with id. It returns the object
// before and after.
func (m *Module) save(ctx context.Context, tx pgx.Tx, w writer, k Kind, id string, in Input) (before, after *Object, err error) {
	if err = in.check(); err != nil {
		return nil, nil, bad("%s", err)
	}
	for key := range in.Values {
		if _, ok := k.field(key); !ok {
			return nil, nil, bad("%s have no field %q", k.Label, key)
		}
	}
	vals := map[string]any{}
	for _, f := range k.Fields {
		v, err := f.value(in.Values[f.Key])
		if err != nil {
			return nil, nil, bad("%s", err)
		}
		vals[f.Key] = v
	}
	t := int64(tenant.Of(ctx))
	if id != "" {
		old, err := m.get(ctx, tx, w.access, k, id)
		if err != nil {
			return nil, nil, err
		}
		if ok, err := w.access.allows(ctx, tx, k, id, "write"); err != nil {
			return nil, nil, err
		} else if !ok {
			return nil, nil, errRefused
		}
		if in.Version != old.Version {
			return nil, nil, clash("%s changed since you opened it. Load it again and repeat your change", old.Name)
		}
		before = &old
	}
	for _, f := range k.Fields {
		if f.Type != "ref" || vals[f.Key] == nil {
			continue
		}
		rk, _ := kindOf(f.Ref)
		// The database checks references without looking at the tenant, so
		// they are looked up here first.
		if ok, err := w.access.allows(ctx, tx, rk, vals[f.Key].(string), "read"); err != nil {
			return nil, nil, err
		} else if !ok {
			return nil, nil, bad("%s was not found", f.Label)
		}
		var there bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+rk.table+` WHERE id=$1::uuid AND tenant_id=$2)`, vals[f.Key], t).Scan(&there); err != nil {
			return nil, nil, err
		}
		if !there {
			return nil, nil, bad("%s was not found", f.Label)
		}
	}
	if id == "" {
		var n int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM `+k.table+` WHERE tenant_id=$1 LIMIT $2) x`, t, most).Scan(&n); err != nil {
			return nil, nil, err
		}
		if n >= most {
			return nil, nil, clash("There may be at most %d %s", most, strings.ToLower(k.Label))
		}
		id = platform.ID()
	}
	if err = m.rules(ctx, tx, k, id, vals, before, w); err != nil {
		return nil, nil, err
	}

	cols := []string{}
	args := []any{id, t}
	set := func(col, cast string, v any) {
		args = append(args, v)
		cols = append(cols, col+"=$"+fmt.Sprint(len(args))+cast)
	}
	named := false
	for _, f := range k.Fields {
		cast := map[string]string{"ref": "::uuid", "cidr": "::cidr", "ip": "::inet"}[f.Type]
		set(f.col, cast, vals[f.Key])
		named = named || f.col == "name"
	}
	if !named {
		name := ""
		switch k.Key {
		case kindPrefixes:
			name = vals["prefix"].(string)
		case kindAddresses:
			name = vals["address"].(string)
		case kindRanges:
			name = vals["start"].(string) + " - " + vals["end"].(string)
		}
		set("name", "", name)
	}
	extra, _ := json.Marshal(in.Fields)
	set("description", "", in.Description)
	set("tags", "", in.Tags)
	set("fields", "::jsonb", string(extra))
	set("updated_by", "", w.name)
	set("updated_at", "", m.now())
	if w.seen != nil {
		set("last_seen", "", *w.seen)
	}
	if w.environment != "" {
		set("environment_id", "::uuid", w.environment)
	}
	if before == nil {
		set("source", "", w.source)
		if w.key != "" {
			set("reserve_key", "", w.key)
			set("reserved_until", "", w.until)
		}
		names, marks := []string{"id", "tenant_id"}, []string{"$1::uuid", "$2"}
		for _, c := range cols {
			n, v, _ := strings.Cut(c, "=")
			names, marks = append(names, n), append(marks, v)
		}
		_, err = tx.Exec(ctx, `INSERT INTO `+k.table+`(`+strings.Join(names, ",")+`) VALUES(`+strings.Join(marks, ",")+`)`, args...)
	} else {
		if _, ok := before.Values["status"]; ok && (k.Key == kindAddresses || k.Key == kindPrefixes) && vals["status"] != "reserved" {
			cols = append(cols, "reserved_until=NULL")
		}
		_, err = tx.Exec(ctx, `UPDATE `+k.table+` SET `+strings.Join(cols, ",")+`,version=version+1 WHERE id=$1::uuid AND tenant_id=$2`, args...)
	}
	if err != nil {
		return nil, nil, saveError(k, err)
	}
	// A person with rights on some prefixes or sites only must still hold
	// them on what they saved.
	if ok, err := w.access.allows(ctx, tx, k, id, "write"); err != nil {
		return nil, nil, err
	} else if !ok {
		return nil, nil, errRefused
	}
	o, err := m.get(ctx, tx, &access{all: true, reads: true}, k, id)
	if err != nil {
		return nil, nil, err
	}
	return before, &o, nil
}

func saveError(k Kind, err error) error {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return err
	}
	switch pe.Code {
	case "23505":
		switch pe.ConstraintName {
		case "ipam_prefixes_one":
			return clash("This prefix is already in the routing domain")
		case "ipam_addresses_one":
			return clash("This address is already in the routing domain")
		case "ipam_vlans_vid":
			return clash("This VLAN number is already used in the group")
		case "ipam_devices_tag":
			return clash("Another device has this asset tag")
		case "ipam_cables_a_id_key", "ipam_cables_b_id_key":
			return clash("One of the interfaces already has a cable")
		}
		return clash("There is already a %s with this name", strings.ToLower(k.Singular))
	case "23514":
		return bad("The values do not fit together")
	}
	return err
}

// rules checks what one kind asks beyond its fields.
func (m *Module) rules(ctx context.Context, tx pgx.Tx, k Kind, id string, v map[string]any, before *Object, w writer) error {
	t := int64(tenant.Of(ctx))
	has := func(sql string, args ...any) (string, error) {
		var name string
		err := tx.QueryRow(ctx, sql, args...).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return name, err
	}
	switch k.Key {
	case kindSites:
		if v["parent"] != nil {
			loop, err := has(`WITH RECURSIVE up AS (SELECT id,parent_id,1 AS n FROM ipam_sites WHERE id=$1::uuid AND tenant_id=$3 UNION ALL SELECT s.id,s.parent_id,up.n+1 FROM ipam_sites s JOIN up ON s.id=up.parent_id WHERE up.n<50)
 SELECT 'loop' FROM up WHERE id=$2::uuid OR n>=20 LIMIT 1`, v["parent"], id, t)
			if err != nil {
				return err
			}
			if loop != "" {
				return bad("A site cannot be inside itself, or more than 20 sites deep")
			}
		}
	case kindRacks:
		name, err := has(`SELECT name FROM ipam_devices WHERE rack_id=$1::uuid AND unit+height-1>$2 AND tenant_id=$3 LIMIT 1`, id, v["units"], t)
		if err != nil {
			return err
		}
		if name != "" {
			return clash("%s would no longer fit in the rack", name)
		}
	case kindDevices:
		if v["rack"] == nil {
			if v["unit"] != nil {
				return bad("Choose the rack the unit is in")
			}
			return nil
		}
		var units int
		var site string
		if err := tx.QueryRow(ctx, `SELECT units,site_id::text FROM ipam_racks WHERE id=$1::uuid AND tenant_id=$2`, v["rack"], t).Scan(&units, &site); err != nil {
			return err
		}
		v["site"] = site
		if v["unit"] == nil {
			return nil
		}
		low, high := v["unit"].(int), v["unit"].(int)+v["height"].(int)-1
		if high > units {
			return bad("The rack has %d units", units)
		}
		name, err := has(`SELECT name FROM ipam_devices WHERE rack_id=$1::uuid AND id<>$2::uuid AND unit IS NOT NULL AND unit<=$4 AND unit+height-1>=$3 AND (face='both' OR $5='both' OR face=$5) AND status<>'retired' AND tenant_id=$6 LIMIT 1`,
			v["rack"], id, low, high, v["face"], t)
		if err != nil {
			return err
		}
		if name != "" && v["status"] != "retired" {
			return clash("%s is already in these units", name)
		}
	case kindCables:
		if v["a"] == v["b"] {
			return bad("A cable joins two different interfaces")
		}
		name, err := has(`SELECT 'taken' FROM ipam_cables WHERE id<>$1::uuid AND (a_id IN ($2::uuid,$3::uuid) OR b_id IN ($2::uuid,$3::uuid)) LIMIT 1`, id, v["a"], v["b"])
		if err != nil {
			return err
		}
		if name != "" {
			return clash("One of the interfaces already has a cable")
		}
	case kindRanges:
		lo, hi := netip.MustParseAddr(v["start"].(string)), netip.MustParseAddr(v["end"].(string))
		if lo.BitLen() != hi.BitLen() || hi.Less(lo) {
			return bad("The last address must follow the first, in the same family")
		}
		name, err := has(`SELECT name FROM ipam_ranges WHERE id<>$1::uuid AND tenant_id=$2 AND vrf_id IS NOT DISTINCT FROM $3::uuid AND family(start_ip)=family($4::inet) AND start_ip<=$5::inet AND end_ip>=$4::inet LIMIT 1`,
			id, t, v["routingDomain"], v["start"], v["end"])
		if err != nil {
			return err
		}
		if name != "" {
			return clash("It overlaps the range %s", name)
		}
	case kindPrefixes:
		if w.access.all || before != nil && before.Values["prefix"] == v["prefix"] && same(before.Values["routingDomain"], v["routingDomain"]) {
			return nil
		}
		// Someone with rights on some prefixes only adds networks inside
		// those: a wider one would give them everything in it.
		parent, err := has(`SELECT id::text FROM ipam_prefixes WHERE tenant_id=$1 AND id<>$2::uuid AND vrf_id IS NOT DISTINCT FROM $3::uuid AND prefix>>$4::cidr ORDER BY masklen(prefix) DESC LIMIT 1`, t, id, v["routingDomain"], v["prefix"])
		if err != nil {
			return err
		}
		if parent == "" {
			return errRefused
		}
		ok, err := w.access.allows(ctx, tx, k, parent, "write")
		if err != nil {
			return err
		}
		if !ok {
			return errRefused
		}
	}
	return nil
}

func same(a, b any) bool {
	x, _ := a.(string)
	y, _ := b.(string)
	return x == y
}

// effects are what deleting an object does to those that name it, by the
// kind and column that does.
var effects = map[string]string{"racks.site_id": "removed", "interfaces.device_id": "removed", "cables.a_id": "removed", "cables.b_id": "removed", "power-feeds.rack_id": "removed",
	"prefixes.vrf_id": "blocks", "ranges.vrf_id": "blocks", "addresses.vrf_id": "blocks"}

// dependants lists what names an object, at most 200.
func (m *Module) dependants(ctx context.Context, q querier, a *access, k Kind, o Object) ([]Dependant, error) {
	out := []Dependant{}
	t := int64(tenant.Of(ctx))
	for _, other := range kinds {
		for _, f := range other.Fields {
			if f.Type != "ref" || f.Ref != k.Key {
				continue
			}
			effect := effects[other.Key+"."+f.col]
			if effect == "" {
				effect = "unlinked"
			}
			rows, err := q.Query(ctx, `SELECT id::text FROM `+other.table+` WHERE `+f.col+`=$1::uuid AND tenant_id=$2 LIMIT 100`, o.ID, t)
			if err != nil {
				return nil, err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return nil, err
			}
			names, err := m.names(ctx, q, a, other.Key, ids)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				if len(out) < 200 {
					out = append(out, Dependant{Kind: other.Key, ID: id, Name: names[id], Effect: effect})
				}
			}
		}
	}
	nets := []netip.Prefix{}
	switch k.Key {
	case kindPrefixes:
		p, err := netip.ParsePrefix(o.Values["prefix"].(string))
		if err != nil {
			return nil, err
		}
		nets = append(nets, p)
		vrf, _ := o.Values["routingDomain"].(string)
		for _, inner := range []string{kindPrefixes, kindAddresses} {
			ik, _ := kindOf(inner)
			col := map[string]string{kindPrefixes: "prefix", kindAddresses: "address"}[inner]
			rows, err := q.Query(ctx, `SELECT id::text,name FROM `+ik.table+` WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2 AND `+col+`<<=$3::cidr AND id<>$4::uuid ORDER BY `+col+` LIMIT 50`, t, vrf, p.String(), o.ID)
			if err != nil {
				return nil, err
			}
			list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(list))
			for _, x := range list {
				ids = append(ids, x.ID)
			}
			names, err := m.names(ctx, q, a, inner, ids)
			if err != nil {
				return nil, err
			}
			for _, x := range list {
				out = append(out, Dependant{Kind: inner, ID: x.ID, Name: names[x.ID], Effect: "kept"})
			}
		}
	case kindAddresses:
		if ip, err := netip.ParseAddr(o.Values["address"].(string)); err == nil {
			nets = append(nets, netip.PrefixFrom(ip, ip.BitLen()))
		}
		if name, _ := o.Values["dnsName"].(string); name != "" {
			out = append(out, Dependant{Kind: "dns-record", Name: name, Effect: "kept"})
		}
	}
	if len(nets) > 0 && m.Used != nil && tenant.Of(ctx) == tenant.Platform && a.all {
		used, err := m.Used(ctx, nets)
		if err != nil {
			return nil, err
		}
		out = append(out, used...)
	}
	return out, nil
}

// remove deletes an object. With dependants, confirm must be its name.
func (m *Module) remove(ctx context.Context, tx pgx.Tx, a *access, k Kind, id, confirm string) (Object, []Dependant, error) {
	o, err := m.get(ctx, tx, a, k, id)
	if err != nil {
		return o, nil, err
	}
	if ok, err := a.allows(ctx, tx, k, id, "write"); err != nil {
		return o, nil, err
	} else if !ok {
		return o, nil, errRefused
	}
	uses, err := m.dependants(ctx, tx, a, k, o)
	if err != nil {
		return o, nil, err
	}
	if slices.ContainsFunc(uses, func(d Dependant) bool { return d.Effect == "blocks" }) {
		return o, uses, &problem{status: 409, text: o.Name + " still holds prefixes, ranges or addresses. Move or delete them first", uses: uses}
	}
	if len(uses) > 0 && confirm != o.Name {
		return o, uses, &problem{status: 409, text: "Other things name " + o.Name + ". Confirm with its name to delete it", uses: uses}
	}
	_, err = tx.Exec(ctx, `DELETE FROM `+k.table+` WHERE id=$1::uuid AND tenant_id=$2`, id, int64(tenant.Of(ctx)))
	return o, uses, err
}

// record is an object as the audit log keeps it.
func record(o *Object) any {
	if o == nil {
		return nil
	}
	v := map[string]any{"name": o.Name}
	for key, x := range o.Values {
		if r, ok := o.Refs[key]; ok {
			x = r.Name
		}
		if x != nil && x != "" && !(reflect.ValueOf(x).Kind() == reflect.Bool && x == false) {
			v[key] = x
		}
	}
	if o.Description != "" {
		v["description"] = o.Description
	}
	if len(o.Tags) > 0 {
		v["tags"] = o.Tags
	}
	if len(o.Fields) > 0 {
		v["fields"] = o.Fields
	}
	return v
}

// audit writes an entry with the change on the platform. In a tenant, whose
// work cannot write the audit log, it goes to the tenant's trail and the
// platform's just before the change is kept.
func (m *Module) audit(ctx context.Context, tx pgx.Tx, e platform.AuditEntry, before, after any) error {
	if before != nil || after != nil {
		e.Details = map[string]any{"before": before, "after": after}
	}
	if t := tenant.Of(ctx); t != tenant.Platform {
		if m.TenantAudit == nil {
			return errors.New("a tenant's change cannot be audited")
		}
		return m.TenantAudit(ctx, t, e)
	}
	return platform.WriteAudit(ctx, tx, e)
}
