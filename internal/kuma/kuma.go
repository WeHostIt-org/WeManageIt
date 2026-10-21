// Package kuma reads an Uptime Kuma installation: a 1.x backup file
// (Settings → Backup → Export), a live connection to Kuma 1.x or 2.x over
// Socket.IO, or the MariaDB database of Kuma 2.x. Each source gives the
// same Inventory, which the uptime module maps to WeManageIt.
//
// Kuma's records are kept as they came (Object), because the three sources
// name the same fields differently: monitor.toJSON() uses camelCase and a
// few snake_case keys, and the database uses snake_case columns. Object
// reads keys without regard to case, underscores or hyphens.
package kuma

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Object is one Kuma record: a monitor, a notification, a tag, a proxy, a
// Docker host, a maintenance window or a status page's settings.
type Object map[string]any

func norm(k string) string {
	k = strings.ToLower(k)
	return strings.NewReplacer("_", "", "-", "").Replace(k)
}

// Get returns the first of keys that is present and not null.
func (o Object) Get(keys ...string) (any, bool) {
	if o == nil {
		return nil, false
	}
	for _, want := range keys {
		if v, ok := o[want]; ok && v != nil {
			return v, true
		}
	}
	for _, want := range keys {
		n := norm(want)
		for k, v := range o {
			if v != nil && norm(k) == n {
				return v, true
			}
		}
	}
	return nil, false
}

// Has says whether any of keys is present and not null.
func (o Object) Has(keys ...string) bool {
	_, ok := o.Get(keys...)
	return ok
}

// Str returns a value as text: numbers without a fraction are written as
// integers, and objects and arrays as JSON.
func (o Object) Str(keys ...string) string {
	v, ok := o.Get(keys...)
	if !ok {
		return ""
	}
	return text(v)
}

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		return strconv.FormatBool(t)
	case []byte:
		return string(t)
	case time.Time:
		return t.UTC().Format("2006-01-02 15:04:05")
	case json.Number:
		return t.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Int returns a number, 0 when absent or not a number.
func (o Object) Int(keys ...string) int {
	v, ok := o.Get(keys...)
	if !ok {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case bool:
		if t {
			return 1
		}
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(text(v)), 64)
	if err != nil {
		return 0
	}
	return int(f)
}

// Float returns a number, 0 when absent.
func (o Object) Float(keys ...string) float64 {
	v, ok := o.Get(keys...)
	if !ok {
		return 0
	}
	if f, ok := v.(float64); ok {
		return f
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(text(v)), 64)
	return f
}

// Bool reads true, 1, "1" and "true" as true (Kuma's SQLite and MariaDB
// store booleans as numbers).
func (o Object) Bool(keys ...string) bool {
	v, ok := o.Get(keys...)
	if !ok {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	}
	s := strings.ToLower(strings.TrimSpace(text(v)))
	return s == "1" || s == "true" || s == "yes" || s == "on"
}

// BoolOr is Bool with a default for absent keys.
func (o Object) BoolOr(def bool, keys ...string) bool {
	if !o.Has(keys...) {
		return def
	}
	return o.Bool(keys...)
}

// ID is the record's id as text.
func (o Object) ID() string { return o.Str("id") }

// JSON decodes a value that Kuma stores as a JSON string (headers,
// accepted status codes, conditions, notification config) or already
// decoded.
func (o Object) JSON(out any, keys ...string) bool {
	v, ok := o.Get(keys...)
	if !ok {
		return false
	}
	var raw []byte
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) == "" {
			return false
		}
		raw = []byte(t)
	case []byte:
		raw = t
	default:
		raw, _ = json.Marshal(t)
	}
	return json.Unmarshal(raw, out) == nil
}

// List returns a value that is a list of objects.
func (o Object) List(keys ...string) []Object {
	var out []Object
	if !o.JSON(&out, keys...) {
		return nil
	}
	return out
}

// StatusPage is a Kuma status page with its groups, pinned incident and
// domains.
type StatusPage struct {
	// Config is the page's settings: slug, title, description, icon,
	// theme, published, showTags, customCSS, footerText, showPoweredBy,
	// googleAnalyticsId, showCertificateExpiry, autoRefreshInterval.
	Config   Object   `json:"config"`
	Groups   []Group  `json:"groups"`
	Incident Object   `json:"incident,omitempty"`
	Domains  []string `json:"domains"`
}

// Group is a titled list of monitors on a status page.
type Group struct {
	Name     string         `json:"name"`
	Monitors []GroupMonitor `json:"monitors"`
}

// GroupMonitor is a monitor shown on a status page, by its Kuma ID.
type GroupMonitor struct {
	ID      string `json:"id"`
	SendURL bool   `json:"sendUrl"`
}

// Beat is one check result from Kuma's history.
type Beat struct {
	Status    int       `json:"status"`
	Time      time.Time `json:"time"`
	Msg       string    `json:"msg,omitempty"`
	Ping      *int      `json:"ping,omitempty"`
	Important bool      `json:"important,omitempty"`
}

// Inventory is everything read from one Kuma.
type Inventory struct {
	// Source is backup, live or mariadb.
	Source  string `json:"source"`
	Address string `json:"address"`
	// Version is Kuma's version, when it said.
	Version       string   `json:"version"`
	Monitors      []Object `json:"monitors"`
	Notifications []Object `json:"notifications"`
	Tags          []Object `json:"tags"`
	Proxies       []Object `json:"proxies"`
	DockerHosts   []Object `json:"dockerHosts"`
	// RemoteBrowsers carry the addresses monitors refer to by ID.
	RemoteBrowsers []Object `json:"remoteBrowsers"`
	// Maintenance windows carry monitors and statusPages: lists of Kuma IDs.
	Maintenance []Object     `json:"maintenance"`
	StatusPages []StatusPage `json:"statusPages"`
	// APIKeys counts Kuma's API keys; they are not imported.
	APIKeys int `json:"apiKeys"`
	// Beats is history by Kuma monitor ID, when it was asked for.
	Beats       map[string][]Beat `json:"beats,omitempty"`
	HistoryDays int               `json:"historyDays"`
	// Notes say what could not be read.
	Notes []string `json:"notes"`
}

// notification flattens a notification bean: its config (a JSON string)
// with the bean's id, name, active and is_default on top.
func notification(bean Object) Object {
	out := Object{}
	var cfg map[string]any
	if bean.JSON(&cfg, "config") {
		for k, v := range cfg {
			out[k] = v
		}
	}
	for k, v := range bean {
		if norm(k) != "config" {
			out[k] = v
		}
	}
	if !out.Has("type") {
		out["type"] = ""
	}
	return out
}

// tagsFromMonitors collects the tags monitors carry (backups have no tag
// list of their own).
func tagsFromMonitors(monitors []Object, known []Object) []Object {
	seen := map[string]bool{}
	out := []Object{}
	for _, t := range known {
		out = append(out, t)
		seen[strings.ToLower(t.Str("name"))] = true
	}
	for _, m := range monitors {
		for _, t := range m.List("tags") {
			name := t.Str("name")
			if name == "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			out = append(out, Object{"id": t.Str("tag_id", "tagId"), "name": name, "color": t.Str("color")})
		}
	}
	return out
}

// objects reads a list, or an object keyed by ID (monitorList and
// maintenanceList are sent that way), in ID order.
func objects(v any) []Object {
	switch t := v.(type) {
	case []any:
		out := make([]Object, 0, len(t))
		for _, x := range t {
			if m, ok := x.(map[string]any); ok {
				out = append(out, Object(m))
			}
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, errA := strconv.Atoi(keys[i])
			b, errB := strconv.Atoi(keys[j])
			if errA == nil && errB == nil {
				return a < b
			}
			return keys[i] < keys[j]
		})
		out := make([]Object, 0, len(t))
		for _, k := range keys {
			if m, ok := t[k].(map[string]any); ok {
				o := Object(m)
				if !o.Has("id") {
					o["id"] = k
				}
				out = append(out, o)
			}
		}
		return out
	}
	return nil
}

// ParseTime reads Kuma's times: "2006-01-02 15:04:05" in UTC (its
// database format), RFC 3339, or a time value from the database.
func ParseTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t.UTC(), true
	case nil:
		return time.Time{}, false
	}
	s := strings.TrimSpace(text(v))
	for _, layout := range []string{"2006-01-02 15:04:05.000", "2006-01-02 15:04:05", time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// MaxBeats bounds the history one read keeps over every monitor, and
// MaxMonitorBeats one monitor's; the newest beats are kept. The history is
// held in memory and sealed with the import.
const (
	MaxBeats        = 500_000
	MaxMonitorBeats = 100_000
)

// newestBeats sorts beats by time and keeps the newest n; it reports
// whether any were dropped.
func newestBeats(beats []Beat, n int) ([]Beat, bool) {
	sort.SliceStable(beats, func(i, j int) bool { return beats[i].Time.Before(beats[j].Time) })
	if len(beats) <= n {
		return beats, false
	}
	return slices.Clone(beats[len(beats)-n:]), true
}

func beatFrom(o Object) (Beat, bool) {
	at, ok := ParseTime(mustGet(o, "time"))
	if !ok {
		return Beat{}, false
	}
	b := Beat{Status: o.Int("status"), Time: at, Msg: o.Str("msg"), Important: o.Bool("important")}
	if o.Has("ping") {
		p := o.Int("ping")
		b.Ping = &p
	}
	if len(b.Msg) > 500 {
		b.Msg = b.Msg[:500]
	}
	return b, true
}

func mustGet(o Object, keys ...string) any {
	v, _ := o.Get(keys...)
	return v
}

// Summary describes an inventory in one line.
func (inv Inventory) Summary() string {
	return fmt.Sprintf("%d monitors, %d notifications, %d status pages", len(inv.Monitors), len(inv.Notifications), len(inv.StatusPages))
}
