package flows

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"math/big"
	"slices"

	"github.com/google/uuid"
)

func init() { registerNode(cryptoNode{}) }

// cryptoNode hashes, signs with HMAC and generates random values. An HMAC
// key is a parameter (Credentials never give their secrets to nodes), so
// the run masks it like a secret.
type cryptoNode struct{}

var (
	cryptoActions    = []string{"hash", "hmac", "generate"}
	cryptoAlgorithms = []string{"md5", "sha1", "sha256", "sha384", "sha512", "sha3-256", "sha3-512"}
	cryptoEncodings  = []string{"hex", "base64", "base64url"}
	cryptoGenerate   = []string{"uuid", "uuidv7", "hex", "base64", "numeric"}
)

func (cryptoNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.crypto", Version: 1, Title: "Crypto", Group: "data", Mode: "once", Icon: "key-round", Docs: "flow-nodes/crypto.md",
		Description: "Hashes a value, signs it with an HMAC key, or generates a random value.",
		Parameters: []ParamSpec{
			{Name: "action", Label: "Action", Type: "options", Options: cryptoActions, Default: "hash", Required: true},
			{Name: "value", Label: "Value", Type: "string", ShowWhen: show("action", []string{"hash", "hmac"}), Description: "The text to hash or sign, such as {{ $json.body }}."},
			{Name: "algorithm", Label: "Algorithm", Type: "options", Options: cryptoAlgorithms, Default: "sha256", ShowWhen: show("action", []string{"hash", "hmac"})},
			{Name: "key", Label: "Key", Type: "password", ShowWhen: show("action", "hmac"), Description: "The HMAC key. It is hidden in the run's records."},
			{Name: "encoding", Label: "Encoding", Type: "options", Options: cryptoEncodings, Default: "hex", ShowWhen: show("action", []string{"hash", "hmac"})},
			{Name: "generate", Label: "Generate", Type: "options", Options: cryptoGenerate, Default: "uuid", ShowWhen: show("action", "generate")},
			{Name: "length", Label: "Length", Type: "number", Default: 32, ShowWhen: show("generate", []string{"hex", "base64", "numeric"}), Description: "Random bytes for hex and base64, digits for numeric; 1 to 1024."},
			{Name: "outputField", Label: "Output field", Type: "string", Default: "data"},
		}}
}
func (cryptoNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cryptoNode) Check(n *Node, problem func(string, ...any)) {
	act := optionOr(n, "action", "hash")
	if !slices.Contains(cryptoActions, act) {
		problem("hash, sign with HMAC or generate")
	}
	checkOption(n, "algorithm", cryptoAlgorithms, problem)
	checkOption(n, "encoding", cryptoEncodings, problem)
	checkOption(n, "generate", cryptoGenerate, problem)
	if l, ok := n.Parameters["length"].(float64); ok && (l < 1 || l > 1024) {
		problem("generate 1 to 1024 bytes or digits")
	}
	if act == "hmac" && paramString(n, "key") == "" {
		problem("give the HMAC key")
	}
}

func hasher(alg string) func() hash.Hash {
	switch alg {
	case "md5":
		return md5.New
	case "sha1":
		return sha1.New
	case "sha384":
		return sha512.New384
	case "sha512":
		return sha512.New
	case "sha3-256":
		return func() hash.Hash { return sha3.New256() }
	case "sha3-512":
		return func() hash.Hash { return sha3.New512() }
	}
	return sha256.New
}

func encode(b []byte, enc string) string {
	switch enc {
	case "base64":
		return base64.StdEncoding.EncodeToString(b)
	case "base64url":
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return hex.EncodeToString(b)
}

func generate(kind string, length int) (string, error) {
	switch kind {
	case "uuid":
		return uuid.NewString(), nil
	case "uuidv7":
		u, err := uuid.NewV7()
		return u.String(), err
	case "numeric":
		out := make([]byte, length)
		for i := range out {
			d, err := rand.Int(rand.Reader, big.NewInt(10))
			if err != nil {
				return "", err
			}
			out[i] = byte('0' + d.Int64())
		}
		return string(out), nil
	}
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	if kind == "base64" {
		return base64.StdEncoding.EncodeToString(b), nil
	}
	return hex.EncodeToString(b), nil
}

func (cryptoNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	act := optionOr(c.Node, "action", "hash")
	field := optionOr(c.Node, "outputField", "data")
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		var v string
		switch act {
		case "generate":
			length := 32
			if l, ok := num(p["length"]); ok {
				length = min(max(int(l), 1), 1024)
			}
			if v, err = generate(optionOr(c.Node, "generate", "uuid"), length); err != nil {
				return nil, err
			}
		case "hmac":
			key := str(p["key"])
			c.r.addSecret(key)
			mac := hmac.New(hasher(str(p["algorithm"])), []byte(key))
			mac.Write([]byte(str(p["value"])))
			v = encode(mac.Sum(nil), str(p["encoding"]))
		default:
			h := hasher(str(p["algorithm"]))()
			h.Write([]byte(str(p["value"])))
			v = encode(h.Sum(nil), str(p["encoding"]))
		}
		o := cloneItem(it)
		setField(o.JSON, field, v, true)
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}
