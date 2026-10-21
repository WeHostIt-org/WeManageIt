package actions

import (
	"os"
	"strings"
	"testing"
)

func TestDepsLockKey(t *testing.T) {
	a, b := depsLockKey("env-1", "k1"), depsLockKey("env-2", "k1")
	if a == b || a != depsLockKey("env-1", "k1") || depsLockKey("env-1", "k2") == a {
		t.Fatal("lock keys must name one cache on one server")
	}
	if depsLockWait <= 0 {
		t.Fatal("the wait for the install lock must be bounded")
	}
}

// TestDepsLockUsesDedicatedSchemaScopedLock guards the install lock: it is
// taken with platform.LockConn (a dedicated connection whose key includes
// current_schema()), never pg_advisory_lock on a pooled connection.
func TestDepsLockUsesDedicatedSchemaScopedLock(t *testing.T) {
	src, err := os.ReadFile("depsrun.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "pg_advisory_lock") || strings.Contains(string(src), "DB.Acquire(") {
		t.Fatal("depsrun.go takes an advisory lock on a pooled connection")
	}
	lock, err := os.ReadFile("../../platform/database.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lock), "hashtext(current_schema() || $1)") {
		t.Fatal("platform.LockConn no longer scopes lock keys by schema")
	}
}
