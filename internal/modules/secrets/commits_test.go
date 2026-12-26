package secrets

import (
	"strings"
	"testing"

	"wemanageit/internal/secretscan"
)

// TestCommitWorth: secrets in settings and code are told, and what only
// looks like one is not.
func TestCommitWorth(t *testing.T) {
	const random = "q7Rz2LkP9vXc4TnB8sWm3HdY6gJf5KaE1uZo"
	for _, x := range []struct {
		file, body string
		want       int
	}{
		{"prod/.env", "DB_PASSWORD=Vq7dTz4mRk9w\n", 1},
		{"deploy.yaml", "  password: tr0ub4dor-and-3\n", 1},
		{"main.go", `const apiKey = "Vq7dTz4mRk9wXc2p"` + "\n", 1},
		{"id_rsa", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n", 1},
		{"notes.md", "Use " + random + " to sign in.\n", 1},
		{"app.conf", "url = postgres://app:Vq7dTz4mRk9w@db.example.com/app\n", 1},
		{"main.go", "token := readToken(ctx)\n", 0},
		{"main.ts", "const password = form.value.password\n", 0},
		{"types.ts", "  password: string;\n  secret: boolean\n", 0},
		{"main.py", "secret = os.environ['APP_SECRET']\n", 0},
		{"deploy.yaml", "password: ${DB_PASSWORD}\nsecretName: shop-database\ntoken: $var:APP_TOKEN\n", 0},
		{"deploy.yaml", "image: example.com/a@sha256:" + strings.Repeat("ab12", 16) + "\n", 0},
		{"package-lock.json", `"integrity": "sha512-` + random + random + `=="` + "\n", 0},
		{"web/app.min.js", `a="` + random + `"` + "\n", 0},
		{"keys.txt", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI" + random + " me\n", 0},
		{"ca.pem", "-----BEGIN CERTIFICATE-----\n" + random + random[:28] + "\n-----END CERTIFICATE-----\n", 0},
		{"sealed.yaml", "kind: SealedSecret\nspec:\n  encryptedData:\n    a: " + random + "\n", 0},
		{"sops.yaml", "password: ENC[AES256_GCM,data:abc123,iv:x,tag:y,type:str]\n", 0},
	} {
		got := 0
		for _, m := range secretscan.FindAll(x.body) {
			if commitWorth(x.file, x.body, m, true) {
				got++
			}
		}
		if got != x.want {
			t.Errorf("%s %q: %d, not %d", x.file, x.body, got, x.want)
		}
	}
	body := "Use " + random + "\n"
	if m := secretscan.FindAll(body); len(m) != 1 || commitWorth("a.md", body, m[0], false) {
		t.Error("a random string was told with that check off")
	}
}

func TestCommitGlobs(t *testing.T) {
	list, err := commitGlobs("testdata/\n*.lock\n/docs/**/*.md\nweb/src/?.ts\n\n")
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]bool{"testdata/a/b": true, "x/testdata/a": false, "a/b/c.lock": true, "c.lock": true, "docs/a.md": true, "docs/x/y/a.md": true, "docs/a.txt": false, "web/src/a.ts": true, "web/src/ab.ts": false} {
		got := false
		for _, re := range list {
			got = got || re.MatchString(file)
		}
		if got != want {
			t.Errorf("%s: %v", file, got)
		}
	}
	if _, err = commitGlobs(strings.Repeat("a\n", 101)); err == nil {
		t.Error("too many paths were taken")
	}
}
