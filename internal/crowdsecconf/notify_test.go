package crowdsecconf

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestRenderNotification writes the file through the YAML encoder, with
// fixed formats; the secrets come only from Shared Values and are masked
// in a plan's view.
func TestRenderNotification(t *testing.T) {
	tpl := Template{Kind: TemplateNotifyHTTP, Name: "ops", SecretValue: "HOOK", HeaderValue: "AUTH"}
	rel, b, err := RenderNotification(tpl, SecretValues{URL: "https://hooks.example.com/x?a=1#y:z", Header: "Bearer abc: def"}, false)
	if err != nil || rel != "notifications/wmi-ops.yaml" || !OwnNotification(rel) {
		t.Fatalf("%s %v", rel, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil || doc["url"] != "https://hooks.example.com/x?a=1#y:z" || doc["name"] != "wmi-ops" || doc["type"] != "http" {
		t.Fatalf("%v %s", err, b)
	}
	if h := doc["headers"].(map[string]any); h["Authorization"] != "Bearer abc: def" {
		t.Fatalf("%s", b)
	}
	_, masked, err := RenderNotification(tpl, SecretValues{}, true)
	if err != nil || strings.Contains(string(masked), "hooks.example") || !strings.Contains(string(masked), Mask) {
		t.Fatalf("%v %s", err, masked)
	}
	for _, bad := range []SecretValues{
		{URL: "http://hooks.example.com/x"},
		{URL: "https://user:pw@hooks.example.com/x"},
		{URL: "https://hooks.example.com/x\nformat: evil"},
		{URL: "https://hooks.example.com/x", Header: "a\nb: c"},
		{URL: "javascript:alert(1)"},
		{URL: "https://169.254.169.254/latest/meta-data"},
		{URL: "https://[fe80::1]/x"},
		{URL: "https://[::ffff:169.254.169.254]/x"},
		{URL: "https://[fd00:ec2::254]/x"},
		{URL: "https://127.0.0.1/x"},
		{URL: "https://metadata.google.internal/x"},
		{URL: "https://localhost/x"},
	} {
		if _, _, err := RenderNotification(tpl, bad, false); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	for _, bad := range []Template{
		{Kind: TemplateNotifySlack, Name: "Ops", SecretValue: "HOOK"},
		{Kind: TemplateNotifySlack, Name: "ops", SecretValue: "1HOOK"},
		{Kind: TemplateNotifySlack, Name: "ops", SecretValue: "HOOK", HeaderValue: "AUTH"},
		{Kind: "notification-exec", Name: "ops", SecretValue: "HOOK"},
	} {
		if _, _, err := RenderNotification(bad, SecretValues{URL: "https://h.example/x"}, false); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	for rel, own := range map[string]bool{"notifications/wmi-ops.yaml": true, "notifications/slack.yaml": false, "notifications/wmi-../x.yaml": false, "notifications/wmi-ops.yml": false} {
		if OwnNotification(rel) != own {
			t.Fatalf("%s", rel)
		}
	}
}
