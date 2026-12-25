package supplychain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/imageref"
	"wemanageit/internal/signing"
	"wemanageit/internal/signing/signtest"
)

func TestLicences(t *testing.T) {
	s := Settings{AllowLicences: []string{"MIT", "Apache-2.0", "BSD-*", "GPL-2.0-only WITH Classpath-exception-2.0"}, DenyLicences: []string{"AGPL-*", "GPL-*", "SSPL-1.0"}}
	for text, want := range map[string]string{
		"MIT":                                  Allowed,
		"mit":                                  Allowed,
		"BSD-3-Clause":                         Allowed,
		"AGPL-3.0-only":                        Denied,
		"MIT OR AGPL-3.0-only":                 Allowed,
		"MIT AND AGPL-3.0-only":                Denied,
		"(MIT OR GPL-3.0-only) AND Apache-2.0": Allowed,
		"MIT OR GPL-3.0-only AND SSPL-1.0":     Allowed,
		"(MIT OR GPL-3.0-only) AND SSPL-1.0":   Denied,
		"GPL-2.0-only WITH Classpath-exception-2.0": Allowed,
		"GPL-2.0-only WITH Other-exception":         Denied,
		"MPL-2.0":                                   Unlisted,
		"MIT AND MPL-2.0":                           Unlisted,
		"NOASSERTION":                               NoData,
		"":                                          NoData,
		"GNU General Public License":                Unlisted,
		"MIT OR":                                    Unlisted, // not an expression: an unknown name
		strings.Repeat("(", 200) + "MIT" + strings.Repeat(")", 200): Unlisted,
	} {
		if got := s.expression(text); got != want {
			t.Errorf("%.60q is %s, not %s", text, got, want)
		}
	}
	// Every entry of a component counts, and none is not "allowed".
	if s.judge([]string{"MIT", "AGPL-3.0-only"}) != Denied || s.judge(nil) != NoData {
		t.Error("entries")
	}
	if open := (Settings{DenyLicences: []string{"AGPL-*"}}); open.expression("MPL-2.0") != Allowed || open.expression("AGPL-3.0-or-later") != Denied {
		t.Error("without an allow list")
	}
	now := time.Now()
	list := []LicenceException{{Component: "ghost*", Licence: "agpl-*", ExpiresAt: now.Add(time.Hour)}, {Component: "old", Licence: "*", ExpiresAt: now, Expired: true}}
	for name, want := range map[string]string{"ghostscript": Excepted, "old": Denied, "other": Denied} {
		r := LicenceRow{Name: name, Licences: []string{"AGPL-3.0-only"}, Verdict: Denied}
		if r.except(list); r.Verdict != want || (r.Until != nil) != (want == Excepted) {
			t.Errorf("%s %+v", name, r)
		}
	}
}

func TestPURL(t *testing.T) {
	for in, want := range map[string]string{
		"pkg:npm/%40scope/web@1.2.3":                         "pkg:npm/%40scope/web@1.2.3",
		"pkg:npm/@scope/web@1.2.3":                           "pkg:npm/%40scope/web@1.2.3",
		"pkg:PyPI/Typing_Extensions@4":                       "pkg:pypi/typing-extensions@4",
		"pkg:deb/Debian/openssl@3.0.11-1~deb12u2?arch=amd64": "pkg:deb/debian/openssl@3.0.11-1~deb12u2",
		"pkg:golang/github.com/a/B@v1#sub":                   "pkg:golang/github.com/a/B@v1",
		"pkg:maven/org.example/core":                         "pkg:maven/org.example/core",
	} {
		p, ok := ParsePURL(in)
		if !ok || p.String() != want {
			t.Errorf("%s is %s, not %s", in, p.String(), want)
		}
		if again, ok := ParsePURL(want); !ok || again.String() != want {
			t.Errorf("%s changes again: %s", want, again.String())
		}
	}
	for _, bad := range []string{"", "openssl", "pkg:", "pkg:npm", "pkg:npm/", "pkg:npm//web", "pkg:npm/%zz", "pkg:npm/" + strings.Repeat("a", 3000)} {
		if p, ok := ParsePURL(bad); ok {
			t.Errorf("%.40q is %+v", bad, p)
		}
	}
	if p, _ := ParsePURL("pkg:maven/org.example/core@1"); p.Package() != "org.example:core" {
		t.Error(p.Package())
	}
}

func TestVEX(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	list, skipped, err := readVEX([]byte(`{"@context":"https://openvex.dev/ns/v0.2.0","author":"Example","timestamp":"2026-12-01T00:00:00Z","statements":[
 {"vulnerability":{"name":"CVE-2026-1"},"products":[{"@id":"pkg:oci/web@` + strings.ReplaceAll(digest, ":", "%3A") + `?repository_url=registry.example.com/team/web","subcomponents":[{"@id":"pkg:deb/debian/openssl@3.0.1"}]}],"status":"not_affected","justification":"vulnerable_code_not_present"},
 {"vulnerability":"CVE-2026-2","products":["registry.example.com/team/web",{"@id":"pkg:npm/left-pad@1"}],"status":"fixed"}]}`))
	if err != nil || len(list) != 2 || skipped != 1 {
		t.Fatalf("%v %d %+v", err, skipped, list)
	}
	if list[0].Product != "registry.example.com/team/web@"+digest || list[0].Package != "pkg:deb/debian/openssl@3.0.1" || list[1].Vulnerability != "CVE-2026-2" || list[0].StatedAt.Year() != 2026 {
		t.Fatalf("%+v", list)
	}
	list, skipped, err = readVEX([]byte(`{"bomFormat":"CycloneDX","metadata":{"component":{"bom-ref":"root","purl":"pkg:oci/web?repository_url=registry.example.com/team/web"}},"components":[{"bom-ref":"c","purl":"pkg:npm/lodash@4"}],"vulnerabilities":[
 {"id":"CVE-2026-3","analysis":{"state":"false_positive"},"affects":[{"ref":"c"},{"ref":"gone"}]},{"id":"CVE-2026-4","analysis":{"state":"exploitable"},"affects":[{"ref":"root"}]},{"id":"CVE-2026-5","affects":[{"ref":"c"}]}]}`))
	// A reference that is not in the document must not widen to the image.
	if err != nil || len(list) != 2 || skipped != 1 || list[0].Package != "pkg:npm/lodash@4" || list[0].Status != "not_affected" || list[1].Status != "affected" || list[1].Package != "" {
		t.Fatalf("%v %d %+v", err, skipped, list)
	}
	for _, bad := range []string{"", "[]", "{}", `{"@context":"https://example.com"}`, `{"@context":"https://openvex.dev/ns","statements":1}`} {
		if _, _, err := readVEX([]byte(bad)); err == nil {
			t.Errorf("read %q", bad)
		}
	}

	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := VEX{Vulnerability: "CVE-2026-1", Product: "web", Status: "not_affected", Justification: "component_not_present"}
	if err := good.validate(now); err != nil || good.Product != "docker.io/library/web" || !good.ExpiresAt.Equal(now.AddDate(1, 0, 0)) {
		t.Fatalf("%v %+v", err, good)
	}
	for name, change := range map[string]func(*VEX){
		"no reason":      func(v *VEX) { v.Justification = "" },
		"unknown reason": func(v *VEX) { v.Justification = "because" },
		"unknown status": func(v *VEX) { v.Status = "fine" },
		"no image":       func(v *VEX) { v.Product = "$(x)" },
		"two years":      func(v *VEX) { v.ExpiresAt = now.AddDate(2, 0, 0) },
		"long":           func(v *VEX) { v.Detail = strings.Repeat("a", 3000) },
		"no advisory":    func(v *VEX) { v.Vulnerability = "" },
	} {
		v := good
		if change(&v); v.validate(now) == nil {
			t.Errorf("%s was taken", name)
		}
	}

	// The newest statement counts, per vulnerability, image and package.
	about := []VEX{{Vulnerability: "CVE-1", Product: "a", Status: "affected"}, {Vulnerability: "cve-1", Product: "a", Status: "not_affected"}, {Vulnerability: "CVE-1", Product: "a", Package: "p"}}
	if current(about); !about[0].Current || about[1].Current || !about[2].Current {
		t.Fatalf("%+v", about)
	}
	// What is written can be read back.
	var b bytes.Buffer
	about = []VEX{{Vulnerability: "CVE-1", Product: "registry.example.com/team/web@" + digest, Package: "pkg:npm/a@1", Status: "not_affected", Justification: "component_not_present", StatedAt: now, Current: true}, {Vulnerability: "CVE-2", Product: "b", Status: "affected"}}
	if err := openVEX(about, "00000000-0000-0000-0000-000000000001", now, &b); err != nil {
		t.Fatal(err)
	}
	back, skipped, err := readVEX(b.Bytes())
	if err != nil || skipped != 0 || len(back) != 1 || back[0].about() != about[0].about() || back[0].Justification != about[0].Justification {
		t.Fatalf("%v %+v", err, back)
	}
}

func TestReleases(t *testing.T) {
	s := Settings{Releases: []Release{{"debian 1", "2000-01-01"}, {"debian 12", "2028-06-30"}, {"alpine 3.1", "2016-01-01"}, {"alpine 3.18", "2025-05-09"}}}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for system, want := range map[string]Release{"Debian 12.5": {"2028-06-30", ""}, "debian 12": {"2028-06-30", ""}, "alpine 3.18.4": {"2025-05-09", "ended"}, "alpine 3.180": {}, "": {}, "ubuntu 24.04": {}} {
		if ends, ended := s.release(system, now); ends != want.System || ended != (want.Ends != "") {
			t.Errorf("%s: %s %v", system, ends, ended)
		}
	}
	if _, ended := s.release("alpine 3.18", time.Date(2025, 5, 9, 12, 0, 0, 0, time.UTC)); ended {
		t.Error("ended on its last day")
	}
}

func TestSettings(t *testing.T) {
	good := func() Settings {
		return Settings{PublicHosts: []string{" GHCR.io "}, RecheckHours: 24, SBOMLimitMiB: 16, SBOMPerHour: 120, Releases: []Release{{"Debian 12", "2028-06-30"}}}
	}
	if s := good(); s.validate() != nil || s.PublicHosts[0] != "ghcr.io" || s.Releases[0].System != "debian 12" || s.AllowLicences == nil {
		t.Fatalf("%+v", s)
	}
	for name, change := range map[string]func(*Settings){
		"address": func(s *Settings) { s.PublicHosts = []string{"https://ghcr.io/x"} },
		"never":   func(s *Settings) { s.RecheckHours = 0 },
		"date":    func(s *Settings) { s.Releases[0].Ends = "soon" },
		"large":   func(s *Settings) { s.SBOMLimitMiB = 65 },
		"often":   func(s *Settings) { s.SBOMPerHour = 0 },
		"control": func(s *Settings) { s.DenyLicences = []string{"a\nb"} },
	} {
		s := good()
		if change(&s); s.validate() == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// TestHandedIn: a person hands in so many lists an hour, whoever else does.
func TestHandedIn(t *testing.T) {
	var h handedIn
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, want := range []bool{false, false, true} {
		if h.over("ana", 2, now.Add(time.Duration(i)*time.Minute)) != want {
			t.Errorf("list %d", i+1)
		}
	}
	if h.over("ben", 2, now) || h.over("ana", 2, now.Add(61*time.Minute)) {
		t.Error("someone else, or an hour later, was refused")
	}
}

// shelf is a registry in memory.
type shelf struct {
	manifests, blobs map[string][]byte
	referrers        any
	down             error
}

var errGone = errors.New("gone")

func (s *shelf) read(_ context.Context, _, _, kind, ref string, limit int64) ([]byte, error) {
	if s.down != nil {
		return nil, s.down
	}
	b, ok := s.manifests[ref], s.manifests[ref] != nil
	switch kind {
	case "blobs":
		b, ok = s.blobs[ref], s.blobs[ref] != nil
	case "referrers":
		if b, ok = nil, s.referrers != nil; ok {
			b, _ = json.Marshal(s.referrers)
		}
	}
	if !ok {
		return nil, errGone
	}
	if int64(len(b)) > limit {
		return nil, errors.New("too large")
	}
	return b, nil
}

func (s *shelf) blob(b []byte) string {
	d := signing.Digest(b)
	s.blobs[d] = b
	return d
}

// add puts a layer on the manifest under a tag.
func (s *shelf) add(tag string, content []byte, annotations map[string]string) {
	var m manifest
	_ = json.Unmarshal(s.manifests[tag], &m)
	m.Layers = append(m.Layers, layer{Digest: s.blob(content), Size: int64(len(content)), Annotations: annotations})
	s.manifests[tag], _ = json.Marshal(m)
}

func TestCheck(t *testing.T) {
	digest, other := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	tag := strings.Replace(digest, ":", "-", 1)
	key, stranger := signtest.NewKey(t), signtest.NewKey(t)
	authority := signtest.NewAuthority(t)
	pipeline := signtest.Identity{Authority: authority, Subject: "https://git.example.com/team/web//.ci.yml@refs/heads/main", Issuer: "https://git.example.com", Repository: "https://git.example.com/team/web"}
	public, err := signing.ParseKey(key.PEM)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := signing.ParseAuthority("ca", "Authority", authority.Certificates, authority.Logs)
	if err != nil {
		t.Fatal(err)
	}
	trust := signing.Trust{Keys: []signing.Key{{ID: "key", Name: "Release", Public: public}}, Authorities: []signing.Authority{trusted}}
	run := func(fill func(*shelf)) (Check, error) {
		s := &shelf{manifests: map[string][]byte{}, blobs: map[string][]byte{}}
		fill(s)
		m := &Module{Content: s.read, Missing: errGone}
		return m.check(context.Background(), "", "registry.example.com/team/web", digest, trust)
	}
	state := func(name, want string, fill func(*shelf)) Check {
		t.Helper()
		c, err := run(fill)
		if err != nil || c.State != want {
			t.Fatalf("%s: %v %+v", name, err, c)
		}
		return c
	}
	sign := func(k signtest.Key, of string) func(*shelf) {
		return func(s *shelf) { b, a := k.Sign(of); s.add(tag+".sig", b, a) }
	}
	state("nothing", Unsigned, func(*shelf) {})
	byKey := state("our key", Verified, sign(key, digest))
	if byKey.Signers[0].Root != "key" {
		t.Fatalf("%+v", byKey.Signers)
	}
	if c := state("another key", Unverified, sign(stranger, digest)); len(c.Problems) == 0 {
		t.Fatal("no reason given")
	}
	// A real signature moved over from another image proves nothing.
	state("another image", Unverified, sign(key, other))
	byPipeline := state("a pipeline", Verified, func(s *shelf) { b, a := pipeline.Sign(t, digest); s.add(tag+".sig", b, a) })
	statement := signtest.Provenance(digest, "https://git.example.com/team/web", strings.Repeat("c", 40))
	built := state("provenance", Verified, func(s *shelf) {
		sign(key, digest)(s)
		s.add(tag+".att", key.Attest(statement), nil)
	})
	if len(built.Attestations) != 1 || built.Attestations[0].Repository != "https://git.example.com/team/web" {
		t.Fatalf("%+v", built.Attestations)
	}
	// Attestations by a stranger are left out, and do not count as signed.
	if c := state("strange provenance", Unsigned, func(s *shelf) { s.add(tag+".att", stranger.Attest(statement), nil) }); len(c.Attestations) != 0 || len(c.Problems) == 0 {
		t.Fatalf("%+v", c)
	}
	bundled := func(s *shelf) any {
		m, _ := json.Marshal(manifest{Layers: []layer{{Digest: s.blob(pipeline.Bundle(t, statement))}}})
		d := signing.Digest(m)
		s.manifests[d] = m
		return manifest{Manifests: []layer{{Digest: d, ArtifactType: "application/vnd.dev.sigstore.bundle.v0.3+json"}}}
	}
	if c := state("a bundle", Unsigned, func(s *shelf) { s.referrers = bundled(s) }); len(c.Attestations) != 1 {
		t.Fatalf("%+v", c)
	}
	if c := state("a bundle by tag", Unsigned, func(s *shelf) { s.manifests[tag], _ = json.Marshal(bundled(s)) }); len(c.Attestations) != 1 {
		t.Fatalf("%+v", c)
	}
	// A registry that does not answer is not an unsigned image, and neither
	// is one that answers nonsense or too much.
	for name, fill := range map[string]func(*shelf){
		"down":     func(s *shelf) { s.down = errors.New("no route") },
		"nonsense": func(s *shelf) { s.manifests[tag+".sig"] = []byte("<html>") },
		"large": func(s *shelf) {
			s.manifests[tag+".sig"], _ = json.Marshal(manifest{Layers: []layer{{Digest: digest, Size: 1 << 40}}})
		},
	} {
		if c, err := run(fill); err == nil {
			t.Errorf("%s: %+v", name, c)
		}
	}

	// Rules on what was found.
	roots := []Root{{ID: "key", Kind: "key"}, {ID: "ca", Kind: "authority"}}
	rule := func(change func(*Rule)) Rule {
		r := Rule{Name: "Signed", Enabled: true, Mode: "block", Images: []string{"registry.example.com/team/*"}}
		change(&r)
		if err := r.validate(roots); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Without signers, any trusted key will do; an authority never does.
	keysOnly := []Root{{ID: "key", Kind: "key"}}
	anyone := Rule{Name: "Signed", Enabled: true, Mode: "block", Images: []string{"registry.example.com/team/*"}}
	if err := anyone.validate(keysOnly); err != nil {
		t.Fatal(err)
	}
	if again := anyone; again.validate(roots) == nil {
		t.Fatal("a rule without signers was taken next to an authority")
	}
	keyOnly := rule(func(r *Rule) { r.Signers = []Signer{{Root: "key"}} })
	team := rule(func(r *Rule) {
		r.Signers = []Signer{{Root: "ca", Subject: "https://git.example.com/team/*", Issuer: "https://git.example.com"}}
	})
	otherTeam := rule(func(r *Rule) {
		r.Signers = []Signer{{Root: "ca", Subject: "https://git.example.com/other/*", Issuer: "https://git.example.com"}}
	})
	otherIssuer := rule(func(r *Rule) {
		r.Signers = []Signer{{Root: "ca", Subject: "https://git.example.com/team/*", Issuer: "https://login.example.com"}}
	})
	either := []Signer{{Root: "key"}, {Root: "ca", Subject: "https://git.example.com/team/*", Issuer: "https://git.example.com"}}
	from := rule(func(r *Rule) { r.Signers, r.Repositories = either, []string{"https://git.example.com/team/*"} })
	elsewhere := rule(func(r *Rule) { r.Signers, r.Repositories = either, []string{"https://git.example.com/other/*"} })
	for _, x := range []struct {
		name string
		r    Rule
		c    Check
		want string
	}{
		{"any key", anyone, byKey, ""}, {"an authority without an identity", anyone, byPipeline, "anyone the rule accepts"}, {"unsigned", anyone, Check{State: Unsigned}, "not signed"},
		{"untrusted", anyone, Check{State: Unverified, Problems: []string{"No."}}, "none of its signatures"},
		{"the key", keyOnly, byKey, ""}, {"a pipeline, not the key", keyOnly, byPipeline, "anyone the rule accepts"},
		{"the team", team, byPipeline, ""}, {"another team", otherTeam, byPipeline, "anyone the rule accepts"}, {"another issuer", otherIssuer, byPipeline, "anyone the rule accepts"},
		{"provenance names it", from, built, ""}, {"the certificate names it", from, byPipeline, ""}, {"no provenance", from, byKey, "nothing trusted says"}, {"built elsewhere", elsewhere, built, "it was built from https://git.example.com/team/web"},
	} {
		if got := x.r.refuses(x.c); (x.want == "") != (got == "") || !strings.Contains(got, x.want) {
			t.Errorf("%s: %q lacks %q", x.name, got, x.want)
		}
	}
	if !anyone.covers("e1", "registry.example.com/team/web") || anyone.covers("e1", "registry.example.com/other/web") {
		t.Error("images")
	}
	if r := rule(func(r *Rule) { r.Signers, r.EnvironmentIDs = either, []string{"e1"} }); r.covers("e2", "registry.example.com/team/web") {
		t.Error("Servers")
	}
	for name, change := range map[string]func(*Rule){
		"any identity":    func(r *Rule) { r.Signers = []Signer{{Root: "ca", Subject: "*", Issuer: "https://git.example.com"}} },
		"any issuer":      func(r *Rule) { r.Signers = []Signer{{Root: "ca", Subject: "https://git.example.com/*", Issuer: "*"}} },
		"unknown root":    func(r *Rule) { r.Signers = []Signer{{Root: "gone"}} },
		"no signers":      func(r *Rule) { r.Signers = nil },
		"no identity":     func(r *Rule) { r.Signers = []Signer{{Root: "ca"}} },
		"no issuer":       func(r *Rule) { r.Signers = []Signer{{Root: "ca", Subject: "https://git.example.com/team/*"}} },
		"no images":       func(r *Rule) { r.Images = nil },
		"any host":        func(r *Rule) { r.Repositories = []string{"https://*/team/web"} },
		"unknown mode":    func(r *Rule) { r.Mode = "ask" },
		"nameless":        func(r *Rule) { r.Name = " " },
		"plain addresses": func(r *Rule) { r.Repositories = []string{"http://git.example.com/a"} },
	} {
		r := Rule{Name: "x", Mode: "warn", Images: []string{"*"}, Signers: []Signer{{Root: "key"}}}
		if change(&r); r.validate(roots) == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestNames(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	if repositoryOf("postgres:16") != "docker.io/library/postgres" || digestIn([]string{"registry.example.com/x@" + d, "postgres@" + d}, "docker.io/library/postgres") != d || digestIn([]string{"registry.example.com/x@" + d}, "docker.io/library/postgres") != "" {
		t.Error("digests")
	}
	for _, x := range []struct {
		pattern, name string
		want          bool
	}{{"*", "docker.io/library/postgres", true}, {"postgres", "docker.io/library/postgres", true}, {"registry.example.com/team/*", "registry.example.com/team/web", true}, {"registry.example.com/team/*", "registry.example.com.evil.example/team/web", false}} {
		if imageref.Match(x.pattern, x.name) != x.want {
			t.Errorf("%s %s", x.pattern, x.name)
		}
	}
	if cell("=1+1") != "'=1+1" || cell("mit") != "mit" {
		t.Error("cells")
	}
	if !slices.Contains(verdicts, Denied) || rank(Denied) <= rank(Allowed) {
		t.Error("verdicts")
	}
}
