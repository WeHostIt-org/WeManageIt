package imports

import "testing"

// An import reuses a saved repository with the same remote, however the
// address is written, instead of saving a copy.
func TestImportReusesSameRemote(t *testing.T) {
	saved := []savedRepository{
		{id: "1", name: "compose", url: "https://git.example.org/team/compose.git", branch: "main"},
		{id: "2", name: "docs", url: "https://git.example.org/team/docs.git", branch: "main"},
	}
	for _, url := range []string{"git@git.example.org:team/compose.git", "https://git.example.org/team/compose", "https://GIT.example.org/team/compose/"} {
		if r, ok := sameRemote(saved, url); !ok || r.id != "1" {
			t.Errorf("%s: %+v %v", url, r, ok)
		}
	}
	if r, ok := sameRemote(saved, "https://git.example.org/team/compose-old.git"); ok {
		t.Errorf("another remote reused %+v", r)
	}
	if _, ok := sameRemote(nil, "https://git.example.org/team/compose.git"); ok {
		t.Error("reused with nothing saved")
	}
}
