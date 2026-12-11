// Package zabbix is the Zabbix data source: host group, host, tag and item
// selectors (exact names or /regular expressions/) resolved through the
// JSON-RPC API, numeric history or trends depending on the range, and
// problems as a table. It authenticates with an API token in the
// Authorization header (Zabbix 7.0 or later); the token never travels in a
// request body.
package zabbix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:   "zabbix",
		Name: "Zabbix",
		Description: "Chart numeric items from a Zabbix server (7.0 or later) by choosing host groups, hosts, tags and items, by name or by regular expression. " +
			"Long ranges read trends instead of raw history. Problems can be listed as a table or shown as annotations.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "zabbix",
		SecretFields:  []string{"apiToken"},
		SettingFields: []sources.SettingField{
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		},
		URLRequired:       true,
		PluginCredentials: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// Limits.
const (
	MaxItems      = 500
	problemsLimit = 1000
	trendsAfter   = 7 * 24 * time.Hour
	endpoint      = "api_jsonrpc.php"
)

// Source is a Zabbix data source.
type Source struct {
	cfg  sources.Config
	c    *sourceutil.Client // sends the API token
	anon *sourceutil.Client // sends no credentials (apiinfo.version)
	id   atomic.Int64
}

// New builds a source. A URL that already names api_jsonrpc.php is used as
// is; otherwise the endpoint is added to it.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	base := cfg
	if u, err := url.Parse(strings.TrimSpace(cfg.URL)); err == nil {
		p := strings.TrimSuffix(u.Path, "/")
		if strings.HasSuffix(p, "/"+endpoint) || p == endpoint {
			u.Path = strings.TrimSuffix(p, endpoint)
			u.RawPath = ""
			base.URL = u.String()
		}
	}
	token := cfg.Secrets["apiToken"]
	c := sourceutil.NewClient(base, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	c.Auth = func(req *http.Request) {
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	anon := sourceutil.NewClient(base, deps)
	anon.Timeout = c.Timeout
	anon.Auth = func(req *http.Request) { req.Header.Del("Authorization") }
	return &Source{cfg: cfg, c: c, anon: anon}, nil
}

// rpcError is a JSON-RPC error.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *rpcError) Error() string {
	if e.Data == "" {
		return e.Message
	}
	return e.Message + ": " + e.Data
}

// call sends one JSON-RPC request and decodes its result into out.
func (s *Source) call(ctx context.Context, method string, params any, out any) error {
	c := s.c
	if method == "apiinfo.version" {
		c = s.anon
	} else if s.cfg.Secrets["apiToken"] == "" {
		return errors.New("an API token is required: create one in Zabbix under Users, API tokens")
	}
	body := map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": s.id.Add(1)}
	enc, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := c.NewRequest(ctx, http.MethodPost, endpoint, nil, strings.NewReader(string(enc)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json-rpc")
	b, err := c.Do(ctx, req)
	var res struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	jerr := json.Unmarshal(b, &res)
	if jerr == nil && res.Error != nil {
		return errors.New(c.Redact(res.Error.Error()))
	}
	if err != nil {
		return err
	}
	if jerr != nil || res.Result == nil {
		return errors.New("the server did not answer like the Zabbix API")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(res.Result, out); err != nil {
		return fmt.Errorf("the Zabbix answer to %s could not be read", method)
	}
	return nil
}

// Matcher matches names: empty matches everything, /re/ (flags i, s, m)
// is a regular expression, anything else an exact name.
type Matcher struct {
	all   bool
	exact string
	re    *regexp.Regexp
}

var regexForm = regexp.MustCompile(`^/(.*)/([ism]*)$`)

// NewMatcher parses a selector.
func NewMatcher(sel string) (Matcher, error) {
	sel = strings.TrimSpace(sel)
	if sel == "" || sel == "*" {
		return Matcher{all: true}, nil
	}
	if m := regexForm.FindStringSubmatch(sel); m != nil {
		expr := m[1]
		if m[2] != "" {
			expr = "(?" + m[2] + ")" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return Matcher{}, fmt.Errorf("the regular expression %s is not valid: %v", sel, err)
		}
		return Matcher{re: re}, nil
	}
	return Matcher{exact: sel}, nil
}

// Match reports whether any of the names matches.
func (m Matcher) Match(names ...string) bool {
	if m.all {
		return true
	}
	for _, n := range names {
		if m.re != nil && m.re.MatchString(n) || m.re == nil && n == m.exact {
			return true
		}
	}
	return false
}

// All reports whether the matcher matches everything.
func (m Matcher) All() bool { return m.all }

// Target is a Zabbix panel target. Each selector is a string or an object
// with a filter member (Grafana's Zabbix plugin form).
type Target struct {
	Group       selector `json:"group"`
	Host        selector `json:"host"`
	ItemTag     selector `json:"itemTag"`
	Application selector `json:"application"`
	Item        selector `json:"item"`
	Mode        any      `json:"mode"`
	QueryType   any      `json:"queryType"`
	UseTrends   string   `json:"useTrends"`
	Options     struct {
		UseTrends string `json:"useTrends"`
	} `json:"options"`
	// TextFilter keeps text values matching a regular expression (text
	// mode); with UseCaptureGroups the first group replaces the value.
	TextFilter       string `json:"textFilter"`
	UseCaptureGroups bool   `json:"useCaptureGroups"`
}

type selector string

func (s *selector) UnmarshalJSON(b []byte) error {
	var str string
	if json.Unmarshal(b, &str) == nil {
		*s = selector(str)
		return nil
	}
	var obj struct {
		Filter string `json:"filter"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return errors.New("a selector must be a string")
	}
	*s = selector(obj.Filter)
	return nil
}

// mode returns metrics or problems.
func (t Target) mode() (string, error) {
	for _, v := range []any{t.Mode, t.QueryType} {
		switch m := v.(type) {
		case string:
			switch strings.ToLower(m) {
			case "", "metrics", "0":
				continue
			case "problems", "5":
				return "problems", nil
			case "text", "2":
				return "text", nil
			default:
				return "", fmt.Errorf("the mode %q is not supported", m)
			}
		case float64:
			switch m {
			case 0:
				continue
			case 5:
				return "problems", nil
			case 2:
				return "text", nil
			default:
				return "", fmt.Errorf("the mode %v is not supported", m)
			}
		}
	}
	return "metrics", nil
}

// trends decides between history and trends for the range.
func (t Target) trends(from, to time.Time) (bool, error) {
	u := t.UseTrends
	if u == "" {
		u = t.Options.UseTrends
	}
	switch strings.ToLower(u) {
	case "", "auto", "default":
		return to.Sub(from) > trendsAfter, nil
	case "always", "true":
		return true, nil
	case "never", "false":
		return false, nil
	}
	return false, fmt.Errorf("useTrends must be auto, always or never, not %q", u)
}

type group struct {
	GroupID string `json:"groupid"`
	Name    string `json:"name"`
}

type host struct {
	HostID string `json:"hostid"`
	Host   string `json:"host"`
	Name   string `json:"name"`
}

func (h host) display() string {
	if h.Name != "" {
		return h.Name
	}
	return h.Host
}

type tag struct {
	Tag   string `json:"tag"`
	Value string `json:"value"`
}

type item struct {
	ItemID    string `json:"itemid"`
	Name      string `json:"name"`
	Key       string `json:"key_"`
	ValueType string `json:"value_type"`
	Units     string `json:"units"`
	HostID    string `json:"hostid"`
	Tags      []tag  `json:"tags"`
}

// selection is what a target's selectors resolve to.
type selection struct {
	groupIDs []string
	hosts    map[string]host
	// none is set when a selector matched nothing.
	none bool
}

// groups returns the host groups the selector matches; nil when it
// matches every group (no restriction).
func (s *Source) groups(ctx context.Context, sel string) ([]group, bool, error) {
	m, err := NewMatcher(sel)
	if err != nil {
		return nil, false, err
	}
	if m.All() {
		return nil, true, nil
	}
	var gs []group
	if err := s.call(ctx, "hostgroup.get", map[string]any{"output": []string{"groupid", "name"}}, &gs); err != nil {
		return nil, false, err
	}
	out := gs[:0]
	for _, g := range gs {
		if m.Match(g.Name) {
			out = append(out, g)
		}
	}
	return out, false, nil
}

// resolve finds the host groups and hosts a target names.
func (s *Source) resolve(ctx context.Context, groupSel, hostSel string) (selection, error) {
	var sel selection
	gs, all, err := s.groups(ctx, groupSel)
	if err != nil {
		return sel, err
	}
	if !all {
		if len(gs) == 0 {
			sel.none = true
			return sel, nil
		}
		for _, g := range gs {
			sel.groupIDs = append(sel.groupIDs, g.GroupID)
		}
	}
	hm, err := NewMatcher(hostSel)
	if err != nil {
		return sel, err
	}
	params := map[string]any{"output": []string{"hostid", "host", "name"}}
	if len(sel.groupIDs) > 0 {
		params["groupids"] = sel.groupIDs
	}
	var hs []host
	if err := s.call(ctx, "host.get", params, &hs); err != nil {
		return sel, err
	}
	sel.hosts = map[string]host{}
	for _, h := range hs {
		if hm.Match(h.Name, h.Host) {
			sel.hosts[h.HostID] = h
		}
	}
	if len(sel.hosts) == 0 {
		sel.none = true
	}
	return sel, nil
}

func (sel selection) hostIDs() []string {
	ids := make([]string, 0, len(sel.hosts))
	for id := range sel.hosts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// tagMatcher matches item tags: "name: value", "name", or a /regex/
// against "name: value".
type tagMatcher struct {
	all   bool
	name  string
	value *Matcher
	re    *Matcher
}

func newTagMatcher(sel, fixedName string) (tagMatcher, error) {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return tagMatcher{all: true}, nil
	}
	if fixedName != "" {
		m, err := NewMatcher(sel)
		if err != nil {
			return tagMatcher{}, err
		}
		return tagMatcher{name: fixedName, value: &m}, nil
	}
	if regexForm.MatchString(sel) {
		m, err := NewMatcher(sel)
		if err != nil {
			return tagMatcher{}, err
		}
		return tagMatcher{re: &m}, nil
	}
	name, value, ok := strings.Cut(sel, ":")
	tm := tagMatcher{name: strings.TrimSpace(name)}
	if ok {
		m, err := NewMatcher(strings.TrimSpace(value))
		if err != nil {
			return tagMatcher{}, err
		}
		tm.value = &m
	}
	return tm, nil
}

func (tm tagMatcher) match(tags []tag) bool {
	if tm.all {
		return true
	}
	for _, t := range tags {
		switch {
		case tm.re != nil:
			if tm.re.Match(t.Tag+": "+t.Value, t.Tag) {
				return true
			}
		case t.Tag == tm.name && (tm.value == nil || tm.value.Match(t.Value)):
			return true
		}
	}
	return false
}

// items finds the numeric items a target names.
func (s *Source) items(ctx context.Context, t Target, numericOnly bool) (selection, []item, error) {
	sel, err := s.resolve(ctx, string(t.Group), string(t.Host))
	if err != nil || sel.none {
		return sel, nil, err
	}
	im, err := NewMatcher(string(t.Item))
	if err != nil {
		return sel, nil, err
	}
	tagM, err := newTagMatcher(string(t.ItemTag), "")
	if err != nil {
		return sel, nil, err
	}
	appM, err := newTagMatcher(string(t.Application), "Application")
	if err != nil {
		return sel, nil, err
	}
	params := map[string]any{
		"output":     []string{"itemid", "name", "key_", "value_type", "units", "hostid"},
		"hostids":    sel.hostIDs(),
		"selectTags": "extend",
		"monitored":  true,
	}
	if numericOnly {
		params["filter"] = map[string]any{"value_type": []int{0, 3}}
	}
	var all []item
	if err := s.call(ctx, "item.get", params, &all); err != nil {
		return sel, nil, err
	}
	var out []item
	for _, it := range all {
		if numericOnly && it.ValueType != "0" && it.ValueType != "3" {
			continue
		}
		if _, ok := sel.hosts[it.HostID]; !ok {
			continue
		}
		if !im.Match(it.Name, it.Key) || !tagM.match(it.Tags) || !appM.match(it.Tags) {
			continue
		}
		out = append(out, it)
	}
	return sel, out, nil
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.c.Scrub(err)
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) ([]model.Frame, error) {
	refID := sourceutil.RefID(q)
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	mode, err := t.mode()
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", refID, err)
	}
	var fs []model.Frame
	switch mode {
	case "problems":
		fs, err = s.problems(ctx, req, refID, t)
	case "text":
		fs, err = s.text(ctx, req, refID, t)
	default:
		fs, err = s.metrics(ctx, req, refID, t)
	}
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", refID, err)
	}
	return fs, nil
}

type point struct {
	itemID string
	t      int64
	v      any
}

func (s *Source) metrics(ctx context.Context, req sources.Request, refID string, t Target) ([]model.Frame, error) {
	useTrends, err := t.trends(req.From, req.To)
	if err != nil {
		return nil, err
	}
	sel, items, err := s.items(ctx, t, true)
	if err != nil {
		return nil, err
	}
	empty := []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}}}
	if sel.none || len(items) == 0 {
		return empty, nil
	}
	if len(items) > MaxItems {
		return nil, fmt.Errorf("the selectors match %d items, more than %d: narrow the host group, host, tag or item", len(items), MaxItems)
	}
	from, till := req.From.Unix(), req.To.Unix()
	var points []point
	if useTrends {
		ids := make([]string, len(items))
		for i, it := range items {
			ids[i] = it.ItemID
		}
		var rows []struct {
			ItemID   string `json:"itemid"`
			Clock    string `json:"clock"`
			ValueAvg string `json:"value_avg"`
		}
		if err := s.call(ctx, "trend.get", map[string]any{"output": []string{"itemid", "clock", "value_avg"}, "itemids": ids, "time_from": from, "time_till": till}, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			sec, _ := strconv.ParseInt(r.Clock, 10, 64)
			points = append(points, point{r.ItemID, sec * 1000, numCell(r.ValueAvg)})
		}
	} else {
		byType := map[string][]string{}
		for _, it := range items {
			byType[it.ValueType] = append(byType[it.ValueType], it.ItemID)
		}
		types := make([]string, 0, len(byType))
		for vt := range byType {
			types = append(types, vt)
		}
		sort.Strings(types)
		for _, vt := range types {
			n, _ := strconv.Atoi(vt)
			var rows []struct {
				ItemID string `json:"itemid"`
				Clock  string `json:"clock"`
				NS     string `json:"ns"`
				Value  string `json:"value"`
			}
			params := map[string]any{"output": "extend", "history": n, "itemids": byType[vt], "time_from": from, "time_till": till,
				"sortfield": "clock", "sortorder": "ASC"}
			if err := s.call(ctx, "history.get", params, &rows); err != nil {
				return nil, err
			}
			for _, r := range rows {
				sec, _ := strconv.ParseInt(r.Clock, 10, 64)
				ns, _ := strconv.ParseInt(r.NS, 10, 64)
				points = append(points, point{r.ItemID, sec*1000 + ns/int64(time.Millisecond), numCell(r.Value)})
			}
		}
	}
	byItem := map[string][]point{}
	for _, p := range points {
		byItem[p.itemID] = append(byItem[p.itemID], p)
	}
	sort.SliceStable(items, func(i, j int) bool {
		hi, hj := sel.hosts[items[i].HostID].display(), sel.hosts[items[j].HostID].display()
		if hi != hj {
			return hi < hj
		}
		return items[i].Name < items[j].Name
	})
	method := "history"
	if useTrends {
		method = "trends"
	}
	frames := make([]model.Frame, 0, len(items))
	for _, it := range items {
		ps := byItem[it.ItemID]
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].t < ps[j].t })
		ts, vs := make([]any, len(ps)), make([]any, len(ps))
		for i, p := range ps {
			ts[i], vs[i] = p.t, p.v
		}
		h := sel.hosts[it.HostID]
		cfg := map[string]any{"displayNameFromDS": h.display() + ": " + it.Name}
		if u := unit(it.Units); u != "" {
			cfg["unit"] = u
		}
		frames = append(frames, model.Frame{Name: it.Name, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: method}, Fields: []model.Field{
			{Name: "Time", Type: model.FieldTime, Values: ts},
			{Name: "Value", Type: model.FieldNumber, Labels: map[string]string{"host": h.display(), "item": it.Name, "item_key": it.Key}, Config: cfg, Values: vs},
		}})
	}
	return frames, nil
}

// textLimit is the most text values one query reads.
const textLimit = 5000

// text lists the values of character, log and text items (Zabbix value
// types 1, 2 and 4) in the range, newest first: log lines and string
// states such as a service's status.
func (s *Source) text(ctx context.Context, req sources.Request, refID string, t Target) ([]model.Frame, error) {
	cols := []string{"Time", "Host", "Item", "Value"}
	types := []model.FieldType{model.FieldTime, model.FieldString, model.FieldString, model.FieldString}
	var filter *regexp.Regexp
	if f := strings.TrimSpace(t.TextFilter); f != "" {
		re, err := regexp.Compile(f)
		if err != nil {
			return nil, fmt.Errorf("the text filter is not a valid regular expression: %v", err)
		}
		filter = re
	}
	sel, all, err := s.items(ctx, t, false)
	if err != nil {
		return nil, err
	}
	var items []item
	for _, it := range all {
		if it.ValueType == "1" || it.ValueType == "2" || it.ValueType == "4" {
			items = append(items, it)
		}
	}
	empty := model.TableFrame(refID, cols, types, nil)
	if sel.none || len(items) == 0 {
		return []model.Frame{empty}, nil
	}
	if len(items) > MaxItems {
		return nil, fmt.Errorf("the selectors match %d items, more than %d: narrow the host group, host, tag or item", len(items), MaxItems)
	}
	byID := map[string]item{}
	byType := map[string][]string{}
	for _, it := range items {
		byID[it.ItemID] = it
		byType[it.ValueType] = append(byType[it.ValueType], it.ItemID)
	}
	vts := make([]string, 0, len(byType))
	for vt := range byType {
		vts = append(vts, vt)
	}
	sort.Strings(vts)
	var rows [][]any
	truncated := false
	for _, vt := range vts {
		n, _ := strconv.Atoi(vt)
		var hist []struct {
			ItemID string `json:"itemid"`
			Clock  string `json:"clock"`
			NS     string `json:"ns"`
			Value  string `json:"value"`
		}
		params := map[string]any{"output": "extend", "history": n, "itemids": byType[vt], "time_from": req.From.Unix(), "time_till": req.To.Unix(),
			"sortfield": "clock", "sortorder": "DESC", "limit": textLimit + 1}
		if err := s.call(ctx, "history.get", params, &hist); err != nil {
			return nil, err
		}
		if len(hist) > textLimit {
			hist, truncated = hist[:textLimit], true
		}
		for _, h := range hist {
			v := h.Value
			if filter != nil {
				m := filter.FindStringSubmatch(v)
				if m == nil {
					continue
				}
				if t.UseCaptureGroups && len(m) > 1 {
					v = m[1]
				}
			}
			sec, _ := strconv.ParseInt(h.Clock, 10, 64)
			ns, _ := strconv.ParseInt(h.NS, 10, 64)
			it := byID[h.ItemID]
			rows = append(rows, []any{sec*1000 + ns/int64(time.Millisecond), sel.hosts[it.HostID].display(), it.Name, v})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i][0].(int64) > rows[j][0].(int64) })
	if len(rows) > textLimit {
		rows, truncated = rows[:textLimit], true
	}
	f := model.TableFrame(refID, cols, types, rows)
	f.Meta.ExecutedQuery = "history (text)"
	if truncated {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "warning", Text: fmt.Sprintf("Only the newest %d values are shown. Narrow the items or the time range.", textLimit)})
	}
	return []model.Frame{f}, nil
}

func numCell(s string) any {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return model.Num(f)
}

// unit maps Zabbix units to panel units where the meaning is plain.
func unit(u string) string {
	switch u {
	case "":
		return ""
	case "%":
		return "percent"
	case "B":
		return "bytes"
	case "Bps":
		return "Bps"
	case "bps":
		return "bps"
	case "s":
		return "s"
	case "ms":
		return "ms"
	case "uptime":
		return "dtdurations"
	case "unixtime":
		return "dateTimeAsIso"
	}
	return "suffix:" + u
}

var severities = []string{"Not classified", "Information", "Warning", "Average", "High", "Disaster"}

func severity(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n >= len(severities) {
		return s
	}
	return severities[n]
}

func (s *Source) problems(ctx context.Context, req sources.Request, refID string, t Target) ([]model.Frame, error) {
	cols := []string{"Time", "Host", "Problem", "Severity", "Status", "Acknowledged", "Tags", "EventID"}
	types := []model.FieldType{model.FieldTime, model.FieldString, model.FieldString, model.FieldString, model.FieldString, model.FieldBoolean, model.FieldString, model.FieldString}
	empty := []model.Frame{model.TableFrame(refID, cols, types, nil)}
	params := map[string]any{
		"output": "extend", "selectTags": "extend", "recent": true,
		"sortfield": []string{"eventid"}, "sortorder": "DESC", "limit": problemsLimit,
	}
	if !req.From.IsZero() {
		params["time_from"] = req.From.Unix()
	}
	if !req.To.IsZero() {
		params["time_till"] = req.To.Unix()
	}
	hostM, err := NewMatcher(string(t.Host))
	if err != nil {
		return nil, err
	}
	if !hostM.All() {
		sel, err := s.resolve(ctx, string(t.Group), string(t.Host))
		if err != nil {
			return nil, err
		}
		if sel.none {
			return empty, nil
		}
		params["hostids"] = sel.hostIDs()
	} else {
		gs, all, err := s.groups(ctx, string(t.Group))
		if err != nil {
			return nil, err
		}
		if !all {
			if len(gs) == 0 {
				return empty, nil
			}
			ids := make([]string, len(gs))
			for i, g := range gs {
				ids[i] = g.GroupID
			}
			params["groupids"] = ids
		}
	}
	var ps []struct {
		EventID      string `json:"eventid"`
		ObjectID     string `json:"objectid"`
		Clock        string `json:"clock"`
		NS           string `json:"ns"`
		REventID     string `json:"r_eventid"`
		Name         string `json:"name"`
		Acknowledged string `json:"acknowledged"`
		Severity     string `json:"severity"`
		Tags         []tag  `json:"tags"`
	}
	if err := s.call(ctx, "problem.get", params, &ps); err != nil {
		return nil, err
	}
	if len(ps) == 0 {
		return empty, nil
	}
	seen := map[string]bool{}
	var triggerIDs []string
	for _, p := range ps {
		if !seen[p.ObjectID] {
			seen[p.ObjectID] = true
			triggerIDs = append(triggerIDs, p.ObjectID)
		}
	}
	var triggers []struct {
		TriggerID string `json:"triggerid"`
		Hosts     []host `json:"hosts"`
	}
	if err := s.call(ctx, "trigger.get", map[string]any{"triggerids": triggerIDs, "output": []string{"triggerid", "description"},
		"selectHosts": []string{"hostid", "host", "name"}}, &triggers); err != nil {
		return nil, err
	}
	hostsOf := map[string]string{}
	for _, tr := range triggers {
		names := make([]string, 0, len(tr.Hosts))
		for _, h := range tr.Hosts {
			names = append(names, h.display())
		}
		hostsOf[tr.TriggerID] = strings.Join(names, ", ")
	}
	rows := make([][]any, 0, len(ps))
	for _, p := range ps {
		sec, _ := strconv.ParseInt(p.Clock, 10, 64)
		ns, _ := strconv.ParseInt(p.NS, 10, 64)
		status := "problem"
		if p.REventID != "" && p.REventID != "0" {
			status = "resolved"
		}
		tags := make([]string, len(p.Tags))
		for i, tg := range p.Tags {
			tags[i] = tg.Tag + ":" + tg.Value
		}
		rows = append(rows, []any{sec*1000 + ns/int64(time.Millisecond), hostsOf[p.ObjectID], p.Name, severity(p.Severity), status,
			p.Acknowledged == "1", strings.Join(tags, ", "), p.EventID})
	}
	return []model.Frame{model.TableFrame(refID, cols, types, rows)}, nil
}

// Metadata answers the query editor and variables: groups, hosts
// (Params["group"]), items and itemTags (Params["group"], Params["host"]).
// Each returns names, sorted and filtered by Search.
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	return out, s.c.Scrub(err)
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	set := map[string]bool{}
	switch req.What {
	case "groups":
		var gs []group
		if err := s.call(ctx, "hostgroup.get", map[string]any{"output": []string{"groupid", "name"}}, &gs); err != nil {
			return nil, err
		}
		for _, g := range gs {
			set[g.Name] = true
		}
	case "hosts":
		sel, err := s.resolve(ctx, req.Params["group"], "")
		if err != nil {
			return nil, err
		}
		for _, h := range sel.hosts {
			set[h.display()] = true
		}
	case "items", "itemTags":
		t := Target{Group: selector(req.Params["group"]), Host: selector(req.Params["host"])}
		_, items, err := s.items(ctx, t, req.What == "items")
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if req.What == "items" {
				set[it.Name] = true
				continue
			}
			for _, tg := range it.Tags {
				if tg.Value == "" {
					set[tg.Tag] = true
				} else {
					set[tg.Tag+": "+tg.Value] = true
				}
			}
		}
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	out := make([]string, 0, len(set))
	q := strings.ToLower(req.Search)
	for v := range set {
		if q == "" || strings.Contains(strings.ToLower(v), q) {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Health checks the API version (7.0 or later, for token authentication
// in a header) without credentials, then makes a cheap authenticated call.
func (s *Source) Health(ctx context.Context) error {
	return s.c.Scrub(s.health(ctx))
}

func (s *Source) health(ctx context.Context) error {
	var version string
	if err := s.call(ctx, "apiinfo.version", map[string]any{}, &version); err != nil {
		return err
	}
	if major(version) < 7 {
		return fmt.Errorf("this data source requires Zabbix 7.0 or later; the server runs %s", version)
	}
	var gs []group
	if err := s.call(ctx, "hostgroup.get", map[string]any{"output": []string{"groupid"}, "limit": 1}, &gs); err != nil {
		return err
	}
	return nil
}

// major reads the major number of a version such as 7.0.5.
func major(v string) int {
	n, _ := strconv.Atoi(strings.SplitN(strings.TrimSpace(v), ".", 2)[0])
	return n
}
