package cli

import (
	"context"
	"flag"
	"strings"
)

// remoteConnection is a Remote Access catalogue entry, as listed.
type remoteConnection struct {
	ID            string   `json:"id"`
	Source        string   `json:"source"`
	Name          string   `json:"name"`
	Protocol      string   `json:"protocol"`
	EnvironmentID string   `json:"environmentId"`
	Environment   string   `json:"environment"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Login         string   `json:"login"`
	Tags          []string `json:"tags"`
	Favourite     bool     `json:"favourite"`
	Launchable    bool     `json:"launchable"`
	Reason        string   `json:"reason"`
}

func (c *CLI) remoteConnections(ctx context.Context) ([]remoteConnection, error) {
	var cat struct {
		Connections []remoteConnection `json:"connections"`
	}
	err := c.api(ctx, "GET", "/api/remote/connections", nil, &cat)
	return cat.Connections, err
}

// connections lists the Remote Access connections the caller may launch.
func (c *CLI) connections(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connections", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	list, err := c.remoteConnections(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, r := range list {
		target := r.Environment
		if r.Host != "" {
			target = r.Host + " via " + r.Environment
		}
		star := ""
		if r.Favourite {
			star = "yes"
		}
		rows = append(rows, []string{r.Name, strings.ToUpper(r.Protocol), target, star, r.ID})
	}
	c.table("NAME\tPROTOCOL\tTARGET\tFAVOURITE\tID", rows)
	return nil
}

// connect launches a Remote Access connection, by name or ID, as a
// terminal, and attaches to it. Core applies Connect access and every
// rule of a Server terminal on the connection's server, and audits it.
// Without --new it reattaches to the caller's running terminal of it.
func (c *CLI) connect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	name := fs.String("name", "", "terminal name")
	fresh := fs.Bool("new", false, "always open a new terminal")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi connect <connection> [--name NAME] [--new]")
	}
	list, err := c.remoteConnections(ctx)
	if err != nil {
		return err
	}
	conn, err := resolve(list, rest[0], "connection", func(r remoteConnection) (string, string) { return r.ID, r.Name })
	if err != nil {
		return err
	}
	if !conn.Launchable {
		return usageError(conn.Reason)
	}
	if conn.Protocol == "rdp" || conn.Protocol == "vnc" {
		// A desktop is drawn in the browser; a terminal cannot show it.
		return usageError("" + strings.ToUpper(conn.Protocol) + " desktops open in the browser: Remote Connections, Open")
	}
	if !*fresh {
		var open []struct {
			terminalInfo
			ConnectionID string `json:"connectionId"`
		}
		if err = c.api(ctx, "GET", "/api/terminals", nil, &open); err == nil {
			for _, t := range open {
				if t.ConnectionID == conn.ID && t.State == "running" && (*name == "" || strings.EqualFold(t.Name, *name)) {
					return c.attachTerminal(ctx, t.terminalInfo)
				}
			}
		}
	}
	// The connection names its server: the request sends it so the
	// Terminal permission there is checked.
	t, err := c.openTerminal(ctx, map[string]any{"connectionId": conn.ID, "environmentId": conn.EnvironmentID, "target": "server", "name": *name})
	if err != nil {
		return err
	}
	return c.attachTerminal(ctx, t)
}
