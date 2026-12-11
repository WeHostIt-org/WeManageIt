package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Security analytics tools (docs/SECURITY-ANALYTICS.md): read-only. Each
// calls the same API route the pages use, as the client, so it returns what
// they may read: hits, Cases and findings of the Servers they can read,
// secrets masked and addresses truncated as stored. None changes anything.

func readOnly() map[string]any {
	return map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
}

func enum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": desc}
}

func integer(desc string, lo, hi int) map[string]any {
	return map[string]any{"type": "integer", "minimum": lo, "maximum": hi, "description": desc}
}

var severityEnum = []string{"informational", "low", "medium", "high", "critical"}

var securityTools = []Tool{
	{Name: "security_overview", Title: "Security Overview",
		Description: "Detections at a glance: rule counts, hits in the last 24 hours by severity, open hits, the top rules and the latest hits, of the Servers you can read.",
		InputSchema: obj(map[string]any{}), Annotations: readOnly()},
	{Name: "list_detection_hits", Title: "List Detection Hits",
		Description: "Detection hits, newest first, with their rule, severity, ATT&CK techniques, Server, what they grouped by, count and state.",
		InputSchema: obj(map[string]any{"rule": str("Only this rule's hits (rule ID)"), "severity": enum("Only this severity", severityEnum...),
			"server": str("Only this Server (environment ID)"), "status": enum("Only open, closed or false-positive hits", "open", "closed", "false_positive"),
			"limit": integer("At most this many (100 by default)", 1, 500), "before": integer("Only hits older than this hit ID, for the next page", 1, 1<<53)}),
		Annotations: readOnly()},
	{Name: "get_detection_hit", Title: "Get Detection Hit",
		Description: "One detection hit with its sample records (addresses truncated after the full-address period, secrets masked).",
		InputSchema: obj(map[string]any{"id": integer("Hit ID", 1, 1<<53)}, "id"), Annotations: readOnly()},
	{Name: "list_detection_rules", Title: "List Detection Rules",
		Description: "Detection rules with their state, severity, ATT&CK techniques, hits in 24 hours and 7 days, and last error. Rules over the audit trail are listed for administrators only.",
		InputSchema: obj(map[string]any{}), Annotations: readOnly()},
	{Name: "list_security_cases", Title: "List Security Cases",
		Description: "Cases you can open, most recently updated first: open ones by default.",
		InputSchema: obj(map[string]any{"status": enum("Which Cases", "open", "all", "new", "investigating", "contained", "closed"),
			"severity": enum("Only this severity", severityEnum...), "q": str("Words in the title, summary or tags"),
			"limit": integer("At most this many", 1, 500), "before": integer("Only Cases older than this Case number, for the next page", 1, 1<<53)}),
		Annotations: readOnly()},
	{Name: "get_security_case", Title: "Get Security Case",
		Description: "One Case by number or ID: its summary, status, owner, Servers, tags and deadlines.",
		InputSchema: obj(map[string]any{"case": str("Case number (such as 7) or ID")}, "case"), Annotations: readOnly()},
	{Name: "security_coverage", Title: "Security Coverage",
		Description: "ATT&CK coverage: for each tactic, its techniques, whether an enabled rule covers them, and hits in 30 days.",
		InputSchema: obj(map[string]any{}), Annotations: readOnly()},
	{Name: "list_secret_findings", Title: "List Secret Findings",
		Description: "Secrets found in logs and Flow data: kind, where, when and how often, with the line masked. The secret itself is never stored or returned.",
		InputSchema: obj(map[string]any{"status": enum("Which findings (open by default)", "open", "resolved", "false_positive", "all"),
			"kind": str("Only this kind, such as password or cloud_key"), "server": str("Only this Server (environment ID)"),
			"limit": integer("At most this many (100 by default)", 1, 500)}),
		Annotations: readOnly()},
	{Name: "security_digest", Title: "Security Digest",
		Description: "The security digest over 7 or 30 days: hits, top rules, Cases, exposure, vulnerabilities and findings, of the Servers you can read.",
		InputSchema: obj(map[string]any{"days": map[string]any{"type": "integer", "enum": []int{7, 30}, "description": "Days covered (7 by default)"}}),
		Annotations: readOnly()},
}

var securityToolNames = func() map[string]bool {
	out := map[string]bool{}
	for _, t := range securityTools {
		out[t.Name] = true
	}
	return out
}()

// number reads a whole-number argument within bounds; 0 when absent.
func number(a map[string]any, k string, lo, hi int64) (int64, error) {
	v, ok := a[k]
	if !ok || v == nil {
		return 0, nil
	}
	var n int64
	switch x := v.(type) {
	case float64:
		if x != float64(int64(x)) {
			return 0, fmt.Errorf("%s is a whole number", k)
		}
		n = int64(x)
	case string:
		var err error
		if n, err = strconv.ParseInt(strings.TrimSpace(x), 10, 64); err != nil {
			return 0, fmt.Errorf("%s is a whole number", k)
		}
	case json.Number:
		var err error
		if n, err = x.Int64(); err != nil {
			return 0, fmt.Errorf("%s is a whole number", k)
		}
	default:
		return 0, fmt.Errorf("%s is a whole number", k)
	}
	if n < lo || n > hi {
		return 0, fmt.Errorf("%s is %d to %d", k, lo, hi)
	}
	return n, nil
}

// query builds a query string from string and number arguments.
func query(a map[string]any, strs []string, nums map[string][2]int64) (string, error) {
	q := url.Values{}
	for _, k := range strs {
		if v := arg(a, k); v != "" {
			q.Set(k, v)
		}
	}
	for k, b := range nums {
		n, err := number(a, k, b[0], b[1])
		if err != nil {
			return "", err
		}
		if n != 0 {
			q.Set(k, strconv.FormatInt(n, 10))
		}
	}
	return q.Encode(), nil
}

// security answers a security tool; ok is false for other names.
func (m *Module) security(r *http.Request, name string, a map[string]any) (out any, ok bool, err error) {
	if !securityToolNames[name] {
		return nil, false, nil
	}
	get := func(path string) (any, bool, error) {
		var v json.RawMessage
		if err := m.api(r, "GET", path, nil, &v); err != nil {
			return nil, true, err
		}
		var decoded any
		if err := json.Unmarshal(v, &decoded); err != nil {
			return nil, true, err
		}
		switch d := decoded.(type) {
		case []any:
			return map[string]any{"items": d, "count": len(d)}, true, nil
		case nil:
			return map[string]any{"items": []any{}, "count": 0}, true, nil
		}
		return decoded, true, nil
	}
	const maxID = 1 << 53
	switch name {
	case "security_overview":
		return get("/api/detections")
	case "list_detection_hits":
		q, err := query(a, []string{"rule", "severity", "server", "status"}, map[string][2]int64{"limit": {1, 500}, "before": {1, maxID}})
		if err != nil {
			return nil, true, err
		}
		return get("/api/detections/hits?" + q)
	case "get_detection_hit":
		id, err := number(a, "id", 1, maxID)
		if err != nil {
			return nil, true, err
		}
		if id == 0 {
			return nil, true, errors.New("give the hit's id")
		}
		return get("/api/detections/hits/" + strconv.FormatInt(id, 10))
	case "list_detection_rules":
		return get("/api/detections/rules")
	case "list_security_cases":
		q, err := query(a, []string{"status", "severity", "q"}, map[string][2]int64{"limit": {1, 500}, "before": {1, maxID}})
		if err != nil {
			return nil, true, err
		}
		return get("/api/cases?" + q)
	case "get_security_case":
		ref := strings.TrimPrefix(arg(a, "case"), "#")
		if ref == "" {
			if n, err := number(a, "case", 1, maxID); err == nil && n > 0 {
				ref = strconv.FormatInt(n, 10)
			}
		}
		if ref == "" || len(ref) > 64 {
			return nil, true, errors.New("give the Case's number or ID")
		}
		return get("/api/cases/" + url.PathEscape(ref))
	case "security_coverage":
		return get("/api/detections/coverage")
	case "list_secret_findings":
		q, err := query(a, []string{"status", "kind", "server"}, map[string][2]int64{"limit": {1, 500}})
		if err != nil {
			return nil, true, err
		}
		return get("/api/secret-scanning/findings?" + q)
	case "security_digest":
		days, err := number(a, "days", 7, 30)
		if err != nil || (days != 0 && days != 7 && days != 30) {
			return nil, true, errors.New("days is 7 or 30")
		}
		if days == 0 {
			days = 7
		}
		return get("/api/security-reports/digest?days=" + strconv.FormatInt(days, 10))
	}
	return nil, false, nil
}
