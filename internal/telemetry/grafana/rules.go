package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// --- Prometheus rule files ---

// RuleFile is a Prometheus rule file.
type RuleFile struct {
	Groups []RuleGroup `yaml:"groups" json:"groups"`
}

// RuleGroup is one Prometheus rule group.
type RuleGroup struct {
	Name        string            `yaml:"name" json:"name"`
	Interval    string            `yaml:"interval,omitempty" json:"interval,omitempty"`
	QueryOffset string            `yaml:"query_offset,omitempty" json:"queryOffset,omitempty"`
	Limit       int               `yaml:"limit,omitempty" json:"limit,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
	Rules       []Rule            `yaml:"rules" json:"rules"`
}

// Rule is an alerting rule (Alert set) or a recording rule (Record set).
type Rule struct {
	Alert         string            `yaml:"alert,omitempty" json:"alert,omitempty"`
	Record        string            `yaml:"record,omitempty" json:"record,omitempty"`
	Expr          string            `yaml:"expr" json:"expr"`
	For           string            `yaml:"for,omitempty" json:"for,omitempty"`
	KeepFiringFor string            `yaml:"keep_firing_for,omitempty" json:"keepFiringFor,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
	Annotations   map[string]string `yaml:"annotations,omitempty" json:"annotations,omitempty"`
}

var (
	durationRE   = regexp.MustCompile(`^(\d+(ms|s|m|h|d|w|y))+$`)
	metricNameRE = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelNameRE  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

func validDuration(s string) bool { return s == "" || s == "0" || durationRE.MatchString(s) }

// ParseRuleFile parses a Prometheus rule file (YAML, or JSON, which is
// YAML) and checks it the way Prometheus does: unique non-empty group
// names, each rule exactly one of alert or record, an expression,
// Prometheus durations, valid record and label names. Expressions are not
// parsed here; the caller checks them against its query engine.
func ParseRuleFile(data []byte) ([]RuleGroup, error) {
	var f RuleFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the rule file is empty")
		}
		return nil, fmt.Errorf("rule file: %w", err)
	}
	var errs []string
	seen := map[string]bool{}
	for gi, g := range f.Groups {
		where := fmt.Sprintf("group %d", gi+1)
		if g.Name == "" {
			errs = append(errs, where+": name is required")
		} else {
			where = fmt.Sprintf("group %q", g.Name)
			if seen[g.Name] {
				errs = append(errs, where+": duplicate group name")
			}
			seen[g.Name] = true
		}
		if !validDuration(g.Interval) {
			errs = append(errs, fmt.Sprintf("%s: interval %q is not a duration", where, g.Interval))
		}
		if !validDuration(g.QueryOffset) {
			errs = append(errs, fmt.Sprintf("%s: query_offset %q is not a duration", where, g.QueryOffset))
		}
		for ri, r := range g.Rules {
			rw := fmt.Sprintf("%s rule %d", where, ri+1)
			switch {
			case r.Alert != "" && r.Record != "":
				errs = append(errs, rw+": only one of alert and record may be set")
			case r.Alert == "" && r.Record == "":
				errs = append(errs, rw+": one of alert or record is required")
			case r.Record != "":
				if !metricNameRE.MatchString(r.Record) {
					errs = append(errs, fmt.Sprintf("%s: %q is not a valid metric name", rw, r.Record))
				}
				if r.For != "" || r.KeepFiringFor != "" || len(r.Annotations) > 0 {
					errs = append(errs, rw+": recording rules can't have for, keep_firing_for or annotations")
				}
			}
			if strings.TrimSpace(r.Expr) == "" {
				errs = append(errs, rw+": expr is required")
			}
			if !validDuration(r.For) {
				errs = append(errs, fmt.Sprintf("%s: for %q is not a duration", rw, r.For))
			}
			if !validDuration(r.KeepFiringFor) {
				errs = append(errs, fmt.Sprintf("%s: keep_firing_for %q is not a duration", rw, r.KeepFiringFor))
			}
			for k := range r.Labels {
				if !labelNameRE.MatchString(k) {
					errs = append(errs, fmt.Sprintf("%s: %q is not a valid label name", rw, k))
				}
			}
		}
	}
	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	return f.Groups, nil
}

// --- Grafana alerting provisioning ---

// AlertProvisioning is a Grafana unified alerting provisioning file
// (apiVersion 1). Contact points, policies, mute timings and templates
// are passed through for the caller to map (§12.3).
type AlertProvisioning struct {
	APIVersion    int                  `yaml:"apiVersion" json:"apiVersion"`
	Groups        []GrafanaRuleGroup   `yaml:"groups,omitempty" json:"groups,omitempty"`
	DeleteRules   []DeleteRule         `yaml:"deleteRules,omitempty" json:"deleteRules,omitempty"`
	ContactPoints []ContactPoint       `yaml:"contactPoints,omitempty" json:"contactPoints,omitempty"`
	Policies      []NotificationPolicy `yaml:"policies,omitempty" json:"policies,omitempty"`
	MuteTimes     []MuteTiming         `yaml:"muteTimes,omitempty" json:"muteTimes,omitempty"`
	Templates     []NotifyTemplate     `yaml:"templates,omitempty" json:"templates,omitempty"`
}

// GrafanaRuleGroup is a provisioned rule group.
type GrafanaRuleGroup struct {
	OrgID    int           `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	Name     string        `yaml:"name" json:"name"`
	Folder   string        `yaml:"folder" json:"folder"`
	Interval string        `yaml:"interval" json:"interval"`
	Rules    []GrafanaRule `yaml:"rules" json:"rules"`
}

// GrafanaRule is a provisioned alert rule.
type GrafanaRule struct {
	UID                  string            `yaml:"uid" json:"uid"`
	Title                string            `yaml:"title" json:"title"`
	Condition            string            `yaml:"condition" json:"condition"`
	Data                 []GrafanaQuery    `yaml:"data" json:"data"`
	DashboardUID         string            `yaml:"dashboardUid,omitempty" json:"dashboardUid,omitempty"`
	PanelID              int64             `yaml:"panelId,omitempty" json:"panelId,omitempty"`
	NoDataState          string            `yaml:"noDataState,omitempty" json:"noDataState,omitempty"`
	ExecErrState         string            `yaml:"execErrState,omitempty" json:"execErrState,omitempty"`
	For                  string            `yaml:"for,omitempty" json:"for,omitempty"`
	KeepFiringFor        string            `yaml:"keepFiringFor,omitempty" json:"keepFiringFor,omitempty"`
	Labels               map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
	Annotations          map[string]string `yaml:"annotations,omitempty" json:"annotations,omitempty"`
	IsPaused             bool              `yaml:"isPaused,omitempty" json:"isPaused,omitempty"`
	NotificationSettings map[string]any    `yaml:"notification_settings,omitempty" json:"notificationSettings,omitempty"`
}

// GrafanaQuery is one query or expression of a rule.
type GrafanaQuery struct {
	RefID             string            `yaml:"refId" json:"refId"`
	QueryType         string            `yaml:"queryType,omitempty" json:"queryType,omitempty"`
	DatasourceUID     string            `yaml:"datasourceUid" json:"datasourceUid"`
	RelativeTimeRange RelativeTimeRange `yaml:"relativeTimeRange" json:"relativeTimeRange"`
	// Model is the query model as JSON (YAML maps are converted).
	Model json.RawMessage `yaml:"-" json:"model"`
}

// UnmarshalYAML decodes a query, turning the model into JSON.
func (q *GrafanaQuery) UnmarshalYAML(n *yaml.Node) error {
	type plain struct {
		RefID             string            `yaml:"refId"`
		QueryType         string            `yaml:"queryType"`
		DatasourceUID     string            `yaml:"datasourceUid"`
		RelativeTimeRange RelativeTimeRange `yaml:"relativeTimeRange"`
		Model             any               `yaml:"model"`
	}
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	q.RefID, q.QueryType, q.DatasourceUID, q.RelativeTimeRange = p.RefID, p.QueryType, p.DatasourceUID, p.RelativeTimeRange
	if p.Model != nil {
		b, err := marshal(yamlToJSON(p.Model))
		if err != nil {
			return fmt.Errorf("query %s model: %w", p.RefID, err)
		}
		q.Model = b
	}
	return nil
}

// RelativeTimeRange is seconds before now.
type RelativeTimeRange struct {
	From int64 `yaml:"from" json:"from"`
	To   int64 `yaml:"to" json:"to"`
}

// DeleteRule removes a provisioned rule.
type DeleteRule struct {
	OrgID int    `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	UID   string `yaml:"uid" json:"uid"`
}

// ContactPoint is a provisioned contact point.
type ContactPoint struct {
	OrgID     int        `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	Name      string     `yaml:"name" json:"name"`
	Receivers []Receiver `yaml:"receivers" json:"receivers"`
}

// Receiver is one integration of a contact point. Secret settings are
// usually absent or ${ENV} references.
type Receiver struct {
	UID                   string         `yaml:"uid" json:"uid"`
	Type                  string         `yaml:"type" json:"type"`
	Settings              map[string]any `yaml:"settings" json:"settings"`
	DisableResolveMessage bool           `yaml:"disableResolveMessage,omitempty" json:"disableResolveMessage,omitempty"`
}

// NotificationPolicy is a provisioned notification policy tree.
type NotificationPolicy struct {
	OrgID int `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	Route `yaml:",inline"`
}

// Route is a node of the policy tree.
type Route struct {
	Receiver          string     `yaml:"receiver,omitempty" json:"receiver,omitempty"`
	GroupBy           []string   `yaml:"group_by,omitempty" json:"groupBy,omitempty"`
	Matchers          []string   `yaml:"matchers,omitempty" json:"matchers,omitempty"`
	ObjectMatchers    [][]string `yaml:"object_matchers,omitempty" json:"objectMatchers,omitempty"`
	Continue          bool       `yaml:"continue,omitempty" json:"continue,omitempty"`
	GroupWait         string     `yaml:"group_wait,omitempty" json:"groupWait,omitempty"`
	GroupInterval     string     `yaml:"group_interval,omitempty" json:"groupInterval,omitempty"`
	RepeatInterval    string     `yaml:"repeat_interval,omitempty" json:"repeatInterval,omitempty"`
	MuteTimeIntervals []string   `yaml:"mute_time_intervals,omitempty" json:"muteTimeIntervals,omitempty"`
	Routes            []Route    `yaml:"routes,omitempty" json:"routes,omitempty"`
}

// MuteTiming is a provisioned mute timing.
type MuteTiming struct {
	OrgID         int              `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	Name          string           `yaml:"name" json:"name"`
	TimeIntervals []map[string]any `yaml:"time_intervals" json:"timeIntervals"`
}

// NotifyTemplate is a provisioned notification template.
type NotifyTemplate struct {
	OrgID    int    `yaml:"orgId,omitempty" json:"orgId,omitempty"`
	Name     string `yaml:"name" json:"name"`
	Template string `yaml:"template" json:"template"`
}

var grafanaNoData = map[string]bool{"": true, "NoData": true, "Alerting": true, "OK": true, "KeepLast": true}
var grafanaExecErr = map[string]bool{"": true, "Error": true, "Alerting": true, "OK": true, "KeepLast": true}

// ParseGrafanaAlertProvisioning parses a Grafana alerting provisioning file
// (YAML or JSON). Rules are checked for what Grafana requires: a uid and
// title, a condition naming one of the data refIds, valid states and
// durations.
func ParseGrafanaAlertProvisioning(data []byte) (*AlertProvisioning, error) {
	var p AlertProvisioning
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("alerting provisioning: %w", err)
	}
	if p.APIVersion != 1 {
		return nil, fmt.Errorf("alerting provisioning: apiVersion must be 1, got %d", p.APIVersion)
	}
	var errs []string
	uids := map[string]bool{}
	for _, g := range p.Groups {
		where := fmt.Sprintf("group %q", g.Name)
		if g.Name == "" {
			errs = append(errs, "a group has no name")
		}
		if g.Folder == "" {
			errs = append(errs, where+": folder is required")
		}
		if !validDuration(g.Interval) {
			errs = append(errs, fmt.Sprintf("%s: interval %q is not a duration", where, g.Interval))
		}
		for _, r := range g.Rules {
			rw := fmt.Sprintf("%s rule %q", where, r.Title)
			if r.UID == "" {
				errs = append(errs, rw+": uid is required")
			} else if uids[r.UID] {
				errs = append(errs, fmt.Sprintf("%s: duplicate uid %q", rw, r.UID))
			}
			uids[r.UID] = true
			if r.Title == "" {
				errs = append(errs, fmt.Sprintf("rule %q: title is required", r.UID))
			}
			if len(r.Data) == 0 {
				errs = append(errs, rw+": data is required")
			}
			found := false
			for _, q := range r.Data {
				if q.RefID == r.Condition {
					found = true
				}
				if q.RefID == "" {
					errs = append(errs, rw+": a query has no refId")
				}
			}
			if !found {
				errs = append(errs, fmt.Sprintf("%s: condition %q is not one of the data refIds", rw, r.Condition))
			}
			if !grafanaNoData[r.NoDataState] {
				errs = append(errs, fmt.Sprintf("%s: noDataState %q is not valid", rw, r.NoDataState))
			}
			if !grafanaExecErr[r.ExecErrState] {
				errs = append(errs, fmt.Sprintf("%s: execErrState %q is not valid", rw, r.ExecErrState))
			}
			if !validDuration(r.For) {
				errs = append(errs, fmt.Sprintf("%s: for %q is not a duration", rw, r.For))
			}
		}
	}
	for _, cp := range p.ContactPoints {
		if cp.Name == "" {
			errs = append(errs, "a contact point has no name")
		}
		for _, rc := range cp.Receivers {
			if rc.Type == "" {
				errs = append(errs, fmt.Sprintf("contact point %q: a receiver has no type", cp.Name))
			}
		}
	}
	for _, mt := range p.MuteTimes {
		if mt.Name == "" {
			errs = append(errs, "a mute timing has no name")
		}
		for i, ti := range mt.TimeIntervals {
			mt.TimeIntervals[i] = yamlToJSON(ti).(map[string]any)
		}
	}
	for i := range p.ContactPoints {
		for j := range p.ContactPoints[i].Receivers {
			if s := p.ContactPoints[i].Receivers[j].Settings; s != nil {
				p.ContactPoints[i].Receivers[j].Settings = yamlToJSON(s).(map[string]any)
			}
		}
	}
	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	return &p, nil
}

// yamlToJSON converts YAML-decoded values (which may hold map[any]any)
// into JSON-encodable ones.
func yamlToJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = yamlToJSON(e)
		}
		return m
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[fmt.Sprint(k)] = yamlToJSON(e)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = yamlToJSON(e)
		}
		return l
	}
	return v
}
