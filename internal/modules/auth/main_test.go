package auth

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestMain hashes passwords at the lowest bcrypt cost: every fixture
// runs first-run setup, and cost 12 under -race took the package past
// CI's timeout.
func TestMain(m *testing.M) {
	PasswordCost = bcrypt.MinCost
	os.Exit(m.Run())
}
