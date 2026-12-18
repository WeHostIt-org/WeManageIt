package inventory

import (
	"context"
	"testing"
)

// TestIacPermKind: IaC's assets are read with Read infrastructure as code
// and changed with Manage infrastructure as code, both only for projects
// whose Access list shows them to the person; the Inventory and
// Infrastructure rights do not reach them.
func TestIacPermKind(t *testing.T) {
	a := row{kind: "iac-resource", permKind: "iac", permID: "p1"}
	cases := []struct {
		name        string
		rights      map[string]bool
		visible     bool
		read, write bool
	}{
		{"no right", map[string]bool{RightInfrastructure: true, RightInventory: true}, true, false, false},
		{"read, hidden project", map[string]bool{RightIacRead: true}, false, false, false},
		{"read", map[string]bool{RightIacRead: true}, true, true, false},
		{"manage, hidden project", map[string]bool{RightIacRead: true, RightIacManage: true, RightInventory: true}, false, false, false},
		{"manage", map[string]bool{RightIacRead: true, RightIacManage: true}, true, true, true},
	}
	m := &Module{}
	for _, c := range cases {
		v := &viewer{g: Grants{UserID: "u", Rights: c.rights}, iac: map[string]bool{"p1": c.visible}, hidden: map[string]bool{}}
		if got := v.can(a); got != c.read {
			t.Errorf("%s: read %v", c.name, got)
		}
		if got := m.canWrite(context.Background(), v, a, ""); got != c.write {
			t.Errorf("%s: write %v", c.name, got)
		}
	}
	admin := &viewer{g: Grants{Admin: true}}
	if !admin.can(a) || !m.canWrite(context.Background(), admin, a, "") {
		t.Fatal("administrators")
	}
}

// TestScorePairsWeakerClaim: a pair shares an identifier only as strongly
// as the weaker claim, so state's medium claim to a cloud server's ID
// never counts as the provider's strong one.
func TestScorePairsWeakerClaim(t *testing.T) {
	k := [2]string{"cloud-instance:hetzner", "4711"}
	groups := map[[2]string][]string{k: {"cloud", "iac"}}
	strength := map[[3]string]int{{"cloud", k[0], k[1]}: 3, {"iac", k[0], k[1]}: 2}
	sc := scorePairs(groups, strength)[pairKey("cloud", "iac")]
	if sc == nil || sc.strong != 0 || sc.medium != 1 {
		t.Fatalf("%+v", sc)
	}
	strength[[3]string{"iac", k[0], k[1]}] = 3
	if sc := scorePairs(groups, strength)[pairKey("cloud", "iac")]; sc.strong != 1 {
		t.Fatalf("two strong claims %+v", sc)
	}
}
