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

const cloudUsage = "usage: wmi cloud overview | servers [--kind K] [--connection NAME] | pools | activity | findings  (each takes --json)"

// cloud reads Cloud (docs/CLOUD.md): connections, servers, pools, activity
// and housekeeping findings. It changes nothing: creating, resizing,
// stopping and destroying servers happen in the web interface or through
// the API, with their typed confirmations and sign-in.
func (c *CLI) cloud(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(cloudUsage)
	}
	fs := flag.NewFlagSet("cloud", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	kind := fs.String("kind", "", "servers: managed, agent, unmanaged or unknown")
	conn := fs.String("connection", "", "servers: only this connection (name or ID)")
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
	return usageError(cloudUsage)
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
