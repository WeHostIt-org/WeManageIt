package ipam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// What discovery reads belongs to the platform's Servers, cloud accounts and
// plugins, so these tables are the platform's (docs/TENANCY.md).
const discoverySchema = `CREATE TABLE ipam_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),discovery boolean NOT NULL DEFAULT false,cloud boolean NOT NULL DEFAULT false,
 minutes integer NOT NULL DEFAULT 15,stale_days integer NOT NULL DEFAULT 30,approve_dns boolean NOT NULL DEFAULT true,approval_groups text[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,ran_at timestamptz);
INSERT INTO ipam_settings DEFAULT VALUES;
CREATE TABLE ipam_sources(kind text NOT NULL CHECK(kind IN ('agent','cloud','dhcp')),ref text NOT NULL,name text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,vrf_id uuid REFERENCES ipam_vrfs(id) ON DELETE SET NULL,
 state text NOT NULL DEFAULT 'unknown',message text NOT NULL DEFAULT '',facts jsonb NOT NULL DEFAULT '{}',checked_at timestamptz,PRIMARY KEY(kind,ref));
CREATE TABLE ipam_sightings(vrf text NOT NULL,address inet NOT NULL,mac text NOT NULL,source text NOT NULL,interface text NOT NULL DEFAULT '',network cidr,first_seen timestamptz NOT NULL,last_seen timestamptz NOT NULL,PRIMARY KEY(vrf,address,mac,source));
CREATE TABLE ipam_findings(id uuid PRIMARY KEY,key text NOT NULL UNIQUE,kind text NOT NULL,subject text NOT NULL,detail text NOT NULL,vrf_id uuid,address_id uuid,mac text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL,last_seen timestamptz NOT NULL,ignored boolean NOT NULL DEFAULT false,reason text NOT NULL DEFAULT '',decided_by text NOT NULL DEFAULT '');
`

// Settings of discovery and DNS.
type Settings struct {
	// Discovery asks agents how their Servers are connected.
	Discovery bool `json:"discovery"`
	// Cloud writes down the addresses of cloud servers.
	Cloud bool `json:"cloud"`
	// Minutes is how often, StaleDays when an address counts as gone.
	Minutes   int `json:"minutes"`
	StaleDays int `json:"staleDays"`
	// ApproveDNS asks for an approval of every DNS change.
	ApproveDNS     bool     `json:"approveDns"`
	ApprovalGroups []string `json:"approvalGroups"`
	Version        int      `json:"version"`
}

func (m *Module) settings(ctx context.Context) (Settings, *time.Time, error) {
	var s Settings
	var ran *time.Time
	err := m.DB.QueryRow(ctx, `SELECT discovery,cloud,minutes,stale_days,approve_dns,approval_groups,version,ran_at FROM ipam_settings`).
		Scan(&s.Discovery, &s.Cloud, &s.Minutes, &s.StaleDays, &s.ApproveDNS, &s.ApprovalGroups, &s.Version, &ran)
	return s, ran, err
}

func (s *Settings) check() error {
	if s.Minutes < 5 || s.Minutes > 1440 {
		return bad("Look every 5 to 1,440 minutes")
	}
	if s.StaleDays < 1 || s.StaleDays > 365 {
		return bad("An address counts as gone after 1 to 365 days")
	}
	if s.ApprovalGroups == nil {
		s.ApprovalGroups = []string{}
	}
	if len(s.ApprovalGroups) > 20 {
		return bad("Name at most 20 groups")
	}
	for _, g := range s.ApprovalGroups {
		if !uuidPattern.MatchString(g) {
			return bad("Groups are named by their IDs")
		}
	}
	return nil
}

// Server is a Server with an agent.
type Server struct {
	ID, Agent, Name                       string
	Manufacturer, Model, Serial, AssetTag string
}

// CloudAddress is an address a cloud provider gave a server.
type CloudAddress struct {
	Address, Server, Provider string
}

// Lease is an address a DHCP server handed out.
type Lease struct {
	Address string `json:"address"`
	MAC     string `json:"mac"`
	Name    string `json:"name"`
}

// Source is where addresses are read from.
type Source struct {
	Kind            string     `json:"kind"`
	Ref             string     `json:"ref"`
	Name            string     `json:"name"`
	Enabled         bool       `json:"enabled"`
	RoutingDomainID string     `json:"routingDomainId"`
	State           string     `json:"state"`
	Message         string     `json:"message"`
	CheckedAt       *time.Time `json:"checkedAt"`
	// Interfaces, Routes and Neighbours are how many it reported.
	Interfaces int                          `json:"interfaces"`
	Neighbours int                          `json:"neighbours"`
	Routes     []agentprotocol.NetworkRoute `json:"routes"`
}

// Finding is a difference between what is written down and what was seen.
type Finding struct {
	ID string `json:"id"`
	// Kind is unknown (in use, not written down), network (a network in
	// use that is not), overlap (a Server's network and the plan differ),
	// duplicate (two devices), stale (gone) or unseen (never there).
	Kind            string    `json:"kind"`
	Subject         string    `json:"subject"`
	Detail          string    `json:"detail"`
	RoutingDomainID string    `json:"routingDomainId"`
	AddressID       string    `json:"addressId"`
	MAC             string    `json:"mac"`
	FirstSeen       time.Time `json:"firstSeen"`
	LastSeen        time.Time `json:"lastSeen"`
	Ignored         bool      `json:"ignored"`
	Reason          string    `json:"reason"`
	DecidedBy       string    `json:"decidedBy"`
	key             string
}

const mostFindings = 5000

// containerNames start interfaces that carry containers' own networks, which
// exist on every Server alike and are not part of the network.
var containerNames = []string{"docker", "br-", "veth", "cni", "flannel", "cali", "kube", "virbr", "lxc", "podman", "vxlan", "tap", "fwbr", "fwpr", "fwln"}

func containerInterface(name string) bool {
	for _, p := range containerNames {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Run looks around every few minutes while discovery is on.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if s, ran, err := m.settings(ctx); err == nil {
			if err := m.expireAll(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Network inventory: ended reservations could not be removed", "error", err)
			}
			// A request cut off by a restart, or that nobody answered, ends.
			_, _ = m.DB.Exec(ctx, `UPDATE ipam_dns_changes SET state=CASE state WHEN 'running' THEN 'failed' ELSE 'rejected' END,finished_at=$1::timestamptz,message=CASE state WHEN 'running' THEN 'It was interrupted. Compare the records and ask again' ELSE 'Nobody answered in time' END
 WHERE state='running' AND at<$1::timestamptz-interval '7 days 1 hour' OR state='approval' AND at<$1::timestamptz-interval '7 days 1 hour'`, m.now())
			if ran == nil || m.now().Sub(*ran) >= time.Duration(s.Minutes)*time.Minute {
				if err := m.Discover(ctx); err != nil && err != errLooking && ctx.Err() == nil {
					slog.ErrorContext(ctx, "Network inventory: discovery failed", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// runPause is how long after a look a person can make the sources be read
// again.
const runPause = time.Minute

var errLooking = clash("Discovery is looking already. Wait until it is done")

// Discover reads every source that is on, writes down what they report and
// compares it with the plan.
func (m *Module) Discover(ctx context.Context) error { return m.discover(ctx, 0) }

// discover is one look around at a time on every Core together. Sooner than
// pause after the last it asks no source again, and only compares.
func (m *Module) discover(ctx context.Context, pause time.Duration) error {
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	const key = `hashtext(current_schema() || ':wmi.ipam.discovery')`
	var mine bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(`+key+`)`).Scan(&mine); err != nil {
		return err
	}
	if !mine {
		return errLooking
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(`+key+`)`); err != nil {
			// The lock ends with its connection.
			_ = conn.Conn().Close(ctx)
		}
	}()
	s, ran, err := m.settings(ctx)
	if err != nil {
		return err
	}
	if ran != nil && m.now().Sub(*ran) < pause {
		// Only what was written down meanwhile is new.
		return m.compare(ctx, s)
	}
	var sources []Source
	if sources, err = m.sources(ctx, s); err != nil {
		return err
	}
	var servers map[string]Server
	if s.Discovery && m.Servers != nil {
		list, err := m.Servers(ctx)
		if err != nil {
			return err
		}
		servers = map[string]Server{}
		for _, x := range list {
			servers[x.ID] = x
		}
	}
	slots, wait := make(chan struct{}, 6), sync.WaitGroup{}
	for _, src := range sources {
		if !src.Enabled || ctx.Err() != nil {
			continue
		}
		slots <- struct{}{}
		wait.Add(1)
		go func() {
			defer func() { <-slots; wait.Done() }()
			ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			var err error
			facts := agentprotocol.NetworkFacts{}
			switch src.Kind {
			case "agent":
				server, ok := servers[src.Ref]
				if !ok || m.Facts == nil {
					return
				}
				if facts, err = m.Facts(ctx, server.Agent); err == nil && facts.State != agentprotocol.ExposureOK {
					err = errors.New(facts.Message)
				}
				if err == nil {
					err = m.takeFacts(ctx, server, facts)
				}
			case "cloud":
				err = m.takeCloud(ctx, src)
			case "dhcp":
				err = m.takeLeases(ctx, src)
			}
			state, message := "ok", ""
			if err != nil {
				state, message = "failed", clip(err.Error(), 500)
			}
			// Core shows counts and routes; neighbours are kept as sightings.
			kept, _ := json.Marshal(map[string]any{"interfaces": len(facts.Interfaces), "neighbours": len(facts.Neighbours), "routes": facts.Routes})
			_, _ = m.DB.Exec(ctx, `UPDATE ipam_sources SET state=$3,message=$4,checked_at=$5,facts=CASE WHEN $3='ok' THEN $6::jsonb ELSE facts END WHERE kind=$1 AND ref=$2`, src.Kind, src.Ref, state, message, m.now(), string(kept))
		}()
	}
	wait.Wait()
	if err := m.compare(ctx, s); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE ipam_settings SET ran_at=$1`, m.now())
	return err
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// sources lists the places addresses can be read from, adding new ones.
// Agents are read once discovery is on; a DHCP server only once someone
// turns it on.
func (m *Module) sources(ctx context.Context, s Settings) ([]Source, error) {
	keep, looked := []string{}, []string{}
	add := func(kind, ref, name string, enabled bool) error {
		keep = append(keep, kind+" "+ref)
		_, err := m.DB.Exec(ctx, `INSERT INTO ipam_sources(kind,ref,name,enabled) VALUES($1,$2,$3,$4) ON CONFLICT(kind,ref) DO UPDATE SET name=$3 WHERE ipam_sources.name<>$3`, kind, ref, clip(name, 200), enabled)
		return err
	}
	if s.Discovery && m.Servers != nil {
		list, err := m.Servers(ctx)
		if err != nil {
			return nil, err
		}
		looked = append(looked, "agent")
		for _, x := range list {
			if err := add("agent", x.ID, x.Name, true); err != nil {
				return nil, err
			}
		}
	}
	if s.Cloud && m.Cloud != nil {
		looked = append(looked, "cloud")
		if err := add("cloud", "cloud", "Cloud Servers", true); err != nil {
			return nil, err
		}
	}
	if m.Providers != nil {
		list, err := m.Providers(ctx)
		if err != nil {
			return nil, err
		}
		looked = append(looked, "dhcp")
		for _, p := range list {
			if p.Leases {
				if err := add("dhcp", p.ID, p.Name, false); err != nil {
					return nil, err
				}
			}
		}
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM ipam_sources WHERE kind=ANY($2) AND NOT (kind||' '||ref)=ANY($1)`, keep, looked); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT kind,ref,name,enabled,COALESCE(vrf_id::text,''),state,message,checked_at,facts FROM ipam_sources ORDER BY kind,lower(name),ref`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var x Source
		var facts []byte
		if err := rows.Scan(&x.Kind, &x.Ref, &x.Name, &x.Enabled, &x.RoutingDomainID, &x.State, &x.Message, &x.CheckedAt, &facts); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(facts, &x)
		if x.Routes == nil {
			x.Routes = []agentprotocol.NetworkRoute{}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

var discovered = &access{all: true, reads: true}

// sight remembers that an address was seen.
func (m *Module) sight(ctx context.Context, tx pgx.Tx, vrf, address, mac, source, iface string, network any) error {
	_, err := tx.Exec(ctx, `INSERT INTO ipam_sightings(vrf,address,mac,source,interface,network,first_seen,last_seen) VALUES($1,$2::inet,$3,$4,$5,$6::cidr,$7,$7)
 ON CONFLICT(vrf,address,mac,source) DO UPDATE SET last_seen=$7,interface=$5,network=COALESCE($6::cidr,ipam_sightings.network)`, vrf, address, mac, source, iface, network, m.now())
	return err
}

// mayTouch reports whether discovery may write to the address record a for
// the device in $3: one that is on the device's own interfaces already, or in
// a network the device was put in by a person, through its site or through an
// address somebody wrote down for it. What a Server says about any other
// address is kept as a sighting only: an agent that lies must not change
// records of networks it has nothing to do with. No device means a source
// that is itself the authority, such as a DHCP server.
const mayTouch = `($3::uuid IS NULL OR a.interface_id IN (SELECT id FROM ipam_interfaces WHERE device_id=$3::uuid) OR EXISTS(SELECT 1 FROM ipam_prefixes p JOIN ipam_devices d ON d.id=$3::uuid
 WHERE p.tenant_id=1 AND p.vrf_id IS NOT DISTINCT FROM a.vrf_id AND p.prefix>>=a.address AND p.status<>'container'
 AND NOT EXISTS(SELECT 1 FROM ipam_prefixes q WHERE q.tenant_id=1 AND q.vrf_id IS NOT DISTINCT FROM a.vrf_id AND q.prefix>>=a.address AND masklen(q.prefix)>masklen(p.prefix))
 AND (p.site_id=d.site_id OR EXISTS(SELECT 1 FROM ipam_addresses o JOIN ipam_interfaces i ON i.id=o.interface_id WHERE i.device_id=d.id AND o.tenant_id=1 AND o.source<>'agent' AND o.vrf_id IS NOT DISTINCT FROM p.vrf_id AND p.prefix>>=o.address))))`

// note writes down an address that was seen, or that it was seen again. What
// a person wrote stays as it is.
func (m *Module) note(ctx context.Context, tx pgx.Tx, source, vrf string, device any, values map[string]any, fields map[string]string) (created bool, err error) {
	k, _ := kindOf(kindAddresses)
	now := m.now()
	tag, err := tx.Exec(ctx, `UPDATE ipam_addresses a SET last_seen=$4,mac=CASE WHEN mac='' THEN $5 ELSE mac END,interface_id=COALESCE(interface_id,$6::uuid) WHERE tenant_id=1 AND COALESCE(vrf_id::text,'')=$1 AND address=$2::inet AND `+mayTouch,
		vrf, values["address"], device, now, orEmpty(values["mac"]), values["interface"])
	if err != nil || tag.RowsAffected() > 0 {
		return false, err
	}
	var there bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ipam_addresses WHERE tenant_id=1 AND COALESCE(vrf_id::text,'')=$1 AND address=$2::inet)`, vrf, values["address"]).Scan(&there); err != nil || there {
		return false, err
	}
	if vrf != "" {
		values["routingDomain"] = vrf
	}
	_, _, err = m.save(ctx, tx, writer{name: "Discovery", source: source, access: discovered, seen: &now}, k, "", Input{Values: values, Fields: fields})
	var p *problem
	if errors.As(err, &p) {
		// One value that does not fit never stops the rest.
		return false, nil
	}
	return err == nil, err
}

func orEmpty(v any) string { s, _ := v.(string); return s }

// takeFacts writes down one Server's device, interfaces and addresses, and
// remembers its neighbours. What an agent says is not trusted: names and
// addresses are checked like a person's.
func (m *Module) takeFacts(ctx context.Context, s Server, f agentprotocol.NetworkFacts) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lock(ctx, tx); err != nil {
		return err
	}
	now := m.now()
	w := writer{name: "Discovery", source: "agent", access: discovered, seen: &now, environment: s.ID}
	var device, vrf string
	made := 0
	err = tx.QueryRow(ctx, `UPDATE ipam_devices SET last_seen=$2 WHERE environment_id=$1::uuid AND tenant_id=1 RETURNING id::text,COALESCE(vrf_id::text,'')`, s.ID, now).Scan(&device, &vrf)
	if errors.Is(err, pgx.ErrNoRows) {
		k, _ := kindOf(kindDevices)
		in := Input{Values: map[string]any{"name": s.Name, "role": "server", "status": "active", "asset": "server:" + s.ID, "manufacturer": s.Manufacturer, "model": s.Model, "serial": s.Serial, "assetTag": s.AssetTag}}
		if s.AssetTag != "" {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ipam_devices WHERE tenant_id=1 AND asset_tag=$1)`, s.AssetTag).Scan(&taken); err != nil {
				return err
			}
			if taken {
				in.Values["assetTag"] = ""
			}
		}
		_, o, err := m.save(ctx, tx, w, k, "", in)
		if err != nil {
			return err
		}
		device = o.ID
		made++
	} else if err != nil {
		return err
	}
	w.environment = ""
	ik, _ := kindOf(kindInterfaces)
	seen := map[string]bool{}
	for n, i := range f.Interfaces {
		if n >= agentprotocol.MaxNetworkInterfaces || containerInterface(i.Name) || i.Virtual && len(i.Addresses) == 0 {
			continue
		}
		if i.Name == "" || len(i.Name) > 60 || control(i.Name, false) {
			continue
		}
		mac, err := ParseMAC(i.MAC)
		if err != nil {
			mac = ""
		}
		var id string
		err = tx.QueryRow(ctx, `UPDATE ipam_interfaces SET last_seen=$3,mac=CASE WHEN source='agent' OR mac='' THEN $4 ELSE mac END,speed=CASE WHEN source='agent' THEN COALESCE($5,speed) ELSE speed END,mtu=CASE WHEN source='agent' THEN $6 ELSE mtu END
 WHERE device_id=$1::uuid AND name=$2 RETURNING id::text`, device, i.Name, now, mac, positive(i.SpeedMbps, 1000000), positive(i.MTU, 65536)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			kind := "copper"
			switch {
			case strings.HasPrefix(i.Name, "bond"):
				kind = "bond"
			case strings.HasPrefix(i.Name, "wl"):
				kind = "wireless"
			case strings.HasPrefix(i.Name, "vmbr"):
				kind = "bridge"
			case i.Virtual:
				kind = "virtual"
			}
			values := map[string]any{"name": i.Name, "device": device, "mac": mac, "type": kind}
			if v := positive(i.SpeedMbps, 1000000); v != nil {
				values["speed"] = *v
			}
			if v := positive(i.MTU, 65536); v != nil {
				values["mtu"] = *v
			}
			_, o, err := m.save(ctx, tx, w, ik, "", Input{Values: values})
			if err != nil {
				return err
			}
			id = o.ID
			made++
		} else if err != nil {
			return err
		}
		seen[i.Name] = true
		for n, text := range i.Addresses {
			p, err := netip.ParsePrefix(text)
			if n >= agentprotocol.MaxNetworkAddresses || err != nil || !plain(p.Addr()) {
				continue
			}
			values := map[string]any{"address": p.Addr().String(), "interface": id, "mac": mac, "status": "assigned"}
			created, err := m.note(ctx, tx, "agent", vrf, device, values, nil)
			if err != nil {
				return err
			}
			if created {
				made++
			}
			if err := m.sight(ctx, tx, vrf, p.Addr().String(), mac, s.ID, i.Name, p.Masked().String()); err != nil {
				return err
			}
		}
	}
	for n, x := range f.Neighbours {
		a, err := ParseAddress(x.Address)
		mac, err2 := ParseMAC(x.MAC)
		if n >= agentprotocol.MaxNetworkNeighbours || err != nil || err2 != nil || !plain(a) || !seen[x.Interface] {
			continue
		}
		if err := m.sight(ctx, tx, vrf, a.String(), mac, s.ID, x.Interface, nil); err != nil {
			return err
		}
		// A record that exists was seen; one that does not is a finding, not
		// a new record.
		if _, err := tx.Exec(ctx, `UPDATE ipam_addresses a SET last_seen=$4 WHERE tenant_id=1 AND COALESCE(vrf_id::text,'')=$1 AND address=$2::inet AND `+mayTouch, vrf, a.String(), device, now); err != nil {
			return err
		}
	}
	if made > 0 {
		if err := platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "ipam.discover", Resource: s.Name, Outcome: "success", Details: map[string]any{"added": made}}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func positive(n, most int) *int {
	if n <= 0 || n > most {
		return nil
	}
	return &n
}

// plain reports an address that says something about the network.
func plain(a netip.Addr) bool {
	return a.IsValid() && a.Zone() == "" && !a.Is4In6() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() && !a.IsLinkLocalUnicast()
}

func (m *Module) takeCloud(ctx context.Context, src Source) error {
	if m.Cloud == nil {
		return nil
	}
	list, err := m.Cloud(ctx)
	if err != nil {
		return err
	}
	return m.takeList(ctx, src, len(list), func(i int) (map[string]any, map[string]string) {
		x := list[i]
		return map[string]any{"address": x.Address, "status": "assigned"}, map[string]string{"Cloud server": clip(x.Server, 200), "Provider": clip(x.Provider, 200)}
	})
}

func (m *Module) takeLeases(ctx context.Context, src Source) error {
	if m.Leases == nil {
		return nil
	}
	list, err := m.Leases(ctx, src.Ref)
	if err != nil {
		return err
	}
	return m.takeList(ctx, src, len(list), func(i int) (map[string]any, map[string]string) {
		x := list[i]
		values, fields := map[string]any{"address": x.Address, "status": "dhcp"}, map[string]string{}
		if mac, err := ParseMAC(x.MAC); err == nil {
			values["mac"] = mac
		}
		if name := clip(strings.TrimSpace(x.Name), 200); name != "" && !control(name, false) {
			fields["Host name"] = name
		}
		return values, fields
	})
}

// takeList writes down addresses a provider or DHCP server lists.
func (m *Module) takeList(ctx context.Context, src Source, n int, item func(int) (map[string]any, map[string]string)) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lock(ctx, tx); err != nil {
		return err
	}
	made := 0
	for i := range min(n, most) {
		values, fields := item(i)
		a, err := ParseAddress(orEmpty(values["address"]))
		if err != nil || !plain(a) {
			continue
		}
		values["address"] = a.String()
		created, err := m.note(ctx, tx, src.Kind, src.RoutingDomainID, nil, values, fields)
		if err != nil {
			return err
		}
		if created {
			made++
		}
	}
	if src.Kind == "dhcp" {
		// A lease that ended is no record any more, unless someone changed it.
		if _, err := tx.Exec(ctx, `DELETE FROM ipam_addresses WHERE tenant_id=1 AND source='dhcp' AND status='dhcp' AND version=1 AND COALESCE(vrf_id::text,'')=$1 AND last_seen<$2`, src.RoutingDomainID, m.now().Add(-24*time.Hour)); err != nil {
			return err
		}
	}
	if made > 0 {
		if err := platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "ipam.discover", Resource: src.Name, Outcome: "success", Details: map[string]any{"added": made}}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// expireAll removes the platform's reservations whose time is over; a
// tenant's go when it next reserves.
func (m *Module) expireAll(ctx context.Context) error {
	var due bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ipam_addresses WHERE tenant_id=1 AND status='reserved' AND reserved_until<$1) OR EXISTS(SELECT 1 FROM ipam_prefixes WHERE tenant_id=1 AND status='reserved' AND reserved_until<$1)`, m.now()).Scan(&due); err != nil || !due {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lock(ctx, tx); err != nil {
		return err
	}
	if err = m.expire(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// plan is what the comparison looks at.
type plan struct {
	prefixes  []planPrefix
	addresses []planAddress
	sightings []sighting
}
type planPrefix struct {
	vrf    string
	prefix netip.Prefix
	status string
}
type planAddress struct {
	id, vrf              string
	address              netip.Addr
	status, role, source string
	lastSeen             *time.Time
	created              time.Time
}
type sighting struct {
	vrf     string
	address netip.Addr
	mac     string
	source  string
	name    string
	iface   string
	// network is set for a Server's own addresses.
	network netip.Prefix
	last    time.Time
}

// judge finds where the plan and what was seen differ.
func judge(p plan, now time.Time, fresh, stale time.Duration) []Finding {
	out := []Finding{}
	type place struct {
		vrf     string
		address netip.Addr
	}
	known := map[place]planAddress{}
	for _, a := range p.addresses {
		known[place{a.vrf, a.address}] = a
	}
	exact := map[string]bool{}
	by := map[string][]planPrefix{}
	for _, x := range p.prefixes {
		exact[x.vrf+" "+x.prefix.String()] = true
		by[x.vrf] = append(by[x.vrf], x)
	}
	// around is the smallest documented prefix that holds an address.
	around := func(vrf string, a netip.Addr) (planPrefix, bool) {
		var best planPrefix
		found := false
		for _, x := range by[vrf] {
			if x.prefix.Contains(a) && (!found || x.prefix.Bits() > best.prefix.Bits()) {
				best, found = x, true
			}
		}
		return best, found
	}
	type network struct {
		vrf    string
		prefix netip.Prefix
	}
	watched := map[network]bool{}
	seen := map[place][]sighting{}
	order := []place{}
	reported := map[network]bool{}
	for _, s := range p.sightings {
		if now.Sub(s.last) > stale {
			continue
		}
		if s.network.IsValid() && s.network.Bits() < s.address.BitLen()-1 {
			n := network{s.vrf, s.network}
			watched[n] = true
			if !reported[n] && !exact[s.vrf+" "+s.network.String()] {
				reported[n] = true
				f := Finding{Kind: "network", Subject: s.network.String(), RoutingDomainID: s.vrf, LastSeen: s.last, key: "network " + s.vrf + " " + s.network.String(),
					Detail: fmt.Sprintf("%s uses it on %s, and it is not written down", s.name, s.iface)}
				if in, ok := around(s.vrf, s.address); ok && in.prefix.Bits() > s.network.Bits() {
					f.Kind, f.Detail = "overlap", fmt.Sprintf("%s uses this network on %s, but the plan has %s", s.name, s.iface, in.prefix)
				}
				out = append(out, f)
			}
		}
		at := place{s.vrf, s.address}
		if _, ok := seen[at]; !ok {
			order = append(order, at)
		}
		seen[at] = append(seen[at], s)
	}
	for _, at := range order {
		list := seen[at]
		rec, written := known[at]
		macs, latest := map[string]string{}, list[0]
		for _, s := range list {
			if s.last.After(latest.last) {
				latest = s
			}
			if s.mac != "" && now.Sub(s.last) <= fresh {
				macs[s.mac] = s.name
			}
		}
		if len(macs) > 1 && rec.role != "shared" {
			names := []string{}
			for mac := range macs {
				names = append(names, mac)
			}
			sort.Strings(names)
			out = append(out, Finding{Kind: "duplicate", Subject: at.address.String(), RoutingDomainID: at.vrf, AddressID: rec.id, LastSeen: latest.last, key: "duplicate " + at.vrf + " " + at.address.String(),
				Detail: "Several devices answer for it: " + strings.Join(names, ", ")})
		}
		if _, ok := around(at.vrf, at.address); !written && ok {
			out = append(out, Finding{Kind: "unknown", Subject: at.address.String(), RoutingDomainID: at.vrf, MAC: latest.mac, LastSeen: latest.last, key: "unknown " + at.vrf + " " + at.address.String(),
				Detail: fmt.Sprintf("%s sees it on %s as %s", latest.name, latest.iface, latest.mac)})
		}
	}
	for _, a := range p.addresses {
		if a.status == "reserved" || a.status == "deprecated" {
			continue
		}
		// A Server that may not write to the record saw it all the same.
		for _, s := range seen[place{a.vrf, a.address}] {
			if a.lastSeen == nil || s.last.After(*a.lastSeen) {
				a.lastSeen = &s.last
			}
		}
		if a.lastSeen != nil {
			if now.Sub(*a.lastSeen) > stale {
				out = append(out, Finding{Kind: "stale", Subject: a.address.String(), RoutingDomainID: a.vrf, AddressID: a.id, LastSeen: *a.lastSeen, key: "stale " + a.id, Detail: "Nothing has reported it since " + a.lastSeen.Format("2006-01-02")})
			}
			continue
		}
		if now.Sub(a.created) <= stale {
			continue
		}
		for n := range watched {
			if n.vrf == a.vrf && n.prefix.Contains(a.address) {
				out = append(out, Finding{Kind: "unseen", Subject: a.address.String(), RoutingDomainID: a.vrf, AddressID: a.id, LastSeen: a.created, key: "unseen " + a.id, Detail: "It is written down as in use, but no Server in " + n.prefix.String() + " has ever seen it"})
				break
			}
		}
	}
	if len(out) > mostFindings {
		out = out[:mostFindings]
	}
	return out
}

// compare refreshes the findings.
func (m *Module) compare(ctx context.Context, s Settings) error {
	var p plan
	stale := time.Duration(s.StaleDays) * 24 * time.Hour
	fresh := max(time.Hour, 3*time.Duration(s.Minutes)*time.Minute)
	if _, err := m.DB.Exec(ctx, `DELETE FROM ipam_sightings WHERE last_seen<$1`, m.now().Add(-stale)); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(vrf_id::text,''),prefix::text,status FROM ipam_prefixes WHERE tenant_id=1 ORDER BY prefix`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var x planPrefix
		var text string
		if err = rows.Scan(&x.vrf, &text, &x.status); err != nil {
			break
		}
		if x.prefix, err = netip.ParsePrefix(text); err == nil {
			p.prefixes = append(p.prefixes, x)
		}
	}
	rows.Close()
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	if rows, err = m.DB.Query(ctx, `SELECT id::text,COALESCE(vrf_id::text,''),host(address),status,role,source,last_seen,created_at FROM ipam_addresses WHERE tenant_id=1 ORDER BY address`); err != nil {
		return err
	}
	for rows.Next() {
		var x planAddress
		var text string
		if err = rows.Scan(&x.id, &x.vrf, &text, &x.status, &x.role, &x.source, &x.lastSeen, &x.created); err != nil {
			break
		}
		if x.address, err = netip.ParseAddr(text); err == nil {
			p.addresses = append(p.addresses, x)
		}
	}
	rows.Close()
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	if rows, err = m.DB.Query(ctx, `SELECT g.vrf,host(g.address),g.mac,g.source,COALESCE(NULLIF(d.name,''),'A Server'),g.interface,COALESCE(g.network::text,''),g.last_seen FROM ipam_sightings g
 LEFT JOIN ipam_sources d ON d.kind='agent' AND d.ref=g.source ORDER BY g.address,g.mac,g.source LIMIT 500000`); err != nil {
		return err
	}
	for rows.Next() {
		var x sighting
		var text, network string
		if err = rows.Scan(&x.vrf, &text, &x.mac, &x.source, &x.name, &x.iface, &network, &x.last); err != nil {
			break
		}
		if network != "" {
			x.network, _ = netip.ParsePrefix(network)
		}
		if x.address, err = netip.ParseAddr(text); err == nil {
			p.sightings = append(p.sightings, x)
		}
	}
	rows.Close()
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	list := judge(p, m.now(), fresh, stale)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	keys := []string{}
	for _, f := range list {
		keys = append(keys, f.key)
		var vrf, address any
		if f.RoutingDomainID != "" {
			vrf = f.RoutingDomainID
		}
		if f.AddressID != "" {
			address = f.AddressID
		}
		if _, err = tx.Exec(ctx, `INSERT INTO ipam_findings(id,key,kind,subject,detail,vrf_id,address_id,mac,first_seen,last_seen) VALUES($1::uuid,$2,$3,$4,$5,$6::uuid,$7::uuid,$8,$9,$10)
 ON CONFLICT(key) DO UPDATE SET kind=$3,detail=$5,address_id=$7::uuid,mac=$8,last_seen=$10`, platform.ID(), f.key, f.Kind, f.Subject, f.Detail, vrf, address, f.MAC, m.now(), f.LastSeen); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM ipam_findings WHERE NOT key=ANY($1)`, keys); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (m *Module) findings(ctx context.Context) ([]Finding, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,subject,detail,COALESCE(vrf_id::text,''),COALESCE(address_id::text,''),mac,first_seen,last_seen,ignored,reason,decided_by FROM ipam_findings
 ORDER BY ignored,array_position(ARRAY['duplicate','overlap','network','unknown','stale','unseen'],kind),subject LIMIT $1`, mostFindings)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Finding{}
	for rows.Next() {
		var f Finding
		if err := rows.Scan(&f.ID, &f.Kind, &f.Subject, &f.Detail, &f.RoutingDomainID, &f.AddressID, &f.MAC, &f.FirstSeen, &f.LastSeen, &f.Ignored, &f.Reason, &f.DecidedBy); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
