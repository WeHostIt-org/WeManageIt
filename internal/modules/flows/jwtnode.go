package flows

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

func init() { registerNode(jwtNode{}) }

// jwtNode signs, verifies and decodes JSON Web Tokens. Its key is a JWT
// Key Credential (Credentials v2), opened in Core for the run's user: the
// secret or private key never reaches parameters, items or logs, and the
// run hides it in its records. A token is verified only with the
// Credential's own algorithm, so a token cannot choose a weaker one.
type jwtNode struct{}

var jwtOperations = []string{"sign", "verify", "decode"}

func (jwtNode) Spec() NodeSpec {
	sign, verify := show("operation", "sign"), show("operation", "verify")
	return NodeSpec{Type: "core.jwt", Version: 1, Title: "JWT", Group: "data", Mode: "once", Icon: "key-square", Docs: "flow-nodes/jwt.md",
		Description: "Signs, verifies or decodes a JSON Web Token with a JWT Key Credential: HS, RS, PS, ES or EdDSA.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "JWT Key", Types: []string{"jwt_key"}}},
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: jwtOperations, Default: "sign", Required: true, Choices: []Choice{
				{Value: "sign", Label: "Sign"}, {Value: "verify", Label: "Verify"}, {Value: "decode", Label: "Decode without verifying"}}},
			{Name: "claims", Label: "Claims", Type: "object", ShowWhen: sign,
				Description: "The token's own claims, as JSON. Expressions work in its values."},
			{Name: "issuer", Label: "Issuer (iss)", Type: "string", ShowWhen: show("operation", []string{"sign", "verify"}),
				Description: "When verifying, the token must have this issuer."},
			{Name: "subject", Label: "Subject (sub)", Type: "string", ShowWhen: sign},
			{Name: "audience", Label: "Audience (aud)", Type: "string", ShowWhen: show("operation", []string{"sign", "verify"}),
				Description: "When verifying, the token must be for this audience."},
			{Name: "expiresIn", Label: "Expires in (seconds)", Type: "number", Default: 3600, ShowWhen: sign, Description: "0 leaves exp out."},
			{Name: "issuedAt", Label: "Add issued at (iat)", Type: "boolean", Default: true, ShowWhen: sign},
			{Name: "jwtId", Label: "Add a unique ID (jti)", Type: "boolean", Default: false, ShowWhen: sign},
			{Name: "tokenField", Label: "Put the token in", Type: "string", Default: "token", ShowWhen: sign},
			{Name: "token", Label: "Token", Type: "string", Default: "{{ $json.token }}", ShowWhen: show("operation", []string{"verify", "decode"}),
				Description: "A leading Bearer is ignored."},
			{Name: "leeway", Label: "Clock leeway (seconds)", Type: "number", Default: 60, ShowWhen: verify},
			{Name: "requireExpiry", Label: "Require an expiry", Type: "boolean", Default: false, ShowWhen: verify},
			{Name: "onInvalid", Label: "When a token is invalid", Type: "options", Options: []string{"error", "output"}, Default: "error", ShowWhen: verify,
				Choices: []Choice{{Value: "error", Label: "Fail the node"}, {Value: "output", Label: "Pass it on with valid false"}}},
			{Name: "outputField", Label: "Put the claims in", Type: "string", Default: "payload", ShowWhen: show("operation", []string{"verify", "decode"})},
			{Name: "includeHeader", Label: "Include the header", Type: "boolean", Default: false, ShowWhen: show("operation", []string{"verify", "decode"})},
		}}
}
func (jwtNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (jwtNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "sign")
	checkOption(n, "operation", jwtOperations, problem)
	checkOption(n, "onInvalid", []string{"error", "output"}, problem)
	if op != "decode" && credentialRef(n, "credential") == "" {
		problem("choose a JWT Key Credential")
	}
	if v, ok := n.Parameters["claims"]; ok && v != nil && op == "sign" {
		if _, isObj := v.(map[string]any); !isObj {
			if s, isStr := v.(string); !isStr || !strings.Contains(s, "{{") {
				problem("give the claims as a JSON object")
			}
		}
	}
	if v, ok := n.Parameters["expiresIn"].(float64); ok && (v < 0 || v > 10*365*86400) {
		problem("expires in is 0 to ten years, in seconds")
	}
}

// jwtKey is a JWT Key Credential's key, opened.
type jwtKey struct {
	alg    jose.SignatureAlgorithm
	sign   any
	verify any
	kid    string
}

func (c *NodeCall) jwtKey(ctx context.Context) (jwtKey, error) {
	res, _, err := c.Resource(ctx, "credential", "jwt_key")
	if err != nil {
		return jwtKey{}, err
	}
	secret, private := str(res.Values["secret"]), str(res.Values["privateKey"])
	c.r.addSecret(secret, private)
	k, err := parseJWTKey(str(res.Values["algorithm"]), secret, private, str(res.Values["publicKey"]))
	if err != nil {
		return jwtKey{}, fmt.Errorf("Credential %s: %w", res.Name, scrubSecrets(err, secret, private))
	}
	k.kid = str(res.Values["keyId"])
	return k, nil
}

// parseJWTKey opens a JWT key's material for its algorithm.
func parseJWTKey(alg, secret, private, public string) (jwtKey, error) {
	k := jwtKey{alg: jose.SignatureAlgorithm(orName(alg, "HS256"))}
	switch {
	case strings.HasPrefix(string(k.alg), "HS"):
		if k.alg != jose.HS256 && k.alg != jose.HS384 && k.alg != jose.HS512 {
			return k, fmt.Errorf("%s is not a JWT algorithm", alg)
		}
		if len(secret) < 32 {
			return k, errors.New("an HS key needs a secret of at least 32 bytes")
		}
		k.sign, k.verify = []byte(secret), []byte(secret)
		return k, nil
	case k.alg == jose.RS256 || k.alg == jose.RS384 || k.alg == jose.RS512 || k.alg == jose.PS256 || k.alg == jose.PS384 || k.alg == jose.PS512,
		k.alg == jose.ES256 || k.alg == jose.ES384 || k.alg == jose.ES512, k.alg == jose.EdDSA:
	default:
		return k, fmt.Errorf("%s is not a JWT algorithm", alg)
	}
	if strings.TrimSpace(private) != "" {
		pk, err := parsePrivateKey(private)
		if err != nil {
			return k, err
		}
		k.sign = pk
		k.verify = pk.(crypto.Signer).Public()
	}
	if strings.TrimSpace(public) != "" {
		pub, err := parsePublicKey(public)
		if err != nil {
			return k, err
		}
		k.verify = pub
	}
	if k.verify == nil {
		return k, errors.New("give a private key to sign, or a public key to verify")
	}
	if !keyFits(k.alg, k.verify) {
		return k, fmt.Errorf("the key is not one for %s", k.alg)
	}
	return k, nil
}

func keyFits(alg jose.SignatureAlgorithm, pub any) bool {
	switch p := pub.(type) {
	case *rsa.PublicKey:
		return strings.HasPrefix(string(alg), "RS") || strings.HasPrefix(string(alg), "PS")
	case *ecdsa.PublicKey:
		bits := map[jose.SignatureAlgorithm]int{jose.ES256: 256, jose.ES384: 384, jose.ES512: 521}[alg]
		return bits != 0 && p.Curve.Params().BitSize == bits
	case ed25519.PublicKey:
		return alg == jose.EdDSA
	}
	return false
}

func parsePrivateKey(s string) (any, error) {
	b, _ := pem.Decode([]byte(strings.TrimSpace(s)))
	if b == nil {
		return nil, errors.New("the private key is not PEM")
	}
	if k, err := x509.ParsePKCS8PrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("the private key is not PKCS #8, PKCS #1 or SEC 1")
}

func parsePublicKey(s string) (any, error) {
	b, _ := pem.Decode([]byte(strings.TrimSpace(s)))
	if b == nil {
		return nil, errors.New("the public key is not PEM")
	}
	if b.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, fmt.Errorf("the certificate does not parse: %w", err)
		}
		return cert.PublicKey, nil
	}
	if k, err := x509.ParsePKIXPublicKey(b.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PublicKey(b.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("the public key is not PKIX, PKCS #1 or a certificate")
}

func (jwtNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	op := optionOr(c.Node, "operation", "sign")
	var key jwtKey
	if op != "decode" {
		var err error
		if key, err = c.jwtKey(ctx); err != nil {
			return nil, err
		}
	}
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		o := cloneItem(it)
		o.PairedItem = []Pair{{Item: i}}
		switch op {
		case "sign":
			tok, err := signJWT(key, p, time.Now())
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			setField(o.JSON, orName(str(p["tokenField"]), "token"), tok, true)
		case "verify":
			claims, header, err := verifyJWT(key, p, time.Now())
			field := orName(str(p["outputField"]), "payload")
			if err != nil {
				if str(p["onInvalid"]) != "output" {
					return nil, fmt.Errorf("item %d: the token is not valid: %w", i, err)
				}
				o.JSON["valid"] = false
				o.JSON["error"] = err.Error()
				out = append(out, o)
				continue
			}
			o.JSON["valid"] = true
			setField(o.JSON, field, claims, true)
			if boolOf(p["includeHeader"], false) {
				o.JSON["header"] = header
			}
		default:
			claims, header, err := decodeJWT(str(p["token"]))
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			o.JSON["verified"] = false
			setField(o.JSON, orName(str(p["outputField"]), "payload"), claims, true)
			if boolOf(p["includeHeader"], false) {
				o.JSON["header"] = header
			}
		}
		out = append(out, o)
	}
	return one(out), nil
}

// signJWT signs the parameters' claims with key.
func signJWT(key jwtKey, p map[string]any, now time.Time) (string, error) {
	if key.sign == nil {
		return "", errors.New("the JWT Key has no secret or private key to sign with")
	}
	claims := map[string]any{}
	switch c := p["claims"].(type) {
	case map[string]any:
		for k, v := range c {
			claims[k] = v
		}
	case nil:
	case string:
		if strings.TrimSpace(c) != "" {
			return "", errors.New("the claims are not a JSON object")
		}
	default:
		return "", errors.New("the claims are not a JSON object")
	}
	for k, name := range map[string]string{"issuer": "iss", "subject": "sub", "audience": "aud"} {
		if v := strings.TrimSpace(str(p[k])); v != "" {
			claims[name] = v
		}
	}
	if boolOf(p["issuedAt"], true) {
		claims["iat"] = now.Unix()
	}
	exp := 3600.0
	if v, ok := num(p["expiresIn"]); ok {
		exp = v
	}
	if exp > 0 {
		claims["exp"] = now.Add(time.Duration(exp) * time.Second).Unix()
	}
	if boolOf(p["jwtId"], false) {
		claims["jti"] = uuid.NewString()
	}
	opts := (&jose.SignerOptions{}).WithType("JWT")
	if key.kid != "" {
		opts = opts.WithHeader(jose.HeaderKey("kid"), key.kid)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: key.alg, Key: key.sign}, opts)
	if err != nil {
		return "", fmt.Errorf("the key does not sign: %w", err)
	}
	return jwt.Signed(signer).Claims(claims).Serialize()
}

func bareToken(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	return s
}

// verifyJWT checks a token's signature with key's algorithm alone, then
// its times, issuer and audience.
func verifyJWT(key jwtKey, p map[string]any, now time.Time) (map[string]any, map[string]any, error) {
	tok, err := jwt.ParseSigned(bareToken(str(p["token"])), []jose.SignatureAlgorithm{key.alg})
	if err != nil {
		return nil, nil, fmt.Errorf("it does not parse as a %s token: %w", key.alg, err)
	}
	claims := map[string]any{}
	var std jwt.Claims
	if err := tok.Claims(key.verify, &claims, &std); err != nil {
		return nil, nil, errors.New("its signature does not match the key")
	}
	leeway := 60.0
	if v, ok := num(p["leeway"]); ok && v >= 0 {
		leeway = v
	}
	exp := jwt.Expected{Issuer: strings.TrimSpace(str(p["issuer"])), Time: now}
	if a := strings.TrimSpace(str(p["audience"])); a != "" {
		exp.AnyAudience = jwt.Audience{a}
	}
	if err := std.ValidateWithLeeway(exp, time.Duration(leeway)*time.Second); err != nil {
		return nil, nil, err
	}
	if boolOf(p["requireExpiry"], false) && std.Expiry == nil {
		return nil, nil, errors.New("it has no expiry (exp)")
	}
	return claims, jwtHeader(tok.Headers), nil
}

// decodeJWT reads a token's claims and header without checking them.
func decodeJWT(s string) (map[string]any, map[string]any, error) {
	tok, err := jwt.ParseSigned(bareToken(s), []jose.SignatureAlgorithm{jose.HS256, jose.HS384, jose.HS512, jose.RS256, jose.RS384, jose.RS512,
		jose.PS256, jose.PS384, jose.PS512, jose.ES256, jose.ES384, jose.ES512, jose.EdDSA})
	if err != nil {
		return nil, nil, fmt.Errorf("the token does not parse: %w", err)
	}
	claims := map[string]any{}
	if err := tok.UnsafeClaimsWithoutVerification(&claims); err != nil {
		return nil, nil, fmt.Errorf("the token's claims are not JSON: %w", err)
	}
	return claims, jwtHeader(tok.Headers), nil
}

func jwtHeader(h []jose.Header) map[string]any {
	out := map[string]any{}
	if len(h) == 0 {
		return out
	}
	out["alg"] = h[0].Algorithm
	if h[0].KeyID != "" {
		out["kid"] = h[0].KeyID
	}
	for k, v := range h[0].ExtraHeaders {
		out[string(k)] = v
	}
	return out
}
