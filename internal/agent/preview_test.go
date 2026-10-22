package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestPreviewRequest checks that preview relays reach only labelled
// preview containers, at their labelled port, without cookies.
func TestPreviewRequest(t *testing.T) {
	containers := map[string]string{
		"wmi-preview-a": `{"Id":"a","Name":"/wmi-preview-a","Config":{"Labels":{"wemanageit.preview":"p1","wemanageit.preview.port":"8080"}},"NetworkSettings":{"Networks":{"wmi-previews":{"IPAddress":"172.30.0.5"}}}}`,
		"database":      `{"Id":"b","Name":"/database","Config":{"Labels":{}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.2"}}}}`,
		"no-port":       `{"Id":"c","Name":"/no-port","Config":{"Labels":{"wemanageit.preview":"p2"}},"NetworkSettings":{"Networks":{"wmi-previews":{"IPAddress":"172.30.0.6"}}}}`,
		"off-network":   `{"Id":"d","Name":"/off-network","Config":{"Labels":{"wemanageit.preview":"p3","wemanageit.preview.port":"80"}},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"172.17.0.3"}}}}`,
	}
	c := &Client{docker: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/json")
		body, ok := containers[name]
		if !ok {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"message":"No such container"}`))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	task := func(method, container, preview, path string) agentprotocol.Task {
		return agentprotocol.Task{Kind: agentprotocol.PreviewTask, Method: method, Project: container, Action: preview, Path: path,
			Header: http.Header{"Accept": {"text/html"}, "Cookie": {"wmi_session=secret"}, "Authorization": {"Bearer secret"}, "X-Forwarded-For": {"10.0.0.1"}}}
	}
	ctx := context.Background()
	req, err := c.previewRequest(ctx, task("GET", "wmi-preview-a", "p1", "/games?id=ark"))
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.String() != "http://172.30.0.5:8080/games?id=ark" || req.Header.Get("Accept") != "text/html" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" || req.Header.Get("X-Forwarded-For") != "" {
		t.Fatalf("request %s %v", req.URL, req.Header)
	}
	for _, bad := range []agentprotocol.Task{
		task("POST", "wmi-preview-a", "p1", "/"),
		task("GET", "wmi-preview-a", "p2", "/"),
		task("GET", "wmi-preview-a", "", "/"),
		task("GET", "database", "", "/"),
		task("GET", "database", "p1", "/"),
		task("GET", "no-port", "p2", "/"),
		task("GET", "off-network", "p3", "/"),
		task("GET", "wmi-preview-a", "p1", "//169.254.169.254/latest"),
		task("GET", "wmi-preview-a", "p1", "http://169.254.169.254/"),
		task("GET", "wmi-preview-a", "p1", "/a b"),
		task("GET", "missing", "p1", "/"),
	} {
		if req, err := c.previewRequest(ctx, bad); err == nil {
			t.Fatalf("%s %s %s %s allowed: %s", bad.Method, bad.Project, bad.Action, bad.Path, req.URL)
		}
	}
}
