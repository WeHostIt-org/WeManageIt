package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FW8: investigations, hunts and reports. All of it reads; nothing here
// changes a Server.

type fwCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

func counts(list []fwCount) string {
	if len(list) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(list))
	for _, c := range list {
		parts = append(parts, c.Name+" "+strconv.FormatInt(c.Count, 10))
	}
	return strings.Join(parts, ", ")
}

func (c *CLI) firewallIP(ctx context.Context, address string, asJSON bool) error {
	var raw json.RawMessage
	if err := c.api(ctx, "GET", "/api/firewall/investigate/address?"+url.Values{"address": {address}}.Encode(), nil, &raw); err != nil {
		return err
	}
	if asJSON {
		_, err := c.Stdout.Write(append(raw, '\n'))
		return err
	}
	var v struct {
		Query     string     `json:"query"`
		Geo       string     `json:"geo"`
		ASN       int64      `json:"asn"`
		ASOrg     string     `json:"asOrg"`
		Names     []string   `json:"names"`
		FirstSeen *time.Time `json:"firstSeen"`
		LastSeen  *time.Time `json:"lastSeen"`
		Events    int64      `json:"events"`
		BySource  []fwCount  `json:"bySource"`
		Rules     []fwCount  `json:"rules"`
		Servers   []struct {
			Server string `json:"server"`
			Events int64  `json:"events"`
		} `json:"servers"`
		Blocks []struct {
			Address string   `json:"address"`
			Sources []string `json:"sources"`
			Servers int      `json:"servers"`
		} `json:"blocks"`
		FeedHits []struct {
			Feed   string `json:"feed"`
			Action string `json:"action"`
		} `json:"feedHits"`
		Alerts    []struct{} `json:"alerts"`
		Truncated int64      `json:"truncated"`
		Protected *bool      `json:"protected"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	seen := "never"
	if v.FirstSeen != nil && v.LastSeen != nil {
		seen = v.FirstSeen.Local().Format("2006-01-02 15:04") + " to " + v.LastSeen.Local().Format("2006-01-02 15:04")
	}
	as := "-"
	if v.ASN > 0 {
		as = fmt.Sprintf("AS%d %s", v.ASN, v.ASOrg)
	}
	servers := []string{}
	for _, s := range v.Servers {
		servers = append(servers, fmt.Sprintf("%s %d", s.Server, s.Events))
	}
	feeds := []string{}
	for _, f := range v.FeedHits {
		feeds = append(feeds, f.Feed+" ("+f.Action+")")
	}
	rows := [][]string{
		{"Address", v.Query}, {"Country", dash(v.Geo)}, {"Network", as}, {"Names", dash(strings.Join(v.Names, ", "))},
		{"Seen", seen}, {"Events", strconv.FormatInt(v.Events, 10)}, {"By source", counts(v.BySource)}, {"Rules", counts(v.Rules)},
		{"Servers", dash(strings.Join(servers, ", "))}, {"Blocked now", strconv.Itoa(len(v.Blocks))}, {"Threat feeds", dash(strings.Join(feeds, ", "))},
		{"IDS alerts", strconv.Itoa(len(v.Alerts))},
	}
	if v.Truncated > 0 {
		rows = append(rows, []string{"Older events", fmt.Sprintf("%d (kept as the network only)", v.Truncated)})
	}
	if v.Protected != nil {
		rows = append(rows, []string{"Protected", strconv.FormatBool(*v.Protected)})
	}
	c.table("FIELD\tVALUE", rows)
	return nil
}

func (c *CLI) firewallHost(ctx context.Context, server string, asJSON bool) error {
	id, err := c.resolveFirewallServer(ctx, server)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := c.api(ctx, "GET", "/api/environments/"+url.PathEscape(id)+"/firewall/investigation", nil, &raw); err != nil {
		return err
	}
	if asJSON {
		_, err := c.Stdout.Write(append(raw, '\n'))
		return err
	}
	var v struct {
		Server      string `json:"server"`
		State       string `json:"state"`
		Controlling string `json:"controlling"`
		Rules       int    `json:"rules"`
		RuleSet     string `json:"ruleSet"`
		Drift       string `json:"drift"`
		Findings    []struct {
			Severity string `json:"severity"`
			Title    string `json:"title"`
		} `json:"findings"`
		Events24h  int64     `json:"events24h"`
		Blocked24h int64     `json:"blocked24h"`
		BySource   []fwCount `json:"bySource"`
		Attackers  []struct {
			Address string `json:"address"`
			Events  int64  `json:"events"`
		} `json:"attackers"`
		Blocks     int       `json:"blocks"`
		Alerts24h  int64     `json:"alerts24h"`
		Signatures []fwCount `json:"signatures"`
		Responses  int64     `json:"responses"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	top := []string{}
	for _, a := range v.Attackers {
		top = append(top, fmt.Sprintf("%s %d", a.Address, a.Events))
	}
	findings := []string{}
	for _, f := range v.Findings {
		findings = append(findings, f.Severity+": "+f.Title)
	}
	rs := dash(v.RuleSet)
	if v.RuleSet != "" && v.Drift != "" {
		rs += " (" + v.Drift + ")"
	}
	c.table("FIELD\tVALUE", [][]string{
		{"Server", v.Server}, {"Firewall", dash(v.State) + " " + dash(v.Controlling) + fmt.Sprintf(", %d rules", v.Rules)}, {"Rule set", rs},
		{"Open findings", dash(strings.Join(findings, "; "))}, {"Events 24h", fmt.Sprintf("%d (%d blocked)", v.Events24h, v.Blocked24h)},
		{"By source", counts(v.BySource)}, {"Top attackers", dash(strings.Join(top, ", "))}, {"Blocked addresses", strconv.Itoa(v.Blocks)},
		{"IDS alerts 24h", strconv.FormatInt(v.Alerts24h, 10)}, {"Top signatures", counts(v.Signatures)}, {"Active bans", strconv.FormatInt(v.Responses, 10)},
	})
	return nil
}

func (c *CLI) firewallAttackers(ctx context.Context, hours int, asJSON bool) error {
	if hours != 1 && hours != 24 && hours != 168 {
		return errors.New("--hours is 1, 24 or 168")
	}
	var list []struct {
		Address  string    `json:"address"`
		Events   int64     `json:"events"`
		Servers  int       `json:"servers"`
		Sources  []string  `json:"sources"`
		LastSeen time.Time `json:"lastSeen"`
		Geo      string    `json:"geo"`
		ASOrg    string    `json:"asOrg"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/attackers?hours="+strconv.Itoa(hours), nil, &list); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, a := range list {
		rows = append(rows, []string{a.Address, strconv.FormatInt(a.Events, 10), strconv.Itoa(a.Servers), strings.Join(a.Sources, ","), dash(a.Geo), dash(a.ASOrg), a.LastSeen.Local().Format("2006-01-02 15:04")})
	}
	c.table("ADDRESS\tEVENTS\tSERVERS\tSOURCES\tCOUNTRY\tNETWORK\tLAST SEEN", rows)
	return nil
}

type huntFlags struct {
	sources, actions, address, server, rule, format string
	port, hours                                     int
}

func (c *CLI) firewallHunt(ctx context.Context, f huntFlags) error {
	if f.format != "" && f.format != "csv" && f.format != "json" {
		return errors.New("--format is csv or json")
	}
	q := url.Values{"hours": {strconv.Itoa(f.hours)}}
	for k, v := range map[string]string{"sources": f.sources, "actions": f.actions, "address": f.address, "rule": f.rule, "format": f.format} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.port > 0 {
		q.Set("port", strconv.Itoa(f.port))
	}
	if f.server != "" {
		id, err := c.resolveFirewallServer(ctx, f.server)
		if err != nil {
			return err
		}
		q.Set("server", id)
	}
	if f.format != "" {
		var raw json.RawMessage
		if err := c.api(ctx, "GET", "/api/firewall/hunt?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		_, err := c.Stdout.Write(raw)
		return err
	}
	q.Set("limit", "200")
	var v struct {
		Events []fwEvent `json:"events"`
		More   bool      `json:"more"`
		Total  int64     `json:"total"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/hunt?"+q.Encode(), nil, &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, e := range v.Events {
		port := ""
		if e.Port > 0 {
			port = strconv.Itoa(e.Port)
		}
		rows = append(rows, []string{e.At.Local().Format("2006-01-02 15:04:05"), e.Source, e.Action, dash(e.SrcIP), dash(port), dash(e.Rule), dash(e.Server)})
	}
	c.table("TIME\tSOURCE\tACTION\tADDRESS\tPORT\tRULE\tSERVER", rows)
	fmt.Fprintf(c.Stdout, "%d events match", v.Total)
	if v.More {
		fmt.Fprint(c.Stdout, "; the first 200 are shown (use --format csv for up to 10,000)")
	}
	fmt.Fprintln(c.Stdout)
	return nil
}

type fwHunt struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Shared bool   `json:"shared"`
	Owner  string `json:"owner"`
	Query  struct {
		Sources []string `json:"sources"`
		Address string   `json:"address"`
		Port    int      `json:"port"`
		Hours   int      `json:"hours"`
	} `json:"query"`
}

func (c *CLI) firewallHunts(ctx context.Context, asJSON bool) error {
	var list []fwHunt
	if err := c.api(ctx, "GET", "/api/firewall/hunts", nil, &list); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, h := range list {
		shared := "no"
		if h.Shared {
			shared = "yes"
		}
		rows = append(rows, []string{h.Name, shared, h.Owner, dash(strings.Join(h.Query.Sources, ",")), dash(h.Query.Address), strconv.Itoa(h.Query.Hours) + "h"})
	}
	c.table("NAME\tSHARED\tOWNER\tSOURCES\tADDRESS\tPERIOD", rows)
	return nil
}

func (c *CLI) firewallReport(ctx context.Context, kind string, days int, hunt, format, out string) error {
	if !slices.Contains([]string{"attacks", "exposure", "bans", "hunt"}, kind) {
		return errors.New("reports are attacks, exposure, bans or hunt")
	}
	if !slices.Contains([]string{"", "json", "csv", "html", "pdf"}, format) {
		return errors.New("--format is json, csv, html or pdf")
	}
	q := url.Values{"days": {strconv.Itoa(days)}}
	if format != "" {
		q.Set("format", format)
	}
	if kind == "hunt" {
		if hunt == "" {
			return errors.New("give the saved hunt with --hunt")
		}
		var list []fwHunt
		if err := c.api(ctx, "GET", "/api/firewall/hunts", nil, &list); err != nil {
			return err
		}
		id := ""
		for _, h := range list {
			if h.ID == hunt || strings.EqualFold(h.Name, hunt) {
				id = h.ID
				break
			}
		}
		if id == "" {
			return errors.New("no saved hunt " + hunt)
		}
		q.Set("hunt", id)
	}
	var raw json.RawMessage
	if err := c.api(ctx, "GET", "/api/firewall/reports/"+kind+"?"+q.Encode(), nil, &raw); err != nil {
		return err
	}
	if out != "" {
		if err := os.WriteFile(out, raw, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Saved %s (%d bytes)\n", out, len(raw))
		return nil
	}
	if format == "pdf" {
		return errors.New("give --out FILE for a PDF")
	}
	if format != "" {
		_, err := c.Stdout.Write(raw)
		return err
	}
	var rep struct {
		Title   string `json:"title"`
		Scope   string `json:"scope"`
		Summary []struct {
			Label string `json:"label"`
			Value string `json:"value"`
		} `json:"summary"`
		Tables []struct {
			Name string     `json:"name"`
			Rows [][]string `json:"rows"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		return err
	}
	rows := [][]string{{"Report", rep.Title}, {"Scope", rep.Scope}}
	for _, f := range rep.Summary {
		rows = append(rows, []string{f.Label, f.Value})
	}
	for _, t := range rep.Tables {
		rows = append(rows, []string{t.Name, fmt.Sprintf("%d rows", len(t.Rows))})
	}
	c.table("FIELD\tVALUE", rows)
	return nil
}

func (c *CLI) firewallReports(ctx context.Context, asJSON bool) error {
	var v struct {
		Schedules []struct {
			Name      string    `json:"name"`
			Kind      string    `json:"kind"`
			Cadence   string    `json:"cadence"`
			Enabled   bool      `json:"enabled"`
			Owner     string    `json:"owner"`
			NextAt    time.Time `json:"nextAt"`
			LastState string    `json:"lastState"`
		} `json:"schedules"`
		Runs []struct {
			ID        string    `json:"id"`
			Title     string    `json:"title"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"runs"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/reports", nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v)
	}
	rows := [][]string{}
	for _, s := range v.Schedules {
		next := s.NextAt.Local().Format("2006-01-02 15:04")
		if !s.Enabled {
			next = "paused"
		}
		rows = append(rows, []string{s.Name, s.Kind, s.Cadence, s.Owner, next, dash(s.LastState)})
	}
	c.table("SCHEDULE\tKIND\tCADENCE\tOWNER\tNEXT\tLAST", rows)
	return nil
}
