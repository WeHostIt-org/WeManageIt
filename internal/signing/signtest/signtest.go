// Package signtest signs images as release pipelines do, with a simulated
// certificate authority and transparency log. Only tests import it.
package signtest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"testing"
	"time"
)

// Key is a signing key with its PEM public key.
type Key struct {
	*ecdsa.PrivateKey
	PEM string
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func text(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

// NewKey makes a key.
func NewKey(t *testing.T) Key {
	t.Helper()
	k := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	return Key{k, text("PUBLIC KEY", must(x509.MarshalPKIXPublicKey(&k.PublicKey)))}
}

func (k Key) sign(message []byte) []byte {
	sum := sha256.Sum256(message)
	return must(k.PrivateKey.Sign(rand.Reader, sum[:], crypto.SHA256))
}

// Authority issues certificates and logs what they sign.
type Authority struct {
	root Key
	cert *x509.Certificate
	log  Key
	// Certificates and Logs are what an administrator trusts.
	Certificates, Logs string
}

// NewAuthority makes an authority.
func NewAuthority(t *testing.T) *Authority {
	t.Helper()
	a := &Authority{root: NewKey(t), log: NewKey(t)}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Authority"}, NotBefore: time.Now().AddDate(-1, 0, 0), NotAfter: time.Now().AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der := must(x509.CreateCertificate(rand.Reader, tpl, tpl, &a.root.PublicKey, a.root.PrivateKey))
	a.cert, a.Certificates, a.Logs = must(x509.ParseCertificate(der)), text("CERTIFICATE", der), a.log.PEM
	return a
}

// Identity is a pipeline that signs with certificates of an authority.
type Identity struct {
	Authority                   *Authority
	Subject, Issuer, Repository string
	// At is when it signs, now when zero; Late signs an hour after the
	// certificate ended.
	At   time.Time
	Late bool
}

// issue makes a certificate that is valid for ten minutes.
func (i Identity) issue(t *testing.T) (Key, string, []byte, time.Time) {
	t.Helper()
	at := i.At
	if at.IsZero() {
		at = time.Now().Add(-24 * time.Hour)
	}
	k := NewKey(t)
	extension := func(id int, v string) pkix.Extension {
		return pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, id}, Value: must(asn1.MarshalWithParams(v, "utf8"))}
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), NotBefore: at.Add(-time.Minute), NotAfter: at.Add(9 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}, URIs: []*url.URL{must(url.Parse(i.Subject))}, ExtraExtensions: []pkix.Extension{extension(8, i.Issuer)}}
	if i.Repository != "" {
		tpl.ExtraExtensions = append(tpl.ExtraExtensions, extension(12, i.Repository))
	}
	der := must(x509.CreateCertificate(rand.Reader, tpl, i.Authority.cert, &k.PublicKey, i.Authority.root.PrivateKey))
	if i.Late {
		at = at.Add(time.Hour)
	}
	return k, text("CERTIFICATE", der), der, at
}

type entry struct {
	Body           string `json:"body"`
	IntegratedTime int64  `json:"integratedTime"`
	LogID          string `json:"logID"`
	LogIndex       int64  `json:"logIndex"`
}

// record logs body at a time.
func (a *Authority) record(body any, at time.Time) (entry, []byte) {
	id := sha256.Sum256(must(x509.MarshalPKIXPublicKey(&a.log.PublicKey)))
	e := entry{base64.StdEncoding.EncodeToString(must(json.Marshal(body))), at.Unix(), hex.EncodeToString(id[:]), 7}
	return e, a.log.sign(must(json.Marshal(e)))
}

func sum(b []byte) map[string]string {
	h := sha256.Sum256(b)
	return map[string]string{"algorithm": "sha256", "value": hex.EncodeToString(h[:])}
}

// Payload is the document a signature of an image signs.
func Payload(digest string) []byte {
	return fmt.Appendf(nil, `{"critical":{"identity":{"docker-reference":"registry.example.com/team/web"},"image":{"docker-manifest-digest":%q},"type":"cosign container image signature"},"optional":null}`, digest)
}

const prefix = "dev.sigstore.cosign/"

// Sign signs an image with a key: the document and its annotations.
func (k Key) Sign(digest string) ([]byte, map[string]string) {
	p := Payload(digest)
	return p, map[string]string{"dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(k.sign(p))}
}

// Sign signs an image as an identity.
func (i Identity) Sign(t *testing.T, digest string) ([]byte, map[string]string) {
	t.Helper()
	k, certificate, _, at := i.issue(t)
	p := Payload(digest)
	sig := k.sign(p)
	body := map[string]any{"apiVersion": "0.0.1", "kind": "hashedrekord", "spec": map[string]any{"data": map[string]any{"hash": sum(p)},
		"signature": map[string]any{"content": sig, "publicKey": map[string]any{"content": []byte(certificate)}}}}
	return p, map[string]string{"dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(sig), prefix + "certificate": certificate, prefix + "bundle": i.Authority.bundle(body, at)}
}

func (a *Authority) bundle(body any, at time.Time) string {
	e, promise := a.record(body, at)
	return string(must(json.Marshal(map[string]any{"SignedEntryTimestamp": promise, "Payload": e})))
}

// Provenance is a statement that an image was built from a repository.
func Provenance(digest, repository, commit string) []byte {
	return must(json.Marshal(map[string]any{"_type": "https://in-toto.io/Statement/v1", "subject": []any{map[string]any{"name": "web", "digest": map[string]string{"sha256": digest[len("sha256:"):]}}},
		"predicateType": "https://slsa.dev/provenance/v1", "predicate": map[string]any{
			"buildDefinition": map[string]any{"externalParameters": map[string]any{"workflow": map[string]string{"repository": repository, "ref": "refs/heads/main"}},
				"resolvedDependencies": []any{map[string]any{"uri": "git+" + repository + "@refs/heads/main", "digest": map[string]string{"gitCommit": commit}}}},
			"runDetails": map[string]any{"builder": map[string]string{"id": "https://ci.example.com/runner"}}}}))
}

const statementType = "application/vnd.in-toto+json"

func encode(payload []byte) []byte {
	return fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(statementType), statementType, len(payload), payload)
}

func seal(payload, sig []byte) []byte {
	return must(json.Marshal(map[string]any{"payloadType": statementType, "payload": payload, "signatures": []any{map[string]any{"sig": sig}}}))
}

// Attest signs a statement with a key.
func (k Key) Attest(statement []byte) []byte { return seal(statement, k.sign(encode(statement))) }

// Attest signs a statement as an identity: the envelope and its
// annotations.
func (i Identity) Attest(t *testing.T, statement []byte) ([]byte, map[string]string) {
	t.Helper()
	k, certificate, _, at := i.issue(t)
	raw := seal(statement, k.sign(encode(statement)))
	return raw, map[string]string{prefix + "certificate": certificate, prefix + "bundle": i.Authority.bundle(dsse(statement, certificate), at)}
}

func dsse(statement []byte, certificate string) map[string]any {
	return map[string]any{"apiVersion": "0.0.1", "kind": "dsse", "spec": map[string]any{"payloadHash": sum(statement), "signatures": []any{map[string]any{"signature": "x", "verifier": []byte(certificate)}}}}
}

// Bundle signs a statement as an identity, as one bundle document.
func (i Identity) Bundle(t *testing.T, statement []byte) []byte {
	t.Helper()
	k, certificate, der, at := i.issue(t)
	e, promise := i.Authority.record(dsse(statement, certificate), at)
	return must(json.Marshal(map[string]any{"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json", "dsseEnvelope": json.RawMessage(seal(statement, k.sign(encode(statement)))),
		"verificationMaterial": map[string]any{"certificate": map[string]any{"rawBytes": der}, "tlogEntries": []any{map[string]any{"logIndex": fmt.Sprint(e.LogIndex), "integratedTime": fmt.Sprint(e.IntegratedTime),
			"logId": map[string]any{"keyId": must(hex.DecodeString(e.LogID))}, "inclusionPromise": map[string]any{"signedEntryTimestamp": promise}, "canonicalizedBody": e.Body}}}}))
}
