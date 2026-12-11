package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

// RuleInput is a rule as it is written or imported.
type RuleInput struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Severity    string     `json:"severity"`
	Status      string     `json:"status"`
	Tags        []string   `json:"tags"`
	References  []string   `json:"references"`
	Definition  Definition `json:"definition"`
	// Alert raises an alert for each new hit (on by default).
	Alert bool `json:"alert"`
	// Case is what a new hit does with Cases: none (the default), open (a
	// Case of its own) or append (to the open Case of the same rule and
	// Server, opening one when there is none).
	Case string `json:"case"`
	// Origin is native, sigma or starter; SigmaID, Author, License and
	// OriginText (the Sigma YAML) keep an imported rule's attribution.
	Origin     string `json:"origin,omitempty"`
	SigmaID    string `json:"sigmaId,omitempty"`
	Author     string `json:"author,omitempty"`
	License    string `json:"license,omitempty"`
	OriginText string `json:"originText,omitempty"`
	// Version is the version being changed (409 when it is not current).
	Version int `json:"version,omitempty"`
}

// Rule is a stored rule with its counts.
type Rule struct {
	RuleInput
	ID string `json:"id"`
	// State is draft, enabled, tuned (enabled with an active suppression)
	// or disabled.
	State     string     `json:"state"`
	Mitre     []string   `json:"mitre"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	UpdatedAt time.Time  `json:"updatedAt"`
	UpdatedBy string     `json:"updatedBy"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	LastTook  int        `json:"lastTookMs"`
	LastError string     `json:"lastError"`
	LastHitAt *time.Time `json:"lastHitAt,omitempty"`
	// Counts are of hits on Servers the reader may read.
	Hits24h        int `json:"hits24h"`
	Hits7d         int `json:"hits7d"`
	FalsePositives int `json:"falsePositives"`
	Suppressions   int `json:"suppressions"`
	// Available is false when the rule's source is not served here (logs
	// without Observe).
	Available bool `json:"available"`
}

var nameOK = regexp.MustCompile(`^[^\x00-\x1f]{1,200}$`)

// normalize cleans input and fills defaults.
func (in *RuleInput) normalize() {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Severity == "" {
		in.Severity = "medium"
	}
	if in.Status == "" {
		in.Status = "draft"
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	if in.References == nil {
		in.References = []string{}
	}
	if in.Origin == "" {
		in.Origin = "native"
	}
	if in.Case == "" {
		in.Case = "none"
	}
	in.Definition.normalize()
}

func (in RuleInput) validate() error {
	switch {
	case !nameOK.MatchString(in.Name):
		return errors.New("A rule has a name of up to 200 characters")
	case len(in.Description) > 4000:
		return errors.New("A description is at most 4,000 characters")
	case !contains(Severities, in.Severity):
		return fmt.Errorf("The severity is one of %s", strings.Join(Severities, ", "))
	case !contains(Statuses, in.Status):
		return errors.New("The status is draft, enabled or disabled")
	case len(in.Tags) > 32:
		return errors.New("A rule has at most 32 tags")
	case len(in.References) > 20:
		return errors.New("A rule has at most 20 references")
	case in.Origin != "native" && in.Origin != "sigma" && in.Origin != "starter":
		return errors.New("Unknown origin")
	case !contains(CaseModes, in.Case):
		return errors.New("A hit opens no Case (none), a Case of its own (open) or adds to the open one (append)")
	case len(in.OriginText) > maxSigmaBytes || len(in.SigmaID) > 100 || len(in.Author) > 200 || len(in.License) > 100:
		return errors.New("The imported rule is too large")
	}
	for _, t := range in.Tags {
		if !tagPattern.MatchString(t) {
			return fmt.Errorf("The tag %q has letters, digits and . _ : - only", t)
		}
	}
	for _, r := range in.References {
		if len(r) > 500 || strings.ContainsAny(r, "\x00\n\r") {
			return errors.New("A reference is one line of up to 500 characters")
		}
	}
	_, err := compile(in.Definition)
	return err
}

const ruleColumns = `r.id::text,r.name,r.description,r.severity,r.status,r.tags,r.refs,r.definition,r.alert,r.origin,r.sigma_id,r.author,r.license,
 r.version,r.created_at,r.created_by,r.updated_at,r.updated_by,r.last_run_at,r.last_took_ms,r.last_error,r.last_hit_at,r.case_mode`

func scanRule(row pgx.Row) (Rule, error) {
	var r Rule
	var tags, refs, def []byte
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Severity, &r.Status, &tags, &refs, &def, &r.Alert, &r.Origin, &r.SigmaID, &r.Author, &r.License,
		&r.Version, &r.CreatedAt, &r.CreatedBy, &r.UpdatedAt, &r.UpdatedBy, &r.LastRunAt, &r.LastTook, &r.LastError, &r.LastHitAt, &r.Case)
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal(tags, &r.Tags)
	_ = json.Unmarshal(refs, &r.References)
	_ = json.Unmarshal(def, &r.Definition)
	r.Definition.normalize()
	if r.Tags == nil {
		r.Tags = []string{}
	}
	if r.References == nil {
		r.References = []string{}
	}
	r.Mitre = Mitre(r.Tags)
	r.State = r.Status
	return r, nil
}

// scope is what a reader may see: the Servers they may read, and for
// administrators also what belongs to no Server.
type scope struct {
	Envs []string
	All  bool
}

// realAdmin is an administrator in their own right, not one raised for an
// operation by a right.
func realAdmin(ctx context.Context, u platform.User) bool {
	if d, ok := platform.DelegationFrom(ctx); ok {
		return d.Role == "admin"
	}
	return u.Role == "admin"
}

// scopeOf lists the Servers a person may read.
func (m *Module) scopeOf(ctx context.Context, u platform.User) (scope, error) {
	all := realAdmin(ctx, u) || m.CanRead == nil
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments`)
	if err != nil {
		return scope{}, err
	}
	defer rows.Close()
	s := scope{Envs: []string{}, All: all}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && (all || m.CanRead(ctx, u.ID, "server", id)) {
			s.Envs = append(s.Envs, id)
		}
	}
	return s, rows.Err()
}

// readRules lists rules with their counts in scope.
func (m *Module) readRules(ctx context.Context, sc scope, id string) ([]Rule, error) {
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT `+ruleColumns+`,
 (SELECT count(*) FROM sec_detections d WHERE d.rule_id=r.id AND d.detected_at >= $2 AND (d.environment_id::text = ANY($4) OR ($5 AND d.environment_id IS NULL))),
 (SELECT count(*) FROM sec_detections d WHERE d.rule_id=r.id AND d.detected_at >= $3 AND (d.environment_id::text = ANY($4) OR ($5 AND d.environment_id IS NULL))),
 (SELECT count(*) FROM sec_detections d WHERE d.rule_id=r.id AND d.false_positive AND (d.environment_id::text = ANY($4) OR ($5 AND d.environment_id IS NULL))),
 (SELECT count(*) FROM sec_suppressions s WHERE s.rule_id=r.id AND s.ended_at IS NULL AND s.expires_at > $1)
 FROM sec_rules r WHERE ($6='' OR r.id::text=$6) ORDER BY r.status='enabled' DESC, r.name`, now, now.Add(-24*time.Hour), now.Add(-7*24*time.Hour), sc.Envs, sc.All, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		var tags, refs, def []byte
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Severity, &r.Status, &tags, &refs, &def, &r.Alert, &r.Origin, &r.SigmaID, &r.Author, &r.License,
			&r.Version, &r.CreatedAt, &r.CreatedBy, &r.UpdatedAt, &r.UpdatedBy, &r.LastRunAt, &r.LastTook, &r.LastError, &r.LastHitAt, &r.Case,
			&r.Hits24h, &r.Hits7d, &r.FalsePositives, &r.Suppressions); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(tags, &r.Tags)
		_ = json.Unmarshal(refs, &r.References)
		_ = json.Unmarshal(def, &r.Definition)
		r.Definition.normalize()
		if r.Tags == nil {
			r.Tags = []string{}
		}
		if r.References == nil {
			r.References = []string{}
		}
		r.Mitre = Mitre(r.Tags)
		r.State = r.Status
		if r.Status == "enabled" && r.Suppressions > 0 {
			r.State = "tuned"
		}
		r.Available = m.available(r.Definition.Source)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) available(source string) bool {
	return source != "logs" || m.Logs != nil
}

// Detection is one hit: a rule's match for one group, open while new
// matches keep arriving within the rule's window.
type Detection struct {
	ID            int64             `json:"id"`
	RuleID        string            `json:"ruleId"`
	RuleName      string            `json:"ruleName"`
	RuleVersion   int               `json:"ruleVersion"`
	Source        string            `json:"source"`
	Severity      string            `json:"severity"`
	Mitre         []string          `json:"mitre"`
	EnvironmentID string            `json:"environmentId,omitempty"`
	Server        string            `json:"server,omitempty"`
	Group         map[string]string `json:"group"`
	FirstAt       time.Time         `json:"firstAt"`
	LastAt        time.Time         `json:"lastAt"`
	DetectedAt    time.Time         `json:"detectedAt"`
	Count         int               `json:"count"`
	Open          bool              `json:"open"`
	Truncated     bool              `json:"truncated"`
	FalsePositive bool              `json:"falsePositive"`
	FPNote        string            `json:"falsePositiveNote,omitempty"`
	FPBy          string            `json:"falsePositiveBy,omitempty"`
	FPAt          *time.Time        `json:"falsePositiveAt,omitempty"`
	// Samples are up to five of the matched records, latest first.
	Samples []map[string]string `json:"samples,omitempty"`
}

// hitFilter narrows a hit list.
type hitFilter struct {
	scope
	Rule, Severity, Env, Status string
	Before                      int64
	Limit                       int
	Since                       *time.Time
	Samples                     bool
	ID                          int64
}

func (m *Module) queryHits(ctx context.Context, f hitFilter) ([]Detection, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	samples := `'[]'::jsonb`
	if f.Samples {
		samples = `d.samples`
	}
	rows, err := m.DB.Query(ctx, `SELECT d.id,d.rule_id::text,r.name,d.rule_version,d.source,d.severity,r.tags,COALESCE(d.environment_id::text,''),COALESCE(e.name,''),
 d.group_values,d.first_at,d.last_at,d.detected_at,d.count,d.open,d.ip_truncated,d.false_positive,d.fp_note,d.fp_by,d.fp_at,`+samples+`
 FROM sec_detections d JOIN sec_rules r ON r.id=d.rule_id LEFT JOIN environments e ON e.id=d.environment_id
 WHERE (d.environment_id::text = ANY($1) OR ($2 AND d.environment_id IS NULL))
 AND ($3='' OR d.rule_id::text=$3) AND ($4='' OR d.severity=$4) AND ($5='' OR d.environment_id::text=$5)
 AND ($6='' OR ($6='open' AND d.open AND NOT d.false_positive) OR ($6='closed' AND NOT d.open AND NOT d.false_positive) OR ($6='false_positive' AND d.false_positive))
 AND ($7=0 OR (d.detected_at,d.id) < (SELECT b.detected_at,b.id FROM sec_detections b WHERE b.id=$7))
 AND ($9::timestamptz IS NULL OR d.detected_at >= $9) AND ($10=0 OR d.id=$10)
 ORDER BY d.detected_at DESC, d.id DESC LIMIT $8`, f.Envs, f.All, f.Rule, f.Severity, f.Env, f.Status, f.Before, f.Limit, f.Since, f.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Detection{}
	for rows.Next() {
		var d Detection
		var tags, group, smp []byte
		if err := rows.Scan(&d.ID, &d.RuleID, &d.RuleName, &d.RuleVersion, &d.Source, &d.Severity, &tags, &d.EnvironmentID, &d.Server,
			&group, &d.FirstAt, &d.LastAt, &d.DetectedAt, &d.Count, &d.Open, &d.Truncated, &d.FalsePositive, &d.FPNote, &d.FPBy, &d.FPAt, &smp); err != nil {
			return nil, err
		}
		var t []string
		_ = json.Unmarshal(tags, &t)
		d.Mitre = Mitre(t)
		_ = json.Unmarshal(group, &d.Group)
		if d.Group == nil {
			d.Group = map[string]string{}
		}
		if f.Samples {
			_ = json.Unmarshal(smp, &d.Samples)
			if d.Samples == nil {
				d.Samples = []map[string]string{}
			}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// sampleOf is a record as a hit keeps it: its fields as text.
func sampleOf(r *Record) map[string]string {
	out := map[string]string{"at": r.At.UTC().Format(time.RFC3339Nano)}
	if r.Server != "" {
		out["server"] = r.Server
	}
	for k := range r.F {
		if v := r.text(k); v != "" && k != "environment" {
			out[k] = clip(v, 1000)
		}
	}
	return out
}

// ipFields are the address fields of a source, truncated with the event
// store's.
func ipFields(source string) []string {
	var out []string
	for _, f := range catalogs[source] {
		if f.kind == tIP {
			out = append(out, f.Name)
		}
	}
	return out
}

var addrInText = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\b[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{0,4}){2,7}\b`)

// maskAddress truncates one address (or range) to /24 or /48.
func maskAddress(v string) string {
	if p, err := firewall.TruncatedPrefix(v); err == nil {
		return p.String()
	}
	return v
}

// maskText truncates every address inside free text (a log line).
func maskText(s string) string {
	return addrInText.ReplaceAllStringFunc(s, func(a string) string {
		if _, err := netip.ParseAddr(a); err != nil {
			return a
		}
		return maskAddress(a)
	})
}

// maskSample truncates a sample's addresses.
func maskSample(source string, s map[string]string) {
	for _, f := range ipFields(source) {
		if v := s[f]; v != "" {
			s[f] = maskAddress(v)
		}
	}
	for _, f := range []string{"body", "path", "resource", "rule"} {
		if v := s[f]; v != "" {
			s[f] = maskText(v)
		}
	}
}

// truncateOld truncates addresses of detections older than cutoff.
func (m *Module) truncateOld(ctx context.Context, cutoff time.Time) (int, error) {
	done := 0
	for {
		rows, err := m.DB.Query(ctx, `SELECT id,source,group_values,samples FROM sec_detections WHERE NOT ip_truncated AND last_at < $1 ORDER BY id LIMIT 500`, cutoff)
		if err != nil {
			return done, err
		}
		type item struct {
			id            int64
			group, sample []byte
		}
		var items []item
		for rows.Next() {
			var id int64
			var source string
			var g, s []byte
			if err := rows.Scan(&id, &source, &g, &s); err != nil {
				rows.Close()
				return done, err
			}
			var group map[string]string
			var samples []map[string]string
			_ = json.Unmarshal(g, &group)
			_ = json.Unmarshal(s, &samples)
			maskSample(source, group)
			for _, x := range samples {
				maskSample(source, x)
			}
			g, _ = json.Marshal(group)
			s, _ = json.Marshal(samples)
			items = append(items, item{id, g, s})
		}
		rows.Close()
		if len(items) == 0 {
			return done, nil
		}
		for _, it := range items {
			if _, err := m.DB.Exec(ctx, `UPDATE sec_detections SET group_values=$2,samples=$3,ip_truncated=true WHERE id=$1`, it.id, it.group, it.sample); err != nil {
				return done, err
			}
			done++
		}
	}
}

// Suppression keeps a rule from counting records it matches until it
// expires or is ended.
type Suppression struct {
	ID        string     `json:"id"`
	RuleID    string     `json:"ruleId"`
	Condition string     `json:"condition"`
	Reason    string     `json:"reason"`
	ExpiresAt time.Time  `json:"expiresAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	EndedBy   string     `json:"endedBy,omitempty"`
	Hits      int64      `json:"hits"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	Active    bool       `json:"active"`
}

func (m *Module) suppressions(ctx context.Context, rule string, activeOnly bool) ([]Suppression, error) {
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT id::text,rule_id::text,condition,reason,expires_at,ended_at,ended_by,hits,created_at,created_by FROM sec_suppressions
 WHERE ($1='' OR rule_id::text=$1) AND (NOT $2 OR (ended_at IS NULL AND expires_at > $3)) ORDER BY created_at DESC LIMIT 500`, rule, activeOnly, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suppression{}
	for rows.Next() {
		var s Suppression
		if err := rows.Scan(&s.ID, &s.RuleID, &s.Condition, &s.Reason, &s.ExpiresAt, &s.EndedAt, &s.EndedBy, &s.Hits, &s.CreatedAt, &s.CreatedBy); err != nil {
			return nil, err
		}
		s.Active = s.EndedAt == nil && s.ExpiresAt.After(now)
		out = append(out, s)
	}
	return out, rows.Err()
}

// sortSamples orders samples latest first.
func sortSamples(s []map[string]string) {
	sort.SliceStable(s, func(i, j int) bool { return s[i]["at"] > s[j]["at"] })
}
