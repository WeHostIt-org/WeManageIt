package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Connection is a provider account WeManageIt reads, and may change within
// its rails. The token is never returned.
type Connection struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Currency string `json:"currency"`
	// Sync reads the account's servers and catalog in the background.
	Sync bool `json:"sync"`
	// Actions allows creating servers (and later resizing and stopping
	// them); Destroy allows destroying servers WeManageIt created. Both
	// are off until an administrator turns them on.
	Actions bool `json:"actions"`
	Destroy bool `json:"destroy"`
	// Rails: at most MaxServers servers WeManageIt created at once, none
	// larger than MaxVCPUs and MaxMemoryGB, and their estimated monthly
	// cost together at most MaxMonthly (a decimal in Currency). Zero
	// allows none.
	MaxServers  int    `json:"maxServers"`
	MaxVCPUs    int    `json:"maxVcpus"`
	MaxMemoryGB int    `json:"maxMemoryGb"`
	MaxMonthly  string `json:"maxMonthly"`
	// State is ok, failing or unknown, with the provider's last message.
	State     string     `json:"state"`
	Message   string     `json:"message"`
	CheckedAt *time.Time `json:"checkedAt"`
	OKAt      *time.Time `json:"okAt"`
	// Servers counts the account's servers; Created those WeManageIt
	// created that still exist, with their estimated monthly cost.
	Servers        int    `json:"servers"`
	Created        int    `json:"created"`
	CreatedMonthly string `json:"createdMonthly"`
	Revision       int    `json:"revision"`
	CreatedBy      string `json:"createdBy"`
	// Options are the provider's own settings that are not secret.
	Options Options `json:"options"`
	// ServerLimit is the account's limit of servers, typed by an
	// administrator where the provider does not report it; 0 is unknown.
	ServerLimit int `json:"serverLimit"`
	// ResourcesAt is when snapshots, volumes and the rest were last read,
	// and ResourcesMessage why the last read of them failed.
	ResourcesAt      *time.Time `json:"resourcesAt"`
	ResourcesMessage string     `json:"resourcesMessage"`
}

// ConnectionInput adds or changes a connection. Token is write-only: empty
// keeps the saved one when changing.
type ConnectionInput struct {
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Token       string `json:"token,omitempty"`
	Sync        bool   `json:"sync"`
	Actions     bool   `json:"actions"`
	Destroy     bool   `json:"destroy"`
	MaxServers  int    `json:"maxServers"`
	MaxVCPUs    int    `json:"maxVcpus"`
	MaxMemoryGB int    `json:"maxMemoryGb"`
	MaxMonthly  string `json:"maxMonthly"`
	Revision    int    `json:"revision"`
	// Options and ServerLimit left out keep what is saved.
	Options     *Options `json:"options,omitempty"`
	ServerLimit *int     `json:"serverLimit,omitempty"`
}

var projectRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
var openstackUserRE = regexp.MustCompile(`^[\x21-\x7e]{1,64}$`)

// checkOptions checks a provider's own settings; only OVHcloud has any.
func checkOptions(provider string, o *Options) error {
	if provider != OVH {
		if o != nil && (o.Project != "" || o.User != "" || len(o.Regions) > 0) {
			return errors.New("This provider needs only its API token")
		}
		return nil
	}
	if o == nil {
		return errors.New("OVHcloud needs the project's ID, its OpenStack user and the regions to read")
	}
	o.Project, o.User = strings.ToLower(strings.TrimSpace(o.Project)), strings.TrimSpace(o.User)
	if !projectRE.MatchString(o.Project) {
		return errors.New("The project ID is 32 letters and digits, as OVHcloud shows it under the project's name")
	}
	if !openstackUserRE.MatchString(o.User) {
		return errors.New("Type the OpenStack user's name, such as user-AbC123")
	}
	seen, regions := map[string]bool{}, []string{}
	for _, r := range o.Regions {
		r = strings.ToUpper(strings.TrimSpace(r))
		if !regionPattern.MatchString(r) {
			return errors.New("A region is a name such as GRA11 or DE1")
		}
		if !seen[r] {
			seen[r] = true
			regions = append(regions, r)
		}
	}
	if len(regions) < 1 || len(regions) > 10 {
		return errors.New("Choose 1 to 10 regions")
	}
	o.Regions = regions
	return nil
}

var nameRE = regexp.MustCompile(`^[\pL\pN][\pL\pN _.,:()+&/-]*$`)
var tokenRE = regexp.MustCompile(`^[\x21-\x7e]{16,512}$`)

func (in *ConnectionInput) check(adding bool) (int64, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Token = strings.TrimSpace(in.Token)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || !nameRE.MatchString(in.Name) {
		return 0, errors.New("The name is 1 to 80 letters, digits, spaces and simple punctuation")
	}
	if adding {
		if _, ok := providerInfo(in.Provider); !ok {
			return 0, errors.New("Choose Hetzner Cloud, DigitalOcean or OVHcloud")
		}
		if err := checkOptions(in.Provider, in.Options); err != nil {
			return 0, err
		}
		if in.Token == "" {
			return 0, errors.New("Paste the provider's API token")
		}
	}
	if in.Token != "" && !tokenRE.MatchString(in.Token) {
		return 0, errors.New("The token is 16 to 512 printable characters without spaces")
	}
	if in.MaxServers < 0 || in.MaxServers > 500 || in.MaxVCPUs < 0 || in.MaxVCPUs > 512 || in.MaxMemoryGB < 0 || in.MaxMemoryGB > 4096 {
		return 0, errors.New("Keep the rails within 500 servers, 512 vCPUs and 4096 GB of memory")
	}
	if in.ServerLimit != nil && (*in.ServerLimit < 0 || *in.ServerLimit > 100000) {
		return 0, errors.New("The account's server limit is 0 (unknown) to 100000")
	}
	monthly := int64(0)
	if strings.TrimSpace(in.MaxMonthly) != "" {
		v, err := parseMicros(in.MaxMonthly)
		if err != nil || v < 0 || v > 10_000_000*1_000_000 {
			return 0, errors.New("The monthly limit is an amount such as 250 or 99.50")
		}
		monthly = v
	}
	// Turning changes on needs every rail: a connection that may spend
	// money always has a ceiling.
	if (in.Actions || in.Destroy) && (in.MaxServers == 0 || in.MaxVCPUs == 0 || in.MaxMemoryGB == 0 || monthly == 0) {
		return 0, errors.New("Set every rail (servers, vCPUs, memory and monthly cost) before turning on changes")
	}
	return monthly, nil
}

const connectionColumns = `p.id::text,p.name,p.provider,p.currency,p.sync,p.actions,p.destroy,p.max_servers,p.max_vcpus,p.max_memory_gb,p.max_monthly,
 p.state,p.message,p.checked_at,p.ok_at,p.revision,p.created_by,p.options,p.server_limit,p.resources_at,p.resources_message,
 (SELECT count(*) FROM cloud_servers s WHERE s.provider_id=p.id AND s.state<>'gone'),
 (SELECT count(*) FROM cloud_servers s WHERE s.provider_id=p.id AND s.origin='created' AND s.state NOT IN ('gone','destroyed','failed')),
 (SELECT COALESCE(sum(s.monthly),0) FROM cloud_servers s WHERE s.provider_id=p.id AND s.origin='created' AND s.state NOT IN ('gone','destroyed','failed'))`

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	var max, created int64
	var options []byte
	err := row.Scan(&c.ID, &c.Name, &c.Provider, &c.Currency, &c.Sync, &c.Actions, &c.Destroy, &c.MaxServers, &c.MaxVCPUs, &c.MaxMemoryGB, &max,
		&c.State, &c.Message, &c.CheckedAt, &c.OKAt, &c.Revision, &c.CreatedBy, &options, &c.ServerLimit, &c.ResourcesAt, &c.ResourcesMessage,
		&c.Servers, &c.Created, &created)
	_ = json.Unmarshal(options, &c.Options)
	if c.Options.Regions == nil {
		c.Options.Regions = []string{}
	}
	c.MaxMonthly, c.CreatedMonthly = formatMicros(max), formatMicros(created)
	return c, err
}

func (m *Module) connections(ctx context.Context) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+connectionColumns+` FROM cloud_providers p WHERE p.archived_at IS NULL ORDER BY lower(p.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) connection(ctx context.Context, id string) (Connection, error) {
	return scanConnection(m.DB.QueryRow(ctx, `SELECT `+connectionColumns+` FROM cloud_providers p WHERE p.id::text=$1 AND p.archived_at IS NULL`, id))
}

func (m *Module) kinds(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	platform.JSON(w, 200, ProviderList())
}

func (m *Module) listProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	list, err := m.connections(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the provider connections")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	monthly, err := in.check(true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Vault == nil {
		platform.Error(w, 500, "Secrets cannot be sealed")
		return
	}
	// Changes may spend money: turning them on asks for a recent sign-in.
	if (in.Actions || in.Destroy) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	info, _ := providerInfo(in.Provider)
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_providers(id,name,provider,token,currency,sync,actions,destroy,max_servers,max_vcpus,max_memory_gb,max_monthly,created_by,options,server_limit)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		id, in.Name, in.Provider, m.Vault.SealFor(tokenPurpose, id, in.Token), info.Currency, in.Sync, in.Actions, in.Destroy,
		in.MaxServers, in.MaxVCPUs, in.MaxMemoryGB, monthly, u.Username, optionsJSON(in.Options), limitOf(in.ServerLimit)); err != nil {
		if strings.Contains(err.Error(), "cloud_providers_name") {
			platform.Error(w, 409, "Another connection has this name")
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	// The audit keeps what the connection allows, never the token.
	if err = platform.AuditTx(ctx, tx, r, "cloud.provider.add", id, "success", nil, auditConnection(in, monthly)); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	m.syncSoon(id)
	c, _ := m.connection(ctx, id)
	platform.JSON(w, 201, c)
}

func optionsJSON(o *Options) []byte {
	if o == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(o)
	return b
}

func limitOf(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func auditConnection(in ConnectionInput, monthly int64) map[string]any {
	return map[string]any{"name": in.Name, "provider": in.Provider, "sync": in.Sync, "actions": in.Actions, "destroy": in.Destroy,
		"maxServers": in.MaxServers, "maxVcpus": in.MaxVCPUs, "maxMemoryGb": in.MaxMemoryGB, "maxMonthly": formatMicros(monthly), "tokenChanged": in.Token != "",
		"options": in.Options, "serverLimit": in.ServerLimit}
}

func (m *Module) saveProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	monthly, err := in.check(false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	before, err := m.connection(ctx, id)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if before.Revision != in.Revision {
		platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
		return
	}
	in.Provider = before.Provider
	if in.Options == nil {
		in.Options = &before.Options
	}
	if in.ServerLimit == nil {
		in.ServerLimit = &before.ServerLimit
	}
	if in.Provider != OVH {
		in.Options = &Options{}
	}
	if err = checkOptions(in.Provider, in.Options); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Options.Project != before.Options.Project {
		platform.Error(w, 409, "A connection keeps its project; add another connection for another project")
		return
	}
	if in.Options.User != before.Options.User && in.Token == "" {
		platform.Error(w, 400, "Type the new OpenStack user's password as well")
		return
	}
	// A region that is no longer read would make its servers look gone.
	for _, r := range before.Options.Regions {
		var left int
		if !slicesContains(in.Options.Regions, r) {
			_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_servers WHERE provider_id::text=$1 AND origin='created' AND location=$2 AND state = ANY($3)`, id, r, liveStates).Scan(&left)
		}
		if left > 0 {
			platform.Error(w, 409, "WeManageIt still has servers it created in "+r+"; keep the region until they are gone")
			return
		}
	}
	beforeMax, _ := parseMicros(before.MaxMonthly)
	loosens := (in.Actions && !before.Actions) || (in.Destroy && !before.Destroy) || in.MaxServers > before.MaxServers || in.MaxVCPUs > before.MaxVCPUs ||
		in.MaxMemoryGB > before.MaxMemoryGB || monthly > beforeMax || in.Token != ""
	if loosens && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	q := `UPDATE cloud_providers SET name=$2,sync=$3,actions=$4,destroy=$5,max_servers=$6,max_vcpus=$7,max_memory_gb=$8,max_monthly=$9,options=$11,server_limit=$12,revision=revision+1 WHERE id::text=$1 AND revision=$10 AND archived_at IS NULL`
	args := []any{id, in.Name, in.Sync, in.Actions, in.Destroy, in.MaxServers, in.MaxVCPUs, in.MaxMemoryGB, monthly, in.Revision, optionsJSON(in.Options), *in.ServerLimit}
	if in.Token != "" {
		q = `UPDATE cloud_providers SET name=$2,sync=$3,actions=$4,destroy=$5,max_servers=$6,max_vcpus=$7,max_memory_gb=$8,max_monthly=$9,options=$11,server_limit=$12,revision=revision+1,token=$13,state='unknown',message='' WHERE id::text=$1 AND revision=$10 AND archived_at IS NULL`
		args = append(args, m.Vault.SealFor(tokenPurpose, id, in.Token))
	}
	tag, err := tx.Exec(ctx, q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "cloud_providers_name") {
			platform.Error(w, 409, "Another connection has this name")
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
		return
	}
	beforeIn := ConnectionInput{Name: before.Name, Provider: before.Provider, Sync: before.Sync, Actions: before.Actions, Destroy: before.Destroy,
		MaxServers: before.MaxServers, MaxVCPUs: before.MaxVCPUs, MaxMemoryGB: before.MaxMemoryGB, Options: &before.Options, ServerLimit: &before.ServerLimit}
	if err = platform.AuditTx(ctx, tx, r, "cloud.provider.change", id, "success", auditConnection(beforeIn, beforeMax), auditConnection(in, monthly)); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if in.Token != "" {
		// Answers read with the previous token are not served.
		m.Perf.Forget(ctx, perfcache.Cloud, cacheScope(id))
	}
	if in.Token != "" || (in.Sync && !before.Sync) {
		m.syncSoon(id)
	}
	c, _ := m.connection(ctx, id)
	platform.JSON(w, 200, c)
}

// archiveProvider retires a connection; its servers' records are kept.
// While WeManageIt has servers it created on it, the connection stays, so
// they are never left without the record that proves they are its own.
func (m *Module) archiveProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	c, err := m.connection(ctx, id)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if c.Created > 0 {
		platform.Error(w, 409, "WeManageIt still has servers it created on this connection; destroy them or wait until they are gone first")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not archive the connection")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE cloud_providers SET archived_at=now(),sync=false,actions=false,destroy=false WHERE id::text=$1 AND archived_at IS NULL`, id); err != nil {
		platform.Error(w, 500, "Could not archive the connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.provider.archive", id, "success", map[string]string{"name": c.Name}, nil); err != nil {
		platform.Error(w, 500, "Could not archive the connection")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not archive the connection")
		return
	}
	m.Perf.Forget(ctx, perfcache.Cloud, cacheScope(id))
	w.WriteHeader(204)
}

func (m *Module) refreshProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if _, err := m.connection(ctx, id); err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	// Refresh reads the provider past the performance layer's cache.
	c, cancel := context.WithTimeout(perfcache.Fresh(context.WithoutCancel(ctx)), 2*time.Minute)
	defer cancel()
	err := m.syncConnection(c, id, true)
	platform.Audit(m.DB, r, "cloud.provider.refresh", id, outcome(err))
	// What waits for the provider's answer goes on now, not at the next tick.
	m.syncSoon("")
	conn, _ := m.connection(ctx, id)
	platform.JSON(w, 200, conn)
}

func outcome(err error) string {
	if err != nil {
		return "failure"
	}
	return "success"
}

// provider opens a connection's token and returns its API.
func (m *Module) provider(ctx context.Context, id string) (Provider, string, error) {
	var kind, sealed string
	var raw []byte
	var opts Options
	if err := m.DB.QueryRow(ctx, `SELECT provider,token,options FROM cloud_providers WHERE id::text=$1 AND archived_at IS NULL`, id).Scan(&kind, &sealed, &raw); err != nil {
		return nil, "", errors.New("There is no such provider connection")
	}
	if m.Vault == nil {
		return nil, "", errors.New("Secrets cannot be opened")
	}
	token, _, err := m.Vault.OpenFor(tokenPurpose, id, sealed)
	if err != nil {
		return nil, "", errors.New("Could not decrypt the provider token")
	}
	_ = json.Unmarshal(raw, &opts)
	p, err := newProvider(kind, token, opts, m.client(), cacheFor{m.Perf, id, tokenVersion(sealed)})
	return p, kind, err
}

// CatalogView is a connection's catalog as stored.
type CatalogView struct {
	Types     []CatalogType `json:"types"`
	Locations []Place       `json:"locations"`
	Images    []Place       `json:"images"`
	Currency  string        `json:"currency"`
	// Prices are a month's price of a gigabyte of snapshot (snapshot-gb)
	// and of volume (volume-gb), and of an unused address (ip).
	Prices map[string]string `json:"prices"`
	ReadAt *time.Time        `json:"readAt"`
}

// CatalogType is a server type with its price as text.
type CatalogType struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	VCPUs      int               `json:"vcpus"`
	MemoryMB   int               `json:"memoryMb"`
	DiskGB     int               `json:"diskGb"`
	Monthly    string            `json:"monthly"`
	Hourly     string            `json:"hourly"`
	Prices     map[string]string `json:"prices"`
	Deprecated bool              `json:"deprecated"`
	// Allowed says whether the connection's rails allow this size.
	Allowed bool `json:"allowed"`
}

func (m *Module) catalogOf(ctx context.Context, id string) (CatalogView, error) {
	c, err := m.connection(ctx, id)
	if err != nil {
		return CatalogView{}, err
	}
	v := CatalogView{Types: []CatalogType{}, Locations: []Place{}, Images: []Place{}, Prices: map[string]string{}, Currency: c.Currency}
	rows, err := m.DB.Query(ctx, `SELECT kind,item,name,vcpus,memory_mb,disk_gb,monthly,hourly,prices,deprecated,read_at FROM cloud_catalog_cache WHERE provider_id::text=$1 ORDER BY kind,vcpus,memory_mb,item`, id)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, item, name string
		var vcpus, mem, disk int
		var monthly, hourly int64
		var prices []byte
		var deprecated bool
		var at time.Time
		if err := rows.Scan(&kind, &item, &name, &vcpus, &mem, &disk, &monthly, &hourly, &prices, &deprecated, &at); err != nil {
			return v, err
		}
		if v.ReadAt == nil || at.After(*v.ReadAt) {
			v.ReadAt = &at
		}
		switch kind {
		case "type":
			t := CatalogType{ID: item, Name: name, VCPUs: vcpus, MemoryMB: mem, DiskGB: disk, Monthly: formatMicros(monthly), Hourly: formatMicros(hourly),
				Prices: map[string]string{}, Deprecated: deprecated,
				Allowed: vcpus <= c.MaxVCPUs && mem <= c.MaxMemoryGB*1024}
			var p map[string]int64
			_ = json.Unmarshal(prices, &p)
			for k, x := range p {
				t.Prices[k] = formatMicros(x)
			}
			v.Types = append(v.Types, t)
		case "location":
			v.Locations = append(v.Locations, Place{ID: item, Name: name})
		case "image":
			v.Images = append(v.Images, Place{ID: item, Name: name})
		case "price":
			// Small prices keep their fourth decimal.
			v.Prices[item] = formatSmall(monthly)
		}
	}
	return v, rows.Err()
}

func (m *Module) catalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	v, err := m.catalogOf(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the catalog")
		return
	}
	platform.JSON(w, 200, v)
}

// storeCatalog replaces a connection's catalog.
func (m *Module) storeCatalog(ctx context.Context, id string, c Catalog) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	now := m.now().UTC()
	if _, err = tx.Exec(ctx, `DELETE FROM cloud_catalog_cache WHERE provider_id::text=$1`, id); err != nil {
		return err
	}
	for i, t := range c.Types {
		if i >= 500 {
			break
		}
		prices, _ := json.Marshal(t.Locations)
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_catalog_cache(provider_id,kind,item,name,vcpus,memory_mb,disk_gb,monthly,hourly,prices,deprecated,read_at) VALUES($1::uuid,'type',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT DO NOTHING`,
			id, t.ID, t.Name, t.VCPUs, t.MemoryMB, t.DiskGB, t.Monthly, t.Hourly, prices, t.Deprecated, now); err != nil {
			return err
		}
	}
	for kind, list := range map[string][]Place{"location": c.Locations, "image": c.Images} {
		for i, p := range list {
			if i >= 500 {
				break
			}
			if _, err = tx.Exec(ctx, `INSERT INTO cloud_catalog_cache(provider_id,kind,item,name,read_at) VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, kind, p.ID, p.Name, now); err != nil {
				return err
			}
		}
	}
	for name, p := range c.Prices {
		if p <= 0 {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_catalog_cache(provider_id,kind,item,name,monthly,read_at) VALUES($1::uuid,'price',$2,$2,$3,$4) ON CONFLICT DO NOTHING`, id, name, p, now); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// unitPrice is one of Catalog.Prices from the stored catalog; 0 is unknown.
func (m *Module) unitPrice(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, provider, name string) int64 {
	var p int64
	_ = q.QueryRow(ctx, `SELECT monthly FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='price' AND item=$2`, provider, name).Scan(&p)
	return p
}

// priceOf is a type's monthly price at a location from the stored
// catalog, with its size; 0 is unknown.
func (m *Module) priceOf(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, provider, typ, location string) (monthly int64, vcpus, memoryMB int, known bool) {
	var all int64
	var prices []byte
	if err := q.QueryRow(ctx, `SELECT monthly,prices,vcpus,memory_mb FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='type' AND item=$2`, provider, typ).Scan(&all, &prices, &vcpus, &memoryMB); err != nil {
		return 0, 0, 0, false
	}
	t := ServerType{Monthly: all}
	_ = json.Unmarshal(prices, &t.Locations)
	monthly = t.MonthlyAt(location)
	return monthly, vcpus, memoryMB, monthly > 0
}
