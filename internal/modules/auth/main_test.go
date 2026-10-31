package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"os"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestMain hashes passwords at the lowest bcrypt cost: every fixture
// runs first-run setup, and cost 12 under -race took the package past
// CI's timeout. Schemas the fixtures reused are dropped at the end.
func TestMain(m *testing.M) {
	PasswordCost = bcrypt.MinCost
	code := m.Run()
	dropSchemas()
	os.Exit(code)
}

// testKeys are RSA keys shared by tests: the n-th key a test asks for is
// the same in every test, so a key is generated once per binary while the
// keys within one test stay distinct.
var testKeys struct {
	sync.Mutex
	keys []*rsa.PrivateKey
	next map[*testing.T]int
}

func testKey(t *testing.T) (*rsa.PrivateKey, error) {
	t.Helper()
	testKeys.Lock()
	defer testKeys.Unlock()
	if testKeys.next == nil {
		testKeys.next = map[*testing.T]int{}
	}
	n := testKeys.next[t]
	testKeys.next[t] = n + 1
	if n == len(testKeys.keys) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		testKeys.keys = append(testKeys.keys, key)
	}
	return testKeys.keys[n], nil
}
