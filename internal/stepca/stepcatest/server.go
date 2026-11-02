// Package stepcatest is an in-memory step-ca for tests: the endpoints Core
// uses (health, sign, SSH sign, revoke), checking one-time tokens the way
// step-ca does, with its own root, intermediate and SSH CAs.
package stepcatest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/crypto/ssh"
)

// Name is the authority's DNS name; tokens are addressed to it.
const Name = "step-ca"

// Server is a running fake step-ca.
type Server struct {
	*httptest.Server
	Root, Intermediate *x509.Certificate
	intermediateKey    *ecdsa.PrivateKey
	UserCA, HostCA     ssh.Signer

	mu           sync.Mutex
	provisioners map[string]ed25519.PublicKey // name:kid
	used         map[string]bool
	down         bool
	// Revoked are the serials revoked, with their reason code.
	Revoked map[string]int
	// Signed counts certificates issued, X.509 and SSH.
	Signed int
}

// New starts a fake step-ca that accepts tokens from the given
// provisioners (name → public key).
func New(provisioners map[string]ed25519.PublicKey) *Server {
	s := &Server{provisioners: map[string]ed25519.PublicKey{}, used: map[string]bool{}, Revoked: map[string]int{}}
	rootKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, _ := x509.CreateCertificate(rand.Reader, root, root, rootKey.Public(), rootKey)
	s.Root, _ = x509.ParseCertificate(der)
	s.intermediateKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	in := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Intermediate CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, _ = x509.CreateCertificate(rand.Reader, in, s.Root, s.intermediateKey.Public(), rootKey)
	s.Intermediate, _ = x509.ParseCertificate(der)
	_, uk, _ := ed25519.GenerateKey(rand.Reader)
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	s.UserCA, _ = ssh.NewSignerFromKey(uk)
	s.HostCA, _ = ssh.NewSignerFromKey(hk)
	for name, key := range provisioners {
		s.Add(name, key)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("POST /1.0/sign", s.sign)
	mux.HandleFunc("POST /1.0/ssh/sign", s.sshSign)
	mux.HandleFunc("POST /1.0/revoke", s.revoke)
	s.Server = httptest.NewUnstartedServer(mux)
	serverKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Step Online CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		DNSNames: []string{Name, "localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ = x509.CreateCertificate(rand.Reader, leaf, s.Intermediate, serverKey.Public(), s.intermediateKey)
	s.Server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der, s.Intermediate.Raw}, PrivateKey: serverKey}}}
	s.Server.StartTLS()
	return s
}

// Add accepts tokens from another provisioner.
func (s *Server) Add(name string, key ed25519.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tp, _ := (&jose.JSONWebKey{Key: key}).Thumbprint(crypto.SHA256)
	s.provisioners[name+":"+base64.RawURLEncoding.EncodeToString(tp)] = key
}

// SetDown makes every request fail with 503, as when step-ca is stopped.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	s.down = down
	s.mu.Unlock()
}

// RootPEM is the root as the add-on's root_ca.crt holds it.
func (s *Server) RootPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Root.Raw}))
}

// IntermediatePEM is intermediate_ca.crt.
func (s *Server) IntermediatePEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Intermediate.Raw}))
}

// URL with the authority's name instead of 127.0.0.1, for clients that
// dial the listener themselves.
func (s *Server) Address() string { return strings.TrimPrefix(s.Server.URL, "https://") }

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "message": message})
}

func (s *Server) unavailable(w http.ResponseWriter) bool {
	s.mu.Lock()
	down := s.down
	s.mu.Unlock()
	if down {
		fail(w, 503, "service unavailable")
	}
	return down
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if s.unavailable(w) {
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

type claims struct {
	jwt.Claims
	SANs []string `json:"sans"`
	Step *struct {
		SSH *struct {
			CertType   string   `json:"certType"`
			KeyID      string   `json:"keyID"`
			Principals []string `json:"principals"`
		} `json:"ssh"`
	} `json:"step"`
}

// authorize checks a one-time token as step-ca does: a known provisioner
// (issuer and key ID), its signature, time, audience and single use.
func (s *Server) authorize(token, path string) (claims, string, bool) {
	var c claims
	t, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.EdDSA})
	if err != nil || len(t.Headers) != 1 {
		return c, "invalid token", false
	}
	var unverified jwt.Claims
	if err = t.UnsafeClaimsWithoutVerification(&unverified); err != nil {
		return c, "invalid token", false
	}
	s.mu.Lock()
	key, ok := s.provisioners[unverified.Issuer+":"+t.Headers[0].KeyID]
	s.mu.Unlock()
	if !ok {
		return c, "provisioner not found", false
	}
	if err = t.Claims(key, &c); err != nil {
		return c, "invalid token signature", false
	}
	if err = c.ValidateWithLeeway(jwt.Expected{Issuer: unverified.Issuer, AnyAudience: jwt.Audience{"https://" + Name + path}, Time: time.Now()}, time.Minute); err != nil {
		return c, "invalid token: " + err.Error(), false
	}
	if c.Subject == "" || c.ID == "" {
		return c, "token subject and ID are required", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[c.ID] {
		return c, "token already used", false
	}
	s.used[c.ID] = true
	return c, unverified.Issuer, true
}

func (s *Server) sign(w http.ResponseWriter, r *http.Request) {
	if s.unavailable(w) {
		return
	}
	var in struct {
		CSR      string `json:"csr"`
		OTT      string `json:"ott"`
		NotAfter string `json:"notAfter"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "invalid request")
		return
	}
	c, msg, ok := s.authorize(in.OTT, "/1.0/sign")
	if !ok {
		fail(w, 401, msg)
		return
	}
	block, _ := pem.Decode([]byte(in.CSR))
	if block == nil {
		fail(w, 400, "missing csr")
		return
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		fail(w, 400, "invalid csr")
		return
	}
	if csr.Subject.CommonName != "" && csr.Subject.CommonName != c.Subject {
		fail(w, 403, "certificate request does not contain the valid common name")
		return
	}
	life := 24 * time.Hour
	if d, err := time.ParseDuration(in.NotAfter); err == nil {
		life = d
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	leaf := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: c.Subject}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, san := range c.SANs {
		if u, err := url.Parse(san); err == nil && u.Scheme != "" {
			leaf.URIs = append(leaf.URIs, u)
		} else {
			leaf.DNSNames = append(leaf.DNSNames, san)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, s.Intermediate, csr.PublicKey, s.intermediateKey)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	s.mu.Lock()
	s.Signed++
	s.mu.Unlock()
	crt := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	_ = json.NewEncoder(w).Encode(map[string]any{"crt": crt, "ca": s.IntermediatePEM(), "certChain": []string{crt, s.IntermediatePEM()}})
}

func (s *Server) sshSign(w http.ResponseWriter, r *http.Request) {
	if s.unavailable(w) {
		return
	}
	var in struct {
		PublicKey   []byte   `json:"publicKey"`
		OTT         string   `json:"ott"`
		CertType    string   `json:"certType"`
		KeyID       string   `json:"keyID"`
		Principals  []string `json:"principals"`
		ValidBefore string   `json:"validBefore"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		fail(w, 400, "invalid request")
		return
	}
	c, msg, ok := s.authorize(in.OTT, "/1.0/ssh/sign")
	if !ok {
		fail(w, 401, msg)
		return
	}
	if c.Step == nil || c.Step.SSH == nil {
		fail(w, 401, "jwk token must be an SSH provisioning token")
		return
	}
	if in.KeyID != c.Subject || in.CertType != c.Step.SSH.CertType || strings.Join(in.Principals, ",") != strings.Join(c.Step.SSH.Principals, ",") {
		fail(w, 403, "ssh certificate options do not match the token")
		return
	}
	pub, err := ssh.ParsePublicKey(in.PublicKey)
	if err != nil {
		fail(w, 400, "invalid public key")
		return
	}
	life, err := time.ParseDuration(in.ValidBefore)
	if err != nil {
		life = 5 * time.Minute
	}
	cert := &ssh.Certificate{Key: pub, KeyId: in.KeyID, ValidPrincipals: in.Principals, ValidAfter: uint64(time.Now().Add(-time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(life).Unix())}
	signer := s.HostCA
	cert.CertType = ssh.HostCert
	if in.CertType == "user" {
		signer, cert.CertType = s.UserCA, ssh.UserCert
		cert.Permissions = ssh.Permissions{Extensions: map[string]string{"permit-pty": ""}, CriticalOptions: map[string]string{"source-address": "127.0.0.1/32,::1/128"}}
	}
	if err = cert.SignCert(rand.Reader, signer); err != nil {
		fail(w, 500, err.Error())
		return
	}
	s.mu.Lock()
	s.Signed++
	s.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]string{"crt": base64.StdEncoding.EncodeToString(cert.Marshal())})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if s.unavailable(w) {
		return
	}
	var in struct {
		Serial     string `json:"serial"`
		OTT        string `json:"ott"`
		ReasonCode int    `json:"reasonCode"`
		Passive    bool   `json:"passive"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || !in.Passive {
		fail(w, 400, "invalid request")
		return
	}
	c, msg, ok := s.authorize(in.OTT, "/1.0/revoke")
	if !ok {
		fail(w, 401, msg)
		return
	}
	if c.Subject != in.Serial {
		fail(w, 401, "token subject must be the serial")
		return
	}
	s.mu.Lock()
	s.Revoked[in.Serial] = in.ReasonCode
	s.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
