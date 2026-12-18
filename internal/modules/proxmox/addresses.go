package proxmox

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The address registry: guest networks the operator defines (CIDR,
// gateway, DNS, reserved ranges and pools) and every address recorded on
// them. The create wizard takes the next free address from a pool. It
// works for networks outside Proxmox too.
const addressSchema = `
CREATE TABLE IF NOT EXISTS proxmox_networks (
 id uuid PRIMARY KEY,
 name text NOT NULL,
 cidr text NOT NULL,
 gateway text NOT NULL DEFAULT '',
 dns jsonb NOT NULL DEFAULT '[]',
 search_domain text NOT NULL DEFAULT '',
 reserved jsonb NOT NULL DEFAULT '[]',
 pools jsonb NOT NULL DEFAULT '[]',
 bridge text NOT NULL DEFAULT '',
 vlan integer NOT NULL DEFAULT 0,
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE proxmox_networks ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE proxmox_networks DROP CONSTRAINT IF EXISTS proxmox_networks_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_networks_tenant_name ON proxmox_networks(tenant_id,name);
CREATE TABLE IF NOT EXISTS proxmox_addresses (
 id uuid PRIMARY KEY,
 network_id uuid NOT NULL,
 address text NOT NULL,
 integration_id uuid,
 vmid integer NOT NULL DEFAULT 0,
 guest text NOT NULL DEFAULT '',
 source text NOT NULL DEFAULT 'manual',
 note text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(network_id, address)
);
`

// GuestNetwork is a network guests get addresses on. Reserved and Pools
// are ranges written first-last (or one address).
type GuestNetwork struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	CIDR         string    `json:"cidr"`
	Gateway      string    `json:"gateway"`
	DNS          []string  `json:"dns"`
	SearchDomain string    `json:"searchDomain"`
	Reserved     []string  `json:"reserved"`
	Pools        []string  `json:"pools"`
	Bridge       string    `json:"bridge"`
	VLAN         int       `json:"vlan"`
	Version      int       `json:"version"`
	UpdatedAt    time.Time `json:"updatedAt"`
	// Used and Free count addresses in the pools.
	Used int `json:"used"`
	Free int `json:"free"`
}

// AddressRecord is an address recorded on a network.
type AddressRecord struct {
	ID          string    `json:"id"`
	NetworkID   string    `json:"networkId"`
	Address     string    `json:"address"`
	Integration string    `json:"integration"`
	VMID        int       `json:"vmid"`
	Guest       string    `json:"guest"`
	Source      string    `json:"source"`
	Note        string    `json:"note"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (m *Module) registerAddresses(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-provisioning/networks", m.listNetworks)
	mux.HandleFunc("POST /api/proxmox-provisioning/networks", m.saveNetwork)
	mux.HandleFunc("PUT /api/proxmox-provisioning/networks/{network}", m.saveNetwork)
	mux.HandleFunc("DELETE /api/proxmox-provisioning/networks/{network}", m.removeNetwork)
	mux.HandleFunc("GET /api/proxmox-provisioning/networks/{network}/addresses", m.listAddresses)
	mux.HandleFunc("POST /api/proxmox-provisioning/networks/{network}/addresses", m.recordAddress)
	mux.HandleFunc("DELETE /api/proxmox-provisioning/networks/{network}/addresses/{address}", m.releaseAddress)
}

// span is an inclusive range of addresses.
type span struct{ first, last *big.Int }

func ipInt(ip net.IP) *big.Int {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return new(big.Int).SetBytes(ip)
}

func intIP(n *big.Int, v4 bool) net.IP {
	size := 16
	if v4 {
		size = 4
	}
	b := n.Bytes()
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return net.IP(out)
}

// parseRange reads "a-b" or "a" inside the network.
func parseRange(s string, network *net.IPNet) (span, error) {
	first, last, _ := strings.Cut(strings.TrimSpace(s), "-")
	a, b := net.ParseIP(strings.TrimSpace(first)), net.ParseIP(strings.TrimSpace(last))
	if last == "" {
		b = a
	}
	if a == nil || b == nil || !network.Contains(a) || !network.Contains(b) {
		return span{}, fmt.Errorf("%q is not a range inside %s", s, network)
	}
	sp := span{ipInt(a), ipInt(b)}
	if sp.first.Cmp(sp.last) > 0 {
		return span{}, fmt.Errorf("%q ends before it starts", s)
	}
	return sp, nil
}

func checkNetwork(n *GuestNetwork) (*net.IPNet, error) {
	n.Name = strings.TrimSpace(n.Name)
	_, network, err := net.ParseCIDR(strings.TrimSpace(n.CIDR))
	switch {
	case n.Name == "" || len(n.Name) > 80:
		return nil, errors.New("Name the network with up to 80 characters")
	case err != nil:
		return nil, errors.New("Give the network as CIDR, such as 10.0.0.0/24")
	case n.Gateway != "" && (net.ParseIP(n.Gateway) == nil || !network.Contains(net.ParseIP(n.Gateway))):
		return nil, errors.New("The gateway must be an address in the network")
	case n.Bridge != "" && !nodeName.MatchString(n.Bridge):
		return nil, errors.New("Name the bridge as Proxmox does, such as vmbr0")
	case n.VLAN < 0 || n.VLAN > 4094:
		return nil, errors.New("A VLAN tag is 1 to 4094, or 0 for none")
	case len(n.Reserved) > 100 || len(n.Pools) > 20 || len(n.DNS) > 6:
		return nil, errors.New("Keep to 100 reserved ranges, 20 pools and 6 DNS servers")
	}
	n.CIDR = network.String()
	for _, d := range n.DNS {
		if net.ParseIP(d) == nil {
			return nil, fmt.Errorf("DNS server %q is not an IP address", d)
		}
	}
	for _, r := range append(append([]string{}, n.Reserved...), n.Pools...) {
		if _, err := parseRange(r, network); err != nil {
			return nil, err
		}
	}
	if n.DNS == nil {
		n.DNS = []string{}
	}
	if n.Reserved == nil {
		n.Reserved = []string{}
	}
	if n.Pools == nil {
		n.Pools = []string{}
	}
	return network, nil
}

const networkColumns = `id::text,name,cidr,gateway,dns,search_domain,reserved,pools,bridge,vlan,version,updated_at`

func scanNetwork(row interface{ Scan(...any) error }) (GuestNetwork, error) {
	var n GuestNetwork
	err := row.Scan(&n.ID, &n.Name, &n.CIDR, &n.Gateway, &n.DNS, &n.SearchDomain, &n.Reserved, &n.Pools, &n.Bridge, &n.VLAN, &n.Version, &n.UpdatedAt)
	return n, err
}

func (m *Module) network(ctx context.Context, id string) (GuestNetwork, error) {
	return scanNetwork(m.DB.QueryRow(ctx, `SELECT `+networkColumns+` FROM proxmox_networks WHERE id::text=$1 OR name=$1 ORDER BY id::text=$1 DESC LIMIT 1`, id))
}

func (m *Module) listNetworks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+networkColumns+` FROM proxmox_networks ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load the networks")
		return
	}
	list := []GuestNetwork{}
	for rows.Next() {
		if n, err := scanNetwork(rows); err == nil {
			list = append(list, n)
		}
	}
	rows.Close()
	for i := range list {
		used, free, _ := m.poolUse(ctx, list[i])
		list[i].Used, list[i].Free = used, free
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GuestNetwork
	if !platform.Decode(w, r, &in) {
		return
	}
	cidr, err := checkNetwork(&in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("network")
	// Networks may not overlap: an address belongs to one network. The check
	// and the save hold one lock, so two saves cannot both pass it.
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the network")
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('proxmox_networks'))`); err != nil {
		platform.Error(w, 500, "Could not save the network")
		return
	}
	if rows, qerr := tx.Query(ctx, `SELECT id::text,name,cidr FROM proxmox_networks WHERE tenant_id=$1`, tenantOf(ctx)); qerr == nil {
		overlap := ""
		for rows.Next() {
			var oid, oname, ocidr string
			if rows.Scan(&oid, &oname, &ocidr) != nil || oid == id {
				continue
			}
			if _, other, perr := net.ParseCIDR(ocidr); perr == nil && (other.Contains(cidr.IP) || cidr.Contains(other.IP)) && overlap == "" {
				overlap = in.CIDR + " overlaps " + oname + " (" + ocidr + ")"
			}
		}
		rows.Close()
		if overlap != "" {
			platform.Error(w, 409, overlap)
			return
		}
	}
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO proxmox_networks(id,name,cidr,gateway,dns,search_domain,reserved,pools,bridge,vlan,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, in.Name, in.CIDR, in.Gateway, in.DNS, in.SearchDomain, in.Reserved, in.Pools, in.Bridge, in.VLAN, m.now())
	} else {
		var n int64
		tag, e := tx.Exec(ctx, `UPDATE proxmox_networks SET name=$2,cidr=$3,gateway=$4,dns=$5,search_domain=$6,reserved=$7,pools=$8,bridge=$9,vlan=$10,version=version+1,updated_at=$11 WHERE id::text=$1 AND version=$12`,
			id, in.Name, in.CIDR, in.Gateway, in.DNS, in.SearchDomain, in.Reserved, in.Pools, in.Bridge, in.VLAN, m.now(), in.Version)
		err = e
		if e == nil {
			n = tag.RowsAffected()
		}
		if err == nil && n == 0 {
			platform.Error(w, 409, "The network changed since you opened it, or is gone; reload and try again")
			return
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			platform.Error(w, 409, "Another network is named "+in.Name)
			return
		}
		platform.Error(w, 500, "Could not save the network")
		return
	}
	platform.Audit(m.DB, r, "proxmox.addresses.network.save", id, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("network")
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM proxmox_addresses WHERE network_id::text=$1`, id).Scan(&n)
	if n > 0 {
		platform.Error(w, 409, fmt.Sprintf("%d addresses are recorded on this network; release them first", n))
		return
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM proxmox_networks WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Network not found")
		return
	}
	platform.Audit(m.DB, r, "proxmox.addresses.network.delete", id, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) addresses(ctx context.Context, networkID string) ([]AddressRecord, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,network_id::text,address,COALESCE(integration_id::text,''),vmid,guest,source,note,created_by,created_at FROM proxmox_addresses WHERE network_id::text=$1`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AddressRecord{}
	for rows.Next() {
		var a AddressRecord
		if rows.Scan(&a.ID, &a.NetworkID, &a.Address, &a.Integration, &a.VMID, &a.Guest, &a.Source, &a.Note, &a.CreatedBy, &a.CreatedAt) == nil {
			out = append(out, a)
		}
	}
	// Numeric order.
	sortAddresses(out)
	return out, rows.Err()
}

func sortAddresses(list []AddressRecord) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && ipLess(list[j].Address, list[j-1].Address); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func ipLess(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	if x == nil || y == nil {
		return a < b
	}
	return ipInt(x).Cmp(ipInt(y)) < 0
}

// AddressList is a network's recorded addresses and its next free one.
type AddressList struct {
	Network   GuestNetwork    `json:"network"`
	Addresses []AddressRecord `json:"addresses"`
	NextFree  string          `json:"nextFree"`
}

func (m *Module) listAddresses(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	n, err := m.network(ctx, r.PathValue("network"))
	if err != nil {
		platform.Error(w, 404, "Network not found")
		return
	}
	list, err := m.addresses(ctx, n.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the addresses")
		return
	}
	n.Used, n.Free, _ = m.poolUse(ctx, n)
	next, _ := m.nextFree(ctx, n)
	platform.JSON(w, 200, AddressList{Network: n, Addresses: list, NextFree: next})
}

// AddressInput records an address. An empty Address takes the next free
// one from the network's pools.
type AddressInput struct {
	Address     string `json:"address"`
	Integration string `json:"integration"`
	VMID        int    `json:"vmid"`
	Guest       string `json:"guest"`
	Note        string `json:"note"`
}

func (m *Module) recordAddress(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AddressInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	n, err := m.network(ctx, r.PathValue("network"))
	if err != nil {
		platform.Error(w, 404, "Network not found")
		return
	}
	a, err := m.reserve(ctx, n, in, platform.CurrentUser(r).Username, "manual")
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not record the address")
		}
		return
	}
	platform.Audit(m.DB, r, "proxmox.addresses.record", n.Name+"/"+a.Address, "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, a)
}

// reserve records an address on a network, or the next free one.
func (m *Module) reserve(ctx context.Context, n GuestNetwork, in AddressInput, by, source string) (AddressRecord, error) {
	_, network, err := net.ParseCIDR(n.CIDR)
	if err != nil {
		return AddressRecord{}, err
	}
	if in.Address == "" {
		if in.Address, err = m.nextFree(ctx, n); err != nil {
			return AddressRecord{}, &provisionError{409, err.Error()}
		}
		if source == "manual" {
			source = "allocated"
		}
	}
	ip := net.ParseIP(in.Address)
	switch {
	case ip == nil || !network.Contains(ip):
		return AddressRecord{}, &provisionError{400, in.Address + " is not an address in " + n.CIDR}
	case n.Gateway != "" && ip.Equal(net.ParseIP(n.Gateway)):
		return AddressRecord{}, &provisionError{409, in.Address + " is the network's gateway"}
	case len(in.Note) > 500 || len(in.Guest) > 120:
		return AddressRecord{}, &provisionError{400, "Keep the note under 500 characters"}
	}
	a := AddressRecord{ID: platform.ID(), NetworkID: n.ID, Address: ip.String(), Integration: in.Integration, VMID: in.VMID, Guest: in.Guest, Source: source, Note: in.Note, CreatedBy: by, CreatedAt: m.now()}
	var integration any
	if in.Integration != "" {
		integration = in.Integration
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_addresses(id,network_id,address,integration_id,vmid,guest,source,note,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		a.ID, a.NetworkID, a.Address, integration, a.VMID, a.Guest, a.Source, a.Note, a.CreatedBy, a.CreatedAt); err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			var owner string
			_ = m.DB.QueryRow(ctx, `SELECT guest FROM proxmox_addresses WHERE network_id::text=$1 AND address=$2`, n.ID, a.Address).Scan(&owner)
			return AddressRecord{}, &provisionError{409, a.Address + " is already recorded" + map[bool]string{true: " for " + owner, false: ""}[owner != ""]}
		}
		return AddressRecord{}, err
	}
	return a, nil
}

func (m *Module) releaseAddress(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `DELETE FROM proxmox_addresses WHERE network_id::text=$1 AND (id::text=$2 OR address=$2)`, r.PathValue("network"), r.PathValue("address"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Address not found")
		return
	}
	platform.Audit(m.DB, r, "proxmox.addresses.release", r.PathValue("network")+"/"+r.PathValue("address"), "success")
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// nextFree is the lowest pool address not recorded, reserved or the
// gateway.
func (m *Module) nextFree(ctx context.Context, n GuestNetwork) (string, error) {
	_, network, err := net.ParseCIDR(n.CIDR)
	if err != nil {
		return "", err
	}
	if len(n.Pools) == 0 {
		return "", errors.New(n.Name + " has no address pool")
	}
	taken, err := m.taken(ctx, n, network)
	if err != nil {
		return "", err
	}
	v4 := network.IP.To4() != nil
	for _, p := range n.Pools {
		sp, err := parseRange(p, network)
		if err != nil {
			continue
		}
		for i, checked := new(big.Int).Set(sp.first), 0; i.Cmp(sp.last) <= 0 && checked < 1<<16; i, checked = i.Add(i, big.NewInt(1)), checked+1 {
			if !taken(i) {
				return intIP(i, v4).String(), nil
			}
		}
	}
	return "", errors.New("Every address in " + n.Name + "'s pools is taken")
}

// taken reports whether an address is recorded, reserved or the gateway.
func (m *Module) taken(ctx context.Context, n GuestNetwork, network *net.IPNet) (func(*big.Int) bool, error) {
	list, err := m.addresses(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, a := range list {
		used[ipInt(net.ParseIP(a.Address)).String()] = true
	}
	if gw := net.ParseIP(n.Gateway); gw != nil {
		used[ipInt(gw).String()] = true
	}
	reserved := []span{}
	for _, r := range n.Reserved {
		if sp, err := parseRange(r, network); err == nil {
			reserved = append(reserved, sp)
		}
	}
	return func(i *big.Int) bool {
		if used[i.String()] {
			return true
		}
		for _, sp := range reserved {
			if i.Cmp(sp.first) >= 0 && i.Cmp(sp.last) <= 0 {
				return true
			}
		}
		return false
	}, nil
}

// poolUse counts taken and free addresses in a network's pools (up to
// 65,536 per pool).
func (m *Module) poolUse(ctx context.Context, n GuestNetwork) (int, int, error) {
	_, network, err := net.ParseCIDR(n.CIDR)
	if err != nil {
		return 0, 0, err
	}
	taken, err := m.taken(ctx, n, network)
	if err != nil {
		return 0, 0, err
	}
	used, free := 0, 0
	for _, p := range n.Pools {
		sp, err := parseRange(p, network)
		if err != nil {
			continue
		}
		for i, checked := new(big.Int).Set(sp.first), 0; i.Cmp(sp.last) <= 0 && checked < 1<<16; i, checked = i.Add(i, big.NewInt(1)), checked+1 {
			if taken(i) {
				used++
			} else {
				free++
			}
		}
	}
	return used, free, nil
}

// prefixLen is a network's prefix length.
func prefixLen(cidr string) int {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return 0
	}
	ones, _ := n.Mask.Size()
	return ones
}
