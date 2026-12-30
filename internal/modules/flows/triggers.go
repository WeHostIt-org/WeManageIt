package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/routes"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Webhook and Form nodes start runs from HTTP requests, on routes their
// Flow owns (routes/flowroutes.go): saving a graph Flow syncs one route
// per node, and a request starts the run at that node. Respond to Webhook
// sends the caller a response while the run carries on.

func init() {
	for _, t := range []NodeType{webhookTrigger{}, formTrigger{}, respondNode{}} {
		registerNode(t)
	}
}

// flow_responses keeps what Respond to Webhook nodes send, until the
// route waiting for the run reads it.
const schemaResponses = `
CREATE TABLE IF NOT EXISTS flow_responses (
 job_id uuid PRIMARY KEY, status integer NOT NULL, headers jsonb NOT NULL, body bytea NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
`

// RouteSync keeps the routes a graph Flow's Webhook and Form nodes are
// served on; the routes module provides it.
type RouteSync interface {
	SyncManaged(ctx context.Context, tx pgx.Tx, flowID, workspaceID, flowName, ownerID string, want []routes.ManagedRoute) error
	RemoveManaged(ctx context.Context, tx pgx.Tx, flowID string) error
	// Managed is the address of a Webhook node's route and whether it has a
	// signing secret; RotateManaged gives it a new one.
	Managed(ctx context.Context, flowID, nodeID string) (path string, secret bool, err error)
	RotateManaged(ctx context.Context, flowID, nodeID string) (string, error)
}

var (
	webhookMethods  = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "ANY"}
	webhookAuths    = []string{"token", "signature", "user", "none"}
	webhookResponds = []string{"immediately", "whenFinished", "respondNode"}
	formAfter       = []string{"message", "redirect", "respondNode"}
)

const maxResponseBody = 10 << 20

// webhookTrigger starts a run for each request to its route.
type webhookTrigger struct{}

func (webhookTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.webhook", Version: 1, Title: "Webhook", Group: "trigger", Trigger: true, Mode: "once", Icon: "webhook", Docs: "flow-nodes/webhook.md",
		Description: "Starts the Flow when its URL below /r is called; the request is the item: headers, params, query and body.",
		Parameters: []ParamSpec{
			{Name: "method", Label: "Method", Type: "options", Options: webhookMethods, Default: "POST"},
			{Name: "path", Label: "Path", Type: "string", Required: true, Description: "Below /r, such as /orders/:id; :id becomes params.id."},
			{Name: "auth", Label: "Authentication", Type: "options", Options: webhookAuths, Default: "token",
				Description: "A webhook token, a signature with the route's secret, a signed-in user, or none."},
			{Name: "respond", Label: "Respond", Type: "options", Options: webhookResponds, Default: "immediately",
				Description: "At once with the run's ID, with the result when the Flow finishes, or with what a Respond to Webhook node sends."},
			{Name: "responseCode", Label: "Response code", Type: "number", Default: 202, ShowWhen: show("respond", "immediately")},
			{Name: "timeout", Label: "Wait (seconds)", Type: "number", Default: 60, ShowWhen: show("respond", []string{"whenFinished", "respondNode"}),
				Description: "Up to 300; a run still going then is answered with its ID."},
		}}
}
func (webhookTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (webhookTrigger) Check(n *Node, problem func(string, ...any)) {
	if m := strings.ToUpper(paramString(n, "method")); m != "" && !slices.Contains(webhookMethods, m) {
		problem("method is one of %s, not %q", strings.Join(webhookMethods, ", "), m)
	}
	checkOption(n, "auth", webhookAuths, problem)
	checkOption(n, "respond", webhookResponds, problem)
	if _, err := routes.CleanPath(paramString(n, "path")); err != nil || strings.Trim(paramString(n, "path"), "/ ") == "" {
		problem("give a path such as /orders/:id, of letters, digits, . _ ~ and - and :parameters")
	}
	if c, ok := n.Parameters["responseCode"].(float64); ok && (c < 200 || c > 299) {
		problem("respond at once with a 2xx code")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > 300) {
		problem("wait 1 to 300 seconds")
	}
}
func (webhookTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// formTrigger serves a form below /form and starts a run for each
// submission.
type formTrigger struct{}

func (formTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.form", Version: 1, Title: "Form", Group: "trigger", Trigger: true, Mode: "once", Icon: "form", Docs: "flow-nodes/form.md",
		Description: "Serves a form at /form/<path>; each submission starts the Flow with the fields and submittedAt.",
		Parameters: []ParamSpec{
			{Name: "path", Label: "Path", Type: "string", Required: true, Description: "The form's address below /form, such as /access-request."},
			{Name: "title", Label: "Title", Type: "string", Required: true},
			{Name: "description", Label: "Description", Type: "markdown"},
			{Name: "form", Label: "Fields", Type: "schema", Required: true},
			{Name: "buttonLabel", Label: "Button label", Type: "string", Default: "Submit"},
			{Name: "auth", Label: "Who may submit", Type: "options", Options: []string{"none", "user"}, Default: "none",
				Description: "Anyone with the link, or only signed-in users."},
			{Name: "afterSubmit", Label: "After submit", Type: "options", Options: formAfter, Default: "message"},
			{Name: "message", Label: "Message", Type: "string", Default: "Thank you; your response was sent.", ShowWhen: show("afterSubmit", "message")},
			{Name: "redirect", Label: "Redirect to", Type: "string", ShowWhen: show("afterSubmit", "redirect"), Description: "An https address."},
		}}
}
func (formTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (formTrigger) Check(n *Node, problem func(string, ...any)) {
	if _, err := routes.CleanPath(paramString(n, "path")); err != nil || strings.Trim(paramString(n, "path"), "/ ") == "" || strings.Contains(paramString(n, "path"), ":") {
		problem("give a path such as /access-request, of letters, digits, . _ ~ and -")
	}
	if t := strings.TrimSpace(paramString(n, "title")); t == "" || len(t) > 200 {
		problem("give the form a title of up to 200 characters")
	}
	if len(paramString(n, "description")) > 10000 {
		problem("a form description is at most 10000 characters")
	}
	if _, err := formSchema(n); err != nil {
		problem("fields: %v", err)
	}
	checkOption(n, "auth", []string{"none", "user"}, problem)
	checkOption(n, "afterSubmit", formAfter, problem)
	if paramString(n, "afterSubmit") == "redirect" {
		if u, err := url.Parse(paramString(n, "redirect")); err != nil || u.Scheme != "https" || u.Host == "" {
			problem("redirect to an https address")
		}
	}
	if len(paramString(n, "buttonLabel")) > 40 || len(paramString(n, "message")) > 1000 {
		problem("keep the button label to 40 characters and the message to 1000")
	}
}
func (formTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// formSchema is a Form node's fields as a schema.
func formSchema(n *Node) (actions.Schema, error) {
	var s actions.Schema
	f, ok := n.Parameters["form"]
	if !ok || f == nil {
		return s, errors.New("add the form's fields")
	}
	b, _ := json.Marshal(f)
	if json.Unmarshal(b, &s) != nil {
		return s, errors.New("the fields are not a schema")
	}
	if s.Type == "" {
		s.Type = "object"
	}
	if len(s.Properties) == 0 {
		return s, errors.New("add the form's fields")
	}
	return s, s.Validate()
}

// respondNode sends the caller of the run's Webhook or Form a response.
type respondNode struct{}

var respondWith = []string{"firstItem", "allItems", "text", "redirect", "noData", "binary"}

func (respondNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.respond", Version: 1, Title: "Respond to Webhook", Group: "flow", Mode: "once", Icon: "reply", Docs: "flow-nodes/respond-to-webhook.md",
		Description: "Answers the request that started the run, while the run carries on; its items pass through.",
		Parameters: []ParamSpec{
			{Name: "respondWith", Label: "Respond with", Type: "options", Options: respondWith, Default: "firstItem"},
			{Name: "text", Label: "Text", Type: "string", ShowWhen: show("respondWith", "text")},
			{Name: "redirect", Label: "Redirect to", Type: "string", ShowWhen: show("respondWith", "redirect")},
			{Name: "binaryProperty", Label: "Binary property", Type: "string", Default: "data", ShowWhen: show("respondWith", "binary"),
				Description: "The first item's file to send, up to 10 MiB."},
			{Name: "disposition", Label: "Send as", Type: "options", Options: []string{"attachment", "inline"}, Default: "attachment", ShowWhen: show("respondWith", "binary"),
				Description: "A download, or shown in the browser."},
			{Name: "status", Label: "Status code", Type: "number", Default: 200},
			keyValueSpec("headers", "Headers", nil),
		}}
}
func (respondNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (respondNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "respondWith", respondWith, problem)
	checkOption(n, "disposition", []string{"attachment", "inline"}, problem)
	if s, ok := n.Parameters["status"].(float64); ok && (s < 100 || s > 599) {
		problem("a status code is 100 to 599")
	}
	if paramString(n, "respondWith") == "redirect" && strings.TrimSpace(paramString(n, "redirect")) == "" {
		problem("give the address to redirect to")
	}
}

func (respondNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	pass := one(in)
	trigger := c.r.byID[c.r.p.Trigger]
	if trigger == nil || trigger.Type != "trigger.webhook" && trigger.Type != "trigger.form" || c.r.prefix != "" {
		c.r.note(c.Path, "No Webhook or Form started this run, so there is no one to respond to; the items pass through.")
		return pass, nil
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	resp := routes.Response{Status: 200, Headers: map[string]string{}}
	if s, ok := num(p["status"]); ok {
		resp.Status = int(s)
	}
	for _, r := range listRows(p["headers"]) {
		resp.Headers[strings.TrimSpace(str(r["name"]))] = str(r["value"])
	}
	switch str(p["respondWith"]) {
	case "", "firstItem":
		if len(in) > 0 {
			resp.Body, _ = json.Marshal(in[0].JSON)
		} else {
			resp.Body = []byte("{}")
		}
	case "allItems":
		resp.Body, _ = json.Marshal(jsonOf(in))
	case "text":
		resp.Body = []byte(str(p["text"]))
		if !hasHeader(resp.Headers, "content-type") {
			resp.Headers["Content-Type"] = "text/plain; charset=utf-8"
		}
	case "redirect":
		resp.Headers["Location"] = str(p["redirect"])
		if resp.Status < 300 || resp.Status > 399 {
			resp.Status = 302
		}
	case "noData":
		if resp.Status == 200 {
			resp.Status = 204
		}
	case "binary":
		if len(in) == 0 {
			return nil, errors.New("there is no item whose file to send")
		}
		ref, err := itemFile(in[0], 0, optionOr(c.Node, "binaryProperty", "data"))
		if err != nil {
			return nil, err
		}
		if ref.Size > maxResponseBody {
			return nil, fmt.Errorf("the file %q is %s; a response sends at most %s", ref.FileName, mib(ref.Size), mib(maxResponseBody))
		}
		if resp.Body, err = c.ReadFile(ctx, ref, maxResponseBody); err != nil {
			return nil, err
		}
		if !hasHeader(resp.Headers, "content-type") {
			resp.Headers["Content-Type"] = cleanMime(ref.MimeType)
		}
		if !hasHeader(resp.Headers, "content-disposition") {
			resp.Headers["Content-Disposition"] = mime.FormatMediaType(optionOr(c.Node, "disposition", "attachment"), map[string]string{"filename": nameOr(ref.FileName)})
		}
		resp.Headers["X-Content-Type-Options"] = "nosniff"
	default:
		return nil, fmt.Errorf("cannot respond with %s", str(p["respondWith"]))
	}
	if len(resp.Body) > maxResponseBody {
		return nil, errors.New("the response is over 10 MiB")
	}
	if !c.r.respond(ctx, resp) {
		c.r.note(c.Path, "The run already responded; this response was not sent.")
	}
	return pass, nil
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// respond keeps a run's response for the route waiting for it; false when
// the run already responded. Runs held in memory (tests) keep it there.
func (r *graphRun) respond(ctx context.Context, resp routes.Response) bool {
	if r.m.DB == nil {
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		if r.store.response != nil {
			return false
		}
		r.store.response = &resp
		return true
	}
	headers, _ := json.Marshal(resp.Headers)
	// Responses no route read are of no use after a day.
	_, _ = r.m.DB.Exec(ctx, `DELETE FROM flow_responses WHERE created_at<now()-interval '1 day'`)
	tag, err := r.m.DB.Exec(ctx, `INSERT INTO flow_responses(job_id,status,headers,body) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
		r.parent, resp.Status, headers, resp.Body)
	return err == nil && tag.RowsAffected() == 1
}

// Response is what a Respond to Webhook node of a run sent, read once.
func (m *Module) Response(ctx context.Context, job string) (*routes.Response, bool) {
	var resp routes.Response
	var headers []byte
	if m.DB.QueryRow(ctx, `DELETE FROM flow_responses WHERE job_id::text=$1 RETURNING status,headers,body`, job).Scan(&resp.Status, &headers, &resp.Body) != nil {
		return nil, false
	}
	_ = json.Unmarshal(headers, &resp.Headers)
	return &resp, true
}

// triggerNode is a saved graph Flow's enabled Webhook or Form node.
func (m *Module) triggerNode(ctx context.Context, flowID, nodeID string) (Flow, *Node, error) {
	f, err := m.load(ctx, "", flowID)
	if err != nil {
		return f, nil, errors.New("Flow not found")
	}
	if f.Kind != KindGraph || f.Graph == nil {
		return f, nil, errors.New("the Flow has no such trigger")
	}
	for i := range f.Graph.Nodes {
		n := &f.Graph.Nodes[i]
		if n.ID == nodeID && !n.Settings.Disabled && (n.Type == "trigger.webhook" || n.Type == "trigger.form" || n.Type == chatType) {
			return f, n, nil
		}
	}
	return f, nil, errors.New("the Flow's trigger is gone or turned off")
}

// TriggerItem is the item a request gives a Webhook or Form node:
// {headers, params, query, body} (the routes module already drops
// credential headers), or a form's checked fields with submittedAt.
func (m *Module) TriggerItem(ctx context.Context, flowID, nodeID string, req map[string]any) (map[string]any, error) {
	_, n, err := m.triggerNode(ctx, flowID, nodeID)
	if err != nil {
		return nil, err
	}
	item, err := triggerItem(n, req)
	if err == nil {
		// Test events are pinned as JSON: uploaded files are not kept.
		delete(item, binaryInput)
	}
	return item, err
}

func triggerItem(n *Node, req map[string]any) (map[string]any, error) {
	if n.Type == chatType {
		return chatItem(req)
	}
	if n.Type == "trigger.webhook" {
		// Credentials callers send stay out of items.
		if h, ok := req["headers"].(map[string]any); ok {
			for k := range h {
				if secretHeaders[strings.ToLower(k)] {
					h[k] = "[masked]"
				}
			}
		}
		return map[string]any{"headers": req["headers"], "params": req["params"], "query": req["query"], "body": req["body"], "method": req["method"]}, nil
	}
	values, ok := req["body"].(map[string]any)
	if !ok {
		if req["body"] != nil {
			return nil, errors.New("Send the form's fields as a JSON object")
		}
		values = map[string]any{}
	}
	s, err := formSchema(n)
	if err != nil {
		return nil, err
	}
	// File fields come as uploads, checked here rather than by the schema.
	fileFields := map[string]bool{}
	for name, p := range s.Properties {
		if p != nil && p.Format == "file" {
			fileFields[name] = true
		}
	}
	uploaded := map[string]bool{}
	if files, ok := req["files"].([]routes.UploadedFile); ok {
		keep := files[:0:0]
		for _, f := range files {
			if fileFields[f.Field] && !uploaded[f.Field] {
				uploaded[f.Field] = true
				keep = append(keep, f)
			}
		}
		req["files"] = keep
	}
	required := s.Required
	s.Required = nil
	for _, name := range required {
		if !fileFields[name] {
			s.Required = append(s.Required, name)
		} else if !uploaded[name] {
			return nil, fmt.Errorf("Choose a file for %s", name)
		}
	}
	// Only the form's own fields; the rest is dropped.
	kept := map[string]any{}
	_, multipart := req["files"]
	for _, name := range s.Names() {
		if v, ok := values[name]; ok && !fileFields[name] {
			if text, ok := v.(string); ok && multipart {
				v = formValue(s.Properties[name], text)
			}
			kept[name] = v
		}
	}
	for name := range fileFields {
		delete(s.Properties, name)
	}
	item, err := s.Apply(kept)
	if err != nil {
		return nil, err
	}
	item["submittedAt"] = time.Now().UTC().Format(time.RFC3339)
	return item, nil
}

// formValue reads a field of a multipart submission, which is text: as
// JSON for fields of other types (the form page sends them so), and on as
// true for a plain checkbox. What does not parse is left to the schema.
func formValue(p *actions.Schema, text string) any {
	if p == nil {
		return text
	}
	switch p.Type {
	case "", "string":
		return text
	case "boolean":
		if text == "on" {
			return true
		}
	}
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		return v
	}
	return text
}

// PrepareTrigger prepares a run of a graph Flow that starts at a Webhook
// or Form node with a request, for its route.
func (m *Module) PrepareTrigger(ctx context.Context, flowID, nodeID string, req map[string]any) (routes.Starter, error) {
	f, n, err := m.triggerNode(ctx, flowID, nodeID)
	if err != nil {
		return nil, err
	}
	item, err := triggerItem(n, req)
	if err != nil {
		return nil, err
	}
	p, err := m.planGraph(ctx, f.WorkspaceID, f.ID, f.Name, f.Version, *f.Graph, nil, false)
	if err != nil {
		return nil, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	if err := m.triggerFiles(ctx, f.WorkspaceID, req, item, n.Type == "trigger.form"); err != nil {
		return nil, err
	}
	p.Trigger, p.Input = n.ID, item
	editors := m.editors(ctx, f, p)
	label := "Flow: " + f.Name + " (" + n.Name + ")"
	// The route runs as whoever last saved the Flow, who needs run access.
	return func(ctx context.Context, tx pgx.Tx, owner platform.User, unique bool) (string, string, error) {
		ctx, u, err := m.ownerContext(ctx, tx, owner, f.ID)
		if err == nil {
			err = m.subFlowsAllowed(ctx, tx, owner, p)
		}
		if err != nil {
			m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
			return "", "", errors.New("The Flow's owner can no longer run it; save it again")
		}
		if err := actions.CheckReviewed(ctx, tx, owner, editors); err != nil {
			m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
			return "", "", err
		}
		var j jobs.Job
		if !unique {
			j, err = m.enqueueRun(ctx, tx, u, f, p, label)
		} else {
			j, err = m.Jobs.EnqueueTx(ctx, tx, u, "flow.run", "flow-step:"+platform.ID(), label, p)
		}
		if err == nil {
			m.started(ctx, tx, owner, f.ID, j.ID, n.Name)
		}
		return j.ID, "flow:" + j.ID, err
	}, nil
}

// Form describes a Form node's form for its page.
func (m *Module) Form(ctx context.Context, flowID, nodeID string) (map[string]any, error) {
	_, n, err := m.triggerNode(ctx, flowID, nodeID)
	if err != nil || n.Type != "trigger.form" {
		return nil, errors.New("This form is not available")
	}
	s, err := formSchema(n)
	if err != nil {
		return nil, err
	}
	button := strings.TrimSpace(paramString(n, "buttonLabel"))
	if button == "" {
		button = "Submit"
	}
	return map[string]any{"title": paramString(n, "title"), "description": paramString(n, "description"), "form": s, "buttonLabel": button}, nil
}

// managedRoutes are the routes a graph's Webhook and Form nodes want.
func managedRoutes(g *Graph) []routes.ManagedRoute {
	var out []routes.ManagedRoute
	if g == nil {
		return out
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		switch n.Type {
		case "trigger.webhook":
			mr := routes.ManagedRoute{NodeID: n.ID, Name: n.Name, Surface: "r", Method: strings.ToUpper(optionOr(n, "method", "POST")),
				Path: paramString(n, "path"), Auth: optionOr(n, "auth", "token"), Mode: "async", TimeoutSeconds: paramInt(n, "timeout", 60), Enabled: !n.Settings.Disabled}
			if optionOr(n, "respond", "immediately") == "immediately" {
				mr.Reply = map[string]any{"status": paramInt(n, "responseCode", 202)}
			} else {
				mr.Mode = "sync"
			}
			out = append(out, mr)
		case "trigger.form":
			mr := routes.ManagedRoute{NodeID: n.ID, Name: n.Name, Surface: "form", Method: "POST", Path: paramString(n, "path"),
				Auth: optionOr(n, "auth", "none"), Mode: "async", TimeoutSeconds: 60, Enabled: !n.Settings.Disabled}
			switch optionOr(n, "afterSubmit", "message") {
			case "respondNode":
				mr.Mode = "sync"
			case "redirect":
				mr.Reply = map[string]any{"status": 200, "redirect": paramString(n, "redirect")}
			default:
				msg := paramString(n, "message")
				if msg == "" {
					msg = "Thank you; your response was sent."
				}
				mr.Reply = map[string]any{"status": 200, "message": msg}
			}
			out = append(out, mr)
		case chatType:
			out = append(out, routes.ManagedRoute{NodeID: n.ID, Name: n.Name, Surface: "chat", Method: "POST", Path: paramString(n, "path"),
				Auth: optionOr(n, "auth", "user"), Mode: "sync", TimeoutSeconds: 300, Enabled: !n.Settings.Disabled})
		}
	}
	return out
}

// pathShape is a route path as matching sees it: parameters are alike.
func pathShape(p string) string {
	return routeParam.ReplaceAllString(strings.ToLower(strings.Trim(p, "/")), ":")
}

var routeParam = regexp.MustCompile(`:[a-z0-9_]+`)

// syncRoutes syncs a saved Flow's managed routes in its save transaction.
func (m *Module) syncRoutes(ctx context.Context, tx pgx.Tx, f Flow, owner string) error {
	if err := m.syncPluginHooks(ctx, tx, f, owner); err != nil {
		return err
	}
	if err := m.syncSchedules(ctx, tx, f, owner); err != nil {
		return err
	}
	if m.Routes == nil {
		if want := managedRoutes(f.Graph); len(want) > 0 {
			return errors.New("Webhook, Form and Chat nodes need HTTP Routes, which are unavailable")
		}
		return nil
	}
	want := []routes.ManagedRoute{}
	if f.Kind == KindGraph {
		want = managedRoutes(f.Graph)
	}
	if inTenant(ctx) && len(want) > 0 {
		// A tenant's addresses are its own, so they never meet another's.
		if m.Tenants.Slug == nil {
			return errors.New("Webhooks are unavailable in your tenant")
		}
		slug, err := m.Tenants.Slug(ctx, tenant.Of(ctx))
		if err != nil {
			return err
		}
		for i := range want {
			want[i].Path = "/t/" + slug + "/" + strings.TrimLeft(want[i].Path, "/")
		}
	}
	seen := map[string]bool{}
	for _, mr := range want {
		key := mr.Surface + " " + mr.Method + " " + pathShape(mr.Path)
		if seen[key] || mr.Method == "ANY" && slices.ContainsFunc(want, func(o routes.ManagedRoute) bool {
			return o.NodeID != mr.NodeID && o.Surface == mr.Surface && pathShape(o.Path) == pathShape(mr.Path)
		}) {
			return &Problems{List: []string{fmt.Sprintf("Node %s: another node of this Flow answers %s %s", mr.Name, mr.Method, mr.Path)}}
		}
		seen[key] = true
	}
	err := m.Routes.SyncManaged(ctx, tx, f.ID, f.WorkspaceID, f.Name, owner, want)
	var taken *routes.ErrPathTaken
	if errors.As(err, &taken) {
		return &Problems{List: []string{"Node " + err.Error()}}
	}
	return err
}

// binaryInput is the key of a run's input that carries the files of the
// item it starts with; the run takes it out of the item's JSON.
const binaryInput = "$binary"

// triggerFiles keeps a request's uploaded files in the binary data store,
// for the item a run starts with, by form field name. A form's item also
// gets each file's name, type and size in its field.
func (m *Module) triggerFiles(ctx context.Context, workspace string, req, item map[string]any, describe bool) error {
	files, _ := req["files"].([]routes.UploadedFile)
	if len(files) == 0 {
		return nil
	}
	refs := map[string]any{}
	for _, f := range files {
		t := cleanMime(f.MimeType)
		if t == "application/octet-stream" {
			t = mimeTypeOf(f.FileName, f.Data[:min(len(f.Data), 512)])
		}
		ref, err := m.writeBinary(ctx, workspace, "", nil, bytes.NewReader(f.Data), f.FileName, t)
		if err != nil {
			return fmt.Errorf("could not keep the file %s: %w", f.FileName, err)
		}
		name := f.Field
		for k := 2; refs[name] != nil; k++ {
			name = fmt.Sprintf("%s_%d", f.Field, k)
		}
		refs[name] = map[string]any{"id": ref.ID, "mimeType": ref.MimeType, "fileName": ref.FileName, "size": ref.Size}
		if _, ok := item[f.Field]; describe && !ok {
			item[f.Field] = map[string]any{"fileName": ref.FileName, "mimeType": ref.MimeType, "size": ref.Size}
		}
	}
	item[binaryInput] = refs
	return nil
}

// startItem is the item a run starts with: its input, with the files a
// trigger kept under binaryInput moved to the item's binary.
func startItem(input map[string]any) Item {
	raw, ok := input[binaryInput]
	if !ok {
		return Item{JSON: input}
	}
	j := make(map[string]any, len(input))
	for k, v := range input {
		if k != binaryInput {
			j[k] = v
		}
	}
	it := Item{JSON: j}
	b, _ := json.Marshal(raw)
	_ = json.Unmarshal(b, &it.Binary)
	return it
}
