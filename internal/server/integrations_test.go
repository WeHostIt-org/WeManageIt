package server

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestTerraformProvider runs the provider's tests against this Core: every
// resource is created, changed, read back, imported and destroyed through
// the real API. With TERRAFORM naming a terraform or tofu binary, its
// acceptance test runs too. Set WMI_PROVIDER_TEST=1: it needs the
// provider's own modules.
func TestTerraformProvider(t *testing.T) {
	if os.Getenv("WMI_PROVIDER_TEST") == "" {
		t.Skip("WMI_PROVIDER_TEST required")
	}
	incidentFixtureFor = 30 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "provider", "role": "admin", "days": 1}, 201), &key)
	run := func(tests string, env ...string) {
		t.Helper()
		cmd := exec.CommandContext(f.ctx, "go", "test", "-count=1", "-v", "-run", tests, "./...")
		cmd.Dir = "../../integrations/terraform"
		cmd.Env = append(os.Environ(), "WMI_URL="+f.srv.URL, "WMI_API_KEY="+key.Key)
		cmd.Env = append(cmd.Env, env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	run("^TestCore$", "WMI_ACC=1")
	if os.Getenv("TERRAFORM") != "" {
		run("^TestAcceptance$", "TF_ACC=1")
	}
	var settings struct{ Version int }
	f.decode(f.call(f.admin, "GET", "/api/tenancy/settings", nil, 200), &settings)
	f.call(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, 200)
	run("^TestCore$/^wemanageit_tenant", "WMI_ACC=1", "WMI_TEST_TENANTS=1")
}
