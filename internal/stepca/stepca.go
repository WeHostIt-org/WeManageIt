// Package stepca is Core's client for a step-ca certificate authority (the
// step-ca Core add-on). Core is a registration authority: it holds the
// private keys of its own JWK provisioners, signs a one-time token for each
// request and asks step-ca to sign certificate requests, SSH keys and
// revocations. The authority's own keys never leave step-ca.
package stepca

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/netguard"
)

// Provisioner is one of Core's JWK provisioners: its name in step-ca and
// its Ed25519 key.
type Provisioner struct {
	Name string
	Key  ed25519.PrivateKey
}

// NewKey creates a provisioner key.
func NewKey() (ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	return key, err
}

// KeyID is the key's RFC 7638 thumbprint, which step-ca uses with the name
// to find the provisioner a token belongs to.
func (p Provisioner) KeyID() string {
	x := base64.RawURLEncoding.EncodeToString(p.Key.Public().(ed25519.PublicKey))
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + x + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// PublicJWK is the public key as step-ca's configuration lists it.
func (p Provisioner) PublicJWK() map[string]string {
	return map[string]string{"use": "sig", "kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "kid": p.KeyID(),
		"x": base64.RawURLEncoding.EncodeToString(p.Key.Public().(ed25519.PublicKey))}
}

// tokenLifetime is how long a one-time token is valid; step-ca refuses a
// token used twice.
const tokenLifetime = 5 * time.Minute

// token signs a one-time token for audience (https://<name>/1.0/sign...).
func (p Provisioner) token(subject, audience string, extra map[string]any) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: p.Key, KeyID: p.KeyID()}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", err
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.Claims{Issuer: p.Name, Subject: subject, Audience: jwt.Audience{audience}, ID: hex.EncodeToString(id),
		IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now.Add(-30 * time.Second)), Expiry: jwt.NewNumericDate(now.Add(tokenLifetime))}
	b := jwt.Signed(signer).Claims(claims)
	if extra != nil {
		b = b.Claims(extra)
	}
	return b.Serialize()
}

// Client talks to one step-ca. Name is one of the authority's DNS names,
// which tokens are addressed to; Roots is the pinned root.
type Client struct {
	URL  string
	Name string
	HTTP *http.Client
}

// New makes a client for url that trusts only rootPEM. dial, when set,
// replaces the network connection (as through a Server's agent).
func New(url, name, rootPEM string, dial func(ctx context.Context, network, address string) (net.Conn, error)) (*Client, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(rootPEM)) {
		return nil, errors.New("The step-ca root certificate is not valid PEM")
	}
	t := netguard.Transport(&http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 15 * time.Second})
	if dial != nil {
		t.DialContext = dial
	}
	return &Client{URL: strings.TrimRight(url, "/"), Name: name, HTTP: &http.Client{Transport: t, Timeout: 20 * time.Second}}, nil
}

// Error is step-ca's answer to a refused request.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("step-ca refused the request (%d): %s", e.Status, e.Message)
}

// Unavailable reports whether err means step-ca could not be reached or
// failed on its side, as opposed to refusing the request.
func Unavailable(err error) bool {
	var e *Error
	return err != nil && (!errors.As(err, &e) || e.Status >= 500)
}

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Core could not reach step-ca at %s: %w", c.URL, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Message == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
		return &Error{Status: res.StatusCode, Message: e.Message}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (c *Client) audience(path string) string { return "https://" + hostname(c.Name) + path }

func hostname(name string) string {
	if ip := net.ParseIP(name); ip != nil && ip.To4() == nil {
		return "[" + name + "]"
	}
	return name
}

// Health checks that step-ca answers.
func (c *Client) Health(ctx context.Context) error {
	var out struct {
		Status string `json:"status"`
	}
	if err := c.call(ctx, "GET", "/health", nil, &out); err != nil {
		return err
	}
	if out.Status != "ok" {
		return errors.New("step-ca reports " + out.Status)
	}
	return nil
}

// Signed is an issued certificate with the intermediates up to the root.
type Signed struct {
	Leaf          *x509.Certificate
	Intermediates []*x509.Certificate
}

// Sign has step-ca sign a certificate request (DER) for subject with the
// given SANs, valid for lifetime.
func (c *Client) Sign(ctx context.Context, p Provisioner, csr []byte, subject string, sans []string, lifetime time.Duration) (Signed, error) {
	ott, err := p.token(subject, c.audience("/1.0/sign"), map[string]any{"sans": sans})
	if err != nil {
		return Signed{}, err
	}
	in := map[string]any{"csr": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})), "ott": ott}
	if lifetime > 0 {
		in["notAfter"] = lifetime.String()
	}
	var out struct {
		Crt       string   `json:"crt"`
		CertChain []string `json:"certChain"`
	}
	if err = c.call(ctx, "POST", "/1.0/sign", in, &out); err != nil {
		return Signed{}, err
	}
	certs, err := ParseCertificates(out.Crt + strings.Join(out.CertChain, ""))
	if err != nil || len(certs) == 0 {
		return Signed{}, errors.New("step-ca returned no certificate")
	}
	s := Signed{Leaf: certs[0]}
	for _, ic := range certs[1:] {
		if !bytes.Equal(ic.Raw, s.Leaf.Raw) {
			s.Intermediates = append(s.Intermediates, ic)
		}
	}
	return s, nil
}

// SSH certificate types.
const (
	UserCert = "user"
	HostCert = "host"
)

// SignSSH has step-ca sign an SSH public key. keyID is the certificate's
// key ID, which sshd logs; lifetime bounds it.
func (c *Client) SignSSH(ctx context.Context, p Provisioner, key ssh.PublicKey, certType, keyID string, principals []string, lifetime time.Duration) (*ssh.Certificate, error) {
	opts := map[string]any{"certType": certType, "keyID": keyID, "principals": principals, "validBefore": lifetime.String()}
	ott, err := p.token(keyID, c.audience("/1.0/ssh/sign"), map[string]any{"step": map[string]any{"ssh": opts}})
	if err != nil {
		return nil, err
	}
	in := map[string]any{"publicKey": key.Marshal(), "ott": ott, "certType": certType, "keyID": keyID, "principals": principals, "validBefore": lifetime.String()}
	var out struct {
		Crt string `json:"crt"`
	}
	if err = c.call(ctx, "POST", "/1.0/ssh/sign", in, &out); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(out.Crt)
	if err != nil {
		return nil, errors.New("step-ca returned an invalid SSH certificate")
	}
	pub, err := ssh.ParsePublicKey(raw)
	if err != nil {
		return nil, errors.New("step-ca returned an invalid SSH certificate")
	}
	cert, ok := pub.(*ssh.Certificate)
	if !ok {
		return nil, errors.New("step-ca returned an SSH key instead of a certificate")
	}
	return cert, nil
}

// Revocation reason codes (RFC 5280).
const (
	ReasonKeyCompromise        = 1
	ReasonSuperseded           = 4
	ReasonCessationOfOperation = 5
)

// Revoke records serial (decimal) as revoked in step-ca's database
// (passive revocation: step-ca refuses to renew it and lists it).
func (c *Client) Revoke(ctx context.Context, p Provisioner, serial string, code int, reason string) error {
	ott, err := p.token(serial, c.audience("/1.0/revoke"), nil)
	if err != nil {
		return err
	}
	return c.call(ctx, "POST", "/1.0/revoke", map[string]any{"serial": serial, "ott": ott, "reasonCode": code, "reason": reason, "passive": true}, nil)
}

// ParseCertificates reads every CERTIFICATE block in PEM.
func ParseCertificates(data string) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	rest := []byte(data)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return out, nil
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
}

// EncodeCertificate is c as PEM.
func EncodeCertificate(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

// Fingerprint is the SHA-256 of a certificate as lower-case hex, as
// step certificate fingerprint prints it.
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}
