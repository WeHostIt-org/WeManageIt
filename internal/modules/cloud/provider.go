package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/probe"
)

// A provider is one cloud or VPS API WeManageIt creates servers at. Its
// endpoint is fixed here, per provider: administrators give a token, never
// an address, so a connection cannot be pointed at anything else. Tests
// replace endpoints with their fake provider servers (fake_test.go); no
// other code changes it.
var endpoints = map[string]string{
	Hetzner:      "https://api.hetzner.cloud/v1",
	DigitalOcean: "https://api.digitalocean.com/v2",
	OVH:          "https://auth.cloud.ovh.net/v3",
}

// Providers WeManageIt speaks to.
const (
	Hetzner      = "hetzner"
	DigitalOcean = "digitalocean"
	// OVH is OVHcloud Public Cloud, through its OpenStack API (ovh.go).
	OVH = "ovh"
)

// Options are the parts of a connection that are not secret and that some
// providers need: OVHcloud's project, its OpenStack user and the regions to
// read.
type Options struct {
	Project string   `json:"project,omitempty"`
	User    string   `json:"user,omitempty"`
	Regions []string `json:"regions,omitempty"`
}

// ProviderInfo describes a provider for the connection dialog.
type ProviderInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Currency string `json:"currency"`
	// Endpoint is the fixed API address WeManageIt calls.
	Endpoint string `json:"endpoint"`
	// Scope says what token to create, with least privilege.
	Scope string `json:"scope"`
	// Protection says whether the provider has its own delete protection.
	Protection bool `json:"protection"`
	// Abilities are what a server can be asked beyond being created,
	// resized, stopped, started and destroyed: reboot, rescue, rebuild and
	// snapshot. reinstall says a rebuilt server gets new user data, so the
	// agent installs itself again.
	Abilities []string `json:"abilities"`
	// Quotas says whether the provider reports the account's limits.
	Quotas bool `json:"quotas"`
	// Invoices says whether invoices can be read through its API.
	Invoices bool `json:"invoices"`
	// Options says the connection also needs a project, a user and regions.
	Options bool `json:"options"`
}

// ProviderList is every provider, in a stable order.
func ProviderList() []ProviderInfo {
	return []ProviderInfo{
		{ID: Hetzner, Label: "Hetzner Cloud", Currency: "EUR", Endpoint: endpoints[Hetzner], Protection: true,
			Abilities: []string{"reboot", "rescue", "rebuild", "reinstall", "snapshot"},
			Scope:     "A project API token: Read to list servers and prices, Read & Write to create and delete servers. One token per project."},
		{ID: DigitalOcean, Label: "DigitalOcean", Currency: "USD", Endpoint: endpoints[DigitalOcean],
			Abilities: []string{"reboot", "rebuild", "snapshot"}, Quotas: true, Invoices: true,
			Scope: "A custom-scoped personal access token: read for droplet, regions, sizes, image, snapshot, block_storage, reserved_ip, firewall, vpc, ssh_key, tag and account; create, update and delete for droplet, and for the resources WeManageIt may add or remove. Add billing read to import invoices."},
		{ID: OVH, Label: "OVHcloud", Currency: "EUR", Endpoint: endpoints[OVH],
			Abilities: []string{"reboot", "rescue", "rebuild", "snapshot"}, Quotas: true, Options: true,
			Scope: "An OpenStack user of one Public Cloud project (Project Management, Users & Roles) with the Compute, Image, Network and Volume Operator roles: its name and password, and the project's ID."},
	}
}

func providerInfo(id string) (ProviderInfo, bool) {
	for _, p := range ProviderList() {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderInfo{}, false
}

// Machine is a server as its provider reports it. Every field is untrusted
// and bounded (clean).
type Machine struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Status    string            `json:"status"`
	Type      string            `json:"type"`
	Location  string            `json:"location"`
	Image     string            `json:"image"`
	VCPUs     int               `json:"vcpus"`
	MemoryMB  int               `json:"memoryMb"`
	DiskGB    int               `json:"diskGb"`
	IPv4      string            `json:"ipv4"`
	IPv6      string            `json:"ipv6"`
	Tags      map[string]string `json:"tags"`
	Protected bool              `json:"protected"`
	// Rescue says the server runs, or will next boot, its rescue system.
	Rescue  bool `json:"rescue"`
	Volumes int  `json:"volumes"`
	// Confirm says a resize waits for a last word (OpenStack).
	Confirm bool       `json:"-"`
	Created *time.Time `json:"created"`
	// Monthly is the provider's own price for this server in micros, when
	// it reports one with the server; the catalog fills it in otherwise.
	Monthly int64 `json:"monthly"`
}

// ServerType is a size a provider sells, with its prices per location.
type ServerType struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	VCPUs      int    `json:"vcpus"`
	MemoryMB   int    `json:"memoryMb"`
	DiskGB     int    `json:"diskGb"`
	Deprecated bool   `json:"deprecated"`
	// Monthly and Hourly are prices in micros of the provider's currency,
	// before tax: the price everywhere, unless Locations has one.
	Monthly   int64            `json:"monthly"`
	Hourly    int64            `json:"hourly"`
	Locations map[string]int64 `json:"locations,omitempty"`
}

// MonthlyAt is the type's monthly price at a location; 0 is unknown.
func (t ServerType) MonthlyAt(location string) int64 {
	if p, ok := t.Locations[location]; ok {
		return p
	}
	if len(t.Locations) > 0 {
		return 0
	}
	return t.Monthly
}

// Place is a location or an image.
type Place struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Catalog is what a connection may create.
type Catalog struct {
	Types     []ServerType `json:"types"`
	Locations []Place      `json:"locations"`
	Images    []Place      `json:"images"`
	// Prices are a month's price in micros of a gigabyte of snapshot and
	// of volume, and of one address kept unused; missing is unknown.
	Prices map[string]int64 `json:"prices"`
}

// The names of Catalog.Prices.
const (
	priceSnapshotGB = "snapshot-gb"
	priceVolumeGB   = "volume-gb"
	priceIP         = "ip"
)

// CreateRequest is one server to create. Tags carry WeManageIt's ownership
// (wmi-install, wmi-server, wmi-op and, for pools, wmi-pool).
type CreateRequest struct {
	Name     string
	Type     string
	Location string
	Image    string
	Tags     map[string]string
	// UserData installs the agent; it holds a single-use onboarding key
	// and is never logged, audited or stored.
	UserData string
	SSHKeys  []string
	// Firewall and Network are the provider's own IDs; empty is none.
	Firewall string
	Network  string
}

// ActInput is what an action on a server needs: the image of a rebuild
// (with its user data, where the provider takes new ones), the SSH keys
// that may sign in to the rescue system, or a snapshot's name and tags.
type ActInput struct {
	Image    string
	UserData string
	SSHKeys  []string
	Name     string
	Tags     map[string]string
}

// Resource is something else in the account: a snapshot, a volume, an
// address, a firewall, a network or an SSH key.
type Resource struct {
	Kind     string
	ID       string
	Name     string
	Location string
	// Detail is one line about it: an address, a range, a fingerprint.
	Detail string
	SizeGB float64
	// Attached is the provider's ID of the server it belongs to (a
	// snapshot's source, a volume's or address's holder), and InUse says
	// something uses it now.
	Attached  string
	InUse     bool
	Status    string
	Tags      map[string]string
	Protected bool
	Created   *time.Time
}

// ResourceRequest is a resource to create. Rules are a firewall's,
// PublicKey an SSH key's, Range a network's, and SizeGB, Location and
// Server a volume's.
type ResourceRequest struct {
	Kind      string
	Name      string
	Location  string
	SizeGB    int
	Server    string
	PublicKey string
	Range     string
	Rules     []FirewallRule
	Tags      map[string]string
}

// Quota is one of the account's limits, and how much of it is used.
type Quota struct {
	Name string
	Used int
	Most int
}

// Provider is a provider's API through one connection's token.
type Provider interface {
	// Test reads something small to check the token.
	Test(ctx context.Context) error
	Catalog(ctx context.Context) (Catalog, error)
	// List lists servers, all of them or those carrying a tag.
	List(ctx context.Context, tagKey, tagValue string) ([]Machine, error)
	// Get reads one server; found is false when the provider no longer
	// has it.
	Get(ctx context.Context, id string) (m Machine, found bool, err error)
	Create(ctx context.Context, in CreateRequest) (Machine, error)
	// Delete deletes a server; one already gone is not an error.
	Delete(ctx context.Context, id string) error
	// Power asks the provider to stop (a clean shutdown) or start a
	// server; the provider answers once it has accepted the action.
	Power(ctx context.Context, id, action string) error
	// Resize changes a stopped server's type, keeping its disk as it is
	// (so it can be resized back).
	Resize(ctx context.Context, id, typ string) error
	// Act reboots, rescues, unrescues, rebuilds or snapshots a server.
	Act(ctx context.Context, id, action string, in ActInput) error
	// Resources lists the account's snapshots, volumes, addresses,
	// firewalls, networks and SSH keys.
	Resources(ctx context.Context) ([]Resource, error)
	CreateResource(ctx context.Context, in ResourceRequest) (Resource, error)
	// DeleteResource deletes one; one already gone is not an error.
	DeleteResource(ctx context.Context, kind, id string) error
	// Quotas reads the account's limits; none when the provider has no
	// call for them.
	Quotas(ctx context.Context) ([]Quota, error)
}

// confirmer is a provider whose resizes wait for a last word.
type confirmer interface {
	Confirm(ctx context.Context, id string) error
}

// unknownAction is the answer to an action a provider does not have:
// nothing was sent.
func unknownAction(provider string) error {
	return &ProviderError{Status: 400, Message: provider + " has no such action", Definite: true}
}

// ProviderError is a provider's answer to a request it refused. Status is
// the HTTP status; Definite says the provider certainly did not act (a
// refusal before anything happened, such as an invalid request).
type ProviderError struct {
	Status   int
	Code     string
	Message  string
	Definite bool
}

func (e *ProviderError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("The provider answered %d (%s): %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("The provider answered %d: %s", e.Status, e.Message)
}

// errUncertain wraps errors after which a create may or may not have
// happened at the provider (a timeout, a dropped connection, a 5xx).
var errUncertain = errors.New("the provider's answer did not arrive")

// Limits on what a provider sends.
const (
	maxBody     = 4 << 20
	maxPages    = 50
	maxTags     = 64
	maxTagText  = 255
	maxNameText = 128
)

// newProvider is a provider for a kind and token; with a cache, pages'
// reads of the connection named scope are kept for a while
// (docs/PERFORMANCE.md).
func newProvider(kind, token string, opts Options, client *http.Client, cached ...cacheFor) (Provider, error) {
	base, ok := endpoints[kind]
	if !ok {
		return nil, fmt.Errorf("Unknown provider %q", kind)
	}
	a := &api{base: base, token: token, client: client}
	for _, c := range cached {
		a.cache, a.scope, a.version = c.layer, cacheScope(c.connection), c.version
	}
	switch kind {
	case Hetzner:
		return &hetzner{a}, nil
	case DigitalOcean:
		return &digitalocean{a}, nil
	case OVH:
		return newOVH(a, opts), nil
	}
	return nil, fmt.Errorf("Unknown provider %q", kind)
}

// guardedClient refuses private and metadata addresses and redirects (a
// provider never needs one, and a redirect would carry the token away).
func guardedClient() *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext:           probe.GuardedDialer(false, 10*time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
			MaxIdleConnsPerHost:   4,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// api is the HTTP part every provider shares: bearer token, JSON, bounded
// answers, errors without the token.
type api struct {
	base   string
	token  string
	client *http.Client
	cache  *perfcache.Layer
	scope  string
	// version names the token answers were read with.
	version string
	// header carries the token; empty is Authorization: Bearer.
	header string
}

// cacheFor names the cache and the connection a provider's answers are
// kept for.
type cacheFor struct {
	layer      *perfcache.Layer
	connection string
	// version names the token (a hash of its sealed form), so answers
	// read with an earlier token are not served.
	version string
}

// cacheScope is the performance layer's scope of a connection's answers.
func cacheScope(connection string) string { return "cloud:" + connection }

// tokenVersion names a sealed token without holding it.
func tokenVersion(sealed string) string {
	h := sha256.Sum256([]byte(sealed))
	return hex.EncodeToString(h[:8])
}

// do sends a request. A page's successful read may come from the cache;
// any change forgets the connection's cached answers.
func (a *api) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	if a.cache == nil {
		return a.send(ctx, method, path, body, out)
	}
	if method != "GET" {
		status, err := a.send(ctx, method, path, body, out)
		a.cache.Forget(ctx, perfcache.Cloud, a.scope)
		return status, err
	}
	var status int
	raw, err := a.cache.Remember(ctx, perfcache.Cloud, a.scope, []string{a.version, a.base, path}, func(ctx context.Context) ([]byte, error) {
		var answer json.RawMessage
		s, err := a.send(ctx, method, path, nil, &answer)
		status = s
		if err == nil && (s < 200 || s >= 300) {
			// Only answers that worked are kept.
			return nil, errNotKept{s}
		}
		return answer, err
	})
	var nk errNotKept
	switch {
	case errors.As(err, &nk):
		return nk.status, nil
	case err != nil:
		return status, err
	}
	if status == 0 {
		status = 200
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return status, errors.New("The provider's answer is not what WeManageIt expects")
		}
	}
	return status, nil
}

// errNotKept is a read that worked but whose status is not kept (a 404
// for a server that is gone, read again each time).
type errNotKept struct{ status int }

func (e errNotKept) Error() string { return "not kept" }

func (a *api) send(ctx context.Context, method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, reader)
	if err != nil {
		return 0, err
	}
	if a.header != "" {
		req.Header.Set(a.header, a.token)
	} else {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		// Whether the provider acted is unknown.
		return 0, fmt.Errorf("%w: %s", errUncertain, redact(err.Error(), a.token))
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return res.StatusCode, fmt.Errorf("%w: %s", errUncertain, redact(err.Error(), a.token))
	}
	if len(raw) > maxBody {
		return res.StatusCode, errors.New("The provider's answer is larger than 4 MB")
	}
	if res.StatusCode >= 300 {
		pe := &ProviderError{Status: res.StatusCode, Message: http.StatusText(res.StatusCode)}
		var e struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			ID      string `json:"id"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &e) == nil {
			switch {
			case e.Error != nil:
				pe.Code, pe.Message = clip(e.Error.Code, 64), clip(e.Error.Message, 300)
			case e.Message != "":
				pe.Code, pe.Message = clip(e.ID, 64), clip(e.Message, 300)
			}
		}
		// OpenStack wraps its refusal in a name of its own, such as
		// {"badRequest":{"message":"..."}}.
		var wrapped map[string]struct {
			Message string `json:"message"`
		}
		if a.header != "" && json.Unmarshal(raw, &wrapped) == nil {
			for _, w := range wrapped {
				if w.Message != "" {
					pe.Message = clip(w.Message, 300)
				}
			}
		}
		pe.Message = redact(pe.Message, a.token)
		// A refusal of the request itself means nothing was done; a 5xx,
		// a 409 conflict or a rate limit may follow a create that did
		// happen.
		pe.Definite = res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != 408 && res.StatusCode != 409 && res.StatusCode != 429
		if !pe.Definite {
			return res.StatusCode, fmt.Errorf("%w: %w", errUncertain, pe)
		}
		return res.StatusCode, pe
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return res.StatusCode, errors.New("The provider's answer is not what WeManageIt expects")
		}
	}
	return res.StatusCode, nil
}

// redact keeps the token out of anything shown, logged or audited.
func redact(s, secret string) string {
	if len(secret) >= 6 {
		s = strings.ReplaceAll(s, secret, "••••")
	}
	return s
}

// clip makes untrusted text printable and bounded.
func clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u2028' || r == '\u2029' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// cleanTags bounds a provider's tags.
func cleanTags(in map[string]string) map[string]string {
	out := map[string]string{}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(out) == maxTags {
			break
		}
		if c := clip(k, 128); c != "" {
			out[c] = clip(in[k], maxTagText)
		}
	}
	return out
}

var addressPattern = regexp.MustCompile(`^[0-9a-fA-F.:/]{2,50}$`)

func cleanAddress(s string) string {
	if addressPattern.MatchString(s) {
		return s
	}
	return ""
}

// statuses maps providers' server states to WeManageIt's.
func normalStatus(s string) string {
	switch strings.ToLower(s) {
	case "running", "active", "rescue", "password":
		return "running"
	case "initializing", "starting", "new", "rebuilding", "migrating", "build", "rebuild", "reboot", "hard_reboot", "resize", "revert_resize", "verify_resize":
		return "starting"
	case "stopping", "off", "archive", "shutoff", "suspended", "paused", "stopped":
		return "off"
	case "deleting":
		return "deleting"
	}
	return "unknown"
}

// snapshotName ends a snapshot's name with its operation, for providers
// whose snapshots take no tags; opOfName reads it back.
func snapshotName(name, op string) string {
	return clip(name, 80) + " (" + op + ")"
}

var opInName = regexp.MustCompile(`\(([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\)$`)

func opOfName(name string) string {
	if m := opInName.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

// Tag keys WeManageIt writes on what it creates.
const (
	tagInstall = "wmi-install"
	tagServer  = "wmi-server"
	tagOp      = "wmi-op"
	tagPool    = "wmi-pool"
)
