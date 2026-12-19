package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/platform"
)

// verifyRef finds a verify step's work again: the execution, and for a
// Proxmox backup verification its record.
type verifyRef struct {
	Job     string `json:"job"`
	Proxmox string `json:"proxmox,omitempty"`
	// Snapshot is the backup a database probe's restore test restored.
	Snapshot string `json:"snapshot,omitempty"`
}

// verifyExecutor runs verify steps (WMI-1487), in runs and drills alike.
// A Proxmox backup verification restores the guest's newest backup to a
// temporary guest in the cluster's drill storage and drill guest ID range,
// checks it and removes it, never starting it. A database probe runs a
// restore test of the snapshot chosen when the run started, of the
// database's path only, on the step's Server (a drill's target in a
// drill), and probes the database there; the test removes what it
// restored. Neither changes what the plan recovers, so neither is
// destructive.
type verifyExecutor struct{ s recoveryRunSources }

func (e verifyExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	st := w.Step
	if st.Probe == recovery.ProbeProxmox {
		if e.s.proxmox == nil || !e.s.has("proxmox") {
			return recovery.Outcome{}, recovery.NotStarted(errors.New("This edition cannot verify Proxmox backups"))
		}
		record, job, err := e.s.proxmox.VerifyGuestBackup(platform.WithChangeOrigin(ctx, platform.OriginManual), w.User, st.Cluster, st.VMID)
		if err != nil {
			return recovery.Outcome{}, recovery.NotStarted(err)
		}
		ref, _ := json.Marshal(verifyRef{Job: job, Proxmox: record})
		return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(job), Message: fmt.Sprintf("Restoring the newest backup of guest %d to a temporary guest", st.VMID),
			Evidence: []recovery.Evidence{{Kind: "verify", Text: fmt.Sprintf("Guest %d's newest backup restores to a temporary guest in the cluster's drill storage, which the verification removes", st.VMID), Link: jobLink(job)}}}, nil
	}
	if e.s.policies == nil || !e.s.has("backuppolicies") {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("This edition cannot run database probes"))
	}
	if w.Server == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("A database probe needs the Server its restore test runs on"))
	}
	if w.Snapshot == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("No backup was chosen for this probe when the run started"))
	}
	var snapshot string
	if err := e.s.db.QueryRow(ctx, `SELECT snapshot FROM backup_snapshots WHERE id::text=$1 AND policy_id::text=$2 AND repository_id IS NOT NULL`,
		w.Snapshot, st.Backup).Scan(&snapshot); err != nil {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("The backup chosen when the run started is no longer in the catalog"))
	}
	trigger := "recovery-verify"
	if w.Drill {
		trigger = "recovery-drill"
	}
	// Only the probe runs on the restored data: the policy's variables and
	// check hooks expect the whole backup, not one database.
	p, err := e.s.policies.PrepareRestoreTest(ctx, backuppolicies.RestoreTestRun{SnapshotID: w.Snapshot, EnvironmentID: w.Server, Paths: []string{st.Path}, Trigger: trigger, Plain: true,
		Probes: []agentprotocol.BackupProbe{{Engine: st.Probe, Path: st.Path}}})
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	j, err := e.s.queue.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginManual), w.User, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return recovery.Outcome{}, err
	}
	short := snapshot[:min(8, len(snapshot))]
	ref, _ := json.Marshal(verifyRef{Job: j.ID, Snapshot: w.Snapshot})
	where := "the target Server"
	if w.Drill {
		where = "the drill target"
	}
	return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(j.ID), Message: fmt.Sprintf("Restore test of %s from snapshot %s on %s, with the %s probe", st.Path, short, where, st.Probe),
		Evidence: []recovery.Evidence{{Kind: "restore", Text: "Snapshot " + short + " restores " + st.Path + " into a temporary directory on " + where + ", which the test removes", Link: jobLink(j.ID)}}}, nil
}

// probeOf reads a restore test's database probe answers.
func (s recoveryRunSources) probeOf(ctx context.Context, job string) []agentprotocol.BackupCheckRun {
	var raw []byte
	out := []agentprotocol.BackupCheckRun{}
	if s.db.QueryRow(ctx, `SELECT checks FROM backup_restore_tests WHERE job_id::text=$1 ORDER BY started_at DESC LIMIT 1`, job).Scan(&raw) == nil {
		var all []agentprotocol.BackupCheckRun
		_ = json.Unmarshal(raw, &all)
		for _, c := range all {
			if strings.HasPrefix(c.Name, "Database probe ") {
				out = append(out, c)
			}
		}
	}
	return out
}

func (e verifyExecutor) Poll(ctx context.Context, w recovery.Work, raw string) (recovery.Outcome, error) {
	var ref verifyRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil || ref.Job == "" {
		return recovery.Outcome{State: "failed", Message: "The verification's record is not readable"}, nil
	}
	out := e.s.follow(ctx, "job:"+ref.Job)
	out.Link = jobLink(ref.Job)
	if out.State == "running" {
		return out, nil
	}
	if ref.Proxmox != "" {
		status, volid, evidence, leftover, ok := e.s.proxmox.VerifyOutcome(ctx, ref.Proxmox)
		switch {
		case !ok:
			return recovery.Outcome{State: "failed", Message: "The verification's record was removed", Link: out.Link}, nil
		case status == "succeeded" && out.State == "succeeded":
			out.State, out.Message = "succeeded", "Verified: "+volid+" restores to a guest with its configuration and disks"
		case out.State == recovery.StUnknown:
			out.Message = "The verification was interrupted; whether its temporary guest was removed is unknown. Check the cluster's drill guest ID range"
		default:
			out.State, out.Message = "failed", "Not verified: "+lastLine(evidence)
		}
		text := clipEvidence(evidence)
		if leftover {
			text += " The temporary guest may remain: remove it in Proxmox."
		}
		out.Evidence = []recovery.Evidence{{Kind: "verify", Text: text, Link: out.Link}}
		return out, nil
	}
	status, files, verified, _, problem, ok := e.s.restoreTestOf(ctx, ref.Job)
	probes := e.s.probeOf(ctx, ref.Job)
	switch {
	case !ok:
		if out.State == "succeeded" {
			return recovery.Outcome{State: "failed", Message: "The execution finished without a restore test record, so nothing shows the database came back", Link: out.Link}, nil
		}
		return out, nil
	case status == "interrupted" || status != "passed" && out.State == recovery.StUnknown:
		out.State, out.Message = recovery.StUnknown, "The restore test was interrupted: the Server's agent stopped answering"
	case status != "passed" || len(probes) == 0:
		msg := "The database probe did not pass"
		if problem != "" {
			msg += ": " + problem
		}
		out.State, out.Message = "failed", msg
	default:
		out.State, out.Message = "succeeded", fmt.Sprintf("The database came back and its probe passed (%d files restored, %d verified)", files, verified)
	}
	out.Evidence = []recovery.Evidence{}
	for _, p := range probes {
		text := p.Name + ": " + p.Status
		if p.Output != "" {
			text += ". " + p.Output
		}
		if p.Error != "" {
			text += " " + p.Error
		}
		out.Evidence = append(out.Evidence, recovery.Evidence{Kind: "probe", Text: clipEvidence(text), Link: out.Link})
	}
	return out, nil
}

func (e verifyExecutor) Cancel(ctx context.Context, w recovery.Work, raw string) recovery.Stop {
	var ref verifyRef
	if json.Unmarshal([]byte(raw), &ref) != nil || ref.Job == "" {
		return recovery.Stop{Message: "the verification's record is not readable"}
	}
	return e.s.cancelJob(ctx, w.User, "job:"+ref.Job)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" {
		return "the verification gave no reason"
	}
	return clipEvidence(s)
}

func clipEvidence(s string) string {
	if len(s) > 1500 {
		return s[len(s)-1500:]
	}
	return s
}
