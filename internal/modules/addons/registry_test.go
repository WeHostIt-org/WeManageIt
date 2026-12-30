package addons

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func registryValues(t *testing.T, over map[string]string) map[string]string {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	v := map[string]string{}
	for _, a := range c.Addons {
		if a.ID == "registry" {
			for _, p := range a.Parameters {
				v[p.Name] = p.Default
			}
		}
	}
	v["BASE_URL"], v["PASSWORD"] = "https://Registry.example.com/", strings.Repeat("ab", 16)
	for k, x := range over {
		v[k] = x
	}
	return v
}

// TestRegistryConfig renders the Registry add-on's clean-up, scans and
// account (WMI-3558).
func TestRegistryConfig(t *testing.T) {
	type config struct {
		Storage struct {
			Retention struct {
				DryRun   bool              `json:"dryRun"`
				Delay    string            `json:"delay"`
				Policies []retentionPolicy `json:"policies"`
			} `json:"retention"`
		} `json:"storage"`
		HTTP struct {
			ExternalURL string `json:"externalUrl"`
		} `json:"http"`
		Extensions struct {
			Search struct {
				CVE *struct{} `json:"cve"`
			} `json:"search"`
		} `json:"extensions"`
	}
	render := func(over map[string]string) (config, Provided, *RegistryAccount) {
		t.Helper()
		var saved *RegistryAccount
		p, err := ProvideRegistry(Provision{Name: "wmi-registry", Values: registryValues(t, over)}, func(_ context.Context, a RegistryAccount) { saved = &a })
		if err != nil {
			t.Fatal(err)
		}
		var c config
		if err = json.Unmarshal([]byte(p.Values["REGISTRY_CONFIG"]), &c); err != nil {
			t.Fatal(err)
		}
		p.Installed(context.Background(), "d1")
		return c, p, saved
	}
	c, p, saved := render(nil)
	r := c.Storage.Retention
	if r.Policies[0].DeleteUntagged || r.Policies[0].DeleteReferrers || r.Policies[0].KeepTags != nil || c.Extensions.Search.CVE == nil || c.HTTP.ExternalURL != "https://Registry.example.com" {
		t.Fatalf("by default nothing is deleted and images are scanned: %s", p.Values["REGISTRY_CONFIG"])
	}
	user, hash, _ := strings.Cut(p.Values["REGISTRY_USERS"], ":")
	if saved == nil || saved.Address != "registry.example.com" || saved.Deployment != "d1" || user != saved.Username || bcrypt.CompareHashAndPassword([]byte(hash), []byte(saved.Password)) != nil {
		t.Fatalf("account %+v %s", saved, p.Values["REGISTRY_USERS"])
	}
	c, p, _ = render(map[string]string{"CLEANUP": "on", "SCAN": "off", "KEEP_TAGS": "latest, v*, 1.x", "KEEP_NEWEST": "3", "KEEP_DAYS": "14", "UNTAGGED_DAYS": "2", "BASE_URL": "https://r.example.com:8443"})
	r = c.Storage.Retention
	if r.DryRun || r.Delay != "48h" || !r.Policies[0].DeleteUntagged || len(r.Policies[0].KeepTags) != 2 || c.Extensions.Search.CVE != nil {
		t.Fatal(p.Values["REGISTRY_CONFIG"])
	}
	always, rest := r.Policies[0].KeepTags[0], r.Policies[0].KeepTags[1]
	matches := func(tag string) bool {
		for _, x := range always.Patterns {
			if regexp.MustCompile(x).MatchString(tag) {
				return true
			}
		}
		return false
	}
	for tag, want := range map[string]bool{"latest": true, "latest-dev": false, "v2.1": true, "dev": false, "1.x": true, "1-x": false,
		"sha256-" + strings.Repeat("a", 64) + ".sig": true} {
		if matches(tag) != want {
			t.Errorf("%s always kept: %v", tag, !want)
		}
	}
	if always.MostRecentlyPushedCount != 0 || rest.MostRecentlyPushedCount != 3 || rest.PushedWithin != "336h" || rest.PulledWithin != "336h" || rest.Patterns[0] != ".*" {
		t.Fatalf("%+v", rest)
	}
	if c, _, _ = render(map[string]string{"CLEANUP": "preview"}); !c.Storage.Retention.DryRun {
		t.Fatal("a preview deletes")
	}
	for name, over := range map[string]map[string]string{
		"http": {"BASE_URL": "http://registry.example.com"}, "path": {"BASE_URL": "https://example.com/registry"}, "cleanup": {"CLEANUP": "yes"},
		"newest": {"KEEP_NEWEST": "0"}, "days": {"KEEP_DAYS": "x"}, "tags": {"KEEP_TAGS": "a b"}, "long password": {"PASSWORD": strings.Repeat("x", 73)}, "scan": {"SCAN": ""},
	} {
		if _, err := ProvideRegistry(Provision{Values: registryValues(t, over)}, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// For trying the configuration in a real zot by hand.
	if dir := os.Getenv("WMI_TEST_ZOT_DIR"); dir != "" {
		_, p, _ = render(map[string]string{"CLEANUP": "on", "KEEP_NEWEST": "2", "KEEP_TAGS": "latest"})
		_ = os.WriteFile(dir+"/config.json", []byte(p.Values["REGISTRY_CONFIG"]), 0o600)
		_ = os.WriteFile(dir+"/htpasswd", []byte(p.Values["REGISTRY_USERS"]), 0o600)
	}
}
