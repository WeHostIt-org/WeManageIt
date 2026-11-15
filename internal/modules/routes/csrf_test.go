package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// TestSessionRequest checks the protection of routes that run as the
// signed-in person (security record 17, M-16): an image or frame on Core's
// own pages, or a form on a sibling site, may not trigger them.
func TestSessionRequest(t *testing.T) {
	req := func(method string, h map[string]string, cookie bool) *http.Request {
		r := httptest.NewRequest(method, "https://wmi.example.com/r/restart?name=payments", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		if cookie {
			r.AddCookie(&http.Cookie{Name: platform.SessionCookie, Value: "s"})
		}
		return r
	}
	allowed := map[string]*http.Request{
		"header":              req("POST", map[string]string{"X-WMI-Request": "1"}, true),
		"same-origin fetch":   req("POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "empty", "Origin": "https://wmi.example.com"}, true),
		"same-origin link":    req("GET", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "document"}, true),
		"typed or bookmarked": req("GET", map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Dest": "document"}, true),
		"api key":             req("POST", map[string]string{"Authorization": "Bearer wmi_x"}, true),
		"no session":          req("POST", nil, false),
	}
	for name, r := range allowed {
		if err := sessionRequest(r); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
	refused := map[string]*http.Request{
		"dashboard image":   req("GET", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "image"}, true),
		"frame":             req("GET", map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "iframe"}, true),
		"sibling form":      req("POST", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Dest": "document", "Origin": "https://app.example.com"}, true),
		"sibling no origin": req("POST", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Dest": "document"}, true),
		"other origin":      req("POST", map[string]string{"X-WMI-Request": "1", "Origin": "https://evil.example"}, true),
		"null origin":       req("POST", map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "document"}, true),
		"no metadata":       req("GET", nil, true),
	}
	for name, r := range refused {
		if err := sessionRequest(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
