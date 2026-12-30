package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// maxBody is the largest request body a route accepts; maxUploadBody the
// largest multipart body (file uploads) a graph Flow's Webhook or Form
// route accepts, whose files go to the Flow's binary data store.
const (
	maxBody       = 1 << 20
	maxUploadBody = 32 << 20
)

// bodyLimit is the largest body a request to route may send.
func bodyLimit(route Route, r *http.Request) int64 {
	if route.NodeID != "" && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		return maxUploadBody
	}
	return maxBody
}

// tooLarge says how large a body route takes.
func tooLarge(route Route) string {
	if route.NodeID != "" {
		return "Send a body of up to 1 MiB, or files of up to 32 MiB in all as multipart form data"
	}
	return "Send a body of up to 1 MiB"
}

// match finds the route for a method and path (below /r): run routes by
// their segments, the one with the most fixed segments first, then static
// routes by the longest prefix.
func (m *Module) match(ctx context.Context, surface, method, path string) (Route, map[string]string, string, bool) {
	rows, err := m.DB.Query(ctx, `SELECT `+routeColumns+` FROM http_routes r JOIN users u ON u.id=r.owner_id WHERE r.enabled AND r.surface=$2 AND (r.method=$1 OR r.method='ANY' OR (r.kind='static' AND $1='HEAD'))`, method, surface)
	if err != nil {
		return Route{}, nil, "", false
	}
	var routes []Route
	for rows.Next() {
		if route, err := scanRoute(rows); err == nil {
			routes = append(routes, route)
		}
	}
	rows.Close()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if strings.Trim(path, "/") == "" {
		parts = []string{}
	}
	best, bestScore := -1, -1
	var params map[string]string
	rest := ""
	for i, route := range routes {
		segs := strings.Split(strings.Trim(route.Path, "/"), "/")
		if strings.Trim(route.Path, "/") == "" {
			segs = []string{}
		}
		if route.Kind == "static" {
			if len(parts) < len(segs) || !strings.EqualFold(strings.Join(parts[:len(segs)], "/"), strings.Join(segs, "/")) {
				continue
			}
			// Static routes rank below run routes of the same length.
			if score := len(segs)*1000 - 1; score > bestScore {
				best, bestScore, params, rest = i, score, nil, strings.Join(parts[len(segs):], "/")
			}
			continue
		}
		if len(segs) != len(parts) {
			continue
		}
		found, score := map[string]string{}, len(segs)*1000
		ok := true
		for j, s := range segs {
			if strings.HasPrefix(s, ":") {
				v, err := url.PathUnescape(parts[j])
				if err != nil {
					ok = false
					break
				}
				found[s[1:]] = v
				score--
			} else if !strings.EqualFold(s, parts[j]) {
				ok = false
				break
			}
		}
		if ok && score > bestScore {
			best, bestScore, params, rest = i, score, found, ""
		}
	}
	if best < 0 {
		return Route{}, nil, "", false
	}
	return routes[best], params, rest, true
}

// inItsTenant makes a request the work of the tenant whose route it came
// to, so what it starts is that tenant's; ok is false for an archived one.
func (m *Module) inItsTenant(r *http.Request, route Route) (*http.Request, bool) {
	if route.NodeID == "" {
		return r, true // only Flows' own nodes have routes in tenants
	}
	var of tenant.ID
	if m.DB.QueryRow(r.Context(), `SELECT tenant_id FROM http_routes WHERE id::text=$1`, route.ID).Scan(&of) != nil {
		return r, false
	}
	if of == tenant.Platform {
		return r, true
	}
	return r.WithContext(tenant.With(r.Context(), of)), !platform.TenantArchived(r.Context(), m.DB, of)
}

// serve answers /r/...: it authenticates the request, maps it to
// arguments and runs the route's Action or Flow, or serves a file.
func (m *Module) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sandbox(w.Header(), rawPolicy)
	if strings.HasPrefix(r.URL.EscapedPath(), "/r/test/") && m.testEvent(w, r) {
		return
	}
	route, params, rest, ok := m.match(r.Context(), "r", r.Method, strings.TrimPrefix(r.URL.EscapedPath(), "/r"))
	if ok {
		r, ok = m.inItsTenant(r, route)
	}
	if !ok {
		platform.Error(w, 404, "No route answers "+r.Method+" "+r.URL.Path)
		return
	}
	release, wait, ok := m.limits.acquire(route.ID, route.RateLimit, route.MaxConcurrent, time.Now())
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		platform.Error(w, 429, "Too many requests to this route; try again shortly")
		return
	}
	defer release()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit(route, r)))
	if err != nil {
		platform.Error(w, 413, tooLarge(route))
		return
	}
	handle := func(w http.ResponseWriter, r *http.Request) {
		if route.Kind == "static" {
			m.static(w, r, route, rest)
			return
		}
		m.run(w, r, route, params, body)
	}
	m.gate(w, r, route, body, handle)
}

// gate authenticates a request as its route asks, then handles it.
func (m *Module) gate(w http.ResponseWriter, r *http.Request, route Route, body []byte, handle http.HandlerFunc) {
	switch route.Auth {
	case "token":
		if !m.allowed(r.Context(), r, route.WorkspaceID, "route:"+route.ID) {
			platform.Error(w, 401, "Send a webhook token for this route")
			return
		}
	case "signature":
		if err := m.signed(r, route, body); err != nil {
			status := 401
			if errors.Is(err, errReplayed) {
				status = 409
			}
			platform.Error(w, status, err.Error())
			return
		}
	case "user":
		if m.Protect == nil {
			platform.Error(w, 503, "Sign-in is unavailable")
			return
		}
		if err := sessionRequest(r); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
		m.Protect(http.HandlerFunc(handle)).ServeHTTP(w, r)
		return
	}
	handle(w, r)
}

// sessionRequest refuses forged requests to routes that run as the signed-in
// person. A request with an API key (Authorization) cannot be forged by
// another page. With the session cookie, the request must carry Core's
// request header (X-WMI-Request: 1, as Core's pages send), or the browser
// must say it is a navigation or a script request from Core's own origin, or
// one the person started (typed, bookmarked): not an image, script, frame or
// other subresource a page embeds, and not a request from another site,
// sibling subdomains included.
func sessionRequest(r *http.Request) error {
	// Without a session the request is not the person's; sign-in decides.
	if r.Header.Get("Authorization") != "" || !platform.HasSessionCookie(r) {
		return nil
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
		if u, err := url.Parse(origin); err != nil || !strings.EqualFold(u.Host, r.Host) {
			return errors.New("Cross-origin request rejected")
		}
	} else if origin == "null" {
		return errors.New("Cross-origin request rejected")
	}
	if r.Header.Get("X-WMI-Request") == "1" {
		return nil
	}
	site, dest := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Sec-Fetch-Dest")
	switch {
	case site == "same-origin" && (dest == "document" || dest == "empty"):
		return nil
	case site == "none" && dest == "document":
		return nil
	}
	return errors.New("This route runs as you: open it from WeManageIt or send the X-WMI-Request: 1 header")
}

// request is what a route passes on about its request. With uploads (a
// graph Flow's Webhook or Form), a multipart body becomes its fields and
// files; otherwise it is passed on as text, as before files were taken.
func request(r *http.Request, params map[string]string, body []byte, uploads bool) map[string]any {
	query := map[string]any{}
	for k, v := range r.URL.Query() {
		if k == "token" {
			continue
		}
		if len(v) == 1 {
			query[k] = v[0]
		} else {
			query[k] = v
		}
	}
	headers := map[string]any{}
	for k, v := range r.Header {
		k = strings.ToLower(k)
		if k == "authorization" || k == "cookie" || k == "x-wmi-signature" {
			continue
		}
		headers[k] = strings.Join(v, ", ")
	}
	p := map[string]any{}
	for k, v := range params {
		p[k] = v
	}
	var parsed any
	switch ct := r.Header.Get("Content-Type"); {
	case len(body) == 0:
	case strings.HasPrefix(ct, "application/json") || (ct == "" && json.Valid(body)):
		if json.Unmarshal(body, &parsed) != nil {
			parsed = string(body)
		}
	case strings.HasPrefix(ct, "application/x-www-form-urlencoded"):
		if values, err := url.ParseQuery(string(body)); err == nil {
			form := map[string]any{}
			for k, v := range values {
				form[k] = v[0]
			}
			parsed = form
		}
	case uploads && strings.HasPrefix(ct, "multipart/form-data"):
		form, files := multipartBody(ct, body)
		if files == nil {
			files = []UploadedFile{}
		}
		return map[string]any{"method": r.Method, "path": r.URL.Path, "params": p, "query": query, "headers": headers, "body": form, "files": files}
	default:
		parsed = string(body)
	}
	return map[string]any{"method": r.Method, "path": r.URL.Path, "params": p, "query": query, "headers": headers, "body": parsed}
}

// arguments maps a request to a run's arguments: the query, the path
// parameters and a JSON object body, merged in that order; another body
// is passed as body.
func arguments(req map[string]any) map[string]any {
	args := map[string]any{}
	for _, part := range []string{"query", "params"} {
		for k, v := range req[part].(map[string]any) {
			args[k] = v
		}
	}
	switch b := req["body"].(type) {
	case map[string]any:
		for k, v := range b {
			args[k] = v
		}
	case nil:
	default:
		args["body"] = b
	}
	return args
}

// owner is who a route's runs run as: whoever last saved it, while an
// active user; runner raises them for the route's item only. A Webhook or
// Form node's route belongs to its Flow and runs as whoever last saved the
// Flow, who needs run access to it; the Flow checks that and raises the
// run (Flows.PrepareTrigger).
func (m *Module) owner(ctx context.Context, route Route) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id,u.username,u.role FROM http_routes r JOIN users u ON u.id=r.owner_id
 WHERE r.id=$1 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, route.ID).
		Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("The route's owner can no longer run it")
	}
	return u, nil
}

// start prepares and starts a run of an Action or Flow as u.
func (m *Module) start(ctx context.Context, u platform.User, kind, id string, args map[string]any, loose bool) (string, string, error) {
	prepare := m.PrepareAction
	if kind == "flow" {
		prepare = m.PrepareFlow
	}
	if prepare == nil {
		return "", "", errors.New("unavailable")
	}
	starter, _, err := prepare(ctx, id, args, loose)
	if err != nil {
		return "", "", &badRequest{err}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)
	job, ref, err := starter(ctx, tx, u, true)
	if err != nil {
		return "", "", err
	}
	return job, ref, tx.Commit(ctx)
}

type badRequest struct{ err error }

func (b *badRequest) Error() string { return b.err.Error() }

// wait waits for a run to end, up to timeout; ok is false on timeout.
func (m *Module) wait(ctx context.Context, ref string, timeout time.Duration) (state, message string, result json.RawMessage, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		state, message, result = m.Outcome(ctx, ref)
		if state != "" {
			return state, message, result, true
		}
		select {
		case <-ctx.Done():
			return "", "", nil, false
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// run runs a route's Action or Flow for a request.
func (m *Module) run(w http.ResponseWriter, r *http.Request, route Route, params map[string]string, body []byte) {
	if route.NodeID != "" {
		m.runTrigger(w, r, route, params, body)
		return
	}
	kind, id := "action", route.ActionID
	if route.FlowID != "" {
		kind, id = "flow", route.FlowID
	}
	ctx, u, status, err := m.runner(r.Context(), r, route, kind, id)
	if err != nil {
		platform.Error(w, status, err.Error())
		return
	}
	req := request(r, params, body, false)
	var args map[string]any
	switch {
	case route.PreprocessorID != "":
		// The preprocessor turns the request into the arguments.
		pctx, pu, status, err := m.runner(r.Context(), r, route, "action", route.PreprocessorID)
		if err != nil {
			platform.Error(w, status, err.Error())
			return
		}
		_, ref, err := m.start(pctx, pu, "action", route.PreprocessorID, map[string]any{"request": req}, true)
		if err != nil {
			m.failed(w, err)
			return
		}
		state, message, result, ok := m.wait(ctx, ref, 60*time.Second)
		if !ok || state != "succeeded" {
			platform.Error(w, 400, "The preprocessor failed: "+message)
			return
		}
		if json.Unmarshal(result, &args) != nil || args == nil {
			platform.Error(w, 500, "The preprocessor returns an object of arguments")
			return
		}
	case route.RequestArg != "":
		args = map[string]any{route.RequestArg: req}
	default:
		args = arguments(req)
	}
	job, ref, err := m.start(ctx, u, kind, id, args, false)
	if err != nil {
		m.failed(w, err)
		return
	}
	switch route.Mode {
	case "async":
		accepted(w, job, ref)
	case "stream":
		m.stream(w, r, ref)
	default:
		m.respond(w, r, route, job, ref)
	}
}

func accepted(w http.ResponseWriter, job, ref string) {
	out := map[string]string{"jobId": job}
	if kind, id, _ := strings.Cut(ref, ":"); kind == "workflow" {
		out["workflowRunId"] = id
	} else if kind == "flow" {
		out["flowRunId"] = id
	}
	platform.JSON(w, 202, out)
}

func (m *Module) failed(w http.ResponseWriter, err error) {
	var bad *badRequest
	if errors.As(err, &bad) {
		platform.Error(w, 400, bad.Error())
		return
	}
	platform.Error(w, 503, "Could not start the run")
}

// respond waits for a sync route's run and answers with its result: as
// JSON, or as the response it describes ({status, headers, body}) with
// rawResponse.
func (m *Module) respond(w http.ResponseWriter, r *http.Request, route Route, job, ref string) {
	state, message, result, ok := m.wait(r.Context(), ref, time.Duration(route.TimeoutSeconds)*time.Second)
	if !ok {
		accepted(w, job, ref)
		return
	}
	if state != "succeeded" {
		platform.JSON(w, 500, map[string]string{"error": message, "jobId": job})
		return
	}
	if len(result) == 0 {
		result = json.RawMessage("null")
	}
	if route.RawResponse {
		var resp struct {
			Status  int               `json:"status"`
			Headers map[string]string `json:"headers"`
			Body    json.RawMessage   `json:"body"`
		}
		if json.Unmarshal(result, &resp) == nil && (resp.Status != 0 || resp.Body != nil) {
			if resp.Status < 100 || resp.Status > 599 {
				resp.Status = 200
			}
			text := ""
			if json.Unmarshal(resp.Body, &text) == nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			} else {
				w.Header().Set("Content-Type", "application/json")
				text = string(resp.Body)
			}
			// Only allowed headers; the sandbox and nosniff always stay.
			for k, v := range resp.Headers {
				if rawHeader(k) && !strings.ContainsAny(v, "\r\n") {
					w.Header().Set(k, v)
				}
			}
			sandbox(w.Header(), rawPolicy)
			w.WriteHeader(resp.Status)
			io.WriteString(w, text)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(result)
}

// static serves a file of a static route; a folder serves its index.html.
// Files are sandboxed so they cannot act as the signed-in user.
func (m *Module) static(w http.ResponseWriter, r *http.Request, route Route, rest string) {
	p, err := url.PathUnescape(rest)
	if err != nil {
		platform.Error(w, 400, "Invalid path")
		return
	}
	p = strings.Trim(p, "/")
	var ct string
	var data []byte
	for _, candidate := range []string{p, strings.TrimPrefix(p+"/index.html", "/")} {
		if candidate == "" {
			continue
		}
		if m.DB.QueryRow(r.Context(), `SELECT content_type,data FROM http_route_files WHERE route_id=$1 AND path=$2`, route.ID, candidate).Scan(&ct, &data) == nil {
			break
		}
	}
	if data == nil {
		platform.Error(w, 404, "File not found")
		return
	}
	w.Header().Set("Content-Type", ct)
	sandbox(w.Header(), staticPolicy)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == "HEAD" {
		return
	}
	w.Write(data)
}

// hook answers the webhook endpoints of each Action and Flow: the body is
// the arguments, checked against the inputs; wait returns the result.
func (m *Module) hook(kind string, wait bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		sandbox(w.Header(), rawPolicy)
		id := r.PathValue("id")
		table := "actions"
		if kind == "flow" {
			table = "flows"
		}
		var workspace string
		if m.DB.QueryRow(r.Context(), `SELECT workspace_id::text FROM `+table+` WHERE id::text=$1`, id).Scan(&workspace) != nil ||
			!m.allowed(r.Context(), r, workspace, kind+":"+id) {
			platform.Error(w, 401, "Send a webhook token for this "+kind)
			return
		}
		// Runs go as the administrator who created the token: the account,
		// not whoever holds its username now.
		var u platform.User
		if m.DB.QueryRow(r.Context(), `SELECT u.id,u.username,u.role FROM webhook_tokens t JOIN users u ON u.id=t.created_by_id WHERE t.digest=$1 AND u.role='admin' AND u.status='active'`,
			digest(tokenValue(r))).Scan(&u.ID, &u.Username, &u.Role) != nil {
			platform.Error(w, 503, "The token's creator can no longer run "+kind+"s")
			return
		}
		var args map[string]any
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			platform.Error(w, 413, "Send a body of up to 1 MiB")
			return
		}
		if len(body) > 0 && json.Unmarshal(body, &args) != nil {
			platform.Error(w, 400, "Send the arguments as a JSON object")
			return
		}
		if args == nil {
			args = map[string]any{}
		}
		job, ref, err := m.start(r.Context(), u, kind, id, args, false)
		if err != nil {
			m.failed(w, err)
			return
		}
		if !wait {
			accepted(w, job, ref)
			return
		}
		m.respond(w, r, Route{TimeoutSeconds: 300}, job, ref)
	}
}

// tokenValue is the webhook token a request sends.
func tokenValue(r *http.Request) string {
	if v := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); v != r.Header.Get("Authorization") {
		return v
	}
	return r.URL.Query().Get("token")
}

// UploadedFile is a file sent in a multipart body: graph Flows' Webhook
// and Form nodes keep it in the binary data store.
type UploadedFile struct {
	Field    string
	FileName string
	MimeType string
	Data     []byte
}

// maxUploadFiles bounds the files one request sends.
const maxUploadFiles = 20

// tooManyFiles reports a request with more files than a run takes.
func tooManyFiles(req map[string]any) bool {
	files, _ := req["files"].([]UploadedFile)
	return len(files) > maxUploadFiles
}

// multipartBody parses a multipart body into its fields (the first value
// of each) and files, at most one more than a run takes so callers can
// refuse too many.
func multipartBody(ct string, body []byte) (map[string]any, []UploadedFile) {
	form := map[string]any{}
	_, params, err := mime.ParseMediaType(ct)
	if err != nil || params["boundary"] == "" {
		return form, nil
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var files []UploadedFile
	for {
		part, err := mr.NextPart()
		if err != nil {
			return form, files
		}
		data, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			return form, files
		}
		name := part.FormName()
		if name == "" {
			continue
		}
		if part.FileName() == "" {
			if _, ok := form[name]; !ok {
				form[name] = string(data)
			}
			continue
		}
		if len(files) <= maxUploadFiles {
			files = append(files, UploadedFile{Field: name, FileName: part.FileName(), MimeType: part.Header.Get("Content-Type"), Data: data})
		}
	}
}
