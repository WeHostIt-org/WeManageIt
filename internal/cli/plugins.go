package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"wemanageit/internal/pluginkit"
)

// plugins builds, signs and publishes plugins, and installs them on Core.
func (c *CLI) plugins(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("plugin init|check|node|pack|keygen|index|list|tools|tool|install|uninstall")
	}
	rest, flags := splitFlags(args[1:])
	switch args[0] {
	case "init":
		if len(rest) != 1 {
			return usageError("plugin init <dir> [--template page|node|node-handler|trigger] [--id ID] [--name NAME]")
		}
		return c.pluginInit(rest[0], flags["id"], flags["name"], flags["template"])
	case "node":
		if len(rest) < 2 || len(rest) > 3 {
			return usageError("plugin node <dir> <node> [operation] [--input FILE] [--send]")
		}
		op := ""
		if len(rest) == 3 {
			op = rest[2]
		}
		return c.pluginNode(ctx, rest[0], rest[1], op, flags["input"], flags["send"] == "true")
	case "check":
		if len(rest) != 1 {
			return usageError("plugin check <dir>")
		}
		b, err := pluginkit.Load(os.DirFS(rest[0]))
		if err != nil {
			return err
		}
		m := b.Manifest
		fmt.Fprintf(c.Stdout, "%s %s (%s) is valid: %d handlers (%d write), %d files", m.Name, m.Version, m.ID, len(m.Handlers), m.Writes(), len(b.Files))
		if m.Page != nil {
			fmt.Fprintf(c.Stdout, ", page %q with %d tabs", m.Page.Title, len(m.Page.Tabs))
		}
		fmt.Fprintf(c.Stdout, "\nReaches: %s\n", strings.Join(egress(m), ", "))
		for _, line := range api4Summary(m) {
			fmt.Fprintln(c.Stdout, line)
		}
		return nil
	case "pack":
		if len(rest) != 1 {
			return usageError("plugin pack <dir> [--out FILE]")
		}
		b, err := pluginkit.Load(os.DirFS(rest[0]))
		if err != nil {
			return err
		}
		packed, err := b.Pack()
		if err != nil {
			return err
		}
		out := flags["out"]
		if out == "" {
			out = b.Manifest.ID + "-" + b.Manifest.Version + ".wmip"
		}
		if err = os.WriteFile(out, packed, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote %s (%d bytes, sha256 %s)\n", out, len(packed), pluginkit.SHA256(packed))
		return nil
	case "keygen":
		out := flags["out"]
		if out == "" {
			out = "catalog.key"
		}
		if _, err := os.Stat(out); err == nil {
			return fmt.Errorf("%s exists; choose another --out", out)
		}
		public, private, err := pluginkit.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err = os.WriteFile(out, []byte(private+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote the private key to %s. Keep it secret and backed up.\nPublic key (give this to administrators who add your catalog):\n%s\n", out, public)
		return nil
	case "index":
		if len(rest) != 1 || flags["key"] == "" {
			return usageError("plugin index <dir of .wmip files> --key FILE [--name NAME] [--channel NAME] [--days N]")
		}
		return c.pluginIndex(rest[0], flags["key"], flags["name"], flags["channel"], flags["days"])
	case "list":
		var list []struct {
			ID, Version, Tier, SourceName string
			Configured                    bool
			Manifest                      pluginkit.Manifest
		}
		if err := c.api(ctx, "GET", "/api/plugins", nil, &list); err != nil {
			return err
		}
		if flags["json"] == "true" {
			return json.NewEncoder(c.Stdout).Encode(list)
		}
		tw := tabwriter.NewWriter(c.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tVERSION\tTRUST\tSOURCE\tCONNECTED")
		for _, p := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%v\n", p.ID, p.Manifest.Name, p.Version, p.Tier, p.SourceName, p.Configured)
		}
		return tw.Flush()
	case "tools":
		return c.pluginTools(ctx, flags["json"] == "true")
	case "tool":
		if len(rest) < 2 {
			return usageError("plugin tool <plugin> <tool> [input=value ...] [--connection NAME]")
		}
		return c.pluginTool(ctx, rest[0], rest[1], rest[2:], flags["connection"])
	case "install":
		if len(rest) != 1 {
			return usageError("plugin install <file.wmip|id> [--yes] [--detach]")
		}
		return c.pluginInstall(ctx, rest[0], flags["yes"] == "true", flags["detach"] == "true")
	case "uninstall":
		if len(rest) != 1 || flags["yes"] != "true" {
			return usageError("plugin uninstall <id> --yes")
		}
		if err := c.api(ctx, "DELETE", "/api/plugins/"+url.PathEscape(rest[0]), nil, nil); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Uninstalled %s\n", rest[0])
		return nil
	}
	return usageError("unknown plugin command " + args[0])
}

// api4Summary lists what an API 4 plugin adds that an administrator
// reviews as wider access: alerts its events raise, webhooks and polling,
// and Flow steps.
func api4Summary(m *pluginkit.Manifest) []string {
	var out []string
	if len(m.Events) > 0 {
		var alerts []string
		for _, e := range m.Events {
			if e.Alert != nil {
				alerts = append(alerts, e.Label+" ("+e.Alert.Describe()+")")
			}
		}
		out = append(out, fmt.Sprintf("Events: %d, which can start Flows and Actions through plugin triggers", len(m.Events)))
		if len(alerts) > 0 {
			out = append(out, "Raises alerts: "+strings.Join(alerts, ", "))
		}
	}
	for _, s := range m.Sources {
		if s.Webhook != nil {
			out = append(out, fmt.Sprintf("Webhook %s: public address per connection, verified by Core (%s)", s.ID, s.Webhook.Verify))
		} else {
			out = append(out, fmt.Sprintf("Polls %s every %s", s.Poll, s.Every))
		}
	}
	if m.Contributes != nil {
		for _, s := range m.Contributes.FlowSteps {
			out = append(out, fmt.Sprintf("Flow step %q runs %s", s.Label, s.Handler))
		}
	}
	return out
}

// splitFlags separates --name value and --flag from positional arguments.
func splitFlags(args []string) ([]string, map[string]string) {
	flags := map[string]string{}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			rest = append(rest, a)
			continue
		}
		name, value, has := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		switch {
		case has:
		case name == "yes" || name == "detach" || name == "json" || name == "send":
			value = "true"
		case i+1 < len(args):
			i++
			value = args[i]
		}
		flags[name] = value
	}
	return rest, flags
}

func egress(m *pluginkit.Manifest) []string {
	if len(m.Egress) == 0 {
		return []string{"nothing (no network access)"}
	}
	out := []string{}
	for _, e := range m.Egress {
		target, via, relayed := strings.Cut(e, " via ")
		target, pin, pinned := strings.Cut(target, " pin ")
		if strings.HasPrefix(target, "{") {
			target = "the address in setup field " + strings.Trim(target, "{}")
		}
		if pinned {
			target += ", pinned to the certificate in setup field " + strings.Trim(pin, "{}")
			if relayed {
				target += ", or"
			}
		}
		if relayed {
			target += " through the server in setup field " + strings.Trim(via, "{}")
		}
		out = append(out, target)
	}
	return out
}

// pluginIndex signs an index of a directory's bundles. Its serial is the
// time, so each one is newer than the last, and it expires after days
// (30 by default): publish again before then.
func (c *CLI) pluginIndex(dir, keyFile, name, channel, days string) error {
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	if channel == "" {
		channel = "stable"
	}
	valid := 30
	if days != "" {
		if valid, err = strconv.Atoi(days); err != nil || valid < 1 {
			return usageError("--days is a number of days, at least 1")
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.wmip"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	if name == "" {
		name = filepath.Base(dir)
	}
	issued := time.Now().UTC()
	x := pluginkit.Index{Name: name, Channel: channel, Serial: issued.Unix(), Expires: issued.AddDate(0, 0, valid).Truncate(time.Second), Plugins: []pluginkit.Entry{}}
	for _, f := range files {
		packed, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		b, err := pluginkit.Read(packed)
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		x.Plugins = append(x.Plugins, pluginkit.Entry{Manifest: *b.Manifest, Bundle: filepath.Base(f), SHA256: pluginkit.SHA256(packed), Size: len(packed)})
	}
	index, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		return err
	}
	sig, err := pluginkit.Sign(index, strings.TrimSpace(string(key)))
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "index.json"), index, 0o644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "index.json.sig"), []byte(sig), 0o644); err != nil {
		return err
	}
	noun := "plugins"
	if len(x.Plugins) == 1 {
		noun = "plugin"
	}
	fmt.Fprintf(c.Stdout, "Wrote %s and index.json.sig with %d %s. Serve the directory over https.\n", filepath.Join(dir, "index.json"), len(x.Plugins), noun)
	return nil
}

// pluginSDK types the handler context; plugin init writes it as
// handlers/wmi-plugin.d.ts.
//
//go:embed sdk/wmi-plugin.d.ts
var pluginSDK string

const scaffoldHandler = `// Handlers receive their input and a context with the plugin's connection,
// and return JSON. They may only reach the hosts plugin.json declares.
// Types of ctx are in wmi-plugin.d.ts, next to this file.
import type { Context } from "./wmi-plugin.d.ts";
type Ctx = Context<{ url: string; token: string }>;

export async function status(_: unknown, ctx: Ctx) {
  const res = await fetch(ctx.connection.url, { headers: { Authorization: ` + "`Bearer ${ctx.connection.token}`" + ` } });
  if (!res.ok) throw new Error(` + "`The service answered ${res.status}`" + `);
  return { reachable: "Yes", status: res.status };
}

export async function items(_: unknown, _ctx: Ctx) {
  return [{ name: "First item", state: "Ready" }, { name: "Second item", state: "Paused" }];
}

// activity feeds a line chart: x is a date, then one value per series.
export async function activity(_: unknown, _ctx: Ctx) {
  const day = 24 * 3600 * 1000;
  return [6, 5, 4, 3, 2, 1, 0].map((n) => ({ day: new Date(Date.now() - n * day).toISOString().slice(0, 10), items: 10 - n }));
}

export async function rename(args: { name: string; to: string }, _ctx: Ctx) {
  if (!args.to) throw new Error("Enter a new name");
  return { message: ` + "`Renamed ${args.name} to ${args.to}`" + ` };
}
`

func (c *CLI) pluginInit(dir, id, name, template string) error {
	if name == "" {
		name = strings.ReplaceAll(filepath.Base(dir), "-", " ")
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	if id == "" {
		id = "dev.example." + strings.ToLower(strings.ReplaceAll(filepath.Base(dir), " ", "-"))
	}
	if template != "" && template != "page" {
		if err := c.pluginTemplate(dir, template, id, name); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Created %s from the %s template. Edit plugin.json, then run: wmi plugin check %s\n", dir, template, dir)
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, pluginkit.ManifestFile)); err == nil {
		return fmt.Errorf("%s already has a plugin.json", dir)
	}
	m := pluginkit.Manifest{
		Schema: "./plugin.schema.json", ID: id, Name: name, Version: "0.1.0", Publisher: "Your name", Summary: "What " + name + " adds to WeManageIt.",
		Category: "other", License: "AGPL-3.0-only", API: pluginkit.API,
		Connection: pluginkit.Connection{Fields: []pluginkit.Field{
			{ID: "url", Label: "Address", Type: "url", Required: true, Placeholder: "https://service.example.com"},
			{ID: "token", Label: "API token", Type: "secret", Required: true},
		}, Test: "status"},
		Egress: []string{"{url}"},
		Handlers: map[string]pluginkit.Handler{
			"status":   {File: "handlers/main.ts", Export: "status", Mode: "read"},
			"items":    {File: "handlers/main.ts", Export: "items", Mode: "read"},
			"activity": {File: "handlers/main.ts", Export: "activity", Mode: "read"},
			"rename":   {File: "handlers/main.ts", Export: "rename", Mode: "write", Label: "Rename an item"},
		},
		Page: &pluginkit.Page{Title: name, Tabs: []pluginkit.Tab{
			{ID: "overview", Label: "Overview", Sections: []pluginkit.View{{Type: "facts", Source: "status", Items: []pluginkit.Column{{Key: "reachable", Label: "Reachable"}, {Key: "status", Label: "HTTP status", Format: "number"}}},
				{Type: "chart", Title: "Activity", Source: "activity", Chart: "line", X: "day", Series: []pluginkit.Series{{Key: "items", Label: "Items"}}}}},
			{ID: "items", Label: "Items", Sections: []pluginkit.View{{
				Type: "table", Title: "Items", Source: "items", Key: "name", Search: pluginkit.SearchLocal,
				Columns: []pluginkit.Column{{Key: "name", Label: "Name"}, {Key: "state", Label: "State", Format: "status", Tones: map[string]string{"Ready": "good", "Paused": "warn"}}},
				Actions: []pluginkit.Action{{Label: "Rename", Handler: "rename", Bind: map[string]string{"name": "name"}, Fields: []pluginkit.Field{{ID: "to", Label: "New name", Type: "text", Required: true}}}},
			}}},
		}},
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(filepath.Join(dir, "handlers"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, pluginkit.ManifestFile), append(raw, '\n'), 0o644); err != nil {
		return err
	}
	if err := writeSDK(dir); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "handlers", "main.ts"), []byte(scaffoldHandler), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Created %s. Edit plugin.json and handlers/main.ts, then run: wmi plugin check %s\n", dir, dir)
	return nil
}

type offer struct {
	Manifest   pluginkit.Manifest `json:"manifest"`
	Digest     string             `json:"digest"`
	Tier       string             `json:"tier"`
	Source     string             `json:"source"`
	SourceName string             `json:"sourceName"`
	Operations []struct {
		Name, Method, Path, Title, Access string
	} `json:"operations"`
}

// pluginInstall reviews and installs a plugin: a local .wmip is uploaded
// first; an ID is looked up in the Marketplace.
func (c *CLI) pluginInstall(ctx context.Context, target string, yes, detach bool) error {
	var o offer
	if strings.HasSuffix(target, ".wmip") {
		packed, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		if err = c.upload(ctx, "/api/plugins/uploads", packed, &o); err != nil {
			return err
		}
		o.Tier, o.SourceName = "local", "uploaded file"
	} else {
		var market struct {
			Offers []offer `json:"offers"`
		}
		if err := c.api(ctx, "GET", "/api/marketplace", nil, &market); err != nil {
			return err
		}
		for _, x := range market.Offers {
			if x.Manifest.ID == target {
				o = x
			}
		}
		if o.Manifest.ID == "" {
			return fmt.Errorf("no catalog offers %s", target)
		}
	}
	m := o.Manifest
	fmt.Fprintf(c.Stdout, "%s %s by %s (%s, from %s)\n%s\nReaches: %s\nHandlers: %d (%d change things)\n", m.Name, m.Version, m.Publisher, o.Tier, o.SourceName, m.Summary, strings.Join(egress(&m), ", "), len(m.Handlers), m.Writes())
	if len(o.Operations) > 0 {
		fmt.Fprintln(c.Stdout, "Calls WeManageIt as you:")
		for _, op := range o.Operations {
			if op.Access == "unavailable" {
				fmt.Fprintf(c.Stdout, "  %s (not offered to plugins by this WeManageIt)\n", op.Name)
			} else {
				fmt.Fprintf(c.Stdout, "  %s: %s %s\n", op.Title, op.Method, op.Path)
			}
		}
	}
	fmt.Fprintf(c.Stdout, "May: %s\n", strings.Join(m.Grants(), ", "))
	if !yes {
		return usageError("review the above and run again with --yes to install")
	}
	// --yes consents to everything reviewed above, including what an
	// update adds.
	var j job
	if err := c.api(ctx, "POST", "/api/plugins/install", map[string]any{"source": o.Source, "id": m.ID, "version": m.Version, "digest": o.Digest, "grants": m.Grants()}, &j); err != nil {
		return err
	}
	return c.queued(ctx, j, detach)
}

// upload posts raw bytes and decodes the JSON answer.
func (c *CLI) upload(ctx context.Context, path string, body []byte, out any) error {
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", cfg.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("User-Agent", "wmi-cli")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = http.StatusText(res.StatusCode)
		}
		return &APIError{Status: res.StatusCode, Message: e.Error}
	}
	if err = json.Unmarshal(data, out); err != nil {
		return errors.New("unexpected response from " + path)
	}
	return nil
}
