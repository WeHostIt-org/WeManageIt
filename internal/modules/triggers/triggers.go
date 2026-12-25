// Package triggers starts Actions and Flows from events: email (a built-in
// SMTP receiver or IMAP polling), WebSocket messages, PostgreSQL changes,
// MQTT, Kafka, NATS, AMQP, AWS SQS and Google Pub/Sub messages, Azure Event
// Grid events, and Nextcloud, Google Drive and Google Calendar changes.
package triggers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

const schema = `
CREATE TABLE event_triggers(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id),folder_id uuid,name text NOT NULL,description text NOT NULL DEFAULT '',
 kind text NOT NULL,config jsonb NOT NULL DEFAULT '{}',secret text NOT NULL DEFAULT '',action_id uuid REFERENCES actions(id),flow_id uuid REFERENCES flows(id),
 argument text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,version integer NOT NULL DEFAULT 1,owner_id uuid NOT NULL REFERENCES users(id),
 token text NOT NULL DEFAULT '',state jsonb NOT NULL DEFAULT '{}',status text NOT NULL DEFAULT 'stopped',last_error text NOT NULL DEFAULT '',
 last_event_at timestamptz,events bigint NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK(num_nonnulls(action_id,flow_id)=1));
CREATE UNIQUE INDEX event_triggers_name ON event_triggers(workspace_id,name);
CREATE UNIQUE INDEX event_triggers_address ON event_triggers(lower(config->>'address')) WHERE kind='email' AND config->>'mode'='smtp';
INSERT INTO module_migrations VALUES('triggers',1);`

// Kinds are the event sources, with the configuration each needs.
var Kinds = map[string][]string{
	"email":     {"mode"},
	"websocket": {"url"},
	"postgres":  {"publication"},
	"mqtt":      {"broker", "topics"},
	"kafka":     {"brokers", "topics", "group"},
	"nats":      {"url", "subject"},
	"amqp":      {"url", "queue"},
	"sqs":       {"queueUrl", "region"},
	"pubsub":    {"project", "subscription"},
	"eventgrid": {},
	// plugin starts runs from an installed plugin's events (plugins.go).
	"plugin":    {"plugin", "event"},
	"nextcloud": {"url"},
	"gdrive":    {},
	"gcalendar": {"calendar"},
}

// secretRequired are the kinds whose credentials come from a shared secret.
var secretRequired = []string{"postgres", "sqs", "pubsub", "nextcloud", "gdrive", "gcalendar"}

// Trigger starts a run for each event from its source.
type Trigger struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Kind        string  `json:"kind"`
	// Config is the source's settings (see the documentation per kind).
	Config map[string]any `json:"config"`
	// Secret names the shared secret with the source's credentials.
	Secret   string `json:"secret"`
	ActionID string `json:"actionId"`
	FlowID   string `json:"flowId"`
	// Argument passes the whole event as this argument; empty passes its
	// fields as the arguments the target takes.
	Argument    string     `json:"argument"`
	Enabled     bool       `json:"enabled"`
	Version     int        `json:"version"`
	Owner       string     `json:"owner"`
	Status      string     `json:"status"`
	LastError   string     `json:"lastError,omitempty"`
	LastEventAt *time.Time `json:"lastEventAt"`
	Events      int64      `json:"events"`
	// Address is an SMTP trigger's email address; Endpoint an Event Grid
	// trigger's webhook URL. Both carry its token.
	Address  string `json:"address,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	ownerID  string
	token    string
}

// PrepareRun prepares a run of an Action or Flow with arguments.
type PrepareRun func(ctx context.Context, id string, args map[string]any, loose bool) (actions.Starter, int, error)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// PrepareAction and PrepareFlow start runs; Base is Core's public
	// address, for endpoints.
	PrepareAction, PrepareFlow PrepareRun
	Base                       func(ctx context.Context) string
	// SMTPAddr is where the built-in SMTP receiver listens (WMI_SMTP_ADDR),
	// SMTPDomain the domain in its addresses (WMI_SMTP_DOMAIN).
	SMTPAddr, SMTPDomain string
	// PluginEvent checks that an installed plugin reports an event, for
	// plugin triggers.
	PluginEvent func(ctx context.Context, plugin, event string) error
	// Interval is the default polling interval (60 seconds); Reconcile how
	// often listeners follow saved changes (3 seconds).
	Interval, Reconcile time.Duration
	mu                  sync.Mutex
	running             map[string]*runner
	limits              map[string]*bucket
	smtp                func() error
}

type runner struct {
	version int
	cancel  context.CancelFunc
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.triggers.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='triggers' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = migrateEvents(ctx, tx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Interval: time.Minute, Reconcile: 3 * time.Second, running: map[string]*runner{}, limits: map[string]*bucket{}}
	if err = m.sealPlainTokens(ctx, tx); err != nil {
		return nil, err
	}
	return m, tx.Commit(ctx)
}

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/triggers", m.list)
	private.HandleFunc("POST /api/triggers", m.save)
	private.HandleFunc("GET /api/triggers/{id}", m.get)
	private.HandleFunc("PUT /api/triggers/{id}", m.save)
	private.HandleFunc("DELETE /api/triggers/{id}", m.remove)
	private.HandleFunc("POST /api/triggers/{id}/token", m.rotateToken)
	public.HandleFunc("POST /hooks/triggers/{id}", m.push)
	public.HandleFunc("OPTIONS /hooks/triggers/{id}", m.push)
}

const columns = `t.id,t.workspace_id,t.folder_id,t.name,t.description,t.kind,t.config,t.secret,COALESCE(t.action_id::text,''),COALESCE(t.flow_id::text,''),t.argument,
 t.enabled,t.version,u.username,t.status,t.last_error,t.last_event_at,t.events,t.owner_id::text,t.token`

func scan(row pgx.Row) (Trigger, error) {
	var t Trigger
	var config []byte
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.FolderID, &t.Name, &t.Description, &t.Kind, &config, &t.Secret, &t.ActionID, &t.FlowID, &t.Argument,
		&t.Enabled, &t.Version, &t.Owner, &t.Status, &t.LastError, &t.LastEventAt, &t.Events, &t.ownerID, &t.token)
	_ = json.Unmarshal(config, &t.Config)
	if t.Config == nil {
		t.Config = map[string]any{}
	}
	return t, err
}

const from = ` FROM event_triggers t JOIN users u ON u.id=t.owner_id`

// public fills the fields only the API shows.
func (m *Module) public(ctx context.Context, t Trigger) Trigger {
	switch {
	case t.Kind == "email" && str(t.Config, "mode") == "smtp":
		domain := m.SMTPDomain
		if domain == "" {
			domain = "localhost"
		}
		t.Address = str(t.Config, "address") + "+" + m.tokenOf(t) + "@" + domain
	case t.Kind == "eventgrid" && m.Base != nil:
		t.Endpoint = strings.TrimRight(m.Base(ctx), "/") + "/hooks/triggers/" + t.ID + "?token=" + m.tokenOf(t)
	}
	return t
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+from+` WHERE $1='' OR t.workspace_id::text=$1 ORDER BY t.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load triggers")
		return
	}
	defer rows.Close()
	out := []Trigger{}
	for rows.Next() {
		if t, err := scan(rows); err == nil {
			out = append(out, m.public(r.Context(), t))
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) load(ctx context.Context, id string) (Trigger, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE t.id::text=$1`, id))
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	t, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Trigger not found")
		return
	}
	platform.JSON(w, 200, m.public(r.Context(), t))
}

var argumentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func str(c map[string]any, k string) string {
	v, _ := c[k].(string)
	return strings.TrimSpace(v)
}

func num(c map[string]any, k string, def int) int {
	if v, ok := c[k].(float64); ok {
		return int(v)
	}
	return def
}

func list(c map[string]any, k string) []string {
	var out []string
	switch v := c[k].(type) {
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case []any:
		for _, s := range v {
			if x, ok := s.(string); ok && strings.TrimSpace(x) != "" {
				out = append(out, strings.TrimSpace(x))
			}
		}
	}
	return out
}

func (t *Trigger) validate() error {
	t.Name, t.Description = strings.TrimSpace(t.Name), strings.TrimSpace(t.Description)
	need, ok := Kinds[t.Kind]
	switch {
	case t.Name == "" || utf8.RuneCountInString(t.Name) > 80:
		return errors.New("Use a name of 1–80 characters")
	case utf8.RuneCountInString(t.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case !ok:
		return errors.New("Unknown kind of trigger")
	case (t.ActionID == "") == (t.FlowID == ""):
		return errors.New("Choose the Action or the Flow the trigger runs")
	case t.Argument != "" && !argumentName.MatchString(t.Argument):
		return errors.New("Name the argument like a script parameter")
	case slices.Contains(secretRequired, t.Kind) && t.Secret == "":
		return errors.New("This kind of trigger takes its credentials from a shared secret")
	}
	if t.Config == nil {
		t.Config = map[string]any{}
	}
	raw, _ := json.Marshal(t.Config)
	if len(raw) > 16<<10 {
		return errors.New("Keep the configuration under 16 KiB")
	}
	for _, k := range need {
		if len(list(t.Config, k)) == 0 {
			return fmt.Errorf("Give the trigger its %s", k)
		}
	}
	if iv := num(t.Config, "intervalSeconds", 60); iv < 10 || iv > 86400 {
		return errors.New("Poll every 10 seconds to a day")
	}
	switch t.Kind {
	case "email":
		switch str(t.Config, "mode") {
		case "smtp":
			if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,40}$`).MatchString(str(t.Config, "address")) {
				return errors.New("Give the address's local part: lowercase letters, digits, dots and dashes")
			}
		case "imap":
			if str(t.Config, "host") == "" || t.Secret == "" {
				return errors.New("IMAP needs the server (host:port) and a shared secret with the user and password")
			}
		default:
			return errors.New("Email triggers receive by smtp or poll by imap")
		}
	case "websocket":
		if u := str(t.Config, "url"); !strings.HasPrefix(u, "ws://") && !strings.HasPrefix(u, "wss://") {
			return errors.New("WebSocket URLs start with ws:// or wss://")
		}
	case "postgres":
		if !pgName.MatchString(str(t.Config, "publication")) || (str(t.Config, "slot") != "" && !pgName.MatchString(str(t.Config, "slot"))) {
			return errors.New("Name the publication and slot with lowercase letters, digits and underscores")
		}
	case "mqtt":
		if q := num(t.Config, "qos", 1); q < 0 || q > 2 {
			return errors.New("MQTT QoS is 0, 1 or 2")
		}
	}
	return nil
}

func token() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Trigger
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	if in.WorkspaceID == "" && id != "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT workspace_id::text FROM event_triggers WHERE id::text=$1`, id).Scan(&in.WorkspaceID)
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	for _, t := range [][2]string{{"actions", in.ActionID}, {"flows", in.FlowID}} {
		var ok bool
		if t[1] != "" && (m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+t[0]+` WHERE id::text=$1 AND workspace_id::text=$2)`, t[1], in.WorkspaceID).Scan(&ok) != nil || !ok) {
			platform.Error(w, 400, "Triggers run Actions and Flows of their own workspace")
			return
		}
	}
	if in.Kind == "plugin" {
		if m.PluginEvent == nil || m.PluginEvent(r.Context(), str(in.Config, "plugin"), str(in.Config, "event")) != nil {
			platform.Error(w, 400, "Choose an event an installed plugin reports")
			return
		}
	}
	if in.Secret != "" {
		var ok bool
		if sharedvalues.Validate(map[string]string{"S": in.Secret}) != nil || m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, in.Secret).Scan(&ok) != nil || !ok {
			platform.Error(w, 400, "Choose an existing shared secret")
			return
		}
		// A trigger signs in with it at the address its settings name, so
		// changing those counts as binding it too.
		same := false
		if id != "" {
			now, _ := json.Marshal(in.Config)
			_ = m.DB.QueryRow(r.Context(), `SELECT secret=$3 AND kind=$4 AND config=$5::jsonb FROM event_triggers WHERE id::text=$1 AND workspace_id::text=$2`, id, in.WorkspaceID, in.Secret, in.Kind, string(now)).Scan(&same)
		}
		if !same && len(workspaces.MayUseSharedValues(r.Context(), m.DB, in.WorkspaceID, []string{in.Secret})) > 0 {
			platform.Error(w, 403, "This workspace may not use the shared value "+in.Secret+"; ask an administrator to allow it")
			return
		}
	}
	u := platform.CurrentUser(r)
	config, _ := json.Marshal(in.Config)
	values := []any{in.WorkspaceID, in.Name, in.Description, in.Kind, config, in.Secret, nullable(in.ActionID), nullable(in.FlowID), in.Argument, in.Enabled, u.ID}
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO event_triggers(workspace_id,name,description,kind,config,secret,action_id,flow_id,argument,enabled,owner_id,id,token)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, append(values, id, m.sealToken(id, token()))...)
	} else {
		var tag interface{ RowsAffected() int64 }
		// A changed source starts over: its cursors are reset.
		tag, err = m.DB.Exec(r.Context(), `UPDATE event_triggers SET workspace_id=$1,name=$2,description=$3,kind=$4,config=$5,secret=$6,action_id=$7,flow_id=$8,argument=$9,
 enabled=$10,owner_id=$11,state=CASE WHEN kind=$4 AND config=$5 THEN state ELSE '{}' END,version=version+1,updated_at=now() WHERE id::text=$12 AND version=$13`,
			append(values, id, in.Version)...)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The trigger is missing or changed since you opened it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Another trigger has this name in the workspace, or this email address")
		return
	}
	platform.Audit(m.DB, r, "trigger.save", id, "success")
	t, err := m.load(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the trigger")
		return
	}
	platform.JSON(w, 200, m.public(r.Context(), t))
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	t, _ := m.load(r.Context(), r.PathValue("id"))
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM event_triggers WHERE id::text=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The trigger is missing or changed since you opened it")
		return
	}
	if t.Kind == "postgres" {
		go m.dropSlot(t)
	}
	platform.Audit(m.DB, r, "trigger.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// bucket limits a trigger to 20 runs a second, with bursts of 100.
type bucket struct {
	tokens float64
	at     time.Time
}

func (m *Module) allow(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.limits[id]
	if b == nil {
		b = &bucket{tokens: 100, at: time.Now()}
		m.limits[id] = b
	}
	b.tokens = min(100, b.tokens+time.Since(b.at).Seconds()*20)
	b.at = time.Now()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// emit starts the trigger's run for one event.
func (m *Module) emit(ctx context.Context, t Trigger, event map[string]any) error {
	return m.emitOnce(ctx, t, event, "")
}

// emitOnce starts the trigger's run for one event unless an event with the
// same key started one within eventWindow (errDuplicateEvent). The key is
// recorded in the run's transaction, so a run that fails to start can be
// redelivered and concurrent duplicates start one run. An empty key is not
// deduplicated.
func (m *Module) emitOnce(ctx context.Context, t Trigger, event map[string]any, key string) error {
	if !m.allow(t.ID) {
		return errors.New("more than 20 events a second; slow down the source")
	}
	args, loose := event, true
	if t.Argument != "" {
		args, loose = map[string]any{t.Argument: event}, false
	}
	prepare, target := m.PrepareAction, t.ActionID
	if t.FlowID != "" {
		prepare, target = m.PrepareFlow, t.FlowID
	}
	if prepare == nil {
		return errors.New("runs are unavailable")
	}
	start, _, err := prepare(ctx, target, args, loose)
	if err != nil {
		return err
	}
	var u platform.User
	if err = m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, t.ownerID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return errors.New("whoever saved the trigger can no longer run it; save it again")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if key != "" {
		tag, err := tx.Exec(ctx, `INSERT INTO event_trigger_events(trigger_id,event_key) VALUES($1,$2)
 ON CONFLICT(trigger_id,event_key) DO UPDATE SET received_at=now() WHERE event_trigger_events.received_at < now() - make_interval(secs => $3)`, t.ID, key, eventWindow.Seconds())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errDuplicateEvent
		}
	}
	if _, _, err = start(ctx, tx, u, true); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE event_triggers SET events=events+1,last_event_at=now() WHERE id::text=$1`, t.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// secrets reads the trigger's shared secret.
func (m *Module) secret(ctx context.Context, t Trigger) (string, error) {
	if t.Secret == "" {
		return "", nil
	}
	// Its settings say which service the credentials are sent to.
	ctx = sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "trigger", ID: t.ID, Name: t.Name, Print: sharedvalues.Print(t.Kind, t.Config), User: platform.User{ID: t.ownerID}})
	v, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, map[string]string{"S": t.Secret})
	if err != nil {
		return "", err
	}
	return v["S"], nil
}

// credentials reads user:password (or user and password lines) from a
// secret.
func credentials(secret string) (string, string) {
	secret = strings.TrimSpace(secret)
	if u, p, ok := strings.Cut(secret, "\n"); ok {
		return strings.TrimSpace(u), strings.TrimSpace(p)
	}
	u, p, _ := strings.Cut(secret, ":")
	return u, p
}

// saveState keeps a polling source's cursor.
func (m *Module) saveState(ctx context.Context, t Trigger, state map[string]any) {
	raw, _ := json.Marshal(state)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE event_triggers SET state=$2 WHERE id::text=$1`, t.ID, raw)
}

func (m *Module) loadState(ctx context.Context, t Trigger) map[string]any {
	var raw []byte
	state := map[string]any{}
	if m.DB.QueryRow(ctx, `SELECT state FROM event_triggers WHERE id::text=$1`, t.ID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &state)
	}
	return state
}

func (m *Module) status(ctx context.Context, id, status, message string) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE event_triggers SET status=$2,last_error=$3 WHERE id::text=$1`, id, status, message)
}

// listener consumes a source until ctx ends or it fails.
type listener func(m *Module, ctx context.Context, t Trigger) error

var listeners = map[string]listener{}

// push kinds receive events on Core's endpoints rather than a listener.
var push = []string{"eventgrid", "plugin"}

// Run keeps a listener per enabled trigger until ctx ends, restarting
// failed ones with a growing delay, and serves SMTP when configured.
func (m *Module) Run(ctx context.Context) {
	if m.SMTPAddr != "" {
		go m.serveSMTP(ctx)
	}
	t := time.NewTicker(m.Reconcile)
	defer t.Stop()
	for {
		m.reconcile(ctx)
		select {
		case <-ctx.Done():
			m.mu.Lock()
			for _, r := range m.running {
				r.cancel()
			}
			m.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (m *Module) reconcile(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+from+` WHERE t.enabled`)
	if err != nil {
		return
	}
	wanted := map[string]Trigger{}
	for rows.Next() {
		if t, err := scan(rows); err == nil {
			wanted[t.ID] = t
		}
	}
	rows.Close()
	_, _ = m.DB.Exec(ctx, `UPDATE event_triggers SET status='disabled' WHERE NOT enabled AND status<>'disabled'`)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.running {
		if t, ok := wanted[id]; !ok || t.Version != r.version {
			r.cancel()
			delete(m.running, id)
		}
	}
	for id, t := range wanted {
		if _, ok := m.running[id]; ok {
			continue
		}
		if slices.Contains(push, t.Kind) || (t.Kind == "email" && str(t.Config, "mode") == "smtp") {
			status, message := "listening", ""
			if t.Kind == "email" && m.SMTPAddr == "" {
				status, message = "error", "Set WMI_SMTP_ADDR for Core to receive email"
			}
			if t.Status != status || t.LastError != message {
				go m.status(ctx, id, status, message)
			}
			m.running[id] = &runner{version: t.Version, cancel: func() {}}
			continue
		}
		fn := listeners[t.Kind]
		if t.Kind == "email" {
			fn = listeners["imap"]
		}
		if fn == nil {
			continue
		}
		c, cancel := context.WithCancel(ctx)
		m.running[id] = &runner{version: t.Version, cancel: cancel}
		go m.supervise(c, t, fn)
	}
}

// supervise runs one listener, restarting it after failures.
func (m *Module) supervise(ctx context.Context, t Trigger, fn listener) {
	delay := time.Second
	for ctx.Err() == nil {
		m.status(ctx, t.ID, "listening", "")
		started := time.Now()
		err := fn(m, ctx, t)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the source closed the connection")
		}
		m.status(ctx, t.ID, "error", err.Error())
		slog.ErrorContext(ctx, "Trigger failed", "trigger", t.Name, "kind", t.Kind, "error", err)
		if time.Since(started) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, time.Minute)
	}
}

// interval is a polling source's interval.
func (m *Module) interval(t Trigger) time.Duration {
	if v := num(t.Config, "intervalSeconds", 0); v > 0 {
		return time.Duration(v) * time.Second
	}
	return m.Interval
}

// sleep waits for the next poll; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
