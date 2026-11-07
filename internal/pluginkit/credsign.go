package pluginkit

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Per-request signing (plugin credential types): an hmac or jwt entry
// signs each request as it leaves Core, after the entries before it, so
// a signature covers what they added.

// Signing says how an entry signs a request. Key names the secret field
// that holds the key, KeyEncoding how it is written (utf8, hex, base64;
// pem for RSA and EC keys); Split, when set, divides it into a key ID and
// the key (Ghost's "id:secret"). Headers are set before signing, so they
// can be signed. Templates may read the credential's fields and the
// request's parts ({request.method}, {request.host}, {request.path},
// {request.query}, {request.body}, {request.url}, {request.timestamp},
// {request.timestampMs}, {request.date}, {request.nonce}).
type Signing struct {
	Algorithm   string            `json:"algorithm,omitempty"`
	Key         string            `json:"key,omitempty"`
	KeyEncoding string            `json:"keyEncoding,omitempty"`
	Split       string            `json:"split,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	// Message is what an HMAC signs, and Encoding how the signature is
	// written: base64 (the default), hex or base64url.
	Message  string `json:"message,omitempty"`
	Encoding string `json:"encoding,omitempty"`
	// A JWT's key ID, issuer, subject, audience and other string claims;
	// iat and exp (after TTL, 5m by default, at most 1h) are set by Core.
	KeyID    string            `json:"keyId,omitempty"`
	Issuer   string            `json:"issuer,omitempty"`
	Subject  string            `json:"subject,omitempty"`
	Audience string            `json:"audience,omitempty"`
	Claims   map[string]string `json:"claims,omitempty"`
	TTL      string            `json:"ttl,omitempty"`
	// aws-sigv4: the access key ID and session token (Key is the secret
	// access key); Region and Service, when they give none, come from the
	// request's host.
	AccessKeyID  string `json:"accessKeyId,omitempty"`
	SessionToken string `json:"sessionToken,omitempty"`
	Region       string `json:"region,omitempty"`
	Service      string `json:"service,omitempty"`
	// azure-shared-key: the storage account, the Variant (storage, the
	// default, table or cosmos) and the x-ms-version sent when a request
	// gives none. snowflake-jwt: Account and User.
	Account string `json:"account,omitempty"`
	User    string `json:"user,omitempty"`
	Variant string `json:"variant,omitempty"`
	Version string `json:"version,omitempty"`
}

// SigningTypes are the auth entries that sign each request.
var SigningTypes = []string{"hmac", "jwt", "aws-sigv4", "azure-shared-key", "snowflake-jwt"}

// HMACAlgorithms and JWTAlgorithms are what they may sign with.
var (
	HMACAlgorithms = []string{"sha256", "sha1", "sha512"}
	JWTAlgorithms  = []string{"HS256", "HS384", "HS512", "RS256", "RS384", "RS512", "ES256", "ES384"}
)

// RequestParts are the parts of a request signing templates may read.
var RequestParts = []string{"method", "host", "path", "query", "body", "url", "timestamp", "timestampMs", "date", "nonce"}

var signedTemplate = regexp.MustCompile(`\{(request\.[A-Za-z]+|[A-Za-z][A-Za-z0-9_]{0,63})\}`)

// parts reads a request's parts for signing templates, at now.
func parts(req *http.Request, now time.Time) (map[string]string, error) {
	body, err := ReadBody(req)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	return map[string]string{"method": req.Method, "host": req.URL.Host, "path": req.URL.EscapedPath(), "query": req.URL.RawQuery,
		"body": string(body), "url": req.URL.String(), "timestamp": strconv.FormatInt(now.Unix(), 10), "timestampMs": strconv.FormatInt(now.UnixMilli(), 10),
		"date": now.UTC().Format(http.TimeFormat), "nonce": hex.EncodeToString(nonce)}, nil
}

// expandSigned fills a signing template in one pass, so a field's value
// or the body never fills in more placeholders.
func expandSigned(t string, values, p map[string]string) string {
	return signedTemplate.ReplaceAllStringFunc(t, func(s string) string {
		name := strings.Trim(s, "{}")
		if part, ok := strings.CutPrefix(name, "request."); ok {
			return p[part]
		}
		return values[name]
	})
}

// signingKey is a signing entry's key and key ID, decoded.
func signingKey(s *Signing, values map[string]string) (kid string, key []byte, err error) {
	raw := Expand(s.Key, values)
	if s.Split != "" {
		var ok bool
		if kid, raw, ok = strings.Cut(raw, s.Split); !ok {
			return "", nil, fmt.Errorf("the key is written as an ID and a secret joined by %q", s.Split)
		}
	}
	switch s.KeyEncoding {
	case "hex":
		key, err = hex.DecodeString(strings.TrimSpace(raw))
	case "base64":
		key, err = base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	default:
		key = []byte(raw)
	}
	if err != nil || len(key) == 0 {
		return "", nil, fmt.Errorf("the key is not %s", map[string]string{"hex": "hex", "base64": "base64"}[s.KeyEncoding]+" text")
	}
	return kid, key, nil
}

func hmacHash(alg string) func() hash.Hash {
	switch alg {
	case "sha1":
		return sha1.New
	case "sha512":
		return sha512.New
	}
	return sha256.New
}

// encodeSig writes a signature as an entry says.
func encodeSig(encoding string, sig []byte) string {
	switch encoding {
	case "hex":
		return hex.EncodeToString(sig)
	case "base64url":
		return base64.RawURLEncoding.EncodeToString(sig)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

// sign adds an hmac or jwt entry's signature to req.
func sign(req *http.Request, a Auth, values map[string]string, now time.Time) error {
	s := a.Sign
	if s == nil {
		return errors.New("the credential says nothing of how to sign")
	}
	p, err := parts(req, now)
	if err != nil {
		return err
	}
	for k, v := range s.Headers {
		req.Header.Set(k, expandSigned(v, values, p))
	}
	switch a.Type {
	case "aws-sigv4":
		return signAWS(req, s, values, []byte(p["body"]), now)
	case "azure-shared-key":
		return signAzure(req, s, values, []byte(p["body"]), now)
	case "snowflake-jwt":
		return signSnowflake(req, s, values, now)
	}
	kid, key, err := signingKey(s, values)
	if err != nil {
		return err
	}
	switch a.Type {
	case "hmac":
		mac := hmac.New(hmacHash(s.Algorithm), key)
		mac.Write([]byte(expandSigned(s.Message, values, p)))
		sendHeld(req, a, encodeSig(s.Encoding, mac.Sum(nil)), false)
	case "jwt":
		claims := map[string]any{}
		for k, v := range s.Claims {
			claims[k] = expandSigned(v, values, p)
		}
		for name, v := range map[string]string{"iss": s.Issuer, "sub": s.Subject, "aud": s.Audience} {
			if v != "" {
				claims[name] = expandSigned(v, values, p)
			}
		}
		if s.KeyID != "" {
			kid = expandSigned(s.KeyID, values, p)
		}
		token, err := SignJWT(orDefault(s.Algorithm, "HS256"), key, kid, claims, jwtTTL(s.TTL), now)
		if err != nil {
			return err
		}
		sendHeld(req, a, token, true)
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// jwtTTL is how long a per-request JWT lasts: 5m by default.
func jwtTTL(s string) time.Duration {
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}

// SignJWT signs claims, adding iat and exp (now plus ttl), with an HMAC
// secret or a PEM private key. Errors never quote the key.
func SignJWT(alg string, key []byte, kid string, claims map[string]any, ttl time.Duration, now time.Time) (string, error) {
	var k any = key
	if !strings.HasPrefix(alg, "HS") {
		pk, err := privateKey(key)
		if err != nil {
			return "", err
		}
		k = pk
	}
	opts := (&jose.SignerOptions{}).WithType("JWT")
	if kid != "" {
		opts = opts.WithHeader("kid", kid)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.SignatureAlgorithm(alg), Key: k}, opts)
	if err != nil {
		return "", fmt.Errorf("the key cannot sign %s", alg)
	}
	all := map[string]any{"iat": now.Unix(), "exp": now.Add(ttl).Unix()}
	for c, v := range claims {
		all[c] = v
	}
	payload, _ := json.Marshal(all)
	jws, err := signer.Sign(payload)
	if err != nil {
		return "", fmt.Errorf("could not sign the %s token", alg)
	}
	return jws.CompactSerialize()
}

// privateKey reads a PEM private key: PKCS #8, PKCS #1 or SEC 1.
func privateKey(b []byte) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(string(b))))
	if block == nil {
		return nil, errors.New("the private key is not PEM")
	}
	if strings.Contains(block.Type, "ENCRYPTED") {
		return nil, errors.New("the private key is encrypted; give it unencrypted")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if s, ok := k.(crypto.Signer); ok {
			return s, nil
		}
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("the private key is not PKCS #8, PKCS #1 or SEC 1")
}
