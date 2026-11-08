package pluginkit

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

func strp(s string) *string { return &s }

func TestCredentialSigningProblems(t *testing.T) {
	fields := []any{secretField("key"), secretField("apiId"), textField("account")}
	with := func(auth ...any) func(map[string]any) { return credWith(fields, nil, auth) }
	unleashed := []any{
		map[string]any{"type": "header", "name": "api-auth-id", "value": "{apiId}"},
		map[string]any{"type": "hmac", "name": "api-auth-signature", "sign": map[string]any{"key": "{key}", "message": "{request.query}"}},
	}
	if p := credProblems(t, with(unleashed...)); p != "" {
		t.Fatalf("unleashed: %s", p)
	}
	ghost := map[string]any{"type": "jwt", "prefix": "Ghost ", "sign": map[string]any{"key": "{key}", "keyEncoding": "hex", "split": ":", "audience": "/admin/"}}
	if p := credProblems(t, with(ghost)); p != "" {
		t.Fatalf("ghost: %s", p)
	}
	for want, auth := range map[string][]any{
		"a signature comes last":         {unleashed[1], unleashed[0]},
		"one signing entry":              {unleashed[1], ghost},
		"sign.message is what is signed": {map[string]any{"type": "hmac", "name": "X-Sig", "sign": map[string]any{"key": "{key}"}}},
		"the request's parts are":        {map[string]any{"type": "hmac", "name": "X-Sig", "sign": map[string]any{"key": "{key}", "message": "{request.cookies}"}}},
		"a secret; it would be sent": {map[string]any{"type": "hmac", "name": "X-Sig", "sign": map[string]any{"key": "{key}", "message": "x",
			"headers": map[string]any{"X-Id": "{apiId}"}}}},
		"sign.algorithm is sha256, sha1, sha512": {map[string]any{"type": "hmac", "name": "X-Sig", "sign": map[string]any{"key": "{key}", "message": "x", "algorithm": "md5"}}},
		"name is the header or query parameter":  {map[string]any{"type": "hmac", "sign": map[string]any{"key": "{key}", "message": "x"}}},
		"which must be a secret field":           {map[string]any{"type": "jwt", "sign": map[string]any{"key": "{account}"}}},
		"Core sets iat and exp":                  {map[string]any{"type": "jwt", "sign": map[string]any{"key": "{key}", "claims": map[string]any{"exp": "1"}}}},
		"is a PEM private key":                   {map[string]any{"type": "jwt", "sign": map[string]any{"key": "{key}", "algorithm": "RS256", "keyEncoding": "hex"}}},
		"sign.ttl is a duration from 1m to 1h":   {map[string]any{"type": "jwt", "sign": map[string]any{"key": "{key}", "ttl": "2h"}}},
		"sign says how to sign each request":     {map[string]any{"type": "jwt"}},
		"sign is for hmac, jwt":                  {map[string]any{"type": "bearer", "token": "{key}", "sign": map[string]any{"key": "{key}"}}},
	} {
		if p := credProblems(t, with(auth...)); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
}

func TestApplyCredentialHMAC(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	values := map[string]string{"key": "unleashed-key", "apiId": "id-1"}
	mac := func(h func() []byte) string { return base64.StdEncoding.EncodeToString(h()) }
	sum := func(msg string) []byte {
		m := hmac.New(sha256.New, []byte("unleashed-key"))
		m.Write([]byte(msg))
		return m.Sum(nil)
	}
	// Unleashed: the query string, base64 HMAC-SHA256, beside the API id.
	req, _ := http.NewRequest("GET", "https://api.unleashedsoftware.com/Customers?customerCode=ACME&pageSize=10", nil)
	err := ApplyCredential(req, []Auth{{Type: "header", Name: "api-auth-id", Value: "{apiId}"},
		{Type: "hmac", Name: "api-auth-signature", Sign: &Signing{Key: "{key}", Message: "{request.query}"}}}, values, Held{Now: now})
	if err != nil || req.Header.Get("api-auth-id") != "id-1" || req.Header.Get("api-auth-signature") != mac(func() []byte { return sum("customerCode=ACME&pageSize=10") }) {
		t.Fatalf("unleashed: %v %v", err, req.Header)
	}
	// A body and timestamp, hex, with the timestamp sent as a header.
	req, _ = http.NewRequest("POST", "https://api.example.com/v1/x", strings.NewReader(`{"a":"{key}"}`))
	err = ApplyCredential(req, []Auth{{Type: "hmac", Name: "X-Signature", Prefix: strp("v1="), Sign: &Signing{Key: "{key}", Encoding: "hex",
		Message: "{request.method}\n{request.path}\n{request.timestamp}\n{request.body}", Headers: map[string]string{"X-Timestamp": "{request.timestamp}"}}}}, values, Held{Now: now})
	want := "v1=" + hex.EncodeToString(sum("POST\n/v1/x\n1800000000\n"+`{"a":"{key}"}`))
	if err != nil || req.Header.Get("X-Signature") != want || req.Header.Get("X-Timestamp") != "1800000000" {
		t.Fatalf("body: %v %v (a body's {key} stays as it is)", err, req.Header)
	}
	if b, _ := ReadBody(req); string(b) != `{"a":"{key}"}` {
		t.Fatalf("the body is sent as it was: %s", b)
	}
	// SHA-1 into a query parameter, with a base64 key.
	req, _ = http.NewRequest("GET", "https://api.example.com/v1?b=2", nil)
	k64 := map[string]string{"key": base64.StdEncoding.EncodeToString([]byte("raw-key"))}
	if err = ApplyCredential(req, []Auth{{Type: "hmac", In: "query", Name: "sig", Sign: &Signing{Algorithm: "sha1", Key: "{key}", KeyEncoding: "base64",
		Message: "{request.query}", Encoding: "base64url"}}}, k64, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	m1 := hmac.New(sha1.New, []byte("raw-key"))
	m1.Write([]byte("b=2"))
	if req.URL.Query().Get("sig") != base64.RawURLEncoding.EncodeToString(m1.Sum(nil)) || req.URL.Query().Get("b") != "2" {
		t.Fatalf("sha1: %s", req.URL)
	}
	if ApplyCredential(req, []Auth{{Type: "hmac", Name: "s", Sign: &Signing{Key: "{key}", KeyEncoding: "hex", Message: "x"}}}, map[string]string{"key": "zz"}, Held{}) == nil {
		t.Fatal("a key that is not hex")
	}
}

// verifyJWT checks a compact token with key and returns its header and
// claims.
func verifyJWT(t *testing.T, token string, alg jose.SignatureAlgorithm, key any) (jose.Header, map[string]any) {
	t.Helper()
	jws, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{alg})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	payload, err := jws.Verify(key)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	claims := map[string]any{}
	json.Unmarshal(payload, &claims)
	return jws.Signatures[0].Header, claims
}

func TestApplyCredentialJWT(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	// Ghost's Admin API: "id:hexsecret", HS256, kid, aud /admin/, 5 minutes.
	secret := strings.Repeat("ab", 32)
	req, _ := http.NewRequest("GET", "https://blog.example.com/ghost/api/admin/posts/", nil)
	err := ApplyCredential(req, []Auth{{Type: "jwt", Prefix: strp("Ghost "), Sign: &Signing{Key: "{key}", KeyEncoding: "hex", Split: ":", Audience: "/admin/"}}},
		map[string]string{"key": "65f1a2:" + secret}, Held{Now: now})
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Ghost ")
	if err != nil || !ok {
		t.Fatalf("ghost: %v %q", err, req.Header.Get("Authorization"))
	}
	raw, _ := hex.DecodeString(secret)
	h, claims := verifyJWT(t, token, jose.HS256, raw)
	if h.KeyID != "65f1a2" || claims["aud"] != "/admin/" || claims["iat"] != float64(now.Unix()) || claims["exp"] != float64(now.Unix()+300) {
		t.Fatalf("ghost token: %+v %v", h, claims)
	}
	if ApplyCredential(req, []Auth{{Type: "jwt", Sign: &Signing{Key: "{key}", Split: ":"}}}, map[string]string{"key": "no-separator"}, Held{}) == nil {
		t.Fatal("a key without its separator")
	}

	// RS256 and ES256 from PEM keys, as Bearer tokens with claims.
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	rpem := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rk)})
	req, _ = http.NewRequest("GET", "https://api.example.com/x", nil)
	err = ApplyCredential(req, []Auth{{Type: "jwt", Sign: &Signing{Algorithm: "RS256", Key: "{key}", Issuer: "{account}", Claims: map[string]string{"scope": "read"}, TTL: "1h"}}},
		map[string]string{"key": string(rpem), "account": "acme"}, Held{Now: now})
	token, _ = strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if err != nil {
		t.Fatal(err)
	}
	if _, claims = verifyJWT(t, token, jose.RS256, &rk.PublicKey); claims["iss"] != "acme" || claims["scope"] != "read" || claims["exp"] != float64(now.Unix()+3600) {
		t.Fatalf("rs256 claims %v", claims)
	}
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(ek)
	req, _ = http.NewRequest("GET", "https://api.example.com/x", nil)
	if err = ApplyCredential(req, []Auth{{Type: "jwt", Name: "X-Token", Sign: &Signing{Algorithm: "ES256", Key: "{key}"}}},
		map[string]string{"key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	verifyJWT(t, req.Header.Get("X-Token"), jose.ES256, &ek.PublicKey)
	err = ApplyCredential(req, []Auth{{Type: "jwt", Sign: &Signing{Algorithm: "RS256", Key: "{key}"}}}, map[string]string{"key": "not a pem secret-value"}, Held{})
	if err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("a bad key: %v", err)
	}
}
