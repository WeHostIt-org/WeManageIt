package compliance

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// ToolCheck is a check a tool reported, created on first sight.
type ToolCheck struct {
	ID, Title, Severity, Fix, Control string
}

// ParseLynis reads lynis-report.dat: warnings fail, suggestions warn, and
// executed tests without either pass. It also returns Lynis' hardening
// index and version.
func ParseLynis(report []byte) ([]Result, []ToolCheck, int, string, error) {
	results, checks := []Result{}, []ToolCheck{}
	seen := map[string]int{}
	index, version := -1, ""
	executed := []string{}
	add := func(id, text, status, severity, fix string) {
		if id == "" {
			return
		}
		cid := "lynis." + id
		if i, ok := seen[cid]; ok {
			if status == "fail" {
				results[i].Status = "fail"
				results[i].Severity = severity
			}
			return
		}
		seen[cid] = len(results)
		results = append(results, Result{Check: cid, Title: text, Severity: severity, Status: status, Evidence: map[string]any{"lynis": text}})
		checks = append(checks, ToolCheck{ID: cid, Title: text, Severity: severity, Fix: fix})
	}
	s := bufio.NewScanner(bytes.NewReader(report))
	s.Buffer(make([]byte, 64<<10), 1<<20)
	lines := 0
	for s.Scan() {
		line := s.Text()
		lines++
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "warning[]", "suggestion[]":
			f := strings.Split(value, "|")
			text, fix := "", ""
			if len(f) > 1 {
				text = f[1]
			}
			if len(f) > 3 && f[3] != "-" {
				fix = f[3]
			}
			if key == "warning[]" {
				add(f[0], text, "fail", "medium", fix)
			} else {
				add(f[0], text, "warn", "low", fix)
			}
		case "hardening_index":
			fmt.Sscan(value, &index)
		case "lynis_version":
			version = value
		case "tests_executed":
			executed = strings.Split(value, "|")
		}
	}
	if lines == 0 {
		return nil, nil, 0, "", errors.New("The Lynis report is empty")
	}
	for _, id := range executed {
		if id != "" {
			add(id, "Lynis test "+id, "pass", "low", "")
		}
	}
	return results, checks, index, version, s.Err()
}

// ParseARF reads an OpenSCAP ARF (or XCCDF results) file: each rule result
// with the rule's title and severity.
func ParseARF(report []byte) ([]Result, []ToolCheck, string, error) {
	type rule struct{ title, severity, fix string }
	rules := map[string]*rule{}
	results := []Result{}
	version := ""
	dec := xml.NewDecoder(bytes.NewReader(report))
	dec.Strict = false
	var current string
	var inTitle, inResult, inFix bool
	var resultFor, resultSeverity string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, "", fmt.Errorf("The OpenSCAP report is not valid XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "Rule":
				current = attr(t, "id")
				rules[current] = &rule{severity: attr(t, "severity")}
			case "title":
				inTitle = current != ""
			case "fixtext", "description":
				inFix = current != "" && t.Name.Local == "fixtext"
			case "rule-result":
				resultFor, resultSeverity = attr(t, "idref"), attr(t, "severity")
			case "result":
				inResult = resultFor != ""
			case "TestResult":
				if v := attr(t, "test-system"); v != "" {
					version = v
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "Rule":
				current = ""
			case "title":
				inTitle = false
			case "fixtext":
				inFix = false
			case "rule-result":
				resultFor = ""
			case "result":
				inResult = false
			}
		case xml.CharData:
			text := strings.TrimSpace(string(t))
			switch {
			case inTitle && rules[current] != nil && rules[current].title == "":
				rules[current].title = text
			case inFix && rules[current] != nil && len(rules[current].fix) < 2000:
				rules[current].fix += text
			case inResult && text != "":
				status := map[string]string{"pass": "pass", "fail": "fail", "notapplicable": "na", "notselected": "", "notchecked": "manual", "error": "error", "unknown": "error", "informational": "na", "fixed": "pass"}[text]
				if status == "" {
					continue
				}
				id := "openscap." + strings.TrimPrefix(resultFor, "xccdf_org.ssgproject.content_rule_")
				sev := resultSeverity
				results = append(results, Result{Check: id, Severity: sev, Status: status, Evidence: map[string]any{"rule": resultFor, "result": text}, Title: resultFor})
			}
		}
	}
	checks := []ToolCheck{}
	for i, r := range results {
		full := "xccdf_org.ssgproject.content_rule_" + strings.TrimPrefix(r.Check, "openscap.")
		ru := rules[full]
		if ru == nil {
			ru = rules[r.Evidence.(map[string]any)["rule"].(string)]
		}
		sev := normalizeSeverity(r.Severity)
		title := r.Title
		fix := ""
		if ru != nil {
			if ru.title != "" {
				title = ru.title
			}
			if r.Severity == "" {
				sev = normalizeSeverity(ru.severity)
			}
			fix = ru.fix
		}
		results[i].Title, results[i].Severity = title, sev
		checks = append(checks, ToolCheck{ID: r.Check, Title: title, Severity: sev, Fix: fix})
	}
	if len(results) == 0 {
		return nil, nil, "", errors.New("The OpenSCAP report has no rule results")
	}
	return results, checks, version, nil
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func normalizeSeverity(s string) string {
	switch strings.ToLower(s) {
	case "critical", "high", "medium", "low", "info":
		return strings.ToLower(s)
	case "unknown", "":
		return "medium"
	}
	return "low"
}

// ParseKubeBench reads kube-bench's JSON (--json): one result per test,
// mapped to the CIS Kubernetes section it belongs to.
func ParseKubeBench(report []byte) ([]Result, []ToolCheck, string, error) {
	type test struct {
		Number      string `json:"test_number"`
		Desc        string `json:"test_desc"`
		Status      string `json:"status"`
		Remediation string `json:"remediation"`
		Scored      bool   `json:"scored"`
		Actual      string `json:"actual_value"`
	}
	type group struct {
		Results []test `json:"results"`
	}
	type controls struct {
		ID      string  `json:"id"`
		Version string  `json:"version"`
		Node    string  `json:"node_type"`
		Tests   []group `json:"tests"`
	}
	var list []controls
	var wrapped struct {
		Controls []controls `json:"Controls"`
	}
	if err := json.Unmarshal(report, &wrapped); err == nil && len(wrapped.Controls) > 0 {
		list = wrapped.Controls
	} else if err := json.Unmarshal(report, &list); err != nil {
		return nil, nil, "", fmt.Errorf("The kube-bench report is not JSON kube-bench writes: %w", err)
	}
	results, checks := []Result{}, []ToolCheck{}
	version := ""
	for _, c := range list {
		if version == "" {
			version = c.Version
		}
		for _, g := range c.Tests {
			for _, t := range g.Results {
				status := map[string]string{"PASS": "pass", "FAIL": "fail", "WARN": "manual", "INFO": "na"}[strings.ToUpper(t.Status)]
				if status == "" {
					status = "error"
				}
				severity := "medium"
				if !t.Scored {
					severity = "low"
				}
				id := "kube-bench." + t.Number
				section, _, _ := strings.Cut(t.Number, ".")
				results = append(results, Result{Check: id, Title: t.Desc, Severity: severity, Status: status,
					Evidence: map[string]any{"node": c.Node, "actual": truncate(t.Actual, 500)}})
				checks = append(checks, ToolCheck{ID: id, Title: t.Desc, Severity: severity, Fix: t.Remediation, Control: section})
			}
		}
	}
	if len(results) == 0 {
		return nil, nil, "", errors.New("The kube-bench report has no results")
	}
	return results, checks, version, nil
}

// ensureToolChecks creates (or retitles) the checks a tool reported.
func (m *Module) ensureToolChecks(ctx context.Context, source, assetKind string, checks []ToolCheck) error {
	for _, c := range checks {
		if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_checks(id,source,asset_kind,title,severity,fix) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET title=excluded.title,severity=excluded.severity,fix=excluded.fix,retired=false`, c.ID, source, assetKind, truncate(c.Title, 300),
			normalizeSeverity(c.Severity), jsonb(Fix{Text: truncate(redactString(c.Fix), 2000)})); err != nil {
			return err
		}
		if c.Control != "" && source == "kube-bench" {
			_, _ = m.DB.Exec(ctx, `INSERT INTO compliance_check_controls VALUES($1,'cis-kubernetes',$2,'direct') ON CONFLICT DO NOTHING`, c.ID, c.Control)
		}
	}
	return nil
}

// runTool runs Lynis or OpenSCAP on a server through its agent (which must
// run with -compliance-tools).
func (m *Module) runTool(ctx context.Context, server AssetInfo, agent string, b Benchmark, assignment, jobID string, out io.Writer) error {
	if m.Tool == nil {
		return errors.New("Tool scans are unavailable")
	}
	req := agentprotocol.ComplianceToolRequest{Tool: b.Source, Timeout: 1200}
	if p, ok := b.Params["profile"].(string); ok {
		req.Profile = p
	}
	if d, ok := b.Params["datastream"].(string); ok {
		req.Datastream = d
	}
	fmt.Fprintf(out, "Running %s on %s.\n", b.Source, server.Name)
	res, err := m.Tool(ctx, agent, req)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if err != nil {
		_, _ = m.storeScan(ctx, assignment, jobID, b, server, b.Source, "", "", nil, nil, err)
		return err
	}
	var results []Result
	var checks []ToolCheck
	version := res.Version
	switch b.Source {
	case "lynis":
		var index int
		var v string
		results, checks, index, v, err = ParseLynis(res.Report)
		if v != "" {
			version = v
		}
		if err == nil && index >= 0 {
			fmt.Fprintf(out, "Lynis hardening index: %d (Lynis' own score, shown beside WeManageIt's).\n", index)
		}
	case "openscap":
		var v string
		results, checks, v, err = ParseARF(res.Report)
		if v != "" {
			version = v
		}
	default:
		err = fmt.Errorf("Unknown tool %s", b.Source)
	}
	if err == nil {
		err = m.ensureToolChecks(ctx, b.Source, "server", checks)
	}
	if err != nil {
		_, _ = m.storeScan(ctx, assignment, jobID, b, server, b.Source, version, "", nil, nil, err)
		return err
	}
	_, err = m.storeScan(ctx, assignment, jobID, b, server, b.Source, version, res.SHA256, res.Report, results, nil)
	if err == nil {
		fmt.Fprintf(out, "%s on %s: %s\n", b.Name, server.Name, summarize(results))
	}
	return err
}

// ErrNoJobs means a cluster connection cannot run kube-bench as a Job.
var ErrNoJobs = errors.New("this cluster's connection cannot create Jobs")

// runKubeBench runs kube-bench as a Job where the cluster allows it, and
// on a node's agent otherwise (decision Q9).
func (m *Module) runKubeBench(ctx context.Context, cluster AssetInfo, b Benchmark, assignment, jobID string, out io.Writer) error {
	s, _ := m.Settings(ctx)
	var report []byte
	var err error
	tool := "kube-bench"
	if m.Cluster != nil {
		fmt.Fprintf(out, "Running kube-bench (%s) as a Job on %s.\n", s.KubeBenchImage, cluster.Name)
		report, err = m.Cluster.KubeBench(ctx, cluster.Environment, s.KubeBenchImage, out)
	} else {
		err = ErrNoJobs
	}
	if err != nil && m.Tool != nil {
		agent := ""
		if m.Cluster != nil {
			agent = m.Cluster.Agent(ctx, cluster.Environment)
		}
		if agent != "" {
			fmt.Fprintf(out, "kube-bench as a Job: %v. Trying the node's agent.\n", err)
			var res agentprotocol.ComplianceToolResult
			res, err = m.Tool(ctx, agent, agentprotocol.ComplianceToolRequest{Tool: "kube-bench", Timeout: 600})
			if err == nil && res.Error != "" {
				err = errors.New(res.Error)
			}
			report, tool = res.Report, "kube-bench (agent)"
		}
	}
	if err != nil {
		_, _ = m.storeScan(ctx, assignment, jobID, b, cluster, tool, "", "", nil, nil, err)
		return err
	}
	results, checks, version, err := ParseKubeBench(report)
	if err == nil {
		err = m.ensureToolChecks(ctx, "kube-bench", "k8s-cluster", checks)
	}
	if err != nil {
		_, _ = m.storeScan(ctx, assignment, jobID, b, cluster, tool, "", "", nil, nil, err)
		return err
	}
	_, err = m.storeScan(ctx, assignment, jobID, b, cluster, "kube-bench", version, digestOf(report), report, results, nil)
	if err == nil {
		fmt.Fprintf(out, "kube-bench on %s: %s\n", cluster.Name, summarize(results))
	}
	return err
}
