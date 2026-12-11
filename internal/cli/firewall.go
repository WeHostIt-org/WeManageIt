package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// fwServer is a Server on GET /api/firewall.
type fwServer struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	Message       string     `json:"message"`
	Controlling   string     `json:"controlling"`
	Rules         int        `json:"rules"`
	Conflicts     []string   `json:"conflicts"`
	CheckedAt     *time.Time `json:"checkedAt"`
	StaleReason   string     `json:"staleReason"`
}

type fwEvent struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Source string    `json:"source"`
	Action string    `json:"action"`
	SrcIP  string    `json:"srcIp"`
	Port   int       `json:"port"`
	Proto  string    `json:"proto"`
	Rule   string    `json:"rule"`
	Server string    `json:"server"`
	Weight int       `json:"weight"`
}

type fwOverview struct {
	Servers []fwServer `json:"servers"`
	Recent  []fwEvent  `json:"recent"`
}

// firewall reads Firewall Management: status, blocks, watch, traffic,
// exposure, findings, rule sets and rule changes. It changes nothing on
// any Server: changes are previewed and confirmed on the Firewall page.
func (c *CLI) firewall(ctx context.Context, args []string) error {
	usage := errors.New("usage: wmi firewall status [--json] | blocks [address|range] [--source S] [--json] | watch [--server NAME] [--interval 1-5] | traffic [--server NAME] [--hours 1|24|168] [--json] | exposure [--server NAME] [--json] | findings [--server NAME] [--status S] [--json] | rulesets [--json] | changes [--server NAME] [--json] | feeds [--json] | responses [--rule NAME] [--json] | ids [--server NAME] [--hours 1|24|168] [--json] | ip ADDRESS|RANGE [--json] | host NAME [--json] | attackers [--hours 1|24|168] [--json] | hunt [--source S,..] [--action A,..] [--address A] [--port N] [--server NAME] [--rule TEXT] [--hours 1|24|168|720] [--format csv|json] | hunts [--json] | report attacks|exposure|bans|hunt [--days 1|7|30|90|365] [--hunt NAME] [--format json|csv|html|pdf] [--out FILE] | reports [--json]")
	if len(args) == 0 {
		return usage
	}
	fs := flag.NewFlagSet("firewall", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	source := fs.String("source", "", "only this source")
	server := fs.String("server", "", "only this Server (name or ID)")
	interval := fs.Int("interval", 2, "seconds between reads, 1-5")
	hours := fs.Int("hours", 1, "traffic period in hours: 1, 24 or 168")
	status := fs.String("status", "active", "findings: active, open, acknowledged, suppressed or resolved")
	rule := fs.String("rule", "", "responses: only this active response rule (name); hunt: part of the rule")
	action := fs.String("action", "", "hunt: only these actions, comma-separated")
	address := fs.String("address", "", "hunt: an address or range")
	port := fs.Int("port", 0, "hunt: only this port")
	days := fs.Int("days", 7, "report period in days: 1, 7, 30, 90 or 365")
	hunt := fs.String("hunt", "", "report: the saved hunt (name or ID)")
	format := fs.String("format", "", "hunt: csv or json; report: json, csv, html or pdf")
	out := fs.String("out", "", "report: write it to this file")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	now := time.Now()
	switch args[0] {
	case "status":
		var o fwOverview
		if err = c.api(ctx, "GET", "/api/firewall", nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o.Servers)
		}
		c.printServers(o.Servers, now)
		return nil
	case "blocks":
		q := url.Values{}
		if len(rest) > 0 {
			q.Set("q", rest[0])
		}
		if *source != "" {
			q.Set("source", *source)
		}
		var v struct {
			Blocks []struct {
				Address string   `json:"address"`
				Sources []string `json:"sources"`
				Servers int      `json:"servers"`
				Geo     string   `json:"geo"`
			} `json:"blocks"`
			More bool `json:"more"`
		}
		if err = c.api(ctx, "GET", "/api/firewall/blocks?"+q.Encode(), nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v.Blocks)
		}
		rows := [][]string{}
		for _, b := range v.Blocks {
			rows = append(rows, []string{b.Address, strings.Join(b.Sources, ","), strconv.Itoa(b.Servers), dash(b.Geo)})
		}
		c.table("ADDRESS\tSOURCES\tSERVERS\tCOUNTRY", rows)
		if v.More {
			fmt.Fprintln(c.Stdout, "More exist; search for an address or range to narrow the list.")
		}
		return nil
	case "watch":
		if *interval < 1 || *interval > 5 {
			return errors.New("--interval is 1 to 5 seconds")
		}
		return c.watchFirewall(ctx, *server, time.Duration(*interval)*time.Second)
	case "traffic":
		return c.firewallTraffic(ctx, *server, *hours, *asJSON)
	case "exposure":
		return c.firewallExposure(ctx, *server, *asJSON)
	case "findings":
		return c.firewallFindings(ctx, *server, *status, *asJSON)
	case "rulesets":
		return c.firewallRuleSets(ctx, *asJSON)
	case "changes":
		return c.firewallChanges(ctx, *server, *asJSON)
	case "feeds":
		return c.firewallFeeds(ctx, *asJSON)
	case "responses":
		return c.firewallResponses(ctx, *rule, *asJSON)
	case "ids":
		h := *hours
		if h == 1 && !hoursSet(fs) {
			h = 24
		}
		return c.firewallIDS(ctx, *server, h, *asJSON)
	case "ip":
		if len(rest) != 1 {
			return usage
		}
		return c.firewallIP(ctx, rest[0], *asJSON)
	case "host":
		if len(rest) != 1 {
			return usage
		}
		return c.firewallHost(ctx, rest[0], *asJSON)
	case "attackers":
		h := *hours
		if !hoursSet(fs) {
			h = 24
		}
		return c.firewallAttackers(ctx, h, *asJSON)
	case "hunt":
		h := *hours
		if !hoursSet(fs) {
			h = 24
		}
		return c.firewallHunt(ctx, huntFlags{sources: *source, actions: *action, address: *address, port: *port, server: *server, rule: *rule, hours: h, format: *format})
	case "hunts":
		return c.firewallHunts(ctx, *asJSON)
	case "report":
		if len(rest) != 1 {
			return usage
		}
		return c.firewallReport(ctx, rest[0], *days, *hunt, *format, *out)
	case "reports":
		return c.firewallReports(ctx, *asJSON)
	}
	return usage
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (c *CLI) printServers(list []fwServer, now time.Time) {
	rows := [][]string{}
	for _, s := range list {
		age := "never"
		if s.CheckedAt != nil {
			age = now.Sub(*s.CheckedAt).Round(time.Second).String() + " ago"
		}
		state := s.State
		if s.Message != "" && s.State != "ok" {
			state += ": " + s.Message
		}
		if len(s.Conflicts) > 0 {
			state += fmt.Sprintf(" (%d conflicts)", len(s.Conflicts))
		}
		rows = append(rows, []string{s.Name, state, dash(s.Controlling), strconv.Itoa(s.Rules), age})
	}
	c.table("SERVER\tSTATE\tCONTROLLING\tRULES\tREAD", rows)
}

// watchFirewall reads the firewall every interval, asking Core to keep it
// within that age, and prints new events as they arrive, until ctx ends.
func (c *CLI) watchFirewall(ctx context.Context, server string, interval time.Duration) error {
	var last int64 = -1
	env := ""
	secs := strconv.Itoa(int(interval / time.Second))
	for {
		var o fwOverview
		if err := c.api(ctx, "GET", "/api/firewall?live=1&max="+secs, nil, &o); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if server != "" && env == "" {
			for _, s := range o.Servers {
				if s.Name == server || s.EnvironmentID == server {
					env = s.EnvironmentID
				}
			}
			if env == "" {
				return fmt.Errorf("no Server %q has its firewall read", server)
			}
		}
		path := "/api/firewall/events?limit=200"
		if env != "" {
			path += "&environment=" + url.QueryEscape(env)
		}
		var events []fwEvent
		if err := c.api(ctx, "GET", path, nil, &events); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if last < 0 {
			for _, s := range o.Servers {
				if env == "" || s.EnvironmentID == env {
					c.printServers([]fwServer{s}, time.Now())
				}
			}
			last = 0
			if len(events) > 0 {
				last = events[0].ID
			}
		} else {
			for i := len(events) - 1; i >= 0; i-- {
				e := events[i]
				if e.ID <= last {
					continue
				}
				port := ""
				if e.Port > 0 {
					port = fmt.Sprintf(" port %d/%s", e.Port, strings.ToLower(e.Proto))
				}
				weight := ""
				if e.Weight > 1 {
					weight = fmt.Sprintf(" (x%d)", e.Weight)
				}
				fmt.Fprintf(c.Stdout, "%s  %s  %s  %s %s%s%s  %s\n", e.At.Local().Format("15:04:05"), dash(e.Server), e.Source, e.Action, dash(e.SrcIP), port, weight, e.Rule)
				last = e.ID
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

type fwFlowCount struct {
	BytesIn     int64 `json:"bytesIn"`
	BytesOut    int64 `json:"bytesOut"`
	Connections int64 `json:"connections"`
}

type fwTraffic struct {
	Servers []struct {
		EnvironmentID string      `json:"environmentId"`
		Name          string      `json:"name"`
		State         string      `json:"state"`
		Message       string      `json:"message"`
		StaleReason   string      `json:"staleReason"`
		Totals        fwFlowCount `json:"totals"`
	} `json:"servers"`
	Totals  fwFlowCount `json:"totals"`
	Remotes int         `json:"remotes"`
	Talkers []struct {
		fwFlowCount
		Address string   `json:"address"`
		Names   []string `json:"names"`
		Geo     string   `json:"geo"`
		Ports   []int    `json:"ports"`
	} `json:"talkers"`
}

// firewallTraffic prints traffic over the last hours: totals per Server and
// the top talkers. server is a name or ID.
func (c *CLI) firewallTraffic(ctx context.Context, server string, hours int, asJSON bool) error {
	if hours != 1 && hours != 24 && hours != 168 {
		return errors.New("--hours is 1, 24 or 168")
	}
	q := url.Values{"hours": {strconv.Itoa(hours)}}
	var v fwTraffic
	if server != "" {
		if err := c.api(ctx, "GET", "/api/firewall/traffic?"+q.Encode(), nil, &v); err != nil {
			return err
		}
		env := ""
		for _, s := range v.Servers {
			if s.Name == server || s.EnvironmentID == server {
				env = s.EnvironmentID
			}
		}
		if env == "" {
			return fmt.Errorf("no Server %q can be sampled", server)
		}
		q.Set("server", env)
	}
	if err := c.api(ctx, "GET", "/api/firewall/traffic?"+q.Encode(), nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v)
	}
	rows := [][]string{}
	for _, s := range v.Servers {
		state := s.State
		if s.State == "off" {
			state = "not collected"
		} else if s.Message != "" && s.State != "ok" {
			state += ": " + s.Message
		}
		rows = append(rows, []string{s.Name, state, size(s.Totals.BytesIn), size(s.Totals.BytesOut)})
	}
	c.table("SERVER\tSTATE\tRECEIVED\tSENT", rows)
	fmt.Fprintf(c.Stdout, "\n%s received, %s sent, %d new connections, %d remote addresses\n\n", size(v.Totals.BytesIn), size(v.Totals.BytesOut), v.Totals.Connections, v.Remotes)
	rows = [][]string{}
	for _, t := range v.Talkers {
		ports := []string{}
		for _, p := range t.Ports {
			ports = append(ports, strconv.Itoa(p))
		}
		rows = append(rows, []string{t.Address, dash(strings.Join(t.Names, ",")), dash(t.Geo), dash(strings.Join(ports, ",")), size(t.BytesIn), size(t.BytesOut)})
	}
	c.table("REMOTE\tNAMES\tCOUNTRY\tPORTS\tRECEIVED\tSENT", rows)
	return nil
}

// size words a byte count in binary units.
func size(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

type fwExposure struct {
	Servers []struct {
		EnvironmentID string `json:"environmentId"`
		Name          string `json:"name"`
		State         string `json:"state"`
		Message       string `json:"message"`
		Addresses     []struct {
			Address string   `json:"address"`
			Proofs  []string `json:"proofs"`
		} `json:"addresses"`
		Ports []struct {
			Proto     string   `json:"proto"`
			Port      int      `json:"port"`
			Binds     []string `json:"binds"`
			Process   string   `json:"process"`
			Container string   `json:"container"`
			Observed  []string `json:"observed"`
			Declared  []string `json:"declared"`
			Status    string   `json:"status"`
			Scan      string   `json:"scan"`
		} `json:"ports"`
	} `json:"servers"`
	Open int `json:"open"`
	High int `json:"high"`
}

// exposureStatus words a port's status as the page does.
var exposureStatus = map[string]string{"both": "Declared and observed", "observed": "Observed only", "declared": "Declared only"}

// firewallExposure prints each Server's verified addresses and its ports,
// declared against observed. server is a name or ID.
func (c *CLI) firewallExposure(ctx context.Context, server string, asJSON bool) error {
	var v fwExposure
	if err := c.api(ctx, "GET", "/api/firewall/exposure", nil, &v); err != nil {
		return err
	}
	if server != "" {
		kept := v.Servers[:0]
		for _, s := range v.Servers {
			if s.Name == server || s.EnvironmentID == server {
				kept = append(kept, s)
			}
		}
		if len(kept) == 0 {
			return fmt.Errorf("no Server %q is on the exposure map", server)
		}
		v.Servers = kept
	}
	if asJSON {
		return c.printJSON(v)
	}
	for i, s := range v.Servers {
		if i > 0 {
			fmt.Fprintln(c.Stdout)
		}
		addrs := []string{}
		for _, a := range s.Addresses {
			addrs = append(addrs, a.Address+" ("+strings.Join(a.Proofs, ", ")+")")
		}
		fmt.Fprintf(c.Stdout, "%s: %s\nVerified addresses: %s\n", s.Name, s.State, dash(strings.Join(addrs, ", ")))
		rows := [][]string{}
		for _, p := range s.Ports {
			who := p.Process
			if p.Container != "" {
				who = p.Container
			}
			rows = append(rows, []string{strconv.Itoa(p.Port) + "/" + p.Proto, dash(strings.Join(p.Binds, ",")), dash(who), exposureStatus[p.Status], dash(strings.Join(p.Observed, ", ")), dash(strings.Join(p.Declared, ", ")), dash(p.Scan)})
		}
		c.table("PORT\tBOUND TO\tPROCESS\tSTATUS\tOBSERVED\tDECLARED\tFROM OUTSIDE", rows)
	}
	fmt.Fprintf(c.Stdout, "\n%d open findings, %d high\n", v.Open, v.High)
	return nil
}

// firewallFindings lists exposure findings.
func (c *CLI) firewallFindings(ctx context.Context, server, status string, asJSON bool) error {
	q := url.Values{"status": {status}}
	if server != "" {
		var v fwExposure
		if err := c.api(ctx, "GET", "/api/firewall/exposure", nil, &v); err != nil {
			return err
		}
		for _, s := range v.Servers {
			if s.Name == server || s.EnvironmentID == server {
				q.Set("server", s.EnvironmentID)
			}
		}
		if q.Get("server") == "" {
			return fmt.Errorf("no Server %q is on the exposure map", server)
		}
	}
	var list []struct {
		Server    string     `json:"server"`
		Kind      string     `json:"kind"`
		Key       string     `json:"key"`
		Severity  string     `json:"severity"`
		Title     string     `json:"title"`
		Status    string     `json:"status"`
		OwnerName string     `json:"ownerName"`
		Until     *time.Time `json:"until"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/exposure/findings?"+q.Encode(), nil, &list); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, f := range list {
		until := ""
		if f.Until != nil {
			until = f.Until.Local().Format("2006-01-02")
		}
		rows = append(rows, []string{f.Server, f.Severity, f.Title, f.Key, f.Status, dash(f.OwnerName), dash(until)})
	}
	c.table("SERVER\tSEVERITY\tFINDING\tWHAT\tSTATUS\tOWNER\tUNTIL", rows)
	return nil
}

// firewallRuleSets prints rule sets with their Servers and drift.
func (c *CLI) firewallRuleSets(ctx context.Context, asJSON bool) error {
	var list []struct {
		Name    string `json:"name"`
		Version int    `json:"version"`
		Rules   []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"rules"`
		Servers []struct {
			Name  string `json:"name"`
			Drift string `json:"drift"`
		} `json:"servers"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/rulesets", nil, &list); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, s := range list {
		servers := []string{}
		for _, sv := range s.Servers {
			servers = append(servers, sv.Name+" ("+strings.ReplaceAll(dash(sv.Drift), "_", " ")+")")
		}
		rows = append(rows, []string{s.Name, strconv.Itoa(s.Version), strconv.Itoa(len(s.Rules)), dash(strings.Join(servers, ", "))})
	}
	c.table("RULE SET\tVERSION\tRULES\tSERVERS", rows)
	return nil
}

// firewallChanges prints recent rule changes, newest first.
func (c *CLI) firewallChanges(ctx context.Context, server string, asJSON bool) error {
	q := url.Values{}
	if server != "" {
		id, err := c.resolveFirewallServer(ctx, server)
		if err != nil {
			return err
		}
		q.Set("server", id)
	}
	var list []struct {
		Server      string    `json:"server"`
		Kind        string    `json:"kind"`
		RuleSetName string    `json:"ruleSetName"`
		State       string    `json:"state"`
		Message     string    `json:"message"`
		RequestedBy string    `json:"requestedByName"`
		CreatedAt   time.Time `json:"createdAt"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/changes?"+q.Encode(), nil, &list); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, ch := range list {
		what := ch.RuleSetName
		if ch.Kind == "remove" {
			what = "remove table"
		}
		state := strings.ReplaceAll(ch.State, "_", " ")
		if ch.Message != "" {
			state += ": " + ch.Message
		}
		rows = append(rows, []string{ch.CreatedAt.Local().Format("2006-01-02 15:04"), ch.Server, dash(what), state, ch.RequestedBy})
	}
	c.table("WHEN\tSERVER\tCHANGE\tSTATE\tBY", rows)
	return nil
}

// firewallFeeds prints threat intel feeds and their state.
func (c *CLI) firewallFeeds(ctx context.Context, asJSON bool) error {
	var v struct {
		Feeds []struct {
			Name       string     `json:"name"`
			Kind       string     `json:"kind"`
			Enabled    bool       `json:"enabled"`
			Action     string     `json:"action"`
			Confidence int        `json:"confidence"`
			State      string     `json:"state"`
			Message    string     `json:"message"`
			Entries    int        `json:"entries"`
			Matched24h int64      `json:"matched24h"`
			SyncedAt   *time.Time `json:"syncedAt"`
		} `json:"feeds"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/threat-intel", nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v.Feeds)
	}
	rows := [][]string{}
	for _, f := range v.Feeds {
		on, synced := "off", "-"
		if f.Enabled {
			on = "on"
		}
		if f.SyncedAt != nil {
			synced = f.SyncedAt.Local().Format("2006-01-02 15:04")
		}
		state := strings.ReplaceAll(dash(f.State), "_", " ")
		if f.Message != "" {
			state += ": " + f.Message
		}
		rows = append(rows, []string{f.Name, strings.ReplaceAll(f.Kind, "_", " "), on, f.Action, strconv.Itoa(f.Confidence), strconv.Itoa(f.Entries), strconv.FormatInt(f.Matched24h, 10), synced, state})
	}
	c.table("FEED\tKIND\tENABLED\tACTION\tCONFIDENCE\tENTRIES\tMATCHED 24H\tSYNCED\tSTATE", rows)
	return nil
}

// firewallResponses prints active response rules and recent responses.
func (c *CLI) firewallResponses(ctx context.Context, rule string, asJSON bool) error {
	type ruleRow struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Mode       string `json:"mode"`
		Text       string `json:"text"`
		Bans24h    int    `json:"bans24h"`
		DryRuns24h int    `json:"dryRuns24h"`
		Message    string `json:"message"`
	}
	var v struct {
		On        bool      `json:"on"`
		Rules     []ruleRow `json:"rules"`
		Responses []struct {
			RuleName  string    `json:"ruleName"`
			Address   string    `json:"address"`
			State     string    `json:"state"`
			Events    int64     `json:"events"`
			Message   string    `json:"message"`
			CreatedAt time.Time `json:"createdAt"`
			ExpiresAt time.Time `json:"expiresAt"`
		} `json:"responses"`
	}
	path := "/api/firewall/response"
	if rule != "" {
		if err := c.api(ctx, "GET", path, nil, &v); err != nil {
			return err
		}
		id := ""
		for _, r := range v.Rules {
			if strings.EqualFold(r.Name, rule) || r.ID == rule {
				id = r.ID
			}
		}
		if id == "" {
			return fmt.Errorf("no active response rule named %q", rule)
		}
		path += "?rule=" + url.QueryEscape(id)
	}
	if err := c.api(ctx, "GET", path, nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v)
	}
	if !v.On {
		fmt.Fprintln(c.Stdout, "Active response is off: rules only run in Dry Run.")
	}
	rows := [][]string{}
	for _, r := range v.Rules {
		mode := strings.ReplaceAll(r.Mode, "_", " ")
		if r.Message != "" {
			mode += ": " + r.Message
		}
		rows = append(rows, []string{r.Name, mode, strconv.Itoa(r.Bans24h), strconv.Itoa(r.DryRuns24h), r.Text})
	}
	c.table("RULE\tMODE\tBANS 24H\tDRY RUNS 24H\tCONDITION", rows)
	fmt.Fprintln(c.Stdout)
	rows = [][]string{}
	for _, x := range v.Responses {
		state := strings.ReplaceAll(x.State, "_", " ")
		if x.Message != "" {
			state += ": " + x.Message
		}
		rows = append(rows, []string{x.CreatedAt.Local().Format("2006-01-02 15:04"), x.RuleName, x.Address, strconv.FormatInt(x.Events, 10), state, x.ExpiresAt.Local().Format("2006-01-02 15:04")})
	}
	c.table("WHEN\tRULE\tADDRESS\tEVENTS\tSTATE\tUNTIL", rows)
	return nil
}

// resolveFirewallServer finds a Server by name or ID among those whose
// firewall Core reads.
func (c *CLI) resolveFirewallServer(ctx context.Context, server string) (string, error) {
	var o fwOverview
	if err := c.api(ctx, "GET", "/api/firewall", nil, &o); err != nil {
		return "", err
	}
	for _, s := range o.Servers {
		if s.Name == server || s.EnvironmentID == server {
			return s.EnvironmentID, nil
		}
	}
	return "", fmt.Errorf("no Server %q has its firewall read", server)
}

func hoursSet(fs *flag.FlagSet) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "hours" {
			set = true
		}
	})
	return set
}

// firewallIDS prints intrusion detection: each Server's sensor and the top
// signatures and recent high-severity alerts over the period.
func (c *CLI) firewallIDS(ctx context.Context, server string, hours int, asJSON bool) error {
	if hours != 1 && hours != 24 && hours != 168 {
		return errors.New("--hours is 1, 24 or 168")
	}
	q := url.Values{"hours": {strconv.Itoa(hours)}}
	if server != "" {
		env, err := c.resolveFirewallServer(ctx, server)
		if err != nil {
			return err
		}
		q.Set("server", env)
	}
	var v struct {
		Servers []struct {
			Name        string `json:"name"`
			State       string `json:"state"`
			StaleReason string `json:"staleReason"`
			Engines     []struct {
				Engine string `json:"engine"`
				State  string `json:"state"`
				Mode   string `json:"mode"`
			} `json:"engines"`
			RuleSetName string `json:"ruleSetName"`
			Drift       string `json:"drift"`
		} `json:"servers"`
		Totals struct {
			Alerts int64 `json:"alerts"`
			High   int64 `json:"high"`
			Medium int64 `json:"medium"`
			Low    int64 `json:"low"`
		} `json:"totals"`
		Signatures []struct {
			SID       int64  `json:"sid"`
			Signature string `json:"signature"`
			Severity  int    `json:"severity"`
			Alerts    int64  `json:"alerts"`
			Sources   int    `json:"sources"`
		} `json:"signatures"`
		Coverage string `json:"coverage"`
	}
	if err := c.api(ctx, "GET", "/api/firewall/ids?"+q.Encode(), nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v)
	}
	rows := [][]string{}
	for _, s := range v.Servers {
		engines := []string{}
		for _, e := range s.Engines {
			engines = append(engines, e.Engine+" "+strings.TrimSpace(e.State+" "+e.Mode))
		}
		state := s.State
		if s.StaleReason != "" {
			state += ": " + s.StaleReason
		}
		rules := dash(s.RuleSetName)
		if s.Drift != "" && s.Drift != "none" {
			rules += " (" + s.Drift + ")"
		}
		rows = append(rows, []string{s.Name, state, dash(strings.Join(engines, ", ")), rules})
	}
	c.table("SERVER\tSTATE\tENGINES\tRULE SET", rows)
	fmt.Fprintf(c.Stdout, "\n%d alerts in %d hours: %d high, %d medium, %d low\n\n", v.Totals.Alerts, hours, v.Totals.High, v.Totals.Medium, v.Totals.Low)
	rows = [][]string{}
	for _, s := range v.Signatures {
		rows = append(rows, []string{strconv.FormatInt(s.SID, 10), strconv.Itoa(s.Severity), strconv.FormatInt(s.Alerts, 10), strconv.Itoa(s.Sources), s.Signature})
	}
	c.table("SID\tSEVERITY\tALERTS\tSOURCES\tSIGNATURE", rows)
	if v.Coverage != "" {
		fmt.Fprintln(c.Stdout, "\n"+v.Coverage)
	}
	return nil
}
