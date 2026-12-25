package proxmox

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

// TestConsoleLoginUserData: the snippet on the node holds a hash of the
// console password, never the password, and extra cloud-init beside it stays.
func TestConsoleLoginUserData(t *testing.T) {
	none, err := newConsoleLogin(false)
	base := map[string]any{"hostname": "web-01"}
	if err != nil || none != nil || none.userData(base) != nil || base["chpasswd"] != nil {
		t.Fatalf("a password nobody asked for: %v %v", none, base)
	}
	l, err := newConsoleLogin(true)
	if err != nil {
		t.Fatal(err)
	}
	if other, _ := newConsoleLogin(true); len(l.password) != 24 || other.password == l.password {
		t.Fatal("the password is not random")
	}
	if err := l.userData(base); err != nil {
		t.Fatal(err)
	}
	doc, _, err := (&Module{}).cloudInit(Resolved{}, "", "chpasswd:\n  users:\n    - {name: ops, type: RANDOM}\n", base)
	if err != nil || strings.Contains(doc, l.password) {
		t.Fatalf("%v\n%s", err, doc)
	}
	var out struct {
		Chpasswd struct {
			Expire *bool
			Users  []struct{ Name, Password, Type string }
		}
	}
	if err := yaml.Unmarshal([]byte(doc), &out); err != nil {
		t.Fatal(err)
	}
	c := out.Chpasswd
	if c.Expire == nil || *c.Expire || len(c.Users) != 2 || c.Users[0].Name != "root" || c.Users[0].Type != "hash" || c.Users[1].Name != "ops" ||
		bcrypt.CompareHashAndPassword([]byte(c.Users[0].Password), []byte(l.password)) != nil {
		t.Fatalf("user-data %s", doc)
	}
}
