package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSecurityCommands reads every security subcommand with GET only and
// prints what the API returns.
func TestSecurityCommands(t *testing.T) {
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("%s %s changes something", r.Method, r.URL)
		}
		seen[r.URL.Path] = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		hit := `{"id":42,"ruleName":"SSH brute force","source":"events","severity":"high","mitre":["T1110"],"server":"web-1","group":{"srcIp":"203.0.113.0/24"},"firstAt":"2026-12-01T12:00:00Z","lastAt":"2026-12-01T12:05:00Z","count":31,"open":true,"samples":[{"action":"auth_failed","srcIp":"203.0.113.0/24"}]}`
		switch r.URL.Path {
		case "/api/detections":
			w.Write([]byte(`{"rules":{"enabled":9,"tuned":1,"draft":2,"disabled":0,"failing":1},"hits24h":31,"open":3,"falsePositives7d":1,"bySeverity":[{"severity":"high","hits":31}],"recent":[` + hit + `]}`))
		case "/api/detections/hits":
			w.Write([]byte(`[` + hit + `]`))
		case "/api/detections/hits/42":
			w.Write([]byte(hit))
		case "/api/detections/rules":
			w.Write([]byte(`[{"id":"r1","name":"SSH brute force","severity":"high","state":"enabled","mitre":["T1110"],"hits24h":31,"hits7d":40,"lastError":"","available":true},{"id":"r2","name":"Log errors","severity":"low","state":"enabled","available":false}]`))
		case "/api/cases":
			w.Write([]byte(`[{"id":"c1","number":7,"title":"Brute force on web-1","severity":"high","status":"investigating","assigneeName":"Ana","overdue":"resolve","updatedAt":"2026-12-02T08:00:00Z"}]`))
		case "/api/cases/7":
			w.Write([]byte(`{"id":"c1","number":7,"title":"Brute force on web-1","summary":"Blocked at the firewall.","severity":"high","status":"contained","servers":[{"id":"e1","name":"web-1"}],"tags":["ssh"],"mitre":["T1110"]}`))
		case "/api/detections/coverage":
			w.Write([]byte(`{"totals":{"techniques":2,"covered":1,"drafted":0,"gaps":1,"withHits":1},"tactics":[{"name":"Credential Access","techniques":[{"id":"T1110","name":"Brute Force","status":"covered","rules":[{"name":"SSH brute force"}]},{"id":"T1555","name":"Credentials from Password Stores","status":"gap","rules":[]}]}]}`))
		case "/api/secret-scanning/findings":
			w.Write([]byte(`[{"id":3,"server":"web-1","kind":"password","kindLabel":"Password","origin":"api","excerpt":"DB_PASSWORD=[redacted:password]","lastAt":"2026-12-02T08:00:00Z","count":4,"status":"open"}]`))
		case "/api/security-reports/digest":
			if r.URL.Query().Get("format") == "md" {
				w.Header().Set("Content-Type", "text/markdown")
				w.Write([]byte("# Security digest\n"))
				return
			}
			w.Write([]byte(`{"title":"Security digest","days":30}`))
		case "/api/detections/retention":
			w.Write([]byte(`{"detectionDays":0,"fileChangeDays":30,"secretFindingDays":0,"assessmentHistoryDays":365,"reportDays":365,"eventDays":90,"fullAddressDays":7,"caseKeepClosedDays":0,"version":2}`))
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}
	run := func(args ...string) (string, int) {
		var out, errOut bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
		code := c.Run(context.Background(), args)
		return out.String() + errOut.String(), code
	}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"security", "overview"}, []string{"9 enabled", "Hits in 24 hours: 31 (high 31)", "SSH brute force"}},
		{[]string{"security", "hits", "--severity", "high", "--status", "open", "--limit", "50"}, []string{"42", "SSH brute force", "open", "T1110"}},
		{[]string{"security", "hit", "42"}, []string{"Grouped by: srcIp=203.0.113.0/24", "action=auth_failed"}},
		{[]string{"security", "rules"}, []string{"SSH brute force", "waiting for its source"}},
		{[]string{"security", "cases", "--search", "web"}, []string{"#7", "investigating (overdue: resolve)", "Ana"}},
		{[]string{"security", "case", "#7"}, []string{"Case #7: Brute force on web-1", "Servers: web-1", "Blocked at the firewall."}},
		{[]string{"security", "coverage"}, []string{"T1555", "gap", "1 of 2 techniques covered"}},
		{[]string{"security", "secrets"}, []string{"Password", "[redacted:password]"}},
		{[]string{"security", "digest", "--days", "30"}, []string{"# Security digest"}},
		{[]string{"security", "digest", "--format", "json"}, []string{`"days": 30`}},
		{[]string{"security", "retention"}, []string{"as long as security events (90 days)", "30 days", "Full addresses (firewall settings)  7 days"}},
	} {
		out, code := run(tc.args...)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s", tc.args, code, out)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Fatalf("%v: no %q in\n%s", tc.args, w, out)
			}
		}
	}
	if q := seen["/api/detections/hits"]; q != "limit=50&severity=high&status=open" {
		t.Fatalf("hits query %q", q)
	}
	if q := seen["/api/cases"]; q != "q=web" {
		t.Fatalf("cases query %q", q)
	}
	for _, bad := range [][]string{{"security"}, {"security", "hit", "x"}, {"security", "digest", "--days", "40"}, {"security", "hits", "--limit", "900"}, {"security", "change"}} {
		if _, code := run(bad...); code == 0 {
			t.Fatalf("%v succeeded", bad)
		}
	}
}
