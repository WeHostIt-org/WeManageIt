package ipam

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ExportFormat marks a document this module wrote.
const ExportFormat = "wemanageit-network/1"

// Document is a whole network inventory as JSON.
type Document struct {
	Format  string           `json:"format"`
	Objects map[string][]Row `json:"objects"`
}

// Row is one object of a document. References are names: of an interface
// "device interface", of a VLAN "group number" or its number.
type Row map[string]any

// ImportInput is a document to take in.
type ImportInput struct {
	// Format is wemanageit, csv, netbox or phpipam.
	Format string `json:"format"`
	// Kind is what a CSV lists.
	Kind    string `json:"kind"`
	Content string `json:"content"`
	// Preview says what would happen and keeps nothing.
	Preview bool `json:"preview"`
}

// ImportResult says what an import did, or would do.
type ImportResult struct {
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Unchanged int      `json:"unchanged"`
	Skipped   []string `json:"skipped"`
	Preview   bool     `json:"preview"`
	// ByKind counts what was created or updated.
	ByKind map[string]int `json:"byKind"`
}

const mostRows = 20000

// refName is how an export writes a reference, and an import finds it.
func refSQL(kind string) string {
	switch kind {
	case kindInterfaces:
		return `(SELECT d.name FROM ipam_devices d WHERE d.id=t.device_id)||' / '||t.name`
	case kindVLANs:
		return `COALESCE((SELECT g.name FROM ipam_vlan_groups g WHERE g.id=t.group_id)||' / ','')||t.vid`
	case kindRacks:
		return `(SELECT s.name FROM ipam_sites s WHERE s.id=t.site_id)||' / '||t.name`
	}
	return `t.name`
}

// document reads everything the caller may read.
func (m *Module) document(ctx context.Context, a *access, only string) (Document, error) {
	out := Document{Format: ExportFormat, Objects: map[string][]Row{}}
	t := int64(tenant.Of(ctx))
	names := map[string]map[string]string{}
	for _, k := range kinds {
		rows, err := m.DB.Query(ctx, `SELECT t.id::text,`+refSQL(k.Key)+` FROM `+k.table+` t WHERE t.tenant_id=$1`, t)
		if err != nil {
			return out, err
		}
		names[k.Key] = map[string]string{}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return out, err
			}
			names[k.Key][id] = name
		}
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	for _, k := range kinds {
		if only != "" && only != k.Key {
			continue
		}
		list := []Row{}
		for offset := 0; ; offset += 1000 {
			page, err := m.list(ctx, a, k, Query{Limit: 1000, Offset: offset})
			if err != nil {
				return out, err
			}
			for _, o := range page.Items {
				r := Row{}
				for _, f := range k.Fields {
					v := o.Values[f.Key]
					if f.Type == "ref" && v != nil {
						if o.Refs[f.Key].Name == "Hidden" {
							continue
						}
						v = names[f.Ref][v.(string)]
					}
					if v != nil && v != "" && v != false {
						r[f.Key] = v
					}
				}
				if o.Description != "" {
					r["description"] = o.Description
				}
				if len(o.Tags) > 0 {
					r["tags"] = strings.Join(o.Tags, ", ")
				}
				if len(o.Fields) > 0 {
					r["fields"] = o.Fields
				}
				list = append(list, r)
			}
			if len(page.Items) < 1000 {
				break
			}
		}
		out.Objects[k.Key] = list
	}
	return out, nil
}

// safeCell keeps a spreadsheet from running a cell as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r\n", rune(s[0])) {
		return "'" + s
	}
	return s
}

func csvOf(k Kind, rows []Row) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	head := []string{}
	for _, f := range k.Fields {
		head = append(head, f.Key)
	}
	head = append(head, "description", "tags")
	_ = w.Write(head)
	for _, r := range rows {
		line := []string{}
		for _, h := range head {
			v := ""
			if r[h] != nil {
				v = cell(r[h])
			}
			line = append(line, safeCell(v))
		}
		_ = w.Write(line)
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any:
		// Other tools write a reference as an object with its name.
		for _, key := range []string{"name", "display", "value", "label", "address", "prefix"} {
			if s := cell(x[key]); s != "" {
				return s
			}
		}
		return ""
	case []any:
		list := []string{}
		for _, e := range x {
			if s := cell(e); s != "" {
				list = append(list, s)
			}
		}
		return strings.Join(list, ", ")
	}
	return fmt.Sprint(v)
}

// parse reads a document in any of the formats into rows of our kinds.
func parse(in ImportInput) (map[string][]Row, []string, error) {
	skipped := []string{}
	content := strings.TrimPrefix(in.Content, "\ufeff")
	switch in.Format {
	case "wemanageit":
		var d Document
		if err := json.Unmarshal([]byte(content), &d); err != nil || d.Format != ExportFormat {
			return nil, nil, bad("This is not a network inventory exported here")
		}
		for key := range d.Objects {
			if _, ok := kindOf(key); !ok {
				return nil, nil, bad("Unknown kind of object %q", key)
			}
		}
		return d.Objects, skipped, nil
	case "csv":
		if _, ok := kindOf(in.Kind); !ok {
			return nil, nil, bad("Choose what the file lists")
		}
		rows, err := csvRows(content)
		return map[string][]Row{in.Kind: rows}, skipped, err
	case "netbox", "phpipam":
		tables, err := foreign(in, content)
		if err != nil {
			return nil, nil, err
		}
		if in.Format == "netbox" {
			return fromNetBox(tables)
		}
		return fromPHPIPAM(tables)
	}
	return nil, nil, bad("Choose the file's format")
}

func csvRows(content string) ([]Row, error) {
	r := csv.NewReader(strings.NewReader(content))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	if first, _, _ := strings.Cut(content, "\n"); strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	head, err := r.Read()
	if err != nil {
		return nil, bad("The first line must name the columns")
	}
	out := []Row{}
	for n := 2; ; n++ {
		line, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil || len(out) >= mostRows {
			return nil, bad("Line %d cannot be read, or the file has more than %d lines", n, mostRows)
		}
		row := Row{}
		for i, v := range line {
			if i < len(head) && strings.TrimSpace(v) != "" {
				// Undo what an export did to a cell that looked like a formula.
				if len(v) > 1 && v[0] == '\'' && strings.ContainsRune("=+-@\t\r\n", rune(v[1])) {
					v = v[1:]
				}
				row[strings.TrimSpace(head[i])] = v
			}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
}

// foreign reads another tool's file: a CSV of one kind, a list as its API
// answers it, or an object with one list per kind.
func foreign(in ImportInput, content string) (map[string][]Row, error) {
	kind := in.Kind
	if !strings.HasPrefix(strings.TrimSpace(content), "{") && !strings.HasPrefix(strings.TrimSpace(content), "[") {
		if kind == "" {
			return nil, bad("Choose what the file lists")
		}
		rows, err := csvRows(content)
		return map[string][]Row{kind: rows}, err
	}
	list := func(raw json.RawMessage) ([]Row, bool) {
		var rows []Row
		if json.Unmarshal(raw, &rows) == nil {
			return rows, true
		}
		var page struct {
			Results []Row `json:"results"`
			Data    []Row `json:"data"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Results == nil && page.Data == nil {
			return nil, false
		}
		return append(page.Results, page.Data...), true
	}
	if rows, ok := list(json.RawMessage(content)); ok {
		if kind == "" {
			return nil, bad("Choose what the file lists")
		}
		return map[string][]Row{kind: rows}, nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(content), &object) != nil {
		return nil, bad("The file is neither CSV nor JSON")
	}
	out := map[string][]Row{}
	names := map[string]string{"sites": kindSites, "locations": kindSites, "racks": kindRacks, "vlan_groups": kindVLANGroups, "vlan-groups": kindVLANGroups, "vlans": kindVLANs, "vrfs": kindVRFs, "vrf": kindVRFs,
		"devices": kindDevices, "interfaces": kindInterfaces, "prefixes": kindPrefixes, "subnets": kindPrefixes, "ip_ranges": kindRanges, "ip-ranges": kindRanges, "ip_addresses": kindAddresses, "ip-addresses": kindAddresses, "addresses": kindAddresses, "power_feeds": kindPower, "power-feeds": kindPower}
	for key, raw := range object {
		k, ok := names[strings.ToLower(key)]
		if !ok {
			continue
		}
		rows, ok := list(raw)
		if !ok {
			return nil, bad("%s is not a list", key)
		}
		out[k] = append(out[k], rows...)
	}
	if len(out) == 0 {
		return nil, bad("The file has no list this import knows, such as prefixes or addresses")
	}
	return out, nil
}

// pick takes the first of several columns that has a value.
func pick(r Row, names ...string) string {
	for _, n := range names {
		for _, key := range []string{n, strings.ToUpper(n[:1]) + n[1:], strings.ToUpper(n)} {
			if s := strings.TrimSpace(cell(r[key])); s != "" {
				return s
			}
		}
	}
	return ""
}

func put(r Row, key, v string) {
	if v != "" {
		r[key] = v
	}
}

// known keeps a value our choice field has, or takes the other tool's word
// for it from a table.
func known(kind, field, v string, words map[string]string) string {
	v = strings.ToLower(v)
	if w, ok := words[v]; ok {
		return w
	}
	k, _ := kindOf(kind)
	f, _ := k.field(field)
	for _, o := range f.Options {
		if o == v {
			return v
		}
	}
	return ""
}

func common2(r Row, out Row) Row {
	put(out, "description", pick(r, "description", "comments"))
	put(out, "tags", pick(r, "tags", "tag_list"))
	fields := map[string]any{}
	if custom, ok := r["custom_fields"].(map[string]any); ok {
		for k, v := range custom {
			if s := cell(v); s != "" {
				fields[k] = clip(s, 500)
			}
		}
	}
	for k, v := range r {
		// CSV exports write custom fields as columns of their own.
		if name, ok := strings.CutPrefix(k, "cf_"); ok && cell(v) != "" {
			fields[name] = clip(cell(v), 500)
		}
	}
	if len(fields) > 0 {
		out["fields"] = fields
	}
	return out
}

// host drops the length another tool writes behind an address.
func host(s string) string { a, _, _ := strings.Cut(s, "/"); return a }

// fromNetBox reads the lists of NetBox's REST API and its CSV exports, by
// the public names of their columns.
func fromNetBox(in map[string][]Row) (map[string][]Row, []string, error) {
	out := map[string][]Row{}
	skipped := []string{}
	status := map[string]string{"container": "container", "offline": "failed", "decommissioning": "retired", "inventory": "in stock", "staged": "planned", "slaac": "assigned", "active": "active"}
	for kind, rows := range in {
		for n, r := range rows {
			o := common2(r, Row{})
			switch kind {
			case kindSites:
				put(o, "name", pick(r, "name"))
				put(o, "location", pick(r, "physical_address", "facility"))
				put(o, "parent", pick(r, "parent", "site"))
			case kindRacks:
				put(o, "name", pick(r, "name"))
				put(o, "site", pick(r, "site"))
				put(o, "units", pick(r, "u_height"))
			case kindVLANGroups:
				put(o, "name", pick(r, "name"))
			case kindVLANs:
				put(o, "vid", pick(r, "vid"))
				put(o, "name", pick(r, "name"))
				put(o, "group", pick(r, "group"))
				put(o, "site", pick(r, "site"))
				put(o, "status", known(kind, "status", pick(r, "status"), nil))
			case kindVRFs:
				put(o, "name", pick(r, "name"))
				put(o, "rd", pick(r, "rd"))
			case kindDevices:
				put(o, "name", pick(r, "name"))
				put(o, "role", known(kind, "role", pick(r, "role", "device_role"), nil))
				if o["role"] == nil {
					o["role"] = "other"
				}
				put(o, "status", known(kind, "status", pick(r, "status"), status))
				if t, ok := r["device_type"].(map[string]any); ok {
					put(o, "model", cell(t["model"]))
					put(o, "manufacturer", cell(t["manufacturer"]))
				} else {
					put(o, "model", pick(r, "device_type", "type"))
					put(o, "manufacturer", pick(r, "manufacturer"))
				}
				put(o, "serial", pick(r, "serial"))
				put(o, "assetTag", pick(r, "asset_tag"))
				put(o, "site", pick(r, "site"))
				if rack := pick(r, "rack"); rack != "" {
					put(o, "rack", joined(pick(r, "site"), rack))
					if u := pick(r, "position"); u != "" {
						put(o, "unit", strings.TrimSuffix(u, ".0"))
						put(o, "face", known(kind, "face", pick(r, "face"), nil))
					}
				}
			case kindInterfaces:
				put(o, "name", pick(r, "name"))
				put(o, "device", pick(r, "device"))
				put(o, "mac", pick(r, "mac_address"))
				put(o, "mtu", pick(r, "mtu"))
				typ := strings.ToLower(pick(r, "type"))
				switch {
				case strings.Contains(typ, "virtual"):
					o["type"] = "virtual"
				case strings.Contains(typ, "bridge"):
					o["type"] = "bridge"
				case strings.Contains(typ, "lag"), strings.Contains(typ, "aggregation"):
					o["type"] = "bond"
				case strings.Contains(typ, "802.11"), strings.Contains(typ, "wireless"):
					o["type"] = "wireless"
				case strings.Contains(typ, "base-x"), strings.Contains(typ, "sfp"), strings.Contains(typ, "fib"):
					o["type"] = "fibre"
				}
				if kbps, err := strconv.Atoi(pick(r, "speed")); err == nil && kbps >= 1000 {
					o["speed"] = strconv.Itoa(kbps / 1000)
				}
			case kindPrefixes:
				put(o, "prefix", pick(r, "prefix"))
				put(o, "routingDomain", pick(r, "vrf"))
				put(o, "status", known(kind, "status", pick(r, "status"), nil))
				put(o, "role", pick(r, "role"))
				put(o, "site", pick(r, "site", "scope"))
				if v, ok := r["vlan"].(map[string]any); ok {
					put(o, "vlan", cell(v["vid"]))
				} else {
					put(o, "vlan", pick(r, "vlan"))
				}
				if s := strings.ToLower(pick(r, "is_pool")); s == "true" || s == "yes" {
					o["pool"] = "true"
				}
			case kindRanges:
				put(o, "start", host(pick(r, "start_address")))
				put(o, "end", host(pick(r, "end_address")))
				put(o, "routingDomain", pick(r, "vrf"))
				o["use"] = "reserved"
				if strings.EqualFold(pick(r, "role"), "dhcp") {
					o["use"] = "dhcp"
				}
			case kindAddresses:
				put(o, "address", host(pick(r, "address")))
				put(o, "routingDomain", pick(r, "vrf"))
				put(o, "status", known(kind, "status", pick(r, "status"), map[string]string{"active": "assigned", "slaac": "assigned"}))
				put(o, "role", known(kind, "role", pick(r, "role"), map[string]string{"vip": "shared", "vrrp": "shared", "hsrp": "shared", "glbp": "shared", "carp": "shared", "anycast": "shared", "secondary": "host"}))
				put(o, "dnsName", pick(r, "dns_name"))
				if x, ok := r["assigned_object"].(map[string]any); ok && x["device"] != nil {
					put(o, "interface", joined(cell(x["device"]), cell(x["name"])))
				} else if d, i := pick(r, "device"), pick(r, "interface"); d != "" && i != "" {
					put(o, "interface", joined(d, i))
				}
			case kindPower:
				put(o, "name", pick(r, "name"))
				put(o, "rack", pick(r, "rack"))
				put(o, "supply", pick(r, "power_panel"))
				put(o, "volts", pick(r, "voltage"))
				put(o, "amps", pick(r, "amperage"))
			default:
				skipped = append(skipped, fmt.Sprintf("%s, row %d: not read from this format", kind, n+1))
				continue
			}
			out[kind] = append(out[kind], o)
		}
	}
	return out, skipped, nil
}

func joined(a, b string) string {
	if a == "" {
		return b
	}
	return a + " / " + b
}

// fromPHPIPAM reads the lists of phpIPAM's API and its CSV exports, by the
// public names of their columns.
func fromPHPIPAM(in map[string][]Row) (map[string][]Row, []string, error) {
	out := map[string][]Row{}
	skipped := []string{}
	// Its API names other objects by number.
	ids := map[string]map[string]string{}
	for kind, col := range map[string][]string{kindVRFs: {"vrfId", "id"}, kindVLANs: {"vlanId", "id"}, kindSites: {"id"}, kindDevices: {"id", "deviceId"}} {
		ids[kind] = map[string]string{}
		for _, r := range in[kind] {
			name := pick(r, "name", "hostname")
			if kind == kindVLANs {
				name = pick(r, "number")
			}
			ids[kind][pick(r, col...)] = name
		}
	}
	named := func(kind, v string) string {
		if n, ok := ids[kind][v]; ok {
			return n
		}
		if _, err := strconv.Atoi(v); err == nil && kind != kindVLANs {
			return "" // A number whose list is not in the file, or 0 for none.
		}
		return v
	}
	for kind, rows := range in {
		for n, r := range rows {
			o := common2(r, Row{})
			switch kind {
			case kindVRFs:
				put(o, "name", pick(r, "name"))
				put(o, "rd", pick(r, "rd"))
			case kindVLANs:
				put(o, "vid", pick(r, "number"))
				put(o, "name", pick(r, "name"))
			case kindSites:
				put(o, "name", pick(r, "name"))
				put(o, "location", pick(r, "address"))
			case kindDevices:
				put(o, "name", pick(r, "hostname", "name"))
				o["role"] = "other"
				put(o, "site", named(kindSites, pick(r, "location")))
			case kindPrefixes:
				subnet, mask := pick(r, "subnet"), pick(r, "mask")
				if strings.Contains(subnet, "/") {
					mask = ""
				}
				if subnet == "" || pick(r, "isFolder") == "1" {
					skipped = append(skipped, fmt.Sprintf("Prefixes, row %d: a folder, not a subnet", n+1))
					continue
				}
				if mask != "" {
					subnet += "/" + strings.TrimPrefix(mask, "/")
				}
				o["prefix"] = subnet
				put(o, "routingDomain", named(kindVRFs, pick(r, "vrfId", "VRF")))
				put(o, "vlan", vlanOf(named(kindVLANs, pick(r, "vlanId", "VLAN"))))
				put(o, "site", named(kindSites, pick(r, "location")))
			case kindAddresses:
				put(o, "address", pick(r, "ip", "ip_addr", "IP address"))
				put(o, "dnsName", pick(r, "hostname", "dns_name"))
				put(o, "mac", pick(r, "mac"))
				put(o, "routingDomain", named(kindVRFs, pick(r, "vrfId", "VRF")))
				status := strings.ToLower(pick(r, "tag", "state"))
				put(o, "status", map[string]string{"1": "deprecated", "offline": "deprecated", "2": "assigned", "used": "assigned", "active": "assigned", "3": "reserved", "reserved": "reserved", "4": "dhcp", "dhcp": "dhcp"}[status])
				if g := pick(r, "is_gateway"); g == "1" || strings.EqualFold(g, "yes") {
					o["role"] = "gateway"
				}
				if v, _ := o["dnsName"].(string); v != "" && !dnsPattern.MatchString(bareName(v)) {
					delete(o, "dnsName")
					o["description"] = strings.TrimSpace(v + " " + cell(o["description"]))
				}
			default:
				skipped = append(skipped, fmt.Sprintf("%s, row %d: not read from this format", kind, n+1))
				continue
			}
			out[kind] = append(out[kind], o)
		}
	}
	return out, skipped, nil
}

func vlanOf(s string) string {
	if n, err := strconv.Atoi(s); err != nil || n < 1 {
		return ""
	}
	return s
}

// identity is how an import recognizes an object it has already.
func identity(k Kind, v map[string]any) (cond string, args []any) {
	s := func(key string) any { return v[key] }
	switch k.Key {
	case kindPrefixes:
		return `t.prefix=$2::cidr AND t.vrf_id IS NOT DISTINCT FROM $3::uuid`, []any{s("prefix"), s("routingDomain")}
	case kindAddresses:
		return `t.address=$2::inet AND t.vrf_id IS NOT DISTINCT FROM $3::uuid`, []any{s("address"), s("routingDomain")}
	case kindRanges:
		return `t.start_ip=$2::inet AND t.end_ip=$3::inet AND t.vrf_id IS NOT DISTINCT FROM $4::uuid`, []any{s("start"), s("end"), s("routingDomain")}
	case kindVLANs:
		return `t.vid=$2 AND t.group_id IS NOT DISTINCT FROM $3::uuid`, []any{s("vid"), s("group")}
	case kindRacks:
		return `lower(t.name)=lower($2) AND t.site_id=$3::uuid`, []any{s("name"), s("site")}
	case kindInterfaces:
		return `t.name=$2 AND t.device_id=$3::uuid`, []any{s("name"), s("device")}
	case kindCables:
		return `(t.a_id=$2::uuid AND t.b_id=$3::uuid OR t.a_id=$3::uuid AND t.b_id=$2::uuid)`, []any{s("a"), s("b")}
	case kindPower:
		return `lower(t.name)=lower($2) AND t.rack_id=$3::uuid`, []any{s("name"), s("rack")}
	}
	return `lower(t.name)=lower($2)`, []any{s("name")}
}

// find looks up what a row names. A bare rack or VLAN name works while only
// one has it.
func find(ctx context.Context, tx pgx.Tx, kind, name string) (string, error) {
	k, _ := kindOf(kind)
	t := int64(tenant.Of(ctx))
	last := name
	if i := strings.LastIndex(name, " / "); i >= 0 {
		last = name[i+3:]
	}
	alone := `lower(t.name)=lower($3)`
	if kind == kindVLANs {
		alone = `t.vid::text=$3`
	}
	rows, err := tx.Query(ctx, `SELECT t.id::text FROM `+k.table+` t WHERE t.tenant_id=$1 AND lower(`+refSQL(kind)+`)=lower($2)
 UNION ALL SELECT t.id::text FROM `+k.table+` t WHERE t.tenant_id=$1 AND `+alone+` AND $2=$3 AND NOT EXISTS(SELECT 1 FROM `+k.table+` t WHERE t.tenant_id=$1 AND lower(`+refSQL(kind)+`)=lower($2)) LIMIT 2`, t, name, last)
	if err != nil {
		return "", err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) != 1 {
		return "", err
	}
	return ids[0], nil
}

// take imports a document: all of it, or nothing when a row is wrong. An
// object that exists is changed where the document says something else.
func (m *Module) take(ctx context.Context, tx pgx.Tx, w writer, in ImportInput, entry platform.AuditEntry) (ImportResult, error) {
	out := ImportResult{Skipped: []string{}, ByKind: map[string]int{}, Preview: in.Preview}
	objects, skipped, err := parse(in)
	if err != nil {
		return out, err
	}
	total := 0
	for _, rows := range objects {
		total += len(rows)
	}
	if total > mostRows {
		return out, bad("Import at most %d rows at a time", mostRows)
	}
	if len(skipped) > 100 {
		skipped = append(skipped[:100], fmt.Sprintf("and %d more", len(skipped)-100))
	}
	out.Skipped = skipped
	if err := lock(ctx, tx); err != nil {
		return out, err
	}
	w.source = "import"
	details := []any{}
	for _, k := range kinds {
		rows := objects[k.Key]
		if k.Key == kindSites {
			rows = parentsFirst(rows)
		}
		if k.Key == kindPrefixes {
			// Wider prefixes first, so that a person with rights on one adds
			// the smaller ones in it.
			sort.SliceStable(rows, func(i, j int) bool { return length(rows[i]) < length(rows[j]) })
		}
		for n, r := range rows {
			fail := func(err error) error {
				var p *problem
				if errors.As(err, &p) {
					return &problem{status: p.status, text: fmt.Sprintf("%s, row %d: %s. Nothing was imported", k.Label, n+1, strings.TrimSuffix(p.text, "."))}
				}
				return err
			}
			values, fields, tags, description := map[string]any{}, map[string]string{}, []string{}, ""
			for key, v := range r {
				switch key {
				case "description":
					description = clip(cell(v), 4000)
					continue
				case "tags":
					tags = strings.Split(cell(v), ",")
					continue
				case "fields":
					custom, ok := v.(map[string]any)
					if !ok {
						return out, fail(bad("fields must be an object"))
					}
					for name, x := range custom {
						fields[name] = cell(x)
					}
					continue
				}
				f, ok := k.field(key)
				if !ok {
					return out, fail(bad("%s have no column %q", k.Label, key))
				}
				if f.Type == "ref" && cell(v) != "" {
					id, err := find(ctx, tx, f.Ref, cell(v))
					if err != nil {
						return out, err
					}
					if id == "" {
						return out, fail(bad("%s %q was not found, or several have this name", f.Label, clip(cell(v), 100)))
					}
					values[key] = id
					continue
				}
				values[key] = cell(v)
			}
			checked := map[string]any{}
			for _, f := range k.Fields {
				if checked[f.Key], err = f.value(values[f.Key]); err != nil {
					return out, fail(bad("%s", err))
				}
			}
			cond, args := identity(k, checked)
			var id string
			var version int
			err := tx.QueryRow(ctx, `SELECT t.id::text,t.version FROM `+k.table+` t WHERE t.tenant_id=$1 AND `+cond+` LIMIT 1`, append([]any{int64(tenant.Of(ctx))}, args...)...).Scan(&id, &version)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return out, err
			}
			if id != "" {
				old, err := m.get(ctx, tx, w.access, k, id)
				if err != nil {
					return out, fail(err)
				}
				// What the row does not say stays.
				same := true
				for _, f := range k.Fields {
					if _, said := values[f.Key]; !said {
						values[f.Key] = old.Values[f.Key]
					} else if cell(checked[f.Key]) != cell(old.Values[f.Key]) {
						same = false
					}
				}
				if description == "" {
					description = old.Description
				}
				for name, v := range old.Fields {
					if _, ok := fields[name]; !ok {
						fields[name] = v
					} else if fields[name] != v {
						same = false
					}
				}
				if len(tags) == 0 {
					tags = old.Tags
				}
				if same && description == old.Description && len(fields) == len(old.Fields) && strings.Join(trimmed(tags), ",") == strings.Join(old.Tags, ",") {
					out.Unchanged++
					continue
				}
			}
			before, after, err := m.save(ctx, tx, w, k, id, Input{Values: values, Description: description, Tags: tags, Fields: fields, Version: version})
			if err != nil {
				return out, fail(err)
			}
			if before == nil {
				out.Created++
			} else {
				out.Updated++
			}
			out.ByKind[k.Key]++
			if len(details) < 200 {
				details = append(details, map[string]any{"kind": k.Key, "before": record(before), "after": record(after)})
			}
		}
	}
	entry.Action, entry.Resource, entry.Outcome = "ipam.import", in.Format, "success"
	if in.Preview {
		return out, nil
	}
	return out, m.audit(ctx, tx, entry, nil, map[string]any{"created": out.Created, "updated": out.Updated, "byKind": out.ByKind, "objects": details})
}

func trimmed(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func length(r Row) int {
	p, err := netip.ParsePrefix(strings.TrimSpace(cell(r["prefix"])))
	if err != nil {
		return 0
	}
	return p.Bits()
}

// parentsFirst orders sites so that each follows the one it is in.
func parentsFirst(rows []Row) []Row {
	out, placed := []Row{}, map[string]bool{}
	inFile := map[string]bool{}
	for _, r := range rows {
		inFile[strings.ToLower(cell(r["name"]))] = true
	}
	for left := rows; len(left) > 0; {
		next := []Row{}
		for _, r := range left {
			parent := strings.ToLower(cell(r["parent"]))
			if parent == "" || placed[parent] || !inFile[parent] {
				out = append(out, r)
				placed[strings.ToLower(cell(r["name"]))] = true
			} else {
				next = append(next, r)
			}
		}
		if len(next) == len(left) {
			return append(out, next...) // A loop: saving refuses it.
		}
		left = next
	}
	return out
}
