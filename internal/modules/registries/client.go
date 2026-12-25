package registries

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/probe"
	"wemanageit/internal/tracing"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Browsing and connection tests use the Docker Registry HTTP API v2 with its
// token handshake. Docker Hub and Amazon ECR list repositories through their
// own APIs because they do not offer the registry catalog.

const maxPages = 10

// Limits on one list a registry answers with, over all its pages: what is
// read, how many names are kept and their size, which is below what the
// cache takes (perfcache.MaxAnswer).
const (
	maxListRead  = 8 << 20
	maxNames     = 20000
	maxNameBytes = 768 << 10
)

// names collects a registry's names within the limits; the rest is left out.
type names struct {
	list []string
	size int
}

func (n *names) add(more []string, longest int) {
	for _, s := range more {
		if s == "" || len(s) > longest {
			continue
		}
		if len(n.list) >= maxNames || n.size+len(s)+4 > maxNameBytes {
			return
		}
		n.list, n.size = append(n.list, s), n.size+len(s)+4
	}
}

// client talks to a registry. A registry configured under Registries is
// reached as configured (an administrator may name a private address, but
// never a cloud's metadata address); any other host, which an image name
// reported by an agent can choose, is reached only through the probe guard: never a loopback, private,
// link-local or metadata address (Security 18). Redirects never leave the
// first request's scheme and host.
func (m *Module) client(ca string, guarded bool) *http.Client {
	transport := m.Transport
	if transport == nil {
		t := tracing.CloneDefault()
		t.DialContext = probe.GuardedDialer(!guarded, 15*time.Second).DialContext
		if guarded {
			t.Proxy = nil
		}
		if ca != "" {
			pool, _ := x509.SystemCertPool()
			if pool == nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM([]byte(ca))
			t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		}
		transport = tracing.Wrap(t)
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: sameHostRedirect}
}

// sameHostRedirect follows redirects only on the first request's scheme and
// host.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// configured reports whether a credential is a registry saved under
// Registries, not an anonymous stand-in for an image's host.
func (c *credential) configured() bool { return c.ID != "" }

type session struct {
	http  *http.Client
	base  string
	c     *credential
	token string
	// signsInAt reports whether a host may receive the credentials besides
	// the registry's own.
	signsInAt func(ctx context.Context, host string) (bool, error)
}

func (m *Module) session(c *credential) *session {
	base := "https://" + c.Address
	if c.Address == dockerHub {
		base = "https://registry-1.docker.io"
	}
	return &session{http: m.client(c.ca, !c.configured()), base: base, c: c, signsInAt: func(ctx context.Context, host string) (bool, error) {
		return m.tokenHost(ctx, c.Address, host)
	}}
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// get requests a registry API path, answering a Bearer or Basic challenge
// with the stored credentials.
func (s *session) get(ctx context.Context, path, scope string) (*http.Response, error) {
	return s.request(ctx, "GET", path, scope, "application/json")
}

func (s *session) request(ctx context.Context, method, path, scope, accept string) (*http.Response, error) {
	do := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, s.base+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", accept)
		if s.token == "basic" {
			req.SetBasicAuth(s.c.Username, s.c.password)
		} else if s.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.token)
		}
		res, err := s.http.Do(req)
		if err != nil {
			// For a host no one configured, the error says nothing about
			// what answered (no port or address oracle).
			if !s.c.configured() {
				return nil, fmt.Errorf("Cannot reach %s", s.c.Address)
			}
			return nil, fmt.Errorf("Cannot reach %s: %w", s.c.Address, err)
		}
		return res, nil
	}
	res, err := do()
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		return res, err
	}
	challenge := res.Header.Get("WWW-Authenticate")
	res.Body.Close()
	scheme, rest, _ := strings.Cut(challenge, " ")
	switch strings.ToLower(scheme) {
	case "basic":
		if s.c.Username == "" {
			return nil, fmt.Errorf("%s requires credentials; add it under Registries", s.c.Address)
		}
		s.token = "basic"
	case "bearer":
		params := map[string]string{}
		for _, p := range challengeParam.FindAllStringSubmatch(rest, -1) {
			params[strings.ToLower(p[1])] = p[2]
		}
		if params["scope"] == "" && scope != "" {
			params["scope"] = scope
		}
		if err := s.authenticate(ctx, params); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%s asked for an unsupported sign-in method", s.c.Address)
	}
	return do()
}

func (s *session) authenticate(ctx context.Context, params map[string]string) error {
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.User != nil || !hostPattern.MatchString(strings.ToLower(realm.Host)) {
		return fmt.Errorf("%s returned an invalid token service", s.c.Address)
	}
	// The registry names where to sign in, so a registry that was taken over
	// could have the credentials sent anywhere. They go to its own host, or
	// to one an administrator allowed for it.
	if host := strings.TrimSuffix(strings.ToLower(realm.Host), ":443"); s.c.Username != "" && "https://"+host != strings.TrimSuffix(s.base, ":443") {
		ok, err := s.signsInAt(ctx, host)
		if err != nil {
			return errors.New("The sign-in hosts allowed under Registries could not be read")
		}
		if !ok {
			return fmt.Errorf("%s signs in at %s, which is not allowed to receive its credentials. Allow it under Registries, Sign-In Hosts, if that is right", s.c.Address, host)
		}
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if params[k] != "" {
			q.Set(k, params[k])
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", realm.String(), nil)
	if err != nil {
		return err
	}
	// Without stored credentials, ask for an anonymous token (public images).
	if s.c.Username != "" {
		req.SetBasicAuth(s.c.Username, s.c.password)
	}
	res, err := s.http.Do(req)
	if err != nil {
		if !s.c.configured() {
			return fmt.Errorf("Cannot reach the %s token service", s.c.Address)
		}
		return fmt.Errorf("Cannot reach the %s token service: %w", s.c.Address, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%s rejected the user name or token", s.c.Address)
	}
	var token struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&token) != nil {
		return fmt.Errorf("%s token service failed (HTTP %d)", s.c.Address, res.StatusCode)
	}
	if s.token = token.Token; s.token == "" {
		s.token = token.AccessToken
	}
	if s.token == "" {
		return fmt.Errorf("%s token service returned no token", s.c.Address)
	}
	return nil
}

func statusError(c *credential, res *http.Response) error {
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s rejected the user name or token", c.Address)
	case http.StatusNotFound:
		return fmt.Errorf("%s has no such repository or tag, or the account cannot see it", c.Address)
	}
	return fmt.Errorf("%s returned HTTP %d", c.Address, res.StatusCode)
}

var nextLink = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

// pages follows Link pagination, collecting one JSON list field per page.
func (s *session) pages(ctx context.Context, path, scope string, collect func([]byte) error) error {
	left := int64(maxListRead)
	for page := 0; page < maxPages && path != ""; page++ {
		res, err := s.get(ctx, path, scope)
		if err != nil {
			return err
		}
		data, _ := io.ReadAll(io.LimitReader(res.Body, left+1))
		res.Body.Close()
		if left -= int64(len(data)); left < 0 {
			return fmt.Errorf("%s lists more than WeManageIt reads", s.c.Address)
		}
		if res.StatusCode != 200 {
			return statusError(s.c, res)
		}
		if err = collect(data); err != nil {
			return fmt.Errorf("%s returned an unexpected response", s.c.Address)
		}
		path = ""
		if match := nextLink.FindStringSubmatch(res.Header.Get("Link")); match != nil {
			if u, err := url.Parse(match[1]); err == nil && u.Host == "" && strings.HasPrefix(u.Path, "/v2/") {
				path = u.RequestURI()
			}
		}
	}
	return nil
}

func (m *Module) load(w http.ResponseWriter, r *http.Request) *credential {
	if !platform.RequireRole(w, r, "admin") {
		return nil
	}
	c, err := m.open(r.Context(), `id::text=$1`, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Registry not found")
		return nil
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return nil
	}
	return c
}

// test signs in to the registry API with the stored credentials.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	c := m.load(w, r)
	if c == nil {
		return
	}
	s := m.session(c)
	res, err := s.get(r.Context(), "/v2/", "")
	if err == nil {
		res.Body.Close()
		if res.StatusCode != 200 {
			err = statusError(c, res)
		}
	}
	if err != nil {
		platform.Audit(m.DB, r, "registry.test", c.ID, "failure")
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "registry.test", c.ID, "success")
	platform.JSON(w, 200, map[string]string{"message": "Signed in to " + c.Address + " as " + c.Username})
}

type Repositories struct {
	Repositories []string `json:"repositories"`
	Browsable    bool     `json:"browsable"`
	Message      string   `json:"message,omitempty"`
}

func (m *Module) repositories(w http.ResponseWriter, r *http.Request) {
	c := m.load(w, r)
	if c == nil {
		return
	}
	out := Repositories{Repositories: []string{}, Browsable: true}
	var err error
	switch c.Provider {
	case "dockerhub":
		out.Repositories, err = m.hubRepositories(r.Context(), c)
	case "ecr":
		match := ecrAddress.FindStringSubmatch(c.Address)
		out.Repositories, err = m.ecrRepositories(r.Context(), match[2], c.accessKey, c.secretKey)
	default:
		err = m.remember(r.Context(), perfcache.Registry, c, []string{"catalog"}, &out.Repositories, func(ctx context.Context) (any, error) {
			var list names
			err := m.session(c).pages(ctx, "/v2/_catalog?n=1000", "registry:catalog:*", func(b []byte) error {
				var page struct {
					Repositories []string `json:"repositories"`
				}
				err := json.Unmarshal(b, &page)
				list.add(page.Repositories, 255)
				return err
			})
			return append([]string{}, list.list...), err
		})
		// Many hosted registries (GHCR, GitLab.com, Quay) do not list repositories.
		if err != nil && c.Provider != "custom" {
			out = Repositories{Repositories: []string{}, Message: c.Address + " does not list repositories for this account. Enter a repository name to see its tags."}
			err = nil
		}
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if out.Repositories == nil {
		out.Repositories = []string{}
	}
	platform.JSON(w, 200, out)
}

// hubRepositories lists the signed-in account's repositories on Docker Hub.
func (m *Module) hubRepositories(ctx context.Context, c *credential) ([]string, error) {
	client := m.client("", false)
	body, _ := json.Marshal(map[string]string{"username": c.Username, "password": c.password})
	req, _ := http.NewRequestWithContext(ctx, "POST", m.HubURL+"/v2/users/login", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot reach Docker Hub: %w", err)
	}
	var login struct{ Token string }
	json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&login)
	res.Body.Close()
	if res.StatusCode != 200 || login.Token == "" {
		return nil, errors.New("Docker Hub rejected the user name or token")
	}
	names := []string{}
	next := m.HubURL + "/v2/repositories/" + url.PathEscape(c.Username) + "/?page_size=100"
	for page := 0; page < maxPages && next != ""; page++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", next, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		res, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("Cannot reach Docker Hub: %w", err)
		}
		var out struct {
			Next    string `json:"next"`
			Results []struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"results"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&out)
		res.Body.Close()
		if res.StatusCode != 200 || err != nil {
			return nil, fmt.Errorf("Docker Hub returned HTTP %d", res.StatusCode)
		}
		for _, r := range out.Results {
			names = append(names, r.Namespace+"/"+r.Name)
		}
		next = ""
		if strings.HasPrefix(out.Next, m.HubURL+"/") {
			next = out.Next
		}
	}
	return names, nil
}

var repositoryName = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)

type Tags struct {
	Repository string   `json:"repository"`
	Image      string   `json:"image"`
	Tags       []string `json:"tags"`
}

func (m *Module) tags(w http.ResponseWriter, r *http.Request) {
	c := m.load(w, r)
	if c == nil {
		return
	}
	repo := strings.Trim(strings.ToLower(r.URL.Query().Get("repository")), "/")
	if len(repo) > 255 || !repositoryName.MatchString(repo) {
		platform.Error(w, 400, "Enter a repository name such as team/app")
		return
	}
	image := c.Address + "/" + repo
	if c.Address == dockerHub {
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
		image = strings.TrimPrefix(repo, "library/")
	}
	out := Tags{Repository: repo, Image: image, Tags: []string{}}
	err := m.remember(r.Context(), perfcache.Registry, c, []string{"tags", repo}, &out.Tags, func(ctx context.Context) (any, error) {
		return m.listTags(ctx, c, repo)
	})
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// manifestTypes are the manifest formats Docker records digests for: image
// indexes and manifest lists first, then single-platform manifests.
const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

// splitReference returns an image's repository path and tag. Docker Hub
// official images live under library/.
func splitReference(image string) (host, repository, tag string, err error) {
	host, name := ImageHost(image), image
	if first, rest, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		name = rest
	}
	if strings.Contains(name, "@") {
		return "", "", "", errors.New("Images pinned by digest do not change")
	}
	tag = "latest"
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	if host == dockerHub && !strings.Contains(name, "/") {
		name = "library/" + name
	}
	if !repositoryName.MatchString(name) || tag == "" || len(tag) > 128 {
		return "", "", "", errors.New("Invalid image reference")
	}
	return host, name, tag, nil
}

// credentialFor picks the registry credential an environment uses for a
// registry host, or anonymous access when none applies.
func (m *Module) credentialFor(ctx context.Context, environmentID, host string) (*credential, error) {
	groups, err := m.groupsOf(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	c, err := m.open(ctx, `(address=$2 OR address=$2||':443') AND `+scoped(3)+` ORDER BY `+specific+`, name LIMIT 1`, environmentID, host, groups)
	if errors.Is(err, pgx.ErrNoRows) {
		return &credential{Registry: Registry{Address: host, Name: host}}, nil
	}
	return c, err
}

// RemoteTags lists the tags of an image's repository (its tag or digest is
// ignored), with the credentials RemoteDigest would use: at most 10 pages of
// 1000.
func (m *Module) RemoteTags(ctx context.Context, environmentID, image string) ([]string, error) {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	host, repo, _, err := splitReference(image)
	if err != nil {
		return nil, err
	}
	c, err := m.credentialFor(ctx, orAny(environmentID), host)
	if err != nil {
		return nil, err
	}
	out := []string{}
	err = m.remember(ctx, perfcache.Versions, c, []string{"tags", repo}, &out, func(ctx context.Context) (any, error) {
		return m.listTags(ctx, c, repo)
	})
	return out, err
}

// listTags lists a repository's tags: at most 10 pages of 1000, within the
// limits of names.
func (m *Module) listTags(ctx context.Context, c *credential, repo string) ([]string, error) {
	var out names
	err := m.session(c).pages(ctx, "/v2/"+repo+"/tags/list?n=1000", "repository:"+repo+":pull", func(b []byte) error {
		var page struct {
			Tags []string `json:"tags"`
		}
		err := json.Unmarshal(b, &page)
		out.add(page.Tags, 128)
		return err
	})
	return append([]string{}, out.list...), err
}

// remember answers a read of a registry from the cache for pages, or with
// fn, whose answer is kept (docs/PERFORMANCE.md). The scope is the
// credential (or anonymous access to its host); no secret is part of it.
//
// The parts start with the credential's version (its saved version, when
// it was saved and a hash of the secret in use), so answers read with an
// earlier secret, address or certificate are not served.
func (m *Module) remember(ctx context.Context, kind perfcache.Kind, c *credential, parts []string, out any, fn func(context.Context) (any, error)) error {
	raw, err := m.Perf.Remember(ctx, kind, cacheScope(c), append([]string{c.cacheVersion()}, parts...), func(ctx context.Context) ([]byte, error) {
		v, err := fn(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// RemoteDigest returns the digest the registry currently serves for an image
// tag, using a matching registry's credentials or anonymous access. A HEAD
// request does not count as a pull for Docker Hub rate limits.
func (m *Module) RemoteDigest(ctx context.Context, environmentID, image string) (string, error) {
	host, repo, tag, err := splitReference(image)
	if err != nil {
		return "", err
	}
	c, err := m.credentialFor(ctx, orAny(environmentID), host)
	if err != nil {
		return "", err
	}
	var digest string
	err = m.remember(ctx, perfcache.Versions, c, []string{"digest", repo, tag}, &digest, func(ctx context.Context) (any, error) {
		return m.remoteDigest(ctx, c, host, repo, tag)
	})
	return digest, err
}

// remoteDigest asks the registry for the digest it serves for a tag.
func (m *Module) remoteDigest(ctx context.Context, c *credential, host, repo, tag string) (string, error) {
	s := m.session(c)
	res, err := s.request(ctx, "HEAD", "/v2/"+repo+"/manifests/"+url.PathEscape(tag), "repository:"+repo+":pull", manifestTypes)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		if res.StatusCode == http.StatusUnauthorized && c.Username == "" {
			return "", fmt.Errorf("%s requires credentials; add it under Registries", host)
		}
		return "", statusError(c, res)
	}
	digest := res.Header.Get("Docker-Content-Digest")
	if !strings.HasPrefix(digest, "sha256:") {
		return "", fmt.Errorf("%s did not report a digest", host)
	}
	return digest, nil
}

// Configured reports whether a registry saved under Registries covers an
// image's host in an environment (every environment when empty).
func (m *Module) Configured(ctx context.Context, environmentID, image string) (bool, error) {
	c, err := m.credentialFor(ctx, orAny(environmentID), ImageHost(image))
	if err != nil {
		return false, err
	}
	return c.configured(), nil
}

// orAny is the environment registries are chosen for: none in particular
// takes only those saved for every environment.
func orAny(environmentID string) string {
	if environmentID == "" {
		return "00000000-0000-0000-0000-000000000000"
	}
	return environmentID
}

// Annotations reads an image index's or manifest's own annotations (its
// source address, for one), at most 1 MB of manifest. They are whatever the
// image's publisher wrote.
func (m *Module) Annotations(ctx context.Context, environmentID, image string) (map[string]string, error) {
	host, repo, tag, err := splitReference(image)
	if err != nil {
		return nil, err
	}
	c, err := m.credentialFor(ctx, orAny(environmentID), host)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	err = m.remember(ctx, perfcache.Versions, c, []string{"annotations", repo, tag}, &out, func(ctx context.Context) (any, error) {
		res, err := m.session(c).request(ctx, "GET", "/v2/"+repo+"/manifests/"+url.PathEscape(tag), "repository:"+repo+":pull", manifestTypes)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return nil, statusError(c, res)
		}
		type annotated struct {
			Annotations map[string]string `json:"annotations"`
		}
		var body struct {
			annotated
			Manifests []annotated `json:"manifests"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body) != nil {
			return nil, fmt.Errorf("%s returned an unexpected response", c.Address)
		}
		found := map[string]string{}
		for _, a := range append([]annotated{body.annotated}, body.Manifests...) {
			for k, v := range a.Annotations {
				if _, ok := found[k]; !ok && strings.HasPrefix(k, "org.opencontainers.image.") && len(v) <= 500 {
					found[k] = v
				}
			}
		}
		return found, nil
	})
	return out, err
}

// cacheScope is the performance layer's scope of a credential's answers:
// the saved registry, or anonymous access to a host.
func cacheScope(c *credential) string {
	if c.ID != "" {
		return "registry:" + c.ID
	}
	return "registry:@" + c.Address
}

// cacheVersion names what answers were read with, without holding it.
func (c *credential) cacheVersion() string {
	h := sha256.Sum256([]byte(strings.Join([]string{strconv.Itoa(c.Version), c.UpdatedAt.UTC().Format(time.RFC3339Nano), c.Address, c.Username, c.password, c.accessKey, c.secretKey, c.ca}, "\x00")))
	return hex.EncodeToString(h[:8])
}
