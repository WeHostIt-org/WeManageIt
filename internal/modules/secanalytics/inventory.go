package secanalytics

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

// The scan can also look for the values of Secrets' inventory, whatever they
// look like. They are in memory while it runs and nowhere else: a finding
// says only that a secret of the inventory was in the line, because people
// who are no administrators read it. Which one it is goes to Secrets.

// KnownSecret is a secret of the inventory.
type KnownSecret struct{ ID, Value string }

// LoggedSecret says that one was in a log line.
type LoggedSecret struct {
	ID, Server, Origin string
	At                 time.Time
}

// minForm is the shortest text that is looked for.
const minForm = 16

type knownValue struct {
	ids []string
	fp  string
}

type knownForm struct {
	text string
	of   *knownValue
	// part: it is one line of a longer value.
	part bool
}

// knownIndex finds many values in one pass: their forms by the first eight
// bytes.
type knownIndex struct {
	forms map[string][]knownForm
	// marks are the fingerprints masking at ingest leaves in a line.
	marks map[string]*knownValue
}

func indexKnown(key []byte, list []KnownSecret) *knownIndex {
	x := &knownIndex{forms: map[string][]knownForm{}, marks: map[string]*knownValue{}}
	values := map[string]*knownValue{}
	for _, s := range list {
		if len(s.Value) < minForm {
			continue
		}
		if v := values[s.Value]; v != nil {
			v.ids = append(v.ids, s.ID)
			continue
		}
		v := &knownValue{[]string{s.ID}, secretscan.Fingerprint(key, secretscan.Inventory, s.Value)}
		values[s.Value] = v
		whole, middle := logForms(s.Value)
		for i, form := range append(whole, middle...) {
			at := form[:8]
			x.forms[at] = append(x.forms[at], knownForm{form, v, i >= len(whole)})
		}
		for _, kind := range secretscan.Kinds {
			x.marks[secretscan.Fingerprint(key, kind, s.Value)] = v
		}
	}
	for _, list := range x.forms {
		slices.SortStableFunc(list, func(a, b knownForm) int { return len(b.text) - len(a.text) })
	}
	return x
}

// logForms are the ways a value may stand in a log line: as it is, escaped,
// and in Base64. Lines of a longer one are not looked for on their own,
// since a first line such as a key's is the same for everybody, except one
// from its middle.
func logForms(value string) (whole, middle []string) {
	add := func(s string) {
		if len(s) >= minForm && !slices.Contains(whole, s) {
			whole = append(whole, s)
		}
	}
	for _, form := range platform.SecretForms(value) {
		if len(form) >= len(value) {
			add(form)
		}
	}
	add(base64.StdEncoding.EncodeToString([]byte(value[:len(value)/3*3])))
	if lines := strings.Split(strings.TrimSpace(value), "\n"); len(lines) > 4 {
		if line := strings.TrimSpace(lines[len(lines)/2]); len(line) >= 2*minForm && secretscan.Entropy(line) > 4 && !slices.Contains(whole, line) {
			middle = append(middle, line)
		}
	}
	return whole, middle
}

// tokenEnd is where the run of characters that Base64 is made of ends: the
// last bytes of a value depend on what follows it, so its known form stops
// before them.
func tokenEnd(text string, at int) int {
	for at < len(text) && (text[at] >= 'a' && text[at] <= 'z' || text[at] >= 'A' && text[at] <= 'Z' || text[at] >= '0' && text[at] <= '9' || strings.IndexByte("+/=_-", text[at]) >= 0) {
		at++
	}
	return at
}

// find is where the values are in a text, in order and not overlapping,
// each to the end of its token. part says that only a line of the value was
// recognised, so more of it may stand around the match.
func (x *knownIndex) find(text string) (ms []secretscan.Match, of []*knownValue, part []bool) {
	if x == nil || len(x.forms) == 0 {
		return nil, nil, nil
	}
	text = text[:min(len(text), secretscan.MaxText)]
	for i := 0; i+8 <= len(text) && len(ms) < 50; i++ {
		for _, form := range x.forms[text[i:i+8]] {
			if strings.HasPrefix(text[i:], form.text) {
				end := tokenEnd(text, i+len(form.text))
				ms, of, part = append(ms, secretscan.Match{Kind: secretscan.Inventory, Start: i, End: end}), append(of, form.of), append(part, form.part)
				i = end - 1
				break
			}
		}
	}
	return ms, of, part
}

// inventoryNow reads the inventory's values for one scan.
func (m *Module) inventoryNow(ctx context.Context, key []byte) (*knownIndex, error) {
	if m.Inventory == nil {
		return nil, nil
	}
	list, err := m.Inventory(ctx)
	if err != nil {
		return nil, err
	}
	return indexKnown(key, list), nil
}

// tellLogged tells Secrets which of its secrets were seen and where, once
// for each place.
func (m *Module) tellLogged(ctx context.Context, found []secretFound) error {
	if m.Logged == nil {
		return nil
	}
	at := map[LoggedSecret]time.Time{}
	for _, x := range found {
		for _, id := range x.ids {
			k := LoggedSecret{ID: id, Server: x.env, Origin: x.origin}
			if x.at.After(at[k]) {
				at[k] = x.at
			}
		}
	}
	if len(at) == 0 {
		return nil
	}
	out := make([]LoggedSecret, 0, len(at))
	for k, t := range at {
		k.At = t
		out = append(out, k)
	}
	return m.Logged(ctx, out)
}
