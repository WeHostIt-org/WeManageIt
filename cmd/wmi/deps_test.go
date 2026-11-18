package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestClientStaysSmall keeps what running things on Core needs out of the
// command-line client. One import of a server module pulls in Actions and,
// with them, the database drivers: that once took each client binary from
// 26 MB to 45 MB, past the size the build job can upload for six platforms.
func TestClientStaysSmall(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not available")
	}
	out, err := exec.Command(goBin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	banned := []string{
		"wemanageit/internal/server",
		"wemanageit/internal/modules/actions",
		"wemanageit/internal/modules/alerts",
		"wemanageit/internal/modules/flows",
		"wemanageit/internal/modules/procedures",
		"github.com/microsoft/go-mssqldb",
		"github.com/sijms/go-ora/v2",
		"github.com/go-sql-driver/mysql",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, b := range banned {
			if dep == b {
				t.Errorf("the client imports %s; import a package of plain types instead (see internal/modules/procedures/steps)", dep)
			}
		}
	}
}
