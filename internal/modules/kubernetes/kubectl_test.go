package kubernetes

import "testing"

// TestKubectlOutput covers audit H5: -o takes an allow-list of formats, in
// every spelling kubectl accepts, so no format reads a file on Core.
func TestKubectlOutput(t *testing.T) {
	for _, c := range []string{
		"get pods -o json", "get pods -o yaml", "get pods -owide", "get pods -o=name", "get pods --output=json", "get pods --output yaml",
		"get pods -o jsonpath={.items[*].metadata.name}", "get pods -ojsonpath={.items}", "get pods -o=jsonpath-as-json={.items}",
		`get pods -o go-template={{range .items}}{{.metadata.name}}{{end}}`, "get pods -o custom-columns=NAME:.metadata.name",
		"get pods -Ao json", "get pods -nshop", "get pods -n=shop -o json",
	} {
		if _, err := kubectlArgs(c); err != nil {
			t.Errorf("%q refused: %v", c, err)
		}
	}
	for _, c := range []string{
		"get pods -o templatefile=/proc/1/environ", "get pods -otemplatefile=/proc/1/environ", "get pods -o=templatefile=/proc/1/environ",
		"get pods --output=templatefile=/proc/1/environ", "get pods --output templatefile=/proc/1/environ",
		"get pods -o jsonpath-file=/proc/1/environ", "get pods -ojsonpath-file=/x", "get pods -o go-template-file=/x",
		"get pods -o custom-columns-file=/x", "get pods -Ao templatefile=/x", "get pods -Aotemplatefile=/x", "get pods -o",
		"get pods -o table", "patch deploy x --patch-file=/proc/1/environ", "get pods -it", "get pods -Ai",
		"apply -f/etc/passwd", "apply -f=/etc/passwd",
	} {
		if _, err := kubectlArgs(c); err == nil {
			t.Errorf("%q allowed", c)
		}
	}
}
