// Package signing checks signatures and attestations of container images
// against keys and authorities an administrator trusts. It only computes:
// reading a registry is the caller's work, and everything read there is
// untrusted input.
//
// Supported are signatures made with a key (ECDSA, RSA or Ed25519), and
// signatures by identity: a short-lived certificate of a trusted authority,
// whose use while it was valid a trusted transparency log confirms.
package signing

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Key is a trusted public key.
type Key struct {
	ID, Name string
	Public   crypto.PublicKey
}

// Authority issues certificates to identities. Its logs confirm when a
// certificate was used.
type Authority struct {
	ID, Name            string
	roots, intermediate *x509.CertPool
	logs                map[string]crypto.PublicKey // by log ID
}

// Trust is what signatures are checked against.
type Trust struct {
	Keys        []Key
	Authorities []Authority
}

// Signer is who made a signature that checked out.
type Signer struct {
	// Kind is key or identity; Root is the ID and Name the name of the
	// trusted key or authority.
	Kind string `json:"kind"`
	Root string `json:"root"`
	Name string `json:"name"`
	// Subject and Issuer are the certificate's identity, for example a
	// pipeline's address and the service that vouched for it.
	Subject string `json:"subject,omitempty"`
	Issuer  string `json:"issuer,omitempty"`
	// Repository is the source repository the issuer vouched for.
	Repository string     `json:"repository,omitempty"`
	SignedAt   *time.Time `json:"signedAt,omitempty"`
}

// Limits on what is parsed.
const (
	maxPEM          = 64 << 10
	maxCertificates = 20
)

// ParseKey reads one PEM public key.
func ParseKey(text string) (crypto.PublicKey, error) {
	if len(text) > maxPEM {
		return nil, errors.New("The key is too long")
	}
	block, rest := pem.Decode([]byte(strings.TrimSpace(text)))
	if block == nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("Paste one public key in PEM format")
	}
	if strings.Contains(block.Type, "PRIVATE") {
		return nil, errors.New("This is a private key. Paste only the public key, and replace the private key if others could read it")
	}
	if block.Type != "PUBLIC KEY" {
		return nil, errors.New("Paste a public key (BEGIN PUBLIC KEY)")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("The public key could not be read")
	}
	return key, usable(key)
}

func usable(key crypto.PublicKey) error {
	switch k := key.(type) {
	case *ecdsa.PublicKey, ed25519.PublicKey:
		return nil
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return errors.New("RSA keys need at least 2048 bits")
		}
		return nil
	}
	return errors.New("Use an ECDSA, RSA or Ed25519 key")
}

// Fingerprint names a public key: SHA-256 of its DER form.
func Fingerprint(key crypto.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// ParseAuthority reads an authority's PEM certificates and its transparency
// logs' PEM public keys. Both are needed: without a log, nothing shows that
// a short-lived certificate was used while it was valid.
func ParseAuthority(id, name, certificates, logs string) (Authority, error) {
	a := Authority{ID: id, Name: name, roots: x509.NewCertPool(), intermediate: x509.NewCertPool(), logs: map[string]crypto.PublicKey{}}
	if len(certificates) > maxPEM || len(logs) > maxPEM {
		return a, errors.New("The certificates or keys are too long")
	}
	roots := 0
	list, err := parseCertificates([]byte(certificates))
	if err != nil {
		return a, err
	}
	for _, c := range list {
		if !c.IsCA {
			return a, errors.New("Paste only certificates of the authority, not of a signer")
		}
		if bytes.Equal(c.RawIssuer, c.RawSubject) {
			a.roots.AddCert(c)
			roots++
		} else {
			a.intermediate.AddCert(c)
		}
	}
	if roots == 0 {
		return a, errors.New("Paste the authority's root certificate in PEM format")
	}
	rest := []byte(strings.TrimSpace(logs))
	for len(rest) > 0 {
		block, more := pem.Decode(rest)
		if block == nil {
			return a, errors.New("The transparency log's public key is not in PEM format")
		}
		key, err := ParseKey(string(pem.EncodeToMemory(block)))
		if err != nil {
			return a, fmt.Errorf("Transparency log: %w", err)
		}
		a.logs[Fingerprint(key)] = key
		rest = bytes.TrimSpace(more)
	}
	if len(a.logs) == 0 {
		return a, errors.New("Paste the public key of the authority's transparency log")
	}
	return a, nil
}

func parseCertificates(text []byte) ([]*x509.Certificate, error) {
	out := []*x509.Certificate{}
	rest := bytes.TrimSpace(text)
	for len(rest) > 0 {
		block, more := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(out) == maxCertificates {
			return nil, errors.New("The certificates are not in PEM format")
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errors.New("A certificate could not be read")
		}
		out = append(out, c)
		rest = bytes.TrimSpace(more)
	}
	return out, nil
}

// check verifies a signature over message with SHA-256 (Ed25519 signs the
// message itself).
func check(key crypto.PublicKey, message, signature []byte) bool {
	sum := sha256.Sum256(message)
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, sum[:], signature)
	case *rsa.PublicKey:
		return usable(k) == nil && (rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], signature) == nil || rsa.VerifyPSS(k, crypto.SHA256, sum[:], signature, nil) == nil)
	case ed25519.PublicKey:
		return len(k) == ed25519.PublicKeySize && ed25519.Verify(k, message, signature)
	}
	return false
}

// Entry is a transparency log's promise that it recorded a signature.
type Entry struct {
	Body           string `json:"body"`
	IntegratedTime int64  `json:"integratedTime"`
	LogID          string `json:"logID"`
	LogIndex       int64  `json:"logIndex"`

	Promise []byte `json:"-"`
}

// signed is a signature as found, with what vouches for it.
type signed struct {
	// message is what was signed; content are the documents a log entry may
	// name by their hash.
	message   []byte
	content   [][]byte
	signature []byte
	leaf      []byte // certificate, DER; empty when signed with a key
	chain     []*x509.Certificate
	entries   []Entry
}

// verify returns who made a signature, or why it does not count.
func (t Trust) verify(s signed) (Signer, error) {
	if len(s.signature) == 0 {
		return Signer{}, errors.New("a signature is empty")
	}
	if len(s.leaf) == 0 {
		for _, k := range t.Keys {
			if check(k.Public, s.message, s.signature) {
				return Signer{Kind: "key", Root: k.ID, Name: k.Name}, nil
			}
		}
		return Signer{}, errors.New("signed with a key that is not trusted")
	}
	leaf, err := x509.ParseCertificate(s.leaf)
	if err != nil {
		return Signer{}, errors.New("its certificate could not be read")
	}
	if !check(leaf.PublicKey, s.message, s.signature) {
		return Signer{}, errors.New("the signature does not match its certificate")
	}
	reason := errors.New("its certificate is not from a trusted authority")
	for _, a := range t.Authorities {
		at, err := a.logged(s, leaf)
		if err != nil {
			reason = err
			continue
		}
		between := a.intermediate.Clone()
		for _, c := range s.chain {
			between.AddCert(c)
		}
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: a.roots, Intermediates: between, CurrentTime: at, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}); err != nil {
			reason = errors.New("its certificate is not from a trusted authority, or was not valid when it signed")
			continue
		}
		subject := ""
		switch {
		case len(leaf.URIs) == 1 && len(leaf.EmailAddresses) == 0:
			subject = leaf.URIs[0].String()
		case len(leaf.EmailAddresses) == 1 && len(leaf.URIs) == 0:
			subject = leaf.EmailAddresses[0]
		default:
			return Signer{}, errors.New("its certificate does not name exactly one identity")
		}
		issuer, repository := claims(leaf)
		if issuer == "" {
			return Signer{}, errors.New("its certificate does not say who vouched for the identity")
		}
		return Signer{Kind: "identity", Root: a.ID, Name: a.Name, Subject: subject, Issuer: issuer, Repository: repository, SignedAt: &at}, nil
	}
	return Signer{}, reason
}

// logged finds the log entry that shows when leaf made this signature.
func (a Authority) logged(s signed, leaf *x509.Certificate) (time.Time, error) {
	reason := errors.New("no transparency log entry shows when it was signed")
	for _, e := range s.entries {
		key := a.logs[strings.ToLower(e.LogID)]
		if key == nil {
			reason = errors.New("its transparency log is not trusted")
			continue
		}
		// The promise signs this JSON, with its keys in this order.
		canonical, _ := json.Marshal(e)
		if len(e.Promise) == 0 || !check(key, canonical, e.Promise) {
			reason = errors.New("its transparency log entry is not genuine")
			continue
		}
		if !e.names(s, leaf) {
			reason = errors.New("its transparency log entry is for something else")
			continue
		}
		return time.Unix(e.IntegratedTime, 0).UTC(), nil
	}
	return time.Time{}, reason
}

// names reports whether an entry's body records this content with this
// certificate.
func (e Entry) names(s signed, leaf *x509.Certificate) bool {
	raw, err := base64.StdEncoding.DecodeString(e.Body)
	if err != nil {
		return false
	}
	type hash struct {
		Algorithm string `json:"algorithm"`
		Value     string `json:"value"`
	}
	var body struct {
		Kind string `json:"kind"`
		Spec struct {
			// hashedrekord
			Data struct {
				Hash hash `json:"hash"`
			} `json:"data"`
			Signature struct {
				Content   string `json:"content"`
				PublicKey struct {
					Content string `json:"content"`
				} `json:"publicKey"`
			} `json:"signature"`
			// intoto
			Content struct {
				Hash        hash `json:"hash"`
				PayloadHash hash `json:"payloadHash"`
				Envelope    struct {
					Signatures []struct {
						PublicKey string `json:"publicKey"`
					} `json:"signatures"`
				} `json:"envelope"`
			} `json:"content"`
			PublicKey string `json:"publicKey"`
			// dsse
			EnvelopeHash hash `json:"envelopeHash"`
			PayloadHash  hash `json:"payloadHash"`
			Signatures   []struct {
				Verifier string `json:"verifier"`
			} `json:"signatures"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return false
	}
	is := func(h hash) bool {
		if h.Algorithm != "sha256" {
			return false
		}
		for _, c := range s.content {
			sum := sha256.Sum256(c)
			if strings.EqualFold(h.Value, hex.EncodeToString(sum[:])) {
				return true
			}
		}
		return false
	}
	by := func(encoded string) bool {
		text, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return false
		}
		block, _ := pem.Decode(text)
		if block == nil {
			// Some entries encode the certificate twice.
			if again, err := base64.StdEncoding.DecodeString(string(text)); err == nil {
				block, _ = pem.Decode(again)
			}
		}
		return block != nil && bytes.Equal(block.Bytes, leaf.Raw)
	}
	switch p := body.Spec; body.Kind {
	case "hashedrekord":
		return is(p.Data.Hash) && by(p.Signature.PublicKey.Content) && p.Signature.Content == base64.StdEncoding.EncodeToString(s.signature)
	case "dsse":
		return (is(p.PayloadHash) || is(p.EnvelopeHash)) && len(p.Signatures) == 1 && by(p.Signatures[0].Verifier)
	case "intoto":
		if !is(p.Content.PayloadHash) && !is(p.Content.Hash) {
			return false
		}
		if len(p.Content.Envelope.Signatures) == 1 {
			return by(p.Content.Envelope.Signatures[0].PublicKey)
		}
		return by(p.PublicKey)
	}
	return false
}

// claims reads what the issuer vouched for from a certificate's extensions.
func claims(c *x509.Certificate) (issuer, repository string) {
	read := func(value []byte) string {
		var s string
		if rest, err := asn1.Unmarshal(value, &s); err != nil || len(rest) > 0 {
			return ""
		}
		return s
	}
	old := ""
	for _, x := range c.Extensions {
		switch x.Id.String() {
		case "1.3.6.1.4.1.57264.1.1":
			old = string(x.Value) // Not encoded, in the first version.
		case "1.3.6.1.4.1.57264.1.8":
			issuer = read(x.Value)
		case "1.3.6.1.4.1.57264.1.12":
			repository = read(x.Value)
		}
	}
	if issuer == "" {
		issuer = old
	}
	return issuer, repository
}
