package mailcow

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestManifest keeps plugins/mailcow/plugin.toml in step with the code: its
// sections are the page's (web/src/modules/mailcow/manifest.ts) in order,
// with the same kinds, every kind is in the catalog, every view exists, and
// every action's route is registered.
func TestManifest(t *testing.T) {
	var m struct {
		Plugin      struct{ ID, Requires string }
		Contributes struct {
			Page []struct {
				ID, Area, Setup string
				Section         []struct {
					ID, Title, View, Entry string
					Kinds, Tools           []string
				}
			}
			Action []struct{ ID, Route string }
		}
	}
	if _, err := toml.DecodeFile("../../../plugins/mailcow/plugin.toml", &m); err != nil {
		t.Fatal(err)
	}
	if m.Plugin.ID != "mailcow" || len(m.Contributes.Page) != 1 || m.Contributes.Page[0].Area != "Integrations" || m.Contributes.Page[0].Setup != "connection:server" {
		t.Fatalf("manifest %+v", m)
	}
	page, _ := os.ReadFile("../../../web/src/modules/mailcow/manifest.ts")
	views, _ := os.ReadFile("../../../web/src/modules/mailcow/views.ts")
	mailcow, _ := os.ReadFile("mailcow.go")
	var want []string
	for _, s := range m.Contributes.Page[0].Section {
		want = append(append(append(want, s.ID), s.Kinds...), s.Tools...)
		for _, k := range s.Kinds {
			if _, ok := kind(k); !ok {
				t.Errorf("section %s names unknown kind %s", s.ID, k)
			}
		}
		if s.View != "" {
			v := strings.TrimPrefix(s.View, "views.ts#")
			if !regexp.MustCompile(`(?m)^  "?` + regexp.QuoteMeta(v) + `"?: \{`).Match(views) {
				t.Errorf("section %s names missing view %s", s.ID, v)
			}
		}
		if (s.View == "") == (s.Entry == "") && len(s.Kinds) == 0 {
			t.Errorf("section %s needs a view, an entry or kinds", s.ID)
		}
	}
	var got []string
	for _, match := range regexp.MustCompile(`id: "([a-z0-9-]+)"`).FindAllSubmatch(page, -1) {
		got = append(got, string(match[1]))
	}
	if !slices.Equal(got, want) {
		t.Errorf("manifest.ts sections and kinds\n%v\nplugin.toml\n%v", got, want)
	}
	for _, a := range m.Contributes.Action {
		if !strings.Contains(string(mailcow), `"`+a.Route+`"`) {
			t.Errorf("action %s route %q is not registered", a.ID, a.Route)
		}
	}
}

func TestRecords(t *testing.T) {
	for raw, want := range map[string]int{
		`[]`: 0, `{}`: 0, `null`: 0,
		`[{"username":"a"},{"username":"b"}]`:                                           2,
		`{"username":"a","quota":1}`:                                                    1,
		`{"postfix-mailcow":{"state":"running"},"dovecot-mailcow":{"state":"running"}}`: 2,
		`["a","b","c"]`: 3,
	} {
		if got := records(json.RawMessage(raw)); len(got) != want {
			t.Errorf("records(%s) = %v", raw, got)
		}
	}
	keyed := records(json.RawMessage(`{"z":{"state":"x"},"a":{"state":"y"}}`))
	if keyed[0]["name"] != "a" || keyed[1]["name"] != "z" {
		t.Errorf("keyed records %v", keyed)
	}
}

func TestMessages(t *testing.T) {
	msgs := messages(json.RawMessage(`[{"type":"success","msg":["mailbox_added","a@b.c"]},{"type":"danger","log":[],"msg":["object_exists","x@y.z"]}]`))
	if len(msgs) != 2 || len(failed(msgs)) != 1 || joined(failed(msgs)) != "object_exists: x@y.z" {
		t.Fatalf("messages %+v", msgs)
	}
	if one := messages(json.RawMessage(`{"type":"error","msg":"authentication failed"}`)); len(one) != 1 || one[0].Text() != "authentication failed" {
		t.Fatalf("one %+v", one)
	}
	if none := messages(json.RawMessage(`[{"username":"a"}]`)); len(none) != 0 {
		t.Fatalf("records are not messages: %+v", none)
	}
}

func TestPathsAndAddresses(t *testing.T) {
	for p, ok := range map[string]bool{
		"get/domain/all": true, "edit/mailbox": true, "get/logs/postfix/100": true, "delete/qitem": true,
		"": false, "/get/x": false, "get/../../x": false, "put/x": false, "get/a b": false, "get/x?y=1": false,
	} {
		if ValidPath(p) != ok {
			t.Errorf("ValidPath(%q) = %v", p, !ok)
		}
	}
	for a, ok := range map[string]bool{"": true, "100.111.68.183": true, "100.111.68.183:443": true, "mail.internal": true, "[fd00::1]:443": true, "a b": false, "host:99999x": false} {
		if validConnectAddress(a) != ok {
			t.Errorf("validConnectAddress(%q) = %v", a, !ok)
		}
	}
	acl := "ID                       Global Rights\nuser=kyle@wehostit.org lookup read\nowner lookup read write\n"
	if r := aclRights(acl, "kyle@wehostit.org"); !slices.Equal(r, []string{"lookup", "read"}) {
		t.Errorf("aclRights %v", r)
	}
	if l := stringList([]any{"a@b.c", "", "@d.e"}); !slices.Equal(l, []string{"a@b.c", "@d.e"}) {
		t.Errorf("stringList %v", l)
	}
}
