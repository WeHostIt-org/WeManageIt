package vulnerabilities

import (
	"strings"
	"testing"
)

// TestSetComposeImage changes one service's image and nothing else:
// comments, quotes and other services stay; variables are named instead
// of edited; anchors, builds and multi-line values are refused.
func TestSetComposeImage(t *testing.T) {
	file := "# shop\r\nservices:\r\n  web:\r\n    image: ghcr.io/team/web:1.27.1   # pinned by ops\r\n    ports: [\"80:80\"]\r\n  api:\r\n    image: \"ghcr.io/team/api:2.0.1\"\r\n  db:\r\n    image: 'postgres:16.3'\r\n"
	out, edit, err := setComposeImage(file, "web", "ghcr.io/team/web:1.27.4")
	want := strings.Replace(file, "web:1.27.1   #", "web:1.27.4   #", 1)
	if err != nil || out != want || edit.From != "ghcr.io/team/web:1.27.1" || edit.Line != 4 || edit.Variable != "" {
		t.Fatalf("plain: %v %+v\n%q", err, edit, out)
	}
	if out, _, err = setComposeImage(file, "api", "ghcr.io/team/api:2.0.3"); err != nil || !strings.Contains(out, `image: "ghcr.io/team/api:2.0.3"`+"\r\n") || !strings.Contains(out, "web:1.27.1") {
		t.Fatalf("double quoted: %v\n%s", err, out)
	}
	if out, _, err = setComposeImage(file, "db", "postgres:16.4"); err != nil || !strings.Contains(out, "image: 'postgres:16.4'\r\n") {
		t.Fatalf("single quoted: %v\n%s", err, out)
	}
	vars := "services:\n  web:\n    image: ${WEB_IMAGE:-ghcr.io/team/web:1}\n  api:\n    image: ghcr.io/team/api:${API_TAG}\n"
	if out, edit, err = setComposeImage(vars, "web", "ghcr.io/team/web:2"); err != nil || out != vars || edit.Variable != "WEB_IMAGE" || edit.Value != "ghcr.io/team/web:2" {
		t.Fatalf("variable: %v %+v", err, edit)
	}
	if _, edit, err = setComposeImage(vars, "api", "ghcr.io/team/api:2.0.3"); err != nil || edit.Variable != "API_TAG" || edit.Value != "2.0.3" {
		t.Fatalf("tag variable: %v %+v", err, edit)
	}
	if _, _, err = setComposeImage(vars, "api", "ghcr.io/other/api:2"); err == nil {
		t.Fatal("a tag variable cannot change the repository")
	}
	for name, bad := range map[string]string{
		"anchor":   "x-img: &img ghcr.io/team/web:1\nservices:\n  web:\n    image: *img\n",
		"build":    "services:\n  web:\n    build: .\n",
		"missing":  "services:\n  api:\n    image: a:1\n",
		"mixed":    "services:\n  web:\n    image: ${REGISTRY}/web:1\n",
		"multline": "services:\n  web:\n    image: >\n      ghcr.io/team/web:1\n",
	} {
		if _, _, err := setComposeImage(bad, "web", "ghcr.io/team/web:2"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
