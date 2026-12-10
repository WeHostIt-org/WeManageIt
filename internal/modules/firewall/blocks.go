package firewall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Block is one source blocking an address (or a range) on one Server.
type Block struct {
	// Address is an address or a range (CIDR, or first-last for an
	// nftables interval).
	Address       string `json:"address"`
	Source        string `json:"source"`
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	// Detail is the jail, scenario, chain or set that blocks it.
	Detail string     `json:"detail"`
	Since  *time.Time `json:"since"`
	Until  *time.Time `json:"until"`
}

// BlockSource lists the addresses an integration blocks. Core registers
// the Fail2ban module's bans (Fail2banBlocks) and the host firewall's own
// drop and reject rules; the CrowdSec integration registers its decisions
// with AddBlockSource. Blocks returns every block the source knows; the
// module keeps those on Servers the person may read.
type BlockSource interface {
	Name() string
	Blocks(ctx context.Context) ([]Block, error)
}

// AddBlockSource registers a block source for the Blocks tab.
func (m *Module) AddBlockSource(s BlockSource) {
	m.mu.Lock()
	m.blocks = append(m.blocks, s)
	m.mu.Unlock()
}

// MergedBlock is an address with every source and Server blocking it.
type MergedBlock struct {
	Address string   `json:"address"`
	Sources []string `json:"sources"`
	Servers int      `json:"servers"`
	Places  []Block  `json:"places"`
	Geo     string   `json:"geo"`
	ASN     int64    `json:"asn,omitempty"`
	ASOrg   string   `json:"asOrg"`
	// Since is the earliest block start known.
	Since *time.Time `json:"since"`
}

// BlocksView is the Blocks tab: merged addresses, and each source's
// state.
type BlocksView struct {
	Blocks  []MergedBlock `json:"blocks"`
	More    bool          `json:"more"`
	Sources []SourceState `json:"sources"`
}

// SourceState says whether a source answered.
type SourceState struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Blocks int    `json:"blocks"`
	Error  string `json:"error,omitempty"`
}

// normalizeAddress makes an address or range comparable: one address
// without /32 or /128, a masked prefix, or a range as it is.
func normalizeAddress(s string) string {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().String()
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		p = p.Masked()
		if p.IsSingleIP() {
			return p.Addr().Unmap().String()
		}
		return p.String()
	}
	return s
}

// covered reports whether an address or range falls in prefix q.
func covered(addr string, q netip.Prefix) bool {
	if a, err := netip.ParseAddr(addr); err == nil {
		return q.Contains(a)
	}
	if p, err := netip.ParsePrefix(addr); err == nil {
		return q.Overlaps(p)
	}
	if lo, hi, ok := strings.Cut(addr, "-"); ok {
		a, err1 := netip.ParseAddr(lo)
		b, err2 := netip.ParseAddr(hi)
		return err1 == nil && err2 == nil && (q.Contains(a) || q.Contains(b))
	}
	return false
}

// mergeBlocks groups blocks per address, de-duplicating the same source
// on the same Server and detail, most widely blocked first.
func mergeBlocks(list []Block) []MergedBlock {
	by := map[string]*MergedBlock{}
	seen := map[string]bool{}
	for _, b := range list {
		b.Address = normalizeAddress(b.Address)
		if b.Address == "" {
			continue
		}
		key := b.Address + "|" + b.Source + "|" + b.EnvironmentID + "|" + b.Detail
		if seen[key] {
			continue
		}
		seen[key] = true
		mb := by[b.Address]
		if mb == nil {
			mb = &MergedBlock{Address: b.Address, Sources: []string{}, Places: []Block{}}
			by[b.Address] = mb
		}
		mb.Places = append(mb.Places, b)
		if b.Since != nil && (mb.Since == nil || b.Since.Before(*mb.Since)) {
			t := *b.Since
			mb.Since = &t
		}
	}
	out := make([]MergedBlock, 0, len(by))
	for _, mb := range by {
		servers, sources := map[string]bool{}, map[string]bool{}
		for _, p := range mb.Places {
			servers[p.EnvironmentID] = true
			sources[p.Source] = true
		}
		mb.Servers = len(servers)
		for s := range sources {
			mb.Sources = append(mb.Sources, s)
		}
		sort.Strings(mb.Sources)
		sort.Slice(mb.Places, func(i, j int) bool {
			if mb.Places[i].Server != mb.Places[j].Server {
				return mb.Places[i].Server < mb.Places[j].Server
			}
			return mb.Places[i].Source < mb.Places[j].Source
		})
		out = append(out, *mb)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Servers != out[j].Servers {
			return out[i].Servers > out[j].Servers
		}
		if len(out[i].Sources) != len(out[j].Sources) {
			return len(out[i].Sources) > len(out[j].Sources)
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// hostBlocks are the host firewall's own blocks: drop and reject rules on
// incoming or forwarded traffic from one address or range, and the
// members of address sets such rules match.
func hostBlocks(env, server string, rules []agentprotocol.FirewallRule) []Block {
	var out []Block
	for _, r := range rules {
		if (r.Action != "drop" && r.Action != "reject") || r.Direction == "out" {
			continue
		}
		detail := r.Engine + " " + r.Chain
		if r.Source != "" && !strings.Contains(r.Source, ",") && r.Source != "0.0.0.0/0" && r.Source != "::/0" {
			if _, err := netip.ParseAddr(normalizeAddress(r.Source)); err == nil || isPrefix(r.Source) {
				out = append(out, Block{Address: r.Source, Source: "host_fw", EnvironmentID: env, Server: server, Detail: detail})
			}
		}
		for _, mem := range r.Members {
			out = append(out, Block{Address: mem, Source: "host_fw", EnvironmentID: env, Server: server, Detail: detail + " set " + r.Set})
		}
	}
	return out
}

func isPrefix(s string) bool {
	p, err := netip.ParsePrefix(s)
	return err == nil && p.Bits() > 0
}

// hostSource is the host firewall's blocks, from the rules last read.
type hostSource struct{ db *pgxpool.Pool }

func (hostSource) Name() string { return "host_fw" }

func (h hostSource) Blocks(ctx context.Context) ([]Block, error) {
	rows, err := h.db.Query(ctx, `SELECT f.environment_id::text,e.name,f.rules FROM fw_hosts f JOIN environments e ON e.id=f.environment_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Block
	for rows.Next() {
		var env, name string
		var raw []byte
		if rows.Scan(&env, &name, &raw) != nil {
			continue
		}
		var rules []agentprotocol.FirewallRule
		if json.Unmarshal(raw, &rules) == nil {
			out = append(out, hostBlocks(env, name, rules)...)
		}
	}
	return out, rows.Err()
}

// Fail2banBlocks reads the bans the Fail2ban module last read, read-only.
// Core registers it only in editions that run the Fail2ban module.
func Fail2banBlocks(db *pgxpool.Pool) BlockSource { return fail2banSource{db} }

type fail2banSource struct{ db *pgxpool.Pool }

func (fail2banSource) Name() string { return "fail2ban" }

func (f fail2banSource) Blocks(ctx context.Context) ([]Block, error) {
	rows, err := f.db.Query(ctx, `SELECT host(b.address),b.environment_id::text,e.name,b.jail,COALESCE(b.banned_at,b.first_seen),b.ends_at
 FROM fail2ban_bans b JOIN environments e ON e.id=b.environment_id LIMIT 50000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Block
	for rows.Next() {
		var b Block
		var since time.Time
		if rows.Scan(&b.Address, &b.EnvironmentID, &b.Server, &b.Detail, &since, &b.Until) == nil {
			b.Source, b.Since = "fail2ban", &since
			b.Detail = "jail " + b.Detail
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

// Since makes the Fail2ban module's history an event source: bans,
// unbans and expiries after the cursor (fail2ban_events.id).
func (f fail2banSource) Since(ctx context.Context, cursor int64, limit int) ([]Event, int64, error) {
	rows, err := f.db.Query(ctx, `SELECT id,environment_id::text,jail,host(address),kind,at FROM fail2ban_events WHERE id>$1 ORDER BY id LIMIT $2`, cursor, limit)
	if err != nil {
		return nil, cursor, err
	}
	defer rows.Close()
	var out []Event
	next := cursor
	for rows.Next() {
		var id int64
		var e Event
		var kind string
		if err := rows.Scan(&id, &e.EnvironmentID, &e.Rule, &e.SrcIP, &kind, &e.At); err != nil {
			return nil, cursor, err
		}
		e.Action = map[string]string{"ban": "ban", "unban": "unban", "gone": "expire"}[kind]
		e.Ref = "f2b:" + itoa(id)
		out = append(out, e)
		next = id
	}
	return out, next, rows.Err()
}

// Fail2banEvents is the Fail2ban module's history as an event source.
func Fail2banEvents(db *pgxpool.Pool) EventSource { return fail2banSource{db} }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// visibleTo keeps a person's Servers, asking CanRead once per Server.
func (m *Module) visibleTo(ctx context.Context, u platform.User) func(env string) bool {
	seen := map[string]bool{}
	return func(env string) bool {
		if u.Role == "admin" || m.CanRead == nil {
			return true
		}
		ok, known := seen[env]
		if !known {
			ok = m.CanRead(ctx, u.ID, "server", env)
			seen[env] = ok
		}
		return ok
	}
}

// collectBlocks asks every source.
func (m *Module) collectBlocks(ctx context.Context) ([]Block, []SourceState) {
	m.mu.Lock()
	sources := append([]BlockSource{hostSource{m.DB}}, m.blocks...)
	m.mu.Unlock()
	s, _ := m.Settings(ctx)
	var all []Block
	states := []SourceState{}
	for _, src := range sources {
		if !s.SourceOn(src.Name()) {
			continue
		}
		list, err := src.Blocks(ctx)
		st := SourceState{Name: src.Name(), OK: err == nil, Blocks: len(list)}
		if err != nil {
			st.Error = "Could not read " + src.Name()
		}
		states = append(states, st)
		all = append(all, list...)
	}
	return all, states
}

func (m *Module) listBlocks(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var prefix *netip.Prefix
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		p, err := parseQuery(q)
		if err != nil {
			platform.Error(w, 400, "Search for an address or a range")
			return
		}
		prefix = &p
	}
	source := r.URL.Query().Get("source")
	all, states := m.collectBlocks(ctx)
	visible := m.visibleTo(ctx, u)
	kept := all[:0]
	for _, b := range all {
		if !visible(b.EnvironmentID) || (source != "" && b.Source != source) {
			continue
		}
		if prefix != nil && !covered(normalizeAddress(b.Address), *prefix) {
			continue
		}
		kept = append(kept, b)
	}
	merged := mergeBlocks(kept)
	v := BlocksView{Blocks: merged, Sources: states}
	if len(v.Blocks) > 2000 {
		v.Blocks, v.More = v.Blocks[:2000], true
	}
	if geo := m.geoLookup(); geo != nil {
		for i := range v.Blocks {
			if a, err := netip.ParseAddr(v.Blocks[i].Address); err == nil {
				v.Blocks[i].Geo, v.Blocks[i].ASN, v.Blocks[i].ASOrg = geo.lookup(a)
			} else if p, err := netip.ParsePrefix(v.Blocks[i].Address); err == nil {
				v.Blocks[i].Geo, v.Blocks[i].ASN, v.Blocks[i].ASOrg = geo.lookup(p.Addr())
			}
		}
	}
	platform.JSON(w, 200, v)
}

// parseQuery reads an address or a range to search for.
func parseQuery(q string) (netip.Prefix, error) {
	if strings.Contains(q, "/") {
		p, err := netip.ParsePrefix(q)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(q)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}
