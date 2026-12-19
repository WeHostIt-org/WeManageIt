package iac

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// TestClipIsStorable: clip and clipLine cut on character boundaries and
// drop NUL, control and direction characters, so text from state, plans
// and policies never fails the write it is part of.
func TestClipIsStorable(t *testing.T) {
	in := "a\x00b\x1bc‮d\ne\tf\xffé"
	if got := clip(in, 100); got != "abcd\ne\tfé" {
		t.Fatalf("clip %q", got)
	}
	if got := clipLine(in, 100); got != "abcdefé" {
		t.Fatalf("clipLine %q", got)
	}
	long := strings.Repeat("é", 10)
	for n := 0; n <= len(long); n++ {
		if got := clip(long, n); !utf8.ValidString(got) || len(got) > n {
			t.Fatalf("clip(%d) %q", n, got)
		}
	}
}

// TestStateResourcesStorable: a state whose addresses, keys and IDs hold
// NUL, control characters or very long text indexes as valid text, long
// addresses stay distinct, and IDs are kept only for cloud resource types.
func TestStateResourcesStorable(t *testing.T) {
	long := strings.Repeat("m", 600)
	state := map[string]any{"version": 4, "resources": []any{
		map[string]any{"mode": "managed", "type": "hcloud_server", "name": "web\x00x", "provider": `provider["registry.opentofu.org/hetznercloud/hcloud"]`,
			"instances": []any{map[string]any{"index_key": "a\x00\nb", "attributes": map[string]any{"id": "47\x0011", "ipv4_address": "192.0.2.10"}}}},
		map[string]any{"mode": "managed", "type": "random_password", "name": "db", "instances": []any{map[string]any{"attributes": map[string]any{"id": "hunter2-secret"}}}},
		map[string]any{"mode": "managed", "module": "module." + long + "1", "type": "fake_x", "name": "a", "instances": []any{map[string]any{"attributes": map[string]any{}}}},
		map[string]any{"mode": "managed", "module": "module." + long + "2", "type": "fake_x", "name": "a", "instances": []any{map[string]any{"attributes": map[string]any{}}}},
	}}
	b, _ := json.Marshal(state)
	list := stateResources(b)
	if len(list) != 4 {
		t.Fatalf("%d resources", len(list))
	}
	for _, r := range list {
		for _, s := range append([]string{r.Address, r.Type, r.Provider, r.ExternalID}, r.Addresses...) {
			if !utf8.ValidString(s) || strings.ContainsAny(s, "\x00\n\x1b") {
				t.Fatalf("not storable: %q", s)
			}
		}
		if len(r.Address) > maxAddress {
			t.Fatalf("address of %d bytes", len(r.Address))
		}
	}
	if list[0].Address != `hcloud_server.webx["ab"]` || list[0].ExternalID != "4711" {
		t.Fatalf("server %+v", list[0])
	}
	if list[1].ExternalID != "" {
		t.Fatalf("a random_password's id was kept: %+v", list[1])
	}
	if list[2].Address == list[3].Address {
		t.Fatal("two long addresses index as one")
	}
	if k := resourceKey("e", list[2].Address); len(k) > 200 || k == resourceKey("e", list[3].Address) {
		t.Fatalf("inventory key %q", k)
	}
}

// TestReadmeStorable: a README with NUL and control characters, longer
// than the limit and cut inside a character, is kept as valid text.
func TestReadmeStorable(t *testing.T) {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	body := "# A\x00B\x07\n" + strings.Repeat("é", maxReadme)
	tw.WriteHeader(&tar.Header{Name: "work/README.md", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
	tw.Write([]byte(body))
	tw.Close()
	path := filepath.Join(t.TempDir(), "src.tar")
	os.WriteFile(path, b.Bytes(), 0o600)
	got, cut, err := readReadme(path, "")
	if err != nil || !cut || !utf8.ValidString(got) || strings.ContainsAny(got, "\x00\x07") || !strings.HasPrefix(got, "# AB\n") || len(got) > maxReadme {
		t.Fatalf("%v %v %q", cut, err, got[:20])
	}
}

// TestAutoscaleCheck: an autoscale plan that goes the wrong way, or
// changes more than its step, is flagged.
func TestAutoscaleCheck(t *testing.T) {
	cases := []struct {
		from, to int
		s        Summary
		flagged  bool
	}{
		{2, 3, Summary{Add: 1}, false},
		{3, 2, Summary{Destroy: 1}, false},
		{2, 3, Summary{Add: 1, Destroy: 1}, true},
		{3, 2, Summary{Add: 1, Destroy: 1}, true},
		{2, 3, Summary{Add: 2}, true},
		{2, 4, Summary{Add: 1, Change: 1}, false},
		{2, 3, Summary{Add: 1, Change: 1}, true},
		{2, 2, Summary{Change: 1}, true},
		{-1, 3, Summary{Add: 1}, true},
	}
	for _, c := range cases {
		if got := autoscaleCheck(c.from, c.to, c.s); (got != "") != c.flagged {
			t.Errorf("%d to %d %+v: %q", c.from, c.to, c.s, got)
		}
	}
	// A flagged plan needs the environment's name typed, like a destroy.
	e := Environment{Name: "staging"}
	plan := Run{Kind: "plan", State: "planned", PlanFile: true, AutoscaleWarning: "wrong way", Summary: Summary{Add: 1}}
	if applicable(plan, e, "") == nil || applicable(plan, e, "staging") != nil {
		t.Fatal("a flagged autoscale plan applies without the typed confirmation")
	}
}

// TestWmiTags: label-safe values, the environment's ID, never part of the
// fingerprint, and never a project variable.
func TestWmiTags(t *testing.T) {
	got := wmiTags("Web Shop/EU", `x" }`, "6f1c0d7e-1111-4222-8333-944455556666")
	if !strings.Contains(got, `wmi_project = "web_shop_eu"`) || !strings.Contains(got, `wmi_environment = "x"`) ||
		!strings.Contains(got, `wmi_environment_id = "6f1c0d7e-1111-4222-8333-944455556666"`) {
		t.Fatalf("%s", got)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m := &Module{Vault: vault}
	l := loaded{Image: "img@sha256:" + strings.Repeat("a", 64), Project: Project{Path: "."}, Environment: Environment{Backend: "builtin"}}
	if m.fingerprint(map[string]string{"TF_VAR_x": "1"}, l) != m.fingerprint(map[string]string{"TF_VAR_x": "1", "TF_VAR_wmi_tags": got}, l) {
		t.Fatal("wmi_tags changes the fingerprint")
	}
	in := VariableInput{Kind: "terraform", Name: "wmi_tags", Value: "{}"}
	if err := in.check(); err == nil {
		t.Fatal("a project variable named wmi_tags was taken")
	}
}

// TestMetricLabels: names only for projects without an Access list.
func TestMetricLabels(t *testing.T) {
	if l := metricLabels("p", "e", false, "secret-project", "prod"); strings.Contains(strings.Join(l, ","), "secret-project") || len(l) != 4 {
		t.Fatalf("%v", l)
	}
	if l := metricLabels("p", "e", true, "web", "prod"); len(l) != 8 {
		t.Fatalf("%v", l)
	}
}
