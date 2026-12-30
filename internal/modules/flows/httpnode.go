package flows

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The HTTP Request node calls any REST or GraphQL API: with a Credential
// through the Credentials service, otherwise through the Flows egress
// client (egress.go). Responses become items; pagination, batching and
// retries on 429 and 5xx are built in.

func init() { registerNode(httpNode{}) }

type httpNode struct{}

var (
	httpMethods    = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
	httpBodies     = []string{"none", "json", "form", "multipart", "raw", "binary"}
	httpResponses  = []string{"auto", "json", "text", "binary"}
	httpPagination = []string{"none", "nextUrl", "pageParameter"}
	httpStops      = []string{"emptyResponse", "expression", "maxPages"}
)

const (
	defaultHTTPTimeout = 30
	maxHTTPTimeout     = 300
	maxHTTPResponse    = 10 << 20
	maxHTTPPages       = 100
	maxRetryAfter      = 60 * time.Second
)

func keyValueSpec(name, label string, when map[string][]any) ParamSpec {
	return ParamSpec{Name: name, Label: label, Type: "keyValues", ShowWhen: when,
		Fields: []ParamSpec{{Name: "name", Label: "Name", Type: "string", Required: true}, {Name: "value", Label: "Value", Type: "string"}}}
}

func (httpNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.http", Version: 1, Title: "HTTP Request", Group: "core", Mode: "once", PerItem: false, Icon: "globe", Docs: "flow-nodes/http-request.md",
		Description: "Calls any HTTP API, with a Credential or none, and turns the response into items; pages through results and retries when asked.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Credential"}},
		Parameters: []ParamSpec{
			{Name: "method", Label: "Method", Type: "options", Options: httpMethods, Default: "GET", Required: true},
			{Name: "url", Label: "URL", Type: "string", Required: true, Description: "Such as https://api.example.com/orders/{{ $json.id }}."},
			{Name: "authentication", Label: "Authentication", Type: "options", Options: []string{"none", "credential"}, Default: "none",
				Description: "A Credential adds its secret when the request leaves Core, only for the Credential's allowed hosts."},
			keyValueSpec("query", "Query parameters", nil),
			keyValueSpec("headers", "Headers", nil),
			{Name: "bodyType", Label: "Body", Type: "options", Options: httpBodies, Default: "none", ShowWhen: show("method", []string{"POST", "PUT", "PATCH", "DELETE"})},
			{Name: "json", Label: "JSON", Type: "expression", ShowWhen: show("bodyType", "json"), Description: "JSON text, or an expression giving a value, such as {{ $json }}."},
			keyValueSpec("bodyFields", "Fields", show("bodyType", []string{"form", "multipart"})),
			{Name: "raw", Label: "Body", Type: "string", ShowWhen: show("bodyType", "raw")},
			{Name: "contentType", Label: "Content type", Type: "string", Default: "text/plain", ShowWhen: show("bodyType", "raw")},
			{Name: "binaryProperty", Label: "Binary property", Type: "string", Default: "data", ShowWhen: show("bodyType", []string{"binary", "multipart"}),
				Description: "The item's file to send. With a multipart body it goes in the File field."},
			{Name: "fileField", Label: "File field", Type: "string", ShowWhen: show("bodyType", "multipart"), Description: "Sends the item's file as this form field; empty sends no file."},
			{Name: "responseFormat", Label: "Response format", Type: "options", Options: httpResponses, Default: "auto",
				Description: "Auto reads JSON and text, and keeps images, PDFs, archives and other files as a file; binary always keeps a file."},
			{Name: "responseProperty", Label: "File property", Type: "string", Default: "data", ShowWhen: show("responseFormat", []string{"auto", "binary"}),
				Description: "The name the response file gets under binary."},
			{Name: "fullResponse", Label: "Include status and headers", Type: "boolean", Default: false, Description: "Each item is {statusCode, headers, body}."},
			{Name: "neverError", Label: "Never fail on a status code", Type: "boolean", Default: false, Description: "Output 4xx and 5xx responses instead of failing."},
			{Name: "split", Label: "Split into items", Type: "string", Description: "A field of the response that holds a list, such as data.items; each entry becomes an item."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultHTTPTimeout, Description: "Up to 300."},
			{Name: "retryOnStatus", Label: "Retry on 429 and 5xx", Type: "boolean", Default: true, Description: "Up to 3 more tries, waiting as long as Retry-After asks, at most a minute."},
			{Name: "batchSize", Label: "Requests per batch", Type: "number", Description: "Send requests in batches of this many, one batch every interval; empty is no batching."},
			{Name: "batchInterval", Label: "Batch interval (ms)", Type: "number", Default: 1000},
			{Name: "pagination", Label: "Pagination", Type: "options", Options: httpPagination, Default: "none"},
			{Name: "nextUrl", Label: "Next URL", Type: "expression", ShowWhen: show("pagination", "nextUrl"), Description: "From the last response, such as {{ $response.body.next }}."},
			{Name: "pageParameter", Label: "Page parameter", Type: "string", Default: "page", ShowWhen: show("pagination", "pageParameter")},
			{Name: "pageIn", Label: "Send it in", Type: "options", Options: []string{"query", "body"}, Default: "query", ShowWhen: show("pagination", "pageParameter")},
			{Name: "pageStart", Label: "First page", Type: "number", Default: 1, ShowWhen: show("pagination", "pageParameter")},
			{Name: "pageStep", Label: "Increase by", Type: "number", Default: 1, ShowWhen: show("pagination", "pageParameter")},
			{Name: "stopWhen", Label: "Stop when", Type: "options", Options: httpStops, Default: "emptyResponse", ShowWhen: show("pagination", []string{"nextUrl", "pageParameter"})},
			{Name: "stopExpression", Label: "Stop expression", Type: "expression", ShowWhen: show("stopWhen", "expression"), Description: "Such as {{ $response.body.hasMore === false }}."},
			{Name: "maxPages", Label: "Max pages", Type: "number", Default: 10, ShowWhen: show("pagination", []string{"nextUrl", "pageParameter"}), Description: "Up to 100."},
		}}
}

func (httpNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (httpNode) Check(n *Node, problem func(string, ...any)) {
	if m := strings.ToUpper(optionOr(n, "method", "GET")); !slices.Contains(httpMethods, m) {
		problem("unknown method %q", m)
	}
	u := paramString(n, "url")
	switch {
	case strings.TrimSpace(u) == "":
		problem("give the URL to call")
	case !strings.Contains(u, "{{"):
		if p, err := url.Parse(u); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
			problem("the URL is an http or https address, such as https://api.example.com/items")
		}
	}
	checkOption(n, "authentication", []string{"none", "credential"}, problem)
	checkOption(n, "bodyType", httpBodies, problem)
	checkOption(n, "responseFormat", httpResponses, problem)
	checkOption(n, "pagination", httpPagination, problem)
	checkOption(n, "stopWhen", httpStops, problem)
	checkOption(n, "pageIn", []string{"query", "body"}, problem)
	if paramString(n, "authentication") == "credential" && credentialRef(n, "credential") == "" {
		problem("choose the Credential")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxHTTPTimeout) {
		problem("a timeout is 1 to %d seconds", maxHTTPTimeout)
	}
	if p, ok := n.Parameters["maxPages"].(float64); ok && (p < 1 || p > maxHTTPPages) {
		problem("page through 1 to %d pages", maxHTTPPages)
	}
	if b, ok := n.Parameters["batchSize"].(float64); ok && (b < 0 || b > 1000) {
		problem("batch up to 1000 requests")
	}
	if paramString(n, "pagination") == "nextUrl" && !strings.Contains(paramString(n, "nextUrl"), "{{") {
		problem("write the next URL as an expression on $response")
	}
	if paramString(n, "stopWhen") == "expression" && !strings.Contains(paramString(n, "stopExpression"), "{{") {
		problem("write the stop condition as an expression on $response")
	}
	for _, name := range []string{"query", "headers", "bodyFields"} {
		for i, r := range listRows(n.Parameters[name]) {
			if strings.TrimSpace(str(r["name"])) == "" {
				problem("%s %d: give it a name", name, i+1)
			}
		}
	}
}

// httpResponse is a response as expressions and items see it.
type httpResponse struct {
	StatusCode int            `json:"statusCode"`
	Headers    map[string]any `json:"headers"`
	Body       any            `json:"body"`
	// File is a response kept as a file instead of a body.
	File *BinaryRef `json:"-"`
}

func (h httpResponse) value() map[string]any {
	return map[string]any{"statusCode": h.StatusCode, "headers": h.Headers, "body": h.Body}
}

// statusError is a response that failed by its status.
type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string {
	msg := fmt.Sprintf("the server answered %d %s", e.code, http.StatusText(e.code))
	if e.body != "" {
		msg += ": " + e.body
	}
	return msg
}

func (httpNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	timeout := defaultHTTPTimeout
	if t, ok := num(c.Node.Parameters["timeout"]); ok {
		timeout = min(max(int(t), 1), maxHTTPTimeout)
	}
	client := c.r.m.egressClient(ctx, time.Duration(timeout)*time.Second)
	batch, _ := num(c.Node.Parameters["batchSize"])
	interval, ok := num(c.Node.Parameters["batchInterval"])
	if !ok {
		interval = 1000
	}
	out := []Item{}
	for i := range in {
		if batch >= 1 && i > 0 && i%int(batch) == 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(interval) * time.Millisecond):
			}
		}
		items, err := c.request(ctx, client, i, time.Duration(timeout)*time.Second)
		if err != nil {
			if len(in) > 1 {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			return nil, err
		}
		for k := range items {
			items[k].PairedItem = []Pair{{Item: i}}
		}
		out = append(out, items...)
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the responses gave more than %d items", maxNodeItems)
		}
	}
	return one(out), nil
}

// request sends input item i's request, and its further pages.
func (c *NodeCall) request(ctx context.Context, client *http.Client, i int, timeout time.Duration) ([]Item, error) {
	p, err := c.ParamsExcept(i, "nextUrl", "stopExpression")
	if err != nil {
		return nil, err
	}
	paging := str(p["pagination"])
	maxPages := 10
	if v, ok := num(p["maxPages"]); ok {
		maxPages = min(max(int(v), 1), maxHTTPPages)
	}
	if paging == "" || paging == "none" {
		maxPages = 1
	}
	page := 1.0
	if v, ok := num(p["pageStart"]); ok {
		page = v
	}
	step := 1.0
	if v, ok := num(p["pageStep"]); ok {
		step = v
	}
	target := str(p["url"])
	out := []Item{}
	for n := 0; n < maxPages; n++ {
		if paging == "pageParameter" {
			name := str(p["pageParameter"])
			if name == "" {
				name = "page"
			}
			if str(p["pageIn"]) == "body" {
				if p["bodyFields"] == nil {
					p["bodyFields"] = []any{}
				}
				rows, _ := p["bodyFields"].([]any)
				p["bodyFields"] = append(slices.Clone(rows), map[string]any{"name": name, "value": str(page)})
			} else {
				q, _ := p["query"].([]any)
				p["query"] = append(slices.Clone(q), map[string]any{"name": name, "value": str(page)})
			}
		}
		resp, err := c.send(ctx, client, p, target, timeout, i)
		if err != nil {
			return nil, err
		}
		pageItems, err := responseItems(p, resp)
		if err == nil && resp.File != nil && paging != "none" && paging != "" {
			return nil, errors.New("responses kept as files are not paged; turn off pagination")
		}
		if err != nil {
			return nil, err
		}
		out = append(out, pageItems...)
		if n+1 >= maxPages {
			break
		}
		extra := map[string]any{"$response": resp.value(), "$pageCount": n + 1}
		switch str(p["stopWhen"]) {
		case "expression":
			v, err := c.EvalWith(paramString(c.Node, "stopExpression"), i, extra)
			if err != nil {
				return nil, fmt.Errorf("stop expression: %w", err)
			}
			if truth(v) {
				return out, nil
			}
		case "maxPages":
		default:
			if len(pageItems) == 0 || isEmpty(resp.Body) {
				return out, nil
			}
		}
		switch paging {
		case "nextUrl":
			v, err := c.EvalWith(paramString(c.Node, "nextUrl"), i, extra)
			if err != nil {
				return nil, fmt.Errorf("next URL: %w", err)
			}
			next := str(v)
			if next == "" || v == nil {
				return out, nil
			}
			if base, err := url.Parse(target); err == nil {
				if ref, err := url.Parse(next); err == nil {
					next = base.ResolveReference(ref).String()
				}
			}
			target = next
		case "pageParameter":
			page += step
			// The page parameter is added afresh each time.
			if q, ok := p["query"].([]any); ok && str(p["pageIn"]) != "body" {
				p["query"] = q[:len(q)-1]
			}
			if b, ok := p["bodyFields"].([]any); ok && str(p["pageIn"]) == "body" {
				p["bodyFields"] = b[:len(b)-1]
			}
		}
	}
	return out, nil
}

// buildRequest makes the request from evaluated parameters.
// file opens one of the item's files, for binary and multipart bodies; nil
// sends none.
func buildRequest(ctx context.Context, p map[string]any, target string, file func(prop string) (io.ReadCloser, BinaryFile, error)) (*http.Request, error) {
	var size int64 = -1
	method := strings.ToUpper(str(p["method"]))
	if method == "" {
		method = "GET"
	}
	if !slices.Contains(httpMethods, method) {
		return nil, fmt.Errorf("unknown method %q", method)
	}
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not a URL", target)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errScheme
	}
	q := u.Query()
	for _, r := range listRows(p["query"]) {
		q.Add(str(r["name"]), str(r["value"]))
	}
	u.RawQuery = q.Encode()
	var body io.Reader
	contentType := ""
	switch str(p["bodyType"]) {
	case "", "none":
	case "json":
		v := p["json"]
		var b []byte
		if s, ok := v.(string); ok {
			if !json.Valid([]byte(s)) {
				return nil, errors.New("the JSON body is not valid JSON")
			}
			b = []byte(s)
		} else {
			b, _ = json.Marshal(v)
		}
		body, contentType = bytes.NewReader(b), "application/json"
	case "form":
		f := url.Values{}
		for _, r := range listRows(p["bodyFields"]) {
			f.Add(str(r["name"]), str(r["value"]))
		}
		body, contentType = strings.NewReader(f.Encode()), "application/x-www-form-urlencoded"
	case "multipart":
		field := strings.TrimSpace(str(p["fileField"]))
		if field == "" {
			var buf bytes.Buffer
			w := multipart.NewWriter(&buf)
			for _, r := range listRows(p["bodyFields"]) {
				_ = w.WriteField(str(r["name"]), str(r["value"]))
			}
			_ = w.Close()
			body, contentType = &buf, w.FormDataContentType()
			break
		}
		if file == nil {
			return nil, errors.New("this request has no item file to send")
		}
		fr, f, err := file(str(p["binaryProperty"]))
		if err != nil {
			return nil, err
		}
		// The file streams into the body as the request is sent.
		pr, pw := io.Pipe()
		w := multipart.NewWriter(pw)
		go func() {
			defer fr.Close()
			for _, r := range listRows(p["bodyFields"]) {
				if err := w.WriteField(str(r["name"]), str(r["value"])); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			h := textproto.MIMEHeader{}
			h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": nameOr(f.FileName)}))
			h.Set("Content-Type", f.MimeType)
			part, err := w.CreatePart(h)
			if err == nil {
				_, err = io.Copy(part, fr)
			}
			if err == nil {
				err = w.Close()
			}
			pw.CloseWithError(err)
		}()
		body, contentType = pr, w.FormDataContentType()
	case "raw":
		body, contentType = strings.NewReader(str(p["raw"])), str(p["contentType"])
		if contentType == "" {
			contentType = "text/plain"
		}
	case "binary":
		if file == nil {
			return nil, errors.New("this request has no item file to send")
		}
		fr, f, err := file(str(p["binaryProperty"]))
		if err != nil {
			return nil, err
		}
		body, contentType, size = fr, f.MimeType, f.Size
	default:
		return nil, fmt.Errorf("unknown body type %q", str(p["bodyType"]))
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		if c, ok := body.(io.Closer); ok {
			c.Close()
		}
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("User-Agent", "WeManageIt-Flows/1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, r := range listRows(p["headers"]) {
		name := strings.TrimSpace(str(r["name"]))
		if strings.EqualFold(name, "host") {
			return nil, errors.New("the Host header comes from the URL")
		}
		req.Header.Add(name, str(r["value"]))
	}
	return req, nil
}

// secretHeaderName says a request header probably carries a secret.
func secretHeaderName(name string) bool {
	n := strings.ToLower(name)
	return secretHeaders[n] || strings.HasSuffix(n, "-key") || strings.HasSuffix(n, "-token") || strings.Contains(n, "secret") || strings.Contains(n, "password")
}

// send sends one request, retrying on 429 and 5xx when asked.
func (c *NodeCall) send(ctx context.Context, client *http.Client, p map[string]any, target string, timeout time.Duration, i int) (httpResponse, error) {
	var it Item
	if in := c.input0(); i < len(in) {
		it = in[i]
	}
	file := func(prop string) (io.ReadCloser, BinaryFile, error) {
		ref, err := itemFile(it, i, prop)
		if err != nil {
			return nil, BinaryFile{}, err
		}
		return c.OpenFile(ctx, ref)
	}
	keep := func(r io.Reader, name, mimeType string) (BinaryRef, error) {
		return c.WriteFile(ctx, r, name, mimeType)
	}
	retry := true
	if b, ok := p["retryOnStatus"].(bool); ok {
		retry = b
	}
	useCred := str(p["authentication"]) == "credential"
	tries := 1
	if retry {
		tries = 4
	}
	for attempt := 1; ; attempt++ {
		req, err := buildRequest(ctx, p, target, file)
		if err != nil {
			return httpResponse{}, err
		}
		// Typed secrets in headers stay out of the run's records.
		for name, v := range req.Header {
			if secretHeaderName(name) {
				c.r.addSecret(v...)
			}
		}
		sender, err := c.withSecretHeaders(ctx, client, req)
		if err != nil {
			return httpResponse{}, err
		}
		rctx, cancel := context.WithTimeout(ctx, timeout)
		var resp *http.Response
		if useCred {
			resp, err = c.HTTP(rctx, "credential", req.WithContext(rctx))
		} else {
			resp, err = sender.Do(req.WithContext(rctx))
		}
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return httpResponse{}, ctx.Err()
			}
			return httpResponse{}, fmt.Errorf("%s %s: %w", req.Method, req.URL.Redacted(), unwrapURLError(err))
		}
		out, err := readResponse(resp, str(p["responseFormat"]), keep)
		resp.Body.Close()
		cancel()
		if err != nil {
			return httpResponse{}, err
		}
		if (out.StatusCode == http.StatusTooManyRequests || out.StatusCode >= 500) && attempt < tries {
			wait := retryAfter(resp.Header.Get("Retry-After"), attempt)
			c.Logf("%s answered %d; trying again in %s.", req.URL.Host, out.StatusCode, wait)
			select {
			case <-ctx.Done():
				return httpResponse{}, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		never, _ := p["neverError"].(bool)
		if out.StatusCode >= 400 && !never {
			body := strings.TrimSpace(str(out.Body))
			if len(body) > 300 {
				body = body[:300] + "…"
			}
			return httpResponse{}, &statusError{code: out.StatusCode, body: body}
		}
		return out, nil
	}
}

// unwrapURLError drops net/http's repetition of the method and URL.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// retryAfter is how long to wait before trying again: what Retry-After
// asks, up to a minute, or 1, 2 then 4 seconds.
func retryAfter(h string, attempt int) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s >= 0 {
		return min(time.Duration(s)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(h); err == nil {
		return min(max(time.Until(t), 0), maxRetryAfter)
	}
	return time.Duration(1<<(attempt-1)) * time.Second
}

// readResponse reads a response, at most 10 MiB, as format says. A file
// (format binary, or auto and a file type) goes to the binary data store
// through keep instead, up to its own limits; error statuses are always
// read as text.
func readResponse(resp *http.Response, format string, keep func(r io.Reader, name, mimeType string) (BinaryRef, error)) (httpResponse, error) {
	out := httpResponse{StatusCode: resp.StatusCode, Headers: map[string]any{}}
	for k, v := range resp.Header {
		name := strings.ToLower(k)
		if name == "set-cookie" {
			continue
		}
		out.Headers[name] = strings.Join(v, ", ")
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode < 400 && (format == "binary" || ((format == "" || format == "auto") && fileContent(ct))) {
		if keep == nil {
			return out, errors.New("binary responses need the binary data store")
		}
		br := bufio.NewReader(resp.Body)
		head, _ := br.Peek(512)
		name := responseFileName(resp)
		t := cleanMime(ct)
		if t == "application/octet-stream" {
			t = mimeTypeOf(name, head)
		}
		ref, err := keep(br, name, t)
		if err != nil {
			return out, err
		}
		out.File = &ref
		return out, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponse+1))
	if err != nil {
		return httpResponse{}, fmt.Errorf("reading the response: %w", err)
	}
	if len(b) > maxHTTPResponse {
		return httpResponse{}, errors.New("the response is larger than 10 MiB; set Response format to binary to keep it as a file")
	}
	switch format {
	case "text", "binary":
		out.Body = string(b)
	case "json":
		if len(b) == 0 {
			break
		}
		if err := json.Unmarshal(b, &out.Body); err != nil {
			return out, fmt.Errorf("the response is not JSON: %v", err)
		}
	default:
		switch {
		case len(b) == 0:
		case strings.Contains(ct, "json") || json.Valid(b) && (b[0] == '{' || b[0] == '['):
			if json.Unmarshal(b, &out.Body) != nil {
				out.Body = string(b)
			}
		default:
			out.Body = string(b)
		}
	}
	return out, nil
}

// fileContent says a content type is a file rather than a body to read.
func fileContent(ct string) bool {
	return strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "application/octet-stream") ||
		strings.Contains(ct, "zip") || strings.Contains(ct, "gzip") || strings.HasPrefix(ct, "application/pdf") || strings.Contains(ct, "spreadsheetml") ||
		strings.Contains(ct, "officedocument") || strings.HasPrefix(ct, "application/x-tar")
}

// responseFileName is the name a response file gets: its
// Content-Disposition filename, else the last part of the URL path.
func responseFileName(resp *http.Response) string {
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return path.Base(params["filename"])
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if b := path.Base(resp.Request.URL.Path); b != "/" && b != "." {
			return b
		}
	}
	return "response"
}

// responseItems turns a response into items: the body (an object is one
// item, a list one per entry), the full response, or the entries of a
// split field.
func responseItems(p map[string]any, resp httpResponse) ([]Item, error) {
	full, _ := p["fullResponse"].(bool)
	if resp.File != nil {
		prop := strings.TrimSpace(str(p["responseProperty"]))
		if prop == "" {
			prop = "data"
		}
		j := map[string]any{"fileName": resp.File.FileName, "mimeType": resp.File.MimeType, "size": resp.File.Size}
		if full {
			j = map[string]any{"statusCode": resp.StatusCode, "headers": resp.Headers}
		}
		return []Item{{JSON: j, Binary: map[string]BinaryRef{prop: *resp.File}}}, nil
	}
	body := resp.Body
	if split := strings.TrimSpace(str(p["split"])); split != "" {
		obj, ok := body.(map[string]any)
		var v any
		if ok {
			v, ok = lookup(obj, split)
		}
		list, isList := v.([]any)
		if !ok || !isList {
			return nil, fmt.Errorf("the response has no list at %s", split)
		}
		body = list
	}
	if full {
		return []Item{{JSON: map[string]any{"statusCode": resp.StatusCode, "headers": resp.Headers, "body": body}}}, nil
	}
	switch x := body.(type) {
	case nil:
		return []Item{}, nil
	case map[string]any:
		return []Item{{JSON: x}}, nil
	case []any:
		out := make([]Item, 0, len(x))
		for _, e := range x {
			if obj, ok := e.(map[string]any); ok {
				out = append(out, Item{JSON: obj})
			} else {
				out = append(out, Item{JSON: map[string]any{"value": e}})
			}
		}
		return out, nil
	}
	return []Item{{JSON: map[string]any{"data": body}}}, nil
}
