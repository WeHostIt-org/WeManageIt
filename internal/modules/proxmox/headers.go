package proxmox

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// Custom headers on a cluster's connection, for one behind a reverse proxy
// that asks for its own credential. Values are secrets: sealed in the vault,
// never returned, audited or logged, and sent to the cluster's own address
// only.
const headerSchema = `ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS headers text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS header_names jsonb NOT NULL DEFAULT '[]';`

const (
	maxHeaders     = 10
	maxHeaderValue = 4096
)

// HeaderInput is one custom header. An empty Value keeps the saved one of
// that name.
type HeaderInput struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// reservedHeaders are what WeManageIt, HTTP or Proxmox itself uses: setting
// one would break requests or replace the API token.
var reservedHeaders = []string{"Accept-Encoding", "Authorization", "Connection", "Cookie", "Csrfpreventiontoken", "Expect", "Host", "Keep-Alive", "Origin", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// mergeHeaders checks the headers given and fills empty values from the
// saved ones. fresh refuses that: every value has to be given.
func mergeHeaders(in, saved []HeaderInput, fresh bool) ([]HeaderInput, error) {
	if len(in) > maxHeaders {
		return nil, fmt.Errorf("Keep to %d custom headers", maxHeaders)
	}
	out := []HeaderInput{}
	for _, h := range in {
		name := http.CanonicalHeaderKey(strings.TrimSpace(h.Name))
		switch {
		case name == "" || len(name) > 128 || !httpguts.ValidHeaderFieldName(name):
			return nil, errors.New("Name each custom header as HTTP does, such as X-Proxy-Token")
		case slices.Contains(reservedHeaders, name) || strings.HasPrefix(name, "Content-") || strings.HasPrefix(name, "Proxy-") || strings.HasPrefix(name, "Sec-Websocket-"):
			return nil, errors.New("WeManageIt sets " + name + " itself; choose another header")
		case slices.ContainsFunc(out, func(o HeaderInput) bool { return o.Name == name }):
			return nil, errors.New("The custom header " + name + " is given twice")
		}
		value := h.Value
		if value == "" {
			i := slices.IndexFunc(saved, func(o HeaderInput) bool { return o.Name == name })
			switch {
			case i < 0:
				return nil, errors.New("Give the custom header " + name + " a value")
			case fresh:
				return nil, errors.New("The address or the fingerprint changed: enter the value of the custom header " + name + " again, or remove it")
			}
			value = saved[i].Value
		}
		if len(value) > maxHeaderValue || !httpguts.ValidHeaderFieldValue(value) || strings.TrimSpace(value) != value {
			return nil, fmt.Errorf("The value of %s is one line of up to %d characters, without spaces around it", name, maxHeaderValue)
		}
		out = append(out, HeaderInput{Name: name, Value: value})
	}
	return out, nil
}

func headerNames(list []HeaderInput) []string {
	names := make([]string, 0, len(list))
	for _, h := range list {
		names = append(names, h.Name)
	}
	return names
}

// sealHeaders and openHeaders keep the headers as one sealed value.
func (m *Module) sealHeaders(list []HeaderInput) string {
	if len(list) == 0 {
		return ""
	}
	b, _ := json.Marshal(list)
	return m.Vault.Seal(string(b))
}

func (m *Module) openHeaders(sealed string) ([]HeaderInput, error) {
	if sealed == "" {
		return nil, nil
	}
	var list []HeaderInput
	raw, err := m.Vault.Open(sealed)
	if err != nil || json.Unmarshal([]byte(raw), &list) != nil {
		return nil, errors.New("Could not decrypt the cluster's custom headers")
	}
	return list, nil
}

// headerTransport adds a cluster's custom headers to requests for its own
// address. A redirect elsewhere goes without them.
type headerTransport struct {
	next    *http.Transport
	host    string
	headers []HeaderInput
}

func withHeaders(next *http.Transport, address string, headers []HeaderInput) http.RoundTripper {
	u, err := url.Parse(address)
	if len(headers) == 0 || err != nil {
		return next
	}
	return &headerTransport{next: next, host: u.Host, headers: headers}
}

func (t *headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "https" && strings.EqualFold(r.URL.Host, t.host) {
		r = r.Clone(r.Context())
		for _, h := range t.headers {
			r.Header.Set(h.Name, h.Value)
		}
	}
	return t.next.RoundTrip(r)
}

// CloseIdleConnections lets http.Client.CloseIdleConnections reach the
// transport below.
func (t *headerTransport) CloseIdleConnections() { t.next.CloseIdleConnections() }
