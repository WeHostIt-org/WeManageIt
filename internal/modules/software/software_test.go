package software

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/search/query"
)

// trivyImage is shaped like Trivy's CycloneDX output for a Debian image
// with a Node.js application.
const trivyImage = `{"bomFormat":"CycloneDX","specVersion":"1.6","metadata":{"component":{"type":"container","name":"web:1"}},
"components":[
 {"bom-ref":"os","type":"operating-system","name":"debian","version":"12.5"},
 {"bom-ref":"pkg:deb/debian/libssl3@3.0.13-1~deb12u1?arch=amd64&distro=debian-12.5","type":"library","name":"libssl3","version":"3.0.13-1~deb12u1",
  "purl":"pkg:deb/debian/libssl3@3.0.13-1~deb12u1?arch=amd64&distro=debian-12.5","licenses":[{"license":{"name":"Apache-2.0"}}],
  "properties":[{"name":"aquasecurity:trivy:SrcName","value":"openssl"},{"name":"aquasecurity:trivy:LayerDiffID","value":"sha256:abc"},{"name":"aquasecurity:trivy:PkgType","value":"debian"}]},
 {"bom-ref":"pkg:deb/debian/bash@5.2.15-2+b2","type":"library","name":"bash","version":"5.2.15-2+b2","purl":"pkg:deb/debian/bash@5.2.15-2+b2",
  "licenses":[{"expression":"GPL-3.0-or-later"}],"properties":[{"name":"aquasecurity:trivy:SrcName","value":"bash"}]},
 {"bom-ref":"app","type":"application","name":"app/package-lock.json","components":[
  {"bom-ref":"pkg:npm/%40types/node@20.1.0","type":"library","group":"@types","name":"node","version":"20.1.0","purl":"pkg:npm/%40types/node@20.1.0"},
  {"bom-ref":"pkg:npm/express@4.18.2","type":"library","name":"express","version":"4.18.2","purl":"pkg:npm/express@4.18.2"}]},
 {"bom-ref":"pkg:npm/express@4.18.2","type":"library","name":"express","version":"4.18.2","purl":"pkg:npm/express@4.18.2"},
 {"bom-ref":"nameless","type":"library","name":"","version":"1"}
]}`

func TestParseCycloneDX(t *testing.T) {
	p, err := Parse([]byte(trivyImage))
	if err != nil {
		t.Fatal(err)
	}
	if p.OS != "debian 12.5" {
		t.Fatalf("os %q", p.OS)
	}
	names := []string{}
	for _, c := range p.Components {
		names = append(names, c.Name)
	}
	// Sorted, without the application, duplicates or nameless entries.
	if !slices.Equal(names, []string{"@types/node", "bash", "express", "libssl3"}) {
		t.Fatalf("components %q", names)
	}
	ssl := p.Components[3]
	if ssl.Source != "openssl" || ssl.Ecosystem != "deb" || ssl.Layer != "sha256:abc" || !slices.Equal(ssl.Licenses, []string{"Apache-2.0"}) {
		t.Fatalf("libssl3 %+v", ssl)
	}
	if bash := p.Components[1]; bash.Source != "" || !slices.Equal(bash.Licenses, []string{"GPL-3.0-or-later"}) {
		t.Fatalf("bash %+v", bash)
	}
	if p.Components[0].Ecosystem != "npm" {
		t.Fatalf("npm %+v", p.Components[0])
	}
}

func TestParseSPDXAndErrors(t *testing.T) {
	p, err := Parse([]byte(`{"spdxVersion":"SPDX-2.3","packages":[
 {"SPDXID":"SPDXRef-os","name":"alpine","versionInfo":"3.19.1","primaryPackagePurpose":"OPERATING-SYSTEM"},
 {"SPDXID":"SPDXRef-1","name":"busybox","versionInfo":"1.36.1-r15","licenseConcluded":"NOASSERTION","licenseDeclared":"GPL-2.0-only",
  "externalRefs":[{"referenceCategory":"PACKAGE-MANAGER","referenceType":"purl","referenceLocator":"pkg:apk/alpine/busybox@1.36.1-r15"}]},
 {"SPDXID":"SPDXRef-2","name":"image","primaryPackagePurpose":"CONTAINER","versionInfo":"1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.OS != "alpine 3.19.1" || len(p.Components) != 1 || p.Components[0].Ecosystem != "apk" || p.Components[0].Licenses[0] != "GPL-2.0-only" {
		t.Fatalf("spdx %+v", p)
	}
	for _, bad := range []string{"not json", `{"hello":1}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}

func TestVersionKey(t *testing.T) {
	ordered := []string{"1.9", "1.10", "2.0", "3.0", "3.0-1", "3.0.2", "3.0.9", "3.0.13-1~deb12u1", "3.1.0", "10.0"}
	for i := 1; i < len(ordered); i++ {
		if VersionKey(ordered[i-1]) >= VersionKey(ordered[i]) {
			t.Fatalf("%s should sort before %s", ordered[i-1], ordered[i])
		}
	}
	if VersionKey("v1.2.3") != VersionKey("1.2.3") || VersionKey("1:3.0.2") != VersionKey("3.0.2") {
		t.Fatal("v prefix and epochs are left out")
	}
	cases := []struct {
		pattern, version string
		match            bool
	}{
		{"3.0", "3.0", true}, {"3.0", "3.0.13-1~deb12u1", true}, {"3.0", "1:3.0.2", true}, {"3.0", "3.01", false}, {"3.0", "3.10", false},
		{"3.0.*", "3.0.13", true}, {"3.0.*", "3.0", false}, {"3.0.x", "3.0.1", true}, {"3", "30.1", false}, {"3", "3.2", true},
	}
	for _, c := range cases {
		if got := strings.HasPrefix(VersionKey(c.version), VersionPrefix(c.pattern)); got != c.match {
			t.Errorf("%s ~ %s: %v", c.pattern, c.version, got)
		}
	}
}

func TestWhere(t *testing.T) {
	var a args
	where, err := Filter{Query: "ss_l%", Name: "OpenSSL", Version: ">=3.0.10", Ecosystem: "deb", License: "apache", Artifact: "x"}.where(&a)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lower(c.name) LIKE $1", "lower(c.name)=$2 OR lower(c.source)=$2", "c.version_key>=$3", "c.ecosystem=$4", "c.artifact_id::text=$6"} {
		if !strings.Contains(where, want) {
			t.Errorf("where lacks %q: %s", want, where)
		}
	}
	if a[0] != `%ss\_l\%%` || a[1] != "openssl" || a[2] != VersionKey("3.0.10") {
		t.Fatalf("args %q", a)
	}
	if _, err = (Filter{Version: ">="}).where(&a); err == nil {
		t.Fatal("empty comparison accepted")
	}
}

func TestTextFilter(t *testing.T) {
	n, err := query.Parse("in:software name:openssl version:>=3.0 ecosystem:DEB server:shop ssl")
	if err != nil {
		t.Fatal(err)
	}
	f := textFilter(search.TextQuery{Node: query.Without(n, "in"), Words: []string{"ssl"}})
	if f.Name != "openssl" || f.Version != ">=3.0" || f.Ecosystem != "deb" || f.Server != "shop" || f.Query != "ssl" {
		t.Fatalf("filter %+v", f)
	}
}

func testInventory() Inventory {
	return Inventory{Kind: "server", ID: "s1", Name: "shop", ServerID: "s1",
		Artifacts: []Artifact{{ID: "h", Kind: "host", Name: "shop", OS: "debian 12.5"}, {ID: "i", Kind: "image", Name: "web:1"}},
		Packages: []Package{
			{ArtifactID: "h", Component: Component{Ref: "r1", Name: "libssl3", Version: "3.0.13", PURL: "pkg:deb/debian/libssl3@3.0.13", Licenses: []string{"Apache-2.0"}}},
			{ArtifactID: "i", Component: Component{Ref: "r2", Name: "express", Version: "4.18.2", PURL: "pkg:npm/express@4.18.2", Licenses: []string{"MIT", "custom license"}}},
		}}
}

func TestCycloneDXExport(t *testing.T) {
	b, err := CycloneDX(testInventory(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		BOMFormat, SpecVersion, SerialNumber string
		Metadata                             struct {
			Component struct {
				Ref string `json:"bom-ref"`
			}
		}
		Components []struct {
			Type, Name, Version string
			Ref                 string `json:"bom-ref"`
			Components          []struct{ Name, PURL string }
		}
		Dependencies []struct {
			Ref       string
			DependsOn []string
		}
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.BOMFormat != "CycloneDX" || doc.SpecVersion != "1.6" || !strings.HasPrefix(doc.SerialNumber, "urn:uuid:") || len(doc.Components) != 2 {
		t.Fatalf("cyclonedx %s", b)
	}
	if doc.Components[0].Type != "operating-system" || doc.Components[0].Version != "debian 12.5" || doc.Components[1].Type != "container" ||
		doc.Components[1].Components[0].Name != "express" || len(doc.Dependencies[0].DependsOn) != 2 || doc.Dependencies[0].Ref != doc.Metadata.Component.Ref {
		t.Fatalf("cyclonedx %s", b)
	}
}

func TestSPDXExport(t *testing.T) {
	b, err := SPDX(testInventory(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SPDXVersion string `json:"spdxVersion"`
		Packages    []struct {
			ID           string `json:"SPDXID"`
			Name         string
			Declared     string `json:"licenseDeclared"`
			Comments     string `json:"licenseComments"`
			ExternalRefs []struct{ ReferenceLocator string }
		}
		Relationships []struct{ SPDXElementID, RelationshipType, RelatedSPDXElement string }
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	// The Server, its two SBOMs and two packages.
	if doc.SPDXVersion != "SPDX-2.3" || len(doc.Packages) != 5 || len(doc.Relationships) != 5 || doc.Relationships[0].RelationshipType != "DESCRIBES" {
		t.Fatalf("spdx %s", b)
	}
	if p := doc.Packages[2]; p.Name != "libssl3" || p.Declared != "Apache-2.0" || p.ExternalRefs[0].ReferenceLocator != "pkg:deb/debian/libssl3@3.0.13" {
		t.Fatalf("libssl3 %+v", p)
	}
	// Two licenses, one not an SPDX expression: kept as a comment.
	if p := doc.Packages[4]; p.Declared != "NOASSERTION" || !strings.Contains(p.Comments, "custom license") {
		t.Fatalf("express %+v", p)
	}
}
