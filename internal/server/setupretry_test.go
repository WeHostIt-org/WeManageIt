package server

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestRetryDeadlock: a module setup that deadlocks with another Core's
// work (SQLSTATE 40P01, wrapped as modules return it) is run again; other
// errors are not, and the retries end (stage 8 pipeline fix).
func TestRetryDeadlock(t *testing.T) {
	deadlock := fmt.Errorf("tenancy: %w", &pgconn.PgError{Code: "40P01", Message: "deadlock detected"})
	calls := 0
	v, err := retryDeadlock(5, func(*[]func()) (int, error) {
		calls++
		if calls < 3 {
			return 0, deadlock
		}
		return 7, nil
	})
	if err != nil || v != 7 || calls != 3 {
		t.Fatalf("v %d err %v calls %d", v, err, calls)
	}
	calls = 0
	other := errors.New("relation does not exist")
	if _, err := retryDeadlock(5, func(*[]func()) (int, error) { calls++; return 0, other }); err != other || calls != 1 {
		t.Fatalf("other error retried: %v %d", err, calls)
	}
	calls = 0
	if _, err := retryDeadlock(2, func(*[]func()) (int, error) { calls++; return 0, deadlock }); !errors.Is(err, deadlock) || calls != 2 {
		t.Fatalf("gave up after %d: %v", calls, err)
	}
	// What a failed attempt opened is closed before the next; a successful
	// one keeps what it opened (stage 8 review L6).
	closed, opened := 0, 0
	if _, err := retryDeadlock(5, func(undo *[]func()) (int, error) {
		opened++
		*undo = append(*undo, func() { closed++ })
		if opened < 3 {
			return 0, deadlock
		}
		return 1, nil
	}); err != nil || opened != 3 || closed != 2 {
		t.Fatalf("opened %d closed %d: %v", opened, closed, err)
	}
}
