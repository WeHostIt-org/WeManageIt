package builders

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Lease is one run's server on a Builder. Release frees it: a pool server's
// slot, or a temporary instance, which is terminated and forgotten.
type Lease struct {
	EnvironmentID string
	Name          string
	release       func()
}

// Release ends the lease. It is safe to call more than once.
func (l *Lease) Release() {
	if l.release != nil {
		l.release()
		l.release = nil
	}
}

func (m *Module) poll() time.Duration {
	if m.Poll > 0 {
		return m.Poll
	}
	return 2 * time.Second
}

// Acquire finds a server on a Builder for the current execution, waiting
// while every server is busy. agentOnly limits pools to servers running the
// agent. Progress is written to out.
func (m *Module) Acquire(ctx context.Context, builderID string, agentOnly bool, out io.Writer) (*Lease, error) {
	b, err := m.Get(ctx, builderID)
	if err != nil {
		return nil, errors.New("The Builder was deleted")
	}
	if b.Kind == "aws" {
		return m.launch(ctx, b, out)
	}
	job := jobs.Current(ctx)
	waiting := false
	for {
		l, busy, err := m.take(ctx, b, job, agentOnly)
		if err != nil {
			return nil, err
		}
		if l != nil {
			fmt.Fprintf(out, "Builder %s: running on %s.\n", b.Name, l.Name)
			return l, nil
		}
		if !waiting {
			fmt.Fprintf(out, "Builder %s: all %d servers are busy or offline; waiting for a free slot.\n", b.Name, busy)
			waiting = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(m.poll()):
		}
	}
}

// take leases the least busy online server with a free slot, under a lock
// per Builder so simultaneous runs spread across servers. Slots held by
// executions that are no longer running are freed first.
func (m *Module) take(ctx context.Context, b Builder, job string, agentOnly bool) (*Lease, int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.builder.' || $1))`, b.ID); err != nil {
		return nil, 0, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM builder_leases l WHERE builder_id=$1 AND job_id<>'' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=l.job_id AND j.state IN ('pending','running'))`, b.ID); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(ctx, `SELECT e.id::text,e.name,e.endpoint LIKE 'agent://%',
 (SELECT count(*) FROM builder_leases l WHERE l.builder_id=$1 AND l.environment_id=e.id),
 COALESCE((SELECT max(started_at) FROM builder_leases l WHERE l.environment_id=e.id),'epoch')
 FROM environments e WHERE e.id=ANY($2::uuid[]) AND e.kind='docker'`, b.ID, b.EnvironmentIDs)
	if err != nil {
		return nil, 0, err
	}
	type candidate struct {
		id, name string
		agent    bool
		busy     int
		last     time.Time
	}
	var all []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.name, &c.agent, &c.busy, &c.last); err != nil {
			rows.Close()
			return nil, 0, err
		}
		all = append(all, c)
	}
	rows.Close()
	if len(all) == 0 {
		return nil, 0, errors.New("The Builder has no servers left; edit it")
	}
	var best *candidate
	for i := range all {
		c := &all[i]
		if c.busy >= b.Slots || (agentOnly && !c.agent) || (c.agent && m.Online != nil && !m.Online(ctx, c.id)) {
			continue
		}
		if best == nil || c.busy < best.busy || (c.busy == best.busy && c.last.Before(best.last)) {
			best = c
		}
	}
	if best == nil {
		return nil, len(all), nil
	}
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO builder_leases(id,builder_id,environment_id,job_id) VALUES($1,$2,$3::uuid,$4)`, id, b.ID, best.id, job); err != nil {
		return nil, 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	return &Lease{EnvironmentID: best.id, Name: best.name, release: func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(ctx, `DELETE FROM builder_leases WHERE id=$1`, id)
	}}, 0, nil
}

// shellQuote quotes s for sh.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// userData is the instance's first-boot script: install and start Docker
// when the image lacks it, run the setup script, then start the agent with
// builds and checkouts enabled. The instance shuts itself down (and so
// terminates) after maxMinutes in case Core cannot.
func userData(a AWS, core, name, key string) string {
	var s strings.Builder
	s.WriteString("#!/bin/sh\n# WeManageIt temporary build instance\n")
	fmt.Fprintf(&s, "(sleep %d; shutdown -h now) >/dev/null 2>&1 &\n", a.MaxMinutes*60)
	s.WriteString("set -eu\n")
	s.WriteString("if ! command -v docker >/dev/null 2>&1; then\n  if command -v dnf >/dev/null 2>&1; then dnf install -y docker\n  elif command -v yum >/dev/null 2>&1; then yum install -y docker\n  elif command -v apt-get >/dev/null 2>&1; then apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io\n  fi\nfi\n")
	s.WriteString("systemctl enable --now docker 2>/dev/null || service docker start\n")
	if strings.TrimSpace(a.Setup) != "" {
		s.WriteString(strings.TrimRight(a.Setup, "\n") + "\n")
	}
	s.WriteString("mkdir -p /etc/wemanageit /var/lib/wemanageit-agent/checkouts\numask 077\n")
	fmt.Fprintf(&s, "printf '%%s' %s > /etc/wemanageit/enrollment.key\n", shellQuote(key))
	args := []string{"-core=" + core, "-name=" + name, "-builds", "-checkouts=/var/lib/wemanageit-agent/checkouts"}
	if a.CoreCA != "" {
		// Sent base64-encoded: nothing in the certificate is read by the shell.
		fmt.Fprintf(&s, "printf '%%s' %s | base64 -d > /etc/wemanageit/core-ca.pem\n", shellQuote(base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(a.CoreCA)+"\n"))))
		args = append(args, "-ca=/etc/wemanageit/core-ca.pem")
	}
	s.WriteString("docker run -d --name wemanageit-agent --restart unless-stopped -v /var/run/docker.sock:/var/run/docker.sock -v /etc/wemanageit:/etc/wemanageit:ro -v /var/lib/wemanageit-agent:/var/lib/wemanageit-agent " + shellQuote(a.AgentImage))
	for _, arg := range args {
		s.WriteString(" " + shellQuote(arg))
	}
	s.WriteString("\n")
	return s.String()
}

// launch starts a temporary instance for one run and waits for its agent.
func (m *Module) launch(ctx context.Context, b Builder, out io.Writer) (*Lease, error) {
	a := *b.AWS
	core := a.CoreURL
	if core == "" && m.PublicURL != nil {
		core = strings.TrimRight(m.PublicURL(ctx), "/")
	}
	if !strings.HasPrefix(core, "https://") {
		return nil, errors.New("Set Core's HTTPS address on the Builder, or the public URL in Settings, so instances can reach Core")
	}
	// Instances trust Core's own authority when it is not publicly trusted
	// and the Builder names no CA.
	if a.CoreCA == "" && m.CoreCA != nil {
		a.CoreCA = m.CoreCA(ctx)
	}
	c, err := m.ec2(ctx, b)
	if err != nil {
		return nil, err
	}
	// Wait for capacity under the Builder's instance limit, then record the
	// instance before launching so a crash cannot leave it untracked.
	id := platform.ID()
	name := "wmi-builder-" + strings.ReplaceAll(id, "-", "")[:12]
	job := jobs.Current(ctx)
	waiting := false
	for {
		ok, err := m.reserve(ctx, b, id, name, job)
		if err != nil {
			return nil, err
		}
		if ok {
			break
		}
		if !waiting {
			fmt.Fprintf(out, "Builder %s: %d instances are running; waiting for one to finish.\n", b.Name, a.MaxInstances)
			waiting = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(m.poll()):
		}
	}
	lease := &Lease{Name: name}
	lease.release = func() { m.teardown(id, out) }
	fail := func(err error) (*Lease, error) {
		m.note(id, "failed", err.Error())
		lease.Release()
		return nil, err
	}
	keyID, token, err := m.IssueKey(ctx, "Builder "+b.Name+" · "+name, []string{"builder:" + b.Name}, time.Duration(a.BootMinutes+5)*time.Minute, 1)
	if err != nil {
		return fail(fmt.Errorf("Could not create the instance's onboarding key: %w", err))
	}
	_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET key_id=$2 WHERE id=$1`, id, keyID)
	l := launch{AWS: a, Token: id, Name: name, Builder: b.Name, UserData: userData(a, core, name, token), Spot: a.Spot}
	kind := "on-demand"
	if a.Spot {
		kind = "Spot"
	}
	fmt.Fprintf(out, "Builder %s: launching a %s %s instance in %s.\n", b.Name, kind, a.InstanceType, a.Region)
	instance, err := c.run(ctx, l)
	if err != nil && a.Spot && a.OnDemandFallback && capacity(err) {
		fmt.Fprintf(out, "Spot capacity was refused (%v); launching on-demand instead.\n", err)
		l.Spot, l.Token = false, id+"-od"
		instance, err = c.run(ctx, l)
	}
	if err != nil {
		return fail(err)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET instance_id=$2,spot=$3,state='starting' WHERE id=$1`, id, instance, l.Spot)
	fmt.Fprintf(out, "Instance %s is starting; waiting up to %d minutes for its agent.\n", instance, a.BootMinutes)
	deadline := time.Now().Add(time.Duration(a.BootMinutes) * time.Minute)
	for {
		var env string
		err := m.DB.QueryRow(ctx, `SELECT id::text FROM environments WHERE name=$1 AND endpoint LIKE 'agent://%'`, name).Scan(&env)
		if err == nil && (m.Online == nil || m.Online(ctx, env)) {
			_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET environment_id=$2,state='ready' WHERE id=$1`, id, env)
			lease.EnvironmentID = env
			fmt.Fprintf(out, "Instance %s is ready.\n", instance)
			return lease, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fail(err)
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("Instance %s's agent did not connect within %d minutes; check the AMI, network access to %s and the setup script", instance, a.BootMinutes, core))
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(m.poll()):
		}
	}
}

// reserve records a new instance if the Builder is under its limit.
func (m *Module) reserve(ctx context.Context, b Builder, id, name, job string) (bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.builder.' || $1))`, b.ID); err != nil {
		return false, err
	}
	var open int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM builder_instances WHERE builder_id=$1 AND ended_at IS NULL`, b.ID).Scan(&open); err != nil {
		return false, err
	}
	if open >= b.AWS.MaxInstances {
		return false, nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO builder_instances(id,builder_id,region,agent_name,job_id,state) VALUES($1,$2,$3,$4,$5,'launching')`, id, b.ID, b.AWS.Region, name, job); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (m *Module) note(id, state, detail string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET state=$2,detail=$3 WHERE id=$1`, id, state, detail)
}

// teardown terminates an instance, forgets its server and revokes its key.
// It keeps the instance open, to retry from the reaper, when AWS cannot be
// reached.
func (m *Module) teardown(id string, out io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var builderID, instance, keyID, env, state string
	if m.DB.QueryRow(ctx, `SELECT builder_id::text,instance_id,key_id,environment_id,state FROM builder_instances WHERE id=$1 AND ended_at IS NULL`, id).Scan(&builderID, &instance, &keyID, &env, &state) != nil {
		return
	}
	if keyID != "" && m.RevokeKey != nil {
		_ = m.RevokeKey(ctx, keyID)
	}
	if env == "" {
		// The agent may have enrolled after the wait ended.
		var name string
		if m.DB.QueryRow(ctx, `SELECT agent_name FROM builder_instances WHERE id=$1`, id).Scan(&name) == nil {
			_ = m.DB.QueryRow(ctx, `SELECT id::text FROM environments WHERE name=$1 AND endpoint LIKE 'agent://%'`, name).Scan(&env)
		}
	}
	if env != "" && m.Forget != nil {
		_ = m.Forget(ctx, env)
	}
	if instance != "" {
		b, err := m.Get(ctx, builderID)
		if err == nil {
			var c *ec2
			if c, err = m.ec2(ctx, b); err == nil {
				err = c.terminate(ctx, instance)
			}
		}
		if err != nil {
			if out != nil {
				fmt.Fprintf(out, "Could not terminate instance %s yet (%v); Core keeps retrying.\n", instance, err)
			}
			_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET state='terminating',detail=$2 WHERE id=$1`, id, err.Error())
			return
		}
		if out != nil {
			fmt.Fprintf(out, "Instance %s terminated.\n", instance)
		}
	}
	final := "terminated"
	if state == "failed" {
		final = "failed"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE builder_instances SET state=$2,ended_at=now() WHERE id=$1`, id, final)
}

// Run cleans up after crashes and lost runs every minute: instances whose
// execution is no longer running are terminated, and stale pool slots are
// freed.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		m.Reap(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Reap terminates instances left by executions that ended, and frees slots
// held by them.
func (m *Module) Reap(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM builder_leases l WHERE job_id='' OR NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=l.job_id AND j.state IN ('pending','running'))`)
	rows, err := m.DB.Query(ctx, `SELECT i.id::text FROM builder_instances i WHERE i.ended_at IS NULL AND (i.state='terminating' OR i.job_id='' OR
 NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=i.job_id AND j.state IN ('pending','running')))`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		m.teardown(id, nil)
	}
}
