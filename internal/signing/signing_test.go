package signing_test

import (
	"bytes"
	"maps"
	"strings"
	"testing"

	"wemanageit/internal/signing"
	"wemanageit/internal/signing/signtest"
)

const (
	issuer   = "https://ci.example.com"
	pipeline = "https://git.example.com/team/web/.ci/release.yml@refs/heads/main"
	source   = "https://git.example.com/team/web"
)

var (
	image = "sha256:" + strings.Repeat("a", 64)
	other = "sha256:" + strings.Repeat("b", 64)
)

func trustKey(t *testing.T, k signtest.Key) signing.Trust {
	t.Helper()
	public, err := signing.ParseKey(k.PEM)
	if err != nil {
		t.Fatal(err)
	}
	return signing.Trust{Keys: []signing.Key{{ID: "k1", Name: "Release", Public: public}}}
}

func trust(t *testing.T, a *signtest.Authority) signing.Trust {
	t.Helper()
	parsed, err := signing.ParseAuthority("a1", "Pipelines", a.Certificates, a.Logs)
	if err != nil {
		t.Fatal(err)
	}
	return signing.Trust{Authorities: []signing.Authority{parsed}}
}

func TestSignedWithKey(t *testing.T) {
	k := signtest.NewKey(t)
	payload, notes := k.Sign(image)
	who, err := trustKey(t, k).Signature(image, payload, notes)
	if err != nil || who.Kind != "key" || who.Name != "Release" {
		t.Fatal(who, err)
	}
	for name, try := range map[string]func() error{
		"another image": func() error { _, err := trustKey(t, k).Signature(other, payload, notes); return err },
		"another key":   func() error { _, err := trustKey(t, signtest.NewKey(t)).Signature(image, payload, notes); return err },
		"no trust":      func() error { _, err := signing.Trust{}.Signature(image, payload, notes); return err },
		"changed payload": func() error {
			_, err := trustKey(t, k).Signature(other, bytes.ReplaceAll(payload, []byte(image), []byte(other)), notes)
			return err
		},
		"no signature": func() error { _, err := trustKey(t, k).Signature(image, payload, nil); return err },
	} {
		if try() == nil {
			t.Error("accepted", name)
		}
	}
}

func TestSignedByIdentity(t *testing.T) {
	a := signtest.NewAuthority(t)
	who := signtest.Identity{Authority: a, Subject: pipeline, Issuer: issuer, Repository: source}
	payload, notes := who.Sign(t, image)
	got, err := trust(t, a).Signature(image, payload, notes)
	if err != nil || got.Kind != "identity" || got.Subject != pipeline || got.Issuer != issuer || got.Repository != source || got.SignedAt == nil {
		t.Fatal(got, err)
	}
	refuse := func(name string, tr signing.Trust, payload []byte, notes map[string]string, why string) {
		t.Helper()
		if _, err := tr.Signature(image, payload, notes); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", name, err)
		}
	}
	without := func(key string) map[string]string {
		n := maps.Clone(notes)
		delete(n, "dev.sigstore.cosign/"+key)
		return n
	}
	refuse("no log entry", trust(t, a), payload, without("bundle"), "no transparency log entry")
	refuse("certificate taken away", trust(t, a), payload, without("certificate"), "not trusted")
	refuse("another authority", trust(t, signtest.NewAuthority(t)), payload, notes, "not trusted")
	// The log is trusted, the certificate's authority is not.
	forged := signtest.NewAuthority(t)
	mixed, err := signing.ParseAuthority("a2", "Mixed", forged.Certificates, a.Logs)
	if err != nil {
		t.Fatal(err)
	}
	refuse("certificate of another authority", signing.Trust{Authorities: []signing.Authority{mixed}}, payload, notes, "not from a trusted authority")
	// Another signature's log entry says nothing about this one.
	_, second := who.Sign(t, image)
	swapped := maps.Clone(notes)
	swapped["dev.sigstore.cosign/bundle"] = second["dev.sigstore.cosign/bundle"]
	refuse("log entry of another signature", trust(t, a), payload, swapped, "for something else")
	late := who
	late.Late = true
	payload, notes = late.Sign(t, image)
	refuse("signed after the certificate ended", trust(t, a), payload, notes, "not valid when it signed")
}

func TestAttestations(t *testing.T) {
	a, k := signtest.NewAuthority(t), signtest.NewKey(t)
	commit := strings.Repeat("c", 40)
	statement := signtest.Provenance(image, source, commit)
	who := signtest.Identity{Authority: a, Subject: pipeline, Issuer: issuer}
	envelope, notes := who.Attest(t, statement)
	bundle := who.Bundle(t, statement)
	byKey := k.Attest(statement)
	for name, read := range map[string]func(digest string) (signing.Attestation, error){
		"envelope": func(d string) (signing.Attestation, error) { return trust(t, a).Envelope(d, envelope, notes) },
		"bundle":   func(d string) (signing.Attestation, error) { return trust(t, a).Bundle(d, bundle) },
		"key":      func(d string) (signing.Attestation, error) { return trustKey(t, k).Envelope(d, byKey, nil) },
	} {
		got, err := read(image)
		if err != nil || !got.Provenance() || got.Repository != source || got.Commit != commit || got.Builder != "https://ci.example.com/runner" {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if _, err = read(other); err == nil {
			t.Errorf("%s: accepted for another image", name)
		}
	}
	changed := k.Attest(signtest.Provenance(image, "https://git.example.com/evil/web", commit))
	mixed := bytes.Replace(changed, changed[bytes.Index(changed, []byte(`"sig":`)):], byKey[bytes.Index(byKey, []byte(`"sig":`)):], 1)
	if _, err := trustKey(t, k).Envelope(image, mixed, nil); err == nil {
		t.Error("accepted a changed statement")
	}
	old := k.Attest([]byte(`{"_type":"https://in-toto.io/Statement/v0.1","subject":[{"digest":{"sha256":"` + image[7:] + `"}}],"predicateType":"https://slsa.dev/provenance/v0.2",
 "predicate":{"builder":{"id":"https://ci.example.com/b"},"invocation":{"configSource":{"uri":"git+https://git.example.com/team/web.git@refs/heads/main","digest":{"sha1":"` + commit + `"}}}}}`))
	if got, err := trustKey(t, k).Envelope(image, old, nil); err != nil || got.Repository != source || got.Commit != commit {
		t.Errorf("version 0.2: %+v %v", got, err)
	}
	signed := who.Bundle(t, []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"`+image[7:]+`"}}],"predicateType":"https://sigstore.dev/cosign/sign/v1","predicate":{}}`))
	if got, err := trust(t, a).Bundle(image, signed); err != nil || got.Type != "" || got.Signer.Subject != pipeline {
		t.Errorf("a signature as a bundle: %+v %v", got, err)
	}
}

func TestRoots(t *testing.T) {
	a, k := signtest.NewAuthority(t), signtest.NewKey(t)
	for _, bad := range []string{"", "x", a.Certificates, k.PEM + k.PEM, "-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----"} {
		if _, err := signing.ParseKey(bad); err == nil {
			t.Errorf("read %.30q as a key", bad)
		}
	}
	for _, bad := range [][2]string{{"", a.Logs}, {a.Certificates, ""}, {k.PEM, a.Logs}, {a.Certificates, a.Certificates}} {
		if _, err := signing.ParseAuthority("", "", bad[0], bad[1]); err == nil {
			t.Errorf("read an authority from %.30q and %.30q", bad[0], bad[1])
		}
	}
}

func TestRepository(t *testing.T) {
	for in, want := range map[string]string{
		"git+https://Git.example.com/team/web.git@refs/heads/main": source,
		"https://user:secret@git.example.com/team/web/":            source,
		"ssh://git@git.example.com/team/web.git#abc":               source,
		"file:///etc/passwd":                                       "", "team/web": "", "https://git.example.com": "",
	} {
		if got := signing.Repository(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
