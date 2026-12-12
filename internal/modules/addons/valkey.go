package addons

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/valkey"
)

// Core's connection to Valkey for the state its replicas share: sign-in
// rate limits, live-update events and execution wake-ups (package shared).
// Core's own Valkey (CoreValkey, from VALKEY_ADDR or VALKEY_URL) is always
// used when it is configured, which Core requires to start. The Valkey
// add-on is retired (built into Core); its Use for Core setting in
// addon_valkey is still read when Core has no Valkey of its own, so a
// stored setting keeps working. Without either, or while Valkey is
// unreachable, Core keeps that state in process and in Postgres.

const valkeySchema = `CREATE TABLE IF NOT EXISTS addon_valkey(id boolean PRIMARY KEY DEFAULT true CHECK(id),
 enabled boolean NOT NULL DEFAULT false, installation text NOT NULL DEFAULT '', address text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());`

// valkeyCheck is how often each Core re-reads the setting and checks its
// connection.
var valkeyCheck = 10 * time.Second

// ValkeySettings say whether Core uses Valkey and which installation.
type ValkeySettings struct {
	Enabled bool `json:"enabled"`
	// Installation is the deployment to use; empty uses the first one.
	Installation string `json:"installation"`
	// Address (host:port) overrides the installation's own address, for
	// replicas that reach it another way.
	Address   string    `json:"address"`
	UpdatedBy string    `json:"updatedBy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

// ValkeyStatus is Core's connection to Valkey, as this Core sees it.
type ValkeyStatus struct {
	Settings ValkeySettings `json:"settings"`
	// State is off, not-installed, connecting, connected or unreachable.
	State string `json:"state"`
	// Configured is set when Core uses the Valkey in its configuration
	// (VALKEY_ADDR, docs/CACHE.md): Settings does not apply then.
	Configured bool   `json:"configured"`
	Detail     string `json:"detail,omitempty"`
	Address    string `json:"address,omitempty"`
	// Since is when this Core's state last changed.
	Since         time.Time `json:"since,omitzero"`
	Version       string    `json:"version,omitempty"`
	UptimeSeconds int64     `json:"uptimeSeconds,omitempty"`
	MemoryUsed    int64     `json:"memoryUsed"`
	MemoryLimit   int64     `json:"memoryLimit"`
	MemoryPolicy  string    `json:"memoryPolicy,omitempty"`
	AppendOnly    bool      `json:"appendOnly"`
	Clients       int       `json:"clients"`
	// Cores are the Cores connected to it; Current is this one.
	Cores   []ValkeyCore `json:"cores"`
	Current string       `json:"current"`
}

// ValkeyCore is one Core connected to Valkey.
type ValkeyCore struct {
	ID   string `json:"id"`
	URL  string `json:"url,omitempty"`
	Role string `json:"role,omitempty"`
}

// valkeyLink is this Core's connection.
type valkeyLink struct {
	mu      sync.Mutex
	state   string
	detail  string
	address string
	since   time.Time
	opts    valkey.Options
	client  *valkey.Client
	store   *valkey.Store
	// subscribed is set while the subscription is up; stopSub ends it.
	subscribed bool
	stopSub    context.CancelFunc
	prefix     string
}

func (l *valkeyLink) set(state, detail string) {
	if l.state != state {
		l.since = time.Now()
	}
	l.state, l.detail = state, detail
}

// RunValkey keeps this Core's Valkey connection in line with the setting
// until ctx ends. Every Core runs it, active or standby.
func (m *Module) RunValkey(ctx context.Context) {
	defer m.valkeyDisconnect()
	t := time.NewTicker(valkeyCheck)
	defer t.Stop()
	for {
		m.valkeyStep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.valkeyKick:
		}
	}
}

// CheckValkey applies the setting once, as RunValkey does every
// valkeyCheck; a connection it opens lasts until ctx ends.
func (m *Module) CheckValkey(ctx context.Context) { m.valkeyStep(ctx) }

func (m *Module) valkeyStep(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := m.valkeySettings(c)
	if err != nil {
		return
	}
	if m.CoreValkey != nil {
		s.Enabled = true
	}
	if !s.Enabled {
		m.valkeyDisconnect()
		m.link.mu.Lock()
		m.link.set("off", "")
		m.link.address = ""
		m.link.mu.Unlock()
		return
	}
	opts, err := m.valkeyTarget(c, s)
	if m.CoreValkey != nil {
		opts, err = *m.CoreValkey, nil
		opts.Name = m.link.prefix + "core:" + m.coreID()
	}
	if err != nil {
		m.valkeyDisconnect()
		m.link.mu.Lock()
		m.link.set("not-installed", err.Error())
		m.link.mu.Unlock()
		return
	}
	l := &m.link
	l.mu.Lock()
	if l.client == nil || l.opts.Address != opts.Address || l.opts.Password != opts.Password {
		l.mu.Unlock()
		m.valkeyDisconnect()
		l.mu.Lock()
		l.opts, l.address = opts, opts.Address
		l.client = valkey.New(opts)
		store := &valkey.Store{Client: l.client, Prefix: l.prefix}
		// A failed command stops Core using Valkey at once, so requests do
		// not each wait on an unreachable server until the next check.
		store.Failed = func(error) {
			shared.Drop(store)
			m.kickValkey()
		}
		l.store = store
		l.set("connecting", "")
		subCtx, stop := context.WithCancel(ctx)
		l.stopSub = stop
		go m.valkeySubscribe(subCtx, opts)
	}
	client, store := l.client, l.store
	l.mu.Unlock()
	_, err = client.Do(c, "PING")
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client != client {
		return
	}
	switch {
	case err != nil:
		l.set("unreachable", describe(err))
	case !l.subscribed:
		l.set("connecting", "Subscribing to updates")
	default:
		l.set("connected", "")
	}
	if l.state == "connected" {
		shared.Set(store)
		return
	}
	shared.Set(nil)
	// While this Core is cut off, the others may publish through Valkey:
	// open views refetch rather than miss their changes.
	shared.Resync()
}

// valkeySubscribe holds the subscription, reconnecting with backoff.
func (m *Module) valkeySubscribe(ctx context.Context, opts valkey.Options) {
	backoff := time.Second
	channels := make([]string, len(shared.Topics))
	for i, t := range shared.Topics {
		channels[i] = m.link.prefix + t
	}
	for ctx.Err() == nil {
		started := time.Now()
		err := valkey.Subscribe(ctx, opts, channels, func() {
			m.link.mu.Lock()
			m.link.subscribed = true
			m.link.mu.Unlock()
			m.kickValkey()
			// Messages sent before the subscription started were missed.
			shared.Resync()
		}, func(channel, message string) {
			shared.Deliver(strings.TrimPrefix(channel, m.link.prefix), message)
		})
		// A subscription ended by a disconnect leaves the flag to the
		// connection that replaced it.
		if ctx.Err() != nil {
			return
		}
		m.link.mu.Lock()
		m.link.subscribed = false
		m.link.mu.Unlock()
		slog.WarnContext(ctx, "Valkey: subscription stopped", "error", describe(err))
		m.kickValkey()
		shared.Resync()
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (m *Module) kickValkey() {
	select {
	case m.valkeyKick <- struct{}{}:
	default:
	}
}

func (m *Module) valkeyDisconnect() {
	l := &m.link
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client == nil {
		return
	}
	shared.Set(nil)
	l.stopSub()
	_ = l.client.Close()
	l.client, l.store, l.stopSub, l.subscribed = nil, nil, nil, false
}

func describe(err error) string {
	if err == nil {
		return ""
	}
	var refused valkey.Error
	if errors.As(err, &refused) {
		return "Valkey refused: " + string(refused)
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return "Valkey did not answer in time"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && op.Addr != nil {
		return "Core could not connect to Valkey at " + op.Addr.String()
	}
	if errors.Is(err, io.EOF) {
		return "Valkey closed the connection"
	}
	return err.Error()
}

func (m *Module) valkeySettings(ctx context.Context) (ValkeySettings, error) {
	var s ValkeySettings
	err := m.DB.QueryRow(ctx, `SELECT enabled,installation,address,updated_by,updated_at FROM addon_valkey WHERE id`).Scan(&s.Enabled, &s.Installation, &s.Address, &s.UpdatedBy, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ValkeySettings{}, nil
	}
	return s, err
}

// valkeyTarget is where Core connects: the chosen installation's address
// and password, or the address entered instead.
func (m *Module) valkeyTarget(ctx context.Context, s ValkeySettings) (valkey.Options, error) {
	var id, env string
	err := m.DB.QueryRow(ctx, `SELECT id::text,environment_id::text FROM app_deployments
 WHERE template_id='addon:valkey' AND state='active' AND ($1='' OR id::text=$1) ORDER BY created_at LIMIT 1`, s.Installation).Scan(&id, &env)
	if err != nil {
		return valkey.Options{}, errors.New("Valkey is not installed, or the chosen installation was removed")
	}
	params, endpoint := m.deploymentValues(ctx, id, env)
	address := s.Address
	if address == "" {
		host := params["BIND_ADDRESS"]
		if host == "" || host == "0.0.0.0" || host == "::" {
			if u, err := url.Parse(endpoint); err == nil && u.Hostname() != "" {
				host = u.Hostname()
			} else {
				host = "127.0.0.1"
			}
		}
		address = net.JoinHostPort(host, params["PORT"])
	}
	if params["PASSWORD"] == "" {
		return valkey.Options{}, errors.New("The installation's password could not be read")
	}
	return valkey.Options{Address: address, Password: params["PASSWORD"], Name: m.link.prefix + "core:" + m.coreID()}, nil
}

func (m *Module) coreID() string {
	if m.CoreID != nil {
		if id := m.CoreID(); id != "" {
			return id
		}
	}
	return "core"
}

// ValkeyInput changes the setting.
type ValkeyInput struct {
	Enabled      bool   `json:"enabled"`
	Installation string `json:"installation"`
	Address      string `json:"address"`
}

func (m *Module) getValkey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	st, err := m.ValkeyStatus(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Valkey setting")
		return
	}
	platform.JSON(w, 200, st)
}

func (m *Module) putValkey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.CoreValkey != nil {
		platform.Error(w, 409, "Core uses the Valkey in its configuration (VALKEY_ADDR); change it there")
		return
	}
	var in ValkeyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Address = strings.TrimSpace(in.Address)
	if in.Address != "" {
		host, port, err := net.SplitHostPort(in.Address)
		if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
			platform.Error(w, 400, "Enter the address as host:port, such as 10.0.0.5:6379")
			return
		}
	}
	if in.Installation != "" {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM app_deployments WHERE template_id='addon:valkey' AND state='active' AND id::text=$1)`, in.Installation).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "That Valkey installation was not found")
			return
		}
	}
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO addon_valkey(id,enabled,installation,address,updated_by,updated_at) VALUES(true,$1,$2,$3,$4,now())
 ON CONFLICT(id) DO UPDATE SET enabled=$1,installation=$2,address=$3,updated_by=$4,updated_at=now()`, in.Enabled, in.Installation, in.Address, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the Valkey setting")
		return
	}
	outcome := "off"
	if in.Enabled {
		outcome = "on"
	}
	platform.Audit(m.DB, r, "addon.valkey.configure", "valkey", outcome)
	// This Core applies it at once; the others within valkeyCheck.
	m.kickValkey()
	st, err := m.ValkeyStatus(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Valkey setting")
		return
	}
	platform.JSON(w, 200, st)
}

// ValkeyStatus reads the setting, this Core's connection and, when it is
// connected, the server's memory and connected Cores.
func (m *Module) ValkeyStatus(ctx context.Context) (ValkeyStatus, error) {
	s, err := m.valkeySettings(ctx)
	if err != nil {
		return ValkeyStatus{}, err
	}
	l := &m.link
	l.mu.Lock()
	if m.CoreValkey != nil {
		s.Enabled = true
	}
	st := ValkeyStatus{Settings: s, State: l.state, Detail: l.detail, Address: l.address, Since: l.since, Cores: []ValkeyCore{}, Current: m.coreID(), Configured: m.CoreValkey != nil}
	client, store := l.client, l.store
	l.mu.Unlock()
	// A setting just saved shows as applying until this Core's loop
	// applies it.
	switch {
	case !s.Enabled:
		st.State, st.Detail, client = "off", "", nil
	case st.State == "" || st.State == "off":
		st.State = "connecting"
	}
	if client == nil || st.State == "unreachable" {
		return st, nil
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := client.Do(c, "INFO")
	if err != nil {
		// Stop using it now; the connection loop checks again at once.
		shared.Drop(store)
		m.kickValkey()
		st.State, st.Detail = "unreachable", describe(err)
		return st, nil
	}
	text, _ := raw.(string)
	info := valkey.Info(text)
	st.Version = info["valkey_version"]
	if st.Version == "" {
		st.Version = info["redis_version"]
	}
	st.UptimeSeconds, _ = strconv.ParseInt(info["uptime_in_seconds"], 10, 64)
	st.MemoryUsed, _ = strconv.ParseInt(info["used_memory"], 10, 64)
	st.MemoryLimit, _ = strconv.ParseInt(info["maxmemory"], 10, 64)
	st.MemoryPolicy = info["maxmemory_policy"]
	st.AppendOnly = info["aof_enabled"] == "1"
	st.Clients, _ = strconv.Atoi(info["connected_clients"])
	if raw, err = client.Do(c, "CLIENT", "LIST"); err == nil {
		text, _ = raw.(string)
		ids := []string{}
		for _, name := range valkey.ClientNames(text) {
			if id, ok := strings.CutPrefix(name, l.prefix+"core:"); ok && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		for _, id := range ids {
			core := ValkeyCore{ID: id}
			_ = m.DB.QueryRow(ctx, `SELECT url,role FROM core_replicas WHERE id=$1`, id).Scan(&core.URL, &core.Role)
			st.Cores = append(st.Cores, core)
		}
	}
	return st, nil
}
