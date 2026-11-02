package addons

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/templates"
)

// TestOpenBaoEntry: Core's managed parameters are neither shown nor
// accepted, and the definition renders with a multi-line certificate as
// a valid Compose file.
func TestOpenBaoEntry(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	a, ok := find(c, "openbao")
	if !ok || a.Lifecycle != "openbao" || len(a.Images) != 1 || !strings.HasPrefix(a.Images[0], "openbao/openbao:2.7.2@sha256:") {
		t.Fatalf("entry %+v", a.Images)
	}
	v := (&Module{}).view(a, nil)
	for _, p := range v.Parameters {
		if slices.Contains(a.Managed, p.Name) {
			t.Errorf("%s is shown", p.Name)
		}
	}
	if slices.Contains(v.Generated, "SNAPSHOT_TOKEN") {
		t.Error("the snapshot token is offered for entry")
	}
	if _, err := a.values(map[string]string{"TLS_KEY": "mine"}); err == nil {
		t.Error("accepted a managed value")
	}
	cert, key, err := baoCertificate("10.0.0.5")
	if err != nil || !covers(cert, "10.0.0.5") || !covers(cert, "127.0.0.1") || covers(cert, "10.0.0.6") {
		t.Fatal("certificate", err)
	}
	if named, _, _ := baoCertificate("bao.internal"); !covers(named, "bao.internal") {
		t.Fatal("named certificate")
	}
	values, _ := a.values(nil)
	values["TLS_CERT"], values["TLS_KEY"] = cert, key
	for _, p := range a.Parameters {
		if values[p.Name] == "" {
			values[p.Name] = p.Default
		}
	}
	out, err := templates.Render(a.Definition, values)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
		Configs map[string]struct {
			Content string `yaml:"content"`
		} `yaml:"configs"`
	}
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Configs["tls_cert"].Content != cert || doc.Configs["tls_key"].Content != key {
		t.Fatalf("certificate not carried intact:\n%s", out)
	}
	if !strings.Contains(doc.Configs["bao"].Content, `api_addr = "https://127.0.0.1:8200"`) || !strings.Contains(doc.Configs["bao"].Content, `storage "raft"`) {
		t.Fatalf("config:\n%s", doc.Configs["bao"].Content)
	}
	if doc.Services["openbao"].Environment["WMI_SNAPSHOT_TOKEN"] != values["SNAPSHOT_TOKEN"] || len(values["SNAPSHOT_TOKEN"]) != 48 {
		t.Fatal("snapshot token")
	}
}
