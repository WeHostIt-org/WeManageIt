package websites

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestOverlay(t *testing.T) {
	var in bytes.Buffer
	w := tar.NewWriter(&in)
	for _, f := range []struct{ name, body string }{{"package.json", "{}"}, {"src/content/games.json", `{"a": 1}`}, {"src/app.tsx", "app"}} {
		w.WriteHeader(&tar.Header{Name: f.name, Mode: 0644, Size: int64(len(f.body)), Typeflag: tar.TypeReg})
		w.Write([]byte(f.body))
	}
	w.WriteHeader(&tar.Header{Name: "src/link", Typeflag: tar.TypeSymlink, Linkname: "app.tsx"})
	w.Close()
	var out bytes.Buffer
	if err := overlay(&in, &out, map[string][]byte{"src/content/games.json": []byte(`{"a": 2}`), "src/content/home.json": []byte(`{}`), "src/link": []byte("not a link")}); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	r := tar.NewReader(&out)
	for h, err := r.Next(); err == nil; h, err = r.Next() {
		b, _ := io.ReadAll(r)
		got = append(got, h.Name+"="+string(b))
	}
	// Symbolic links are kept as they are; the overriding file is added
	// after them instead of writing through the link.
	want := `package.json={}|src/content/games.json={"a": 2}|src/app.tsx=app|src/link=|src/content/home.json={}|src/link=not a link`
	if strings.Join(got, "|") != want {
		t.Fatalf("overlay\n got %s\nwant %s", strings.Join(got, "|"), want)
	}
}

func TestPreviewLabelsAndPolicy(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		l := newLabel()
		if !labelPattern.MatchString(l) || seen[l] {
			t.Fatalf("label %q", l)
		}
		seen[l] = true
	}
	csp := previewCSP("https://manage.example.org")
	if !strings.HasPrefix(csp, "sandbox allow-scripts ") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "frame-ancestors https://manage.example.org;") || !strings.Contains(csp, "form-action 'none'") {
		t.Fatalf("csp %s", csp)
	}
	if csp = previewCSP("https://x; script-src *"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("injected origin %s", csp)
	}
	for in, want := range map[string]string{"P-ABC.Preview.Test:8443": "p-abc.preview.test", "[::1]:80": "::1", "example.org.": "example.org"} {
		if got := hostOnly(in); got != want {
			t.Fatalf("hostOnly(%q) = %q", in, got)
		}
	}
}

func TestBridgeInjection(t *testing.T) {
	for page, want := range map[string]string{
		// İ lower-cases to more bytes in Unicode; offsets must not shift.
		"<!doctype html><HTML lang=\"en\">İİ<HEAD><title>x</title></head>":    "<!doctype html><HTML lang=\"en\">İİ<HEAD>" + bridgeTag + "<title>x</title></head>",
		`<html><body><header>Top</header><head-ish></head-ish></body></html>`: `<html>` + bridgeTag + `<body><header>Top</header><head-ish></head-ish></body></html>`,
		`<head data-x="1">`: `<head data-x="1">` + bridgeTag,
		`plain text page`:   bridgeTag + `plain text page`,
		"<html\n><head\n>":  "<html\n><head\n>" + bridgeTag,
	} {
		if got := string(inject([]byte(page))); got != want {
			t.Fatalf("inject(%q)\n got %q\nwant %q", page, got, want)
		}
	}
	js := string(bridgeScript(`https://manage.example.org"</script>`))
	if !strings.Contains(js, `const PARENT = "https://manage.example.org\"\u003c/script\u003e";`) || strings.Contains(js, "__WMI_PARENT__") {
		t.Fatalf("bridge origin: %s", js[:min(len(js), 600)])
	}
}
