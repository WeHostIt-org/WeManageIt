package stacks

import "testing"

// TestEnvReferences: bao:// values in a Stack's env are found (quoted or
// not), malformed ones are refused when the Stack is saved.
func TestEnvReferences(t *testing.T) {
	env := "PLAIN=1\n# NOTE=bao://secret/x\nDB_PASSWORD=bao://secret/web/db#password\nexport API=\"bao://secret/web/api\"\n"
	got := envReferences(env)
	if len(got) != 2 || got["DB_PASSWORD"] != "bao://secret/web/db#password" || got["API"] != "bao://secret/web/api" {
		t.Fatalf("references %v", got)
	}
	ok := Configuration{EnvFile: "DB_PASSWORD=bao://secret/web/db#password\n"}
	if err := validateConfiguration(ok, "services: {}\n"); err != nil {
		t.Fatal(err)
	}
	bad := Configuration{EnvFile: "DB_PASSWORD=bao://secret\n"}
	if err := validateConfiguration(bad, "services: {}\n"); err == nil {
		t.Fatal("accepted a malformed reference")
	}
}
