package main

import (
	"os"
	"strings"
	"testing"
)

// TestThemeFresh fails when desktop/app/ui/theme/graphite.slint does not
// match web/src/graphite.css; run `go run ./desktop/tools/theme`.
func TestThemeFresh(t *testing.T) {
	css, err := os.ReadFile("../../../" + cssPath)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Generate(string(css))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../../" + slintPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatalf("%s is stale; run go run ./desktop/tools/theme", slintPath)
	}
}

func TestGenerate(t *testing.T) {
	css := `/* x */ :root { --canvas: #F3F5F7; --ink: var(--canvas); --img: url("a"); }
:root[data-theme="dark"] { --canvas: #0f1215; }
:root[data-contrast="more"] { }
:root[data-theme="dark"][data-contrast="more"] { --canvas: #080b0d; }
body { color: red; }`
	out, err := Generate(css)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"out property <color> canvas: dark-mode ? (more-contrast ? #080b0d : #0f1215) : (more-contrast ? #f3f5f7 : #f3f5f7);",
		"out property <color> ink: dark-mode ? (more-contrast ? #080b0d : #0f1215) : (more-contrast ? #f3f5f7 : #f3f5f7);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "img") {
		t.Errorf("non-color token kept:\n%s", out)
	}
}
