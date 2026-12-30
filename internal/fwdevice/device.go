// Package fwdevice reads and changes the rules of firewalls that are not on
// a Server: OPNsense, pfSense, MikroTik RouterOS and OpenWrt, and the cloud
// firewalls of Hetzner, DigitalOcean and OVHcloud, each through its own API.
//
// WeManageIt changes its own rules only. Where a device keeps a description
// they are the ones whose description starts with fwrules.Mark; where it
// does not (DigitalOcean, OVHcloud) they are the ones equal to what
// WeManageIt wrote last. Its rules come first and are replaced as a whole;
// all others stay where and as they are.
//
// Some devices take a change back by themselves unless it is kept in time
// (OpenWrt, MikroTik, OPNsense where it has savepoints). For the others Core
// puts the previous rules back, which needs the device to be reachable.
package fwdevice

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/fwrules"
	"wemanageit/internal/netguard"
)

// Config is where a device is and how to sign in.
type Config struct {
	Kind string
	// URL is an appliance's address, or a cloud API's region (OVHcloud: eu,
	// ca or us).
	URL string
	// Target is what of it: a cloud firewall's ID, an OVHcloud address, or
	// the interface or zone of rules that name none.
	Target string
	User   string
	Secret string
	// Extra is a third credential: OVHcloud's consumer key.
	Extra string
	// CA is a certificate in PEM to trust besides the system's.
	CA string
	// Client replaces the HTTP client, for tests.
	Client *http.Client
}

// Item is a rule on a device. Text is the rule in the form
// fwrules.DeviceRules writes, for WeManageIt's own; for the others it is
// what the device answered.
type Item struct {
	ID      string
	Text    string
	Managed bool
	Rule    Rule
	raw     json.RawMessage
	seq     int
}

// Rule is any rule on a device in words of its own.
type Rule struct {
	Direction   string `json:"direction"`
	Action      string `json:"action"`
	Protocol    string `json:"protocol"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Ports       string `json:"ports"`
	Interface   string `json:"interface"`
	Comment     string `json:"comment"`
	Off         bool   `json:"off"`
}

// State is a device's rules.
type State struct {
	Name    string
	Version string
	Items   []Item
	// raw is what a device that is written whole needs to be written back.
	raw json.RawMessage
}

// Managed are WeManageIt's rules on the device, in order.
func (s State) Managed() []string {
	out := []string{}
	for _, i := range s.Items {
		if i.Managed {
			out = append(out, i.Text)
		}
	}
	return out
}

// Device reads and writes one firewall.
type Device interface {
	// Read reads its rules. owned are WeManageIt's last known ones, for a
	// device that keeps no descriptions.
	Read(ctx context.Context, owned []string) (State, error)
	// Write replaces WeManageIt's rules with next. A token that is not empty
	// means that the device takes the change back by itself after hold unless
	// Keep is called with it. After an error the device may be half changed.
	Write(ctx context.Context, now State, next []string, hold time.Duration) (token string, err error)
	Keep(ctx context.Context, token string) error
	// Undo has the device take the change back now.
	Undo(ctx context.Context, token string) error
}

// Target is something a cloud account has a firewall for.
type Target struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Lister lists what Config.Target can be.
type Lister interface {
	Targets(ctx context.Context) ([]Target, error)
}

// New is the device of a kind.
func New(c Config) (Device, error) {
	if c.Client == nil {
		client, err := httpClient(c)
		if err != nil {
			return nil, err
		}
		c.Client = client
	}
	a := api{Config: c}
	switch c.Kind {
	case fwrules.OPNsense:
		return opnsense{a}, nil
	case fwrules.PfSense:
		return pfsense{a}, nil
	case fwrules.MikroTik:
		return mikrotik{a}, nil
	case fwrules.OpenWrt:
		return openwrt{a}, nil
	case fwrules.Hetzner:
		if a.URL == "" {
			a.URL = "https://api.hetzner.cloud/v1"
		}
		return hetzner{a}, nil
	case fwrules.DigitalOcean:
		if a.URL == "" {
			a.URL = "https://api.digitalocean.com/v2"
		}
		return digitalocean{a}, nil
	case fwrules.OVH:
		if base, ok := ovhRegions[a.URL]; ok {
			a.URL = base
		}
		return ovh{a}, nil
	}
	return nil, errors.New("unknown kind of firewall")
}

// Cloud reports whether a kind is a provider's public API rather than an
// appliance at an address of one's own.
func Cloud(kind string) bool {
	return kind == fwrules.Hetzner || kind == fwrules.DigitalOcean || kind == fwrules.OVH
}

// CheckURL is an appliance's address: https, without path or credentials.
func CheckURL(kind, raw string) (string, error) {
	if Cloud(kind) {
		if kind == fwrules.OVH {
			if _, ok := ovhRegions[raw]; !ok {
				return "", errors.New("OVHcloud's region is eu, ca or us")
			}
			return raw, nil
		}
		return "", nil
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || len(raw) > 300 {
		return "", errors.New("Give the address as https://host or https://host:port")
	}
	return u.String(), nil
}

func httpClient(c Config) (*http.Client, error) {
	t := &http.Transport{
		// An administrator typed an appliance's address, which is usually a
		// private one; a provider's never is.
		DialContext:           netguard.GuardedDialer(!Cloud(c.Kind), 10*time.Second).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if c.CA != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, errors.New("The certificate is not PEM")
		}
		t.TLSClientConfig.RootCAs = pool
	}
	return &http.Client{Timeout: time.Minute, Transport: t,
		// Credentials never follow a redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

// StatusError is an answer that is not a success.
type StatusError struct {
	Kind    string
	Status  int
	Message string
}

func (e StatusError) Error() string {
	name := fwrules.DeviceName(e.Kind)
	switch e.Status {
	case 401, 403:
		return fmt.Sprintf("%s refused the credentials or their rights (%d)", name, e.Status)
	case 429:
		return name + "'s rate limit was reached; try again later"
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s (%d)", name, e.Message, e.Status)
	}
	return fmt.Sprintf("%s answered %d", name, e.Status)
}

func missing(err error) bool {
	var s StatusError
	return errors.As(err, &s) && s.Status == http.StatusNotFound
}

type api struct{ Config }

const maxAnswer = 32 << 20

// call sends JSON and reads JSON. sign adds the credentials.
func (a api) call(ctx context.Context, method, path string, body, out any, sign func(*http.Request, []byte)) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.URL+path, bytes.NewReader(raw))
	if err != nil {
		return errors.New("the address is not valid")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	sign(req, raw)
	resp, err := a.Client.Do(req)
	if err != nil {
		// The error of a request names its address, which may hold more than
		// it should; the cause is enough.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("%s could not be reached: %w", fwrules.DeviceName(a.Kind), err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return fmt.Errorf("%s stopped answering", fwrules.DeviceName(a.Kind))
	}
	if len(answer) > maxAnswer {
		return errors.New("the answer is too large")
	}
	if resp.StatusCode >= 300 {
		return StatusError{a.Kind, resp.StatusCode, a.scrub(reason(answer))}
	}
	if out == nil || len(bytes.TrimSpace(answer)) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(answer))
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s answered in a form WeManageIt does not read", fwrules.DeviceName(a.Kind))
	}
	return nil
}

// scrub keeps credentials an API repeats out of what is shown.
func (a api) scrub(s string) string {
	for _, secret := range []string{a.Secret, a.Extra} {
		if len(secret) > 3 {
			s = strings.ReplaceAll(s, secret, "…")
		}
	}
	return s
}

// reason finds the message in an error answer.
func reason(raw []byte) string {
	var v struct {
		Message      string          `json:"message"`
		Detail       string          `json:"detail"`
		ErrorMessage string          `json:"errorMessage"`
		Error        json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var in struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(v.Error, &in)
	for _, s := range []string{in.Message, v.Detail, v.Message, v.ErrorMessage} {
		if s != "" {
			if len(s) > 300 {
				s = strings.ToValidUTF8(s[:300], "")
			}
			return s
		}
	}
	return ""
}

// text is the canonical form of a rule: JSON with sorted keys.
func text(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func fields(text string) (map[string]any, error) {
	var v map[string]any
	if err := json.Unmarshal([]byte(text), &v); err != nil || v == nil {
		return nil, errors.New("a rule to write could not be read")
	}
	return v, nil
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%.0f", x), ".")
	case bool:
		return fmt.Sprint(x)
	case json.Number:
		return x.String()
	}
	return ""
}

func strs(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, str(x))
	}
	return out
}

func marked(note string) bool { return strings.HasPrefix(note, fwrules.Mark) }

// claim marks the items equal to owned as WeManageIt's, each owned rule
// once, for devices that keep no descriptions.
func claim(items []Item, owned []string) {
	left := slices.Clone(owned)
	for i := range items {
		if j := slices.Index(left, items[i].Text); j >= 0 {
			items[i].Managed = true
			left = slices.Delete(left, j, j+1)
		}
	}
}

// Canonical puts rules in the order and form they compare in: RouterOS has a
// list for each address family, DigitalOcean's rules have no order, and
// cloud APIs may answer addresses in another one.
func Canonical(kind string, rules []string) []string {
	out := slices.Clone(rules)
	if out == nil {
		out = []string{}
	}
	switch kind {
	case fwrules.MikroTik:
		v6 := func(t string) int {
			if strings.Contains(t, `"family":"inet6"`) {
				return 1
			}
			return 0
		}
		slices.SortStableFunc(out, func(a, b string) int { return v6(a) - v6(b) })
	case fwrules.DigitalOcean:
		out = sortedField(out, "addresses")
		slices.Sort(out)
	case fwrules.Hetzner:
		out = sortedField(out, "ips")
	}
	return out
}

// Same reports whether two lists of rules are the same on a device.
func Same(kind string, a, b []string) bool {
	return slices.Equal(Canonical(kind, a), Canonical(kind, b))
}

func sortedField(rules []string, field string) []string {
	out := []string{}
	for _, t := range rules {
		if v, err := fields(t); err == nil {
			v[field] = sorted(strs(v[field]))
			t = text(v)
		}
		out = append(out, t)
	}
	return out
}
