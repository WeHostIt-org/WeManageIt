package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/pluginkit"
)

// Running plugin node operations (plugin API 7): declarative operations
// are sent here, in Go, through the node's Credential or the plugin's
// connection; handler operations run the plugin's node handler once per
// 100 items.

const (
	// pluginConcurrency is how many requests a node sends at once.
	pluginConcurrency = 4
	// pluginPages bounds pagination when the operation sets no max.
	pluginPages    = 100
	maxPluginPages = 1000
	// handlerBatch is how many items one handler call gets.
	handlerBatch  = 100
	pluginTimeout = 30 * time.Second
)

// pluginUse is how a plugin node run reaches its service.
type pluginUse struct {
	access plugins.NodeAccess
	// slot is the Credential slot used, "" for the plugin's connection.
	slot string
	// fields are $credential: the Credential's or connection's values
	// that are not secret.
	fields map[string]any
	// direct is set when the node uses neither: requests go through the
	// Flows egress client to the plugin's egress hosts.
	direct bool
}

// pluginUse resolves the node's credential: its first slot with one
// picked, or the plugin's only connection when a slot takes one.
func (r *graphRun) pluginUse(ctx context.Context, c *NodeCall, t apiNode, action, workspaceRole string) (*pluginUse, error) {
	if r.m.Plugins == nil {
		return nil, errors.New("plugin nodes are unavailable")
	}
	u := &pluginUse{access: plugins.NodeAccess{UserID: r.actor.ID, Workspace: r.p.WorkspaceID, Plugin: t.plugin.ID, Action: action,
		WorkspaceRole: workspaceRole, Flow: r.p.Name, Node: c.Node.Name, Run: r.id}}
	for _, s := range t.node.Credentials {
		ref := credentialRef(c.Node, s.Name)
		takesConn := slices.Contains(s.Types, "connection")
		switch {
		case strings.HasPrefix(ref, "connection:"):
			if !takesConn {
				return nil, fmt.Errorf("%s takes a Credential, not a connection", cmpOr(s.Label, s.Name))
			}
			u.access.Connection = strings.TrimPrefix(ref, "connection:")
		case ref != "":
			info, err := c.Credential(ctx, s.Name)
			if err != nil {
				return nil, err
			}
			use, _ := c.use(s.Name)
			u.access.Credential, u.slot, u.fields = &use, s.Name, info.Fields
			return u, nil
		case takesConn && !t.plugin.Manifest.Connection.Multiple:
		case s.Required:
			return nil, fmt.Errorf("choose a %s", strings.ToLower(cmpOr(s.Label, "credential")))
		default:
			continue
		}
		fields, err := r.m.Plugins.NodeConnection(ctx, u.access)
		if err != nil {
			return nil, err
		}
		u.fields = fields
		return u, nil
	}
	u.direct = true
	return u, nil
}

// pluginOperation runs one operation of an API 7 node.
func (r *graphRun) pluginOperation(ctx context.Context, c *NodeCall, t apiNode, o pluginkit.Operation) ([][]Item, error) {
	mf := &t.plugin.Manifest
	action := mf.DefaultAction(o)
	use, err := r.pluginUse(ctx, c, t, action, o.WorkspaceRole)
	if err != nil {
		return nil, err
	}
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	if o.Mode == "once" {
		in = in[:1]
	}
	if action == "infra" {
		if _, err := r.pluginGate(ctx, c, t, o, len(in)); err != nil {
			return nil, err
		}
	}
	var out [][]Item
	if o.Handler != "" {
		out, err = r.pluginHandler(ctx, c, t, o, use, in)
	} else {
		var items []Item
		items, err = r.pluginRequests(ctx, c, t, o, use, len(in))
		out = one(items)
	}
	// A handler run is audited by the plugins module.
	if action != "read" && o.Handler == "" {
		r.m.Plugins.AuditNodeRequest(ctx, use.access, t.node.ID+"/"+o.ID, err)
	}
	return out, err
}

// pluginGate asks for an Approval of an infrastructure operation, as
// WeManageIt's own infrastructure nodes do, on every run.
func (r *graphRun) pluginGate(ctx context.Context, c *NodeCall, t apiNode, o pluginkit.Operation, n int) (approved, error) {
	u, err := r.runUser(ctx)
	if err != nil {
		return approved{}, err
	}
	var ops []gateOp
	for i := range min(n, 20) {
		p, err := c.ParamsFor(i)
		if err != nil {
			return approved{}, err
		}
		ops = append(ops, gateOp{Label: o.Title + " " + describeParams(t, o, p)})
	}
	if n > 20 {
		ops = append(ops, gateOp{Label: fmt.Sprintf("and %d more", n-20)})
	}
	return r.gate(ctx, c, u, t.plugin.Manifest.Name+": "+o.Title, ops)
}

// describeParams says what an operation acts on for an Approval: its
// parameters' values, briefly.
func describeParams(t apiNode, o pluginkit.Operation, p map[string]any) string {
	var parts []string
	for _, x := range append(slices.Clone(t.node.Parameters), o.Parameters...) {
		v, ok := p[x.Name]
		if !ok || v == nil || v == "" {
			continue
		}
		s := str(v)
		if len(s) > 60 {
			s = s[:60] + "…"
		}
		parts = append(parts, cmpOr(x.Label, x.Name)+" "+s)
	}
	if len(parts) == 0 {
		return ""
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// pluginRequests sends a declarative operation's request for each item,
// at most pluginConcurrency at once or in the operation's batches.
func (r *graphRun) pluginRequests(ctx context.Context, c *NodeCall, t apiNode, o pluginkit.Operation, use *pluginUse, n int) ([]Item, error) {
	size, interval := pluginConcurrency, time.Duration(0)
	if b := o.Batch; b != nil {
		if b.Size > 0 {
			size = min(b.Size, pluginConcurrency)
		}
		if d, err := time.ParseDuration(b.Interval); err == nil {
			interval = d
		}
	}
	results := make([][]Item, n)
	errs := make([]error, n)
	for start := 0; start < n; start += size {
		if start > 0 && interval > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(interval):
			}
		}
		var wg sync.WaitGroup
		for i := start; i < min(start+size, n); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i], errs[i] = r.pluginItem(ctx, c, t, o, use, i)
			}()
		}
		wg.Wait()
		for i := start; i < min(start+size, n); i++ {
			if errs[i] != nil {
				if n > 1 {
					return nil, fmt.Errorf("item %d: %w", i, errs[i])
				}
				return nil, errs[i]
			}
		}
	}
	out := []Item{}
	for i, items := range results {
		for k := range items {
			items[k].PairedItem = []Pair{{Item: i}}
		}
		out = append(out, items...)
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the responses gave more than %d items", maxNodeItems)
		}
	}
	return out, nil
}

// pluginVars are the variables a plugin's templates see for item i.
func pluginVars(p, fields map[string]any) map[string]any {
	if fields == nil {
		fields = map[string]any{}
	}
	return map[string]any{"$parameter": p, "$credential": fields}
}

// pluginItem sends item i's request and its further pages.
func (r *graphRun) pluginItem(ctx context.Context, c *NodeCall, t apiNode, o pluginkit.Operation, use *pluginUse, i int) ([]Item, error) {
	p, err := c.ParamsFor(i)
	if err != nil {
		return nil, err
	}
	vars := pluginVars(p, use.fields)
	var item map[string]any
	if in := c.input0(); i < len(in) {
		item = in[i].JSON
	}
	vars["$item"] = item
	params := append(slices.Clone(t.node.Parameters), o.Parameters...)
	base := pluginkit.MergeRequests(t.node.Request, o.Request)
	resp := o.Response
	if resp == nil {
		resp = &pluginkit.Response{}
	}
	return r.pluginPages(ctx, c, t, use, &base, params, p, resp, vars, i)
}

// pluginPages sends a request, following resp's pagination.
func (r *graphRun) pluginPages(ctx context.Context, c *NodeCall, t apiNode, use *pluginUse, base *pluginkit.Request, params []pluginkit.NodeParam,
	p map[string]any, resp *pluginkit.Response, vars map[string]any, i int) ([]Item, error) {
	pg := resp.Pagination
	pages := 1
	if pg != nil {
		pages = pluginPages
		if pg.Max > 0 {
			pages = min(pg.Max, maxPluginPages)
		}
	}
	var page any
	if pg != nil && (pg.Type == "offset" || pg.Type == "page") {
		start := pg.Start
		if pg.Type == "page" && start == 0 {
			start = 1
		}
		page = start
	}
	next := ""
	out := []Item{}
	for n := 0; n < pages; n++ {
		req, err := c.pluginRequest(ctx, base, params, p, vars, i)
		if err != nil {
			return nil, err
		}
		if next != "" {
			if req.URL, err = url.Parse(next); err != nil {
				return nil, fmt.Errorf("the next page's address: %w", err)
			}
		} else if page != nil || (pg != nil && n > 0 && pg.Type == "cursor") {
			if err := sendValue(req, pg.Send, page); err != nil {
				return nil, err
			}
		}
		res, err := r.pluginSend(ctx, c, t, use, req)
		if err != nil {
			return nil, err
		}
		rv := res.value()
		vars["$response"] = rv
		if e := resp.Errors; e != nil && e.When != "" {
			bad, err := c.evalBool(e.When, i, vars)
			if err != nil {
				return nil, fmt.Errorf("errors.when: %w", err)
			}
			if bad {
				msg := "the service reported an error"
				if e.Message != "" {
					if v, err := c.EvalWith(e.Message, i, vars); err == nil {
						msg = str(v)
					}
				}
				return nil, errors.New(msg)
			}
		}
		items, err := c.pluginItems(resp, rv, i, vars)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the responses gave more than %d items", maxNodeItems)
		}
		if pg == nil || len(items) == 0 {
			break
		}
		if pg.While != "" {
			more, err := c.evalBool(pg.While, i, vars)
			if err != nil {
				return nil, fmt.Errorf("pagination.while: %w", err)
			}
			if !more {
				break
			}
		}
		switch pg.Type {
		case "offset":
			step := pg.Step
			if step == 0 {
				step = len(items)
			}
			page = page.(int) + step
		case "page":
			page = page.(int) + max(pg.Step, 1)
		case "cursor":
			v, _ := pluginPath(c, pg.Cursor, rv, i, vars)
			if v == nil || v == "" {
				return out, nil
			}
			page = v
		case "nextUrl":
			v, _ := pluginPath(c, pg.Next, rv, i, vars)
			if str(v) == "" {
				return out, nil
			}
			u, err := req.URL.Parse(str(v))
			if err != nil {
				return nil, fmt.Errorf("the next page's address: %w", err)
			}
			next = u.String()
		case "linkHeader":
			next = linkNext(str(res.Headers["link"]), req.URL)
			if next == "" {
				return out, nil
			}
		}
	}
	return out, nil
}

// evalBool evaluates a condition template.
func (c *NodeCall) evalBool(template string, i int, vars map[string]any) (bool, error) {
	v, err := c.EvalWith(template, i, vars)
	if err != nil {
		return false, err
	}
	switch x := v.(type) {
	case bool:
		return x, nil
	case nil:
		return false, nil
	case string:
		return x != "" && x != "false", nil
	case float64:
		return x != 0, nil
	}
	return true, nil
}

// pluginPath reads a value of the response: a path such as body.next, or
// an expression.
func pluginPath(c *NodeCall, path string, rv map[string]any, i int, vars map[string]any) (any, error) {
	if strings.Contains(path, "{{") {
		return c.EvalWith(path, i, vars)
	}
	v, _ := lookup(rv, path)
	return v, nil
}

var linkPattern = regexp.MustCompile(`<([^>]+)>\s*;[^,]*rel="?next"?`)

// linkNext is a Link header's rel=next address.
func linkNext(h string, base *url.URL) string {
	m := linkPattern.FindStringSubmatch(h)
	if m == nil {
		return ""
	}
	u, err := base.Parse(m[1])
	if err != nil {
		return ""
	}
	return u.String()
}

// pluginItems turns a response into items, by resp's items and map.
func (c *NodeCall) pluginItems(resp *pluginkit.Response, rv map[string]any, i int, vars map[string]any) ([]Item, error) {
	path := resp.Items
	if path == "" {
		path = "body"
	}
	v, err := pluginPath(c, path, rv, i, vars)
	if err != nil {
		return nil, fmt.Errorf("response.items: %w", err)
	}
	var list []any
	switch x := v.(type) {
	case nil:
		return []Item{}, nil
	case []any:
		list = x
	default:
		list = []any{x}
	}
	out := make([]Item, 0, len(list))
	for _, e := range list {
		if resp.Map != nil {
			vars["$item"] = e
			m, err := c.evalTemplate(resp.Map, i, vars)
			if err != nil {
				return nil, fmt.Errorf("response.map: %w", err)
			}
			e = m
		}
		obj, ok := e.(map[string]any)
		if !ok {
			obj = map[string]any{"value": e}
		}
		if b, _ := json.Marshal(obj); len(b) > maxItemBytes {
			return nil, errors.New("an item is larger than 1 MiB")
		}
		out = append(out, Item{JSON: obj})
	}
	return out, nil
}

// evalTemplate evaluates every {{ }} in a template value: a string, or
// the strings in an object or list.
func (c *NodeCall) evalTemplate(v any, i int, vars map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		if !strings.Contains(x, "{{") {
			return x, nil
		}
		return c.EvalWith(x, i, vars)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			v, err := c.evalTemplate(e, i, vars)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for k, e := range x {
			v, err := c.evalTemplate(e, i, vars)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	}
	return v, nil
}

// pluginRequest builds a declarative request: the merged request's
// templates evaluated, with each parameter's send added.
func (c *NodeCall) pluginRequest(ctx context.Context, rq *pluginkit.Request, params []pluginkit.NodeParam, p, vars map[string]any, i int) (*http.Request, error) {
	if rq == nil {
		return nil, errors.New("the operation has no request")
	}
	evalStr := func(s string) (string, error) {
		v, err := c.evalTemplate(s, i, vars)
		return str(v), err
	}
	target, err := evalStr(rq.URL)
	if err != nil {
		return nil, fmt.Errorf("request url: %w", err)
	}
	if rq.BaseURL != "" && !strings.Contains(target, "://") {
		baseURL, err := evalStr(rq.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("request baseUrl: %w", err)
		}
		target = strings.TrimSuffix(baseURL, "/") + "/" + strings.TrimPrefix(target, "/")
	}
	query, headers := url.Values{}, http.Header{}
	for k, v := range rq.Query {
		x, err := c.evalTemplate(v, i, vars)
		if err != nil {
			return nil, fmt.Errorf("request query %s: %w", k, err)
		}
		if x != nil && x != "" {
			query.Set(k, str(x))
		}
	}
	for k, v := range rq.Headers {
		x, err := evalStr(v)
		if err != nil {
			return nil, fmt.Errorf("request header %s: %w", k, err)
		}
		headers.Set(k, x)
	}
	var body any
	if rq.Body != nil {
		if body, err = c.evalTemplate(rq.Body, i, vars); err != nil {
			return nil, fmt.Errorf("request body: %w", err)
		}
	}
	shown := func(x pluginkit.NodeParam) bool {
		for k, want := range x.ShowWhen {
			if !slices.ContainsFunc(want, func(w any) bool { return fmt.Sprint(w) == fmt.Sprint(p[k]) }) {
				return false
			}
		}
		return true
	}
	for _, x := range params {
		if x.Send == nil || !shown(x) {
			continue
		}
		v, ok := p[x.Name]
		if !ok || v == nil {
			v = x.Default
		}
		if v == nil || v == "" {
			continue
		}
		v = convertSend(v, x.Send.Type)
		name := cmpOr(x.Send.Name, x.Name)
		switch x.Send.In {
		case "query":
			query.Set(name, str(v))
		case "header":
			headers.Set(name, str(v))
		case "path":
			target = strings.ReplaceAll(target, "{"+name+"}", url.PathEscape(str(v)))
		default:
			obj, _ := body.(map[string]any)
			if obj == nil {
				obj = map[string]any{}
			}
			setPath(obj, name, v)
			body = obj
		}
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http(s) address", target)
	}
	q := u.Query()
	for k, v := range query {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	method := strings.ToUpper(cmpOr(rq.Method, "GET"))
	var reader *bytes.Reader
	if body != nil && method != "GET" && method != "HEAD" {
		var b []byte
		if rq.BodyType == "form" {
			form := url.Values{}
			if obj, ok := body.(map[string]any); ok {
				for k, v := range obj {
					form.Set(k, str(v))
				}
			}
			b = []byte(form.Encode())
			headers.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			if b, err = json.Marshal(body); err != nil {
				return nil, err
			}
			headers.Set("Content-Type", "application/json")
		}
		reader = bytes.NewReader(b)
	}
	var req *http.Request
	if reader != nil {
		req, err = http.NewRequestWithContext(ctx, method, u.String(), reader)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, u.String(), http.NoBody)
	}
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header[k] = v
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	return req, nil
}

// convertSend converts a value to a send's type.
func convertSend(v any, typ string) any {
	switch typ {
	case "string":
		return str(v)
	case "number":
		if n, ok := num(v); ok {
			return n
		}
	case "boolean":
		switch x := v.(type) {
		case bool:
			return x
		case string:
			return x == "true"
		}
	case "json":
		if s, ok := v.(string); ok {
			var out any
			if json.Unmarshal([]byte(s), &out) == nil {
				return out
			}
		}
	}
	return v
}

// setPath sets a dotted path in an object, making the objects on the way.
func setPath(obj map[string]any, path string, v any) {
	parts := strings.Split(path, ".")
	for _, k := range parts[:len(parts)-1] {
		next, ok := obj[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			obj[k] = next
		}
		obj = next
	}
	obj[parts[len(parts)-1]] = v
}

// sendValue puts a pagination value where the pagination's send says.
func sendValue(req *http.Request, s *pluginkit.Send, v any) error {
	if s == nil || v == nil {
		return nil
	}
	switch s.In {
	case "query", "":
		q := req.URL.Query()
		q.Set(s.Name, str(v))
		req.URL.RawQuery = q.Encode()
	case "header":
		req.Header.Set(s.Name, str(v))
	case "body":
		var obj map[string]any
		if req.Body != nil && req.Body != http.NoBody {
			b, err := req.GetBody()
			if err == nil {
				_ = json.NewDecoder(b).Decode(&obj)
			}
		}
		if obj == nil {
			obj = map[string]any{}
		}
		setPath(obj, s.Name, v)
		b, err := json.Marshal(obj)
		if err != nil {
			return err
		}
		req.Body, req.ContentLength = readCloser(b), int64(len(b))
		req.GetBody = func() (rc io.ReadCloser, err error) { return readCloser(b), nil }
		req.Header.Set("Content-Type", "application/json")
	default:
		return fmt.Errorf("pagination cannot send in %s", s.In)
	}
	return nil
}

// pluginSend sends one request the node's way, retrying 429 and 5xx up
// to three times.
func (r *graphRun) pluginSend(ctx context.Context, c *NodeCall, t apiNode, use *pluginUse, req *http.Request) (httpResponse, error) {
	if err := pluginHostAllowed(&t.plugin.Manifest, use, req.URL); err != nil {
		return httpResponse{}, err
	}
	for name, v := range req.Header {
		if secretHeaderName(name) {
			r.addSecret(v...)
		}
	}
	for attempt := 1; ; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, pluginTimeout)
		try := req.Clone(rctx)
		if req.GetBody != nil {
			try.Body, _ = req.GetBody()
		}
		var resp *http.Response
		var err error
		switch {
		case use.access.Credential != nil:
			resp, err = c.HTTP(rctx, use.slot, try)
		case use.direct:
			resp, err = r.m.egressClient(rctx, pluginTimeout).Do(try)
		default:
			resp, err = r.m.Plugins.NodeRequest(rctx, use.access, try)
		}
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return httpResponse{}, ctx.Err()
			}
			return httpResponse{}, fmt.Errorf("%s %s: %w", req.Method, req.URL.Redacted(), unwrapURLError(err))
		}
		out, err := readResponse(resp, "auto")
		resp.Body.Close()
		cancel()
		if err != nil {
			return httpResponse{}, err
		}
		if (out.StatusCode == http.StatusTooManyRequests || out.StatusCode >= 500) && attempt < 4 {
			wait := retryAfter(resp.Header.Get("Retry-After"), attempt)
			c.Logf("%s answered %d; trying again in %s.", req.URL.Host, out.StatusCode, wait)
			select {
			case <-ctx.Done():
				return httpResponse{}, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		if out.StatusCode >= 400 {
			body := strings.TrimSpace(str(out.Body))
			if len(body) > 300 {
				body = body[:300] + "…"
			}
			return httpResponse{}, &statusError{code: out.StatusCode, body: body}
		}
		return out, nil
	}
}

// pluginHostAllowed checks a request's host is one the plugin may reach:
// an egress host (with the Credential's or connection's values for
// {field} entries). The Credentials service and the plugins module check
// again as they send.
func pluginHostAllowed(mf *pluginkit.Manifest, use *pluginUse, u *url.URL) error {
	values := map[string]string{}
	for k, v := range use.fields {
		values[k] = str(v)
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range mf.Hosts(values) {
		h = strings.ToLower(h)
		if hh, _, err := net.SplitHostPort(h); err == nil {
			h = hh
		}
		if h == host || (strings.HasPrefix(h, "*.") && strings.HasSuffix(host, h[1:])) {
			return nil
		}
	}
	if use.access.Credential != nil {
		// A plugin Credential type's own hosts are in egress already; a
		// built-in type's allowed hosts are the Credential's to decide.
		return nil
	}
	return fmt.Errorf("%s may not reach %s", mf.Name, u.Host)
}

// pluginHandler runs a handler operation: the plugin's node handler,
// once per 100 items.
func (r *graphRun) pluginHandler(ctx context.Context, c *NodeCall, t apiNode, o pluginkit.Operation, use *pluginUse, in []Item) ([][]Item, error) {
	var outs [][]Item
	for start := 0; start < len(in); start += handlerBatch {
		batch := []any{}
		for i := start; i < min(start+handlerBatch, len(in)); i++ {
			p, err := c.ParamsFor(i)
			if err != nil {
				return nil, err
			}
			batch = append(batch, map[string]any{"json": in[i].JSON, "parameters": p, "index": i})
		}
		input := map[string]any{"items": batch, "operation": o.ID,
			"node":      map[string]any{"type": t.spec.Type, "operation": o.ID, "name": c.Node.Name},
			"execution": map[string]any{"id": r.id, "flow": r.p.FlowID}, "credential": use.fields,
			"continueOnFail": c.Node.Settings.OnError == "continue" || c.Node.Settings.OnError == "errorOutput"}
		raw, err := r.m.Plugins.RunNode(ctx, use.access, o.Handler, input)
		if err != nil {
			return nil, err
		}
		got, err := handlerOutputs(raw)
		if err != nil {
			return nil, fmt.Errorf("%s returned %w", o.Handler, err)
		}
		for k, items := range got {
			for len(outs) <= k {
				outs = append(outs, []Item{})
			}
			outs[k] = append(outs[k], items...)
		}
	}
	if len(outs) == 0 {
		outs = [][]Item{{}}
	}
	return outs[:1], nil
}

// handlerOutputs reads a node handler's {items} or {outputs}.
func handlerOutputs(raw json.RawMessage) ([][]Item, error) {
	var res struct {
		Items   []handlerItem   `json:"items"`
		Outputs [][]handlerItem `json:"outputs"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("something other than {items} or {outputs}: %v", err)
	}
	if res.Outputs == nil {
		res.Outputs = [][]handlerItem{res.Items}
	}
	out := make([][]Item, len(res.Outputs))
	for k, list := range res.Outputs {
		out[k] = []Item{}
		for _, h := range list {
			it := Item{JSON: h.JSON}
			if it.JSON == nil {
				it.JSON = map[string]any{}
			}
			if b, _ := json.Marshal(it.JSON); len(b) > maxItemBytes {
				return nil, errors.New("an item larger than 1 MiB")
			}
			switch x := h.PairedItem.(type) {
			case float64:
				it.PairedItem = []Pair{{Item: int(x)}}
			case map[string]any:
				if n, ok := num(x["item"]); ok {
					it.PairedItem = []Pair{{Item: int(n)}}
				}
			}
			out[k] = append(out[k], it)
		}
		if len(out[k]) > maxNodeItems {
			return nil, fmt.Errorf("more than %d items", maxNodeItems)
		}
	}
	return out, nil
}

type handlerItem struct {
	JSON       map[string]any `json:"json"`
	PairedItem any            `json:"pairedItem"`
}

func readCloser(b []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(b)) }
