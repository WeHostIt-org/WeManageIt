package git

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"wemanageit/internal/tracing"
)

// Account kinds: a saved token (the default), a GitHub App installation
// whose short-lived tokens are minted per use, or a GitLab project whose
// project access token WeManageIt creates and rotates.
const (
	KindToken     = ""
	KindGitHubApp = "github-app"
	KindGitLab    = "gitlab-project"
)

// tokenCache keeps minted installation tokens until shortly before they
// expire.
var tokenCache = struct {
	sync.Mutex
	m map[string]Credential
}{m: map[string]Credential{}}

// sameHostRedirect follows redirects only on the first request's scheme and
// host: the account's token (GitLab's PRIVATE-TOKEN header is not one Go
// drops by itself) never goes to another server.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// apiClient calls a provider's API, trusting the account's CA.
func apiClient(c Credential) *http.Client {
	tr := tracing.CloneDefault()
	if c.CA != "" {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(c.CA))
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: tracing.Wrap(tr), Timeout: 30 * time.Second, CheckRedirect: sameHostRedirect}
}

// LimitedError is a provider that asked to be left alone until a time.
type LimitedError struct {
	Host  string
	Until time.Time
}

func (e *LimitedError) Error() string {
	return e.Host + " takes no more requests from this account until " + e.Until.UTC().Format("15:04 MST")
}

// StatusError is a provider's answer that was not a success.
type StatusError struct {
	Host   string
	Status int
}

func (e *StatusError) Error() string { return fmt.Sprintf("%s answered %d", e.Host, e.Status) }

// maxHold bounds how long a provider's answer holds back an account.
const maxHold = time.Hour

// holds are the accounts that used up their requests, by host and a hash of
// their credentials. Every call waits for that, not only the one refused.
var holds = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func holdKey(host string, header map[string]string) string {
	h := sha256.New()
	for _, k := range []string{"PRIVATE-TOKEN", "Authorization"} {
		io.WriteString(h, header[k]+"\x00")
	}
	return host + " " + string(h.Sum(nil))
}

// held is until when an account is held back, or the zero time.
func held(key string, now time.Time) time.Time {
	holds.Lock()
	defer holds.Unlock()
	until := holds.m[key]
	if !until.After(now) {
		delete(holds.m, key)
		return time.Time{}
	}
	return until
}

// limitedUntil reads a provider's rate limit headers: Retry-After, and the
// reset of GitLab (RateLimit-*) and GitHub (X-RateLimit-*) once none
// remain. The zero time means the account may go on.
func limitedUntil(status int, h http.Header, now time.Time) time.Time {
	number := func(names ...string) (int64, bool) {
		for _, n := range names {
			if v, err := strconv.ParseInt(strings.TrimSpace(h.Get(n)), 10, 64); err == nil && v >= 0 {
				return v, true
			}
		}
		return 0, false
	}
	remaining, counted := number("RateLimit-Remaining", "X-RateLimit-Remaining")
	refused := status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable && h.Get("Retry-After") != "" ||
		status == http.StatusForbidden && (h.Get("Retry-After") != "" || counted && remaining == 0)
	if !refused && !(counted && remaining == 0) {
		return time.Time{}
	}
	until := now.Add(time.Minute)
	if s, ok := number("Retry-After"); ok {
		until = now.Add(time.Duration(min(s, int64(maxHold/time.Second))) * time.Second)
	} else if at, err := http.ParseTime(h.Get("Retry-After")); err == nil {
		until = at
	} else if s, ok := number("RateLimit-Reset", "X-RateLimit-Reset"); ok {
		if s < 1e9 { // Seconds from now, not a time.
			until = now.Add(time.Duration(min(s, int64(maxHold/time.Second))) * time.Second)
		} else {
			until = time.Unix(s, 0)
		}
	}
	if most := now.Add(maxHold); until.After(most) {
		until = most
	}
	return until
}

func apiCall(ctx context.Context, c Credential, method, address string, header map[string]string, body, out any) error {
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	key := holdKey(req.URL.Host, header)
	if until := held(key, time.Now()); !until.IsZero() {
		return &LimitedError{req.URL.Host, until}
	}
	res, err := apiClient(c).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if until := limitedUntil(res.StatusCode, res.Header, time.Now()); until.After(time.Now()) {
		holds.Lock()
		holds.m[key] = until
		holds.Unlock()
		if res.StatusCode >= 300 {
			return &LimitedError{req.URL.Host, until}
		}
	}
	if res.StatusCode >= 300 {
		return &StatusError{req.URL.Host, res.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// appJWT signs a GitHub App's JSON Web Token (RS256, valid nine minutes).
func appJWT(appID, key string, now time.Time) (string, error) {
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return "", errors.New("The GitHub App private key is not PEM")
	}
	var signer *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		signer = k
	} else if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		signer, _ = k.(*rsa.PrivateKey)
	}
	if signer == nil {
		return "", errors.New("The GitHub App private key is not an RSA key")
	}
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": appID})
	unsigned := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

// githubAPI is the REST API of the account's GitHub: api.github.com for
// github.com, /api/v3 for GitHub Enterprise Server, or as configured.
func githubAPI(c Credential, address string) string {
	if c.API != "" {
		return strings.TrimRight(c.API, "/")
	}
	u, err := url.Parse(address)
	if err == nil && u.Host != "github.com" {
		return "https://" + u.Host + "/api/v3"
	}
	return "https://api.github.com"
}

// resolve turns an account's saved credential into one Git can use.
func (m *Module) resolve(ctx context.Context, accountID, address string, c Credential) (Credential, error) {
	switch c.Kind {
	case KindGitHubApp:
		tokenCache.Lock()
		cached, ok := tokenCache.m[accountID]
		tokenCache.Unlock()
		if ok && cached.ExpiresAt > time.Now().Add(5*time.Minute).Format(time.RFC3339) {
			return cached, nil
		}
		jwt, err := appJWT(c.AppID, c.PrivateKey, time.Now())
		if err != nil {
			return c, err
		}
		var out struct {
			Token     string `json:"token"`
			ExpiresAt string `json:"expires_at"`
		}
		err = apiCall(ctx, c, "POST", githubAPI(c, address)+"/app/installations/"+url.PathEscape(c.InstallationID)+"/access_tokens",
			map[string]string{"Authorization": "Bearer " + jwt, "Accept": "application/vnd.github+json"}, map[string]any{}, &out)
		if err != nil || out.Token == "" {
			return c, fmt.Errorf("Could not get a GitHub App installation token: %v", err)
		}
		cred := Credential{Kind: c.Kind, Username: "x-access-token", Token: out.Token, CA: c.CA, ExpiresAt: out.ExpiresAt}
		tokenCache.Lock()
		tokenCache.m[accountID] = cred
		tokenCache.Unlock()
		return cred, nil
	case KindGitLab:
		if c.Token != "" && c.ExpiresAt > time.Now().AddDate(0, 0, 7).Format("2006-01-02") {
			return Credential{Kind: c.Kind, Username: "oauth2", Token: c.Token, CA: c.CA}, nil
		}
		return m.rotateGitLab(ctx, accountID, address, c)
	}
	return c, nil
}

// rotateGitLab creates the project access token, or rotates it, for 30
// days, and saves it.
func (m *Module) rotateGitLab(ctx context.Context, accountID, address string, c Credential) (Credential, error) {
	api := strings.TrimRight(c.API, "/")
	if api == "" {
		u, _ := url.Parse(address)
		api = "https://" + u.Host + "/api/v4"
	}
	project := api + "/projects/" + url.PathEscape(c.ProjectID) + "/access_tokens"
	expires := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	auth := map[string]string{"PRIVATE-TOKEN": c.AdminToken}
	var out struct {
		ID        json.Number `json:"id"`
		Token     string      `json:"token"`
		ExpiresAt string      `json:"expires_at"`
	}
	var err error
	if c.TokenID != "" {
		err = apiCall(ctx, c, "POST", project+"/"+url.PathEscape(c.TokenID)+"/rotate", auth, map[string]any{"expires_at": expires}, &out)
	}
	if c.TokenID == "" || err != nil {
		err = apiCall(ctx, c, "POST", project, auth, map[string]any{"name": "WeManageIt", "scopes": []string{"read_repository", "write_repository"},
			"access_level": 40, "expires_at": expires}, &out)
	}
	if err != nil || out.Token == "" {
		return c, fmt.Errorf("Could not create the GitLab project access token: %v", err)
	}
	c.Token, c.TokenID, c.ExpiresAt = out.Token, out.ID.String(), out.ExpiresAt
	raw, _ := json.Marshal(c)
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE git_accounts SET secret=$2 WHERE id::text=$1`, accountID, m.Vault.Seal(string(raw))); err != nil {
		return c, errors.New("Could not save the rotated GitLab token")
	}
	return Credential{Kind: c.Kind, Username: "oauth2", Token: c.Token, CA: c.CA}, nil
}
