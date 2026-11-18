package fileshare

import (
	"testing"

	"wemanageit/internal/modules/flows"
)

func TestTransferPatterns(t *testing.T) {
	s := flows.TransferSpec{Include: []string{"*.csv", "reports/*.pdf"}, Exclude: []string{"tmp-*"}}
	for rel, want := range map[string]bool{
		"/a.csv": true, "/deep/b.csv": true, "/reports/x.pdf": true, "/other/x.pdf": false,
		"/tmp-a.csv": false, "/a.txt": false,
	} {
		if got := selected(s, rel); got != want {
			t.Errorf("%s: %v", rel, got)
		}
	}
	if !selected(flows.TransferSpec{}, "/anything") {
		t.Error("no patterns selects everything")
	}
}

func TestTransferChecks(t *testing.T) {
	ok := flows.TransferSpec{Mode: "copy", Overwrite: "ifNewer", Verify: "size"}
	if err := checkTransfer(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []flows.TransferSpec{
		{Mode: "wipe", Overwrite: "never", Verify: "size"},
		{Mode: "copy", Overwrite: "sometimes", Verify: "size"},
		{Mode: "copy", Overwrite: "never", Verify: "md5"},
		{Mode: "copy", Overwrite: "never", Verify: "size", MirrorDeletions: true},
		{Mode: "copy", Overwrite: "never", Verify: "size", Include: []string{"[x"}},
	} {
		if checkTransfer(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"/", "/in", true}, {"/a", "/a/b", true}, {"/a/b", "/a", true}, {"/a", "/ab", false}, {"/a", "/b", false}, {"/a", "/a", true}} {
		if overlaps(c.a, c.b) != c.want {
			t.Errorf("overlaps(%s, %s)", c.a, c.b)
		}
	}
}
