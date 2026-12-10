package vulnerabilities

import (
	"context"
	"log/slog"

	"wemanageit/internal/modules/jobs"
)

// NoLongerDeployed is the reason recorded on findings resolved because no
// server uses their image any more.
const NoLongerDeployed = "No Longer Deployed"

// undeployedDetail is the event detail of such a resolution.
const undeployedDetail = NoLongerDeployed + ": no Server's last scan found this image in use"

// resolveUndeployed resolves the open findings of images that no server
// uses any more: image SBOMs with no links left, that are not fix
// candidates a check pulled. Hosts and imported SBOMs are never resolved
// this way. It returns how many it resolved.
//
// Links change only when a server's scan has read the server's inventory,
// so an unreachable server, or a scan that failed before reading it,
// leaves its links and their findings as they were. A scan that could not
// make some images' SBOMs keeps those images' links too (scanEnvironment).
// While another scan or remediation run is under way it may be about to
// link an image this one just saw go, so nothing is resolved; the last one
// to finish, or the watcher, does it.
//
// A resolved finding seen again by a later scan (the image deployed again)
// reopens with its first-seen date and due date unchanged, so the SLA
// clock keeps running from when it was first found (record).
func (m *Module) resolveUndeployed(ctx context.Context) (int, error) {
	var busy bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE kind IN ('vulnerability.scan','vulnerability.remediate') AND state='running' AND id::text<>$1)`,
		jobs.Current(ctx)).Scan(&busy); err != nil {
		return 0, err
	}
	if busy {
		return 0, nil
	}
	var n int
	err := m.DB.QueryRow(ctx, `WITH gone AS (
 UPDATE vuln_findings f SET resolved_at=$1 FROM vuln_artifacts a
 WHERE a.id=f.artifact_id AND a.kind='image' AND NOT a.candidate AND f.resolved_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id)
 RETURNING f.id),
 logged AS (INSERT INTO vuln_events(finding_id,at,kind,detail) SELECT id,$1,'resolved',$2 FROM gone RETURNING 1)
 SELECT count(*) FROM logged`, m.now(), undeployedDetail).Scan(&n)
	return n, err
}

// reconcileUndeployed applies resolveUndeployed outside scans: for findings
// left open before scans resolved them, and for servers that were deleted.
// It is idempotent; the watcher calls it each round.
func (m *Module) reconcileUndeployed(ctx context.Context) error {
	n, err := m.resolveUndeployed(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "Vulnerabilities: resolved findings of images no longer deployed", "count", n)
	}
	return nil
}
