package actions

import "testing"

// TestRunSourceNamesPage: a run from a Docs page names it (docs:<page
// ID>), and nothing else passes for one.
func TestRunSourceNamesPage(t *testing.T) {
	for _, ok := range []string{"dashboard:d-1/panel:p.1", "docs:6f1c0d7e-1234-4abc-8def-0123456789ab"} {
		if !runSource.MatchString(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"docs", "docs:", "docs:page-1", "docs:6f1c0d7e-1234-4abc-8def-0123456789ab/x", "x docs:6f1c0d7e-1234-4abc-8def-0123456789ab"} {
		if runSource.MatchString(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
