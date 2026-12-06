package audit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// unsent is an error pgx reports when nothing reached the server.
type unsent struct{}

func (unsent) Error() string     { return "dial tcp: connection refused" }
func (unsent) SafeToRetry() bool { return true }

func TestStartRetriesErrorsThatWroteNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, fail := range []error{unsent{}, &pgconn.PgError{Code: "53300"}, &pgconn.PgError{Code: "40P01"}} {
		calls := 0
		id, err := retryTransient(ctx, func(context.Context) (int64, error) {
			calls++
			if calls < 3 {
				return 0, fail
			}
			return 42, nil
		})
		if err != nil || id != 42 || calls != 3 {
			t.Fatalf("%v: id %d, err %v, calls %d", fail, id, err, calls)
		}
	}
}

func TestStartGivesUpOnLastingFailures(t *testing.T) {
	// A refused insert (a constraint, a permission, a read-only server) is
	// not tried again.
	calls := 0
	_, err := retryTransient(context.Background(), func(context.Context) (int64, error) {
		calls++
		return 0, &pgconn.PgError{Code: "25006"}
	})
	if err == nil || calls != 1 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
	// A database that stays unreachable is refused when the budget ends.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	_, err = retryTransient(ctx, func(context.Context) (int64, error) { return 0, unsent{} })
	if !errors.As(err, new(unsent)) || time.Since(began) > 2*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(began))
	}
}

// A busy database is not an unavailable trail: with every pooled connection
// in use for longer than the old 5-second limit, the operation waits for a
// connection and runs.
func TestOperationsWaitForABusyPool(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	held := []*pgxpool.Conn{}
	for f.db.Stat().AcquiredConns() < f.db.Stat().MaxConns() {
		c, err := f.db.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	go func() {
		time.Sleep(6 * time.Second)
		for _, c := range held {
			c.Release()
		}
	}()
	began := time.Now()
	f.call(t, "ada", "PUT", "/api/things/7", `{"name":"web"}`, 200)
	if time.Since(began) < 5*time.Second {
		t.Fatalf("the pool was not busy: %v", time.Since(began))
	}
	if got := f.events(t, "action=api.request"); len(got) != 1 || got[0].Outcome != "success" {
		t.Fatalf("%+v", got)
	}
}

// The wait is bounded: a pool that stays busy past the budget refuses.
func TestOperationsAreRefusedWhenThePoolStaysBusy(t *testing.T) {
	f := newFixture(t)
	defer func(b time.Duration) { startBudget = b }(startBudget)
	startBudget = time.Second
	ctx := context.Background()
	held := []*pgxpool.Conn{}
	for f.db.Stat().AcquiredConns() < f.db.Stat().MaxConns() {
		c, err := f.db.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	f.call(t, "ada", "PUT", "/api/things/7", `{"name":"web"}`, 503)
	for _, c := range held {
		c.Release()
	}
	if got := f.events(t, "action=api.request"); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
