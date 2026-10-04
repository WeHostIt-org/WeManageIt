package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

func TestLeasesExcludeOverlappingWork(t *testing.T) {
	m, u := fixture(t)
	ctx := context.Background()
	if err := m.Lease(ctx, "compose:x"); err == nil {
		t.Fatal("lease outside an execution accepted")
	}
	step, proceed := make(chan error), make(chan struct{})
	m.Handle("idle", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		<-ctx.Done()
		return ctx.Err()
	})
	m.Handle("holder", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		step <- m.Lease(ctx, "compose:running")
		err := m.Lease(ctx, "compose:x")
		if err == nil {
			err = m.Lease(ctx, "compose:x") // re-leasing a held resource is idempotent
		}
		step <- err
		<-proceed
		m.Release(ctx, "compose:x")
		step <- m.Lease(ctx, "compose:until-finish")
		<-proceed
		return nil
	})
	cancel := func(j Job, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Cancel(ctx, u, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	idle, err := m.Enqueue(ctx, u, "idle", "compose:running", "idle", nil)
	if err != nil {
		t.Fatal(err)
	}
	runWorker(t, m)
	waitJob(t, m, idle.ID, "running")
	holder, err := m.Enqueue(ctx, u, "holder", "sync:a", "holder", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-step; !errors.Is(err, ErrBusy) {
		t.Fatal("lease granted for a resource owned by another running job", err)
	}
	if err = <-step; err != nil {
		t.Fatal(err)
	}
	if _, err = m.Enqueue(ctx, u, "idle", "compose:x", "overlap", nil); !errors.Is(err, ErrBusy) {
		t.Fatal("job accepted for a leased resource", err)
	}
	proceed <- struct{}{}
	if err = <-step; err != nil {
		t.Fatal(err)
	}
	cancel(m.Enqueue(ctx, u, "idle", "compose:x", "after release", nil))
	if _, err = m.Enqueue(ctx, u, "idle", "compose:until-finish", "overlap", nil); !errors.Is(err, ErrBusy) {
		t.Fatal("second lease not enforced", err)
	}
	proceed <- struct{}{}
	waitJob(t, m, holder.ID, "succeeded")
	var leases int
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM job_leases`).Scan(&leases); err != nil || leases != 0 {
		t.Fatal("leases not released at completion", leases, err)
	}
	cancel(m.Enqueue(ctx, u, "idle", "compose:until-finish", "after finish", nil))
	cancel(idle, nil)
}
