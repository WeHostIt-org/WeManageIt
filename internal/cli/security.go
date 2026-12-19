package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// secHit is a detection hit as GET /api/detections/hits returns it.
type secHit struct {
	ID            int64               `json:"id"`
	RuleName      string              `json:"ruleName"`
	Source        string              `json:"source"`
	Severity      string              `json:"severity"`
	Mitre         []string            `json:"mitre"`
	Server        string              `json:"server"`
	Group         map[string]string   `json:"group"`
	FirstAt       time.Time           `json:"firstAt"`
	LastAt        time.Time           `json:"lastAt"`
	Count         int                 `json:"count"`
	Open          bool                `json:"open"`
	FalsePositive bool                `json:"falsePositive"`
	Samples       []map[string]string `json:"samples"`
}

type secCase struct {
	ID           string   `json:"id"`
	Number       int64    `json:"number"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	Severity     string   `json:"severity"`
	Status       string   `json:"status"`
	AssigneeName string   `json:"assigneeName"`
	Overdue      string   `json:"overdue"`
	Tags         []string `json:"tags"`
	Mitre        []string `json:"mitre"`
	Servers      []struct {
		Name string `json:"name"`
	} `json:"servers"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// security reads Security analytics (hunt runs offline; see security_hunt.go): the detections overview, hits, rules,
// Cases, ATT&CK coverage, secret findings, the security digest and the
// retention. It changes nothing: what it prints is what the API gives the
// key's owner, of the Servers they can read, redacted as on the pages.
func (c *CLI) security(ctx context.Context, args []string) error {
	usage := errors.New("usage: wmi security overview [--json] | hits [--rule ID] [--severity S] [--server ID] [--status open|closed|false_positive] [--limit N] [--json] | hit ID [--json] | rules [--json] | cases [--status S] [--severity S] [--search TEXT] [--limit N] [--json] | case ID|NUMBER [--json] | coverage [--json] | secrets [--status open|resolved|false_positive|all] [--kind K] [--server ID] [--json] | digest [--days 7|30] [--format json|md|csv] | retention [--json] | hunt <path> [--format text|json|csv|html] [--out FILE] [--window 24h] [--detectors a,b|all]")
	if len(args) == 0 {
		return usage
	}
	if args[0] == "hunt" {
		return c.securityHunt(args[1:])
	}
	fs := flag.NewFlagSet("security", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	rule := fs.String("rule", "", "only this rule's hits")
	severity := fs.String("severity", "", "only this severity")
	server := fs.String("server", "", "only this Server's ID")
	status := fs.String("status", "", "only this status")
	kind := fs.String("kind", "", "secrets: only this kind")
	search := fs.String("search", "", "cases: words in the title, summary or tags")
	limit := fs.Int("limit", 0, "at most this many (500 at most)")
	days := fs.Int("days", 7, "digest: days covered, 7 or 30")
	format := fs.String("format", "", "digest: json, md or csv")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	if *limit < 0 || *limit > 500 {
		return errors.New("--limit is 1 to 500")
	}
	if *limit > 0 {
		q.Set("limit", strconv.Itoa(*limit))
	}
	switch args[0] {
	case "overview":
		return c.securityOverview(ctx, *asJSON)
	case "hits":
		set("rule", *rule)
		set("severity", *severity)
		set("server", *server)
		set("status", *status)
		var list []secHit
		if err = c.api(ctx, "GET", "/api/detections/hits?"+q.Encode(), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.printHits(list)
		return nil
	case "hit":
		if len(rest) != 1 {
			return errors.New("usage: wmi security hit ID [--json]")
		}
		if _, err := strconv.ParseInt(rest[0], 10, 64); err != nil {
			return errors.New("a hit's ID is a number")
		}
		var h secHit
		if err = c.api(ctx, "GET", "/api/detections/hits/"+rest[0], nil, &h); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(h)
		}
		c.printHits([]secHit{h})
		if len(h.Group) > 0 {
			fmt.Fprintln(c.Stdout, "\nGrouped by: "+pairs(h.Group))
		}
		for i, s := range h.Samples {
			if i == 0 {
				fmt.Fprintln(c.Stdout, "\nSamples:")
			}
			fmt.Fprintln(c.Stdout, "  "+pairs(s))
		}
		return nil
	case "rules":
		var list []struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			Severity string   `json:"severity"`
			State    string   `json:"state"`
			Mitre    []string `json:"mitre"`
			Hits24h  int      `json:"hits24h"`
			Hits7d   int      `json:"hits7d"`
			Error    string   `json:"lastError"`
			Ready    bool     `json:"available"`
		}
		if err = c.api(ctx, "GET", "/api/detections/rules", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, r := range list {
			state := r.State
			if !r.Ready {
				state += " (waiting for its source)"
			} else if r.Error != "" {
				state += " (failing: " + r.Error + ")"
			}
			rows = append(rows, []string{r.Name, r.Severity, state, dash(strings.Join(r.Mitre, ",")), strconv.Itoa(r.Hits24h), strconv.Itoa(r.Hits7d)})
		}
		c.table("RULE\tSEVERITY\tSTATE\tATT&CK\tHITS 24H\tHITS 7D", rows)
		return nil
	case "cases":
		set("status", *status)
		set("severity", *severity)
		set("q", *search)
		var list []secCase
		if err = c.api(ctx, "GET", "/api/cases?"+q.Encode(), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, k := range list {
			rows = append(rows, []string{"#" + strconv.FormatInt(k.Number, 10), k.Title, k.Severity, caseState(k), dash(k.AssigneeName), k.UpdatedAt.Local().Format("2006-01-02 15:04")})
		}
		c.table("CASE\tTITLE\tSEVERITY\tSTATUS\tASSIGNEE\tUPDATED", rows)
		return nil
	case "case":
		if len(rest) != 1 {
			return errors.New("usage: wmi security case ID|NUMBER [--json]")
		}
		ref := strings.TrimPrefix(rest[0], "#")
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/cases/"+url.PathEscape(ref), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var k secCase
		if err = json.Unmarshal(raw, &k); err != nil {
			return err
		}
		servers := []string{}
		for _, s := range k.Servers {
			servers = append(servers, s.Name)
		}
		fmt.Fprintf(c.Stdout, "Case #%d: %s\nSeverity: %s\nStatus: %s\nAssignee: %s\nServers: %s\nTags: %s\nATT&CK: %s\n",
			k.Number, k.Title, k.Severity, caseState(k), dash(k.AssigneeName), dash(strings.Join(servers, ", ")), dash(strings.Join(k.Tags, ", ")), dash(strings.Join(k.Mitre, ", ")))
		if k.Summary != "" {
			fmt.Fprintln(c.Stdout, "\n"+k.Summary)
		}
		return nil
	case "coverage":
		var v struct {
			Totals struct {
				Techniques int `json:"techniques"`
				Covered    int `json:"covered"`
				Drafted    int `json:"drafted"`
				Gaps       int `json:"gaps"`
				WithHits   int `json:"withHits"`
			} `json:"totals"`
			Tactics []struct {
				Name       string `json:"name"`
				Techniques []struct {
					ID     string `json:"id"`
					Name   string `json:"name"`
					Status string `json:"status"`
					Rules  []struct {
						Name string `json:"name"`
					} `json:"rules"`
				} `json:"techniques"`
			} `json:"tactics"`
		}
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/detections/coverage", nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		if err = json.Unmarshal(raw, &v); err != nil {
			return err
		}
		rows := [][]string{}
		for _, t := range v.Tactics {
			for _, x := range t.Techniques {
				names := []string{}
				for _, r := range x.Rules {
					names = append(names, r.Name)
				}
				rows = append(rows, []string{t.Name, x.ID, x.Name, dash(x.Status), dash(strings.Join(names, ", "))})
			}
		}
		c.table("TACTIC\tTECHNIQUE\tNAME\tCOVERAGE\tRULES", rows)
		fmt.Fprintf(c.Stdout, "\n%d of %d techniques covered, %d with rules not enabled, %d gaps, %d with hits in 30 days\n",
			v.Totals.Covered, v.Totals.Techniques, v.Totals.Drafted, v.Totals.Gaps, v.Totals.WithHits)
		return nil
	case "secrets":
		set("status", *status)
		set("kind", *kind)
		set("server", *server)
		var list []struct {
			ID        int64     `json:"id"`
			Server    string    `json:"server"`
			KindLabel string    `json:"kindLabel"`
			Origin    string    `json:"origin"`
			Excerpt   string    `json:"excerpt"`
			LastAt    time.Time `json:"lastAt"`
			Count     int       `json:"count"`
			Status    string    `json:"status"`
		}
		if err = c.api(ctx, "GET", "/api/secret-scanning/findings?"+q.Encode(), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, f := range list {
			rows = append(rows, []string{strconv.FormatInt(f.ID, 10), dash(f.Server), f.KindLabel, dash(f.Origin), strings.ReplaceAll(f.Status, "_", " "), strconv.Itoa(f.Count), f.LastAt.Local().Format("2006-01-02 15:04"), oneLine(f.Excerpt, 80)})
		}
		c.table("ID\tSERVER\tKIND\tWHERE\tSTATUS\tSEEN\tLAST\tLINE (MASKED)", rows)
		return nil
	case "digest":
		if *days != 7 && *days != 30 {
			return errors.New("--days is 7 or 30")
		}
		q.Set("days", strconv.Itoa(*days))
		switch *format {
		case "", "json":
			if !*asJSON && *format == "" {
				q.Set("format", "md")
			}
		case "md", "csv":
			q.Set("format", *format)
		default:
			return errors.New("--format is json, md or csv")
		}
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/security-reports/digest?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		if q.Get("format") == "" {
			return c.printJSON(raw)
		}
		_, err = c.Stdout.Write(raw)
		return err
	case "retention":
		var v struct {
			DetectionDays         int `json:"detectionDays"`
			FileChangeDays        int `json:"fileChangeDays"`
			SecretFindingDays     int `json:"secretFindingDays"`
			AssessmentHistoryDays int `json:"assessmentHistoryDays"`
			ReportDays            int `json:"reportDays"`
			EventDays             int `json:"eventDays"`
			FullAddressDays       int `json:"fullAddressDays"`
			CaseKeepClosedDays    int `json:"caseKeepClosedDays"`
		}
		if err = c.api(ctx, "GET", "/api/detections/retention", nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v)
		}
		follow := func(d int) string {
			if d == 0 {
				return fmt.Sprintf("as long as security events (%d days)", v.EventDays)
			}
			return fmt.Sprintf("%d days", d)
		}
		closed := "kept"
		if v.CaseKeepClosedDays > 0 {
			closed = fmt.Sprintf("%d days", v.CaseKeepClosedDays)
		}
		c.table("DATA\tKEPT", [][]string{
			{"Closed detection hits", follow(v.DetectionDays)},
			{"File changes", follow(v.FileChangeDays)},
			{"Closed secret findings", follow(v.SecretFindingDays)},
			{"Daily assessment scores", fmt.Sprintf("%d days", v.AssessmentHistoryDays)},
			{"Sent security reports", fmt.Sprintf("%d days", v.ReportDays)},
			{"Closed Cases (Case settings)", closed},
			{"Full addresses (firewall settings)", fmt.Sprintf("%d days", v.FullAddressDays)},
		})
		return nil
	}
	return usage
}

func (c *CLI) securityOverview(ctx context.Context, asJSON bool) error {
	var v struct {
		Rules struct {
			Enabled  int `json:"enabled"`
			Tuned    int `json:"tuned"`
			Draft    int `json:"draft"`
			Disabled int `json:"disabled"`
			Failing  int `json:"failing"`
		} `json:"rules"`
		Hits24h    int `json:"hits24h"`
		Open       int `json:"open"`
		FP7d       int `json:"falsePositives7d"`
		BySeverity []struct {
			Severity string `json:"severity"`
			Hits     int    `json:"hits"`
		} `json:"bySeverity"`
		Recent []secHit `json:"recent"`
	}
	var raw json.RawMessage
	if err := c.api(ctx, "GET", "/api/detections", nil, &raw); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(raw)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	sev := []string{}
	for _, s := range v.BySeverity {
		sev = append(sev, fmt.Sprintf("%s %d", s.Severity, s.Hits))
	}
	fmt.Fprintf(c.Stdout, "Rules: %d enabled, %d tuned, %d draft, %d disabled, %d failing\nHits in 24 hours: %d (%s)\nOpen hits: %d\nFalse positives in 7 days: %d\n\n",
		v.Rules.Enabled, v.Rules.Tuned, v.Rules.Draft, v.Rules.Disabled, v.Rules.Failing, v.Hits24h, dash(strings.Join(sev, ", ")), v.Open, v.FP7d)
	c.printHits(v.Recent)
	return nil
}

func (c *CLI) printHits(list []secHit) {
	rows := [][]string{}
	for _, h := range list {
		state := "closed"
		if h.FalsePositive {
			state = "false positive"
		} else if h.Open {
			state = "open"
		}
		rows = append(rows, []string{strconv.FormatInt(h.ID, 10), h.LastAt.Local().Format("2006-01-02 15:04"), h.RuleName, h.Severity, dash(h.Server), state, strconv.Itoa(h.Count), dash(strings.Join(h.Mitre, ","))})
	}
	c.table("ID\tLAST\tRULE\tSEVERITY\tSERVER\tSTATE\tCOUNT\tATT&CK", rows)
}

func caseState(k secCase) string {
	if k.Overdue != "" {
		return k.Status + " (overdue: " + k.Overdue + ")"
	}
	return k.Status
}

// pairs prints a map as key=value, sorted by key.
func pairs(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+oneLine(m[k], 120))
	}
	return strings.Join(out, " ")
}

// oneLine keeps a value on one line of at most n runes.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
