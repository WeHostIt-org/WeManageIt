package redact

import (
	"strings"
	"testing"
)

// TestConfig keeps what a change in a configuration file is about and
// hides what may be a secret, on every kind of file a difference is made
// of.
func TestConfig(t *testing.T) {
	for in, want := range map[string]string{
		"PasswordAuthentication no":                                 "PasswordAuthentication no",
		"PasswordAuthentication yes # for now":                      "PasswordAuthentication yes # for now",
		"PermitRootLogin prohibit-password":                         "PermitRootLogin prohibit-password",
		"MaxAuthTries 6":                                            "MaxAuthTries 6",
		"AuthorizedKeysFile .ssh/authorized_keys":                   "AuthorizedKeysFile .ssh/authorized_keys",
		"deploy ALL=(ALL) NOPASSWD: /usr/bin/systemctl":             "deploy ALL=(ALL) NOPASSWD: /usr/bin/systemctl",
		"server_tokens off;":                                        "server_tokens off;",
		"127.0.0.1 localhost":                                       "127.0.0.1 localhost",
		`Environment="DB_PASSWORD=two words" "B=1"`:                 `Environment="DB_PASSWORD=[redacted]`,
		"      POSTGRES_PASSWORD: hunter2":                          "      POSTGRES_PASSWORD: [redacted]",
		"      - API_KEY=abc":                                       "      - API_KEY=[redacted]",
		"image: postgres:16":                                        "image: postgres:16",
		`proxy_set_header Authorization "Basic dXNlcjpwYXNz";`:      "proxy_set_header Authorization [redacted]",
		"  user admin insecure-password hunter2":                    "  user admin insecure-password [redacted]",
		"  stats auth admin:hunter2":                                "  stats auth [redacted]",
		"//nas/x /mnt cifs username=bob,password=hun ter,uid=0 0 0": "//nas/x /mnt cifs username=bob,password=[redacted]",
		"requirepass hunter2":                                       "requirepass [redacted]",
		"0 3 * * * curl -u x https://bob:pw@host/run":               "0 3 * * * curl -u x https://bob:[redacted]@host/run",
		"0 3 * * * mysqldump -phunter2 db":                          "0 3 * * * mysqldump -p[redacted] db",
		"rocommunity: public1":                                      "rocommunity: [redacted]",
	} {
		if got := Config(in); got != want {
			t.Errorf("Config(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	key := "a\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA0Z3VS5JJcds3xfn\nabcdEFGH1234\n-----END RSA PRIVATE KEY-----\nb"
	got := Config(key)
	if strings.Contains(got, "MIIE") || strings.Contains(got, "abcdEFGH") || strings.Count(got, "\n") != strings.Count(key, "\n") || !strings.HasSuffix(got, "\nb") {
		t.Errorf("a private key: %q", got)
	}
}
