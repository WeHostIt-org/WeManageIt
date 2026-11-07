package flows

import (
	"slices"
	"strings"
	"testing"
)

func TestImportN8nDataNodes(t *testing.T) {
	r := importSample(t, "data-nodes")
	want := map[string]struct{ typ, params string }{
		"Parse SOAP":    {"core.xml", `{"attrKey":"$","charKey":"_","explicitArray":true,"explicitRoot":true,"field":"body","ignoreAttrs":false,"mergeAttrs":true,"mode":"toJson","trim":true}`},
		"Build request": {"core.xml", `{"attrKey":"$","charKey":"_","headless":true,"mode":"toXml","pretty":true,"rootName":"Request","xmlField":"xml"}`},
		"Scrape status": {"core.html", `{"extractions":[{"all":false,"attribute":null,"key":"state","return":"text","selector":"td.state"},{"all":true,"attribute":"href","key":"links","return":"attribute","selector":"a"}],"field":"page","keepFields":false,"operation":"extract","source":"json","trim":false}`},
		"Old extract":   {"core.html", `{"extractions":[{"all":false,"attribute":null,"key":"title","return":"html","selector":"h1"}],"field":"file","keepFields":false,"operation":"extract","source":"binary","trim":true}`},
		"To HTML":       {"core.markdown", `{"allowHtml":true,"mode":"toHtml","outputField":"html","text":"{{ $json.report }}"}`},
		"Sign":          {"core.jwt", `{"expiresIn":600,"issuedAt":true,"issuer":"wmi","jwtId":true,"operation":"sign","subject":"{{ $json.user }}"}`},
		"Verify":        {"core.jwt", `{"includeHeader":true,"leeway":30,"onInvalid":"error","operation":"verify","outputField":"payload","token":"{{ $json.token }}"}`},
		"Code":          {"core.totp", `{"operation":"generate","outputField":"totp"}`},
		"Compare":       {"core.compare", `{"fields":[{"fieldA":"id","fieldB":"uuid"}],"looseTypes":true,"resolve":"both","skipFields":["seen","updated"]}`},
	}
	for name, w := range want {
		n, rec := importedNode(t, r, name)
		if n.Type != w.typ || plainJSON(n.Parameters) != w.params {
			t.Errorf("%s: %s %s\nwant %s %s", name, n.Type, plainJSON(n.Parameters), w.typ, w.params)
		}
		if rec.Result == importUnconverted {
			t.Errorf("%s was not converted: %v", name, rec.Notes)
		}
	}
	if n, rec := importedNode(t, r, "Template"); n.Type != placeholderType || !strings.Contains(strings.Join(rec.Notes, " "), "Generate HTML Template") {
		t.Errorf("template: %s %v", n.Type, rec.Notes)
	}
	for _, name := range []string{"Sign", "Code"} {
		if _, rec := importedNode(t, r, name); !strings.Contains(strings.Join(rec.Notes, " "), "Credential") {
			t.Errorf("%s notes %v", name, rec.Notes)
		}
	}
	edges := importedEdges(r.Graph)
	for _, e := range []string{"Parse SOAP[]->Compare[]", "Build request[]->Compare[in1]", "Compare[]->Only A[]", "Compare[different]->Changed[]", "Compare[inB]->Only B[]"} {
		if !slices.Contains(edges, e) {
			t.Errorf("edges %v lack %s", edges, e)
		}
	}
	// What is left is choosing the Credentials n8n's could not carry over.
	for _, p := range r.Problems {
		if !strings.Contains(p, "Credential") {
			t.Errorf("problem %q", p)
		}
	}
}
