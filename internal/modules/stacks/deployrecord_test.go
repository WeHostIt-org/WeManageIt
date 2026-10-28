package stacks

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func TestMaskConfig(t *testing.T) {
	raw := `{"name":"blog","services":{"web":{"image":"nginx:1.27","environment":{"PASSWORD":"hunter2","TAG":"2"},"command":["--token","s3cret-token"]},"db":{"image":"mysql","environment":["ROOT=pw-1234","EMPTY"]}}}`
	got, err := maskConfig([]byte(raw), []string{"s3cret-token", "ab"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"image: nginx:1.27", "PASSWORD: " + Masked, "TAG: " + Masked, "- ROOT=" + Masked, "- EMPTY"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lacks %q:\n%s", want, got)
		}
	}
	for _, leaked := range []string{"hunter2", "pw-1234", "s3cret-token"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("%s leaked:\n%s", leaked, got)
		}
	}
	// Compose's order is kept: web before db, as rendered.
	if strings.Index(got, "web:") > strings.Index(got, "db:") {
		t.Fatalf("order changed:\n%s", got)
	}
	if MaskEnv("# c\nA=1\n\nB=x=y") != "# c\nA="+Masked+"\n\nB="+Masked {
		t.Fatal("env masking")
	}
}

// TestConfigCapture takes the rendered configuration's marker line out of
// a deploy's output, even split across writes, and passes the rest on.
func TestConfigCapture(t *testing.T) {
	var out bytes.Buffer
	c := &configCapture{w: &out}
	line := configMarker + base64.StdEncoding.EncodeToString([]byte("services: {}\n")) + "\n"
	stream := "Pulling web\n" + line + "Running Compose up for blog.\npartial \x1e not a marker\nend"
	for i := 0; i < len(stream); i += 7 {
		_, _ = c.Write([]byte(stream[i:min(i+7, len(stream))]))
	}
	c.flush()
	if !c.found || c.config != "services: {}\n" {
		t.Fatalf("captured %v %q", c.found, c.config)
	}
	if out.String() != "Pulling web\nRunning Compose up for blog.\npartial \x1e not a marker\nend" {
		t.Fatalf("output %q", out.String())
	}
}

// TestRenderConfig renders a deploy's configuration with the docker
// stand-in and hands it to Core masked.
func TestRenderConfig(t *testing.T) {
	var out bytes.Buffer
	c := &configCapture{w: &out}
	helperModule("").renderConfig(context.Background(), []string{"compose", "--project-name", "blog"}, t.TempDir(), nil, []string{"hunter2"}, c)
	c.flush()
	if !c.found || !strings.Contains(c.config, "PASSWORD: "+Masked) || strings.Contains(c.config, "hunter2") || out.Len() != 0 {
		t.Fatalf("render %v %q, output %q", c.found, c.config, out.String())
	}
}
