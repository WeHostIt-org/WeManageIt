package ingest

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"wemanageit/internal/telemetry/model"
)

// RelabelConfig is one Prometheus relabel_config.
//
// Defaults follow Prometheus: an empty Separator is ";", an empty Regex is
// "(.*)" and an empty Action is "replace". Replacement has no implicit
// default in Go (an empty replacement is meaningful: it removes the target
// label); UnmarshalJSON fills "$1" when the key is absent, as Prometheus
// does for YAML. Use DefaultReplacement in Go literals.
type RelabelConfig struct {
	SourceLabels []string `json:"source_labels,omitempty"`
	Separator    string   `json:"separator,omitempty"`
	Regex        string   `json:"regex,omitempty"`
	Modulus      uint64   `json:"modulus,omitempty"`
	TargetLabel  string   `json:"target_label,omitempty"`
	Replacement  string   `json:"replacement"`
	Action       string   `json:"action,omitempty"`
}

// DefaultReplacement is Prometheus' default replacement.
const DefaultReplacement = "$1"

// Relabel actions.
const (
	RelabelReplace   = "replace"
	RelabelKeep      = "keep"
	RelabelDrop      = "drop"
	RelabelHashMod   = "hashmod"
	RelabelLabelMap  = "labelmap"
	RelabelLabelDrop = "labeldrop"
	RelabelLabelKeep = "labelkeep"
	RelabelLowercase = "lowercase"
	RelabelUppercase = "uppercase"
	RelabelKeepEqual = "keepequal"
	RelabelDropEqual = "dropequal"
)

// UnmarshalJSON applies Prometheus' defaults for absent keys.
func (c *RelabelConfig) UnmarshalJSON(b []byte) error {
	type plain RelabelConfig
	p := plain{Separator: ";", Regex: "(.*)", Replacement: DefaultReplacement, Action: RelabelReplace}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*c = RelabelConfig(p)
	return nil
}

func (c RelabelConfig) action() string {
	if c.Action == "" {
		return RelabelReplace
	}
	return strings.ToLower(c.Action)
}

func (c RelabelConfig) separator() string {
	if c.Separator == "" {
		return ";"
	}
	return c.Separator
}

var regexCache sync.Map // string -> *regexp.Regexp

func (c RelabelConfig) regexp() (*regexp.Regexp, error) {
	src := c.Regex
	if src == "" {
		src = "(.*)"
	}
	if re, ok := regexCache.Load(src); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile("^(?:" + src + ")$")
	if err != nil {
		return nil, fmt.Errorf("invalid regex %q: %w", src, err)
	}
	regexCache.Store(src, re)
	return re, nil
}

func validLabelName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !validNameChar(r, i == 0, false) {
			return false
		}
	}
	return true
}

var templateRef = regexp.MustCompile(`\$(\{\w+\}|\w+)`)

// ValidateRelabel checks a list of rules, refusing unknown actions, bad
// regexes, missing targets and reserved target labels.
func ValidateRelabel(cfgs []RelabelConfig) error {
	for i, c := range cfgs {
		if err := validateRelabel(c); err != nil {
			return fmt.Errorf("relabel rule %d: %w", i+1, err)
		}
	}
	return nil
}

func validateRelabel(c RelabelConfig) error {
	if _, err := c.regexp(); err != nil {
		return err
	}
	act := c.action()
	switch act {
	case RelabelReplace, RelabelHashMod, RelabelLowercase, RelabelUppercase, RelabelKeepEqual, RelabelDropEqual:
		if c.TargetLabel == "" {
			return fmt.Errorf("%s needs target_label", act)
		}
		if model.Reserved(c.TargetLabel) {
			return fmt.Errorf("target_label %q is reserved", c.TargetLabel)
		}
		if act == RelabelReplace {
			// A templated target may only be checked at run time.
			if !templateRef.MatchString(c.TargetLabel) && !validLabelName(c.TargetLabel) {
				return fmt.Errorf("invalid target_label %q", c.TargetLabel)
			}
		} else if !validLabelName(c.TargetLabel) {
			return fmt.Errorf("invalid target_label %q", c.TargetLabel)
		}
		if act == RelabelHashMod && c.Modulus == 0 {
			return fmt.Errorf("hashmod needs a modulus")
		}
	case RelabelKeep, RelabelDrop:
	case RelabelLabelMap:
		if model.Reserved(c.Replacement) {
			return fmt.Errorf("labelmap replacement %q is reserved", c.Replacement)
		}
	case RelabelLabelDrop, RelabelLabelKeep:
		if len(c.SourceLabels) > 0 || c.TargetLabel != "" {
			return fmt.Errorf("%s takes only a regex", act)
		}
	default:
		return fmt.Errorf("unknown action %q", c.Action)
	}
	return nil
}

// Relabel applies rules in order. keep is false when a rule dropped the
// set. Invalid rules (see ValidateRelabel) are skipped, and no rule ever
// sets a reserved label.
func Relabel(ls model.Labels, cfgs []RelabelConfig) (model.Labels, bool) {
	if len(cfgs) == 0 {
		return ls, true
	}
	m := ls.Map()
	for _, c := range cfgs {
		if validateRelabel(c) != nil {
			continue
		}
		if !relabelOne(m, c) {
			return nil, false
		}
	}
	return model.FromMap(m), true
}

func relabelOne(m map[string]string, c RelabelConfig) bool {
	re, _ := c.regexp()
	vals := make([]string, len(c.SourceLabels))
	for i, n := range c.SourceLabels {
		vals[i] = m[n]
	}
	val := strings.Join(vals, c.separator())
	set := func(name, v string) {
		if model.Reserved(name) {
			return
		}
		if v == "" {
			delete(m, name)
		} else {
			m[name] = v
		}
	}
	switch c.action() {
	case RelabelDrop:
		return !re.MatchString(val)
	case RelabelKeep:
		return re.MatchString(val)
	case RelabelDropEqual:
		return m[c.TargetLabel] != val
	case RelabelKeepEqual:
		return m[c.TargetLabel] == val
	case RelabelReplace:
		idx := re.FindStringSubmatchIndex(val)
		if idx == nil {
			return true
		}
		target := string(re.ExpandString(nil, c.TargetLabel, val, idx))
		if !validLabelName(target) {
			return true
		}
		set(target, string(re.ExpandString(nil, c.Replacement, val, idx)))
	case RelabelLowercase:
		set(c.TargetLabel, strings.ToLower(val))
	case RelabelUppercase:
		set(c.TargetLabel, strings.ToUpper(val))
	case RelabelHashMod:
		sum := md5.Sum([]byte(val))
		set(c.TargetLabel, strconv.FormatUint(binary.BigEndian.Uint64(sum[8:])%c.Modulus, 10))
	case RelabelLabelMap:
		add := map[string]string{}
		for name, v := range m {
			if re.MatchString(name) {
				add[re.ReplaceAllString(name, c.Replacement)] = v
			}
		}
		for name, v := range add {
			if validLabelName(name) {
				set(name, v)
			}
		}
	case RelabelLabelDrop:
		for name := range m {
			if re.MatchString(name) {
				delete(m, name)
			}
		}
	case RelabelLabelKeep:
		for name := range m {
			if !re.MatchString(name) {
				delete(m, name)
			}
		}
	}
	return true
}
