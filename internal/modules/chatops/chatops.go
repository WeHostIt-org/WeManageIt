// Package chatops lets people work with WeManageIt from the chat they
// already use (docs/CHATOPS.md): Discord, Slack, Telegram, Matrix and
// Mattermost.
//
// An administrator adds a connection to a chat platform and lists the
// channels commands may come from. Each person links their own chat account
// with a one-time code made while signed in; nothing is ever matched by a
// display name. Every request from a platform is verified (a signature or
// a secret, a time window, and an ID taken once), and every command is a
// call to Core's own API as the linked person, as they are now: their role,
// rights, resource permissions and tenant decide what it answers. Commands
// that change something important wait for a confirmation, in the app with a
// recent sign-in unless the connection allows confirming in chat.
//
// Secrets (bot tokens, signing secrets) are sealed in the database, bound
// to their connection, and never returned or posted.
package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Tables lists the module's tables, all tenant-owned.
var Tables = []string{"chatops_connections", "chatops_channels", "chatops_links", "chatops_codes", "chatops_seen",
	"chatops_requests", "chatops_posts", "chatops_activity", "chatops_rate", "chatops_config", "chatops_config_versions", "chatops_runs", "chatops_postings", "chatops_rooms"}

// The schema creates the tables without tenant_id: tenancy.Own adds it with
// its policies, and the indexes that name it come after. IDs are Core's, so
// confined work needs no sequence.
const schemaV1 = `
CREATE TABLE chatops_connections(
 id uuid PRIMARY KEY,
 provider text NOT NULL CHECK(provider IN ('discord','slack','telegram','matrix','mattermost')),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 enabled boolean NOT NULL DEFAULT true,
 settings jsonb NOT NULL DEFAULT '{}',
 secrets text NOT NULL DEFAULT '',
 confirm_in text NOT NULL DEFAULT 'app' CHECK(confirm_in IN ('app','chat')),
 allow_private boolean NOT NULL DEFAULT false,
 addresses text[] NOT NULL DEFAULT '{}' CHECK(cardinality(addresses)<=50),
 version integer NOT NULL DEFAULT 1,
 last_event_at timestamptz,
 last_refused_at timestamptz,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE chatops_channels(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 channel text NOT NULL CHECK(length(channel) BETWEEN 1 AND 200),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 commands text[] NOT NULL DEFAULT '{}',
 runnable text[] NOT NULL DEFAULT '{}' CHECK(cardinality(runnable)<=100),
 position integer NOT NULL DEFAULT 0);
CREATE TABLE chatops_links(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 chat_user text NOT NULL CHECK(length(chat_user) BETWEEN 1 AND 300),
 chat_name text NOT NULL DEFAULT '',
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now(),
 last_used_at timestamptz);
CREATE TABLE chatops_codes(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 digest text NOT NULL,
 expires_at timestamptz NOT NULL);
CREATE TABLE chatops_seen(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 delivery text NOT NULL CHECK(length(delivery) BETWEEN 1 AND 100),
 seen_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE chatops_requests(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 channel text NOT NULL,
 link_id uuid NOT NULL REFERENCES chatops_links(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 command text NOT NULL,
 summary text NOT NULL,
 sealed text NOT NULL,
 confirm_in text NOT NULL CHECK(confirm_in IN ('app','chat')),
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','done','failed','cancelled')),
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 answered_at timestamptz);
CREATE TABLE chatops_posts(
 id uuid PRIMARY KEY,
 channel_id uuid NOT NULL REFERENCES chatops_channels(id) ON DELETE CASCADE,
 alert_id bigint NOT NULL,
 message text NOT NULL,
 level text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE chatops_activity(
 id uuid PRIMARY KEY,
 at timestamptz NOT NULL DEFAULT now(),
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 channel text NOT NULL DEFAULT '',
 chat_user text NOT NULL DEFAULT '',
 chat_name text NOT NULL DEFAULT '',
 username text NOT NULL DEFAULT '',
 command text NOT NULL DEFAULT '',
 outcome text NOT NULL,
 detail text NOT NULL DEFAULT '');
CREATE TABLE chatops_rate(
 id uuid PRIMARY KEY,
 key text NOT NULL,
 window_start timestamptz NOT NULL,
 count integer NOT NULL DEFAULT 0);`

const indexesV1 = `
CREATE UNIQUE INDEX chatops_connections_name ON chatops_connections(tenant_id,lower(name));
CREATE UNIQUE INDEX chatops_channels_one ON chatops_channels(tenant_id,connection_id,channel);
CREATE UNIQUE INDEX chatops_links_one ON chatops_links(tenant_id,connection_id,chat_user);
CREATE INDEX chatops_links_user ON chatops_links(tenant_id,user_id);
CREATE UNIQUE INDEX chatops_codes_digest ON chatops_codes(tenant_id,digest);
CREATE UNIQUE INDEX chatops_seen_one ON chatops_seen(tenant_id,connection_id,delivery);
CREATE INDEX chatops_seen_at ON chatops_seen(seen_at);
CREATE INDEX chatops_requests_user ON chatops_requests(tenant_id,user_id,state);
CREATE UNIQUE INDEX chatops_posts_one ON chatops_posts(tenant_id,channel_id,alert_id);
CREATE INDEX chatops_posts_alert ON chatops_posts(alert_id);
CREATE INDEX chatops_activity_at ON chatops_activity(tenant_id,at DESC);
CREATE UNIQUE INDEX chatops_rate_one ON chatops_rate(tenant_id,key);
INSERT INTO module_migrations VALUES('chatops',1);`

// The second version holds the control panel's settings, and requests that
// wait for another person.
const schemaV2 = `
CREATE TABLE chatops_config(
 id uuid PRIMARY KEY,
 draft jsonb NOT NULL DEFAULT '{}',
 published jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 0,
 number integer NOT NULL DEFAULT 0,
 draft_by text NOT NULL DEFAULT '',
 draft_at timestamptz,
 published_by text NOT NULL DEFAULT '',
 published_at timestamptz);
CREATE TABLE chatops_config_versions(
 id uuid PRIMARY KEY,
 number integer NOT NULL,
 config jsonb NOT NULL,
 changes jsonb NOT NULL DEFAULT '[]',
 published_by text NOT NULL DEFAULT '',
 published_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE chatops_requests DROP CONSTRAINT chatops_requests_confirm_in_check;
ALTER TABLE chatops_requests ADD CONSTRAINT chatops_requests_confirm_in_check CHECK(confirm_in IN ('app','chat','second'));`

const indexesV2 = `
CREATE UNIQUE INDEX chatops_config_one ON chatops_config(tenant_id);
CREATE UNIQUE INDEX chatops_config_versions_one ON chatops_config_versions(tenant_id,number);
INSERT INTO module_migrations VALUES('chatops',2);`

// The third version holds the executions whose end is told in chat.
const schemaV3 = `
CREATE TABLE chatops_runs(
 id uuid PRIMARY KEY,
 connection_id uuid NOT NULL REFERENCES chatops_connections(id) ON DELETE CASCADE,
 channel text NOT NULL,
 message text NOT NULL DEFAULT '',
 chat_user text NOT NULL DEFAULT '',
 sealed text NOT NULL DEFAULT '',
 username text NOT NULL DEFAULT '',
 command text NOT NULL DEFAULT '',
 run text NOT NULL,
 page text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());`

const indexesV3 = `
CREATE INDEX chatops_runs_run ON chatops_runs(tenant_id,run);
INSERT INTO module_migrations VALUES('chatops',3);`

// The fourth version holds boards and reports, and what people are told
// privately.
const schemaV4 = `
CREATE TABLE chatops_postings(
 id uuid PRIMARY KEY,
 kind text NOT NULL CHECK(kind IN ('board','report')),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 channel_id uuid NOT NULL REFERENCES chatops_channels(id) ON DELETE CASCADE,
 user_id uuid REFERENCES users(id) ON DELETE SET NULL,
 enabled boolean NOT NULL DEFAULT true,
 spec jsonb NOT NULL,
 message text NOT NULL DEFAULT '',
 state jsonb NOT NULL DEFAULT '{}',
 problem text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 last_at timestamptz,
 next_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE chatops_links ADD COLUMN notify text[] NOT NULL DEFAULT '{}' CHECK(cardinality(notify)<=10);
ALTER TABLE chatops_links ADD COLUMN direct text NOT NULL DEFAULT '';
ALTER TABLE chatops_links ADD COLUMN told jsonb NOT NULL DEFAULT '{}';
ALTER TABLE chatops_links ADD COLUMN told_problem text NOT NULL DEFAULT '';`

const indexesV4 = `
CREATE INDEX chatops_postings_due ON chatops_postings(tenant_id,next_at) WHERE enabled;
INSERT INTO module_migrations VALUES('chatops',4);`

// schemaV5 is the assistant in chat: the conversation a person's questions
// from a channel go on in. A connection may be made by Core itself.
const schemaV5 = `
ALTER TABLE chatops_connections DROP CONSTRAINT chatops_connections_provider_check;
ALTER TABLE chatops_connections ADD CONSTRAINT chatops_connections_provider_check CHECK(provider IN ('discord','slack','teams','googlechat','telegram','matrix','mattermost'));
ALTER TABLE chatops_links ADD COLUMN asked text NOT NULL DEFAULT '';
ALTER TABLE chatops_links ADD COLUMN asked_channel text NOT NULL DEFAULT '';
ALTER TABLE chatops_links ADD COLUMN asked_at timestamptz;
ALTER TABLE chatops_connections ADD COLUMN dial_out boolean NOT NULL DEFAULT false;
ALTER TABLE chatops_connections ADD COLUMN dial_state text NOT NULL DEFAULT '';
ALTER TABLE chatops_connections ADD COLUMN dial_problem text NOT NULL DEFAULT '';
ALTER TABLE chatops_connections ADD COLUMN dial_at timestamptz;
ALTER TABLE chatops_postings DROP CONSTRAINT chatops_postings_kind_check;
ALTER TABLE chatops_postings ADD CONSTRAINT chatops_postings_kind_check CHECK(kind IN ('board','report','room'));
CREATE TABLE chatops_rooms(
 id uuid PRIMARY KEY,
 posting_id uuid NOT NULL REFERENCES chatops_postings(id) ON DELETE CASCADE,
 incident_id text NOT NULL,
 number bigint NOT NULL,
 channel text NOT NULL,
 message text NOT NULL DEFAULT '',
 place text NOT NULL DEFAULT '',
 thread text NOT NULL DEFAULT '',
 link text NOT NULL DEFAULT '',
 own boolean NOT NULL DEFAULT false,
 last_event bigint NOT NULL DEFAULT 0,
 shown text NOT NULL DEFAULT '',
 closed_at timestamptz,
 created_at timestamptz NOT NULL);`

const indexesV5 = `
CREATE UNIQUE INDEX chatops_rooms_one ON chatops_rooms(tenant_id,posting_id,incident_id);
CREATE INDEX chatops_rooms_place ON chatops_rooms(tenant_id,place) WHERE closed_at IS NULL;
INSERT INTO module_migrations VALUES('chatops',5);`

// Limits. A person's own commands are counted before their channel's, and
// those before the connection's, so one busy account or channel does not
// lock out everyone.
const (
	maxConnections      = 20
	maxChannels         = 100
	maxBody             = 256 << 10
	perConnectionMinute = 240
	perChannelMinute    = 120
	perUserMinute       = 20
	// unlinkedMinute is what the accounts nobody linked may send together
	// through a connection.
	unlinkedMinute = 120
	// refusedMinute is how many requests that cannot be verified are looked
	// at from one address before the rest are turned away.
	refusedMinute   = 30
	linkTriesMinute = 5
	maxAddresses    = 50
	// secretsLife is how long a connection's opened secrets stay in memory.
	secretsLife = time.Minute
	// window is how old a request from a platform may be.
	window = 5 * time.Minute
	// codeLife is how long a link code works.
	codeLife = 10 * time.Minute
	// codeLength is how many letters and digits a link code has.
	codeLength = 16
	// requestLife is how long a command waits for its confirmation.
	requestLife = 10 * time.Minute
	// seenLife is how long a delivery's ID is remembered. It is far longer
	// than window because some platforms' button presses carry no time.
	seenLife = 30 * 24 * time.Hour
	// activityLife is how long the list of commands is kept; the audit
	// trail keeps them by its own retention.
	activityLife = 90 * 24 * time.Hour
	// sealPurpose and requestPurpose bind sealed values to their rows.
	sealPurpose    = "chatops.connection"
	requestPurpose = "chatops.request"
)

// Module is ChatOps.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// API is Core's own API in process: authorization, the tenant gate and
	// the audit trail apply as they do to a request from the web app.
	API http.Handler
	// ActiveUser is a person as they are now, false when they may not act.
	ActiveUser func(ctx context.Context, userID string) (platform.User, bool)
	// Recent answers whether the request's session has a recent sign-in,
	// refusing the request when it does not (step-up).
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// Base is Core's public address, for links and the addresses platforms
	// post to.
	Base func(ctx context.Context) string
	// Serves reports whether the edition serves a module; commands that
	// need one it does not serve are not offered.
	Serves func(module string) bool
	// IncidentOf is the open incident an alert belongs to ("" for none), and
	// AlertsOf an incident's alerts.
	IncidentOf func(ctx context.Context, alertID int64) string
	AlertsOf   func(ctx context.Context, incidentID string) []int64
	// RunStates are executions as they are now, by ID; one that is gone is
	// left out.
	RunStates func(ctx context.Context, ids []string) (map[string]RunState, error)
	// FailedRuns are the executions a person started that failed after a time,
	// the oldest first.
	FailedRuns func(ctx context.Context, username string, after time.Time) ([]OwnRun, error)
	// PublicStatus is a published status page by ID, false when there is none.
	PublicStatus func(ctx context.Context, id string) (PublicPage, bool, error)
	// Usage is a server's cpu, memory or disk use in percent over the time
	// until now, for the charts of alerts.
	Usage func(ctx context.Context, environmentID, metric string, back time.Duration) ([]float64, error)
	// RunbookFor is the published Runbook linked to what an alert is about,
	// "" for none.
	RunbookFor func(ctx context.Context, a alerts.Alert) string
	// Ask is the AI Assistant answering a person, who may read its refusals.
	Ask func(ctx context.Context, u platform.User, conversation, question string) (Asked, error)
	// InGroup reports whether a person is in a WeManageIt group.
	InGroup func(ctx context.Context, userID, groupID string) bool
	// Client and Hosts replace the guarded client and the hosted platforms'
	// addresses in tests; Now replaces the clock.
	Client *http.Client
	// Egress are the only hosts a tenant's connections may reach; empty is
	// every public one.
	Egress func(ctx context.Context, t tenant.ID) ([]string, error)
	Hosts  map[string]string
	Now    func() time.Time

	work  sync.WaitGroup
	slots chan struct{}
	// asking are the assistant's answers being written, which take longer.
	asking chan struct{}

	// unverified counts requests nobody verified, events those that were.
	unverified, events minuteCounts

	asked suggestions

	vouching vouching

	openMu sync.Mutex
	opened map[string]openedSecrets

	configMu sync.Mutex
	configs  map[tenant.ID]cachedConfig
}

// minuteCounts counts by key within the current minute, in this Core's
// memory only. Past its capacity new keys are not kept.
type minuteCounts struct {
	mu    sync.Mutex
	start time.Time
	n     map[string]int
}

const minuteCapacity = 20000

func (c *minuteCounts) add(now time.Time, key string) int   { return c.at(now, key, 1) }
func (c *minuteCounts) count(now time.Time, key string) int { return c.at(now, key, 0) }

func (c *minuteCounts) at(now time.Time, key string, by int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if start := now.Truncate(time.Minute); c.n == nil || !start.Equal(c.start) {
		c.start, c.n = start, map[string]int{}
	}
	n, known := c.n[key]
	n += by
	if by != 0 && (known || len(c.n) < minuteCapacity) {
		c.n[key] = n
	}
	return n
}

type openedSecrets struct {
	sealed string
	values map[string]string
	until  time.Time
}

// open returns a connection's secrets, kept in memory for a moment so that
// a burst of requests does not open them each time. Changed ones are opened
// at once, because what is stored no longer matches.
func (m *Module) open(ctx context.Context, owner int64, id, sealed string) (map[string]string, error) {
	now := m.now()
	m.openMu.Lock()
	x, ok := m.opened[id]
	m.openMu.Unlock()
	if ok && x.sealed == sealed && now.Before(x.until) {
		return maps.Clone(x.values), nil
	}
	plain, err := m.keys().Open(ctx, owner, sealPurpose, id, sealed)
	if err != nil {
		return nil, err
	}
	x = openedSecrets{sealed: sealed, values: map[string]string{}, until: now.Add(secretsLife)}
	if err := json.Unmarshal([]byte(plain), &x.values); err != nil {
		return nil, err
	}
	m.openMu.Lock()
	defer m.openMu.Unlock()
	for k, old := range m.opened {
		if !now.Before(old.until) {
			delete(m.opened, k)
		}
	}
	if m.opened == nil {
		m.opened = map[string]openedSecrets{}
	}
	m.opened[id] = x
	return maps.Clone(x.values), nil
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.chatops.schema'))`); err != nil {
		return nil, err
	}
	var applied int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM module_migrations WHERE module='chatops'`).Scan(&applied); err != nil {
		return nil, err
	}
	steps := []struct{ schema, indexes string }{{schemaV1, indexesV1}, {schemaV2, indexesV2}, {schemaV3, indexesV3}, {schemaV4, indexesV4}, {schemaV5, indexesV5}}
	steps = steps[min(applied, len(steps)):]
	for _, x := range steps {
		if _, err = tx.Exec(ctx, x.schema); err != nil {
			return nil, err
		}
	}
	for _, t := range Tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	for _, x := range steps {
		if _, err = tx.Exec(ctx, x.indexes); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, slots: make(chan struct{}, 16), asking: make(chan struct{}, 6)}, tx.Commit(ctx)
}

// Run removes what has expired, sends boards and reports, and tells people
// their news, until ctx ends.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	soon := time.NewTicker(followEvery)
	defer soon.Stop()
	posts := time.NewTicker(postEvery)
	defer posts.Stop()
	go m.dialAll(ctx)
	people := time.NewTicker(personalEvery)
	defer people.Stop()
	for {
		if err := m.prune(tenant.AsPlatform(ctx)); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "ChatOps: removing expired rows failed", "error", err)
		}
		for again := true; again; {
			select {
			case <-ctx.Done():
				return
			case <-soon.C:
				if err := m.followUp(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "ChatOps: looking for ended executions failed", "error", err)
				}
			case <-posts.C:
				if err := m.postDue(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "ChatOps: looking for boards and reports failed", "error", err)
				}
			case <-people.C:
				if err := m.tellPeople(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "ChatOps: looking for news for people failed", "error", err)
				}
			case <-t.C:
				again = false
			}
		}
	}
}

func (m *Module) prune(ctx context.Context) error {
	now := m.now()
	for _, x := range []struct {
		sql string
		at  time.Time
	}{
		{`DELETE FROM chatops_codes WHERE expires_at<$1`, now},
		{`DELETE FROM chatops_seen WHERE seen_at<$1`, now.Add(-seenLife)},
		{`DELETE FROM chatops_requests WHERE expires_at<$1`, now.Add(-24 * time.Hour)},
		{`DELETE FROM chatops_activity WHERE at<$1`, now.Add(-activityLife)},
		{`DELETE FROM chatops_posts WHERE created_at<$1`, now.Add(-activityLife)},
		{`DELETE FROM chatops_rooms WHERE closed_at<$1`, now.Add(-activityLife)},
		{`DELETE FROM chatops_runs WHERE created_at<$1`, now.Add(-followLife)},
		{`DELETE FROM chatops_rate WHERE window_start<$1`, now.Add(-time.Hour)},
	} {
		if _, err := m.DB.Exec(ctx, x.sql, x.at); err != nil {
			return err
		}
	}
	return nil
}

// Wait waits for commands still being answered.
func (m *Module) Wait() { m.work.Wait() }

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) base(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	// The address is a platform setting, which confined work cannot read.
	return strings.TrimRight(m.Base(tenant.AsPlatform(ctx)), "/")
}

func (m *Module) serves(module string) bool { return m.Serves == nil || m.Serves(module) }

func tenantOf(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

// inTenant reports work inside a tenant other than the platform.
func inTenant(ctx context.Context) bool { return tenant.Of(ctx) != tenant.Platform }

// Connection is a chat platform connection. Secrets are never returned;
// Configured names the ones that are stored.
type Connection struct {
	ID       string            `json:"id"`
	Provider string            `json:"provider"`
	Name     string            `json:"name"`
	Enabled  bool              `json:"enabled"`
	Settings map[string]string `json:"settings"`
	// Configured are the stored secrets' names.
	Configured []string `json:"configured"`
	// ConfirmIn is where commands that change something important are
	// confirmed: app (with a recent sign-in) or chat.
	ConfirmIn string `json:"confirmIn"`
	// AllowPrivate lets the connection reach a chat server on a private
	// address. Tenants cannot set it.
	AllowPrivate bool `json:"allowPrivate"`
	// Addresses are the only ones the platform's requests are taken from,
	// as addresses or ranges; none means any.
	Addresses []string  `json:"addresses"`
	Channels  []Channel `json:"channels"`
	// DialOut says that Core connects to the platform, so that the platform
	// needs no way to reach Core. DialState is then connecting, connected or
	// problem, since DialAt, and DialProblem says why.
	DialOut     bool       `json:"dialOut"`
	DialState   string     `json:"dialState"`
	DialProblem string     `json:"dialProblem"`
	DialAt      *time.Time `json:"dialAt"`
	// Endpoint is the address the platform posts to.
	Endpoint      string     `json:"endpoint"`
	Version       int        `json:"version"`
	LastEventAt   *time.Time `json:"lastEventAt"`
	LastRefusedAt *time.Time `json:"lastRefusedAt"`
	CreatedAt     time.Time  `json:"createdAt"`

	secrets map[string]string
	tenant  tenant.ID
	// sealed are the secrets as stored.
	sealed string
}

// Channel is a channel commands may come from.
type Channel struct {
	ID string `json:"id"`
	// Channel is the platform's own ID of the channel, room or chat.
	Channel string `json:"channel"`
	Name    string `json:"name"`
	// Commands are the command groups allowed there (Groups).
	Commands []string `json:"commands"`
	// Runnable are the Actions and Procedures the run command may start
	// there, as action:<id> and procedure:<id>.
	Runnable []string `json:"runnable"`
}

// Groups are the command groups a channel allows, in the order the form
// lists them.
var Groups = []string{"status", "alerts", "oncall", "observe", "alert-actions", "incidents", "page", "containers", "power", "logs", "deploy", "backups", "run", "approvals", "issues", "ask", "killswitch"}

func (m *Module) connections(ctx context.Context, where string, args ...any) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,provider,name,enabled,settings,secrets,confirm_in,allow_private,addresses,version,last_event_at,last_refused_at,created_at,tenant_id,dial_out,dial_state,dial_problem,dial_at
 FROM chatops_connections WHERE `+where+` ORDER BY lower(name)`, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Connection, error) {
		var c Connection
		var settings []byte
		var sealed string
		var t int64
		if err := row.Scan(&c.ID, &c.Provider, &c.Name, &c.Enabled, &settings, &sealed, &c.ConfirmIn, &c.AllowPrivate, &c.Addresses, &c.Version, &c.LastEventAt, &c.LastRefusedAt, &c.CreatedAt, &t, &c.DialOut, &c.DialState, &c.DialProblem, &c.DialAt); err != nil {
			return c, err
		}
		c.tenant = tenant.ID(t)
		c.Settings, c.secrets, c.Channels, c.Configured = map[string]string{}, map[string]string{}, []Channel{}, []string{}
		_ = json.Unmarshal(settings, &c.Settings)
		if c.appOnly() {
			c.ConfirmIn = "app"
		}
		c.sealed = sealed
		c.Endpoint = "/hooks/chatops/" + c.ID
		return c, nil
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		c := &list[i]
		if c.sealed != "" && m.Vault != nil {
			if values, err := m.open(ctx, int64(c.tenant), c.ID, c.sealed); err != nil {
				slog.WarnContext(ctx, "ChatOps: a connection's secrets could not be opened", "connection", c.ID)
			} else {
				c.secrets = values
			}
		}
		for k, v := range c.secrets {
			if v != "" {
				c.Configured = append(c.Configured, k)
			}
		}
		slices.Sort(c.Configured)
		if list[i].Channels, err = m.channels(ctx, list[i].ID, int64(list[i].tenant)); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (m *Module) channels(ctx context.Context, connection string, t int64) ([]Channel, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,channel,name,commands,runnable FROM chatops_channels WHERE tenant_id=$1 AND connection_id::text=$2 ORDER BY position,lower(name)`, t, connection)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Channel, error) {
		var c Channel
		return c, row.Scan(&c.ID, &c.Channel, &c.Name, &c.Commands, &c.Runnable)
	})
	if list == nil {
		list = []Channel{}
	}
	return list, err
}

// connection is one connection of ctx's tenant.
func (m *Module) connection(ctx context.Context, id string) (Connection, error) {
	list, err := m.connections(ctx, `tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id)
	if err != nil {
		return Connection{}, err
	}
	if len(list) == 0 {
		return Connection{}, pgx.ErrNoRows
	}
	return list[0], nil
}

// appOnly reports a platform that does not prove who sent a command, so
// every change is confirmed in the app.
func (c Connection) appOnly() bool {
	p := providers[c.Provider]
	return p != nil && p.AppOnly
}

// from reports whether requests are taken from an address.
func (c Connection) from(address string) bool {
	if len(c.Addresses) == 0 {
		return true
	}
	ip, err := netip.ParseAddr(address)
	return err == nil && slices.ContainsFunc(c.Addresses, func(s string) bool {
		p, err := netip.ParsePrefix(s)
		return err == nil && p.Contains(ip.Unmap().WithZone(""))
	})
}

func (c Connection) channel(id string) (Channel, bool) {
	i := slices.IndexFunc(c.Channels, func(x Channel) bool { return x.Channel == id })
	if i < 0 {
		return Channel{}, false
	}
	return c.Channels[i], true
}

// allow counts a request under key in the database, so every Core shares
// the count, and reports whether it is within perMinute.
func (m *Module) allow(ctx context.Context, key string, perMinute int) bool {
	var n int
	start := m.now().UTC().Truncate(time.Minute)
	err := m.DB.QueryRow(ctx, `INSERT INTO chatops_rate(tenant_id,id,key,window_start,count) VALUES($1,$2,$3,$4,1)
 ON CONFLICT(tenant_id,key) DO UPDATE SET count=CASE WHEN chatops_rate.window_start=$4 THEN chatops_rate.count+1 ELSE 1 END,window_start=$4
 RETURNING count`, tenantOf(ctx), platform.ID(), key, start).Scan(&n)
	return err == nil && n <= perMinute
}

// keys seal a connection's secrets, a tenant's with its own key.
func (m *Module) keys() platform.TenantKeys { return platform.TenantKeys{DB: m.DB, Vault: m.Vault} }

// allowed holds a tenant's connection to the hosts the platform allows it.
func (m *Module) allowed(ctx context.Context, c Connection, host string) error {
	if m.Egress == nil || c.tenant == tenant.Platform {
		return nil
	}
	list, err := m.Egress(ctx, c.tenant)
	if err == nil && !netguard.HostAllowed(list, host) {
		err = errors.New("the chat server's address is not among the outgoing addresses your provider allows")
	}
	return err
}

// client reaches chat platforms: public addresses only, unless the
// connection's administrator allowed a private one, never the cloud
// metadata service, and never through a redirect.
func (m *Module) client(c Connection) *http.Client {
	if m.Client != nil {
		return m.Client
	}
	if c.AllowPrivate && c.tenant == tenant.Platform {
		return privateClient
	}
	return publicClient
}

var publicClient, privateClient = guarded(false), guarded(true)

func guarded(private bool) *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: netguard.GuardedDialer(private, 5*time.Second).DialContext, Proxy: nil, TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 90 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// refusal is an error whose text may be shown to the caller.
type refusal struct {
	status  int
	message string
}

func (e refusal) Error() string { return e.message }

// Refusal is a refusal a hook gives; the person reads its words.
func Refusal(status int, message string) error { return refuse(status, message) }

func refuse(status int, message string) error { return refusal{status, message} }

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var x refusal
	type coded interface{ SQLState() string }
	var c coded
	switch {
	case errors.As(err, &x):
		platform.Error(w, x.status, x.message)
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Not found")
	case errors.As(err, &c) && c.SQLState() == "23505":
		platform.Error(w, 409, "A connection with this name, or the same channel twice, already exists")
	default:
		slog.ErrorContext(r.Context(), "ChatOps: request failed", "error", err)
		platform.Error(w, 500, "ChatOps could not complete the request")
	}
}
