package chatops

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Microsoft Teams and Google Chat prove a request with a token that the
// platform signed for this one app, and take calls with a short-lived token
// of the app's own. Both the platform's public keys and the app's tokens are
// kept in memory until they are old.

const (
	// platformKeyLife is how long the platforms' public keys are kept.
	platformKeyLife = 12 * time.Hour
	// platformKeyAgain is how soon they are read again for a key nobody
	// knows, which anyone can name.
	platformKeyAgain = 5 * time.Minute
	// tokenSkew is how far the clocks may be apart.
	tokenSkew = 5 * time.Minute
)

// platformKey is a public key of a platform; For are the channels it may
// vouch for, where the platform says so.
type platformKey struct {
	key *rsa.PublicKey
	For []string
}

type vouching struct {
	mu   sync.Mutex
	keys map[string]keptKeys
	// tokens are the access tokens of connections.
	tokens map[string]keptToken
}

type keptKeys struct {
	at   time.Time
	list map[string]platformKey
}

type keptToken struct {
	value string
	until time.Time
}

// platformKeys are a provider's keys by ID. want is one that has to be there.
func (m *Module) platformKeys(ctx context.Context, c Connection, want string, read func(ctx context.Context) (map[string]platformKey, error)) (platformKey, bool) {
	m.vouching.mu.Lock()
	kept, ok := m.vouching.keys[c.Provider]
	m.vouching.mu.Unlock()
	k, known := kept.list[want]
	age := m.now().Sub(kept.at)
	if ok && age < platformKeyLife && (known || age < platformKeyAgain) {
		return k, known
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	list, err := read(ctx)
	m.vouching.mu.Lock()
	defer m.vouching.mu.Unlock()
	if m.vouching.keys == nil {
		m.vouching.keys = map[string]keptKeys{}
	}
	if err != nil || len(list) == 0 {
		// The old ones go on for a while, and the platform is not asked with
		// every request. Keys that are too old are not used.
		if age < 2*platformKeyLife {
			return k, known
		}
		return platformKey{}, false
	}
	m.vouching.keys[c.Provider] = keptKeys{m.now(), list}
	k, known = list[want]
	return k, known
}

// vouched checks the token of a request and answers its claims.
func (m *Module) vouched(c Connection, r *http.Request, issuer, audience string, claims any, read func(ctx context.Context) (map[string]platformKey, error)) (platformKey, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(raw) > 8192 || audience == "" {
		return platformKey{}, false
	}
	token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil || len(token.Headers) != 1 || token.Headers[0].KeyID == "" {
		return platformKey{}, false
	}
	k, ok := m.platformKeys(r.Context(), c, token.Headers[0].KeyID, read)
	if !ok {
		return platformKey{}, false
	}
	var std jwt.Claims
	if err := token.Claims(k.key, &std, claims); err != nil || std.Expiry == nil {
		return platformKey{}, false
	}
	if std.ValidateWithLeeway(jwt.Expected{Issuer: issuer, AnyAudience: jwt.Audience{audience}, Time: m.now()}, tokenSkew) != nil {
		return platformKey{}, false
	}
	return k, true
}

// jwks reads keys as JSON Web Keys.
func jwks(b []byte) (map[string]platformKey, error) {
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		return nil, err
	}
	out := map[string]platformKey{}
	for _, raw := range set.Keys {
		var k jose.JSONWebKey
		var more struct {
			Endorsements []string `json:"endorsements"`
		}
		if k.UnmarshalJSON(raw) != nil || json.Unmarshal(raw, &more) != nil {
			continue
		}
		if pub, ok := k.Key.(*rsa.PublicKey); ok && k.KeyID != "" {
			out[k.KeyID] = platformKey{pub, more.Endorsements}
		}
	}
	return out, nil
}

// certificates reads keys as certificates by ID.
func certificates(list map[string]string) map[string]platformKey {
	out := map[string]platformKey{}
	for id, text := range list {
		block, _ := pem.Decode([]byte(text))
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		if pub, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			out[id] = platformKey{pub, nil}
		}
	}
	return out
}

// accessToken is the connection's own token, asked for again shortly before
// it ends or when a secret changed.
func (m *Module) accessToken(ctx context.Context, c Connection, get func() (address string, form url.Values, err error)) (string, error) {
	h := sha256.New()
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k, v := range c.secrets {
			if !yield(k + "=" + v) {
				return
			}
		}
		for k, v := range c.Settings {
			if !yield(k + "=" + v) {
				return
			}
		}
	}) {
		h.Write([]byte(k + "\x00"))
	}
	key := c.ID + ":" + hex.EncodeToString(h.Sum(nil))
	m.vouching.mu.Lock()
	kept := m.vouching.tokens[key]
	m.vouching.mu.Unlock()
	if kept.value != "" && m.now().Before(kept.until) {
		return kept.value, nil
	}
	address, form, err := get()
	if err != nil {
		return "", err
	}
	var out struct {
		Token   string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	if err := m.send(ctx, c, "POST", address, nil, "application/x-www-form-urlencoded", []byte(form.Encode()), &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", refuse(502, "The platform gave the bot no access token")
	}
	m.vouching.mu.Lock()
	defer m.vouching.mu.Unlock()
	if m.vouching.tokens == nil {
		m.vouching.tokens = map[string]keptToken{}
	}
	for k, t := range m.vouching.tokens {
		if strings.HasPrefix(k, c.ID+":") || !m.now().Before(t.until) {
			delete(m.vouching.tokens, k)
		}
	}
	m.vouching.tokens[key] = keptToken{out.Token, m.now().Add(time.Duration(out.Expires)*time.Second - 5*time.Minute)}
	return out.Token, nil
}

// rsaKey reads a private key in PEM.
func rsaKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("no key")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	return key, nil
}
