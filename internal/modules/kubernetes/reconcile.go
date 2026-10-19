package kubernetes

import (
	"context"
	"time"

	"wemanageit/internal/platform"
)

// The background loop checks Helm releases that follow their source or
// are kept to it, GitOps deployments that sync automatically, admission
// policy definitions, and Talos clusters being provisioned through Omni. One
// Core at a time does this work, holding a Postgres advisory lock.

// Start runs the loop until ctx ends.
func (m *Module) Start(ctx context.Context) {
	interval := m.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			m.reconcileDue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// Wait blocks until the loop stops.
func (m *Module) Wait() { m.running.Wait() }

// CheckEvery is how often a followed or enforced release is checked.
func (m *Module) checkEvery() time.Duration {
	if m.CheckEvery > 0 {
		return m.CheckEvery
	}
	return 5 * time.Minute
}

// reconcileDue checks what is due, if this Core holds the lock.
func (m *Module) reconcileDue(ctx context.Context) {
	// A pass never runs on forever, and its lock is on a connection of its
	// own: holding a pooled one while querying through the pool let a few
	// loops like this one take every connection and wait on each other.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	conn, err := platform.LockConn(ctx, m.DB, ":wmi.kubernetes.reconcile", false)
	if err != nil || conn == nil {
		return
	}
	defer conn.Close(context.WithoutCancel(ctx))
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM kube_helm_sources WHERE ((source->>'follow')::boolean OR (source->>'enforce')::boolean)
 AND (last_check IS NULL OR last_check < now() - make_interval(secs => $1)) ORDER BY last_check NULLS FIRST LIMIT 20`, m.checkEvery().Seconds())
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_, _ = m.reconcileRelease(ctx, id)
	}
	m.reconcileSyncs(ctx)
	m.reconcilePoliciesDue(ctx)
	m.reconcileOmni(ctx)
	every := m.SampleEvery
	if every <= 0 {
		every = time.Minute - time.Second
	}
	if m.now().Sub(m.sampled) >= every {
		m.sampled = m.now()
		m.sampleMetrics(ctx)
	}
}
