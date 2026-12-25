package proxmox

import (
	"strings"
	"testing"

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
		len(strings.Split(c.Users[0].Password, "$")) != 4 {
		t.Fatalf("user-data %s", doc)
	}
	if salt := strings.Split(c.Users[0].Password, "$")[2]; len(salt) != 16 || sha512Crypt([]byte(l.password), []byte(salt)) != c.Users[0].Password {
		t.Fatalf("user-data %s", doc)
	}
}

// TestSHA512Crypt checks the hash against what openssl passwd -6
// makes: around a block's length.
func TestSHA512Crypt(t *testing.T) {
	for _, c := range []struct{ password, salt, want string }{
		{"Hello world!", "saltstring", "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{strings.Repeat("a", 1), "x", "$6$x$6Zqbz8j5rMHIeJ1ujjjFXuZXSa/VORj.fVUEQcJc.rjR9.wCKlhZuymRQLtIEzcxNmqwX/fRNvM45BbvFayY51"},
		{strings.Repeat("b", 63), "saltstringsaltst", "$6$saltstringsaltst$cR.pUgRQdmVXCUtSMbFYb.QlNLDpf3BR/cH0Zz2XCg2DZ01fbiQcWIk7bH5UMBmZ1TP6e41CrRGIjkSmOIZZK/"},
		{strings.Repeat("c", 64), "saltstringsaltst", "$6$saltstringsaltst$T0Sy9SaBO0LLRfpZVWUh0IXGfjeP5qdpPTIgG4r4Hh26aVTSQWjS52nQx5B9BIM0Kqg1zmdJKTB98uevz5rO21"},
		{strings.Repeat("d", 130), "Ab./0123456789zZ", "$6$Ab./0123456789zZ$Xcn/FmiiTyD1/.LdOu1TzrP0dp2NpqA1R.d5r.thf/wVBhHHU7Xl4lXAHDp1sn.gXBzHPtD3h67LKX.s1mlPn0"},
	} {
		if got := sha512Crypt([]byte(c.password), []byte(c.salt)); got != c.want {
			t.Errorf("%q: %s", c.password, got)
		}
	}
}
