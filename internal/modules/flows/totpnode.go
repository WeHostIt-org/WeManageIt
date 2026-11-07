package flows

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"strings"
	"time"
)

func init() { registerNode(totpNode{}) }

// totpNode makes and checks time-based one-time passwords (RFC 6238) from
// a TOTP Secret Credential, for signing in to appliances and services
// that ask for a second factor. The secret never reaches items or logs.
type totpNode struct{}

var totpOperations = []string{"generate", "verify"}

func (totpNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.totp", Version: 1, Title: "TOTP", Group: "data", Mode: "once", Icon: "timer", Docs: "flow-nodes/totp.md",
		Description: "Makes or checks a time-based one-time password from a TOTP Secret Credential.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "TOTP Secret", Types: []string{"totp"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: totpOperations, Default: "generate", Required: true,
				Choices: []Choice{{Value: "generate", Label: "Generate a code"}, {Value: "verify", Label: "Check a code"}}},
			{Name: "code", Label: "Code", Type: "string", Default: "{{ $json.code }}", ShowWhen: show("operation", "verify")},
			{Name: "window", Label: "Steps either side", Type: "number", Default: 1, ShowWhen: show("operation", "verify"),
				Description: "How many periods before and after now a code may come from, for clocks that drift; 0 to 5."},
			{Name: "outputField", Label: "Put the result in", Type: "string", Default: "totp"},
		}}
}
func (totpNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (totpNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "operation", totpOperations, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose a TOTP Secret Credential")
	}
	if v, ok := n.Parameters["window"].(float64); ok && (v < 0 || v > 5) {
		problem("check 0 to 5 steps either side")
	}
}

// totpKey is a TOTP Secret Credential, opened.
type totpKey struct {
	secret []byte
	alg    func() hash.Hash
	digits int
	period int64
	label  string
}

func parseTOTPKey(v map[string]any) (totpKey, error) {
	clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(str(v["secret"])))
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(clean, "="))
	if err != nil || len(secret) == 0 {
		return totpKey{}, errors.New("the secret is not Base32")
	}
	k := totpKey{secret: secret, alg: sha1.New, digits: 6, period: 30, label: str(v["label"])}
	switch strings.ToUpper(str(v["algorithm"])) {
	case "SHA256":
		k.alg = sha256.New
	case "SHA512":
		k.alg = sha512.New
	}
	if d, ok := num(v["digits"]); ok && (d == 6 || d == 8) {
		k.digits = int(d)
	}
	if p, ok := num(v["period"]); ok && p >= 1 && p <= 600 {
		k.period = int64(p)
	}
	return k, nil
}

// code is the password for a time step (RFC 4226's HOTP of the step).
func (k totpKey) code(step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(k.alg, k.secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", k.digits, bin%uint32(math.Pow10(k.digits)))
}

func (totpNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	res, _, err := c.Resource(ctx, "credential", "totp")
	if err != nil {
		return nil, err
	}
	c.r.addSecret(str(res.Values["secret"]))
	key, err := parseTOTPKey(res.Values)
	if err != nil {
		return nil, fmt.Errorf("Credential %s: %w", res.Name, err)
	}
	op := optionOr(c.Node, "operation", "generate")
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		now := time.Now().Unix()
		step := now / key.period
		var v map[string]any
		if op == "verify" {
			window := 1
			if w, ok := num(p["window"]); ok {
				window = min(max(int(w), 0), 5)
			}
			given := strings.ReplaceAll(strings.TrimSpace(str(p["code"])), " ", "")
			valid := false
			for d := -window; d <= window; d++ {
				// Every step is compared, in constant time.
				if subtle.ConstantTimeCompare([]byte(key.code(step+int64(d))), []byte(given)) == 1 {
					valid = true
				}
			}
			v = map[string]any{"valid": valid}
		} else {
			v = map[string]any{"code": key.code(step), "secondsRemaining": key.period - now%key.period,
				"expiresAt": time.Unix((step+1)*key.period, 0).UTC().Format(time.RFC3339)}
			if key.label != "" {
				v["label"] = key.label
			}
		}
		o := cloneItem(it)
		setField(o.JSON, orName(str(p["outputField"]), "totp"), v, true)
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}
