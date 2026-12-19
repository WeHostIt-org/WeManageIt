package secretscan

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// The values below are made up for the tests; none is a real credential.
func TestFind(t *testing.T) {
	cases := []struct {
		text, kind, value string
	}{
		{"key AKIAIOSFODNN7EXAMPLE used", CloudKey, "AKIAIOSFODNN7EXAMPLE"},
		{"token=ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789 ok", GitToken, "ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789"},
		{"glpat-AbCdEfGhIjKlMnOpQrSt12", GitToken, "glpat-AbCdEfGhIjKlMnOpQrSt12"},
		{"posting with xoxb-1234567890-abcdefghij", ChatToken, "xoxb-1234567890-abcdefghij"},
		{"charge sk_live_4eC39HqLyjWDarjtT1zdp7dc", PaymentKey, "sk_live_4eC39HqLyjWDarjtT1zdp7dc"},
		{"Authorization: Bearer abcDEF1234567890ghiJKL", Bearer, "abcDEF1234567890ghiJKL"},
		{"Authorization: Basic dXNlcjpwYXNzd29yZA==", BasicAuth, "dXNlcjpwYXNzd29yZA=="},
		{"connect postgres://app:Sup3rS3cret@db:5432/app", URLPassword, "Sup3rS3cret"},
		{"DB_PASSWORD=hunter2hunter", Password, "hunter2hunter"},
		{`{"password": "c0rrect-h0rse"}`, Password, "c0rrect-h0rse"},
		{"mysql -u root -pS3cretPass db", Password, "S3cretPass"},
		{"run --password Tr0ub4dor now", Password, "Tr0ub4dor"},
		{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV", JWT, "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV"},
		{"opaque Zx9Qw3Rt7Yu1Io5Pa8Sd2Fg6Hj4Kl0MnBv", HighEntropy, "Zx9Qw3Rt7Yu1Io5Pa8Sd2Fg6Hj4Kl0MnBv"},
		{"wmi_abcdefghijklmnop1234", PlatformToken, "wmi_abcdefghijklmnop1234"},
	}
	for _, c := range cases {
		got := Find(c.text)
		if len(got) != 1 {
			t.Errorf("%q: %d matches %+v", c.text, len(got), got)
			continue
		}
		if got[0].Kind != c.kind || c.text[got[0].Start:got[0].End] != c.value {
			t.Errorf("%q: %s %q, want %s %q", c.text, got[0].Kind, c.text[got[0].Start:got[0].End], c.kind, c.value)
		}
	}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----"
	if got := Find("x " + key + " y"); len(got) != 1 || got[0].Kind != PrivateKey {
		t.Fatalf("private key %+v", got)
	}
}

// TestNoFalsePositives: what logs are full of is not a secret.
func TestNoFalsePositives(t *testing.T) {
	for _, s := range []string{
		"sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"container 4f3c2b1a0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b started",
		"request 123e4567-e89b-12d3-a456-426614174000 done",
		"GET /api/environments/9b2f/containers 200 12ms",
		"password=*** token=[redacted] secret=${DB_SECRET} api_key=<your key>",
		"Failed password for root from 203.0.113.5 port 22 ssh2",
		"password: changeme",
		"/usr/lib/x86_64-linux-gnu/libSegFault.so loaded",
		"Accepted publickey for deploy from 198.51.100.2 port 1 ssh2: ED25519 SHA256:AbCdEf",
		"Authorization: Bearer [redacted]",
	} {
		if got := Find(s); len(got) != 0 {
			t.Errorf("%q: %+v", s, got)
		}
	}
}

// TestMask: masked text keeps the rest and never the value.
func TestMask(t *testing.T) {
	in := "login postgres://app:Sup3rS3cret@db/app then AKIAIOSFODNN7EXAMPLE"
	out := Mask(in, true)
	if strings.Contains(out, "Sup3rS3cret") || strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("leaked %q", out)
	}
	if !strings.Contains(out, "postgres://app:[redacted:url_password]@db/app") || !strings.Contains(out, "[redacted:cloud_key]") {
		t.Fatalf("mask %q", out)
	}
	if Mask("nothing here", false) != "nothing here" {
		t.Fatal("changed clean text")
	}
	if a, b := Fingerprint([]byte("k"), Password, "x1"), Fingerprint([]byte("k"), Password, "x1"); a != b || len(a) != 24 || a == Fingerprint([]byte("j"), Password, "x1") {
		t.Fatal("fingerprint")
	}
}

// FuzzFind: any text gives in-range, ordered, non-overlapping matches.
func FuzzFind(f *testing.F) {
	f.Add("DB_PASSWORD=hunter2hunter AKIAIOSFODNN7EXAMPLE")
	f.Add("-----BEGIN RSA PRIVATE KEY-----")
	f.Fuzz(func(t *testing.T, s string) {
		last := 0
		for _, m := range Find(s) {
			if m.Start < last || m.End <= m.Start || m.End > len(s) {
				t.Fatalf("bad match %+v in %q", m, s)
			}
			last = m.End
		}
		_ = Mask(s, true)
	})
}

// TestTokenRuns: the one-pass scan finds the runs the expression it
// replaces finds.
func TestTokenRuns(t *testing.T) {
	re := regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,512}`)
	for _, s := range []string{"", "short tokens only", strings.Repeat("a", 31) + " " + strings.Repeat("b", 32),
		strings.Repeat("Ab1+/", 250) + ".x" + strings.Repeat("z", 40), "é" + strings.Repeat("k", 600) + "é" + strings.Repeat("q", 543)} {
		var want [][2]int
		for _, l := range re.FindAllStringIndex(s, 64) {
			want = append(want, [2]int{l[0], l[1]})
		}
		if got := tokenRuns(s, 64); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%.40q: %v, want %v", s, got, want)
		}
	}
}

func TestMaskWithMarkers(t *testing.T) {
	key := []byte("test key")
	line := "boot DB_PASSWORD=hunter2hunter and AKIAIOSFODNN7EXAMPLE " + strings.Repeat("x", MaxText) + " ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789"
	out, n := MaskWith(line, func(m Match, v string) string { return Marker(m.Kind, Fingerprint(key, m.Kind, v)) })
	if n != 3 {
		t.Fatalf("masked %d secrets, want 3", n)
	}
	for _, v := range []string{"hunter2hunter", "AKIAIOSFODNN7EXAMPLE", "ghp_aBcD"} {
		if strings.Contains(out, v) {
			t.Errorf("%s left in the masked text", v)
		}
	}
	if !strings.HasPrefix(out, "boot DB_PASSWORD=[redacted:password:") || !strings.Contains(out, strings.Repeat("x", 100)) {
		t.Errorf("masked text lost its shape: %.120q", out)
	}
	ms, fps := FindMarkers(out[:200])
	if len(ms) != 2 || ms[0].Kind != Password || ms[1].Kind != CloudKey || fps[1] != Fingerprint(key, CloudKey, "AKIAIOSFODNN7EXAMPLE") {
		t.Errorf("markers %+v %v", ms, fps)
	}
	if got := Find(out[:200]); len(got) != 0 {
		t.Errorf("markers read as secrets again: %+v", got)
	}
	if same, n := MaskWith("nothing here", func(Match, string) string { return "!" }); same != "nothing here" || n != 0 {
		t.Errorf("clean text changed: %q %d", same, n)
	}
	if ms, _ := FindMarkers("[redacted:nonsense:0123456789abcdef01234567]"); len(ms) != 0 {
		t.Errorf("unknown kind read as a marker")
	}
	// A fingerprint after a kind named like a secret (api_key, private_key,
	// password) is not read as that secret's value.
	for _, k := range Kinds {
		text := "seen " + Marker(k, "0123456789abcdef01234567") + " and [redacted:" + k + "] and [redacted]"
		if got := Find(text); len(got) != 0 {
			t.Errorf("marker of %s read as a secret: %+v", k, got)
		}
	}
}

// TestMaskWithLongText: MaskWith finds a secret wherever it falls in a
// long text, a piece boundary included, and has no limit on matches.
func TestMaskWithLongText(t *testing.T) {
	key := "AKIAABCDEFGHIJKLMNOP"
	star := func(_ Match, v string) string { return strings.Repeat("*", len(v)) }
	for _, at := range []int{MaxText - 10, MaxText/2 - 7, MaxText + MaxText/2 - 3, 3*MaxText - 5} {
		text := strings.Repeat("x", at) + " " + key + " tail\n" + strings.Repeat("y", 100)
		got, n := MaskWith(text, star)
		if strings.Contains(got, key) || n != 1 || len(got) != len(text) {
			t.Errorf("key at %d: %d found, masked=%v", at, n, !strings.Contains(got, key))
		}
	}
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "DB%d_PASSWORD=val%04dabcd\n", i, i)
		b.WriteString("+----------------------------------------+\n")
	}
	secret := "Zq8vN3kLp0Xr7TfY2wHs9JmB4cGd6QaE1uVo5RiK"
	b.WriteString("token " + secret + "\n")
	got, n := MaskWith(b.String(), star)
	if strings.Contains(got, "val0199abcd") || strings.Contains(got, secret) || n < 201 {
		t.Errorf("after many matches: %d found", n)
	}
	// Find keeps its limit for the callers that list findings.
	if len(Find(b.String())) > 2*64 {
		t.Errorf("Find reported %d matches", len(Find(b.String())))
	}
}

func TestMaskURLCredentials(t *testing.T) {
	in := "GET /cb?code=REVOAUTHCODE123456&state=abc&access_token=REVACCESSTOKEN123456#id_token=REVIDTOKEN1234567 X-Amz-Signature=REVSIGNATURE0123456789abcdef"
	out := Mask(in, true)
	for _, s := range []string{"REVOAUTHCODE", "REVACCESSTOKEN", "REVIDTOKEN", "REVSIGNATURE"} {
		if strings.Contains(out, s) {
			t.Fatalf("%s left in %s", s, out)
		}
	}
	if !strings.Contains(out, "state=abc") {
		t.Fatalf("state masked: %s", out)
	}
}
