package winagent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// codePrefix starts a setup code and names its format.
const codePrefix = "WMI1-"

// Code is what Connect Environment gives for the MSI: Core's address, the
// single-use onboarding key, the fingerprint of Core's own authority when
// Windows does not trust Core's certificate, and the installer's options.
type Code struct {
	Core    string   `json:"c"`
	Key     string   `json:"k"`
	Anchor  string   `json:"a,omitempty"`
	Options []string `json:"o,omitempty"`
}

// String is the code people copy: letters, digits, - and _ only, so it
// needs no quotes anywhere.
func (c Code) String() string {
	raw, _ := json.Marshal(c)
	return codePrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// ParseCode reads a code, also with the line breaks and spaces that copying
// can add.
func ParseCode(s string) (Code, error) {
	var c Code
	s = strings.Join(strings.Fields(s), "")
	body, ok := strings.CutPrefix(s, codePrefix)
	if !ok {
		return c, errors.New("that is not a code from Connect Environment: those start with " + codePrefix)
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Core == "" || c.Key == "" {
		return Code{}, errors.New("the code is not complete. Copy it again")
	}
	return c, nil
}

// newer says whether version a is newer than b. A development build has no
// number, so it counts as newer than everything but itself.
func newer(a, b string) bool {
	x, y := numbers(a), numbers(b)
	if x == nil || y == nil {
		return a != b
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func numbers(v string) []int {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}
