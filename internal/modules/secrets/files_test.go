package secrets

import "testing"

// TestLooksSecret: a reference is what a file should have; a value in the
// open, also next to one, is refused.
func TestLooksSecret(t *testing.T) {
	for text, want := range map[string]bool{
		"password=${secret:DB_PASSWORD}\nkeep=me":                               false,
		"password: \"${secret:DB_PASSWORD}\"\nuser: app":                        false,
		"dsn=postgres://app:${secret:DB_PASSWORD}@db.example.com/app":           false,
		"token=${secret:bao://default/secret/shop#token}":                       false,
		"password=${value:PASS}":                                                false,
		"a=${secret:A}\ndsn=postgres://app:Vq7dTz4mRk9wXc2p@db.example.com/app": true,
		"aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzzzzzKEY0":      true,
	} {
		if looksSecret(text) != want {
			t.Errorf("looksSecret(%q) is %v", text, !want)
		}
	}
}
