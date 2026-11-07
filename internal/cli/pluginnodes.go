package cli

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dop251/goja"
	"wemanageit/internal/pluginkit"
)

// Node plugins (plugin API 7, docs/design/plugin-api-7.md): wmi plugin
// init --template node|node-handler|trigger scaffolds one, and wmi plugin
// node runs one declarative operation locally, printing the request it
// would send with secrets redacted.

//go:embed all:templates
var pluginTemplates embed.FS

// pluginSchema is the manifest's JSON Schema, written next to plugin.json.
//
//go:embed sdk/plugin.schema.json
var pluginSchema []byte

// PluginTemplates are the scaffolds wmi plugin init writes.
var PluginTemplates = []string{"page", "node", "node-handler", "trigger"}

// pluginTemplate writes a node template's files, with its id and name.
func (c *CLI) pluginTemplate(dir, template, id, name string) error {
	root := "templates/" + template
	if _, err := fs.Stat(pluginTemplates, root); err != nil {
		return fmt.Errorf("no template %q; choose %s", template, strings.Join(PluginTemplates, ", "))
	}
	if _, err := os.Stat(filepath.Join(dir, pluginkit.ManifestFile)); err == nil {
		return fmt.Errorf("%s already has a plugin.json", dir)
	}
	err := fs.WalkDir(pluginTemplates, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := pluginTemplates.ReadFile(p)
		if err != nil {
			return err
		}
		b = []byte(strings.NewReplacer("__ID__", id, "__NAME__", name).Replace(string(b)))
		out := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(p, root+"/")))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		return err
	}
	return writeSDK(dir)
}

// writeSDK writes the handler types and the manifest's schema.
func writeSDK(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "handlers"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "handlers", "wmi-plugin.d.ts"), []byte(pluginSDK), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "plugin.schema.json"), pluginSchema, 0o644)
}

// NodeRunInput is wmi plugin node's --input file: the node's parameters,
// the input items, and the credential's values (secrets included; they
// are only used to send, and are redacted in what is printed).
type NodeRunInput struct {
	Parameters map[string]any   `json:"parameters"`
	Items      []map[string]any `json:"items"`
	Credential map[string]any   `json:"credential"`
	// Type is the credential type the values are for, when the node's
	// slot takes several; the first by default.
	Type string `json:"type"`
}

// pluginNode runs one declarative operation, or a poll trigger's
// request, of a plugin in dir.
func (c *CLI) pluginNode(ctx context.Context, dir, node, operation, input string, send bool) error {
	b, err := pluginkit.Load(os.DirFS(dir))
	if err != nil {
		return err
	}
	m := b.Manifest
	n, ok := m.NodeByID(node)
	if !ok {
		var ids []string
		for _, x := range m.Nodes {
			ids = append(ids, x.ID)
		}
		return fmt.Errorf("%s has no node %q; it has %s", m.Name, node, strings.Join(ids, ", "))
	}
	in := NodeRunInput{}
	if input != "" {
		raw, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return fmt.Errorf("%s: %w", input, err)
		}
	}
	if in.Parameters == nil {
		in.Parameters = map[string]any{}
	}
	if len(in.Items) == 0 {
		in.Items = []map[string]any{{}}
	}
	var rq pluginkit.Request
	var params []pluginkit.NodeParam
	var resp *pluginkit.Response
	switch {
	case n.Trigger != nil && n.Trigger.Poll != nil && n.Trigger.Poll.Request != nil:
		rq, params, resp = pluginkit.MergeRequests(n.Request, n.Trigger.Poll.Request), n.Parameters, n.Trigger.Poll.Response
	case n.Trigger != nil:
		return errors.New("only poll triggers with a request run locally; webhook and event triggers start in Core")
	default:
		o, ok := n.Operation(operation)
		if !ok {
			var ids []string
			for _, x := range n.Operations {
				ids = append(ids, x.ID)
			}
			return fmt.Errorf("choose one of %s's operations: %s", n.Title, strings.Join(ids, ", "))
		}
		if o.Handler != "" {
			return fmt.Errorf("%s runs the handler %s; test handlers with deno test (see the plugins repository's docs)", o.Title, o.Handler)
		}
		if _, ok := in.Parameters["operation"]; !ok && len(n.Operations) > 1 {
			in.Parameters["operation"] = o.ID
		}
		rq, params, resp = pluginkit.MergeRequests(n.Request, o.Request), append(slices.Clone(n.Parameters), o.Parameters...), o.Response
	}
	// The credential's type: what it adds to requests, and which of its
	// values are secret.
	var cred *pluginkit.CredentialType
	secrets := []string{}
	for _, slot := range n.Credentials {
		for _, t := range slot.Types {
			if x, ok := m.Credential(t); ok && (in.Type == "" || in.Type == t) && cred == nil {
				x := x
				cred = &x
			}
		}
	}
	public := map[string]any{}
	for k, v := range in.Credential {
		public[k] = v
	}
	if cred != nil {
		for _, f := range cred.Fields {
			if f.Type == "secret" {
				if s, ok := in.Credential[f.ID].(string); ok && s != "" {
					secrets = append(secrets, s)
				}
				delete(public, f.ID)
			}
		}
	} else {
		// Without a type, every credential value is treated as secret.
		for _, v := range in.Credential {
			if s, ok := v.(string); ok && s != "" {
				secrets = append(secrets, s)
			}
		}
		public = map[string]any{}
	}
	redact := func(s string) string {
		for _, x := range secrets {
			if len(x) >= 3 {
				s = strings.ReplaceAll(s, x, "[redacted]")
			}
		}
		return s
	}
	var held pluginkit.Held
	for i, item := range in.Items {
		vars := map[string]any{"$json": item, "$item": item, "$credential": public}
		p := map[string]any{}
		for k, v := range in.Parameters {
			x, err := evalTemplate(v, vars)
			if err != nil {
				return fmt.Errorf("parameter %s: %w", k, err)
			}
			p[k] = x
		}
		vars["$parameter"] = p
		req, err := pluginkit.BuildRequest(ctx, &rq, params, p, func(v any) (any, error) { return evalTemplate(v, vars) })
		if err != nil {
			return fmt.Errorf("item %d: %w", i, err)
		}
		if cred != nil && len(cred.Auth) > 0 {
			if held.Token == "" {
				if held, err = signIn(ctx, m, cred, public, in.Credential, send); err != nil {
					return errors.New(redact(err.Error()))
				}
				if send {
					secrets = append(secrets, held.Token)
				}
			}
			if err := applyCredential(req, cred.Auth, in.Credential, held); err != nil {
				return err
			}
		}
		var body []byte
		if req.Body != nil && req.Body != http.NoBody {
			body, _ = io.ReadAll(req.Body)
			req.Body = io.NopCloser(strings.NewReader(string(body)))
		}
		fmt.Fprintf(c.Stdout, "Item %d: %s %s\n", i, req.Method, redact(req.URL.String()))
		names := make([]string, 0, len(req.Header))
		for k := range req.Header {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			fmt.Fprintf(c.Stdout, "  %s: %s\n", k, redact(strings.Join(req.Header[k], ", ")))
		}
		if len(body) > 0 {
			fmt.Fprintf(c.Stdout, "  %s\n", redact(string(body)))
		}
		if !send {
			continue
		}
		if !hostAllowed(m, cred, public, req.URL.Hostname()) {
			return fmt.Errorf("%s may not reach %s: add it to egress", m.Name, req.URL.Host)
		}
		client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Host != via[0].URL.Host {
				return errors.New("redirect to another host")
			}
			return nil
		}}
		res, err := client.Do(req)
		if err != nil {
			return errors.New(redact(err.Error()))
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		if err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "  → %s\n", res.Status)
		var out any = string(raw)
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			out = parsed
		}
		items := out
		if resp != nil && resp.Items != "" && !strings.Contains(resp.Items, "{{") {
			items = lookupPath(map[string]any{"body": out, "statusCode": float64(res.StatusCode)}, resp.Items)
		}
		pretty, _ := json.MarshalIndent(items, "  ", "  ")
		fmt.Fprintf(c.Stdout, "  %s\n", redact(string(pretty)))
		if res.StatusCode >= 400 {
			return fmt.Errorf("the service answered %s", res.Status)
		}
	}
	if !send {
		fmt.Fprintln(c.Stdout, "Not sent. Add --send to send it and see the items.")
	} else if resp != nil && resp.Pagination != nil {
		fmt.Fprintln(c.Stdout, "Only the first page was requested; Core follows the rest.")
	}
	return nil
}

// applyCredential adds a plugin credential to a request, as Core does.
func applyCredential(req *http.Request, auths []pluginkit.Auth, v map[string]any, held pluginkit.Held) error {
	return pluginkit.ApplyCredential(req, auths, stringValues(v), held)
}

func stringValues(v map[string]any) map[string]string {
	values := map[string]string{}
	for k, x := range v {
		if x != nil {
			values[k] = fmt.Sprint(x)
		}
	}
	return values
}

// signIn signs in for a token-exchange credential's token, as Core does;
// without send it only shows where the token would go.
func signIn(ctx context.Context, m *pluginkit.Manifest, cred *pluginkit.CredentialType, public, v map[string]any, send bool) (pluginkit.Held, error) {
	var x *pluginkit.TokenExchange
	for _, a := range cred.Auth {
		if a.Type == "token-exchange" {
			x = a.Exchange
		}
	}
	if x == nil {
		return pluginkit.Held{}, nil
	}
	if !send {
		return pluginkit.Held{Token: "[token from signing in]"}, nil
	}
	req, err := x.Request(ctx, stringValues(v))
	if err != nil {
		return pluginkit.Held{}, err
	}
	if req.URL.Scheme != "https" || !hostAllowed(m, cred, public, req.URL.Hostname()) {
		return pluginkit.Held{}, fmt.Errorf("%s may not sign in at %s", m.Name, req.URL.Host)
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return pluginkit.Held{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	token, _, err := x.Answer(res.StatusCode, body)
	return pluginkit.Held{Token: token}, err
}

// hostAllowed says whether a host is in the plugin's egress or the
// credential's hosts.
func hostAllowed(m *pluginkit.Manifest, cred *pluginkit.CredentialType, public map[string]any, host string) bool {
	values := map[string]string{}
	for k, v := range public {
		values[k] = fmt.Sprint(v)
	}
	hosts := m.Hosts(values)
	if cred != nil {
		// The credential's own hosts, filled in from its values ({url},
		// www.zohoapis.{dc}).
		for _, h := range cred.Hosts {
			x := pluginkit.Expand(h, values)
			if strings.Contains(x, "://") {
				x = pluginkit.URLHost(x)
			}
			hosts = append(hosts, x)
		}
	}
	for _, h := range hosts {
		h = strings.ToLower(h)
		if h == strings.ToLower(host) || (strings.HasPrefix(h, "*.") && strings.HasSuffix(strings.ToLower(host), h[1:])) {
			return true
		}
	}
	return false
}

func lookupPath(v any, path string) any {
	for _, part := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[part]
	}
	return v
}

var exprPattern = regexp.MustCompile(`\{\{(.*?)\}\}`)

// evalTemplate evaluates the {{ }} expressions in a template value with
// JavaScript, as Core does: a string that is one expression gives its
// value, others the text with each expression's value in place.
func evalTemplate(v any, vars map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		if !strings.Contains(x, "{{") {
			return x, nil
		}
		vm := goja.New()
		for k, val := range vars {
			if err := vm.Set(k, val); err != nil {
				return nil, err
			}
		}
		eval := func(expr string) (any, error) {
			res, err := vm.RunString("(" + expr + ")")
			if err != nil {
				return nil, fmt.Errorf("{{%s}}: %v", expr, err)
			}
			return res.Export(), nil
		}
		if m := exprPattern.FindStringSubmatch(x); m != nil && m[0] == strings.TrimSpace(x) {
			return eval(m[1])
		}
		var failed error
		out := exprPattern.ReplaceAllStringFunc(x, func(s string) string {
			r, err := eval(exprPattern.FindStringSubmatch(s)[1])
			if err != nil {
				failed = err
				return ""
			}
			switch y := r.(type) {
			case nil:
				return ""
			case string:
				return y
			}
			b, _ := json.Marshal(r)
			return strings.Trim(string(b), `"`)
		})
		return out, failed
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			r, err := evalTemplate(e, vars)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := evalTemplate(e, vars)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}
