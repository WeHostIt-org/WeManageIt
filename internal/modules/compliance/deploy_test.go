package compliance

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/platform/tenant"
)

// A policy with an exception must not crowd out what another one refuses:
// every breach is decided on, and only what is recorded is bounded.
func TestBreachesAreAllDecidedOn(t *testing.T) {
	var file strings.Builder
	file.WriteString("services:\n")
	for i := range maxBreaches + 20 {
		fmt.Fprintf(&file, "  a%d:\n    image: example/app:1\n    network_mode: host\n", i)
	}
	file.WriteString("  z:\n    image: example/app:1\n    privileged: true\n")
	items, missing, err := deploypolicy.FromCompose(deploypolicy.Source{Files: []string{file.String()}})
	if err != nil {
		t.Fatal(err)
	}
	policies := []DeployPolicy{
		{ID: "excepted", Name: "A", Rules: []deploypolicy.Rule{{Rule: "host-network", Mode: deploypolicy.Block}}},
		{ID: "strict", Name: "B", Rules: []deploypolicy.Rule{{Rule: "privileged", Mode: deploypolicy.Block}}},
	}
	list := breachesOf(policies, AssetInfo{}, tenant.Platform, items, missing)
	if len(list) != maxBreaches+21 || !slices.ContainsFunc(list, func(b Breach) bool { return b.Policy == "deploy:strict" }) {
		t.Fatalf("%d breaches decided on", len(list))
	}
	if n := len(shown(list)); n != maxBreaches {
		t.Fatalf("%d breaches shown", n)
	}
	if text := admissionText("stack shop", "web-01", list, strings.Repeat("0", 64)); !strings.Contains(text, "and 21 more") {
		t.Fatal("the approval does not say that there is more")
	}
}
