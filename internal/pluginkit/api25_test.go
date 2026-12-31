package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestOwnAreaAndFrames(t *testing.T) {
	const good = `{"id":"dev.example.area","name":"Area","version":"1.0.0","publisher":"Example","summary":"A whole product.","category":"other","license":"MIT","api":25,
		"area":"own","ownArea":{"title":"Streaming","line":"Events and live screens"},
		"connection":{"fields":[{"id":"url","label":"Address","type":"url"},{"id":"name","label":"Name","type":"text"}]},
		"egress":["{url}"],
		"page":{"title":"Streaming","tabs":[{"id":"live","label":"Live","icon":"lucide:play","sections":[
			{"type":"frame","title":"Control Room","source":"room","address":"url"}]}]},
		"handlers":{"room":{"file":"a.ts","export":"room","mode":"read"}}}`
	check := func(from, to string) (*Manifest, []string) {
		t.Helper()
		text := strings.Replace(good, from, to, 1)
		if from != "" && text == good {
			t.Fatalf("%s is not in the manifest", from)
		}
		var m Manifest
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			t.Fatal(err)
		}
		return &m, m.Problems(map[string]bool{"a.ts": true})
	}
	m, problems := check("", "")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if !m.HasArea(AreaOwn) || ValidArea(AreaOwn) || !slices.Contains(m.Grants(), "frame:url") {
		t.Fatalf("%v %v", m.HasArea(AreaOwn), m.Grants())
	}
	frame := `{"type":"frame","title":"Control Room","source":"room","address":"url"}`
	table := `{"type":"table","title":"Events","source":"room","key":"id","columns":[{"key":"id","label":"ID"}],"detail":{"bind":{"id":"id"},%s"sections":[` + frame + `]}}`
	if _, problems = check(frame, strings.Replace(table, "%s", `"page":true,`, 1)); len(problems) > 0 {
		t.Fatal(problems)
	}
	for name, c := range map[string][3]string{
		"older api":        {`"api":25`, `"api":24`, "need api 25"},
		"no ownArea":       {`"ownArea":{"title":"Streaming","line":"Events and live screens"},`, ``, "go together"},
		"another area":     {`"area":"own"`, `"area":"observe"`, "go together"},
		"long title":       {`"title":"Streaming","line"`, `"title":"Streaming Of Every Event We Have","line"`, "ownArea title"},
		"no line":          {`"line":"Events and live screens"`, `"line":" "`, "ownArea line"},
		"icon file":        {`lucide:play`, `play.svg`, "icon is lucide"},
		"no such field":    {`"address":"url"`, `"address":"other"`, "names a url field"},
		"not a url field":  {`"address":"url"`, `"address":"name"`, "names a url field"},
		"no title":         {`"title":"Control Room",`, ``, "needs a title"},
		"no source":        {`"source":"room",`, ``, "handler"},
		"in a side drawer": {frame, strings.Replace(table, "%s", ``, 1), "wide enough"},
		"address on facts": {`"type":"frame"`, `"type":"facts","items":[{"key":"a","label":"A"}]`, "address is for frames"},
	} {
		if _, problems := check(c[0], c[1]); !strings.Contains(strings.Join(problems, "\n"), c[2]) {
			t.Errorf("%s: %v", name, problems)
		}
	}
}
