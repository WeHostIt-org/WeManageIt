package software

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
)

// CycloneDX writes a Server's or Stack's inventory as one CycloneDX 1.6
// document: a component per SBOM (the host, each image) with its packages
// nested under it.
func CycloneDX(inv Inventory, now time.Time) ([]byte, error) {
	type license struct {
		License struct {
			Name string `json:"name"`
		} `json:"license"`
	}
	type component struct {
		Type       string      `json:"type"`
		Ref        string      `json:"bom-ref"`
		Name       string      `json:"name"`
		Version    string      `json:"version,omitempty"`
		PURL       string      `json:"purl,omitempty"`
		Licenses   []license   `json:"licenses,omitempty"`
		Components []component `json:"components,omitempty"`
	}
	type dependency struct {
		Ref       string   `json:"ref"`
		DependsOn []string `json:"dependsOn"`
	}
	byArtifact := map[string][]Package{}
	for _, p := range inv.Packages {
		byArtifact[p.ArtifactID] = append(byArtifact[p.ArtifactID], p)
	}
	target := component{Type: "platform", Ref: inv.Kind + ":" + inv.ID, Name: inv.Name}
	if inv.Kind == "stack" {
		target.Type = "application"
	}
	deps := []dependency{{Ref: target.Ref, DependsOn: []string{}}}
	components := []component{}
	for _, a := range inv.Artifacts {
		c := component{Type: "container", Ref: "artifact:" + a.ID, Name: a.Name, Components: []component{}}
		if a.Kind == "host" {
			c.Type, c.Version = "operating-system", a.OS
		}
		for _, p := range byArtifact[a.ID] {
			pc := component{Type: "library", Ref: a.ID + "/" + p.Ref, Name: p.Name, Version: p.Version, PURL: p.PURL}
			for _, l := range p.Licenses {
				var x license
				x.License.Name = l
				pc.Licenses = append(pc.Licenses, x)
			}
			c.Components = append(c.Components, pc)
		}
		deps[0].DependsOn = append(deps[0].DependsOn, c.Ref)
		components = append(components, c)
	}
	doc := map[string]any{
		"$schema":      "http://cyclonedx.org/schema/bom-1.6.schema.json",
		"bomFormat":    "CycloneDX",
		"specVersion":  "1.6",
		"serialNumber": "urn:uuid:" + platform.ID(),
		"version":      1,
		"metadata": map[string]any{
			"timestamp": now.UTC().Format(time.RFC3339),
			"tools":     map[string]any{"components": []map[string]string{{"type": "application", "name": edition.Product()}}},
			"component": target,
		},
		"components":   components,
		"dependencies": deps,
	}
	return json.MarshalIndent(doc, "", "  ")
}

// spdxLicense is a license an SPDX license expression can carry as it is.
var spdxLicense = regexp.MustCompile(`^[A-Za-z0-9.+-]+( (AND|OR|WITH) [A-Za-z0-9.+-]+)*$`)

// SPDX writes a Server's or Stack's inventory as one SPDX 2.3 JSON
// document: the Server or Stack CONTAINS each SBOM, which CONTAINS its
// packages.
func SPDX(inv Inventory, now time.Time) ([]byte, error) {
	type ref struct {
		Category string `json:"referenceCategory"`
		Type     string `json:"referenceType"`
		Locator  string `json:"referenceLocator"`
	}
	type pkg struct {
		ID           string `json:"SPDXID"`
		Name         string `json:"name"`
		Version      string `json:"versionInfo,omitempty"`
		Download     string `json:"downloadLocation"`
		Files        bool   `json:"filesAnalyzed"`
		Concluded    string `json:"licenseConcluded"`
		Declared     string `json:"licenseDeclared"`
		Comments     string `json:"licenseComments,omitempty"`
		Purpose      string `json:"primaryPackagePurpose,omitempty"`
		ExternalRefs []ref  `json:"externalRefs,omitempty"`
	}
	type relationship struct {
		Element string `json:"spdxElementId"`
		Type    string `json:"relationshipType"`
		Related string `json:"relatedSpdxElement"`
	}
	target := pkg{ID: "SPDXRef-Target", Name: inv.Name, Download: "NOASSERTION", Concluded: "NOASSERTION", Declared: "NOASSERTION", Purpose: "DEVICE"}
	if inv.Kind == "stack" {
		target.Purpose = "APPLICATION"
	}
	packages := []pkg{target}
	rels := []relationship{{"SPDXRef-DOCUMENT", "DESCRIBES", target.ID}}
	byArtifact := map[string][]Package{}
	for _, p := range inv.Packages {
		byArtifact[p.ArtifactID] = append(byArtifact[p.ArtifactID], p)
	}
	n := 0
	for i, a := range inv.Artifacts {
		ap := pkg{ID: "SPDXRef-SBOM-" + strconv.Itoa(i+1), Name: a.Name, Download: "NOASSERTION", Concluded: "NOASSERTION", Declared: "NOASSERTION", Purpose: "CONTAINER"}
		if a.Kind == "host" {
			ap.Purpose, ap.Version = "OPERATING-SYSTEM", a.OS
		}
		packages = append(packages, ap)
		rels = append(rels, relationship{target.ID, "CONTAINS", ap.ID})
		for _, p := range byArtifact[a.ID] {
			n++
			x := pkg{ID: "SPDXRef-Package-" + strconv.Itoa(n), Name: p.Name, Version: p.Version, Download: "NOASSERTION", Concluded: "NOASSERTION", Declared: "NOASSERTION", Purpose: "LIBRARY"}
			if len(p.Licenses) == 1 && spdxLicense.MatchString(p.Licenses[0]) {
				x.Declared = p.Licenses[0]
			} else if len(p.Licenses) > 0 {
				b, _ := json.Marshal(p.Licenses)
				x.Comments = "Reported licenses: " + string(b)
			}
			if p.PURL != "" {
				x.ExternalRefs = []ref{{"PACKAGE-MANAGER", "purl", p.PURL}}
			}
			packages = append(packages, x)
			rels = append(rels, relationship{ap.ID, "CONTAINS", x.ID})
		}
	}
	doc := map[string]any{
		"spdxVersion":       "SPDX-2.3",
		"dataLicense":       "CC0-1.0",
		"SPDXID":            "SPDXRef-DOCUMENT",
		"name":              inv.Name,
		"documentNamespace": "https://spdx.wemanageit.invalid/" + inv.Kind + "/" + inv.ID + "/" + platform.ID(),
		"creationInfo":      map[string]any{"created": now.UTC().Format(time.RFC3339), "creators": []string{"Tool: " + edition.Product()}},
		"packages":          packages,
		"relationships":     rels,
	}
	return json.MarshalIndent(doc, "", "  ")
}

var fileName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (m *Module) export(w http.ResponseWriter, r *http.Request, kind string) {
	if !reader(w, r) {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "cyclonedx"
	}
	if format != "cyclonedx" && format != "spdx" {
		platform.Error(w, 400, "format is cyclonedx or spdx")
		return
	}
	inv, err := m.Inventory(r.Context(), platform.CurrentUser(r), kind, r.PathValue("id"), Filter{}, 0, 0)
	if err != nil {
		m.inventoryError(w, err)
		return
	}
	var b []byte
	if format == "spdx" {
		b, err = SPDX(inv, time.Now())
	} else {
		b, err = CycloneDX(inv, time.Now())
	}
	if err != nil {
		platform.Error(w, 500, "Could not write the SBOM")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fileName.ReplaceAllString(inv.Name, "-")+"-software."+format+`.json"`)
	platform.Audit(m.DB, r, "software.export", kind+"/"+inv.ID, "success")
	w.Write(b)
}

func (m *Module) exportServer(w http.ResponseWriter, r *http.Request) { m.export(w, r, "server") }
func (m *Module) exportStack(w http.ResponseWriter, r *http.Request)  { m.export(w, r, "stack") }
