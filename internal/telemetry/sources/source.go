// Package sources is the data source framework: each kind (Prometheus,
// Loki, SQL databases, Elasticsearch, CloudWatch, Zabbix, JSON over HTTP,
// and WeManageIt's own stores) answers queries with data frames. External
// kinds connect only through the guard (internal/telemetry/guard) and
// receive their credentials already opened, in process; credentials never
// leave this package in a response, an error or a log.
package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Config is one configured data source, with secrets opened.
type Config struct {
	UID  string
	Kind string
	Name string
	URL  string
	// Settings are the kind's non-secret options (JSON object).
	Settings map[string]any
	// Secrets are the opened credential fields (password, token, …).
	Secrets map[string]string
	// AllowPrivate lets the source reach private addresses.
	AllowPrivate bool
	// ViaAgent, when set, sends HTTP requests through that agent's server.
	ViaAgent string
}

// Setting returns a string setting.
func (c Config) Setting(name string) string {
	if v, ok := c.Settings[name].(string); ok {
		return v
	}
	return ""
}

// Bool returns a boolean setting.
func (c Config) Bool(name string) bool {
	v, _ := c.Settings[name].(bool)
	return v
}

// Number returns a numeric setting, or fallback.
func (c Config) Number(name string, fallback float64) float64 {
	if v, ok := c.Settings[name].(float64); ok {
		return v
	}
	return fallback
}

// Query is one panel target, as stored (Grafana's target shape: refId plus
// the kind's own fields such as expr, rawSql or query).
type Query struct {
	RefID         string          `json:"refId"`
	Hide          bool            `json:"hide,omitempty"`
	Raw           json.RawMessage `json:"-"`
	MaxDataPoints int             `json:"maxDataPoints,omitempty"`
	IntervalMs    int64           `json:"intervalMs,omitempty"`
}

// Field reads a string field of the raw target.
func (q Query) Field(name string) string {
	var m map[string]any
	if json.Unmarshal(q.Raw, &m) != nil {
		return ""
	}
	if v, ok := m[name].(string); ok {
		return v
	}
	return ""
}

// Decode unmarshals the raw target into v.
func (q Query) Decode(v any) error { return json.Unmarshal(q.Raw, v) }

// AdHocFilter is a dashboard ad hoc filter (key, operator, value).
type AdHocFilter struct {
	Key      string `json:"key"`
	Operator string `json:"operator"` // = != =~ !~ < >
	Value    string `json:"value"`
}

// Request is a set of queries over one time range.
type Request struct {
	Queries []Query
	From    time.Time
	To      time.Time
	// Align starts range queries over WeManageIt's own metrics at
	// AlignedStart, for panels; rules evaluate up to To itself. Prometheus
	// data sources always align.
	Align bool
	// Scope limits WeManageIt's own data; external kinds ignore it.
	Scope promql.Scope
	// LogScope limits WeManageIt's logs (it also needs the logs permission).
	LogScope promql.Scope
	// Vars are dashboard variables, for kinds that resolve macros.
	Dashboard string
	AdHoc     []AdHocFilter
	// User is who asks, for audit and in-process API reads.
	UserID string
}

// Step chooses a query step for the range and the panel's width: about
// MaxDataPoints points, never under the interval or 1 s.
func (r Request) Step(q Query) time.Duration {
	points := q.MaxDataPoints
	if points <= 0 {
		points = 300
	}
	step := r.To.Sub(r.From) / time.Duration(points)
	if min := time.Duration(q.IntervalMs) * time.Millisecond; step < min {
		step = min
	}
	if step < time.Second {
		step = time.Second
	}
	return step.Round(time.Second)
}

// AlignedStart is From moved back to a multiple of step since 1970, where
// range queries of a panel begin (as Grafana's do): each refresh then
// evaluates the same moments, so the points already drawn stay as they are.
func (r Request) AlignedStart(step time.Duration) time.Time {
	ms := max(step.Milliseconds(), 1)
	from := r.From.UnixMilli()
	return time.UnixMilli(from - (from%ms+ms)%ms)
}

// MetaRequest asks for metadata used by query editors and variables.
type MetaRequest struct {
	// What: metrics, labels, values, series, tables, columns, fields,
	// hosts, items (by kind).
	What   string            `json:"what"`
	Label  string            `json:"label,omitempty"`
	Match  string            `json:"match,omitempty"`
	Search string            `json:"q,omitempty"`
	Params map[string]string `json:"params,omitempty"`
	From   time.Time         `json:"-"`
	To     time.Time         `json:"-"`
	Scope  promql.Scope      `json:"-"`
}

// Source is a configured, ready data source.
type Source interface {
	Query(ctx context.Context, req Request) ([]model.Frame, error)
	Metadata(ctx context.Context, req MetaRequest) ([]string, error)
	Health(ctx context.Context) error
}

// Capabilities say what a kind supports.
type Capabilities struct {
	Metrics     bool `json:"metrics"`
	Logs        bool `json:"logs"`
	Traces      bool `json:"traces"`
	Tables      bool `json:"tables"`
	Annotations bool `json:"annotations"`
	Alerting    bool `json:"alerting"`
	AdHoc       bool `json:"adHoc"`
}

// Kind describes a data source kind.
type Kind struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Builtin     bool         `json:"builtin"`
	Caps        Capabilities `json:"capabilities"`
	// QueryLanguage names the editor: promql, logql, traceql, sql,
	// influxql, lucene, cloudwatch, zabbix, json, inventory.
	QueryLanguage string `json:"queryLanguage"`
	// SecretFields are credential fields; they are sealed at rest and never
	// returned.
	SecretFields []string `json:"secretFields"`
	// SettingFields document the non-secret settings.
	SettingFields []SettingField `json:"settingFields"`
	// URLRequired is false for kinds that take a host and port instead.
	URLRequired bool `json:"urlRequired"`
	// PluginCredentials lets a source of this kind use a plugin
	// connection's credential (§7.5).
	PluginCredentials bool `json:"pluginCredentials"`

	New func(cfg Config, deps Deps) (Source, error) `json:"-"`
}

// SettingField documents one setting for the form.
type SettingField struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // string, number, boolean, select
	Options []string `json:"options,omitempty"`
	Help    string   `json:"help,omitempty"`
}

// Deps are what sources need from Core.
type Deps struct {
	// HTTP returns a guarded client. Sources must not build their own.
	HTTP func(guard.Options) *http.Client
	// Agent sends an HTTP request through an agent (ViaAgent sources).
	Agent func(ctx context.Context, environmentID string, req *http.Request) (*http.Response, error)
	// Files reads one file (at most max bytes) of a File Sharing share by
	// its slug, as the account that added the data source: its grant must
	// allow downloads, and the read is recorded in the share's Activity.
	// Nil when File Sharing is not available.
	Files func(ctx context.Context, share, path string, max int64) ([]byte, error)
}

// Client returns the HTTP client a source must use for cfg.
func (d Deps) Client(cfg Config, timeout time.Duration) *http.Client {
	opts := guard.Options{AllowPrivate: cfg.AllowPrivate, Timeout: timeout}
	if d.HTTP != nil {
		return d.HTTP(opts)
	}
	return guard.Client(opts)
}

// Do sends req with cfg's client, through the agent when configured.
func (d Deps) Do(ctx context.Context, cfg Config, req *http.Request, timeout time.Duration) (*http.Response, error) {
	if cfg.ViaAgent != "" {
		if d.Agent == nil {
			return nil, errors.New("this data source is reached through an agent, which is not available")
		}
		return d.Agent(ctx, cfg.ViaAgent, req.WithContext(ctx))
	}
	return d.Client(cfg, timeout).Do(req.WithContext(ctx))
}

var (
	mu    sync.RWMutex
	kinds = map[string]Kind{}
)

// Register adds a kind; kinds register themselves in init.
func Register(k Kind) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := kinds[k.ID]; dup {
		panic("data source kind registered twice: " + k.ID)
	}
	kinds[k.ID] = k
}

// Lookup returns a kind.
func Lookup(id string) (Kind, bool) {
	mu.RLock()
	defer mu.RUnlock()
	k, ok := kinds[id]
	return k, ok
}

// Kinds lists every kind, sorted by name.
func Kinds() []Kind {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Kind, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Open builds a source from its configuration.
func Open(cfg Config, deps Deps) (Source, error) {
	k, ok := Lookup(cfg.Kind)
	if !ok {
		return nil, fmt.Errorf("unknown data source kind %q", cfg.Kind)
	}
	if k.URLRequired {
		if err := guard.ValidURL(cfg.URL); err != nil {
			return nil, err
		}
	}
	return k.New(cfg, deps)
}

// Error is a query error safe to show: credentials scrubbed.
func Error(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(guard.Scrub(err.Error()))
}

// ResponseLimit is the most a source reads from one response.
const ResponseLimit = 32 << 20
