package iac

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ResourceChange is one resource in a plan's diff, with every sensitive
// value replaced.
type ResourceChange struct {
	Address   string   `json:"address"`
	Module    string   `json:"module,omitempty"`
	Type      string   `json:"type"`
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	Actions   []string `json:"actions"`
	Action    string   `json:"action"`
	Importing bool     `json:"importing,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Before    any      `json:"before"`
	After     any      `json:"after"`
	// Cut lists the values (as before.path or after.path) replaced because
	// they were too large or held a secret: a policy sees that they are
	// not given in full.
	Cut []string `json:"cut,omitempty"`
	// Operations are a Pulumi resource's planned steps, every one; Options
	// the resource options that change what an update may do (aliases,
	// protect, retainOnDelete, deleteBeforeReplace); Unknown says some
	// inputs are decided only at apply.
	Operations []string `json:"operations,omitempty"`
	Options    []string `json:"options,omitempty"`
	Unknown    bool     `json:"unknown,omitempty"`
}

// OutputChange is one root output in a plan.
type OutputChange struct {
	Name      string   `json:"name"`
	Action    string   `json:"action"`
	Sensitive bool     `json:"sensitive"`
	After     any      `json:"after"`
	Cut       []string `json:"cut,omitempty"`
}

// Diff is what Core keeps of a plan: counts and masked changes, never the
// plan's variables, configuration or prior state.
type Diff struct {
	Summary   Summary          `json:"summary"`
	Changes   []ResourceChange `json:"changes"`
	Outputs   []OutputChange   `json:"outputs"`
	Truncated bool             `json:"truncated"`
	// Hosts and Tasks are an Ansible run's results: counts per host, and
	// failures and changes grouped by task.
	Hosts []HostResult `json:"hosts,omitempty"`
	Tasks []TaskGroup  `json:"tasks,omitempty"`
	// all is every change, for policies, while their masked size stays
	// within maxPolicyInput; allCut says it did not. Neither is kept.
	all        []ResourceChange
	allCut     bool
	outputsCut bool
}

// Placeholders shown instead of values.
const (
	SensitiveValue = "(sensitive value)"
	UnknownValue   = "(known after apply)"
	LargeValue     = "(value too large to show)"
	MaskedValue    = "(masked)"
)

// maxChanges bounds the changes kept per run; maxValue each value's JSON.
const (
	maxChanges = 1000
	maxValue   = 16 << 10
)

type planChange struct {
	Actions         []string        `json:"actions"`
	Before          json.RawMessage `json:"before"`
	After           json.RawMessage `json:"after"`
	AfterUnknown    json.RawMessage `json:"after_unknown"`
	BeforeSensitive json.RawMessage `json:"before_sensitive"`
	AfterSensitive  json.RawMessage `json:"after_sensitive"`
	Importing       json.RawMessage `json:"importing"`
}

type resourceChangeJSON struct {
	Address       string     `json:"address"`
	ModuleAddress string     `json:"module_address"`
	Mode          string     `json:"mode"`
	Type          string     `json:"type"`
	Name          string     `json:"name"`
	Provider      string     `json:"provider_name"`
	ActionReason  string     `json:"action_reason"`
	Change        planChange `json:"change"`
}

type planJSON struct {
	ResourceChanges []resourceChangeJSON
	OutputChanges   map[string]planChange
}

// errPlanJSON is any plan JSON that could not be read.
var errPlanJSON = errors.New("The plan's JSON could not be read")

// readPlanJSON streams `show -json` output: resource changes are read one
// at a time and everything else (the configuration, prior state and
// variables, which may be large and hold secrets) is skipped token by
// token, never held.
func readPlanJSON(r io.Reader) (planJSON, error) {
	var p planJSON
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return p, errPlanJSON
	}
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return p, errPlanJSON
		}
		switch key {
		case "resource_changes":
			if t, err := dec.Token(); err != nil || t != json.Delim('[') {
				if t == nil && err == nil {
					continue
				}
				return p, errPlanJSON
			}
			for dec.More() {
				var rc resourceChangeJSON
				if err := dec.Decode(&rc); err != nil {
					return p, errPlanJSON
				}
				p.ResourceChanges = append(p.ResourceChanges, rc)
				if len(p.ResourceChanges) > 100000 {
					return p, errors.New("The plan has more than 100000 resource changes")
				}
			}
			if _, err := dec.Token(); err != nil {
				return p, errPlanJSON
			}
		case "output_changes":
			if err := dec.Decode(&p.OutputChanges); err != nil {
				return p, errPlanJSON
			}
		default:
			if err := skipValue(dec); err != nil {
				return p, errPlanJSON
			}
		}
	}
	return p, nil
}

// skipValue reads past one JSON value without keeping it.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

// parsePlan reads `show -json` output held in memory (parsePlanStream).
func parsePlan(raw []byte, secrets []string) (Diff, error) {
	return parsePlanStream(bytes.NewReader(raw), secrets)
}

// parsePlanStream reads `show -json` output and masks it: values the plan
// marks sensitive, values not known until apply, any text (values, keys,
// addresses and names) that holds one of secrets in any of its forms, and
// values too large to show.
func parsePlanStream(r io.Reader, secrets []string) (Diff, error) {
	p, err := readPlanJSON(r)
	if err != nil {
		return Diff{}, err
	}
	secrets = usable(maskForms(secrets))
	d := Diff{Changes: []ResourceChange{}, Outputs: []OutputChange{}}
	size := 0
	for _, rc := range p.ResourceChanges {
		action := actionOf(rc.Change.Actions)
		importing := len(rc.Change.Importing) > 0 && string(rc.Change.Importing) != "null"
		switch action {
		case "create":
			d.Summary.Add++
		case "update":
			d.Summary.Change++
		case "delete":
			d.Summary.Destroy++
		case "replace":
			d.Summary.Add++
			d.Summary.Destroy++
		}
		if importing {
			d.Summary.Import++
		}
		if action == "no-op" && !importing {
			continue
		}
		var cut []string
		change := ResourceChange{
			Address: clip(maskText(rc.Address, secrets), 512), Module: clip(maskText(rc.ModuleAddress, secrets), 512), Type: clip(rc.Type, 128),
			Name: clip(maskText(rc.Name, secrets), 256), Provider: clip(rc.Provider, 256), Actions: rc.Change.Actions, Action: action, Importing: importing,
			Reason: clip(rc.ActionReason, 128),
			Before: masked(rc.Change.Before, rc.Change.BeforeSensitive, nil, secrets, "before", &cut),
			After:  masked(rc.Change.After, rc.Change.AfterSensitive, rc.Change.AfterUnknown, secrets, "after", &cut),
		}
		change.Cut = clipCut(cut)
		d.add(change, &size)
	}
	names := make([]string, 0, len(p.OutputChanges))
	for n := range p.OutputChanges {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := p.OutputChanges[n]
		if len(d.Outputs) >= maxChanges {
			d.Truncated, d.outputsCut = true, true
			break
		}
		sensitive := isTrue(c.AfterSensitive) || isTrue(c.BeforeSensitive)
		o := OutputChange{Name: clip(maskText(n, secrets), 256), Action: actionOf(c.Actions), Sensitive: sensitive}
		if sensitive {
			o.After = SensitiveValue
		} else {
			var cut []string
			o.After = masked(c.After, c.AfterSensitive, c.AfterUnknown, secrets, "after", &cut)
			o.Cut = clipCut(cut)
		}
		d.Outputs = append(d.Outputs, o)
	}
	return d, nil
}

// add keeps a change for policies while their masked size stays within
// maxPolicyInput, and for the run up to maxChanges.
func (d *Diff) add(change ResourceChange, size *int) {
	if !d.allCut {
		b, _ := json.Marshal(change)
		if *size += len(b); *size > maxPolicyInput {
			d.all, d.allCut = nil, true
		} else {
			d.all = append(d.all, change)
		}
	}
	if len(d.Changes) >= maxChanges {
		d.Truncated = true
		return
	}
	d.Changes = append(d.Changes, change)
}

// clipCut keeps at most 50 cut paths, each clipped.
func clipCut(cut []string) []string {
	if len(cut) == 0 {
		return nil
	}
	sort.Strings(cut)
	out := make([]string, 0, min(len(cut), 51))
	for _, p := range cut {
		if len(out) == 50 {
			out = append(out, "(more values cut)")
			break
		}
		out = append(out, clip(p, 200))
	}
	return out
}

// actionOf names a change's actions as one word.
func actionOf(actions []string) string {
	switch strings.Join(actions, ",") {
	case "create":
		return "create"
	case "update":
		return "update"
	case "delete":
		return "delete"
	case "delete,create", "create,delete":
		return "replace"
	case "read":
		return "read"
	case "forget":
		return "forget"
	}
	return "no-op"
}

func isTrue(raw json.RawMessage) bool { return strings.TrimSpace(string(raw)) == "true" }

// masked decodes a value and replaces what must not be shown.
func masked(raw, sensitive, unknown json.RawMessage, secrets []string, path string, cut *[]string) any {
	if len(raw) == 0 || string(raw) == "null" {
		if isTrue(unknown) {
			return UnknownValue
		}
		return nil
	}
	if len(raw) > 4*maxValue {
		*cut = append(*cut, path)
		return LargeValue
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var s, u any
	_ = json.Unmarshal(sensitive, &s)
	_ = json.Unmarshal(unknown, &u)
	v = mask(v, s, u, secrets, 0, path, cut)
	if b, err := json.Marshal(v); err != nil || len(b) > maxValue {
		*cut = append(*cut, path)
		return LargeValue
	}
	return v
}

// mask walks a value beside its sensitivity and unknown markers, which
// have the same shape (true for a whole value).
func mask(v, sensitive, unknown any, secrets []string, depth int, path string, cut *[]string) any {
	if sensitive == true {
		return SensitiveValue
	}
	if unknown == true {
		return UnknownValue
	}
	if depth > 32 {
		*cut = append(*cut, path)
		return LargeValue
	}
	switch x := v.(type) {
	case map[string]any:
		sm, _ := sensitive.(map[string]any)
		um, _ := unknown.(map[string]any)
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[maskText(k, secrets)] = mask(e, sm[k], um[k], secrets, depth+1, path+"."+maskText(k, secrets), cut)
		}
		// Attributes only known after apply are in the marker alone.
		for k, e := range um {
			if _, ok := x[k]; !ok && e == true {
				out[maskText(k, secrets)] = UnknownValue
			}
		}
		return out
	case []any:
		sl, _ := sensitive.([]any)
		ul, _ := unknown.([]any)
		out := make([]any, len(x))
		for i, e := range x {
			var se, ue any
			if i < len(sl) {
				se = sl[i]
			}
			if i < len(ul) {
				ue = ul[i]
			}
			out[i] = mask(e, se, ue, secrets, depth+1, path+"["+strconv.Itoa(i)+"]", cut)
		}
		return out
	case string:
		for _, s := range secrets {
			if strings.Contains(x, s) {
				*cut = append(*cut, path)
				return MaskedValue
			}
		}
		return x
	}
	return v
}

// maskForms are secrets with the forms they take in output: escaped for
// JSON, escaped for URLs, and encoded in base64 (standard and URL-safe,
// padded or not, and from each of the three positions a value can start
// at inside a longer encoding).
func maskForms(secrets []string) []string {
	out := []string{}
	add := func(s string) {
		if len(s) >= 4 && !contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range secrets {
		if len(strings.TrimSpace(s)) < 4 {
			continue
		}
		add(s)
		if b, err := json.Marshal(s); err == nil {
			add(string(b[1 : len(b)-1]))
		}
		add(url.QueryEscape(s))
		add(url.PathEscape(s))
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			add(strings.TrimRight(enc.EncodeToString([]byte(s)), "="))
			for k := 1; k <= 2; k++ {
				// With k bytes before it, the value's own groups start at
				// character 4; a last partial group depends on what follows.
				full := enc.EncodeToString(append(make([]byte, k), s...))
				end := (k + len(s)) / 3 * 4
				if end-4 >= 8 {
					add(full[4:end])
				}
			}
		}
	}
	return out
}

// usable are the secrets worth matching: long enough not to hide ordinary
// words, longest first.
func usable(secrets []string) []string {
	out := []string{}
	for _, s := range secrets {
		if len(strings.TrimSpace(s)) >= 4 && !contains(out, s) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// clip keeps at most n bytes of s, cut on a character boundary, after
// dropping invalid UTF-8, NUL and other control characters (newlines and
// tabs stay). Text from state, plans, policies and READMEs is stored as it
// comes, and PostgreSQL refuses NUL bytes and invalid UTF-8: a resource
// named with one must never fail the write it is part of.
func clip(s string, n int) string { return cutText(stripControls(s, true), n) }

// clipLine is clip for one-line values (addresses, types, IDs): newlines
// and tabs go too.
func clipLine(s string, n int) string { return cutText(stripControls(s, false), n) }

// stripControls drops invalid UTF-8 and control characters, keeping newlines
// and tabs when lines is true.
func stripControls(s string, lines bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case lines && (r == '\n' || r == '\t'):
			return r
		case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// cutText keeps at most n bytes of valid UTF-8 s, never splitting a
// character.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
