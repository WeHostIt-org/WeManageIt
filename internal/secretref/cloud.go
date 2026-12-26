package secretref

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/awssig"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// Secrets in Azure Key Vault and AWS Secrets Manager. A reference names the
// backend, because there is no default one of these:
// azurekv://<backend>/<name> and awssm://<backend>/<name>, with #<field> for
// one field of a secret that is JSON (AWS only). What the services answer
// is never repeated in an error, since it may hold what was sent.

// The kinds of backend that references name.
const (
	Azure = "azure"
	AWS   = "aws"
)

// schemes are the references' schemes by the kind of backend.
var schemes = map[string]string{Azure: "azurekv", AWS: "awssm"}

// SchemeOf starts the references to a kind of backend, with ://.
func SchemeOf(kind string) string {
	if s := schemes[kind]; s != "" {
		return s + "://"
	}
	return Prefix
}

var (
	backendRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	azureName = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	codeRe    = regexp.MustCompile(`^[A-Za-z]{1,80}$`)
)

func parseCloud(kind, rest string) (Ref, error) {
	start := SchemeOf(kind)
	if len(rest) > 512 {
		return Ref{}, errors.New("Keep references under 512 characters")
	}
	location, key, hasKey := strings.Cut(rest, "#")
	backend, name, _ := strings.Cut(location, "/")
	if !backendRe.MatchString(backend) || name == "" {
		return Ref{}, fmt.Errorf("Write the reference as %s<backend>/<name>, with the backend's name under Integrations", start)
	}
	r := Ref{Kind: kind, Mount: backend, Path: name, Key: key}
	if kind == Azure {
		if hasKey {
			return Ref{}, errors.New("A Key Vault secret has no fields, so its reference has no #")
		}
		if !azureName.MatchString(name) {
			return Ref{}, errors.New("Key Vault secret names are letters, digits and dashes")
		}
		return r, nil
	}
	for _, part := range strings.Split(name, "/") {
		if !partRe.MatchString(part) || part == "." || part == ".." {
			return Ref{}, fmt.Errorf("%q is not a valid part of a secret's name", part)
		}
	}
	if hasKey && !keyRe.MatchString(key) {
		return Ref{}, fmt.Errorf("%q is not a valid field", key)
	}
	return r, nil
}

// Under says whether a secret's name is in the part a workspace may read:
// folders for AWS, and what begins with the prefix and a dash for Azure,
// whose names have no folders.
func (r Ref) Under(prefix string) bool {
	sep := "/"
	if r.Kind == Azure {
		prefix, sep = strings.ReplaceAll(prefix, "/", "-"), "-"
	}
	return r.Path == prefix || strings.HasPrefix(r.Path, prefix+sep)
}

// Overlap says whether two workspaces' prefixes in one Key Vault reach the
// same secrets, though they do not look it: a dash separates words as well
// as folders, and Key Vault does not tell capitals apart.
func Overlap(a, b string) bool {
	flat := func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.Trim(s, "/"), "/", "-")) + "-"
	}
	a, b = flat(a), flat(b)
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// Same says whether two references read the same value.
func (r Ref) Same(o Ref) bool {
	if r.Kind == Azure && o.Kind == Azure {
		return r.Mount == o.Mount && strings.EqualFold(r.Path, o.Path)
	}
	return r == o
}

// Store is a backend that holds secrets: an OpenBao or Vault server
// (Client) or a cloud's (Cloud).
type Store interface {
	// Secure refuses one that a value would reach without TLS.
	Secure() error
	Get(ctx context.Context, r Ref) (string, Meta, error)
	// Set writes one secret, or one key of it. With create it refuses one
	// that exists; without it, one that does not.
	Set(ctx context.Context, r Ref, value string, create bool) (Meta, error)
	Drop(ctx context.Context, r Ref) error
	// Undo takes back a value Set just created. Once somebody else changed
	// the secret it is left alone, with ErrChanged.
	Undo(ctx context.Context, r Ref, wrote Meta) error
}

// ErrChanged is returned when a value to take back is no longer the current
// one.
var ErrChanged = errors.New("Somebody changed the secret there in the meantime")

// Get reads one key.
func (c *Client) Get(ctx context.Context, r Ref) (string, Meta, error) {
	data, meta, err := c.Read(ctx, r.Mount, r.Path)
	if err != nil {
		return "", meta, err
	}
	v, ok := Value(data, r.Key)
	if !ok {
		return "", meta, c.fail("the secret "+r.Location()+" has no key "+r.Key, false)
	}
	return v, meta, nil
}

var (
	public  = cloudHTTP(false, nil)
	private = cloudHTTP(true, http.ProxyFromEnvironment)
	own     = ownHTTP()
)

// OwnHTTP reaches an OpenBao or Vault server, which is mostly on the network
// Core is on. Only cloud metadata addresses are refused.
func OwnHTTP() *http.Client { return own }

func ownHTTP() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = netguard.GuardedDialer(true, 10*time.Second).DialContext
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: noRedirect}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// CloudHTTP reaches Azure and AWS, which are on the internet: a private
// address is refused, so that one an administrator typed, or a name that
// changed, does not lead Core into its own network. allowPrivate is for a
// private endpoint, and for an outgoing proxy. Link-local and cloud metadata
// addresses are refused either way.
//
// Behind a proxy Core sees the proxy's address and not the service's. So an
// address in the URL is checked before anything is sent, and what a name
// leads to is up to the proxy.
func CloudHTTP(allowPrivate bool) *http.Client {
	if allowPrivate {
		return private
	}
	return public
}

// cloudHTTP follows no redirect with the credentials. TLS always ends at the
// service.
func cloudHTTP(allowPrivate bool, proxy func(*http.Request) (*url.URL, error)) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = netguard.CloudDialer(allowPrivate, 10*time.Second).DialContext
	t.Proxy = proxy
	return &http.Client{Transport: &cloudTransport{t}, Timeout: 15 * time.Second, CheckRedirect: noRedirect}
}

// cloudTransport checks the host of a request that goes through a proxy,
// which the dialer never sees.
type cloudTransport struct{ *http.Transport }

func (t *cloudTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.Proxy != nil {
		via, err := t.Proxy(req)
		if err == nil && via != nil {
			err = proxied(req.URL.Hostname())
		}
		if err != nil {
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, err
		}
	}
	return t.Transport.RoundTrip(req)
}

// PlainHost says whether a host is written in ASCII only. Go turns other
// digits and dots, such as full-width ones, into plain ones when it sends a
// request, so that a name would become an address after it was checked. A
// name in another script can be written as xn--.
func PlainHost(host string) bool {
	return !strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || r >= 0x7f })
}

var errProxied = errors.New("private address behind a proxy")

// proxied refuses a host that a proxy must not be asked for: a private or
// metadata address, also in the short, octal and hexadecimal ways to write
// one that Go does not read but a proxy may.
func proxied(host string) error {
	if !PlainHost(host) {
		return errProxied
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		if err = netguard.CheckCloud(ip, false); errors.Is(err, netguard.ErrPrivate) {
			return errProxied
		}
		return err
	}
	last := host[strings.LastIndex(host, ".")+1:]
	if last == "" || last == "localhost" || last[0] >= '0' && last[0] <= '9' {
		return errProxied // No public name ends with a number.
	}
	return nil
}

// Blocked words why an address was not dialled, or is empty when that was
// not the reason.
func Blocked(err error) string {
	switch {
	case errors.Is(err, netguard.ErrPrivate):
		return "is a private address. An administrator can turn on Allow Private Addresses if that is right"
	case errors.Is(err, netguard.ErrMetadata):
		return "is a cloud metadata address, which Core never calls"
	case errors.Is(err, netguard.ErrLinkLocal):
		return "is a link-local address, where no cloud has this service"
	case errors.Is(err, errProxied):
		return "is an address in a private network, and Core does not ask an outgoing proxy for one. Add it to NO_PROXY, or use the service's public name"
	}
	return ""
}

// Cloud talks to one Azure Key Vault, or to one account and region of AWS
// Secrets Manager.
type Cloud struct {
	ID, Name, Kind string
	Version        int
	// VaultURL, Tenant, ClientID and Authority are Azure's; Region,
	// AccessKey and Endpoint AWS's.
	VaultURL, Tenant, ClientID, Authority string
	Region, AccessKey, Endpoint           string
	Credential                            string
	// AllowPrivate: it may be reached at a private address.
	AllowPrivate bool
	HTTP         *http.Client
}

// Address is where secrets are sent.
func (c *Cloud) Address() string {
	if c.Kind == Azure {
		return strings.TrimRight(c.VaultURL, "/")
	}
	if c.Endpoint != "" {
		return strings.TrimRight(c.Endpoint, "/")
	}
	return "https://secretsmanager." + c.Region + ".amazonaws.com"
}

func (c *Cloud) authority() string {
	if c.Authority != "" {
		return strings.TrimRight(c.Authority, "/")
	}
	return "https://login.microsoftonline.com"
}

func (c *Cloud) fail(reason string, temporary bool) *Error {
	label := "Azure Key Vault"
	if c.Kind == AWS {
		label = "AWS Secrets Manager"
	}
	return &Error{Backend: c.Name, Label: label, Reason: reason, Temporary: temporary}
}

// Secure refuses a backend whose addresses are not all https. do calls it
// for every request, so nothing is read over http either.
func (c *Cloud) Secure() error {
	list := []string{c.Address()}
	if c.Kind == Azure {
		list = append(list, c.authority())
	}
	for _, a := range list {
		if u, err := url.Parse(a); err != nil || u.Scheme != "https" || u.Host == "" {
			return c.fail("its address is not https, so Core neither reads secrets there nor sends any. Change it under Integrations, Secret Backends", false)
		}
	}
	return nil
}

// answer is what a service said: its status, and its error's code.
type answer struct {
	status int
	code   string
}

func (c *Cloud) do(req *http.Request, out any) (answer, error) {
	if err := c.Secure(); err != nil {
		return answer{}, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return answer{}, c.fail(cancelled, false)
		}
		if why := Blocked(err); why != "" {
			return answer{}, c.fail(req.URL.Host+" "+why, false)
		}
		return answer{}, c.fail("could not reach "+req.URL.Host, true)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return answer{}, c.fail("could not read the answer of "+req.URL.Host, true)
	}
	if res.StatusCode < 300 {
		if out != nil && json.Unmarshal(raw, out) != nil {
			return answer{}, c.fail(notJSON, false)
		}
		return answer{status: res.StatusCode}, nil
	}
	var e struct {
		Type  string          `json:"__type"`
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	a := answer{res.StatusCode, e.Type[strings.LastIndex(e.Type, "#")+1:]}
	if a.code == "" {
		var azure struct {
			Code       string `json:"code"`
			InnerError struct {
				Code string `json:"code"`
			} `json:"innererror"`
		}
		_ = json.Unmarshal(e.Error, &azure)
		if a.code = azure.InnerError.Code; a.code == "" {
			a.code = azure.Code
		}
	}
	if !codeRe.MatchString(a.code) {
		a.code = ""
	}
	return a, nil
}

// refused words an answer that is not the one hoped for.
func (c *Cloud) refused(what string, a answer) error {
	switch {
	case a.status == 403 || strings.HasPrefix(a.code, "AccessDenied"):
		return c.fail("permission denied to "+what, false)
	case a.status >= 500 || a.status == 429 || strings.Contains(a.code, "Throttling"):
		return c.fail(fmt.Sprintf("answered HTTP %d", a.status), true)
	case a.code != "":
		return c.fail("refused to "+what+": "+a.code, false)
	}
	return c.fail(fmt.Sprintf("answered HTTP %d", a.status), false)
}

func (c *Cloud) none(r Ref) error { return c.fail("there is no secret "+r.Path, false) }

func (c *Cloud) Get(ctx context.Context, r Ref) (string, Meta, error) {
	text, meta, err := c.text(ctx, r)
	if err != nil {
		return "", meta, err
	}
	v, err := c.field(text, r)
	return v, meta, err
}

// text is a whole secret as the service keeps it.
func (c *Cloud) text(ctx context.Context, r Ref) (string, Meta, error) {
	if err := c.Secure(); err != nil {
		return "", Meta{}, err
	}
	if c.Kind == Azure {
		s, err := c.azureGet(ctx, r, "")
		return s.Value, s.meta(), err
	}
	s, err := c.awsGet(ctx, r)
	return s.SecretString, s.meta(), err
}

func (c *Cloud) field(text string, r Ref) (string, error) {
	if r.Key == "" {
		return text, nil
	}
	fields, err := c.fields(text, r)
	if err != nil {
		return "", err
	}
	raw, ok := fields[r.Key]
	if !ok {
		return "", c.fail("the secret "+r.Path+" has no field "+r.Key, false)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	return string(raw), nil
}

func (c *Cloud) fields(text string, r Ref) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil || fields == nil {
		return nil, c.fail("the secret "+r.Path+" is not a JSON object, so it has no fields", false)
	}
	return fields, nil
}

func (c *Cloud) Set(ctx context.Context, r Ref, value string, create bool) (Meta, error) {
	if err := c.Secure(); err != nil {
		return Meta{}, err
	}
	set := c.awsSet
	if c.Kind == Azure {
		set = c.azureSet
	}
	meta, err := set(ctx, r, value, create)
	return meta, settle(ctx, c, r, value, create, err)
}

// Drop deletes a secret, or one field of it. Both services keep a deleted
// secret for a while, so it can be restored there. One that is gone already
// is fine.
func (c *Cloud) Drop(ctx context.Context, r Ref) error {
	if err := c.Secure(); err != nil {
		return err
	}
	if c.Kind == Azure {
		a, err := c.azure(ctx, "DELETE", r, "", nil, nil)
		if err == nil && a.status >= 300 && a.status != 404 {
			err = c.refused("delete secrets", a)
		}
		return err
	}
	return c.awsDrop(ctx, r)
}

// Undo is Drop, if the current version is still the one Core wrote.
func (c *Cloud) Undo(ctx context.Context, r Ref, wrote Meta) error {
	if wrote.id == "" {
		return ErrChanged
	}
	if err := c.Secure(); err != nil {
		return err
	}
	_, now, err := c.text(ctx, r)
	switch {
	case missing(err):
		return nil
	case err != nil:
		return err
	case now.id != wrote.id:
		return ErrChanged
	}
	if c.Kind == Azure {
		// Deleting takes every version, so only when all of them are Core's.
		list, err := c.azureVersions(ctx, r)
		if err != nil {
			return err
		}
		if list.others(wrote.id) {
			return c.azureYield(ctx, r, wrote.id, list)
		}
	}
	return c.Drop(ctx, r)
}

// SignIn checks the credentials without reading a secret (Azure).
func (c *Cloud) SignIn(ctx context.Context) error {
	_, err := c.azureToken(ctx)
	return err
}

// ---- Azure Key Vault -----------------------------------------------------

type azureSecret struct {
	// ID is the secret's address, which ends with its version.
	ID          string            `json:"id"`
	Value       string            `json:"value"`
	ContentType string            `json:"contentType"`
	Tags        map[string]string `json:"tags"`
	// Managed: it belongs to a certificate.
	Managed    bool `json:"managed"`
	Attributes struct {
		Updated int64 `json:"updated"`
		// NotBefore and Expires are when it may be used, if somebody said so.
		NotBefore *int64 `json:"nbf"`
		Expires   *int64 `json:"exp"`
	} `json:"attributes"`
}

func (s azureSecret) meta() Meta {
	m := Meta{id: s.version()}
	if s.Attributes.Updated != 0 {
		m.UpdatedAt = time.Unix(s.Attributes.Updated, 0)
	}
	return m
}

func (s azureSecret) version() string { return s.ID[strings.LastIndex(s.ID, "/")+1:] }

func (c *Cloud) tokenKey() string {
	return "azure:" + c.ID + ":" + fmt.Sprint(c.Version) + ":" + c.VaultURL
}

// azureToken signs Core in with Entra ID, and keeps the token for half its
// life.
func (c *Cloud) azureToken(ctx context.Context) (string, error) {
	if err := c.Secure(); err != nil {
		return "", err
	}
	if v, ok := tokens.Load(c.tokenKey()); ok && time.Now().Before(v.(cachedToken).until) {
		return v.(cachedToken).token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.ClientID}, "client_secret": {c.Credential}, "scope": {"https://vault.azure.net/.default"}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.authority()+"/"+url.PathEscape(c.Tenant)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", c.fail("the authority host is not valid", false)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	a, err := c.do(req, &out)
	if err != nil {
		return "", err
	}
	if a.status >= 300 || out.AccessToken == "" {
		return "", c.fail(fmt.Sprintf("Entra ID sign-in failed with HTTP %d", a.status), a.status >= 500)
	}
	if out.ExpiresIn > 0 && c.ID != "" {
		tokens.Store(c.tokenKey(), cachedToken{out.AccessToken, time.Now().Add(time.Duration(out.ExpiresIn) * time.Second / 2)})
	}
	return out.AccessToken, nil
}

// azure sends one request about a secret; more is what follows its name.
func (c *Cloud) azure(ctx context.Context, method string, r Ref, more string, body, out any) (answer, error) {
	token, err := c.azureToken(ctx)
	if err != nil {
		return answer{}, err
	}
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Address()+"/secrets/"+url.PathEscape(r.Path)+more+"?api-version=7.4", bytes.NewReader(raw))
	if err != nil {
		return answer{}, c.fail("the vault URL is not valid", false)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	a, err := c.do(req, out)
	if a.status == 401 || a.status == 403 {
		tokens.Delete(c.tokenKey())
	}
	return a, err
}

// azureGet reads the current version, or the one more names.
func (c *Cloud) azureGet(ctx context.Context, r Ref, more string) (azureSecret, error) {
	var s azureSecret
	a, err := c.azure(ctx, "GET", r, more, nil, &s)
	switch {
	case err != nil:
		return s, err
	case a.status == 404:
		return s, c.none(r)
	case a.status >= 300:
		return s, c.refused("read "+r.Path, a)
	}
	return s, nil
}

// azureSet makes a new version of a secret. Key Vault has no check that it
// is still the one that was read, but it keeps every version.
func (c *Cloud) azureSet(ctx context.Context, r Ref, value string, create bool) (Meta, error) {
	old, err := c.azureGet(ctx, r, "")
	switch {
	case err == nil && create:
		return Meta{}, ErrTaken
	case err != nil && !(create && missing(err)):
		return Meta{}, err
	case old.Managed:
		return Meta{}, c.fail("the secret "+r.Path+" belongs to a certificate and changes with it", false)
	}
	if create {
		// Asked before anything is written: without the right to list, Core
		// could not tell afterwards whether it wrote over somebody's value.
		list, err := c.azureVersions(ctx, r)
		if err != nil {
			return Meta{}, err
		}
		if list.others("") {
			return Meta{}, ErrTaken
		}
	}
	// A new value does not inherit the old one's dates: it may well replace
	// one that expired.
	old.Attributes.NotBefore, old.Attributes.Expires = nil, nil
	s, err := c.azurePut(ctx, r, value, old)
	if err != nil || !create {
		return s.meta(), sent(err)
	}
	if s.version() == "" {
		return Meta{}, sent(c.fail("did not say which version it made", true))
	}
	// Key Vault cannot be asked to create only, so somebody else may have
	// made the secret after Core looked, and has Core's version on top now.
	list, err := retry(ctx, "", func() (azureVersions, error) { return c.azureVersions(context.WithoutCancel(ctx), r) })
	if err != nil {
		return Meta{}, &unsettled{err}
	}
	if list.others(s.version()) {
		return Meta{}, c.azureYield(ctx, r, s.version(), list)
	}
	return s.meta(), nil
}

// azurePut makes value the current version, described as like is.
func (c *Cloud) azurePut(ctx context.Context, r Ref, value string, like azureSecret) (azureSecret, error) {
	body := map[string]any{"value": value}
	if like.ContentType != "" {
		body["contentType"] = like.ContentType
	}
	if len(like.Tags) > 0 {
		body["tags"] = like.Tags
	}
	dates := map[string]int64{}
	if like.Attributes.NotBefore != nil {
		dates["nbf"] = *like.Attributes.NotBefore
	}
	if like.Attributes.Expires != nil {
		dates["exp"] = *like.Attributes.Expires
	}
	if len(dates) > 0 {
		body["attributes"] = dates
	}
	var s azureSecret
	a, err := c.azure(ctx, "PUT", r, "", body, &s)
	switch {
	case err != nil:
		return s, err
	case a.status == 409:
		return s, c.fail("a deleted secret named "+r.Path+" can still be restored there. Purge it, or choose another name", false)
	case a.status >= 300:
		return s, c.refused("write "+r.Path, a)
	}
	return s, nil
}

// azureVersions is what Key Vault says about a secret's versions, never with
// a value. A name that was never used has none.
type azureVersions struct {
	Value []struct {
		ID         string `json:"id"`
		Attributes struct {
			Created int64 `json:"created"`
			Enabled bool  `json:"enabled"`
		} `json:"attributes"`
	} `json:"value"`
	NextLink string `json:"nextLink"`
}

// others says whether there are versions besides mine. Core's own secret has
// one, so more than a page is somebody else's.
func (l azureVersions) others(mine string) bool {
	if l.NextLink != "" {
		return true
	}
	for _, v := range l.Value {
		if (azureSecret{ID: v.ID}).version() != mine {
			return true
		}
	}
	return false
}

func (c *Cloud) azureVersions(ctx context.Context, r Ref) (azureVersions, error) {
	var list azureVersions
	a, err := c.azure(ctx, "GET", r, "/versions", nil, &list)
	switch {
	case err != nil || a.status == 404:
		return azureVersions{}, err
	case a.status == 401 || a.status == 403:
		return list, c.fail("permission denied to list the versions of "+r.Path+". Core creates a secret only where it can check that it does not write over somebody else's: give its account the List permission on secrets", false)
	case a.status >= 300:
		return list, c.refused("list the versions of "+r.Path, a)
	}
	return list, nil
}

// azureYield gives a secret back to whoever made it at the same moment as
// Core: their version becomes the current one again, and Core's, mine, is
// turned off. It always answers with a Race, which says what is left.
func (c *Cloud) azureYield(ctx context.Context, r Ref, mine string, list azureVersions) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	who := "Somebody else created " + r.Path + " in " + c.Name + " at the same moment. "
	theirs, at, one := "", int64(-1), list.NextLink == ""
	for _, v := range list.Value {
		id := (azureSecret{ID: v.ID}).version()
		switch {
		case id == mine || !v.Attributes.Enabled:
		case v.Attributes.Created > at:
			theirs, at = id, v.Attributes.Created
		case v.Attributes.Created == at:
			one = false // Two in one second: nobody can say which was last.
		}
	}
	left := &Race{who + "Core's value is still the current value of their secret, in version " + mine + ". Make their own version the current one there again, and turn Core's off."}
	now, err := c.azureGet(ctx, r, "")
	if err != nil {
		return left
	}
	if now.version() == mine {
		if theirs == "" || !one {
			return left
		}
		old, err := c.azureGet(ctx, r, "/"+theirs)
		if err != nil {
			return left
		}
		if _, err = c.azurePut(ctx, r, old.Value, old); err != nil {
			return left
		}
	}
	a, err := c.azure(ctx, "PATCH", r, "/"+mine, map[string]any{"attributes": map[string]bool{"enabled": false}}, nil)
	if err != nil || a.status >= 300 {
		return &Race{who + "Their value is the current one, but Core's can still be read there in version " + mine + ": turn it off."}
	}
	return &Race{who + "Their value is the current one, and Core's is turned off, but it could be read there for a moment."}
}

// ---- AWS Secrets Manager -------------------------------------------------

type awsSecret struct {
	SecretString string
	SecretBinary string
	VersionId    string
	CreatedDate  float64
}

func (s awsSecret) meta() Meta {
	m := Meta{id: s.VersionId}
	if s.CreatedDate != 0 {
		m.UpdatedAt = time.Unix(int64(s.CreatedDate), 0)
	}
	return m
}

func (c *Cloud) aws(ctx context.Context, action string, body map[string]any, out any) (answer, error) {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", c.Address()+"/", bytes.NewReader(raw))
	if err != nil {
		return answer{}, c.fail("the endpoint is not valid", false)
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "secretsmanager."+action)
	awssig.Sign(req, raw, c.AccessKey, c.Credential, c.Region, "secretsmanager", time.Now())
	return c.do(req, out)
}

func (c *Cloud) awsGet(ctx context.Context, r Ref) (awsSecret, error) {
	var s awsSecret
	a, err := c.aws(ctx, "GetSecretValue", map[string]any{"SecretId": r.Path}, &s)
	switch {
	case err != nil:
		return s, err
	case a.code == "ResourceNotFoundException":
		return s, c.none(r)
	case a.code == "InvalidRequestException":
		return s, c.fail("the secret "+r.Path+" is marked for deletion there", false)
	case a.status >= 300:
		return s, c.refused("read "+r.Path, a)
	case s.SecretBinary != "" && s.SecretString == "":
		return s, c.fail("the secret "+r.Path+" is binary, not text", false)
	}
	return s, nil
}

func (c *Cloud) awsSet(ctx context.Context, r Ref, value string, create bool) (Meta, error) {
	old, err := c.awsGet(ctx, r)
	if err != nil && !(create && missing(err)) {
		return Meta{}, err
	}
	gone := err != nil
	if r.Key != "" {
		fields := map[string]json.RawMessage{}
		if !gone {
			if fields, err = c.fields(old.SecretString, r); err != nil {
				return Meta{}, err
			}
		}
		_, exists := fields[r.Key]
		if exists && create {
			return Meta{}, ErrTaken
		}
		if !exists && !create {
			return Meta{}, c.fail("the secret "+r.Path+" has no field "+r.Key, false)
		}
		fields[r.Key], _ = json.Marshal(value)
		text, _ := json.Marshal(fields)
		value = string(text)
	} else if !gone && create {
		return Meta{}, ErrTaken
	}
	if !gone {
		meta, err := c.awsPut(ctx, r, value, old.VersionId)
		if errors.Is(err, errStale) {
			err = &Race{"The secret " + r.Path + " in " + c.Name + " changed in the meantime, so the value did not become the current one there. It could be read in a version of its own for a moment. Try again."}
		}
		return meta, err
	}
	version := platform.ID()
	a, err := c.aws(ctx, "CreateSecret", map[string]any{"Name": r.Path, "SecretString": value, "ClientRequestToken": version}, nil)
	switch {
	case err != nil:
		return Meta{}, sent(err)
	case a.code == "ResourceExistsException":
		return Meta{}, ErrTaken
	case a.code == "InvalidRequestException":
		return Meta{}, c.fail("a deleted secret named "+r.Path+" can still be restored there. Restore it, or choose another name", false)
	case a.status >= 300:
		return Meta{}, sent(c.refused("create "+r.Path, a))
	}
	return Meta{UpdatedAt: time.Now(), id: version}, nil
}

// errStale marks a change that somebody else's came before.
var errStale = errors.New("")

// awsPut makes a new version, and makes it the current one only if the one
// that was read still is. What somebody else wrote is never lost.
func (c *Cloud) awsPut(ctx context.Context, r Ref, value, was string) (Meta, error) {
	version := platform.ID()
	stage := "WEMANAGEIT-" + version
	a, err := c.aws(ctx, "PutSecretValue", map[string]any{"SecretId": r.Path, "SecretString": value, "ClientRequestToken": version, "VersionStages": []string{stage}}, nil)
	if err == nil && a.status >= 300 {
		err = c.refused("write "+r.Path, a)
	}
	// Without its stage a version that did not become current is dropped by
	// the service.
	defer func() {
		_, _ = c.aws(context.WithoutCancel(ctx), "UpdateSecretVersionStage", map[string]any{"SecretId": r.Path, "VersionStage": stage, "RemoveFromVersionId": version}, nil)
	}()
	if err != nil {
		return Meta{}, sent(err)
	}
	a, err = c.aws(ctx, "UpdateSecretVersionStage", map[string]any{"SecretId": r.Path, "VersionStage": "AWSCURRENT", "MoveToVersionId": version, "RemoveFromVersionId": was}, nil)
	if err == nil && a.status >= 300 {
		if err = c.refused("change the current version of "+r.Path, a); strings.HasPrefix(a.code, "Invalid") {
			err = fmt.Errorf("%w%w", c.fail("the secret "+r.Path+" changed in the meantime. Try again", false), errStale)
		}
	}
	return Meta{UpdatedAt: time.Now(), id: version}, sent(err)
}

func (c *Cloud) awsDrop(ctx context.Context, r Ref) error {
	if r.Key != "" {
		old, err := c.awsGet(ctx, r)
		if missing(err) {
			return nil
		}
		if err != nil {
			return err
		}
		fields, err := c.fields(old.SecretString, r)
		if err != nil {
			return err
		}
		if _, ok := fields[r.Key]; !ok {
			return nil
		}
		if len(fields) > 1 {
			delete(fields, r.Key)
			text, _ := json.Marshal(fields)
			_, err = c.awsPut(ctx, r, string(text), old.VersionId)
			return err
		}
	}
	a, err := c.aws(ctx, "DeleteSecret", map[string]any{"SecretId": r.Path, "RecoveryWindowInDays": 30}, nil)
	if err == nil && a.status >= 300 && a.code != "ResourceNotFoundException" {
		err = c.refused("delete "+r.Path, a)
	}
	return err
}

// ---- which backend -------------------------------------------------------

type cloudConfig struct {
	VaultURL      string `json:"vaultUrl"`
	TenantID      string `json:"tenantId"`
	ClientID      string `json:"clientId"`
	AuthorityHost string `json:"authorityHost"`
	Region        string `json:"region"`
	AccessKeyID   string `json:"accessKeyId"`
	Endpoint      string `json:"endpoint"`
	AllowPrivate  bool   `json:"allowPrivate"`
}

const cloudColumns = `id::text,name,kind,config,secret,workspaces::text[],prefixes,version`

func scanCloud(row pgx.CollectableRow) (*Cloud, Info, error) {
	c, info := &Cloud{}, Info{}
	var config, prefixes []byte
	err := row.Scan(&c.ID, &c.Name, &c.Kind, &config, &c.Credential, &info.Workspaces, &prefixes, &c.Version)
	if err != nil {
		return nil, info, err
	}
	var x cloudConfig
	_ = json.Unmarshal(config, &x)
	_ = json.Unmarshal(prefixes, &info.Prefixes)
	c.VaultURL, c.Tenant, c.ClientID, c.Authority, c.Region, c.AccessKey, c.Endpoint = x.VaultURL, x.TenantID, x.ClientID, x.AuthorityHost, x.Region, x.AccessKeyID, x.Endpoint
	c.AllowPrivate = x.AllowPrivate
	info.ID, info.Name, info.Kind, info.Address = c.ID, c.Name, c.Kind, c.Address()
	if c.Kind == AWS {
		info.Account = c.Region + " " + c.AccessKey
	}
	return c, info, nil
}

// Clouds describes the Azure and AWS backends.
func Clouds(ctx context.Context, db *pgxpool.Pool) ([]Info, error) {
	rows, err := db.Query(ctx, `SELECT `+cloudColumns+` FROM secret_backends WHERE kind IN ('azure','aws') ORDER BY name`)
	if err != nil {
		return nil, errors.New("Could not load the secret backends")
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Info, error) {
		_, info, err := scanCloud(row)
		return info, err
	})
}

// cloudNamed is a backend by name, its credential still sealed.
func cloudNamed(ctx context.Context, db *pgxpool.Pool, name string) (*Cloud, Info, error) {
	rows, err := db.Query(ctx, `SELECT `+cloudColumns+` FROM secret_backends WHERE name=$1 AND kind IN ('azure','aws')`, name)
	if err != nil {
		return nil, Info{}, errors.New("Could not load the secret backends")
	}
	type both struct {
		c    *Cloud
		info Info
	}
	x, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (both, error) {
		c, info, err := scanCloud(row)
		return both{c, info}, err
	})
	if err != nil {
		return nil, Info{}, fmt.Errorf("There is no Azure or AWS secret backend named %s", name)
	}
	return x.c, x.info, nil
}

// openCloud opens the backend a reference names, which has to be of its
// kind.
func openCloud(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, name string) (*Cloud, Info, error) {
	c, info, err := cloudNamed(ctx, db, name)
	if err != nil {
		return nil, info, err
	}
	if c.Credential, err = vault.Open(c.Credential); err != nil {
		return nil, info, fmt.Errorf("Could not decrypt the credentials of backend %s", name)
	}
	if c.HTTP = HTTPClient; c.HTTP == nil {
		c.HTTP = CloudHTTP(c.AllowPrivate)
	}
	return c, info, nil
}

func checkKind(r Ref, info Info) error {
	if r.Kind != info.Kind {
		return fmt.Errorf("The secret backend %s is of another kind than %s names", info.Name, r.String())
	}
	return nil
}

// OpenStore opens the backend with this name, or the default OpenBao or
// Vault one when it is empty.
func OpenStore(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, name string) (Store, Info, error) {
	if name == "" {
		c, info, err := Open(ctx, db, vault)
		if err != nil {
			return nil, info, err
		}
		return c, info, nil
	}
	c, info, err := openCloud(ctx, db, vault, name)
	if err != nil {
		return nil, info, err
	}
	return c, info, nil
}

// resolveCloud reads references to one backend, each secret once.
func resolveCloud(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, refs map[string]Ref, out map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(byBackend(refs))) {
		c, info, err := openCloud(ctx, db, vault, name)
		if err != nil {
			return err
		}
		texts := map[string]string{}
		for s, r := range refs {
			if r.Mount != name {
				continue
			}
			if err = checkKind(r, info); err != nil {
				return err
			}
			text, ok := texts[r.Path]
			if !ok {
				if text, err = retry(ctx, "", func() (string, error) { t, _, err := c.text(ctx, r); return t, err }); err != nil {
					return err
				}
				texts[r.Path] = text
			}
			if out[s], err = c.field(text, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func byBackend(refs map[string]Ref) map[string]bool {
	out := map[string]bool{}
	for _, r := range refs {
		out[r.Mount] = true
	}
	return out
}
