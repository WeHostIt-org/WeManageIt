// Package googleauth signs in to Google APIs with a service account key
// (the OAuth 2.0 JWT bearer grant), for the Google Cloud Monitoring and
// Google Sheets sources. The token request goes through the source's
// guarded client; the private key never leaves the process.
package googleauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// DefaultTokenURI is Google's OAuth token endpoint.
const DefaultTokenURI = "https://oauth2.googleapis.com/token"

// Settings are the service account settings both Google sources share.
func Settings() []sources.SettingField {
	return []sources.SettingField{
		{Name: "clientEmail", Label: "Service account email", Type: "string", Help: "The client_email of the service account key. Paste the whole key file as the Service Account Key credential instead, if you like."},
		{Name: "tokenUri", Label: "Token URI", Type: "string", Help: "Default " + DefaultTokenURI + "."},
	}
}

// Key is a service account's email, private key and token endpoint.
type Key struct {
	Email    string
	Private  *rsa.PrivateKey
	TokenURI string
	Project  string
}

// ParseKey reads the service account from cfg: the serviceAccountKey
// credential (a whole key file), or the clientEmail setting with the
// privateKey credential.
func ParseKey(cfg sources.Config) (Key, error) {
	var k Key
	email := strings.TrimSpace(cfg.Setting("clientEmail"))
	pemText := cfg.Secrets["privateKey"]
	tokenURI := strings.TrimSpace(cfg.Setting("tokenUri"))
	if file := strings.TrimSpace(cfg.Secrets["serviceAccountKey"]); file != "" {
		var f struct {
			Type        string `json:"type"`
			ClientEmail string `json:"client_email"`
			PrivateKey  string `json:"private_key"`
			TokenURI    string `json:"token_uri"`
			ProjectID   string `json:"project_id"`
		}
		if err := json.Unmarshal([]byte(file), &f); err != nil {
			return k, errors.New("the service account key is not a JSON key file")
		}
		if f.Type != "" && f.Type != "service_account" {
			return k, fmt.Errorf("the key file is a %q key; a service account key is needed", f.Type)
		}
		email, pemText, k.Project = f.ClientEmail, f.PrivateKey, f.ProjectID
		if tokenURI == "" {
			tokenURI = f.TokenURI
		}
	}
	if email == "" || strings.TrimSpace(pemText) == "" {
		return k, errors.New("a service account key is needed: its email and private key, or the whole key file")
	}
	if tokenURI == "" {
		tokenURI = DefaultTokenURI
	}
	if err := guard.ValidURL(tokenURI); err != nil || !strings.HasPrefix(tokenURI, "https://") {
		return k, errors.New("the token URI must be an https address")
	}
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return k, errors.New("the private key is not in PEM form")
	}
	var priv any
	var err error
	if priv, err = x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
		if priv, err = x509.ParsePKCS1PrivateKey(block.Bytes); err != nil {
			return k, errors.New("the private key could not be read")
		}
	}
	rk, ok := priv.(*rsa.PrivateKey)
	if !ok {
		return k, errors.New("the private key is not an RSA key")
	}
	k.Email, k.Private, k.TokenURI = email, rk, tokenURI
	return k, nil
}

// Assertion builds the signed JWT for scope.
func (k Key) Assertion(scope string, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iss": k.Email, "scope": scope, "aud": k.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	unsigned := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

// Tokens fetches and caches access tokens for one source.
type Tokens struct {
	Cfg  sources.Config
	Deps sources.Deps
	// Now is time.Now unless a test sets it.
	Now func() time.Time

	mu      sync.Mutex
	token   map[string]string
	expires map[string]time.Time
}

// Token returns an access token for scope, cached until five minutes
// before it expires.
func (t *Tokens) Token(ctx context.Context, scope string) (string, error) {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if tok, ok := t.token[scope]; ok && now().Before(t.expires[scope].Add(-5*time.Minute)) {
		return tok, nil
	}
	k, err := ParseKey(t.Cfg)
	if err != nil {
		return "", err
	}
	jwt, err := k.Assertion(scope, now())
	if err != nil {
		return "", errors.New("the token request could not be signed")
	}
	cfg := t.Cfg
	cfg.URL = k.TokenURI
	c := sourceutil.NewClient(cfg, t.Deps)
	c.Auth = func(*http.Request) {}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, k.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("the token URI is not valid")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	b, err := c.Do(ctx, req)
	if err != nil {
		return "", fmt.Errorf("signing in to Google failed: %w", err)
	}
	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if json.Unmarshal(b, &res) != nil || res.AccessToken == "" {
		return "", errors.New("signing in to Google failed: no access token in the answer")
	}
	if res.ExpiresIn <= 0 {
		res.ExpiresIn = 3600
	}
	if t.token == nil {
		t.token, t.expires = map[string]string{}, map[string]time.Time{}
	}
	t.token[scope], t.expires[scope] = res.AccessToken, now().Add(time.Duration(res.ExpiresIn)*time.Second)
	return res.AccessToken, nil
}
