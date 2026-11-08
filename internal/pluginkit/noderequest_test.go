package pluginkit

import (
	"context"
	"io"
	"testing"
)

func TestBuildRequestBodyTypes(t *testing.T) {
	same := func(v any) (any, error) { return v, nil }
	cases := []struct {
		name, bodyType, header string
		body                   any
		wantBody, wantType     string
	}{
		{"json", "", "", map[string]any{"a": "b"}, `{"a":"b"}`, "application/json"},
		{"form", "form", "", map[string]any{"a": "b c"}, "a=b+c", "application/x-www-form-urlencoded"},
		{"text string", "text", "", "SELECT * FROM c", "SELECT * FROM c", "text/plain; charset=utf-8"},
		{"text object", "text", "", map[string]any{"a": 1.0}, `{"a":1}`, "text/plain; charset=utf-8"},
		{"text with type", "text", "application/octet-stream", "raw", "raw", "application/octet-stream"},
		{"json with type", "", "application/x-amz-json-1.1", map[string]any{"a": "b"}, `{"a":"b"}`, "application/x-amz-json-1.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rq := &Request{Method: "POST", URL: "https://api.example.com/x", Body: c.body, BodyType: c.bodyType}
			if c.header != "" {
				rq.Headers = map[string]string{"Content-Type": c.header}
			}
			req, err := BuildRequest(context.Background(), rq, nil, nil, same)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(req.Body)
			if string(b) != c.wantBody || req.Header.Get("Content-Type") != c.wantType {
				t.Fatalf("got %q as %q, want %q as %q", b, req.Header.Get("Content-Type"), c.wantBody, c.wantType)
			}
		})
	}
}
