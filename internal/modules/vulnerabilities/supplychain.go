package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Bypassed reports that a deployment only puts back what ran before, which
// gates let through.
func Bypassed(ctx context.Context) bool { return bypassed(ctx) }

// SaveSBOM keeps an SBOM taken in from a build pipeline and matches it
// against the advisory data, like an imported one. It was read already: it
// is in format and has so many components.
func (m *Module) SaveSBOM(ctx context.Context, u platform.User, name string, digests []string, content []byte, format string, components int) (id string, err error) {
	if id, err = m.storeArtifact(ctx, "sbom", contentID(content), "", name, digests, content, "pipeline", format, components); err != nil {
		return "", errors.New("Could not save the SBOM")
	}
	// Only administrators may queue executions. A list anyone else hands in
	// is matched with the next refresh, which goes through all of them.
	if m.Scanner != nil && u.Role == "admin" && !platform.RaisedWithoutGrant(ctx) {
		_, err = m.Jobs.Enqueue(ctx, u, "vulnerability.rescan", "vulnerability-sbom:"+id, "Scan the SBOM of "+name, struct{ Artifacts []string }{[]string{id}})
		if errors.Is(err, jobs.ErrBusy) {
			err = nil // It is matched with the next refresh.
		}
	}
	return id, err
}

// Suppress asks for a suppression of an SBOM's findings of one advisory, on
// someone's statement that they do not matter. It is approved at once,
// unless the policy wants a second administrator: then it waits for one
// under Exceptions. An empty ID means that there is no such finding.
func (m *Module) Suppress(ctx context.Context, u platform.User, advisory, pkg, version, artifact, reason string, until time.Time) (string, error) {
	g, err := m.governance(ctx)
	if err != nil {
		return "", err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	x := Exception{Kind: "suppress", Advisory: advisory, Package: pkg, Scope: "artifact", ScopeID: artifact}
	s, err := m.snapshot(ctx, tx, x)
	if err != nil {
		return "", err
	}
	if version != "" {
		// The statement is about one version of the package.
		if !slices.Contains(s.Installed, version) {
			return "", nil
		}
		s.Installed = []string{version}
	}
	if s.Findings == 0 {
		return "", nil
	}
	id, status, decided := platform.ID(), "approved", u.Username
	var at *time.Time
	if g.SecondApprover {
		status, decided = "pending", ""
	} else {
		now := m.now()
		at = &now
	}
	var asker any
	if u.ID != "" {
		asker = u.ID
	}
	if r := []rune(reason); len(r) > 2000 {
		reason = string(r[:2000])
	}
	raw, _ := json.Marshal(s)
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_exceptions(id,kind,advisory,package,scope,scope_id,justification,requested_by,requester,expires_at,status,decided_by,decided_at,snapshot)
 VALUES($1,'suppress',$2,$3,'artifact',$4,$5,(SELECT id FROM users WHERE id::text=$6),$7,$8,$9,$10,$11,$12)`, id, advisory, pkg, artifact, reason, asker, u.Username, until, status, decided, at, raw); err != nil {
		return "", err
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, Action: "vulnerability.exception.request", Resource: id, Outcome: "success", Category: "change", Details: map[string]any{"from": "supply-chain", "status": status, "advisory": advisory}}); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	if status == "approved" {
		err = m.applyExceptions(ctx, io.Discard)
	}
	return id, err
}

// Withdraw ends an exception Suppress asked for.
func (m *Module) Withdraw(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE vuln_exceptions SET status='revoked' WHERE id::text=$1 AND status IN ('approved','pending')`, id)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return m.applyExceptions(ctx, io.Discard)
}
