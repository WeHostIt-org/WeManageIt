package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// BuildRequest builds a declarative node request (plugin API 7): the
// request's templates evaluated by eval, with each shown parameter's send
// added. Core's Flows engine and wmi plugin node both use it; eval
// evaluates the {{ }} in a template value (a string, or the strings in an
// object or list) and leaves the rest.
func BuildRequest(ctx context.Context, rq *Request, params []NodeParam, p map[string]any, eval func(any) (any, error)) (*http.Request, error) {
	if rq == nil {
		return nil, errors.New("the operation has no request")
	}
	evalStr := func(s string) (string, error) {
		v, err := eval(s)
		return text(v), err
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
		x, err := eval(v)
		if err != nil {
			return nil, fmt.Errorf("request query %s: %w", k, err)
		}
		if x != nil && x != "" {
			query.Set(k, text(x))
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
		if body, err = eval(rq.Body); err != nil {
			return nil, fmt.Errorf("request body: %w", err)
		}
	}
	for _, x := range params {
		if x.Send == nil || !Shown(x, p) {
			continue
		}
		v, ok := p[x.Name]
		if !ok || v == nil {
			v = x.Default
		}
		if v == nil || v == "" {
			continue
		}
		v = ConvertSend(v, x.Send.Type)
		name := x.Send.Name
		if name == "" {
			name = x.Name
		}
		switch x.Send.In {
		case "query":
			query.Set(name, text(v))
		case "header":
			headers.Set(name, text(v))
		case "path":
			target = strings.ReplaceAll(target, "{"+name+"}", url.PathEscape(text(v)))
		default:
			obj, _ := body.(map[string]any)
			if obj == nil {
				obj = map[string]any{}
			}
			SetPath(obj, name, v)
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
	method := strings.ToUpper(rq.Method)
	if method == "" {
		method = "GET"
	}
	var b []byte
	if body != nil && method != "GET" && method != "HEAD" {
		// A Content-Type the request's headers set wins (such as AWS's
		// application/x-amz-json-1.1); otherwise the body type's is used.
		contentType := "application/json"
		switch rq.BodyType {
		case "form":
			form := url.Values{}
			if obj, ok := body.(map[string]any); ok {
				for k, v := range obj {
					form.Set(k, text(v))
				}
			}
			b = []byte(form.Encode())
			contentType = "application/x-www-form-urlencoded"
		case "text":
			// Sent as it is: a string unchanged, anything else as JSON text.
			b = []byte(text(body))
			contentType = "text/plain; charset=utf-8"
		default:
			if b, err = json.Marshal(body); err != nil {
				return nil, err
			}
		}
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", contentType)
		}
	}
	var req *http.Request
	if b != nil {
		req, err = http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(b))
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

// Shown says whether a parameter shows for a node's parameters: each
// parameter its showWhen names has one of the listed values.
func Shown(x NodeParam, p map[string]any) bool {
	for k, want := range x.ShowWhen {
		if !slices.ContainsFunc(want, func(w any) bool { return fmt.Sprint(w) == fmt.Sprint(p[k]) }) {
			return false
		}
	}
	return true
}

// ConvertSend converts a value to a send's type.
func ConvertSend(v any, typ string) any {
	switch typ {
	case "string":
		return text(v)
	case "number":
		switch x := v.(type) {
		case float64:
			return x
		case string:
			if n, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
				return n
			}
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

// SetPath sets a dotted path in an object, making the objects on the way.
func SetPath(obj map[string]any, path string, v any) {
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

// text is a value as request text: strings as they are, numbers without
// exponents, the rest as JSON.
func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
