package fail2ban

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Jail is a jail as last read.
type Jail struct {
	Name          string    `json:"name"`
	CurrentFailed int       `json:"currentFailed"`
	TotalFailed   int64     `json:"totalFailed"`
	CurrentBanned int       `json:"currentBanned"`
	TotalBanned   int64     `json:"totalBanned"`
	BanTime       *int      `json:"banTime"`
	FindTime      *int      `json:"findTime"`
	MaxRetry      *int      `json:"maxRetry"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// BannedAddress is an address banned in a jail.
type BannedAddress struct {
	Jail      string     `json:"jail"`
	Address   string     `json:"address"`
	BannedAt  *time.Time `json:"bannedAt"`
	EndsAt    *time.Time `json:"endsAt"`
	FirstSeen time.Time  `json:"firstSeen"`
}

// Point is a count of bans in an hour.
type Point struct {
	At   time.Time `json:"at"`
	Bans int       `json:"bans"`
}

// ServerView is a Server's Fail2ban: State is unknown before the first
// read; HostManagement reports whether host management is on.
type ServerView struct {
	State          string          `json:"state"`
	Version        string          `json:"version"`
	Mode           string          `json:"mode"`
	Message        string          `json:"message"`
	Truncated      bool            `json:"truncated"`
	CheckedAt      *time.Time      `json:"checkedAt"`
	OKAt           *time.Time      `json:"okAt"`
	HostManagement bool            `json:"hostManagement"`
	Jails          []Jail          `json:"jails"`
	Bans           []BannedAddress `json:"bans"`
	// More is set when Bans was cut at 10,000.
	More     bool      `json:"more"`
	Hourly   []Point   `json:"hourly"`
	Requests []Request `json:"requests"`
}

// Event is a ban, unban or expiry in a Server's history.
type Event struct {
	ID      int64     `json:"id"`
	Jail    string    `json:"jail"`
	Address string    `json:"address"`
	Kind    string    `json:"kind"`
	Source  string    `json:"source"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
	Server  string    `json:"server,omitempty"`
}

// FleetServer is one Server on the fleet page.
type FleetServer struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	Version       string     `json:"version"`
	Mode          string     `json:"mode"`
	Message       string     `json:"message"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Jails         int        `json:"jails"`
	Banned        int        `json:"banned"`
	Bans24h       int        `json:"bans24h"`
	Recent        int        `json:"recent"`
	Spiking       bool       `json:"spiking"`
}

// Fleet is the fleet page: Servers with Fail2ban read, totals and bans per
// hour over 7 days.
type Fleet struct {
	Servers []FleetServer `json:"servers"`
	Banned  int           `json:"banned"`
	Bans24h int           `json:"bans24h"`
	Spiking int           `json:"spiking"`
	Running int           `json:"running"`
	Hourly  []Point       `json:"hourly"`
}

// AddressPlace is a Server and jail an address is banned in.
type AddressPlace struct {
	EnvironmentID string     `json:"environmentId"`
	Server        string     `json:"server"`
	Jail          string     `json:"jail"`
	BannedAt      *time.Time `json:"bannedAt"`
	EndsAt        *time.Time `json:"endsAt"`
}

// Address is an address banned somewhere in the fleet.
type Address struct {
	Address   string         `json:"address"`
	Servers   int            `json:"servers"`
	Places    []AddressPlace `json:"places"`
	FirstSeen time.Time      `json:"firstSeen"`
	LastSeen  time.Time      `json:"lastSeen"`
}

func (m *Module) visible(ctx context.Context, u platform.User, env string) bool {
	return u.Role == "admin" || m.CanRead == nil || m.CanRead(ctx, u.ID, "server", env)
}

func (m *Module) view(ctx context.Context, env string) (ServerView, error) {
	v := ServerView{State: "unknown", Jails: []Jail{}, Bans: []BannedAddress{}, Hourly: []Point{}, Requests: []Request{}}
	_ = m.DB.QueryRow(ctx, `SELECT enabled FROM host_management WHERE environment_id::text=$1`, env).Scan(&v.HostManagement)
	err := m.DB.QueryRow(ctx, `SELECT state,version,mode,message,truncated,checked_at,ok_at FROM fail2ban_servers WHERE environment_id::text=$1`, env).
		Scan(&v.State, &v.Version, &v.Mode, &v.Message, &v.Truncated, &v.CheckedAt, &v.OKAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	rows, err := m.DB.Query(ctx, `SELECT jail,current_failed,total_failed,current_banned,total_banned,bantime,findtime,maxretry,updated_at FROM fail2ban_jails WHERE environment_id::text=$1 ORDER BY jail`, env)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var j Jail
		if err = rows.Scan(&j.Name, &j.CurrentFailed, &j.TotalFailed, &j.CurrentBanned, &j.TotalBanned, &j.BanTime, &j.FindTime, &j.MaxRetry, &j.UpdatedAt); err != nil {
			rows.Close()
			return v, err
		}
		v.Jails = append(v.Jails, j)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT jail,host(address),banned_at,ends_at,first_seen FROM fail2ban_bans WHERE environment_id::text=$1
 ORDER BY COALESCE(banned_at,first_seen) DESC,jail,address LIMIT 10001`, env)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var b BannedAddress
		if err = rows.Scan(&b.Jail, &b.Address, &b.BannedAt, &b.EndsAt, &b.FirstSeen); err != nil {
			rows.Close()
			return v, err
		}
		v.Bans = append(v.Bans, b)
	}
	rows.Close()
	if len(v.Bans) > 10000 {
		v.Bans, v.More = v.Bans[:10000], true
	}
	if v.Hourly, err = m.hourly(ctx, []string{env}); err != nil {
		return v, err
	}
	v.Requests, err = m.listRequests(ctx, env, 10)
	return v, err
}

// hourly is bans per hour over the last 7 days on envs (every Server when
// nil), with zero hours filled in.
func (m *Module) hourly(ctx context.Context, envs []string) ([]Point, error) {
	end := m.now().UTC().Truncate(time.Hour)
	start := end.Add(-167 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',bucket),sum(bans) FROM fail2ban_counts
 WHERE bucket>=$1 AND ($2::text[] IS NULL OR environment_id::text = ANY($2)) GROUP BY 1`, start, envs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byHour := map[time.Time]int{}
	for rows.Next() {
		var at time.Time
		var n int
		if rows.Scan(&at, &n) == nil {
			byHour[at.UTC()] = n
		}
	}
	out := make([]Point, 0, 168)
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		out = append(out, Point{At: t, Bans: byHour[t]})
	}
	return out, rows.Err()
}

func (m *Module) server(w http.ResponseWriter, r *http.Request) {
	v, err := m.view(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban")
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	rows, err := m.DB.Query(r.Context(), `SELECT id,jail,host(address),kind,source,actor,at FROM fail2ban_events
 WHERE environment_id::text=$1 AND ($2=0 OR id<$2) AND ($3='' OR host(address)=$3 OR jail=$3) ORDER BY id DESC LIMIT $4`,
		r.PathValue("id"), before, strings.TrimSpace(r.URL.Query().Get("q")), limit)
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban history")
		return
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if rows.Scan(&e.ID, &e.Jail, &e.Address, &e.Kind, &e.Source, &e.Actor, &e.At) == nil {
			out = append(out, e)
		}
	}
	platform.JSON(w, 200, out)
}

// refresh reads a Server's Fail2ban now. It changes nothing on the Server.
func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("id")
	var t target
	err := m.DB.QueryRow(r.Context(), `SELECT * FROM (`+eligible+`) t(id,name,agent) WHERE id=$1`, env).Scan(&t.ID, &t.Name, &t.Agent)
	if err != nil {
		platform.Error(w, 409, "Turn on host management for this Server to read Fail2ban")
		return
	}
	if m.Status == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return
	}
	if err = m.poll(r.Context(), t); err != nil {
		platform.Error(w, 500, "Could not keep what Fail2ban answered")
		return
	}
	v, err := m.view(r.Context(), env)
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban")
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) fleet(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Fail2ban settings")
		return
	}
	now := m.now().UTC()
	rows, err := m.DB.Query(ctx, `SELECT s.environment_id::text,e.name,s.state,s.version,s.mode,s.message,s.checked_at,
 (SELECT count(*) FROM fail2ban_jails j WHERE j.environment_id=s.environment_id),
 (SELECT count(*) FROM fail2ban_bans b WHERE b.environment_id=s.environment_id),
 (SELECT COALESCE(sum(bans),0) FROM fail2ban_counts c WHERE c.environment_id=s.environment_id AND c.bucket>=$1),
 (SELECT COALESCE(max(n),0) FROM (SELECT sum(bans) n FROM fail2ban_counts c WHERE c.environment_id=s.environment_id AND c.bucket>=$2 GROUP BY jail) x)
 FROM fail2ban_servers s JOIN environments e ON e.id=s.environment_id ORDER BY e.name`,
		now.Add(-24*time.Hour), now.Truncate(bucket).Add(-bucket*(spikeBuckets-1)))
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban")
		return
	}
	f := Fleet{Servers: []FleetServer{}}
	var envs []string
	for rows.Next() {
		var x FleetServer
		if rows.Scan(&x.EnvironmentID, &x.Name, &x.State, &x.Version, &x.Mode, &x.Message, &x.CheckedAt, &x.Jails, &x.Banned, &x.Bans24h, &x.Recent) != nil {
			continue
		}
		f.Servers = append(f.Servers, x)
	}
	rows.Close()
	kept := f.Servers[:0]
	for _, x := range f.Servers {
		if !m.visible(ctx, u, x.EnvironmentID) {
			continue
		}
		x.Spiking = x.Recent >= s.SpikeMinimum
		f.Banned += x.Banned
		f.Bans24h += x.Bans24h
		if x.Spiking {
			f.Spiking++
		}
		if x.State == "ok" {
			f.Running++
		}
		envs = append(envs, x.EnvironmentID)
		kept = append(kept, x)
	}
	f.Servers = kept
	if envs == nil {
		envs = []string{}
	}
	if f.Hourly, err = m.hourly(ctx, envs); err != nil {
		platform.Error(w, 500, "Could not read Fail2ban")
		return
	}
	platform.JSON(w, 200, f)
}

// addresses groups banned addresses across the Servers the person reads,
// most widely banned first; q narrows them to an address or a range.
func (m *Module) addresses(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var prefix *string
	if q != "" {
		p, err := parsePrefix(q)
		if err != nil {
			platform.Error(w, 400, "Search for an address or a range")
			return
		}
		s := p.String()
		prefix = &s
	}
	rows, err := m.DB.Query(ctx, `SELECT host(b.address),b.environment_id::text,e.name,b.jail,b.banned_at,b.ends_at,b.first_seen FROM fail2ban_bans b
 JOIN environments e ON e.id=b.environment_id WHERE $1::cidr IS NULL OR b.address <<= $1::cidr ORDER BY b.address,e.name,b.jail LIMIT 50000`, prefix)
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban")
		return
	}
	defer rows.Close()
	byAddr := map[string]*Address{}
	var order []string
	seen := map[string]bool{}
	for rows.Next() {
		var addr string
		var p AddressPlace
		var first time.Time
		if rows.Scan(&addr, &p.EnvironmentID, &p.Server, &p.Jail, &p.BannedAt, &p.EndsAt, &first) != nil {
			continue
		}
		ok, known := seen[p.EnvironmentID]
		if !known {
			ok = m.visible(ctx, u, p.EnvironmentID)
			seen[p.EnvironmentID] = ok
		}
		if !ok {
			continue
		}
		a := byAddr[addr]
		if a == nil {
			a = &Address{Address: addr, Places: []AddressPlace{}, FirstSeen: first, LastSeen: first}
			byAddr[addr] = a
			order = append(order, addr)
		}
		a.Places = append(a.Places, p)
		if first.Before(a.FirstSeen) {
			a.FirstSeen = first
		}
		last := first
		if p.BannedAt != nil {
			last = *p.BannedAt
		}
		if last.After(a.LastSeen) {
			a.LastSeen = last
		}
	}
	out := make([]Address, 0, len(order))
	for _, k := range order {
		a := byAddr[k]
		servers := map[string]bool{}
		for _, p := range a.Places {
			servers[p.EnvironmentID] = true
		}
		a.Servers = len(servers)
		out = append(out, *a)
	}
	sortAddresses(out)
	if len(out) > 1000 {
		out = out[:1000]
	}
	platform.JSON(w, 200, out)
}

func sortAddresses(a []Address) {
	less := func(i, j int) bool {
		if a[i].Servers != a[j].Servers {
			return a[i].Servers > a[j].Servers
		}
		if !a[i].LastSeen.Equal(a[j].LastSeen) {
			return a[i].LastSeen.After(a[j].LastSeen)
		}
		x, _ := netip.ParseAddr(a[i].Address)
		y, _ := netip.ParseAddr(a[j].Address)
		return x.Less(y)
	}
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// listRequests is the latest requests, of one Server when env is set.
func (m *Module) listRequests(ctx context.Context, env string, limit int) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,op,host(address),jail,targets,state,approval_id,message,requested_by_name,created_at,started_at,finished_at FROM fail2ban_requests
 WHERE $1='' OR targets @> jsonb_build_array(jsonb_build_object('environmentId',$1::text)) ORDER BY created_at DESC LIMIT $2`, env, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var q Request
		var raw []byte
		if err := rows.Scan(&q.ID, &q.Op, &q.Address, &q.Jail, &raw, &q.State, &q.ApprovalID, &q.Message, &q.RequestedBy, &q.CreatedAt, &q.StartedAt, &q.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &q.Steps)
		if q.Steps == nil {
			q.Steps = []Step{}
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (m *Module) requests(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	env := r.URL.Query().Get("environment")
	if env != "" && !m.visible(ctx, u, env) {
		platform.Error(w, 403, "You do not have permission for this operation")
		return
	}
	list, err := m.listRequests(ctx, env, 100)
	if err != nil {
		platform.Error(w, 500, "Could not read Fail2ban requests")
		return
	}
	// People see requests whose every Server they read.
	kept := list[:0]
	for _, q := range list {
		ok := true
		for _, s := range q.Steps {
			ok = ok && m.visible(ctx, u, s.EnvironmentID)
		}
		if ok {
			kept = append(kept, q)
		}
	}
	platform.JSON(w, 200, kept)
}
