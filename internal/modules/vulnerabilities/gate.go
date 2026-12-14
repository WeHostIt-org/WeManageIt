package vulnerabilities

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// GateDecision is a recorded gate check.
type GateDecision struct {
	ID          string    `json:"id"`
	At          time.Time `json:"at"`
	Kind        string    `json:"kind"`
	Environment string    `json:"environment"`
	Subject     string    `json:"subject"`
	JobID       string    `json:"jobId"`
	Outcome     string    `json:"outcome"`
	Reasons     []string  `json:"reasons"`
	Exceptions  []string  `json:"exceptions"`
}

// GateCompose checks a Compose deployment: it pulls missing images, lists
// the project's images and checks each one. compose runs a Compose action
// of the deployment (pull or images).
func (m *Module) GateCompose(ctx context.Context, env environments.Environment, project string, compose func(action string, out io.Writer) error, out io.Writer) error {
	g, err := m.governance(ctx)
	if err != nil || g.Gate.Deployments == "off" || m.Scanner == nil {
		return err
	}
	fmt.Fprintf(out, "Vulnerability gate: checking the images of %s before deploying.\n", project)
	var listErr error
	if err = compose("pull", out); err != nil {
		listErr = fmt.Errorf("could not pull the images first: %w", err)
	}
	var listed bytes.Buffer
	refs := []string{}
	if listErr == nil {
		if err = compose("images", &listed); err != nil {
			listErr = fmt.Errorf("could not list the images (upgrade the agent?): %w", err)
		}
		s := bufio.NewScanner(&listed)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line != "" && !strings.HasPrefix(line, "Running Compose") && !strings.Contains(line, " ") {
				refs = append(refs, line)
			}
		}
	}
	return m.gate(ctx, "deployment", g.Gate.Deployments, g, env, "stack "+project, refs, listErr, out)
}

// GateImage checks one image before a container is created from it.
func (m *Module) GateImage(ctx context.Context, env environments.Environment, container, image string, out io.Writer) error {
	g, err := m.governance(ctx)
	if err != nil || g.Gate.Deployments == "off" || m.Scanner == nil {
		return err
	}
	fmt.Fprintf(out, "Vulnerability gate: checking %s before creating %s.\n", image, container)
	return m.gate(ctx, "deployment", g.Gate.Deployments, g, env, "container "+container, []string{image}, nil, out)
}

// GateBuild checks the images a build produced. A build that pushed its
// images has already published them; the deployment gate still applies to
// them.
func (m *Module) GateBuild(ctx context.Context, env environments.Environment, build string, images []string, out io.Writer) error {
	g, err := m.governance(ctx)
	if err != nil || g.Gate.Builds == "off" || m.Scanner == nil {
		return err
	}
	fmt.Fprintf(out, "Vulnerability gate: checking the images build %s produced.\n", build)
	return m.gate(ctx, "build", g.Gate.Builds, g, env, "build "+build, images, nil, out)
}

func (m *Module) gate(ctx context.Context, kind, mode string, g Governance, env environments.Environment, subject string, refs []string, listErr error, out io.Writer) error {
	if bypassed(ctx) {
		fmt.Fprintln(out, "Vulnerability gate: skipped for a rollback to the images that ran before.")
		return nil
	}
	type finding struct {
		reason string
		block  bool
	}
	reasons, used := []string{}, []string{}
	blocked, warned := false, false
	apply := func(action, reason string) finding {
		return finding{reason, action == "block"}
	}
	settle := func(items []finding, exceptions []Exception) {
		if len(items) == 0 {
			return
		}
		if len(exceptions) > 0 {
			x := exceptions[0]
			used = append(used, x.ID)
			for _, i := range items {
				reasons = append(reasons, fmt.Sprintf("allowed by exception (%s, approved by %s until %s): %s", x.Justification, x.DecidedBy, x.ExpiresAt.Format("2006-01-02"), i.reason))
			}
			return
		}
		for _, i := range items {
			if i.block {
				blocked = true
				reasons = append(reasons, "block: "+i.reason)
			} else {
				warned = true
				reasons = append(reasons, "warn: "+i.reason)
			}
		}
	}
	policy := func(action, reason string) []finding {
		if action == "allow" {
			return nil
		}
		return []finding{apply(action, reason)}
	}
	envExceptions, err := m.gateExceptions(ctx, env.ID, "")
	if err != nil {
		return err
	}
	if listErr != nil {
		settle(policy(g.Gate.Failed, "the images were not checked: "+listErr.Error()), envExceptions)
	}
	var e *containers.Engine
	if len(refs) > 0 {
		credentials := (*environments.TLSCredentials)(nil)
		if _, c, err := m.Environments.Get(ctx, env.ID); err == nil {
			credentials = c
		}
		if e, err = containers.NewEngine(ctx, env, credentials, m.Environments.AgentTransport); err != nil {
			settle(policy(g.Gate.Failed, "the server could not be reached: "+err.Error()), envExceptions)
			refs = nil
		} else {
			defer e.Close()
			e.HTTP.Timeout = 0
		}
	}
	threshold := bucketRank(g.Gate.Priority)
	for _, ref := range refs {
		b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(ref)+"/json", nil)
		var image struct {
			ID string `json:"Id"`
		}
		if err != nil || json.Unmarshal(b, &image) != nil || image.ID == "" {
			settle(policy(g.Gate.Failed, ref+" is not on the server, so it was not scanned (images built by Compose are checked when they exist)"), envExceptions)
			continue
		}
		artifact, _, err := m.imageArtifact(ctx, e, image.ID, true, out)
		if err != nil {
			settle(policy(g.Gate.Failed, ref+": no SBOM: "+err.Error()), envExceptions)
			continue
		}
		exceptions, err := m.gateExceptions(ctx, env.ID, artifact)
		if err != nil {
			return err
		}
		scan, err := m.scanArtifact(ctx, artifact, out)
		items := []finding{}
		switch {
		case err != nil || scan.Status == "error":
			message := scan.Error
			if err != nil {
				message = err.Error()
			}
			items = append(items, policy(g.Gate.Failed, ref+" could not be scanned: "+message)...)
		case scan.Status == "unsupported":
			items = append(items, policy(g.Gate.Unsupported, ref+" contains nothing the scanner supports")...)
		case scan.Status == "stale":
			items = append(items, policy(g.Gate.Stale, ref+" was matched against stale advisory data")...)
		}
		if err == nil && scan.Status != "error" {
			findings, err := m.findingSignals(ctx, []string{artifact}, true)
			if err != nil {
				return err
			}
			// Deployed, the image runs on this server.
			over := 0
			for _, f := range findings {
				f.s.Running, f.s.InUse, f.s.Where = true, true, env.Name
				f.s.Criticality, f.s.CriticalityOf = g.Criticality[env.ID], env.Name
				_, bucket, _ := prioritize(f.s)
				if bucketRank(bucket) < threshold && !(g.Gate.KEV && f.s.KEV) {
					continue
				}
				over++
				if over > 10 {
					continue
				}
				why := bucket
				if f.s.KEV {
					why += ", known exploited"
				}
				items = append(items, apply("block", fmt.Sprintf("%s: %s in %s (%s)", ref, f.advisory, f.pkg, why)))
			}
			if over > 10 {
				items = append(items, apply("block", fmt.Sprintf("%s: and %d more findings at or above %s", ref, over-10, g.Gate.Priority)))
			}
		}
		settle(items, append(exceptions, envExceptions...))
	}
	outcome := "passed"
	switch {
	case blocked && mode == "block":
		outcome = "blocked"
	case blocked || warned:
		outcome = "warned"
	}
	rawReasons, _ := json.Marshal(reasons)
	rawUsed, _ := json.Marshal(used)
	var job, envID any
	if id := jobs.Current(ctx); id != "" {
		job = id
	}
	if env.ID != "" {
		envID = env.ID
	}
	actor := "system"
	if job != nil {
		_ = m.DB.QueryRow(ctx, `SELECT actor FROM jobs WHERE id=$1`, job).Scan(&actor)
	}
	ctx = context.WithoutCancel(ctx)
	if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_gate_decisions(id,kind,environment_id,environment,subject,job_id,outcome,reasons,exceptions) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		platform.ID(), kind, envID, env.Name, subject, job, outcome, rawReasons, rawUsed); err != nil {
		return err
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,$2,$3,$4)`, actor, "vulnerability.gate."+kind, env.Name+" "+subject, outcome); err != nil {
		return err
	}
	for _, r := range reasons {
		fmt.Fprintf(out, "  %s\n", r)
	}
	switch outcome {
	case "blocked":
		first := []string{}
		for _, r := range reasons {
			if strings.HasPrefix(r, "block: ") && len(first) < 3 {
				first = append(first, strings.TrimPrefix(r, "block: "))
			}
		}
		return errors.New("Blocked by the vulnerability gate: " + strings.Join(first, "; ") + ". Fix the images, or ask for a gate exception under Vulnerabilities")
	case "warned":
		fmt.Fprintln(out, "Vulnerability gate: warnings only; continuing.")
	default:
		fmt.Fprintln(out, "Vulnerability gate: passed.")
	}
	return nil
}

func (m *Module) gateDecisions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,at,kind,environment,subject,COALESCE(job_id::text,''),outcome,reasons,exceptions FROM vuln_gate_decisions
 WHERE $2 OR environment_id::text=ANY($3) ORDER BY at DESC LIMIT $1`, limit, sc.all, sc.envs)
	if err != nil {
		platform.Error(w, 500, "Could not load gate decisions")
		return
	}
	defer rows.Close()
	out := []GateDecision{}
	for rows.Next() {
		var d GateDecision
		var reasons, used []byte
		if err = rows.Scan(&d.ID, &d.At, &d.Kind, &d.Environment, &d.Subject, &d.JobID, &d.Outcome, &reasons, &used); err != nil {
			platform.Error(w, 500, "Could not load gate decisions")
			return
		}
		_ = json.Unmarshal(reasons, &d.Reasons)
		_ = json.Unmarshal(used, &d.Exceptions)
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}
