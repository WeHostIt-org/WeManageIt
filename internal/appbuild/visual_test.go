package appbuild

import (
	"context"
	"strings"
	"testing"
)

// TestVisualBuild bundles a drag-and-drop app with a React component of
// its own, without a package manager: the runtime and React come with Core.
func TestVisualBuild(t *testing.T) {
	files, err := Template("visual", "Orders")
	if err != nil {
		t.Fatal(err)
	}
	files[VisualFile] = `{"version":1,"components":[{"id":"map1","type":"custom:OrderMap","x":0,"y":0,"w":6,"h":4}],"queries":[{"id":"orders","kind":"script","target":"1"}],"state":{}}`
	files["components/OrderMap.tsx"] = `import { useState } from "react";
export const inputs = { zoom: "number" };
export default function OrderMap({ zoom }: { zoom: number }) {
  const [n] = useState(zoom);
  return <p>own-component-{n}</p>;
}
`
	files[VisualCSS] = ":root { --accent: #bada55; }"
	if err := ValidateVisual(files); err != nil {
		t.Fatal(err)
	}
	if Packages(files) {
		t.Fatal("a drag-and-drop app needs no packages")
	}
	dir := t.TempDir()
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	out, err := Build(context.Background(), Options{Dir: dir, Name: "Orders", Client: Client(nil), Isolated: true})
	if err != nil {
		t.Fatal(err)
	}
	var js string
	for p, data := range out.Files {
		if strings.HasSuffix(p, ".js") {
			js += string(data)
		}
	}
	for _, want := range []string{"own-component-", "#bada55", "Meta Platforms", "wv-grid"} {
		if !strings.Contains(js, want) {
			t.Errorf("the bundle lacks %q", want)
		}
	}
	if !strings.Contains(string(out.Files["index.html"]), `src="./assets/`) {
		t.Errorf("index.html: %s", out.Files["index.html"])
	}
	// A component cannot bring a React of its own or reach outside.
	files["components/OrderMap.tsx"] = `import x from "react-dom/server"; export default () => x;`
	_ = Write(dir, files)
	if _, err = Build(context.Background(), Options{Dir: dir, Client: Client(nil), Isolated: true}); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("react-dom/server: %v", err)
	}
}

func TestValidateVisual(t *testing.T) {
	c := `{"id":"a","type":"text","x":0,"y":0,"w":1,"h":1}`
	for name, raw := range map[string]string{
		"not JSON":       `{`,
		"another format": `{"version":2}`,
		"a taken name":   `{"version":1,"components":[` + c + `,` + c + `]}`,
		"a reserved":     `{"version":1,"components":[{"id":"state","type":"text","x":0,"y":0,"w":1,"h":1}]}`,
		"too wide":       `{"version":1,"components":[{"id":"a","type":"text","x":6,"y":0,"w":7,"h":1}]}`,
		"no parent":      `{"version":1,"components":[{"id":"a","type":"text","parent":"b","x":0,"y":0,"w":1,"h":1}]}`,
		"in itself":      `{"version":1,"components":[{"id":"a","type":"card","parent":"a","x":0,"y":0,"w":1,"h":1}]}`,
		"unknown query":  `{"version":1,"queries":[{"id":"q","kind":"shell"}]}`,
	} {
		if ValidateVisual(map[string]string{VisualFile: raw}) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := ValidateVisual(map[string]string{VisualFile: `{"version":1,"components":[` + c + `]}`}); err != nil {
		t.Error(err)
	}
	if ValidateVisual(map[string]string{}) == nil {
		t.Error("an app without page.json was accepted")
	}
}
