package platform

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestHideSecrets hides a value however the program that printed it escaped it.
func TestHideSecrets(t *testing.T) {
	for _, value := range []string{
		"Plain7value", `quo"te\back'slash$dollar`, "first line \"one\"\n\tsecond\\line two\nthird 'line' three\n",
		"spaces and `ticks` & <tags>", "uni\u00e9\u2028\x01control",
	} {
		plain, _ := json.Marshal(map[string]string{"error": value})
		twice, _ := json.Marshal(map[string]string{"error": "could not use " + string(plain)})
		doc, err := yaml.Marshal(map[string]any{"services": map[string]any{"web": map[string]any{"environment": map[string]string{"KEY": value}}}})
		if err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{
			"as it is": "KEY=" + value + ".", "json": string(plain), "json in json": string(twice), "yaml": string(doc),
			"yaml single": "KEY: '" + strings.ReplaceAll(value, "'", "''") + "'", "compose": "KEY=" + strings.ReplaceAll(value, "$", "$$"),
			"compose json": strings.ReplaceAll(string(plain), "$", "$$"),
			"shell single": "export KEY='" + strings.ReplaceAll(value, "'", `'\''`) + "'", "shell double": `export KEY="` + shellDouble.Replace(value) + `"`,
			"shell bare": "export KEY=" + shellBare(value), "go": fmt.Sprintf("%q", value), "go in go": strconv.Quote(fmt.Sprintf("%q", value)), "url": "https://example.com/?key=" + url.QueryEscape(value),
		} {
			got := HideSecrets(text, value)
			if !strings.Contains(got, Redacted) {
				t.Errorf("%s: %q is not redacted: %q", name, value, got)
			}
			for _, rest := range []string{"value", "slash", "dollar", "first line", "second", "third", "ticks", "tags", "control"} {
				if strings.Contains(value, rest) && strings.Contains(got, rest) {
					t.Errorf("%s: %q leaves %q in %q", name, value, rest, got)
				}
			}
		}
	}
	if got := HideSecrets("nothing here", "", "other"); got != "nothing here" {
		t.Errorf("text without a value became %q", got)
	}
}

// TestOpenBound: a value that is not bound to a purpose and row is
// refused, where OpenFor still migrates it.
func TestOpenBound(t *testing.T) {
	v, err := NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, legacy, err := v.OpenFor("a", "1", v.Seal("planted")); err != nil || !legacy {
		t.Fatalf("OpenFor: %v %v", legacy, err)
	}
	for name, sealed := range map[string]string{"unbound": v.Seal("planted"), "another row": v.SealFor("a", "2", "planted"), "another purpose": v.SealFor("b", "1", "planted"), "empty": ""} {
		if got, err := v.OpenBound("a", "1", sealed); err == nil || got != "" {
			t.Errorf("%s was opened", name)
		}
	}
	if got, err := v.OpenBound("a", "1", v.SealFor("a", "1", "mine")); err != nil || got != "mine" {
		t.Errorf("its own value: %v", err)
	}
}
