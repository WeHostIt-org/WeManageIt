package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// Failback (RO5, docs/RECOVERY.md#failback): a draft plan that goes back
// to the original site once it works again. Its stages and steps run in
// the reverse order of the plan's, each step waiting for those that waited
// for it. A cutover switches back to the values the last live run saved;
// a maintenance page shown is taken away and the other way round. What
// cannot be undone by itself (a restore, an Action, a Procedure, a Flow,
// a Runbook) becomes a manual step that says plainly what a person does,
// with the guidance for bringing data written at the recovery site back.

// resyncGuidance is the text of the step that stands for a restore.
const resyncGuidance = "Data written at the recovery site since the cutover is not at the original site yet. WeManageIt does not copy it back by itself: which data is newer, and what may be overwritten, is a decision for people.\n\n" +
	"1. Stop writes at the recovery site (the maintenance step before this one shows a maintenance page, if the plan has one).\n" +
	"2. Take a backup at the recovery site, or start replication to the original site and wait until it has caught up.\n" +
	"3. Restore that backup at the original site, or let replication finish.\n" +
	"4. Check the data at the original site: row counts, the newest records, and that the service starts.\n" +
	"5. Only then mark this step done; the steps after it switch traffic back."

// clipTitle keeps a generated title within the plan's limit.
func clipTitle(prefix, title string) string {
	t := prefix + title
	if len(t) > 200 {
		t = t[:200]
	}
	return t
}

// Failback builds the failback of a definition. saved are the cutovers the
// last live run saved, by step; notes say what a person must look at.
func Failback(d Definition, saved map[string]CutoverState) (Definition, []string) {
	out := Definition{Variables: slices.Clone(d.Variables), Environments: slices.Clone(d.Environments), ParallelRuns: d.ParallelRuns, Stages: []Stage{}}
	if out.Variables == nil {
		out.Variables = []Variable{}
	}
	if out.Environments == nil {
		out.Environments = []Environment{}
	}
	notes := []string{}
	// Who waited for whom, turned round: a step now waits for the steps
	// that waited for it.
	waitedBy := map[string][]string{}
	for _, p := range d.steps() {
		if d.Stages[p.Stage].Rollback {
			continue
		}
		for _, dep := range p.Step.DependsOn {
			waitedBy[dep] = append(waitedBy[dep], p.Step.ID)
		}
	}
	dropped := 0
	for i := len(d.Stages) - 1; i >= 0; i-- {
		st := d.Stages[i]
		if st.Rollback {
			dropped++
			continue
		}
		ns := Stage{ID: st.ID, Name: clipTitle("Back: ", st.Name), Owner: st.Owner, Steps: []Step{}}
		for j := len(st.Steps) - 1; j >= 0; j-- {
			s, note := failbackStep(st.Steps[j], saved[st.Steps[j].ID])
			if note != "" {
				notes = append(notes, note)
			}
			s.DependsOn = slices.Clone(waitedBy[st.Steps[j].ID])
			slices.Sort(s.DependsOn)
			ns.Steps = append(ns.Steps, s)
		}
		out.Stages = append(out.Stages, ns)
	}
	if dropped > 0 {
		notes = append(notes, "The rollback stages were left out: a failback has rollback stages of its own only if you add them")
	}
	if len(out.Stages) == 0 {
		out.Stages = []Stage{{ID: "stage-1", Name: "Stage 1", Steps: []Step{}}}
	}
	return out, notes
}

// failbackStep turns one step round.
func failbackStep(s Step, saved CutoverState) (Step, string) {
	n := Step{ID: s.ID, Title: s.Title, Service: s.Service, Target: s.Target, Owner: s.Owner, TimeoutMinutes: s.TimeoutMinutes, Optional: s.Optional}
	// Only a condition on a variable still means the same; one about the
	// steps waited for does not, now that they are others.
	if c, _ := parseWhen(s.When); c.Kind == "test" {
		n.When = s.When
	}
	manual := func(prefix, text string) {
		n.Type, n.Title, n.Instructions = StepManual, clipTitle(prefix, s.Title), text
		if len(n.Instructions) > 10000 {
			n.Instructions = n.Instructions[:10000]
		}
	}
	switch s.Type {
	case StepCutover:
		applied := []SavedRecord{}
		for _, r := range saved.Records {
			if r.Applied && saved.Provider == s.Provider {
				applied = append(applied, r)
			}
		}
		// A value that looks like a secret (a TXT record's token) is not
		// copied into a plan: the step lists the records to set back by hand.
		if slices.ContainsFunc(applied, func(r SavedRecord) bool { return secretLike(r.From) }) {
			lines := []string{"These records held values before the cutover that look like secrets, so they are not copied into the plan. Set each one back by hand at the provider, from your own records:"}
			for _, r := range applied {
				lines = append(lines, fmt.Sprintf("- %s %s", r.Type, r.Name))
			}
			manual("Switch back: ", strings.Join(lines, "\n"))
			return n, "Step " + s.Title + ": a saved value looks like a secret, so it became a manual step"
		}
		if len(applied) > 0 {
			n.Type, n.Title, n.Provider = StepCutover, clipTitle("Switch back: ", s.Title), s.Provider
			for _, r := range applied {
				rc := RecordChange{Zone: r.Zone, ZoneName: r.ZoneName, ID: r.ID, Type: r.Type, Name: r.Name, To: r.From}
				if r.TTL != 0 && r.FromTTL >= minTTL && r.FromTTL <= maxTTL {
					rc.TTL = r.FromTTL
				}
				n.Records = append(n.Records, rc)
			}
			return n, ""
		}
		lines := []string{"No live run of the plan saved the values these records held before the cutover, so set each one back by hand at the provider, to the value it held before:"}
		for _, r := range s.Records {
			lines = append(lines, fmt.Sprintf("- %s %s (now meant to hold %s)", r.Type, r.Name, r.To))
		}
		manual("Switch back: ", strings.Join(lines, "\n"))
		return n, "Step " + s.Title + ": no saved values, so it became a manual step listing the records to set back"
	case StepMaintenance:
		n.Type, n.Provider, n.Records = StepMaintenance, s.Provider, slices.Clone(s.Records)
		n.Maintenance = "on"
		if s.Maintenance == "on" {
			n.Maintenance = "off"
		}
		n.Title = clipTitle("Back: ", s.Title)
		return n, ""
	case StepRestore:
		manual("Re-sync: ", resyncGuidance)
		return n, "Step " + s.Title + ": a restore cannot run backwards, so it became a manual step with the guidance to bring the data back"
	case StepAction, StepProcedure, StepFlow, StepRunbook:
		text := fmt.Sprintf("The plan ran a %s here. WeManageIt cannot know how to undo it, so do it by hand, or replace this step with one that does.", s.Type)
		if strings.TrimSpace(s.Instructions) != "" {
			text += "\n\nThe original step said:\n" + s.Instructions
		}
		manual("Undo: ", text)
		return n, "Step " + s.Title + ": became a manual step to undo by hand"
	case StepWait:
		n.Type, n.Minutes, n.TimeoutMinutes = StepWait, s.Minutes, 0
	case StepVerify:
		// Verifying a backup changes nothing, so failback verifies again.
		n.Type, n.Instructions, n.Retries = StepVerify, s.Instructions, s.Retries
		n.Probe, n.Path, n.Cluster, n.VMID, n.Backup, n.Target = s.Probe, s.Path, s.Cluster, s.VMID, s.Backup, s.Target
	case StepManual, StepApproval, StepNotify, StepCheck:
		n.Type, n.Instructions = s.Type, s.Instructions
		if s.Type == StepCheck {
			n.Retries, n.Monitor = s.Retries, s.Monitor
		}
	default:
		manual("Undo: ", "Undo this step by hand.")
	}
	return n, ""
}

// failbackPlan creates the failback of a plan as a new draft: from its
// published version, or its draft when none is published, with the values
// its last live run saved.
func (m *Module) failbackPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Creating plans needs the Recovery manage right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not create the failback plan")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	ctx := r.Context()
	d := p.Draft
	from := "the draft"
	if p.PublishedVersion > 0 {
		pd, _, err := m.published(ctx, pc.t, p)
		if err != nil {
			platform.Error(w, 409, "The published version cannot be read, so no failback was made")
			return
		}
		d, from = pd, fmt.Sprintf("version %d", p.PublishedVersion)
	}
	saved, err := m.lastSaved(ctx, pc.t, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not create the failback plan")
		return
	}
	fd, notes := Failback(d, saved)
	desc := fmt.Sprintf("Failback of %s (%s), made by WeManageIt. Check every step before publishing it.", p.Name, from)
	for _, n := range notes {
		if len(desc)+len(n)+2 > 2000 {
			break
		}
		desc += " " + n + "."
	}
	name := "Failback: " + p.Name
	if len(name) > 120 {
		name = name[:120]
	}
	m.insertPlan(w, r, pc, name, desc, fd, "recovery.plan.failback", map[string]any{"from": p.ID, "notes": len(notes)})
}

// lastSaved reads, for each cutover step, what the newest live run that
// switched its records saved: one whose records are applied and not
// reverted, since those are where traffic goes now. A later run that
// changed nothing, or was reverted, does not hide it.
func (m *Module) lastSaved(ctx context.Context, t int64, planID string) (map[string]CutoverState, error) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (s.step_id) s.step_id,s.cutover FROM recovery_run_steps s
 JOIN recovery_runs r ON r.tenant_id=s.tenant_id AND r.id=s.run_id
 WHERE s.tenant_id=$1 AND r.plan_id::text=$2 AND r.kind='live' AND r.started_at IS NOT NULL AND s.type='cutover'
 AND s.cutover ? 'appliedAt' AND NOT s.cutover ? 'revertedAt' AND jsonb_path_exists(s.cutover,'$.records[*] ? (@.applied == true)')
 ORDER BY s.step_id,r.created_at DESC`, t, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CutoverState{}
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var st CutoverState
		if json.Unmarshal(raw, &st) == nil && st.RevertedAt == nil {
			out[id] = st
		}
	}
	return out, rows.Err()
}
