package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

func reader(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "viewer", "operator", "admin")
}

// Database reports the scanner and its advisory database.
func (m *Module) Database(ctx context.Context, s Settings) Database {
	d := Database{Scanner: "trivy", Adapter: vulnscan.TrivyAdapter}
	var refreshed *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT refreshed_at,refresh_error,origin FROM vuln_settings`).Scan(&refreshed, &d.RefreshError, &d.Origin)
	d.RefreshedAt = refreshed
	if m.Scanner == nil {
		d.Error = "No vulnerability scanner is configured"
		return d
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	version, db, err := m.Scanner.Version(ctx)
	if err != nil {
		d.Error = err.Error()
		return d
	}
	d.Installed, d.Version, d.DB = true, version, db
	if db == nil {
		d.Error = vulnscan.ErrNoDB.Error()
	}
	d.Stale = m.stale(db, s)
	return d
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load vulnerability settings")
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	out := Overview{Settings: s, FullScan: m.fullScanStatus(ctx, s), Database: m.Database(ctx, s), Open: map[string]int{}, Buckets: map[string]int{}}
	// One pass over unresolved findings in scope gives every count.
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	rows, err := m.DB.Query(ctx, `SELECT f.severity,f.bucket,f.uncertain<>'',f.disputed,f.kev,COALESCE(f.due_at<now(),false) AND f.workflow NOT IN ('mitigated','verified'),COALESCE(x.kind,'')
 FROM vuln_findings f LEFT JOIN vuln_exceptions x ON x.id=f.exception_id WHERE f.resolved_at IS NULL AND `+sc.artifactClause("f.artifact_id", arg), args...)
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	for rows.Next() {
		var severity, bucket, kind string
		var uncertain, disputed, kev, overdue bool
		if err = rows.Scan(&severity, &bucket, &uncertain, &disputed, &kev, &overdue, &kind); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load findings")
			return
		}
		switch {
		case disputed:
			out.Disputed++
		case kind == "accept":
			out.Accepted++
		case kind == "suppress":
			out.Suppressed++
		case kind == "mitigate":
			out.Mitigated++
		case kind == "":
			out.Open[severity]++
			out.Buckets[bucket]++
			if uncertain {
				out.Uncertain++
			}
			if kev {
				out.Exploited++
			}
			if overdue {
				out.Overdue++
			}
		}
	}
	rows.Close()
	if out.Artifacts, err = m.artifacts(ctx, "", sc); err != nil {
		platform.Error(w, 500, "Could not load SBOMs")
		return
	}
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM vuln_exceptions WHERE status='pending'`).Scan(&out.PendingExceptions); err != nil {
		platform.Error(w, 500, "Could not load exceptions")
		return
	}
	if out.Intel, err = m.intel(ctx); err != nil {
		platform.Error(w, 500, "Could not load threat intelligence")
		return
	}
	if out.Policy, err = m.governance(ctx); err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	if out.People, err = m.people(ctx); err != nil {
		platform.Error(w, 500, "Could not load people")
		return
	}
	if out.Coverage, err = m.coverage(ctx, s); err != nil {
		platform.Error(w, 500, "Could not load coverage")
		return
	}
	if !sc.all {
		kept := []Coverage{}
		for _, c := range out.Coverage {
			if sc.environment(c.EnvironmentID) {
				kept = append(kept, c)
			}
		}
		out.Coverage = kept
	}
	if platform.CurrentUser(r).Role != "admin" {
		// Who may see what, and the AI settings, are for administrators.
		out.Policy.Access, out.Policy.AI = map[string][]string{}, AISettings{}
	}
	platform.JSON(w, 200, out)
}

// resources returns where artifacts are used, by artifact ID.
func (m *Module) resources(ctx context.Context, ids []string) (map[string][]Resource, error) {
	rows, err := m.DB.Query(ctx, `SELECT l.artifact_id::text,l.environment_id::text,e.name,l.kind,l.resource,l.reference,l.seen_at FROM vuln_links l JOIN environments e ON e.id=l.environment_id
 WHERE l.artifact_id::text=ANY($1) ORDER BY e.name,l.kind,l.resource`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Resource{}
	for rows.Next() {
		var id string
		var res Resource
		if err = rows.Scan(&id, &res.EnvironmentID, &res.Environment, &res.Kind, &res.Name, &res.Reference, &res.SeenAt); err != nil {
			return nil, err
		}
		out[id] = append(out[id], res)
	}
	return out, rows.Err()
}

func scanDB(raw []byte) *vulnscan.DB {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var db vulnscan.DB
	if json.Unmarshal(raw, &db) != nil {
		return nil
	}
	return &db
}

// artifacts lists SBOMs with their last scan, open findings and resources;
// one when id is set.
func (m *Module) artifacts(ctx context.Context, id string, sc scope) ([]Artifact, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.kind,a.identity,a.platform,a.name,a.digests,a.format,a.generator,a.components,a.os,a.coverage,a.notes,a.ecosystems,a.created_at,
 s.id::text,COALESCE(s.job_id::text,''),s.scanner,s.scanner_version,s.adapter,s.db,s.status,s.error,s.findings,s.new,s.resolved,s.at,COALESCE(s.advisories,s.findings)
 FROM vuln_artifacts a LEFT JOIN LATERAL (SELECT * FROM vuln_scans WHERE artifact_id=a.id ORDER BY at DESC LIMIT 1) s ON true
 WHERE ($1='' OR a.id::text=$1) AND ($1<>'' OR NOT a.candidate) AND (NOT $2 OR EXISTS(SELECT 1 FROM vuln_links sl WHERE sl.artifact_id=a.id AND sl.environment_id::text=ANY($3)))
 ORDER BY a.kind,a.name`, id, !sc.all, sc.envs)
	if err != nil {
		return nil, err
	}
	out := []Artifact{}
	ids := []string{}
	for rows.Next() {
		var a Artifact
		var digests, notes, ecosystems, db []byte
		var scanID, jobID, scanner, version, adapter, status, scanErr *string
		var findings, created, resolved, advisories *int
		var at *time.Time
		if err = rows.Scan(&a.ID, &a.Kind, &a.Identity, &a.Platform, &a.Name, &digests, &a.Format, &a.Generator, &a.Components, &a.OS, &a.Coverage, &notes, &ecosystems, &a.CreatedAt,
			&scanID, &jobID, &scanner, &version, &adapter, &db, &status, &scanErr, &findings, &created, &resolved, &at, &advisories); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(digests, &a.Digests)
		_ = json.Unmarshal(notes, &a.Notes)
		_ = json.Unmarshal(ecosystems, &a.Ecosystems)
		if scanID != nil {
			a.LastScan = &Scan{ID: *scanID, JobID: *jobID, Scanner: *scanner, ScannerVersion: *version, Adapter: *adapter, DB: scanDB(db), Status: *status, Error: *scanErr, Findings: *findings, Advisories: *advisories, New: *created, Resolved: *resolved, At: *at}
		}
		a.Open, a.Resources = map[string]int{}, []Resource{}
		out = append(out, a)
		ids = append(ids, a.ID)
	}
	rows.Close()
	counts, err := m.DB.Query(ctx, `SELECT artifact_id::text,severity,count(*) FROM vuln_findings WHERE resolved_at IS NULL AND NOT disputed AND exception_id IS NULL AND artifact_id::text=ANY($1) GROUP BY 1,2`, ids)
	if err != nil {
		return nil, err
	}
	open := map[string]map[string]int{}
	for counts.Next() {
		var artifact, severity string
		var n int
		if err = counts.Scan(&artifact, &severity, &n); err != nil {
			counts.Close()
			return nil, err
		}
		if open[artifact] == nil {
			open[artifact] = map[string]int{}
		}
		open[artifact][severity] = n
	}
	counts.Close()
	links, err := m.resources(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if open[out[i].ID] != nil {
			out[i].Open = open[out[i].ID]
		}
		if links[out[i].ID] != nil {
			out[i].Resources = links[out[i].ID]
		}
	}
	return out, nil
}

func (m *Module) artifact(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	list, err := m.artifacts(r.Context(), r.PathValue("id"), sc)
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "SBOM not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,COALESCE(job_id::text,''),scanner,scanner_version,adapter,db,status,error,findings,new,resolved,at,COALESCE(advisories,findings) FROM vuln_scans WHERE artifact_id=$1 ORDER BY at DESC LIMIT 50`, list[0].ID)
	if err != nil {
		platform.Error(w, 500, "Could not load scans")
		return
	}
	defer rows.Close()
	out := ArtifactDetail{Artifact: list[0], Scans: []Scan{}}
	for rows.Next() {
		var s Scan
		var db []byte
		if err = rows.Scan(&s.ID, &s.JobID, &s.Scanner, &s.ScannerVersion, &s.Adapter, &db, &s.Status, &s.Error, &s.Findings, &s.New, &s.Resolved, &s.At, &s.Advisories); err != nil {
			platform.Error(w, 500, "Could not load scans")
			return
		}
		s.DB = scanDB(db)
		out.Scans = append(out.Scans, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) downloadSBOM(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	var name, format string
	var stored []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT name,format,sbom FROM vuln_artifacts WHERE id::text=$1`, r.PathValue("id")).Scan(&name, &format, &stored); err != nil || !m.artifactVisible(r.Context(), sc, r.PathValue("id")) {
		platform.Error(w, 404, "SBOM not found")
		return
	}
	sbom, err := decompress(stored)
	if err != nil {
		platform.Error(w, 500, "Could not read the SBOM")
		return
	}
	want := r.URL.Query().Get("format")
	if want == "" {
		want = format
	}
	switch {
	case want == format:
	case want == "spdx" && format == "cyclonedx":
		dir, err := m.workdir()
		if err != nil {
			platform.Error(w, 500, "Could not convert the SBOM")
			return
		}
		defer os.RemoveAll(dir)
		file := filepath.Join(dir, "sbom.json")
		if err = os.WriteFile(file, sbom, 0600); err == nil {
			sbom, err = m.Scanner.SPDX(r.Context(), file)
		}
		if err != nil {
			platform.Error(w, 400, "Could not convert the SBOM: "+err.Error())
			return
		}
	default:
		platform.Error(w, 400, "This SBOM is available as "+format)
		return
	}
	file := regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(name, "-") + "." + want + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	platform.Audit(m.DB, r, "vulnerability.sbom.download", r.PathValue("id"), "success")
	w.Write(sbom)
}

func (m *Module) removeArtifact(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM vuln_artifacts WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "SBOM not found")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.sbom.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

const findingColumns = `f.id::text,f.advisory,f.aliases,f.package,f.ecosystem,f.purl,f.installed,f.fixed,f.status,f.severity,f.score,f.title,f.url,f.source,f.source_url,f.published,
 f.scanners,f.uncertain,f.disputed,f.dispute_note,f.first_seen,f.last_seen,f.resolved_at,a.id::text,a.kind,a.name,a.platform,a.os,
 f.priority,f.bucket,f.rationale,f.kev,f.epss,f.workflow,COALESCE(o.id::text,''),COALESCE(o.username,''),f.due_at,f.workflow_note,f.ingress,
 COALESCE(xc.id::text,''),COALESCE(xc.kind,''),xc.expires_at,COALESCE(xc.justification,''),COALESCE(xc.decided_by,''),f.fix_state,f.recheck_at`

// findingFrom joins a finding's SBOM, owner and exception.
const findingFrom = ` FROM vuln_findings f JOIN vuln_artifacts a ON a.id=f.artifact_id LEFT JOIN users o ON o.id=f.owner_id LEFT JOIN vuln_exceptions xc ON xc.id=f.exception_id `

// openFilter is a finding nobody has dealt with: unresolved, not disputed
// and not covered by an exception.
const openFilter = `f.resolved_at IS NULL AND NOT f.disputed AND f.exception_id IS NULL`

func scanFinding(row pgx.Row, f *Finding, extra ...any) error {
	var rationale []byte
	var epss *float32
	var exception FindingException
	err := row.Scan(append([]any{&f.ID, &f.Advisory, &f.Aliases, &f.Package, &f.Ecosystem, &f.PURL, &f.Installed, &f.Fixed, &f.Status, &f.Severity, &f.Score, &f.Title, &f.URL, &f.Source, &f.SourceURL, &f.Published,
		&f.Scanners, &f.Uncertain, &f.Disputed, &f.DisputeNote, &f.FirstSeen, &f.LastSeen, &f.ResolvedAt, &f.Artifact.ID, &f.Artifact.Kind, &f.Artifact.Name, &f.Artifact.Platform, &f.Artifact.OS,
		&f.Priority, &f.Bucket, &rationale, &f.KEV, &epss, &f.Workflow, &f.Owner.ID, &f.Owner.Username, &f.DueAt, &f.WorkflowNote, &f.Ingress,
		&exception.ID, &exception.Kind, &exception.ExpiresAt, &exception.Justification, &exception.ApprovedBy, &f.FixState, &f.RecheckAt}, extra...)...)
	if err != nil {
		return err
	}
	f.Rationale = []Factor{}
	_ = json.Unmarshal(rationale, &f.Rationale)
	if epss != nil {
		v := float64(*epss)
		f.EPSS = &v
	}
	if exception.ID != "" {
		f.Exception = &exception
	}
	f.Overdue = f.DueAt != nil && f.DueAt.Before(time.Now()) && f.ResolvedAt == nil && !f.Disputed && f.Exception == nil &&
		f.Workflow != "mitigated" && f.Workflow != "verified"
	return nil
}

// severityOrder sorts findings from most to least severe.
const severityOrder = `CASE f.severity WHEN 'CRITICAL' THEN 0 WHEN 'HIGH' THEN 1 WHEN 'MEDIUM' THEN 2 WHEN 'LOW' THEN 3 ELSE 4 END`

func (m *Module) findings(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	q := r.URL.Query()
	where := []string{"true"}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	switch q.Get("state") {
	case "", "open":
		where = append(where, openFilter)
	case "uncertain":
		where = append(where, openFilter+" AND f.uncertain<>''")
	case "overdue":
		where = append(where, openFilter+" AND f.due_at<now() AND f.workflow NOT IN ('mitigated','verified')")
	case "accepted":
		where = append(where, "f.resolved_at IS NULL AND xc.kind='accept'")
	case "suppressed":
		where = append(where, "f.resolved_at IS NULL AND xc.kind='suppress'")
	case "disputed":
		where = append(where, "f.disputed")
	case "resolved":
		where = append(where, "f.resolved_at IS NOT NULL")
	case "all":
	default:
		platform.Error(w, 400, "state is open, uncertain, overdue, accepted, suppressed, disputed, resolved or all")
		return
	}
	if s := q.Get("priority"); s != "" {
		list := strings.Split(strings.ToUpper(s), ",")
		for _, v := range list {
			if !slices.Contains(Buckets, v) {
				platform.Error(w, 400, "priority is a list of P1, P2, P3 and P4")
				return
			}
		}
		where = append(where, "f.bucket=ANY("+arg(list)+")")
	}
	if s := q.Get("workflow"); s != "" {
		list := strings.Split(s, ",")
		for _, v := range list {
			if !slices.Contains(workflowStates, v) && v != "accepted" {
				platform.Error(w, 400, "workflow is a list of new, investigating, fix_pending, mitigated, accepted and verified")
				return
			}
		}
		where = append(where, "f.workflow=ANY("+arg(list)+")")
	}
	switch v := q.Get("owner"); v {
	case "":
	case "none":
		where = append(where, "f.owner_id IS NULL")
	case "me":
		where = append(where, "f.owner_id::text="+arg(platform.CurrentUser(r).ID))
	default:
		where = append(where, "f.owner_id::text="+arg(v))
	}
	if q.Get("kev") == "true" {
		where = append(where, "f.kev")
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	where = append(where, sc.artifactClause("a.id", arg))
	if s := q.Get("severity"); s != "" {
		list := strings.Split(strings.ToUpper(s), ",")
		for _, v := range list {
			if !slices.Contains(vulnscan.Severities, v) {
				platform.Error(w, 400, "severity is a list of critical, high, medium, low and unknown")
				return
			}
		}
		where = append(where, "f.severity=ANY("+arg(list)+")")
	}
	if v := q.Get("artifact"); v != "" {
		where = append(where, "a.id::text="+arg(v))
	}
	// image narrows to findings in the named images, as a stack or
	// container page links to them; repeat it for several.
	if images := q["image"]; len(images) > 0 {
		list := arg(images)
		where = append(where, "(a.kind='image' AND (a.name=ANY("+list+") OR a.identity=ANY("+list+")))")
	}
	if v := q.Get("environment"); v != "" {
		where = append(where, "EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id AND l.environment_id::text="+arg(v)+")")
	}
	if q.Get("fixable") == "true" {
		where = append(where, "f.fixed<>''")
	}
	if v := q.Get("fix"); v != "" {
		if !slices.Contains(FixStates, v) {
			platform.Error(w, 400, "fix is available, likely, update-insufficient, no-fix, no-candidate or unchecked")
			return
		}
		where = append(where, "f.fix_state="+arg(v))
	}
	switch v := q.Get("ingress"); v {
	case "":
	case "public":
		where = append(where, "f.ingress IN ('unauthenticated','authenticated')")
	case "unauthenticated", "authenticated", "private":
		where = append(where, "f.ingress="+arg(v))
	default:
		platform.Error(w, 400, "ingress is public, unauthenticated, authenticated or private")
		return
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		p := arg("%" + strings.ToLower(v) + "%")
		where = append(where, "(lower(f.advisory) LIKE "+p+" OR lower(f.package) LIKE "+p+" OR lower(a.name) LIKE "+p+" OR lower(a.identity) LIKE "+p+" OR lower(a.digests::text) LIKE "+p+" OR EXISTS(SELECT 1 FROM unnest(f.aliases) x WHERE lower(x) LIKE "+p+"))")
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	offset = max(offset, 0)
	ctx := r.Context()
	filter := strings.Join(where, " AND ")
	out := FindingPage{Items: []Finding{}}
	if err := m.DB.QueryRow(ctx, `SELECT count(*)`+findingFrom+`WHERE `+filter, args...).Scan(&out.Total); err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+findingColumns+findingFrom+`WHERE `+filter+
		` ORDER BY f.priority DESC,`+severityOrder+`,f.score DESC,f.advisory,a.name LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa(offset), args...)
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	ids := []string{}
	for rows.Next() {
		var f Finding
		if err = scanFinding(rows, &f); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load findings")
			return
		}
		out.Items = append(out.Items, f)
		ids = append(ids, f.Artifact.ID)
	}
	rows.Close()
	links, err := m.resources(ctx, ids)
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	for i := range out.Items {
		out.Items[i].Resources = links[out.Items[i].Artifact.ID]
		if out.Items[i].Resources == nil {
			out.Items[i].Resources = []Resource{}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) finding(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	var out FindingDetail
	var evidence []byte
	err := scanFinding(m.DB.QueryRow(ctx, `SELECT `+findingColumns+`,f.evidence`+findingFrom+`WHERE f.id::text=$1`, r.PathValue("id")), &out.Finding, &evidence)
	if err != nil {
		platform.Error(w, 404, "Finding not found")
		return
	}
	_ = json.Unmarshal(evidence, &out.Evidence)
	if sc, ok := m.requestScope(w, r); !ok {
		return
	} else if !m.artifactVisible(ctx, sc, out.Artifact.ID) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	links, err := m.resources(ctx, []string{out.Artifact.ID})
	if err != nil {
		platform.Error(w, 500, "Could not load the finding")
		return
	}
	out.Resources = links[out.Artifact.ID]
	if out.Resources == nil {
		out.Resources = []Resource{}
	}
	rows, err := m.DB.Query(ctx, `SELECT at,kind,detail,actor FROM vuln_events WHERE finding_id=$1 ORDER BY id`, out.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the finding")
		return
	}
	defer rows.Close()
	out.Events = []Event{}
	for rows.Next() {
		var e Event
		if err = rows.Scan(&e.At, &e.Kind, &e.Detail, &e.Actor); err != nil {
			platform.Error(w, 500, "Could not load the finding")
			return
		}
		out.Events = append(out.Events, e)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) dispute(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Dispute
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 1000 || (in.Disputed && in.Note == "") {
		platform.Error(w, 400, "Explain the dispute in up to 1000 characters, such as why the package is not affected")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Finding storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE vuln_findings SET disputed=$2,dispute_note=$3 WHERE id::text=$1`, r.PathValue("id"), in.Disputed, in.Note)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Finding not found")
		return
	}
	kind, detail := "disputed", in.Note
	if !in.Disputed {
		kind, detail = "undisputed", "Dispute withdrawn"
		if in.Note != "" {
			detail += ": " + in.Note
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,$2,$3,$4)`, r.PathValue("id"), kind, detail, platform.CurrentUser(r).Username); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the dispute")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.finding."+kind, r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.DBRepository = strings.TrimSpace(in.DBRepository)
	if in.Scope != "containers" && in.Scope != "images" {
		platform.Error(w, 400, "Scan images used by containers, or every image")
		return
	}
	if in.MaxAgeHours < 1 || in.MaxAgeHours > 8760 {
		platform.Error(w, 400, "Allow an advisory database age of 1–8760 hours")
		return
	}
	if len(in.DBRepository) > 512 || strings.ContainsAny(in.DBRepository, " \t\r\n") {
		platform.Error(w, 400, "Enter a database repository such as registry.example.org/mirror/trivy-db:2, or leave it empty")
		return
	}
	// Clients from before the scheduled full scan send none: keep it.
	if in.FullScan == "" {
		if cur, err := m.settings(r.Context()); err == nil {
			in.FullScan, in.FullScanTime, in.FullScanDay = cur.FullScan, cur.FullScanTime, cur.FullScanDay
		}
	}
	if in.FullScan != "off" && in.FullScan != "daily" && in.FullScan != "weekly" {
		platform.Error(w, 400, "Run the full scan off, daily or weekly")
		return
	}
	if _, _, ok := parseClock(in.FullScanTime); !ok {
		platform.Error(w, 400, "Give the full scan's time of day as HH:MM, such as 03:00")
		return
	}
	if in.FullScanDay < 0 || in.FullScanDay > 6 {
		platform.Error(w, 400, "Give the weekly full scan's day as 0 (Sunday) to 6 (Saturday)")
		return
	}
	var version int
	err := m.DB.QueryRow(r.Context(), `UPDATE vuln_settings SET auto_scan=$1,scope=$2,max_age_hours=$3,auto_refresh=$4,db_repository=$5,full_scan=$7,full_scan_time=$8,full_scan_day=$9,version=version+1 WHERE version=$6 RETURNING version`,
		in.AutoScan, in.Scope, in.MaxAgeHours, in.AutoRefresh, in.DBRepository, in.Version, in.FullScan, in.FullScanTime, in.FullScanDay).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.settings", "vulnerabilities", "success")
	if m.Scanner != nil {
		m.Scanner.SetRepository(in.DBRepository)
	}
	in.Version = version
	m.Wake()
	platform.JSON(w, 200, in)
}

// PrepareScan builds a vulnerability.scan execution for a server.
func (m *Module) PrepareScan(ctx context.Context, environment string, host bool, trigger string) (jobs.Prepared, error) {
	var name, kind string
	if m.DB.QueryRow(ctx, `SELECT name,kind FROM environments WHERE id::text=$1`, environment).Scan(&name, &kind) != nil {
		return jobs.Prepared{}, errors.New("Environment not found")
	}
	if kind == "kubernetes" {
		return jobs.Prepared{}, errors.New(name + " is a Kubernetes cluster; scans cover Docker servers")
	}
	return jobs.Prepare("vulnerability.scan", "vulnerability-scan:"+environment, "Scan "+name+" for vulnerabilities", ScanRequest{EnvironmentID: environment, Host: host, Trigger: trigger})
}

// PrepareProcedure prepares a scan for a Procedure step.
func (m *Module) PrepareProcedure(ctx context.Context, environment string) (jobs.Prepared, error) {
	return m.PrepareScan(ctx, environment, false, "procedure")
}

func (m *Module) scan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ScanRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.PrepareScan(r.Context(), in.EnvironmentID, in.Host, "manual")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "vulnerability.refresh", "vulnerability-database", "Refresh the advisory database", struct{}{})
	jobs.Accepted(w, j, err)
}

// importDB installs an uploaded database archive, then matches every SBOM
// again.
func (m *Module) importDB(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.Scanner == nil {
		platform.Error(w, 503, "No vulnerability scanner is configured")
		return
	}
	// A database archive takes longer to upload than other requests.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, 4<<30)
	if err := m.Scanner.ImportDB(r.Body); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	_, db, err := m.Scanner.Version(r.Context())
	if err != nil || db == nil {
		platform.Error(w, 400, "Trivy could not read the uploaded database")
		return
	}
	origin := fmt.Sprintf("Uploaded by %s (%s)", platform.CurrentUser(r).Username, describeDB(db))
	if _, err = m.DB.Exec(r.Context(), `UPDATE vuln_settings SET refreshed_at=now(),refresh_error='',origin=$1`, origin); err != nil {
		platform.Error(w, 500, "Could not record the database")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.database.import", "vulnerabilities", "success")
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "vulnerability.rescan", "vulnerability-database", "Match SBOMs against the uploaded advisory database", struct{ Artifacts []string }{})
	jobs.Accepted(w, j, err)
}

func (m *Module) importSBOM(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 48<<20)
	var in SBOMImport
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		platform.Error(w, 400, "Name the SBOM, up to 120 characters")
		return
	}
	content := []byte(in.Content)
	if len(content) > 32<<20 {
		platform.Error(w, 400, "SBOMs are limited to 32 MiB")
		return
	}
	if _, _, err := sbomInfo(content); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id, err := m.saveArtifact(r.Context(), "sbom", contentID(content), "", in.Name, nil, content, "imported")
	if err != nil {
		platform.Error(w, 500, "Could not save the SBOM")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.sbom.import", id, "success")
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "vulnerability.rescan", "vulnerability-sbom:"+id, "Scan the imported SBOM "+in.Name, struct{ Artifacts []string }{[]string{id}})
	jobs.Accepted(w, j, err)
}

// coverage lists every Docker server with what its last scan covered.
func (m *Module) coverage(ctx context.Context, s Settings) ([]Coverage, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,e.endpoint LIKE 'agent://%',c.scanned_at,COALESCE(c.scope,''),COALESCE(c.images,0),COALESCE(c.sboms,0),COALESCE(c.failed,0),
 COALESCE(c.host,''),COALESCE(c.host_error,''),
 (SELECT count(DISTINCT a.id) FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id WHERE l.environment_id=e.id AND a.coverage='unsupported'),
 (SELECT count(DISTINCT a.id) FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id WHERE l.environment_id=e.id
   AND (SELECT status FROM vuln_scans v WHERE v.artifact_id=a.id ORDER BY v.at DESC LIMIT 1)='stale')
 FROM environments e LEFT JOIN vuln_coverage c ON c.environment_id=e.id WHERE e.kind='docker' ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Coverage{}
	for rows.Next() {
		var c Coverage
		if err = rows.Scan(&c.EnvironmentID, &c.Environment, &c.Agent, &c.ScannedAt, &c.Scope, &c.Images, &c.SBOMs, &c.Failed, &c.Host, &c.HostError, &c.Unsupported, &c.Stale); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
