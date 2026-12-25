package software

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Component is one package of an SBOM.
type Component struct {
	Ref       string   `json:"ref"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Ecosystem string   `json:"ecosystem"`
	PURL      string   `json:"purl"`
	Licenses  []string `json:"licenses"`
	// Source is the source package (openssl for libssl3), when it differs.
	Source string `json:"source,omitempty"`
	Layer  string `json:"layer,omitempty"`
}

// Parsed is what an SBOM lists: its packages and operating system.
type Parsed struct {
	// Format is cyclonedx or spdx.
	Format     string
	OS         string
	Components []Component
}

// maxComponents bounds what one SBOM may add to the index.
const maxComponents = 50000

// Parse reads a CycloneDX or SPDX JSON SBOM.
func Parse(b []byte) (Parsed, error) {
	var head struct {
		BOMFormat   string `json:"bomFormat"`
		SPDXVersion string `json:"spdxVersion"`
	}
	if json.Unmarshal(b, &head) != nil {
		return Parsed{}, errors.New("The SBOM is not JSON")
	}
	var p Parsed
	var err error
	switch {
	case head.BOMFormat == "CycloneDX":
		p, err = parseCycloneDX(b)
		p.Format = "cyclonedx"
	case head.SPDXVersion != "":
		p, err = parseSPDX(b)
		p.Format = "spdx"
	default:
		return Parsed{}, errors.New("Use a CycloneDX or SPDX JSON SBOM")
	}
	if err != nil {
		return p, err
	}
	// One row per reference; SBOMs list the same package under several
	// parents.
	seen := map[string]bool{}
	out := p.Components[:0]
	for _, c := range p.Components {
		if c.Name == "" || seen[c.Ref] {
			continue
		}
		seen[c.Ref] = true
		out = append(out, c)
	}
	if len(out) > maxComponents {
		out = out[:maxComponents]
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return VersionKey(out[i].Version) < VersionKey(out[j].Version)
	})
	p.Components = out
	return p, nil
}

type cdxComponent struct {
	Ref      string `json:"bom-ref"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Group    string `json:"group"`
	Version  string `json:"version"`
	PURL     string `json:"purl"`
	Licenses []struct {
		License struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"license"`
		Expression string `json:"expression"`
	} `json:"licenses"`
	Properties []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"properties"`
	Components []cdxComponent `json:"components"`
}

func parseCycloneDX(b []byte) (Parsed, error) {
	var doc struct {
		Metadata struct {
			Component *cdxComponent `json:"component"`
		} `json:"metadata"`
		Components []cdxComponent `json:"components"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Parsed{}, errors.New("The CycloneDX SBOM could not be read")
	}
	var p Parsed
	var walk func([]cdxComponent)
	walk = func(list []cdxComponent) {
		for _, c := range list {
			walk(c.Components)
			switch c.Type {
			case "operating-system":
				if p.OS == "" {
					p.OS = strings.TrimSpace(c.Name + " " + c.Version)
				}
				continue
			case "application", "container", "file", "platform", "device", "firmware", "data", "machine-learning-model", "cryptographic-asset":
				// Lock files, binaries and images hold the packages; they are
				// not packages themselves.
				continue
			}
			if c.Version == "" && c.PURL == "" {
				continue
			}
			name := c.Name
			if c.Group != "" && !strings.Contains(name, "/") && !strings.Contains(name, ":") {
				name = c.Group + "/" + name
			}
			out := Component{Ref: c.Ref, Name: name, Version: c.Version, PURL: c.PURL, Ecosystem: Ecosystem(c.PURL), Licenses: []string{}}
			if out.Ref == "" {
				out.Ref = c.PURL
				if out.Ref == "" {
					out.Ref = name + "@" + c.Version
				}
			}
			for _, l := range c.Licenses {
				switch {
				case l.Expression != "":
					out.Licenses = append(out.Licenses, l.Expression)
				case l.License.ID != "":
					out.Licenses = append(out.Licenses, l.License.ID)
				case l.License.Name != "":
					out.Licenses = append(out.Licenses, l.License.Name)
				}
			}
			for _, pr := range c.Properties {
				switch pr.Name {
				case "aquasecurity:trivy:SrcName":
					if !strings.EqualFold(pr.Value, c.Name) {
						out.Source = pr.Value
					}
				case "aquasecurity:trivy:LayerDiffID":
					out.Layer = pr.Value
				case "aquasecurity:trivy:PkgType":
					if out.Ecosystem == "" {
						out.Ecosystem = pr.Value
					}
				}
			}
			p.Components = append(p.Components, out)
		}
	}
	walk(doc.Components)
	return p, nil
}

func parseSPDX(b []byte) (Parsed, error) {
	var doc struct {
		Packages []struct {
			ID           string `json:"SPDXID"`
			Name         string `json:"name"`
			Version      string `json:"versionInfo"`
			Purpose      string `json:"primaryPackagePurpose"`
			Concluded    string `json:"licenseConcluded"`
			Declared     string `json:"licenseDeclared"`
			SourceInfo   string `json:"sourceInfo"`
			ExternalRefs []struct {
				Type    string `json:"referenceType"`
				Locator string `json:"referenceLocator"`
			} `json:"externalRefs"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Parsed{}, errors.New("The SPDX SBOM could not be read")
	}
	var p Parsed
	for _, pkg := range doc.Packages {
		if pkg.Purpose == "OPERATING-SYSTEM" {
			if p.OS == "" {
				p.OS = strings.TrimSpace(pkg.Name + " " + pkg.Version)
			}
			continue
		}
		if pkg.Purpose == "CONTAINER" || pkg.Purpose == "APPLICATION" || pkg.Purpose == "FILE" || pkg.Version == "" {
			continue
		}
		c := Component{Ref: pkg.ID, Name: pkg.Name, Version: pkg.Version, Licenses: []string{}}
		for _, r := range pkg.ExternalRefs {
			if r.Type == "purl" {
				c.PURL = r.Locator
			}
		}
		c.Ecosystem = Ecosystem(c.PURL)
		for _, l := range []string{pkg.Concluded, pkg.Declared} {
			if l != "" && l != "NOASSERTION" && l != "NONE" {
				c.Licenses = append(c.Licenses, l)
				break
			}
		}
		if c.Ref == "" {
			c.Ref = pkg.Name + "@" + pkg.Version
		}
		p.Components = append(p.Components, c)
	}
	return p, nil
}

// Ecosystem is a package URL's type (deb, apk, rpm, npm, pypi, golang…),
// with the distribution as a qualifier left out.
func Ecosystem(purl string) string {
	rest, ok := strings.CutPrefix(purl, "pkg:")
	if !ok {
		return ""
	}
	t, _, _ := strings.Cut(rest, "/")
	t, _ = url.PathUnescape(t)
	return strings.ToLower(t)
}

// VersionKey makes a version sortable as text: runs of digits are padded
// to ten places, so 3.0.13 sorts after 3.0.9, and since a padded number
// is never a prefix of a different one, "3.0" is a prefix of 3.0.x but
// not of 3.01 or 3.10. A dpkg or rpm epoch ("1:") is left out, so a
// search for 3.0 finds 1:3.0.2. It is close to, not exactly, each
// distribution's own ordering.
func VersionKey(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		v = v[1:]
	}
	if e, rest, ok := strings.Cut(v, ":"); ok && e != "" && allDigits(e) {
		v = rest
	}
	var b strings.Builder
	for i := 0; i < len(v); {
		if v[i] >= '0' && v[i] <= '9' {
			j := i
			for j < len(v) && v[j] >= '0' && v[j] <= '9' {
				j++
			}
			b.WriteString(pad(v[i:j]))
			i = j
			continue
		}
		b.WriteRune(unicode.ToLower(rune(v[i])))
		i++
	}
	key := b.String()
	if len(key) > 200 {
		key = key[:200]
	}
	return key
}

// VersionPrefix is the key prefix of the versions a pattern names: "3.0"
// covers 3.0, 3.0.x and 3.0-1; "3.0.*" and "3.0.x" only 3.0.x.
func VersionPrefix(p string) string {
	p = strings.TrimSuffix(strings.TrimSpace(p), "*")
	if strings.HasSuffix(p, ".x") {
		p = strings.TrimSuffix(p, "x")
	}
	if strings.HasSuffix(p, ".") {
		return VersionKey(strings.TrimSuffix(p, ".")) + "."
	}
	return VersionKey(p)
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func pad(digits string) string {
	digits = strings.TrimLeft(digits, "0")
	if len(digits) > 10 {
		return digits
	}
	n, _ := strconv.Atoi("0" + digits)
	s := strconv.Itoa(n)
	return strings.Repeat("0", 10-len(s)) + s
}
