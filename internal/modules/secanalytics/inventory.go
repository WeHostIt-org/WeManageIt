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
		for _, form := range logForms(s.Value) {
			at := form[:8]
			x.forms[at] = append(x.forms[at], knownForm{form, v})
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
func logForms(value string) []string {
	out := []string{}
	add := func(s string) {
		if len(s) >= minForm && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, form := range platform.SecretForms(value) {
		if len(form) >= len(value) {
			add(form)
		}
	}
	add(base64.StdEncoding.EncodeToString([]byte(value[:len(value)/3*3])))
	if lines := strings.Split(strings.TrimSpace(value), "\n"); len(lines) > 4 {
		if line := strings.TrimSpace(lines[len(lines)/2]); len(line) >= 2*minForm && secretscan.Entropy(line) > 4 {
			add(line)
		}
	}
	return out
}

// find is where the values are in a text, in order and not overlapping.
func (x *knownIndex) find(text string) (ms []secretscan.Match, of []*knownValue) {
	if x == nil || len(x.forms) == 0 {
		return nil, nil
	}
	text = text[:min(len(text), secretscan.MaxText)]
	for i := 0; i+8 <= len(text) && len(ms) < 50; i++ {
		for _, form := range x.forms[text[i:i+8]] {
			if strings.HasPrefix(text[i:], form.text) {
				ms, of = append(ms, secretscan.Match{Kind: secretscan.Inventory, Start: i, End: i + len(form.text)}), append(of, form.of)
				i += len(form.text) - 1
				break
			}
		}
	}
	return ms, of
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
