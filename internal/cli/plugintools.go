package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"text/tabwriter"
)

// pluginToolInfo is a tool an installed plugin offers (plugin API 18).
type pluginToolInfo struct {
	Plugin, PluginName, ID, Label, Description string
	Inputs                                     []struct {
		ID, Label, Type string
		Required        bool
	}
	Connections []struct{ ID, Name string }
}

// pluginTools lists the read-only tools installed plugins offer.
func (c *CLI) pluginTools(ctx context.Context, asJSON bool) error {
	if asJSON {
		var raw any
		if err := c.api(ctx, "GET", "/api/plugins/tools", nil, &raw); err != nil {
			return err
		}
		return c.printJSON(raw)
	}
	var list []pluginToolInfo
	if err := c.api(ctx, "GET", "/api/plugins/tools", nil, &list); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(c.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "PLUGIN\tTOOL\tINPUTS\tDESCRIPTION")
	for _, t := range list {
		var in []string
		for _, f := range t.Inputs {
			if f.Required {
				in = append(in, f.ID)
			} else {
				in = append(in, "["+f.ID+"]")
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", t.Plugin, t.ID, strings.Join(in, " "), t.Description)
	}
	return tw.Flush()
}

// pluginTool runs a tool and prints its answer as JSON. The connection is
// given by name or ID, and needed only when the plugin has more than one.
func (c *CLI) pluginTool(ctx context.Context, plugin, tool string, inputs []string, connection string) error {
	args := map[string]any{}
	for _, kv := range inputs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return fmt.Errorf("write each input as name=value, not %q", kv)
		}
		args[k] = v
	}
	var list []pluginToolInfo
	if err := c.api(ctx, "GET", "/api/plugins/tools", nil, &list); err != nil {
		return err
	}
	var found *pluginToolInfo
	for i := range list {
		if list[i].Plugin == plugin && list[i].ID == tool {
			found = &list[i]
		}
	}
	if found == nil {
		return fmt.Errorf("%s has no tool %q; list them with: wmi plugin tools", plugin, tool)
	}
	chosen, ok := "", false
	names := []string{}
	for _, x := range found.Connections {
		names = append(names, x.Name)
		if connection == "" && len(found.Connections) == 1 || connection != "" && (x.ID == connection || strings.EqualFold(x.Name, connection)) {
			chosen, ok = x.ID, true
		}
	}
	if !ok {
		if len(names) == 0 {
			return fmt.Errorf("%s has no connection yet", plugin)
		}
		return fmt.Errorf("choose a connection with --connection: %s", strings.Join(names, ", "))
	}
	var out struct {
		Result any    `json:"result"`
		Error  string `json:"error"`
	}
	path := "/api/plugins/" + url.PathEscape(plugin) + "/tools/" + url.PathEscape(tool)
	if err := c.api(ctx, "POST", path, map[string]any{"args": args, "connection": chosen}, &out); err != nil {
		return err
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	return c.printJSON(out.Result)
}
