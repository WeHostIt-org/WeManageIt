package proxmox

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestMergeHeaders: names and values that would break a request or replace
// the API token are refused, a saved value stays until it is replaced, and
// none is kept for a new address.
func TestMergeHeaders(t *testing.T) {
	saved := []HeaderInput{{"X-Proxy-Token", "old-value"}, {"X-Site", "lab"}}
	got, err := mergeHeaders([]HeaderInput{{" x-proxy-token ", ""}, {"X-New", "n"}}, saved, false)
	if err != nil || !slices.Equal(got, []HeaderInput{{"X-Proxy-Token", "old-value"}, {"X-New", "n"}}) {
		t.Fatalf("%v %v", got, err)
	}
	many := []HeaderInput{}
	for range maxHeaders + 1 {
		many = append(many, HeaderInput{"X-A", "v"})
	}
	for name, c := range map[string]struct {
		in    []HeaderInput
		fresh bool
		want  string
	}{
		"kept for a new address": {[]HeaderInput{{"X-Site", ""}}, true, "again"},
		"no value":               {[]HeaderInput{{"X-Other", ""}}, false, "Give the custom header"},
		"twice":                  {[]HeaderInput{{"X-A", "1"}, {"x-a", "2"}}, false, "twice"},
		"the token":              {[]HeaderInput{{"authorization", "Bearer x"}}, false, "sets Authorization itself"},
		"the host":               {[]HeaderInput{{"Host", "x"}}, false, "itself"},
		"the length":             {[]HeaderInput{{"Content-Length", "1"}}, false, "itself"},
		"the websocket":          {[]HeaderInput{{"Sec-WebSocket-Key", "x"}}, false, "itself"},
		"Proxmox's own":          {[]HeaderInput{{"CSRFPreventionToken", "x"}}, false, "itself"},
		"a bad name":             {[]HeaderInput{{"X A", "x"}}, false, "as HTTP does"},
		"no name":                {[]HeaderInput{{"", "x"}}, false, "as HTTP does"},
		"a second line":          {[]HeaderInput{{"X-A", "hidden\r\nX-B: 1"}}, false, "one line"},
		"a long value":           {[]HeaderInput{{"X-A", strings.Repeat("h", maxHeaderValue+1)}}, false, "one line"},
		"too many":               {many, false, "Keep to 10"},
	} {
		if _, err := mergeHeaders(c.in, saved, c.fresh); err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: %v", name, err)
		}
	}
	m := &Module{Vault: testVault(t)}
	sealed := m.sealHeaders(saved)
	if back, err := m.openHeaders(sealed); err != nil || !slices.Equal(back, saved) || strings.Contains(sealed, "old-value") {
		t.Fatalf("%q %v %v", sealed, back, err)
	}
	if _, err := m.openHeaders("broken"); err == nil || m.sealHeaders(nil) != "" {
		t.Fatal("a broken value opened")
	}
}

// TestHeaderTransport: the headers go to the cluster's address with every
// request, and a redirect to another address goes without them.
func TestHeaderTransport(t *testing.T) {
	var elsewhere http.Header
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere = r.Header.Clone() }))
	defer other.Close()
	seen := []string{}
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path+" "+r.Header.Get("X-Proxy-Token"))
		if strings.HasSuffix(r.URL.Path, "/away") {
			http.Redirect(w, r, other.URL, 302)
		}
		if r.URL.Path == "/again" {
			http.Redirect(w, r, "/here", 302)
		}
	}))
	defer pve.Close()
	base := pve.Client().Transport.(*http.Transport)
	client := &http.Client{Transport: withHeaders(base, pve.URL, []HeaderInput{{"X-Proxy-Token", "t1"}})}
	for _, p := range []string{"/here", "/again", "/away"} {
		req, _ := http.NewRequest("GET", pve.URL+p, nil)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if len(req.Header) != 0 {
			t.Fatalf("the caller's request changed: %v", req.Header)
		}
	}
	if want := []string{"/here t1", "/again t1", "/here t1", "/away t1"}; !slices.Equal(seen, want) {
		t.Fatalf("the cluster saw %v", seen)
	}
	if elsewhere == nil || elsewhere.Get("X-Proxy-Token") != "" {
		t.Fatalf("another address got %v", elsewhere)
	}
	// The cluster's client follows no redirect at all.
	elsewhere = nil
	client.CheckRedirect = noRedirect
	c := &Client{base: pve.URL, token: "PVEAPIToken=x", http: client}
	if _, err := client.Get(pve.URL + "/away"); err != nil || elsewhere != nil {
		t.Fatalf("followed a redirect: %v %v", err, elsewhere)
	}
	if err := c.Get(t.Context(), "/away", nil); err == nil || !strings.Contains(err.Error(), "does not follow") || elsewhere != nil {
		t.Fatalf("followed a redirect: %v %v", err, elsewhere)
	}
	if withHeaders(base, pve.URL, nil) != http.RoundTripper(base) {
		t.Fatal("no headers, yet the transport is wrapped")
	}
}
