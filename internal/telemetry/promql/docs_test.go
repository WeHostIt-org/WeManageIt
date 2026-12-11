package promql

import "testing"

func TestEveryFunctionHasDocs(t *testing.T) {
	for _, d := range Docs() {
		if d.Signature == "" || d.Doc == "" {
			t.Errorf("%s has no editor help", d.Name)
		}
	}
	for name := range funcDocs {
		if functions[name] == nil && !aggregators[name] {
			t.Errorf("help for %s, which the engine does not run", name)
		}
	}
}
