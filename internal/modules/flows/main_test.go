package flows

import (
	"os"
	"testing"
)

// TestMain lets the test binary act as git's ssh program for the Git
// node's tests, as Core's own executable does (GitSSHProgram).
func TestMain(m *testing.M) {
	if GitSSHProgram() {
		return
	}
	os.Exit(m.Run())
}
