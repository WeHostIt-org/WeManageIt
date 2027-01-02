package compliance

import (
	"context"
	"strings"
	"testing"
)

// TestWindowsChecks runs the Windows baseline over the facts of a hardened
// computer, of one as Windows installs it, and of one that answers little.
func TestWindowsChecks(t *testing.T) {
	m := &Module{cache: map[string]compiled{}}
	var bench Benchmark
	for _, b := range builtin.Benchmarks {
		if b.ID == "windows-l1" {
			bench = b
		}
	}
	run := func(facts map[string]any) map[string]string {
		out := map[string]string{}
		for _, r := range m.runBenchmark(context.Background(), bench, integers(facts).(map[string]any), nil, nil, AssetInfo{Kind: "server"}) {
			out[r.Check] = r.Status
			if r.Status == "error" {
				t.Errorf("%s: %v", r.Check, r.Evidence)
			}
			if r.Status == "fail" && r.Evidence == nil {
				t.Errorf("%s has no evidence", r.Check)
			}
		}
		return out
	}
	common := func(windows map[string]any, policy string, off []any) map[string]any {
		return map[string]any{"os": map[string]any{"id": "windows", "server": true}, "windows": windows, "time": map[string]any{"ntp": policy == "drop"},
			"units":    map[string]any{"active": map[string][]any{"drop": {"EventLog"}, "accept": {"Spooler"}}[policy], "enabled": []any{}},
			"firewall": map[string]any{"backend": "windows", "off": off, "chains": []any{map[string]any{"table": "Public", "chain": "incoming", "policy": policy}}}}
	}
	good := run(common(map[string]any{"guestEnabled": 0.0, "passwordLength": 14.0, "passwordReversible": 0.0, "lockoutThreshold": 5.0, "blankPasswordsLocalOnly": true, "autoLogon": false, "uac": true, "lsaProtection": 1.0,
		"wdigest": false, "lmCompatibility": 5.0, "anonymousSam": true, "smb1": false, "smbServerSigning": true, "insecureGuest": false, "llmnr": false, "oldTls": []any{}, "remoteDesktop": true, "remoteDesktopNla": true,
		"alwaysInstallElevated": false, "autorun": 255.0, "lockAfterSeconds": 900.0, "defender": map[string]any{"realTime": true, "tamper": true, "definitionsAgeDays": 0.0}, "scriptBlockLogging": true,
		"securityLogBytes": 201326592.0, "audit": map[string]any{"logon": 3.0, "userManagement": 1.0, "groupManagement": 3.0}}, "drop", []any{}))
	for id, s := range good {
		if s != "pass" {
			t.Errorf("hardened: %s is %s", id, s)
		}
	}
	plain := map[string]any{"guestEnabled": 1.0, "passwordLength": 0.0, "passwordReversible": 1.0, "lockoutThreshold": 0.0, "blankPasswordsLocalOnly": false, "autoLogon": true, "uac": false, "lsaProtection": 0.0,
		"wdigest": true, "lmCompatibility": 1.0, "anonymousSam": false, "smb1": true, "smbServerSigning": false, "insecureGuest": true, "llmnr": true, "oldTls": []any{"TLS 1.0"}, "remoteDesktop": true, "remoteDesktopNla": false,
		"alwaysInstallElevated": true, "defender": map[string]any{"realTime": false, "tamper": false, "definitionsAgeDays": 30.0}, "scriptBlockLogging": false, "securityLogBytes": 20971520.0, "audit": map[string]any{"logon": 1.0}}
	bad := run(common(plain, "accept", []any{"Public"}))
	for id, s := range bad {
		if s != "fail" {
			t.Errorf("as installed: %s is %s", id, s)
		}
	}
	for _, k := range []string{"guestEnabled", "passwordLength", "passwordReversible", "lockoutThreshold", "lmCompatibility", "smb1", "defender", "securityLogBytes", "audit"} {
		delete(plain, k)
	}
	na := 0
	for id, s := range run(common(plain, "drop", []any{})) {
		if s == "na" {
			na++
			if strings.HasPrefix(id, "windows.smb.server") {
				t.Errorf("%s does not apply", id)
			}
		}
	}
	if na != 11 {
		t.Errorf("%d checks do not apply without an answer", na)
	}
}
