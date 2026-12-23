package search

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/search/query"
)

func TestRedactText(t *testing.T) {
	cases := map[string]string{
		"password=hunter2 nginx":                 "password=[redacted] nginx",
		"token: abc123def":                       "token: [redacted]",
		"Bearer eyJhbGciOiJIUzI1NiJ9.e30.abcdef": "[redacted]",
		"AKIAABCDEFGHIJKLMNOP":                   "[redacted]",
		"ghp_abcdefghijklmnop1234":               "[redacted]",
		"server:web-01 level:error":              "server:web-01 level:error",
		"connection refused":                     "connection refused",
	}
	for in, want := range cases {
		if got := RedactText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if strings.Contains(RedactText("x 0123456789abcdef0123456789abcdef0123 y"), "0123456789") {
		t.Error("a long opaque string was kept")
	}
}

// Realistic secrets from logs, shell history and configuration, as they
// reach a Case's evidence: the secret goes and the context stays.
func TestRedactRealisticSecrets(t *testing.T) {
	for in, want := range map[string]string{
		"DB_PASSWORD=Tr0ub4dor&3 docker compose up":                                      "DB_PASSWORD=[redacted] docker compose up",
		"export PGPASSWORD='hunter2'; psql -h db":                                        "export PGPASSWORD=[redacted]; psql -h db",
		"MYSQL_PWD=hunter2 mysql":                                                        "MYSQL_PWD=[redacted] mysql",
		"Authorization: Basic dXNlcjpwYXNzd29yZA==":                                      "Authorization: Basic [redacted]",
		"Authorization: Bearer abcdef123456":                                             "Authorization: Bearer [redacted]",
		"git clone https://deploy:S3cr3tPw@git.example.com/app.git":                      "git clone https://deploy:[redacted]@git.example.com/app.git",
		"REDIS_URL=redis://:hunter2@cache:6379/0":                                        "REDIS_URL=redis://:[redacted]@cache:6379/0",
		"connect redis://:hunter2@cache:6379/0":                                          "connect redis://:[redacted]@cache:6379/0",
		"mysql -u root -phunter2 shop":                                                   "mysql -u root -p[redacted] shop",
		"pg_dump --password hunter2 shop":                                                "pg_dump --password [redacted] shop",
		"aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY":               "aws_secret_access_key = [redacted]",
		`{"api_key": "f3a9c2e1b7"}`:                                                      `{"api_key": [redacted]}`,
		"stripe sk_live_51HxAbCdEfGhIjKl":                                                "stripe [redacted]",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3Blbn\n-----END OPENSSH PRIVATE KEY-----": "[redacted]",
		// Kept: not credentials.
		"Accepted password for root from 203.0.113.7 port 22 ssh2": "Accepted password for root from 203.0.113.7 port 22 ssh2",
		"docker run -p 8080:80 nginx":                              "docker run -p 8080:80 nginx",
		"pam_unix(sshd:session): session opened for user root":     "pam_unix(sshd:session): session opened for user root",
		"GET http://web-1:8080/api/health 200":                     "GET http://web-1:8080/api/health 200",
		"author=dana":                                              "author=dana",
	} {
		if got := RedactText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestTokens(t *testing.T) {
	got := tokens("Pulled nginx:1.27 to /var/lib/docker at 10.0.0.5; a")
	for _, want := range []string{"pulled", "nginx:1.27", "nginx", "1.27", "27", "var/lib/docker", "var", "lib", "docker", "10.0.0.5"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	if slices.Contains(got, "a") {
		t.Error("one-character words are not tokens")
	}
	vault := func(b byte) *platform.Vault {
		v, err := platform.NewVault(bytes.Repeat([]byte{b}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	m := &Module{Vault: vault(1)}
	a, b := m.blindTokens("Exit status 137"), m.blindTokens("exit STATUS 137 exit")
	if len(a) != 3 || !slices.Equal(a, b) {
		t.Errorf("tokens %v %v", a, b)
	}
	other := &Module{Vault: vault(2)}
	if slices.Equal(other.blindTokens("exit"), m.blindTokens("exit")) {
		t.Error("the hash is not keyed")
	}
}

func TestVerifyText(t *testing.T) {
	q := func(s string) TextQuery {
		n, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return TextQuery{Node: n}
	}
	text := "step 2 failed: exit status 137\nretrying"
	if !verifyText(text, q(`"exit status 137" retrying`)) || verifyText(text, q("exit -retrying")) || verifyText(text, q("missing")) {
		t.Error("verifyText")
	}
}

func TestHighlight(t *testing.T) {
	if got := Highlight("web-01 Web", []string{"web"}); !slices.Equal(got, [][2]int{{0, 3}, {7, 10}}) {
		t.Errorf("got %v", got)
	}
	// UTF-16 offsets: the emoji counts as two units.
	if got := Highlight("😀 web", []string{"web"}); !slices.Equal(got, [][2]int{{3, 6}}) {
		t.Errorf("got %v", got)
	}
	if got := Highlight("abcabc", []string{"abc", "bca"}); !slices.Equal(got, [][2]int{{0, 6}}) {
		t.Errorf("merge %v", got)
	}
}

func TestCursor(t *testing.T) {
	m := &Module{}
	c := m.sealCursor("type:server", cursor{Offset: 25})
	var out cursor
	if !m.openCursor(c, "type:server", &out) || out.Offset != 25 {
		t.Fatal("round trip")
	}
	if m.openCursor(c, "type:stack", &out) {
		t.Error("a cursor opened for another query")
	}
	body, sig, _ := strings.Cut(c, ".")
	forged := m.sealCursor("type:server", cursor{Offset: 5000})
	_, forgedBody, _ := strings.Cut(forged, ".")
	if m.openCursor(strings.Split(forged, ".")[0]+"."+sig, "type:server", &out) || m.openCursor(body+"."+forgedBody, "type:server", &out) {
		t.Error("a tampered cursor opened")
	}
}

func TestScopeSees(t *testing.T) {
	s := &Scope{items: map[string]bool{"action/a": true}, sites: map[string]bool{}, workspaces: map[string]bool{"w": true}}
	s.User.ID, s.User.Role = "u", "viewer"
	s.reach = func(kind, id string) bool { return kind == "server" && id == "1" }
	s.Restricted = true
	cases := []struct {
		any, all  []string
		role      string
		grantable bool
		want      bool
	}{
		{[]string{"server/1"}, nil, "viewer", false, true},
		{[]string{"server/2"}, nil, "viewer", false, false},
		{[]string{"stack/9"}, nil, "admin", true, false},
		{[]string{"server/1"}, nil, "admin", false, false},
		{[]string{"server/1"}, nil, "admin", true, true},
		{[]string{"item/action/a"}, nil, "viewer", false, true},
		{[]string{"item/action/b"}, nil, "viewer", false, false},
		{[]string{"workspace/w"}, nil, "viewer", false, true},
		{[]string{"workspace/x"}, nil, "viewer", false, false},
		{[]string{"role/admin", "user/u"}, nil, "viewer", false, true},
		{[]string{"role/admin", "user/v"}, nil, "viewer", false, false},
		{[]string{"public"}, []string{"server/1", "server/2"}, "viewer", false, false},
		{[]string{"public"}, []string{"server/1"}, "viewer", false, true},
	}
	for i, c := range cases {
		if got := s.Sees(c.any, c.all, c.role, c.grantable); got != c.want {
			t.Errorf("%d %+v: got %v", i, c, got)
		}
	}
}
