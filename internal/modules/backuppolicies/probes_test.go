package backuppolicies

import (
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestProbesMustAnswer: an agent that ignored a database probe (too old to
// know them) leaves a restore test that cannot pass.
func TestProbesMustAnswer(t *testing.T) {
	probes := []agentprotocol.BackupProbe{{Engine: "sqlite", Path: "/srv/app/app.db"}, {Engine: "mysql-dump", Path: "/srv/dumps/all.sql"}}
	res := agentprotocol.BackupRestoreTestResult{Status: "passed", Checks: []agentprotocol.BackupCheckRun{{Name: agentprotocol.ProbeCheckName(probes[0]), Status: "passed"}}}
	unanswered(&res, probes)
	if res.Status != "failed" || len(res.Checks) != 2 || res.Checks[1].Status != "failed" || res.ProblemCount != 1 {
		t.Fatalf("unanswered probe: %+v", res)
	}
	all := agentprotocol.BackupRestoreTestResult{Status: "passed", Checks: []agentprotocol.BackupCheckRun{
		{Name: agentprotocol.ProbeCheckName(probes[0]), Status: "passed"}, {Name: agentprotocol.ProbeCheckName(probes[1]), Status: "passed"}}}
	unanswered(&all, probes)
	if all.Status != "passed" || len(all.Checks) != 2 {
		t.Fatalf("answered probes: %+v", all)
	}
	for _, bad := range [][]agentprotocol.BackupProbe{
		{{Engine: "oracle", Path: "/x"}},
		{{Engine: "sqlite", Path: "relative.db"}},
		{{Engine: "sqlite", Path: "/srv/../etc/shadow"}},
		{{Engine: "sqlite", Path: "/"}},
	} {
		if checkProbes(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := checkProbes(probes); err != nil {
		t.Errorf("refused good probes: %v", err)
	}
}
