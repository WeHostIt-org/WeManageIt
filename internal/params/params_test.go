package params

import (
	"reflect"
	"testing"
)

func TestInterpolate(t *testing.T) {
	vars := map[string]string{"TAG": "1.2", "SITE": "store-17", "EMPTY": ""}
	for _, c := range []struct {
		in, keep, drop string
		missing        []string
	}{
		{"image: app:${TAG}", "image: app:1.2", "image: app:1.2", nil},
		{"name: $SITE-web", "name: store-17-web", "name: store-17-web", nil},
		{"port: ${PORT:-8080}", "port: 8080", "port: 8080", nil},
		{"x: ${EMPTY:-d} ${EMPTY-d}", "x: d ", "x: d ", nil},
		{"x: ${TAG:+set}${NOPE:+set}", "x: set", "x: set", nil},
		{"cost: $$5 ${UNKNOWN}", "cost: $$5 ${UNKNOWN}", "cost: $5 ", []string{"UNKNOWN"}},
		{"x: ${A:-${TAG}}", "x: 1.2", "x: 1.2", nil},
		{"trailing $", "trailing $", "trailing $", nil},
	} {
		got, missing, err := Interpolate(c.in, vars, Options{Keep: true})
		if err != nil || got != c.keep || !reflect.DeepEqual(missing, c.missing) && len(missing)+len(c.missing) > 0 {
			t.Errorf("keep %q = %q %v %v, want %q %v", c.in, got, missing, err, c.keep, c.missing)
		}
		got, _, err = Interpolate(c.in, vars, Options{})
		if err != nil || got != c.drop {
			t.Errorf("drop %q = %q %v, want %q", c.in, got, err, c.drop)
		}
	}
	if _, _, err := Interpolate("${NEED:?set NEED}", vars, Options{}); err == nil || err.Error() != "NEED: set NEED" {
		t.Errorf("required variable: %v", err)
	}
	if _, _, err := Interpolate("${bad name}", vars, Options{}); err == nil {
		t.Error("accepted an invalid reference")
	}
	if _, _, err := Interpolate("${TAG", vars, Options{}); err == nil {
		t.Error("accepted an unclosed reference")
	}
}

func TestParseEnv(t *testing.T) {
	got, err := ParseEnv("# site\nexport REGION=eu-west\nNAME=\"Store \\\"17\\\"\"\nRAW='a\\nb'\nPORT=80 # http\n\n")
	want := map[string]string{"REGION": "eu-west", "NAME": `Store "17"`, "RAW": `a\nb`, "PORT": "80"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseEnv = %v %v", got, err)
	}
	if _, err = ParseEnv("not a line"); err == nil {
		t.Error("accepted a line without =")
	}
}
