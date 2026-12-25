// Package ipam documents the network: address prefixes, ranges and addresses
// in routing domains, VLANs, sites, racks, devices, interfaces, cables and
// power feeds (docs/NETWORK-INVENTORY.md). It hands out free addresses,
// compares what agents and cloud providers report with what is written down,
// and keeps DNS records in step through plugins.
//
// Every kind of object is described once, in kinds below: its fields decide
// what the API takes, what the forms show, what an import reads and which
// objects another one depends on.
package ipam

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Grants is what one person holds (server.go builds it from auth).
type Grants struct {
	// All reads and changes everything: an administrator, or someone with
	// the Inventory management right.
	All bool
	// Reads everything: outside resource mode everyone does.
	Reads bool
	// Permit reports a permission (read, execute or write) on one prefix or
	// site.
	Permit func(kind, id, level string) bool
}

// Module is the network inventory.
type Module struct {
	DB    *pgxpool.Pool
	Clock func() time.Time
	// GrantsFor loads what a person may do.
	GrantsFor func(ctx context.Context, u platform.User) Grants
	// TenantAudit writes an entry to a tenant's own trail and the
	// platform's.
	TenantAudit func(ctx context.Context, to tenant.ID, e platform.AuditEntry) error
	// Used lists what outside the network inventory names these networks:
	// Servers and firewall rules. Platform only.
	Used func(ctx context.Context, nets []netip.Prefix) ([]Dependant, error)
	// Servers lists the Servers an agent reports from, and Facts asks one.
	Servers func(ctx context.Context) ([]Server, error)
	Facts   func(ctx context.Context, agent string) (agentprotocol.NetworkFacts, error)
	// Cloud lists the addresses of cloud servers.
	Cloud func(ctx context.Context) ([]CloudAddress, error)
	// Providers, Leases, Records and Apply reach plugins that read DHCP
	// leases and keep DNS records.
	Providers func(ctx context.Context) ([]Provider, error)
	Leases    func(ctx context.Context, provider string) ([]Lease, error)
	Records   func(ctx context.Context, provider string) ([]Zone, error)
	Apply     func(ctx context.Context, provider, key string, changes []RecordChange) ([]RecordResult, error)
	// OpenApproval asks for an approval of DNS changes; StepUp requires a
	// recent sign-in.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	StepUp       func(w http.ResponseWriter, r *http.Request) bool
}

func (m *Module) now() time.Time {
	if m.Clock != nil {
		return m.Clock().UTC()
	}
	return time.Now().UTC()
}

// Field is one thing written down about an object.
type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is text, long, number, choice, ref, cidr, ip, mac, dns or bool.
	Type     string   `json:"type"`
	Ref      string   `json:"ref,omitempty"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
	Min      int      `json:"min,omitempty"`
	Max      int      `json:"max,omitempty"`
	// Default is what an empty number or choice becomes.
	Default string `json:"default,omitempty"`
	Help    string `json:"help,omitempty"`
	col     string
}

// Kind is a kind of object.
type Kind struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Singular string  `json:"singular"`
	Fields   []Field `json:"fields"`
	table    string
	// order sorts a list; scope decides whom it belongs to for permissions.
	order string
	scope string
}

const kindSites, kindRacks, kindVLANGroups, kindVLANs, kindVRFs, kindDevices, kindInterfaces, kindCables, kindPower, kindPrefixes, kindRanges, kindAddresses = "sites", "racks", "vlan-groups", "vlans", "routing-domains", "devices", "interfaces", "cables", "power-feeds", "prefixes", "ranges", "addresses"

func text(key, label, col string) Field { return Field{Key: key, Label: label, Type: "text", col: col} }
func ref(key, label, col, kind string) Field {
	return Field{Key: key, Label: label, Type: "ref", Ref: kind, col: col}
}
func choice(key, label, col string, options ...string) Field {
	return Field{Key: key, Label: label, Type: "choice", Options: options, Default: options[0], col: col}
}
func number(key, label, col string, least, most int) Field {
	return Field{Key: key, Label: label, Type: "number", Min: least, Max: most, col: col}
}
func (f Field) must() Field          { f.Required = true; return f }
func (f Field) help(s string) Field  { f.Help = s; return f }
func (f Field) start(s string) Field { f.Default = s; return f }

var nameField = text("name", "Name", "name").must()

// siteScope is SQL for "belongs to one of the sites in %[2]s", per kind; %[1]s
// is the row. netScope is SQL for "lies in one of the networks": %[2]s are
// the routing domains and %[3]s the networks.
const (
	rowSite    = `%[1]s.site_id::text=ANY(%[2]s)`
	deviceSite = `EXISTS(SELECT 1 FROM ipam_devices d LEFT JOIN ipam_racks dr ON dr.id=d.rack_id WHERE d.id=%s AND COALESCE(dr.site_id,d.site_id)::text=ANY(%s))`
	inNets     = `EXISTS(SELECT 1 FROM unnest(%[2]s::text[],%[3]s::text[]::cidr[]) g(v,p) WHERE g.v=COALESCE(%[1]s.vrf_id::text,'') AND `
	// nearest is the site of the smallest prefix around an address.
	nearest = `(SELECT np.site_id::text FROM ipam_prefixes np WHERE np.tenant_id=%[1]s.tenant_id AND np.vrf_id IS NOT DISTINCT FROM %[1]s.vrf_id AND np.prefix>>=%[2]s ORDER BY masklen(np.prefix) DESC LIMIT 1)=ANY(%[3]s)`
)

// scopeSQL is the condition that row t of kind k belongs to the sites in
// parameter sites or lies in the networks in parameters vrfs and nets.
func scopeSQL(k Kind, sites, vrfs, nets string) string {
	switch k.Key {
	case kindSites:
		return `(t.id::text=ANY(` + sites + `) OR t.parent_id::text=ANY(` + sites + `))`
	case kindRacks, kindVLANGroups:
		return fmt.Sprintf(rowSite, "t", sites)
	case kindVLANs:
		return `COALESCE(t.site_id,(SELECT g.site_id FROM ipam_vlan_groups g WHERE g.id=t.group_id))::text=ANY(` + sites + `)`
	case kindDevices:
		return `COALESCE((SELECT r.site_id FROM ipam_racks r WHERE r.id=t.rack_id),t.site_id)::text=ANY(` + sites + `)`
	case kindInterfaces:
		return fmt.Sprintf(deviceSite, "t.device_id", sites)
	case kindCables:
		end := func(col string) string {
			return fmt.Sprintf(deviceSite, `(SELECT i.device_id FROM ipam_interfaces i WHERE i.id=t.`+col+`)`, sites)
		}
		return `(` + end("a_id") + ` AND ` + end("b_id") + `)`
	case kindPower:
		return `(SELECT r.site_id::text FROM ipam_racks r WHERE r.id=t.rack_id)=ANY(` + sites + `)`
	case kindPrefixes:
		return `(` + fmt.Sprintf(inNets, "t", vrfs, nets) + `t.prefix<<=g.p) OR ` + fmt.Sprintf(rowSite, "t", sites) + `)`
	case kindRanges:
		return `(` + fmt.Sprintf(inNets, "t", vrfs, nets) + `t.start_ip<<=g.p AND t.end_ip<<=g.p) OR ` + fmt.Sprintf(nearest, "t", "inet_merge(t.start_ip,t.end_ip)", sites) + `)`
	case kindAddresses:
		return `(` + fmt.Sprintf(inNets, "t", vrfs, nets) + `t.address<<=g.p) OR ` + fmt.Sprintf(nearest, "t", "t.address", sites) + `)`
	}
	return `false`
}

// kinds in the order an import creates them: what others name comes first.
var kinds = []Kind{
	{Key: kindSites, Label: "Sites", Singular: "Site", table: "ipam_sites", order: "lower(t.name),t.id", Fields: []Field{
		nameField, ref("parent", "Part of", "parent_id", kindSites).help("The site this one is in, such as a building for a room."), text("location", "Location", "location")}},
	{Key: kindRacks, Label: "Racks", Singular: "Rack", table: "ipam_racks", order: "lower(t.name),COALESCE((SELECT lower(o.name) FROM ipam_sites o WHERE o.id=t.site_id),''),t.id", Fields: []Field{
		nameField, ref("site", "Site", "site_id", kindSites).must(), number("units", "Height (units)", "units", 1, 60).start("42"), text("location", "Location", "location")}},
	{Key: kindVLANGroups, Label: "VLAN Groups", Singular: "VLAN Group", table: "ipam_vlan_groups", order: "lower(t.name),t.id", Fields: []Field{
		nameField.help("VLAN numbers are unique within a group."), ref("site", "Site", "site_id", kindSites)}},
	{Key: kindVLANs, Label: "VLANs", Singular: "VLAN", table: "ipam_vlans", order: "t.vid,lower(t.name),COALESCE((SELECT lower(o.name) FROM ipam_vlan_groups o WHERE o.id=t.group_id),''),t.id", Fields: []Field{
		number("vid", "Number", "vid", 1, 4094).must(), nameField, ref("group", "Group", "group_id", kindVLANGroups), ref("site", "Site", "site_id", kindSites),
		choice("status", "Status", "status", "active", "reserved", "deprecated")}},
	{Key: kindVRFs, Label: "Routing Domains", Singular: "Routing Domain", table: "ipam_vrfs", order: "lower(t.name),t.id", Fields: []Field{
		nameField.help("The same addresses may be used in two routing domains (VRFs)."), text("rd", "Route distinguisher", "rd").help("Such as 65000:10. Optional.")}},
	{Key: kindDevices, Label: "Devices", Singular: "Device", table: "ipam_devices", order: "lower(t.name),t.id", Fields: []Field{
		nameField, choice("role", "Role", "role", "server", "switch", "router", "firewall", "access point", "storage", "power", "patch panel", "console", "phone", "camera", "printer", "other"),
		choice("status", "Status", "status", "active", "planned", "in stock", "failed", "retired"),
		text("manufacturer", "Manufacturer", "manufacturer"), text("model", "Model", "model"), text("serial", "Serial", "serial"), text("assetTag", "Asset tag", "asset_tag"),
		ref("site", "Site", "site_id", kindSites).help("A device in a rack is where its rack is."), ref("rack", "Rack", "rack_id", kindRacks),
		number("unit", "Lowest unit", "unit", 1, 60), number("height", "Height (units)", "height", 1, 60).start("1"),
		choice("face", "Side", "face", "front", "rear", "both"),
		ref("routingDomain", "Routing domain", "vrf_id", kindVRFs).help("Where the addresses its agent reports belong."),
		text("asset", "Inventory asset", "asset_key").help("Its key in the inventory, such as server:… or hardware:….")}},
	{Key: kindInterfaces, Label: "Interfaces", Singular: "Interface", table: "ipam_interfaces", order: "lower((SELECT d.name FROM ipam_devices d WHERE d.id=t.device_id)),lower(t.name),t.id", Fields: []Field{
		nameField, ref("device", "Device", "device_id", kindDevices).must(), {Key: "mac", Label: "MAC address", Type: "mac", col: "mac"},
		choice("type", "Type", "type", "copper", "fibre", "wireless", "bond", "bridge", "virtual", "power", "console", "other"),
		number("speed", "Speed (Mbit/s)", "speed", 0, 1000000), number("mtu", "MTU", "mtu", 0, 65536), ref("vlan", "VLAN", "vlan_id", kindVLANs)}},
	{Key: kindCables, Label: "Cables", Singular: "Cable", table: "ipam_cables", order: "lower(t.name),t.id", Fields: []Field{
		text("name", "Label", "name"), ref("a", "From", "a_id", kindInterfaces).must(), ref("b", "To", "b_id", kindInterfaces).must(),
		choice("type", "Type", "type", "copper", "fibre", "direct attach", "power", "console", "other"), choice("status", "Status", "status", "connected", "planned"),
		text("colour", "Colour", "colour"), number("length", "Length (cm)", "length_cm", 0, 1000000)}},
	{Key: kindPower, Label: "Power Feeds", Singular: "Power Feed", table: "ipam_power_feeds", order: "lower(t.name),t.id", Fields: []Field{
		nameField, ref("rack", "Rack", "rack_id", kindRacks).must(), text("supply", "Source", "supply").help("The panel or supply it comes from."),
		number("volts", "Volts", "volts", 0, 100000), number("amps", "Amps", "amps", 0, 10000), number("phases", "Phases", "phases", 1, 3).start("1"),
		choice("status", "Status", "status", "active", "planned", "failed")}},
	{Key: kindPrefixes, Label: "Prefixes", Singular: "Prefix", table: "ipam_prefixes", order: "family(t.prefix),t.prefix,COALESCE((SELECT lower(o.name) FROM ipam_vrfs o WHERE o.id=t.vrf_id),''),t.id", Fields: []Field{
		{Key: "prefix", Label: "Prefix", Type: "cidr", Required: true, Help: "A network, such as 192.0.2.0/24 or 2001:db8::/64.", col: "prefix"},
		ref("routingDomain", "Routing domain", "vrf_id", kindVRFs), choice("status", "Status", "status", "active", "container", "reserved", "deprecated").help("A container only holds smaller prefixes: no address is handed out from it."),
		text("role", "Role", "role").help("What it is for, such as Production or Management."), ref("site", "Site", "site_id", kindSites), ref("vlan", "VLAN", "vlan_id", kindVLANs),
		{Key: "pool", Label: "Hand out every address", Type: "bool", Help: "Also the first and last one, as in a NAT pool.", col: "pool"}}},
	{Key: kindRanges, Label: "Ranges", Singular: "Range", table: "ipam_ranges", order: "family(t.start_ip),t.start_ip,COALESCE((SELECT lower(o.name) FROM ipam_vrfs o WHERE o.id=t.vrf_id),''),t.id", Fields: []Field{
		{Key: "start", Label: "First address", Type: "ip", Required: true, col: "start_ip"}, {Key: "end", Label: "Last address", Type: "ip", Required: true, col: "end_ip"},
		ref("routingDomain", "Routing domain", "vrf_id", kindVRFs), choice("use", "Use", "use", "dhcp", "reserved").help("Addresses in a range are never handed out.")}},
	{Key: kindAddresses, Label: "Addresses", Singular: "Address", table: "ipam_addresses", order: "family(t.address),t.address,COALESCE((SELECT lower(o.name) FROM ipam_vrfs o WHERE o.id=t.vrf_id),''),t.id", Fields: []Field{
		{Key: "address", Label: "Address", Type: "ip", Required: true, col: "address"}, ref("routingDomain", "Routing domain", "vrf_id", kindVRFs),
		choice("status", "Status", "status", "assigned", "reserved", "dhcp", "deprecated"), choice("role", "Role", "role", "host", "gateway", "shared", "loopback").help("A shared address may be on several devices, as with failover."),
		ref("interface", "Interface", "interface_id", kindInterfaces), {Key: "dnsName", Label: "DNS name", Type: "dns", col: "dns_name"},
		{Key: "mac", Label: "MAC address", Type: "mac", col: "mac"}}},
}

func kindOf(key string) (Kind, bool) {
	for _, k := range kinds {
		if k.Key == key {
			return k, true
		}
	}
	return Kind{}, false
}

func (k Kind) field(key string) (Field, bool) {
	for _, f := range k.Fields {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}

// common columns of every kind.
const common = `description text NOT NULL DEFAULT '',tags text[] NOT NULL DEFAULT '{}',fields jsonb NOT NULL DEFAULT '{}',
 source text NOT NULL DEFAULT 'manual',last_seen timestamptz,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT ''`

const schema = `CREATE TABLE ipam_sites(id uuid PRIMARY KEY,name text NOT NULL,parent_id uuid REFERENCES ipam_sites(id) ON DELETE SET NULL,location text NOT NULL DEFAULT '',` + common + `);
CREATE TABLE ipam_racks(id uuid PRIMARY KEY,name text NOT NULL,site_id uuid NOT NULL REFERENCES ipam_sites(id) ON DELETE CASCADE,units integer NOT NULL DEFAULT 42,location text NOT NULL DEFAULT '',` + common + `);
CREATE TABLE ipam_vlan_groups(id uuid PRIMARY KEY,name text NOT NULL,site_id uuid REFERENCES ipam_sites(id) ON DELETE SET NULL,` + common + `);
CREATE TABLE ipam_vlans(id uuid PRIMARY KEY,name text NOT NULL,vid integer NOT NULL CHECK(vid BETWEEN 1 AND 4094),group_id uuid REFERENCES ipam_vlan_groups(id) ON DELETE SET NULL,
 site_id uuid REFERENCES ipam_sites(id) ON DELETE SET NULL,status text NOT NULL DEFAULT 'active',` + common + `);
CREATE TABLE ipam_vrfs(id uuid PRIMARY KEY,name text NOT NULL,rd text NOT NULL DEFAULT '',` + common + `);
CREATE TABLE ipam_devices(id uuid PRIMARY KEY,name text NOT NULL,role text NOT NULL DEFAULT 'server',status text NOT NULL DEFAULT 'active',manufacturer text NOT NULL DEFAULT '',model text NOT NULL DEFAULT '',
 serial text NOT NULL DEFAULT '',asset_tag text NOT NULL DEFAULT '',site_id uuid REFERENCES ipam_sites(id) ON DELETE SET NULL,rack_id uuid REFERENCES ipam_racks(id) ON DELETE SET NULL,unit integer,height integer NOT NULL DEFAULT 1,
 face text NOT NULL DEFAULT 'front',vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE SET NULL,asset_key text NOT NULL DEFAULT '',environment_id uuid,` + common + `);
CREATE UNIQUE INDEX ipam_devices_environment ON ipam_devices(environment_id) WHERE environment_id IS NOT NULL;
CREATE INDEX ipam_devices_rack ON ipam_devices(rack_id);
CREATE TABLE ipam_interfaces(id uuid PRIMARY KEY,name text NOT NULL,device_id uuid NOT NULL REFERENCES ipam_devices(id) ON DELETE CASCADE,mac text NOT NULL DEFAULT '',type text NOT NULL DEFAULT 'copper',
 speed integer,mtu integer,vlan_id uuid REFERENCES ipam_vlans(id) ON DELETE SET NULL,` + common + `,UNIQUE(device_id,name));
CREATE INDEX ipam_interfaces_mac ON ipam_interfaces(mac) WHERE mac<>'';
CREATE TABLE ipam_cables(id uuid PRIMARY KEY,name text NOT NULL DEFAULT '',a_id uuid NOT NULL UNIQUE REFERENCES ipam_interfaces(id) ON DELETE CASCADE,b_id uuid NOT NULL UNIQUE REFERENCES ipam_interfaces(id) ON DELETE CASCADE,
 type text NOT NULL DEFAULT 'copper',status text NOT NULL DEFAULT 'connected',colour text NOT NULL DEFAULT '',length_cm integer,` + common + `,CHECK(a_id<>b_id));
CREATE TABLE ipam_power_feeds(id uuid PRIMARY KEY,name text NOT NULL,rack_id uuid NOT NULL REFERENCES ipam_racks(id) ON DELETE CASCADE,supply text NOT NULL DEFAULT '',volts integer,amps integer,phases integer NOT NULL DEFAULT 1,
 status text NOT NULL DEFAULT 'active',` + common + `);
CREATE TABLE ipam_prefixes(id uuid PRIMARY KEY,name text NOT NULL,prefix cidr NOT NULL,vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE RESTRICT,status text NOT NULL DEFAULT 'active',role text NOT NULL DEFAULT '',
 site_id uuid REFERENCES ipam_sites(id) ON DELETE SET NULL,vlan_id uuid REFERENCES ipam_vlans(id) ON DELETE SET NULL,pool boolean NOT NULL DEFAULT false,reserve_key text NOT NULL DEFAULT '',reserved_until timestamptz,` + common + `);
CREATE INDEX ipam_prefixes_net ON ipam_prefixes USING gist(prefix inet_ops);
CREATE TABLE ipam_ranges(id uuid PRIMARY KEY,name text NOT NULL,start_ip inet NOT NULL,end_ip inet NOT NULL,vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE RESTRICT,use text NOT NULL DEFAULT 'dhcp',` + common + `);
CREATE TABLE ipam_addresses(id uuid PRIMARY KEY,name text NOT NULL,address inet NOT NULL,vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE RESTRICT,status text NOT NULL DEFAULT 'assigned',role text NOT NULL DEFAULT 'host',
 interface_id uuid REFERENCES ipam_interfaces(id) ON DELETE SET NULL,dns_name text NOT NULL DEFAULT '',mac text NOT NULL DEFAULT '',reserve_key text NOT NULL DEFAULT '',reserved_until timestamptz,` + common + `);
CREATE INDEX ipam_addresses_net ON ipam_addresses USING gist(address inet_ops);
CREATE INDEX ipam_addresses_interface ON ipam_addresses(interface_id);`

// owned are the tables a tenant has its own rows in; the rest is the
// platform's (docs/TENANCY.md).
var owned = []string{"ipam_sites", "ipam_racks", "ipam_vlan_groups", "ipam_vlans", "ipam_vrfs", "ipam_devices", "ipam_interfaces", "ipam_cables", "ipam_power_feeds", "ipam_prefixes", "ipam_ranges", "ipam_addresses"}

// unique indexes need the tenant column, which tenancy.Own adds.
const uniques = `CREATE UNIQUE INDEX ipam_prefixes_one ON ipam_prefixes(tenant_id,COALESCE(vrf_id,'00000000-0000-0000-0000-000000000000'::uuid),prefix);
CREATE UNIQUE INDEX ipam_addresses_one ON ipam_addresses(tenant_id,COALESCE(vrf_id,'00000000-0000-0000-0000-000000000000'::uuid),address);
CREATE UNIQUE INDEX ipam_vrfs_name ON ipam_vrfs(tenant_id,lower(name));
CREATE UNIQUE INDEX ipam_sites_name ON ipam_sites(tenant_id,lower(name));
CREATE UNIQUE INDEX ipam_racks_name ON ipam_racks(tenant_id,site_id,lower(name));
CREATE UNIQUE INDEX ipam_vlan_groups_name ON ipam_vlan_groups(tenant_id,lower(name));
CREATE UNIQUE INDEX ipam_vlans_vid ON ipam_vlans(tenant_id,COALESCE(group_id,'00000000-0000-0000-0000-000000000000'::uuid),vid);
CREATE UNIQUE INDEX ipam_devices_tag ON ipam_devices(tenant_id,asset_tag) WHERE asset_tag<>'';
CREATE INDEX ipam_prefixes_key ON ipam_prefixes(tenant_id,reserve_key) WHERE reserve_key<>'';
CREATE INDEX ipam_addresses_key ON ipam_addresses(tenant_id,reserve_key) WHERE reserve_key<>'';`

// New applies the schema.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.ipam.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='ipam' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
		for _, t := range owned {
			if err = tenancy.Own(ctx, tx, t); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, uniques+discoverySchema+dnsSchema+`INSERT INTO module_migrations VALUES('ipam',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	dnsPattern   = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9])?$`)
	assetPattern = regexp.MustCompile(`^[a-z0-9-]{1,40}:[^\s]{1,300}$`)
)

func control(s string, lines bool) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 32 && !(lines && (r == '\n' || r == '\t')) || r == 127 })
}

// value checks one value and returns it as the database takes it.
func (f Field) value(v any) (any, error) {
	s := ""
	switch x := v.(type) {
	case nil:
	case string:
		s = strings.TrimSpace(x)
	case bool:
		s = strconv.FormatBool(x)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		s = strconv.Itoa(x)
	default:
		return nil, errors.New(f.Label + " has the wrong form")
	}
	if s == "" {
		s = f.Default
	}
	if s == "" {
		if f.Required {
			return nil, errors.New(f.Label + " is required")
		}
		switch f.Type {
		case "number", "ref":
			return nil, nil
		case "bool":
			return false, nil
		}
		return "", nil
	}
	switch f.Type {
	case "number":
		n, err := strconv.Atoi(s)
		if err != nil || n < f.Min || n > f.Max {
			return nil, fmt.Errorf("%s must be a whole number from %d to %d", f.Label, f.Min, f.Max)
		}
		return n, nil
	case "bool":
		b, err := strconv.ParseBool(strings.ToLower(s))
		if err != nil {
			return nil, errors.New(f.Label + " must be true or false")
		}
		return b, nil
	case "choice":
		s = strings.ToLower(s)
		for _, o := range f.Options {
			if o == s {
				return s, nil
			}
		}
		return nil, errors.New(f.Label + " must be one of: " + strings.Join(f.Options, ", "))
	case "ref":
		if !uuidPattern.MatchString(s) {
			return nil, errors.New(f.Label + " must name an object by its ID")
		}
		return strings.ToLower(s), nil
	case "cidr":
		p, err := ParseNetwork(s)
		if err != nil {
			return nil, err
		}
		return p.String(), nil
	case "ip":
		a, err := ParseAddress(s)
		if err != nil {
			return nil, err
		}
		return a.String(), nil
	case "mac":
		return ParseMAC(s)
	case "dns":
		s = strings.ToLower(strings.TrimSuffix(s, "."))
		if len(s) > 253 || !dnsPattern.MatchString(s) {
			return nil, errors.New(f.Label + " must be a host name, such as web.example.com")
		}
		return s, nil
	}
	if len(s) > 200 || control(s, false) {
		return nil, errors.New(f.Label + " may have at most 200 characters")
	}
	if f.Key == "asset" && !assetPattern.MatchString(s) {
		return nil, errors.New("The inventory asset is a key such as server:<ID>")
	}
	return s, nil
}

// ParseNetwork reads a prefix; the address must be the network's own.
func ParseNetwork(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || p.Addr().Is4In6() || p.Addr().Zone() != "" {
		return netip.Prefix{}, errors.New("Write a network as address and length, such as 192.0.2.0/24")
	}
	if p.Masked() != p {
		return netip.Prefix{}, errors.New(p.String() + " has host bits set. The network is " + p.Masked().String())
	}
	return p, nil
}

// ParseAddress reads one address, without a length or zone.
func ParseAddress(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, errors.New("Write one address, such as 192.0.2.10")
	}
	return a.Unmap(), nil
}

// ParseMAC reads a hardware address in any usual notation.
func ParseMAC(s string) (string, error) {
	h, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(h) != 6 && len(h) != 8 {
		return "", errors.New("Write a MAC address such as 00:00:5e:00:53:01")
	}
	return strings.ToLower(h.String()), nil
}

// Ref names another object.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Object is one object of any kind.
type Object struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	Values      map[string]any    `json:"values"`
	Refs        map[string]Ref    `json:"refs"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Fields      map[string]string `json:"fields"`
	// Source is manual, import, agent, cloud or dhcp.
	Source string `json:"source"`
	// LastSeen is when an agent, provider or lease last reported it.
	LastSeen  *time.Time `json:"lastSeen"`
	Version   int        `json:"version"`
	UpdatedAt time.Time  `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
	// CanWrite says whether the caller may change it.
	CanWrite bool `json:"canWrite"`
	// ReservedUntil is when a reservation ends by itself.
	ReservedUntil *time.Time `json:"reservedUntil,omitempty"`
}

// Input is what a person writes down.
type Input struct {
	Values      map[string]any    `json:"values"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Fields      map[string]string `json:"fields"`
	Version     int               `json:"version"`
}

// Dependant is something that names an object.
type Dependant struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	// Effect is removed (it goes too), unlinked (it stays, without the
	// link), kept (it stays as it is) or blocks (it must go first).
	Effect string `json:"effect"`
}

func (in *Input) check() error {
	in.Description = strings.TrimSpace(in.Description)
	if len(in.Description) > 4000 || control(in.Description, true) {
		return errors.New("The description may have at most 4,000 characters")
	}
	tags := []string{}
	seen := map[string]bool{}
	for _, t := range in.Tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		if len(t) > 60 || control(t, false) || strings.Contains(t, ",") {
			return errors.New("A tag has at most 60 characters and no comma")
		}
		seen[strings.ToLower(t)] = true
		tags = append(tags, t)
	}
	if len(tags) > 20 {
		return errors.New("An object has at most 20 tags")
	}
	in.Tags = tags
	fields := map[string]string{}
	for k, v := range in.Fields {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" {
			continue
		}
		if len(k) > 60 || len(v) > 500 || control(k, false) || control(v, true) {
			return errors.New("A custom field has a name of at most 60 characters and a value of at most 500")
		}
		fields[k] = v
	}
	if len(fields) > 30 {
		return errors.New("An object has at most 30 custom fields")
	}
	in.Fields = fields
	return nil
}

// notFound, conflict and forbidden carry an answer's status.
type problem struct {
	status int
	text   string
	uses   []Dependant
}

func (p *problem) Error() string { return p.text }

func bad(format string, a ...any) error {
	return &problem{status: 400, text: fmt.Sprintf(format, a...)}
}
func clash(format string, a ...any) error {
	return &problem{status: 409, text: fmt.Sprintf(format, a...)}
}

var errMissing = &problem{status: 404, text: "Object not found"}
var errRefused = &problem{status: 403, text: "You may not change this. It needs the Inventory management right, or write permission on its prefix or site"}

func answer(w http.ResponseWriter, err error) {
	var p *problem
	switch {
	case errors.As(err, &p) && len(p.uses) > 0:
		platform.JSON(w, p.status, map[string]any{"error": p.text, "dependants": p.uses})
	case errors.As(err, &p):
		platform.Error(w, p.status, p.text)
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, errMissing.text)
	default:
		platform.Error(w, 500, "The network inventory could not be read or saved")
	}
}
