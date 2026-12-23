package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/netguard"
	"wemanageit/internal/probe"
)

// The outbound guard for the workspace's own provider calls (connection
// tests, model lists, and the assistant in later phases). Every connection
// is checked against the address it actually reaches, after name
// resolution: a local provider reaches only private addresses, a cloud
// provider only public ones, and cloud metadata addresses never. Redirects
// are not followed, so a key stays with the address it was saved for.

var (
	errMetadata  = errors.New("cloud metadata and link-local addresses are never reached")
	errNotLocal  = errors.New("a local provider reaches only private network addresses")
	errNotPublic = errors.New("a cloud provider reaches only public addresses")
)

// guardedDialer is the dialer of a provider call.
func guardedDialer(local bool) *net.Dialer {
	return netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		return checkAddr(ip, local)
	}})
}

// checkAddr says whether a provider call may connect to ip.
func checkAddr(ip netip.Addr, local bool) error {
	switch {
	case probe.IsMetadata(ip) || ip.Unmap().IsLinkLocalUnicast() || ip.Unmap().IsLinkLocalMulticast():
		return errMetadata
	case local && !localAddr(ip):
		return errNotLocal
	case !local && probe.IsPrivate(ip):
		return errNotPublic
	}
	return nil
}

func (m *Module) client(local bool) *http.Client {
	if m.Client != nil {
		return m.Client(local)
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           guardedDialer(local).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			MaxIdleConnsPerHost:   2,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (m *Module) lookup(ctx context.Context, host string) ([]string, error) {
	if m.Resolve != nil {
		return m.Resolve(ctx, host)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupHost(ctx, host)
}

// checkEndpoint checks a local or compatible provider's address and says
// whether it is on the private network: an address of http or https with
// no credentials, query or fragment, never a metadata address, and either
// wholly private (every address the name resolves to) or wholly public.
func (m *Module) checkEndpoint(ctx context.Context, raw string) (string, bool, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", false, errors.New("Give the provider's address, such as http://ollama:11434/v1")
	}
	if len(raw) > 500 {
		return "", false, errors.New("The address is at most 500 characters")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
		return "", false, errors.New("Give an http or https address, such as http://ollama:11434/v1")
	case u.User != nil:
		return "", false, errors.New("Put keys in a key, not in the address")
	case u.RawQuery != "" || u.Fragment != "":
		return "", false, errors.New("The address takes no query or fragment")
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		found, err := m.lookup(ctx, host)
		if err != nil || len(found) == 0 {
			return "", false, fmt.Errorf("%s does not resolve from WeManageIt", host)
		}
		for _, f := range found {
			if ip, err := netip.ParseAddr(f); err == nil {
				addrs = append(addrs, ip)
			}
		}
	}
	private, public := 0, 0
	for _, ip := range addrs {
		if probe.IsMetadata(ip) || ip.Unmap().IsLinkLocalUnicast() || ip.Unmap().IsLinkLocalMulticast() {
			return "", false, errMetadata
		}
		if probe.IsPrivate(ip) {
			private++
		} else {
			public++
		}
	}
	if private > 0 && public > 0 {
		return "", false, errors.New("The address resolves to private and public addresses at once; use one that is only one or the other")
	}
	local := private > 0
	if !local && u.Scheme != "https" {
		return "", false, errors.New("A provider on the internet is reached over https only")
	}
	return u.String(), local, nil
}

// ModelInfo is one model a provider lists.
type ModelInfo struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// listModels asks a provider for its models with key (which may be empty
// for a local provider without one). Errors never contain the key.
func (m *Module) listModels(ctx context.Context, p ProviderPolicy, key string) ([]ModelInfo, error) {
	prov, _ := llm.ProviderOf(p.Provider)
	base := endpointOf(p)
	if base == "" {
		return nil, fmt.Errorf("give %s an address first", prov.Title)
	}
	var target string
	switch prov.API {
	case "anthropic":
		target = base + "/v1/models?limit=100"
	case "openai", "gemini":
		target = base + "/models"
	default:
		return nil, fmt.Errorf("%s has no model list; its key is tested when it is first used", prov.Title)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, errors.New("the provider's address is not valid")
	}
	switch prov.API {
	case "anthropic":
		req.Header.Set("X-Api-Key", key)
		req.Header.Set("Anthropic-Version", "2023-06-01")
	case "gemini":
		req.Header.Set("X-Goog-Api-Key", key)
	default:
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	res, err := m.client(isLocal(p)).Do(req)
	if err != nil {
		return nil, scrub(fmt.Errorf("could not reach %s: %w", prov.Title, unwrapURL(err)), key)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(body))
		var shaped struct {
			Error any `json:"error"`
		}
		if json.Unmarshal(body, &shaped) == nil && shaped.Error != nil {
			switch e := shaped.Error.(type) {
			case string:
				msg = e
			case map[string]any:
				if s, ok := e["message"].(string); ok {
					msg = s
				}
			}
		}
		msg = clip(msg, 300)
		if res.StatusCode == 401 || res.StatusCode == 403 {
			return nil, scrub(fmt.Errorf("%s refused the key (%d): %s", prov.Title, res.StatusCode, msg), key)
		}
		return nil, scrub(fmt.Errorf("%s answered %d: %s", prov.Title, res.StatusCode, msg), key)
	}
	var shaped struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
		Models []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &shaped); err != nil {
		return nil, fmt.Errorf("%s gave a model list WeManageIt cannot read", prov.Title)
	}
	out := []ModelInfo{}
	for _, d := range shaped.Data {
		if d.ID != "" && len(out) < 500 {
			out = append(out, ModelInfo{ID: clip(d.ID, 200), Title: clip(d.DisplayName, 200)})
		}
	}
	for _, d := range shaped.Models {
		if d.Name != "" && len(out) < 500 {
			out = append(out, ModelInfo{ID: clip(strings.TrimPrefix(d.Name, "models/"), 200), Title: clip(d.DisplayName, 200)})
		}
	}
	slices.SortFunc(out, func(a, b ModelInfo) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// unwrapURL drops the request's address from a transport error, so the
// message names the problem rather than repeating the URL.
func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// scrub removes a key from an error's text, whatever its source.
func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, s := range secrets {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "[hidden]")
		}
	}
	return errors.New(msg)
}
