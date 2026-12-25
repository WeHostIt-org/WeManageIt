package main

import (
	"strings"
	"testing"
)

// TestCheckUpgradeOnlyOnACopy: the trial changes the database it is given,
// so it refuses every one that is not named as a copy, before it connects.
func TestCheckUpgradeOnlyOnACopy(t *testing.T) {
	for _, name := range []string{"wemanageit", "trial", "wemanageit_trial_old"} {
		t.Setenv("DATABASE_URL", "postgres://wmi:hunter2@127.0.0.1:1/"+name)
		err := checkUpgrade()
		if err == nil || !strings.Contains(err.Error(), "_trial") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
