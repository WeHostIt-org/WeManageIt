package alerts

import (
	"strings"
	"testing"
	"time"
)

func TestTemplateReplaceEmptyOld(t *testing.T) {
	data := newTmplData(time.Now(), map[string]string{"s": "abc"}, sampleNotifications()["open"])
	tpl, err := tmplCompile("Body", `{{replace "" "x" .Fields.s}}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tmplRun(tpl, data); err == nil || !strings.Contains(err.Error(), "replace needs something to replace") {
		t.Fatalf("empty old: %v", err)
	}
	tpl, err = tmplCompile("Body", `{{replace "b" "B" .Fields.s}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tmplRun(tpl, data); err != nil || got != "aBc" {
		t.Fatalf("replace = %q, %v", got, err)
	}
}

// TestTemplateValueCaps checks functions refuse results larger than the
// output may be, even when they are only kept in a variable.
func TestTemplateValueCaps(t *testing.T) {
	data := newTmplData(time.Now(), map[string]string{"big": strings.Repeat("x", 40<<10), "amp": strings.Repeat("&", 20<<10), "quote": strings.Repeat(`"`, 40<<10)},
		sampleNotifications()["open"])
	for _, src := range []string{
		`{{$a := replace "x" "xxxxxxxxxx" .Fields.big}}ok`,
		`{{$a := html .Fields.amp}}ok`,
		`{{$a := js .Fields.amp}}ok`,
		`{{$a := printf "%s%s" .Fields.big .Fields.big}}ok`,
		`{{$a := print .Fields.big .Fields.big}}ok`,
		`{{$a := b64 (printf "%s%s" .Fields.big .Fields.amp)}}ok`,
		`{{$a := json .Fields.quote}}ok`,
	} {
		tpl, err := tmplCompile("Body", src)
		if err != nil {
			t.Fatal(src, err)
		}
		if _, err = tmplRun(tpl, data); err == nil || !strings.Contains(err.Error(), "64 KiB") {
			t.Errorf("%s: got %v, want a size error", src, err)
		}
	}
}

func TestTemplateAssignRefused(t *testing.T) {
	for _, src := range []string{
		`{{$x := "a"}}{{range .Fields}}{{$x = printf "%s%s" $x $x}}{{end}}{{$x}}`,
		`{{$x := "a"}}{{$x = "b"}}`,
		`{{$x := "a"}}{{if true}}{{$x = "b"}}{{end}}`,
		`{{$x := "a"}}{{with .Title}}{{$x = .}}{{end}}`,
		`{{$x := "a"}}{{if ($x = "b")}}{{end}}`,
	} {
		if _, err := tmplCompile("Body", src); err == nil {
			t.Errorf("%s: compiled, want an error", src)
		}
	}
	tpl, err := tmplCompile("Body", `{{$x := upper .Level}}{{range $k, $v := .Details}}{{$y := printf "%s=%s" $k $v}}{{end}}{{$x}}`)
	if err != nil {
		t.Fatalf("declarations: %v", err)
	}
	data := newTmplData(time.Now(), nil, sampleNotifications()["open"])
	if got, err := tmplRun(tpl, data); err != nil || got != strings.ToUpper(data.Level) {
		t.Fatalf("declarations = %q, %v", got, err)
	}
}

// TestTemplateGuardStops checks that past the deadline both writes and
// function calls fail, so an abandoned execution ends at its next step.
func TestTemplateGuardStops(t *testing.T) {
	data := newTmplData(time.Now(), nil, sampleNotifications()["open"])
	for _, src := range []string{"text", `{{$a := upper .Title}}`} {
		tpl, err := tmplCompile("Body", src)
		if err != nil {
			t.Fatal(err)
		}
		g := &tmplGuard{deadline: time.Now().Add(-time.Second)}
		run, err := tpl.Clone()
		if err != nil {
			t.Fatal(err)
		}
		run.Funcs(tmplFuncMap(g))
		if err = run.Execute(&tmplWriter{g: g}, data); err == nil || !strings.Contains(err.Error(), "took longer") {
			t.Errorf("%s: got %v, want a deadline error", src, err)
		}
	}
	// A normal run is unaffected by earlier expired guards.
	tpl, _ := tmplCompile("Body", `{{upper "ok"}}`)
	if got, err := tmplRun(tpl, data); err != nil || got != "OK" {
		t.Fatalf("run = %q, %v", got, err)
	}
}
