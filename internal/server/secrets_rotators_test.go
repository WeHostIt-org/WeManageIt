package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/pluginkit"
)

// TestSecretsPluginRotation: a plugin's provider makes the new token. It
// gets the value, so a rotation waits for a second administrator where a
// reveal does, and says where the value goes; whatever fails, the old token
// works and no new one is left that Core knows of.
func TestSecretsPluginRotation(t *testing.T) {
	f := newRotationFixture(t, "secretsplugin")
	const first = "tok-Vq7dTz4mRk9wXc2pLh6s"
	x := f.secret("APP_DB_PASSWORD", first)
	valid, made, calls, fail, digest := map[string]bool{first: true}, 0, []string{}, "", "one"
	f.source.valid[first] = true
	f.app.Secrets.PluginRotators = func(context.Context) ([]secrets.PluginRotator, error) {
		return []secrets.PluginRotator{{Plugin: "dev.example.tokens", Name: "Tokens", Digest: digest, SecretRotator: pluginkit.SecretRotator{ID: "api-token", Label: "Example API Token", Hosts: []string{"api.example.com"},
			Settings: []pluginkit.SecretRotatorSetting{{Name: "url", Label: "Address", Required: true, Egress: true}}, Check: "check", Create: "create", Revoke: "revoke"}}}, nil
	}
	f.app.Secrets.RunRotator = func(_ context.Context, p secrets.PluginRotator, handler string, args map[string]any, hosts, _ []string) (json.RawMessage, error) {
		value, with := fmt.Sprint(args["value"]), fmt.Sprint(args["with"])
		calls = append(calls, handler)
		if p.Digest != digest || !slices.Equal(hosts, []string{"api.example.com", "https://panel.example.com"}) {
			return nil, errors.New("not allowed there")
		}
		if handler == "revoke" && !valid[with] || handler != "revoke" && !valid[value] || fail == handler {
			return nil, errors.New("refused " + value)
		}
		switch handler {
		case "create":
			made++
			// While it is under way the plugin stays what it is.
			if b := f.call(f.admin, "DELETE", "/api/plugins/dev.example.tokens", nil, 409); !strings.Contains(string(b), "APP_DB_PASSWORD") {
				t.Errorf("%s", b)
			}
			next := fmt.Sprintf("tok-Next%dKq7vTz4mRk9wXc2p", made)
			f.plantedMu.Lock()
			f.planted = append(f.planted, next)
			f.plantedMu.Unlock()
			valid[next] = true
			f.source.mu.Lock()
			f.source.valid[next] = true
			f.source.mu.Unlock()
			return json.Marshal(map[string]string{"value": next})
		case "revoke":
			delete(valid, value)
		}
		return json.RawMessage(`{}`), nil
	}
	f.exec(`INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES('dev.example.tokens','1.0.0','community','test','Test','{}','one',''::bytea,'s','admin')`)
	path := "/api/secrets/" + x.ID
	policy := map[string]any{"rotator": "plugin:dev.example.tokens:api-token", "everyDays": 30, "approval": true, "batch": 1, "config": map[string]string{"url": "http://panel.example.com"}, "version": 0}
	f.call(f.admin, "PUT", path+"/rotation", policy, 400) // No TLS.
	policy["config"] = map[string]string{"url": "https://panel.example.com/api"}
	f.call(f.admin, "PUT", path+"/rotation", policy, 200)
	if !strings.Contains(string(f.call(f.admin, "GET", "/api/secret-rotations/rotators", nil, 200)), `"plugin:dev.example.tokens:api-token"`) {
		t.Fatal("the plugin's rotator is not offered")
	}

	r := f.rotate(x.ID)
	second := f.value("APP_DB_PASSWORD")
	if r.State != "succeeded" || second == first || valid[first] || !valid[second] || f.kept(r.ID) != 0 {
		t.Fatalf("%+v", r)
	}
	if want := []string{"check", "create", "check", "check", "revoke"}; !slices.Equal(calls, want) {
		t.Fatalf("calls %v", calls)
	}

	// The provider refuses to make one; or it makes one that is not taken.
	fail = "create"
	if r = f.rotate(x.ID); r.State != "rolled_back" || !strings.Contains(r.Message, "look there") || f.value("APP_DB_PASSWORD") != second || !valid[second] {
		t.Fatalf("create fails: %+v", r)
	}
	fail = ""
	f.broken["web"] = true
	f.stack("web", map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD"})
	if r = f.rotate(x.ID); r.State != "rolled_back" || f.value("APP_DB_PASSWORD") != second || !valid[second] || len(valid) != 1 {
		t.Fatalf("a consumer fails: %+v, %d tokens are valid", r, len(valid))
	}

	// Where a reveal needs a second administrator, this does too, and the
	// approval says where the value goes. A plugin that changed meanwhile
	// gets nothing.
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.SecondApprover = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s.Settings, 200)
	// The Stack has the secret from before the rule and is agreed to first.
	f.decode(f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "Quarterly rotation"}, 202), &r)
	f.approve(f.other, "approve", 200)
	if r = f.settle(r.ID); r.State != "failed" || !strings.Contains(r.Message, "agree that the Stack web") || !valid[second] {
		t.Fatalf("a Stack nobody agreed to: %+v", r)
	}
	f.approve(f.other, "approve", 200)
	var waiting secrets.Run
	f.decode(f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "Quarterly rotation"}, 202), &waiting)
	var text string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT description FROM approvals WHERE run_id::text=$1`, waiting.ID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if waiting.State != "awaiting_approval" || !strings.Contains(text, "api.example.com") || !strings.Contains(text, "https://panel.example.com/api") {
		t.Fatalf("%s: %s", waiting.State, text)
	}
	before := len(calls)
	f.approve(f.admin, "approve", 403)
	digest = "two"
	f.approve(f.other, "approve", 200)
	if r = f.settle(waiting.ID); r.State != "failed" || len(calls) != before+1 || !valid[second] {
		t.Fatalf("another plugin than was approved: %+v", r)
	}
	f.call(f.admin, "DELETE", "/api/plugins/dev.example.tokens", nil, 200)
	f.sweep()
}
