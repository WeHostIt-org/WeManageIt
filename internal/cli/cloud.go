package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const cloudUsage = "usage: wmi cloud overview | servers [--kind K] [--connection NAME] | resources [--kind K] | pools | activity | findings | spend [--by GROUP] [--tag NAME] [--month YYYY-MM] | prices [--connection NAME] [--location L] | limits | stop-all --reason TEXT  (each takes --json)"

// cloud reads Cloud (docs/CLOUD.md): connections, servers, pools, activity
// housekeeping findings, spend, prices and account limits. The one thing it
// changes is the kill switch, and only on: creating, resizing, stopping and
// destroying servers happen in the web interface or through a Flow, with
// their typed confirmations, sign-in and Approvals.
func (c *CLI) cloud(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(cloudUsage)
	}
	fs := flag.NewFlagSet("cloud", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	kind := fs.String("kind", "", "servers: managed, agent, unmanaged or unknown; resources: snapshot, volume, ip, firewall, network or ssh-key")
	conn := fs.String("connection", "", "servers, resources, prices: only this connection (name or ID)")
	by := fs.String("by", "", "spend: provider, pool, customer, game, role, kind, server or tag")
	tag := fs.String("tag", "", "spend: the tag to group by")
	month := fs.String("month", "", "spend: the month, YYYY-MM")
	location := fs.String("location", "", "prices: only this location")
	reason := fs.String("reason", "", "stop-all: why, for the people who find it stopped")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usageError(cloudUsage)
	}
	switch args[0] {
	case "overview":
		var o struct {
			Settings struct {
				Paused   bool   `json:"paused"`
				PausedBy string `json:"pausedBy"`
			} `json:"settings"`
			Connections []struct {
				Name       string `json:"name"`
				Provider   string `json:"provider"`
				State      string `json:"state"`
				Actions    bool   `json:"actions"`
				Destroy    bool   `json:"destroy"`
				Servers    int    `json:"servers"`
				Created    int    `json:"created"`
				MaxServers int    `json:"maxServers"`
				Currency   string `json:"currency"`
				Monthly    string `json:"createdMonthly"`
				MaxMonthly string `json:"maxMonthly"`
			} `json:"connections"`
			Kinds   map[string]int    `json:"kinds"`
			Monthly map[string]string `json:"monthly"`
		}
		if err = c.api(ctx, "GET", "/api/cloud", nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o)
		}
		if o.Settings.Paused {
			fmt.Fprintf(c.Stdout, "Cloud changes are stopped by the kill switch (%s).\n", plain(o.Settings.PausedBy))
		} else {
			fmt.Fprintln(c.Stdout, "Cloud changes are allowed.")
		}
		fmt.Fprintf(c.Stdout, "Servers: %d managed, %d with an agent, %d unmanaged, %d unknown. Estimated monthly: %s.\n",
			o.Kinds["managed"], o.Kinds["agent"], o.Kinds["unmanaged"], o.Kinds["unknown"], money(o.Monthly))
		rows := [][]string{}
		for _, x := range o.Connections {
			allows := "read only"
			switch {
			case x.Actions && x.Destroy:
				allows = "changes, destroy"
			case x.Actions:
				allows = "changes"
			}
			rows = append(rows, []string{plain(x.Name), x.Provider, x.State, allows, strconv.Itoa(x.Servers),
				fmt.Sprintf("%d of %d", x.Created, x.MaxServers), fmt.Sprintf("%s of %s %s", dash(x.Monthly), dash(x.MaxMonthly), x.Currency)})
		}
		c.table("CONNECTION\tPROVIDER\tSTATE\tALLOWS\tSERVERS\tCREATED\tCREATED MONTHLY", rows)
		return nil
	case "servers":
		q := url.Values{}
		if *kind != "" {
			q.Set("kind", *kind)
		}
		if *conn != "" {
			id, err := c.cloudConnection(ctx, *conn)
			if err != nil {
				return err
			}
			q.Set("provider", id)
		}
		var v struct {
			Servers []struct {
				Name       string `json:"name"`
				Connection string `json:"connection"`
				ExternalID string `json:"externalId"`
				Kind       string `json:"kind"`
				State      string `json:"state"`
				Status     string `json:"status"`
				Type       string `json:"type"`
				Location   string `json:"location"`
				IPv4       string `json:"ipv4"`
				Monthly    string `json:"monthly"`
				Currency   string `json:"currency"`
				PoolName   string `json:"poolName"`
				Server     string `json:"environmentName"`
			} `json:"servers"`
			Restricted bool `json:"restricted"`
		}
		if err = c.api(ctx, "GET", "/api/cloud/servers?"+q.Encode(), nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v.Servers)
		}
		rows := [][]string{}
		for _, s := range v.Servers {
			rows = append(rows, []string{plain(s.Name), plain(s.Connection), s.Kind, plain(s.Status), plain(s.Type), plain(s.Location),
				dash(plain(s.IPv4)), s.Monthly + " " + s.Currency, dash(plain(s.PoolName)), dash(plain(s.Server))})
		}
		c.table("NAME\tCONNECTION\tKIND\tSTATUS\tTYPE\tLOCATION\tIPV4\tMONTHLY\tPOOL\tSERVER", rows)
		if v.Restricted {
			fmt.Fprintln(c.Stdout, "Only cloud servers linked to Servers you can read are shown.")
		}
		return nil
	case "pools":
		var list []struct {
			Name       string `json:"name"`
			Connection string `json:"connection"`
			Mode       string `json:"mode"`
			State      string `json:"state"`
			Reason     string `json:"stopReason"`
			Size       int    `json:"size"`
			MinSize    int    `json:"minSize"`
			MaxSize    int    `json:"maxSize"`
			Type       string `json:"type"`
			Location   string `json:"location"`
		}
		if err = c.api(ctx, "GET", "/api/cloud/pools", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			state := p.State
			if p.Reason != "" {
				state += ": " + plain(p.Reason)
			}
			rows = append(rows, []string{plain(p.Name), plain(p.Connection), p.Mode, fmt.Sprintf("%d (%d to %d)", p.Size, p.MinSize, p.MaxSize),
				plain(p.Type), plain(p.Location), state})
		}
		c.table("POOL\tCONNECTION\tMODE\tSERVERS\tTYPE\tLOCATION\tSTATE", rows)
		return nil
	case "activity":
		var list []struct {
			Kind        string            `json:"kind"`
			Origin      string            `json:"origin"`
			ServerName  string            `json:"serverName"`
			Connection  string            `json:"connection"`
			State       string            `json:"state"`
			Request     map[string]string `json:"request"`
			RequestedBy string            `json:"requestedBy"`
			Message     string            `json:"message"`
			CreatedAt   string            `json:"createdAt"`
		}
		if err = c.api(ctx, "GET", "/api/cloud/operations", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, o := range list {
			who := o.RequestedBy
			if o.Origin == "autoscale" {
				who = "autoscaler"
			}
			what := o.Kind
			if o.Kind == "resize" {
				what += " to " + o.Request["type"]
			}
			rows = append(rows, []string{o.CreatedAt, what, plain(o.ServerName), plain(o.Connection), o.State, plain(who), dash(plain(o.Message))})
		}
		c.table("ASKED\tCHANGE\tSERVER\tCONNECTION\tSTATE\tBY\tMESSAGE", rows)
		return nil
	case "findings":
		var v struct {
			Findings []struct {
				Kind       string `json:"kind"`
				Name       string `json:"name"`
				Connection string `json:"connection"`
				Monthly    string `json:"monthly"`
				Currency   string `json:"currency"`
				Reason     string `json:"reason"`
			} `json:"findings"`
			Monthly map[string]string `json:"monthly"`
		}
		if err = c.api(ctx, "GET", "/api/cloud/findings", nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v)
		}
		rows := [][]string{}
		for _, f := range v.Findings {
			rows = append(rows, []string{f.Kind, plain(f.Name), plain(f.Connection), f.Monthly + " " + f.Currency, f.Reason})
		}
		c.table("FINDING\tSERVER\tCONNECTION\tMONTHLY\tWHY", rows)
		fmt.Fprintf(c.Stdout, "Estimated monthly for these: %s. Nothing is changed because of a finding.\n", money(v.Monthly))
		return nil
	}
	switch args[0] {
	case "resources":
		return c.cloudResources(ctx, *kind, *conn, *asJSON)
	case "spend":
		return c.cloudSpend(ctx, *by, *tag, *month, *asJSON)
	case "prices":
		return c.cloudPrices(ctx, *conn, *location, *asJSON)
	case "limits":
		var list []struct {
			Connection string `json:"connection"`
			Name       string `json:"name"`
			Used       int    `json:"used"`
			Most       int    `json:"most"`
			Percent    int    `json:"percent"`
		}
		if err = c.api(ctx, "GET", "/api/cloud/quotas", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, x := range list {
			rows = append(rows, []string{plain(x.Connection), plain(x.Name), fmt.Sprintf("%d of %d", x.Used, x.Most), strconv.Itoa(x.Percent) + "%"})
		}
		c.table("CONNECTION\tLIMIT\tUSED\tPERCENT", rows)
		return nil
	case "stop-all":
		if strings.TrimSpace(*reason) == "" {
			return usageError("wmi cloud stop-all needs --reason TEXT")
		}
		return c.cloudStopAll(ctx, *reason, *asJSON)
	}
	return usageError(cloudUsage)
}

func (c *CLI) cloudResources(ctx context.Context, kind, conn string, asJSON bool) error {
	q := url.Values{}
	if kind != "" {
		q.Set("kind", kind)
	}
	if conn != "" {
		id, err := c.cloudConnection(ctx, conn)
		if err != nil {
			return err
		}
		q.Set("provider", id)
	}
	var v struct {
		Resources []struct {
			Kind       string  `json:"kind"`
			Name       string  `json:"name"`
			Connection string  `json:"connection"`
			Location   string  `json:"location"`
			SizeGB     float64 `json:"sizeGb"`
			Monthly    string  `json:"monthly"`
			Currency   string  `json:"currency"`
			InUse      bool    `json:"inUse"`
			Origin     string  `json:"origin"`
			ServerName string  `json:"serverName"`
		} `json:"resources"`
		Restricted bool `json:"restricted"`
	}
	if err := c.api(ctx, "GET", "/api/cloud/resources?"+q.Encode(), nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v.Resources)
	}
	rows := [][]string{}
	for _, x := range v.Resources {
		size := ""
		if x.SizeGB > 0 {
			size = strconv.FormatFloat(x.SizeGB, 'f', -1, 64) + " GB"
		}
		used := "no"
		if x.InUse {
			used = "yes"
		}
		rows = append(rows, []string{x.Kind, plain(x.Name), plain(x.Connection), dash(plain(x.Location)), dash(size), dash(plain(x.ServerName)), used, x.Origin, x.Monthly + " " + x.Currency})
	}
	c.table("KIND\tNAME\tCONNECTION\tLOCATION\tSIZE\tSERVER\tIN USE\tORIGIN\tMONTHLY", rows)
	if v.Restricted {
		fmt.Fprintln(c.Stdout, "Only what belongs to Servers you can read is shown.")
	}
	return nil
}

func (c *CLI) cloudSpend(ctx context.Context, by, tag, month string, asJSON bool) error {
	q := url.Values{}
	if tag != "" && by == "" {
		by = "tag"
	}
	for k, v := range map[string]string{"by": by, "tag": tag, "month": month} {
		if v != "" {
			q.Set(k, v)
		}
	}
	type row struct {
		Label    string `json:"label"`
		Currency string `json:"currency"`
		Servers  int    `json:"servers"`
		Spent    string `json:"spent"`
		Forecast string `json:"forecast"`
		Budget   string `json:"budget"`
		Percent  int    `json:"percent"`
		Revenue  string `json:"revenue"`
		Margin   string `json:"margin"`
	}
	var v struct {
		Month  string `json:"month"`
		By     string `json:"by"`
		Totals []row  `json:"totals"`
		Rows   []row  `json:"rows"`
		Since  string `json:"since"`
	}
	if err := c.api(ctx, "GET", "/api/cloud/spend?"+q.Encode(), nil, &v); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(v)
	}
	rows := [][]string{}
	add := func(x row, label string) {
		budget := dash(x.Budget)
		if x.Budget != "" {
			budget = fmt.Sprintf("%s (%d%%)", x.Budget, x.Percent)
		}
		rows = append(rows, []string{label, strconv.Itoa(x.Servers), x.Spent + " " + x.Currency, x.Forecast, budget, dash(x.Revenue), dash(x.Margin)})
	}
	for _, x := range v.Rows {
		add(x, dash(plain(x.Label)))
	}
	for _, x := range v.Totals {
		add(x, "Total")
	}
	c.table(strings.ToUpper(v.By)+"\tSERVERS\tSPENT\tMONTH'S END\tBUDGET\tREVENUE\tMARGIN", rows)
	fmt.Fprintf(c.Stdout, "Estimates for %s from the providers' list prices, before tax; counted since %s.\n", v.Month, dash(v.Since))
	return nil
}

func (c *CLI) cloudPrices(ctx context.Context, conn, location string, asJSON bool) error {
	var conns []struct{ ID, Name string }
	if err := c.api(ctx, "GET", "/api/cloud/providers", nil, &conns); err != nil {
		return err
	}
	type offer struct {
		Connection string `json:"connection"`
		Type       string `json:"type"`
		VCPUs      int    `json:"vcpus"`
		MemoryMB   int    `json:"memoryMb"`
		DiskGB     int    `json:"diskGb"`
		Location   string `json:"location"`
		Monthly    string `json:"monthly"`
		Currency   string `json:"currency"`
		Allowed    bool   `json:"allowed"`
		price      float64
	}
	offers, found := []offer{}, false
	for _, x := range conns {
		if conn != "" && x.ID != conn && !strings.EqualFold(x.Name, conn) {
			continue
		}
		found = true
		var cat struct {
			Currency string `json:"currency"`
			Types    []struct {
				ID         string            `json:"id"`
				VCPUs      int               `json:"vcpus"`
				MemoryMB   int               `json:"memoryMb"`
				DiskGB     int               `json:"diskGb"`
				Prices     map[string]string `json:"prices"`
				Deprecated bool              `json:"deprecated"`
				Allowed    bool              `json:"allowed"`
			} `json:"types"`
		}
		if err := c.api(ctx, "GET", "/api/cloud/providers/"+url.PathEscape(x.ID)+"/catalog", nil, &cat); err != nil {
			return err
		}
		for _, t := range cat.Types {
			for at, p := range t.Prices {
				price, err := strconv.ParseFloat(p, 64)
				if err != nil || t.Deprecated || location != "" && at != location {
					continue
				}
				offers = append(offers, offer{x.Name, t.ID, t.VCPUs, t.MemoryMB, t.DiskGB, at, p, cat.Currency, t.Allowed, price})
			}
		}
	}
	if conn != "" && !found {
		return errors.New("no cloud connection is named " + strconv.Quote(conn))
	}
	sort.Slice(offers, func(i, j int) bool {
		a, b := offers[i], offers[j]
		if a.Currency != b.Currency {
			return a.Currency < b.Currency
		}
		if a.price != b.price {
			return a.price < b.price
		}
		return a.Connection+a.Type+a.Location < b.Connection+b.Type+b.Location
	})
	if asJSON {
		return c.printJSON(offers)
	}
	rows := [][]string{}
	for _, o := range offers {
		rails := "outside"
		if o.Allowed {
			rails = "within"
		}
		rows = append(rows, []string{plain(o.Connection), plain(o.Type), strconv.Itoa(o.VCPUs), fmt.Sprintf("%g GB", float64(o.MemoryMB)/1024), fmt.Sprintf("%d GB", o.DiskGB), plain(o.Location), o.Monthly + " " + o.Currency, rails})
	}
	c.table("CONNECTION\tTYPE\tVCPUS\tMEMORY\tDISK\tLOCATION\tMONTHLY\tRAILS", rows)
	return nil
}

// cloudStopAll turns the kill switch on. Only a person in the web interface
// turns it off again.
func (c *CLI) cloudStopAll(ctx context.Context, reason string, asJSON bool) error {
	var s map[string]any
	if err := c.api(ctx, "GET", "/api/cloud/settings", nil, &s); err != nil {
		return err
	}
	if s["paused"] == true {
		fmt.Fprintln(c.Stdout, "Cloud changes are already stopped.")
		return nil
	}
	s["paused"], s["pauseReason"] = true, reason
	var out any
	if err := c.api(ctx, "PUT", "/api/cloud/settings", s, &out); err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(out)
	}
	fmt.Fprintln(c.Stdout, "Stopped every Cloud change. Turn them on again on the Cloud page, under Settings.")
	return nil
}

// cloudConnection finds a connection's ID by name or ID.
func (c *CLI) cloudConnection(ctx context.Context, name string) (string, error) {
	var list []struct{ ID, Name string }
	if err := c.api(ctx, "GET", "/api/cloud/providers", nil, &list); err != nil {
		return "", err
	}
	for _, x := range list {
		if x.ID == name || strings.EqualFold(x.Name, name) {
			return x.ID, nil
		}
	}
	return "", errors.New("no cloud connection is named " + strconv.Quote(name))
}

// money prints amounts per currency.
func money(m map[string]string) string {
	if len(m) == 0 {
		return "0"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		parts = append(parts, m[k]+" "+k)
	}
	return strings.Join(parts, ", ")
}

// plain keeps text read from a provider (names, labels, messages) from
// moving the cursor or changing the terminal: control characters become
// spaces and tabs (which would break the columns) too.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '‮' || r == '‭' || r == '⁦' || r == '⁧' || r == '⁨' || r == '⁩' {
			return ' '
		}
		return r
	}, s)
}
