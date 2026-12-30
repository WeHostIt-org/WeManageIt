package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
)

// Rule decides what a signal does: open or join an incident, suppress
// it (recorded, nobody paged) or ignore it.
type Rule struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Position           int        `json:"position"`
	Enabled            bool       `json:"enabled"`
	Source             string     `json:"source"`
	Conditions         Conditions `json:"conditions"`
	Action             string     `json:"action"`
	Severity           int        `json:"severity,omitempty"`
	AssetID            string     `json:"assetId,omitempty"`
	EscalationPolicyID string     `json:"escalationPolicyId,omitempty"`
	GroupKey           string     `json:"groupKey"`
	GroupMinutes       *int       `json:"groupMinutes"`
	Title              string     `json:"title"`
	AutoResolve        bool       `json:"autoResolve"`
	Stop               bool       `json:"stop"`
	Builtin            string     `json:"builtin,omitempty"`
	Version            int        `json:"version"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// Conditions are a closed vocabulary, with no expression language, so a
// rule cannot read data its author could not. Empty fields match anything.
type Conditions struct {
	Types         []string          `json:"types,omitempty"`
	MinLevel      string            `json:"minLevel,omitempty"`
	Environments  []string          `json:"environments,omitempty"`
	Stacks        []string          `json:"stacks,omitempty"`
	Monitors      []string          `json:"monitors,omitempty"`
	MonitorTags   []string          `json:"monitorTags,omitempty"`
	Assets        []string          `json:"assets,omitempty"`
	Projects      []string          `json:"projects,omitempty"`
	Stages        []string          `json:"stages,omitempty"`
	Owners        []string          `json:"owners,omitempty"`
	LabelMatchers []LabelMatcher    `json:"labelMatchers,omitempty"`
	Workspace     string            `json:"workspace,omitempty"`
	Items         []string          `json:"items,omitempty"`
	Folders       []string          `json:"folders,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	MinCvss       float64           `json:"minCvss,omitempty"`
	Kev           *bool             `json:"kev,omitempty"`
	FixAvailable  *bool             `json:"fixAvailable,omitempty"`
	Integrations  []string          `json:"integrations,omitempty"`
	MinSeverity   int               `json:"minSeverity,omitempty"`
	SourceMatches []string          `json:"sourceMatches,omitempty"`
	DetailEquals  map[string]string `json:"detailEquals,omitempty"`
}

// LabelMatcher is a Prometheus-style label condition over alert details
// (observability labels) or event custom details.
type LabelMatcher struct {
	Label string `json:"label"`
	Op    string `json:"op"`
	Value string `json:"value"`
	re    *regexp.Regexp
}

// Signal is what rules look at, whatever its source.
type Signal struct {
	Source        string // alert, execution, vulnerability, event, compliance
	Type, Level   string
	Key           string
	Title         string
	Message       string
	EnvironmentID string
	Environment   string
	Resources     []Resource
	MonitorTags   []string
	Details       map[string]string
	// Severity is set by sources with their own scale (events, compliance).
	Severity int
	// Execution failures.
	Workspace, Item, Folder string
	ItemTags                []string
	// Vulnerability findings.
	Cvss     float64
	Kev, Fix bool
	// Inbound events.
	Integration, SourceName string
	Assets                  map[string]Asset
	AlertID                 int64
	JobID, FindingID        string
	EventID                 int64
}

var levelRank = map[string]int{"info": 1, "warning": 2, "critical": 3}

func (c *Conditions) compile() error {
	for i := range c.LabelMatchers {
		lm := &c.LabelMatchers[i]
		if lm.Label == "" || len(lm.Label) > 128 {
			return errors.New("label matchers need a label of up to 128 characters")
		}
		switch lm.Op {
		case "=", "!=":
		case "=~", "!~":
			if len(lm.Value) > 256 {
				return errors.New("label matcher patterns are at most 256 characters")
			}
			re, err := regexp.Compile("^(?:" + lm.Value + ")$")
			if err != nil {
				return fmt.Errorf("label matcher %s: %v", lm.Label, err)
			}
			lm.re = re
		default:
			return errors.New("label matcher op must be =, !=, =~ or !~")
		}
	}
	if c.MinLevel != "" && levelRank[c.MinLevel] == 0 {
		return errors.New("minLevel must be info, warning or critical")
	}
	if c.MinSeverity < 0 || c.MinSeverity > 4 {
		return errors.New("minSeverity must be 1–4")
	}
	return nil
}

func (lm LabelMatcher) matches(details map[string]string) bool {
	// Observe alert rules and plugins put their labels in the details as
	// label.<name>; a matcher names the label itself.
	v, ok := details[lm.Label]
	if !ok {
		v = details["label."+lm.Label]
	}
	switch lm.Op {
	case "=":
		return v == lm.Value
	case "!=":
		return v != lm.Value
	case "=~":
		return lm.re != nil && lm.re.MatchString(v)
	case "!~":
		return lm.re != nil && !lm.re.MatchString(v)
	}
	return false
}

func anyIn(want, have []string) bool {
	if len(want) == 0 {
		return true
	}
	for _, h := range have {
		if slices.ContainsFunc(want, func(w string) bool { return strings.EqualFold(w, h) }) {
			return true
		}
	}
	return false
}

// matches reports whether a rule's conditions select a signal.
func (r Rule) matches(s Signal) bool {
	if !r.Enabled || r.Source != s.Source {
		return false
	}
	c := r.Conditions
	if len(c.Types) > 0 && !slices.Contains(c.Types, s.Type) {
		return false
	}
	if c.MinLevel != "" && levelRank[s.Level] < levelRank[c.MinLevel] {
		return false
	}
	var envs, stacks, monitors, assets []string
	if s.EnvironmentID != "" {
		envs = append(envs, s.EnvironmentID)
	}
	for _, res := range s.Resources {
		switch res.Kind {
		case "server":
			envs = append(envs, res.ID)
		case "stack":
			stacks = append(stacks, res.ID)
		case "uptime-monitor":
			monitors = append(monitors, res.ID)
		}
		if res.AssetID != "" {
			assets = append(assets, res.AssetID)
		}
	}
	if !anyIn(c.Environments, envs) || !anyIn(c.Stacks, stacks) || !anyIn(c.Monitors, monitors) || !anyIn(c.MonitorTags, s.MonitorTags) || !anyIn(c.Assets, assets) {
		return false
	}
	if len(c.Projects)+len(c.Stages)+len(c.Owners) > 0 {
		var projects, stages, owners []string
		for _, a := range s.Assets {
			projects, stages, owners = append(projects, a.Project), append(stages, a.Stage), append(owners, a.OwnerGroup)
		}
		if !anyIn(c.Projects, projects) || !anyIn(c.Stages, stages) || !anyIn(c.Owners, owners) {
			return false
		}
	}
	for _, lm := range c.LabelMatchers {
		if !lm.matches(s.Details) {
			return false
		}
	}
	for k, v := range c.DetailEquals {
		if s.Details[k] != v {
			return false
		}
	}
	if c.Workspace != "" && c.Workspace != s.Workspace {
		return false
	}
	if !anyIn(c.Items, []string{s.Item}) || !anyIn(c.Folders, []string{s.Folder}) || !anyIn(c.Tags, s.ItemTags) {
		return false
	}
	if c.MinCvss > 0 && s.Cvss < c.MinCvss {
		return false
	}
	if c.Kev != nil && *c.Kev != s.Kev {
		return false
	}
	if c.FixAvailable != nil && *c.FixAvailable != s.Fix {
		return false
	}
	if !anyIn(c.Integrations, []string{s.Integration}) {
		return false
	}
	if c.MinSeverity > 0 && (s.Severity == 0 || s.Severity > c.MinSeverity) {
		return false
	}
	if len(c.SourceMatches) > 0 {
		hit := false
		for _, p := range c.SourceMatches {
			if p == s.SourceName || (strings.HasSuffix(p, "*") && strings.HasPrefix(s.SourceName, strings.TrimSuffix(p, "*"))) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// placeholder is {{.Field}} or {{.Details.key}}.
var placeholder = regexp.MustCompile(`\{\{\s*\.([A-Za-z]+)(?:\.([A-Za-z0-9_.:-]+))?\s*\}\}`)

// render fills a rule's title or group key template. Only placeholders
// are supported, never logic, so templates stay cheap and safe; the
// result is capped at 200 characters.
func render(tmpl string, s Signal) string {
	out := placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		p := placeholder.FindStringSubmatch(m)
		switch p[1] {
		case "Type":
			return s.Type
		case "Level":
			return s.Level
		case "Key":
			return s.Key
		case "Title":
			return s.Title
		case "Environment":
			return s.Environment
		case "Resource":
			for _, r := range s.Resources {
				if r.Kind != "server" {
					return r.Name
				}
			}
			if len(s.Resources) > 0 {
				return s.Resources[0].Name
			}
		case "Service":
			for _, a := range s.Assets {
				if a.Kind == "service" {
					return a.Name
				}
			}
		case "Details":
			return s.Details[p[2]]
		case "Severity":
			return strconv.Itoa(s.Severity)
		}
		return ""
	})
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

func validTemplate(t string) error {
	if len(t) > 300 {
		return errors.New("templates are at most 300 characters")
	}
	rest := placeholder.ReplaceAllString(t, "")
	if strings.Contains(rest, "{{") {
		return errors.New("templates support only {{.Type}}, {{.Level}}, {{.Key}}, {{.Title}}, {{.Environment}}, {{.Resource}}, {{.Service}}, {{.Severity}} and {{.Details.name}}")
	}
	return nil
}

const ruleColumns = `id,name,position,enabled,source,conditions,action,COALESCE(severity,0),COALESCE(asset_id::text,''),COALESCE(escalation_policy_id::text,''),
 group_key,group_minutes,title,auto_resolve,stop,builtin,version,updated_at`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var raw []byte
	err := row.Scan(&r.ID, &r.Name, &r.Position, &r.Enabled, &r.Source, &raw, &r.Action, &r.Severity, &r.AssetID, &r.EscalationPolicyID,
		&r.GroupKey, &r.GroupMinutes, &r.Title, &r.AutoResolve, &r.Stop, &r.Builtin, &r.Version, &r.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal(raw, &r.Conditions)
		_ = r.Conditions.compile()
	}
	return r, err
}

// rules loads every rule in evaluation order.
func (m *Module) rules(ctx context.Context, q rowsQuerier) ([]Rule, error) {
	rows, err := q.Query(ctx, `SELECT `+ruleColumns+` FROM incident_rules ORDER BY position,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// decide returns the rules that apply to a signal: the first match, and
// the ones before it marked not to stop.
func decide(rules []Rule, s Signal) []Rule {
	out := []Rule{}
	for _, r := range rules {
		if r.matches(s) {
			out = append(out, r)
			if r.Stop {
				break
			}
		}
	}
	return out
}

func (r *Rule) validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 120 {
		return errors.New("a rule needs a name of up to 120 characters")
	}
	if !slices.Contains([]string{"alert", "execution", "vulnerability", "event", "compliance"}, r.Source) {
		return errors.New("source must be alert, execution, vulnerability, event or compliance")
	}
	if !slices.Contains([]string{"incident", "suppress", "ignore"}, r.Action) {
		return errors.New("action must be incident, suppress or ignore")
	}
	if r.Severity != 0 && (r.Severity < 1 || r.Severity > 4) {
		return errors.New("severity must be 1–4")
	}
	if r.GroupMinutes != nil && (*r.GroupMinutes < 0 || *r.GroupMinutes > 1440) {
		return errors.New("groupMinutes must be 0–1440")
	}
	if err := validTemplate(r.Title); err != nil {
		return err
	}
	if err := validTemplate(r.GroupKey); err != nil {
		return err
	}
	r.Conditions.Types = alerts.CurrentTypes("", r.Conditions.Types)
	return r.Conditions.compile()
}
