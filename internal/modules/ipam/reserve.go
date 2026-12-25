package ipam

import (
	"context"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ReserveInput asks for free addresses, or a free network, in a prefix.
type ReserveInput struct {
	// PrefixID names the prefix, or Prefix and RoutingDomainID do.
	PrefixID        string `json:"prefixId"`
	Prefix          string `json:"prefix"`
	RoutingDomainID string `json:"routingDomainId"`
	// Key makes the request safe to repeat: the same key gives the same
	// answer.
	Key string `json:"key"`
	// Count is how many addresses (1 by default); Length asks for a network
	// of that length instead.
	Count  int `json:"count"`
	Length int `json:"length"`
	// Status is reserved (the default) or assigned.
	Status      string   `json:"status"`
	DNSName     string   `json:"dnsName"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	// Minutes ends a reservation by itself; 0 keeps it.
	Minutes int `json:"minutes"`
}

// Reservation is what a key holds.
type Reservation struct {
	Key    string `json:"key"`
	Prefix Ref    `json:"prefix"`
	// Created is false when the key already held these.
	Created   bool     `json:"created"`
	Addresses []Object `json:"addresses"`
	Prefixes  []Object `json:"prefixes"`
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`)

func (in *ReserveInput) check() error {
	if !keyPattern.MatchString(in.Key) {
		return bad("Give a key of at most 200 letters, digits, dots, dashes, colons and slashes. Repeating it gives the same answer")
	}
	if in.Count == 0 {
		in.Count = 1
	}
	if in.Count < 1 || in.Count > 64 || in.Length < 0 || in.Length > 0 && in.Count != 1 {
		return bad("Ask for 1 to 64 addresses, or for one network")
	}
	if in.DNSName != "" && in.Count > 1 {
		return bad("A DNS name goes with one address")
	}
	if in.Status == "" {
		in.Status = "reserved"
	}
	if in.Status != "reserved" && (in.Status != "assigned" || in.Length > 0) {
		return bad("A status is reserved, or assigned for addresses")
	}
	if in.Minutes < 0 || in.Minutes > 527040 || in.Minutes > 0 && in.Status != "reserved" {
		return bad("A reservation ends within a year; an assigned address does not end")
	}
	return nil
}

// expire removes reservations whose time is over, for one tenant.
func (m *Module) expire(ctx context.Context, tx pgx.Tx) error {
	for _, key := range []string{kindAddresses, kindPrefixes} {
		k, _ := kindOf(key)
		rows, err := read(ctx, tx, `DELETE FROM `+k.table+` t WHERE t.tenant_id=$1 AND t.status='reserved' AND t.reserved_until<$2 RETURNING to_jsonb(t)`, int64(tenant.Of(ctx)), m.now())
		if err != nil {
			return err
		}
		for _, r := range rows {
			o := k.object(r)
			if err := m.audit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "ipam." + key + ".expire", Resource: o.Name, Outcome: "success"}, record(&o), nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// held reads what a key holds.
func (m *Module) held(ctx context.Context, tx pgx.Tx, key string) (addresses, prefixes []row, err error) {
	t := int64(tenant.Of(ctx))
	if addresses, err = read(ctx, tx, `SELECT to_jsonb(t) FROM ipam_addresses t WHERE tenant_id=$1 AND reserve_key=$2 ORDER BY address`, t, key); err != nil {
		return
	}
	prefixes, err = read(ctx, tx, `SELECT to_jsonb(t) FROM ipam_prefixes t WHERE tenant_id=$1 AND reserve_key=$2 ORDER BY prefix`, t, key)
	return
}

// busy lists what is taken in a prefix: smaller prefixes, ranges and
// addresses.
func busy(ctx context.Context, q querier, vrf string, p netip.Prefix, self string) ([]span, error) {
	rows, err := q.Query(ctx, `SELECT host(network(prefix)),host(broadcast(prefix)) FROM ipam_prefixes WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2 AND prefix<<$3::cidr AND id::text<>$4
 UNION ALL SELECT host(start_ip),host(end_ip) FROM ipam_ranges WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2 AND family(start_ip)=family($3::cidr) AND start_ip<=host(broadcast($3::cidr))::inet AND end_ip>=host(network($3::cidr))::inet
 UNION ALL SELECT host(address),host(address) FROM ipam_addresses WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2 AND address<<=$3::cidr`, int64(tenant.Of(ctx)), vrf, p.String(), self)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []span{}
	for rows.Next() {
		var lo, hi string
		if err := rows.Scan(&lo, &hi); err != nil {
			return nil, err
		}
		a, err1 := netip.ParseAddr(lo)
		b, err2 := netip.ParseAddr(hi)
		if err1 == nil && err2 == nil {
			out = append(out, span{a, b})
		}
	}
	return out, rows.Err()
}

// reserve hands out free addresses, or a free network. Requests for one
// tenant follow one another (lock), so two never get the same.
func (m *Module) reserve(ctx context.Context, tx pgx.Tx, w writer, in ReserveInput, entry platform.AuditEntry) (Reservation, error) {
	out := Reservation{Key: in.Key, Addresses: []Object{}, Prefixes: []Object{}}
	if err := in.check(); err != nil {
		return out, err
	}
	if err := lock(ctx, tx); err != nil {
		return out, err
	}
	if err := m.expire(ctx, tx); err != nil {
		return out, err
	}
	pk, _ := kindOf(kindPrefixes)
	ak, _ := kindOf(kindAddresses)
	id := in.PrefixID
	if id == "" {
		p, err := ParseNetwork(in.Prefix)
		if err != nil {
			return out, bad("%s", err)
		}
		if in.RoutingDomainID != "" && !uuidPattern.MatchString(in.RoutingDomainID) {
			return out, bad("The routing domain is named by its ID")
		}
		if err := tx.QueryRow(ctx, `SELECT id::text FROM ipam_prefixes WHERE tenant_id=$1 AND prefix=$2::cidr AND COALESCE(vrf_id::text,'')=lower($3)`, int64(tenant.Of(ctx)), p.String(), in.RoutingDomainID).Scan(&id); err != nil {
			if err == pgx.ErrNoRows {
				return out, errMissing
			}
			return out, err
		}
	}
	prefix, err := m.get(ctx, tx, w.access, pk, id)
	if err != nil {
		return out, err
	}
	if ok, err := w.access.allows(ctx, tx, pk, prefix.ID, "execute"); err != nil {
		return out, err
	} else if !ok {
		return out, &problem{status: 403, text: "You may not take addresses from this prefix. It needs the Inventory management right, or execute permission on the prefix or its site"}
	}
	out.Prefix = Ref{ID: prefix.ID, Name: prefix.Name}
	p, err := netip.ParsePrefix(prefix.Name)
	if err != nil {
		return out, err
	}
	vrf, _ := prefix.Values["routingDomain"].(string)

	addresses, prefixes, err := m.held(ctx, tx, in.Key)
	if err != nil {
		return out, err
	}
	if len(addresses)+len(prefixes) > 0 {
		fits := func(r row, col string) bool {
			held, err := netip.ParsePrefix(r.str(col))
			if err != nil {
				a, err := netip.ParseAddr(r.str(col))
				if err != nil {
					return false
				}
				held = netip.PrefixFrom(a, a.BitLen())
			}
			return r.str("vrf_id") == vrf && p.Overlaps(held) && held.Bits() >= p.Bits() && (in.Length == 0 || held.Bits() == in.Length)
		}
		ok := in.Length == 0 && len(addresses) == in.Count && len(prefixes) == 0 || in.Length > 0 && len(prefixes) == 1 && len(addresses) == 0
		for _, r := range addresses {
			ok = ok && fits(r, "address")
		}
		for _, r := range prefixes {
			ok = ok && fits(r, "prefix")
		}
		if !ok {
			return out, clash("The key %s already holds something else. Use a new key, or release it first", in.Key)
		}
		if out.Addresses, err = m.objects(ctx, tx, w.access, ak, addresses); err != nil {
			return out, err
		}
		out.Prefixes, err = m.objects(ctx, tx, w.access, pk, prefixes)
		return out, err
	}

	if s := prefix.Values["status"]; in.Length == 0 && s != "active" || in.Length > 0 && s != "active" && s != "container" {
		return out, clash("%s is %v, so nothing is handed out from it", prefix.Name, s)
	}
	taken, err := busy(ctx, tx, vrf, p, prefix.ID)
	if err != nil {
		return out, err
	}
	full := &access{all: true, reads: true}
	w.access, w.key, w.source = full, in.Key, "manual"
	if in.Minutes > 0 {
		until := m.now().Add(time.Duration(in.Minutes) * time.Minute)
		w.until = &until
	}
	keep := func(k Kind, values map[string]any) error {
		values["routingDomain"] = prefix.Values["routingDomain"]
		_, o, err := m.save(ctx, tx, w, k, "", Input{Values: values, Description: in.Description, Tags: in.Tags})
		if err != nil {
			return err
		}
		if k.Key == kindAddresses {
			out.Addresses = append(out.Addresses, *o)
		} else {
			out.Prefixes = append(out.Prefixes, *o)
		}
		entry.Action, entry.Resource, entry.Outcome = "ipam."+k.Key+".reserve", o.Name, "success"
		return m.audit(ctx, tx, entry, nil, record(o))
	}
	out.Created = true
	if in.Length > 0 {
		if in.Length <= p.Bits() || in.Length > p.Addr().BitLen() {
			return out, bad("A network in %s has a length from %d to %d", p, p.Bits()+1, p.Addr().BitLen())
		}
		n, ok := freeNetwork(p, in.Length, taken)
		if !ok {
			return out, clash("%s has no free network of length %d", p, in.Length)
		}
		return out, keep(pk, map[string]any{"prefix": n.String(), "status": "reserved", "site": prefix.Values["site"], "role": prefix.Values["role"]})
	}
	free := freeAddresses(usable(p, prefix.Values["pool"] == true), taken, in.Count)
	if len(free) < in.Count {
		return out, clash("%s has %d free addresses, not %d", p, len(free), in.Count)
	}
	for _, a := range free {
		if err := keep(ak, map[string]any{"address": a.String(), "status": in.Status, "dnsName": in.DNSName}); err != nil {
			return out, err
		}
	}
	return out, nil
}

// release gives back what a key holds. Releasing twice is fine.
func (m *Module) release(ctx context.Context, tx pgx.Tx, a *access, key string, entry platform.AuditEntry) (int, error) {
	if !keyPattern.MatchString(key) {
		return 0, errMissing
	}
	if err := lock(ctx, tx); err != nil {
		return 0, err
	}
	addresses, prefixes, err := m.held(ctx, tx, key)
	if err != nil {
		return 0, err
	}
	n := 0
	for i, list := range [][]row{addresses, prefixes} {
		k, _ := kindOf([]string{kindAddresses, kindPrefixes}[i])
		for _, r := range list {
			o := k.object(r)
			if ok, err := a.allows(ctx, tx, k, o.ID, "execute"); err != nil {
				return 0, err
			} else if !ok {
				return 0, errRefused
			}
			if k.Key == kindPrefixes {
				var used bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ipam_addresses x WHERE x.tenant_id=p.tenant_id AND x.vrf_id IS NOT DISTINCT FROM p.vrf_id AND x.address<<=p.prefix)
 OR EXISTS(SELECT 1 FROM ipam_prefixes x WHERE x.tenant_id=p.tenant_id AND x.vrf_id IS NOT DISTINCT FROM p.vrf_id AND x.prefix<<p.prefix) FROM ipam_prefixes p WHERE p.id=$1::uuid`, o.ID).Scan(&used); err != nil {
					return 0, err
				}
				if used {
					return 0, clash("%s is in use. Remove the addresses and prefixes in it first", o.Name)
				}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM `+k.table+` WHERE id=$1::uuid AND tenant_id=$2`, o.ID, int64(tenant.Of(ctx))); err != nil {
				return 0, err
			}
			entry.Action, entry.Resource, entry.Outcome = "ipam."+k.Key+".release", o.Name, "success"
			if err := m.audit(ctx, tx, entry, record(&o), nil); err != nil {
				return 0, err
			}
			n++
		}
	}
	return n, nil
}

// Branch is one prefix of the tree.
type Branch struct {
	Object
	// Depth is how many readable prefixes it is in.
	Depth int `json:"depth"`
	// Used is the share of it that smaller prefixes, ranges and addresses
	// take, in percent; Size and Free count addresses, as text because IPv6
	// networks are larger than a number holds.
	Used      float64 `json:"used"`
	Size      string  `json:"size"`
	Free      string  `json:"free"`
	Addresses int     `json:"addresses"`
	// Next is the next free address.
	Next string `json:"next"`
	// CanReserve says whether the caller may take addresses from it.
	CanReserve bool `json:"canReserve"`
}

// tree lists prefixes under one another with how full they are.
func (m *Module) tree(ctx context.Context, a *access, vrf string) ([]Branch, error) {
	k, _ := kindOf(kindPrefixes)
	q := Query{Limit: 1000, Refs: map[string]string{}}
	if vrf != "" {
		q.Refs["routingDomain"] = vrf
	}
	all := []Object{}
	for {
		page, err := m.list(ctx, a, k, q)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if q.Offset += len(page.Items); len(page.Items) < q.Limit || len(all) >= 10000 {
			break
		}
	}
	// Per routing domain, in order: a prefix follows the ones it is in.
	domains := []string{}
	by := map[string][]Object{}
	for _, o := range all {
		v, _ := o.Values["routingDomain"].(string)
		if _, ok := by[v]; !ok {
			domains = append(domains, v)
		}
		by[v] = append(by[v], o)
	}
	out := []Branch{}
	for _, v := range domains {
		taken, err := spans(ctx, m.DB, v)
		if err != nil {
			return nil, err
		}
		stack := []netip.Prefix{}
		for _, o := range by[v] {
			p, err := netip.ParsePrefix(o.Name)
			if err != nil {
				continue
			}
			for len(stack) > 0 && !(stack[len(stack)-1].Contains(p.Addr()) && stack[len(stack)-1].Bits() < p.Bits()) {
				stack = stack[:len(stack)-1]
			}
			b := Branch{Object: o, Depth: len(stack)}
			stack = append(stack, p)
			inside, n := taken.in(p)
			use := usable(p, o.Values["pool"] == true)
			used, size := covered(use, inside)
			b.Used, b.Size, b.Addresses = share(used, size), size.String(), n
			b.Free = size.Sub(size, used).String()
			if o.Values["status"] == "active" {
				if free := freeAddresses(use, inside, 1); len(free) == 1 {
					b.Next = free[0].String()
				}
			}
			out = append(out, b)
		}
	}
	ids := make([]string, 0, len(out))
	for _, b := range out {
		ids = append(ids, b.ID)
	}
	may, err := m.within(ctx, m.DB, a, k, ids, "execute")
	for i := range out {
		out[i].CanReserve = may[out[i].ID]
	}
	return out, err
}

// taken is what a routing domain holds, sorted by first address.
type taken struct {
	prefixes  []netip.Prefix
	ranges    []span
	addresses []netip.Addr
}

func spans(ctx context.Context, q querier, vrf string) (taken, error) {
	var t taken
	rows, err := q.Query(ctx, `SELECT 0,prefix::text,'' FROM ipam_prefixes WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2
 UNION ALL SELECT 1,host(start_ip),host(end_ip) FROM ipam_ranges WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2`, int64(tenant.Of(ctx)), vrf)
	if err != nil {
		return t, err
	}
	for rows.Next() {
		var kind int
		var a, b string
		if err := rows.Scan(&kind, &a, &b); err != nil {
			rows.Close()
			return t, err
		}
		if kind == 0 {
			if p, err := netip.ParsePrefix(a); err == nil {
				t.prefixes = append(t.prefixes, p)
			}
			continue
		}
		lo, err1 := netip.ParseAddr(a)
		hi, err2 := netip.ParseAddr(b)
		if err1 == nil && err2 == nil {
			t.ranges = append(t.ranges, span{lo, hi})
		}
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	rows, err = q.Query(ctx, `SELECT host(address) FROM ipam_addresses WHERE tenant_id=$1 AND COALESCE(vrf_id::text,'')=$2 ORDER BY address`, int64(tenant.Of(ctx)), vrf)
	if err != nil {
		return t, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, s := range list {
		if a, err := netip.ParseAddr(s); err == nil {
			t.addresses = append(t.addresses, a)
		}
	}
	return t, err
}

// in is what lies in p, and how many addresses do.
func (t taken) in(p netip.Prefix) ([]span, int) {
	out := []span{}
	for _, x := range t.prefixes {
		if x != p && x.Bits() > p.Bits() && p.Contains(x.Addr()) {
			out = append(out, network(x))
		}
	}
	whole := network(p)
	for _, r := range t.ranges {
		if r.lo.BitLen() == whole.lo.BitLen() && !r.hi.Less(whole.lo) && !whole.hi.Less(r.lo) {
			out = append(out, r)
		}
	}
	first := sort.Search(len(t.addresses), func(i int) bool { return !t.addresses[i].Less(whole.lo) })
	n := first
	for ; n < len(t.addresses) && p.Contains(t.addresses[n]); n++ {
		out = append(out, one(t.addresses[n]))
	}
	return out, n - first
}

// Hit is a search result.
type Hit struct {
	Object
	// Where names what it belongs to: the smallest prefix around an
	// address, the device of an interface, the rack of a device.
	Where string `json:"where"`
}

// search finds objects by address, hardware address or name.
func (m *Module) search(ctx context.Context, a *access, q string) ([]Hit, error) {
	out := []Hit{}
	if q = strings.TrimSpace(q); q == "" {
		return out, nil
	}
	ip, ipErr := ParseAddress(q)
	for _, key := range []string{kindAddresses, kindPrefixes, kindRanges, kindInterfaces, kindDevices, kindVLANs, kindRacks, kindSites, kindCables, kindVRFs} {
		k, _ := kindOf(key)
		page, err := m.list(ctx, a, k, Query{Q: q, Limit: 25})
		if err != nil {
			return nil, err
		}
		for _, o := range page.Items {
			h := Hit{Object: o}
			for _, f := range []string{"interface", "device", "rack", "site", "group"} {
				if r, ok := o.Refs[f]; ok {
					h.Where = r.Name
					break
				}
			}
			out = append(out, h)
		}
	}
	if ipErr == nil {
		// The prefixes around an address, the smallest first.
		k, _ := kindOf(kindPrefixes)
		page := out[:0:0]
		around := []Hit{}
		for _, h := range out {
			if h.Kind == k.Key {
				if p, err := netip.ParsePrefix(h.Name); err == nil && p.Contains(ip) {
					around = append([]Hit{h}, around...)
				}
				continue
			}
			page = append(page, h)
		}
		out = append(page, around...)
	}
	return out, nil
}
