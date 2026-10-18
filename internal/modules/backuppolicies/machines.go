package backuppolicies

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// validateMachineSource checks a machine source: filesystem mode needs
// nothing more; block mode names the devices to image.
func validateMachineSource(s *Source, kept *Source) error {
	if s.Mode == "" {
		s.Mode = "filesystem"
	}
	if !slices.Contains(agentprotocol.MachineModes, s.Mode) {
		return fmt.Errorf("Source %s: image the machine's file systems (filesystem) or its disks (block)", s.Name)
	}
	kept.Mode = s.Mode
	if s.Mode == "filesystem" {
		if len(s.Devices) > 0 || (s.Snapshot != "" && s.Snapshot != "none") {
			return fmt.Errorf("Source %s: devices and snapshots are for block mode", s.Name)
		}
		return nil
	}
	if len(s.Devices) == 0 || len(s.Devices) > 16 {
		return fmt.Errorf("Source %s: name 1–16 block devices to image, such as /dev/vda", s.Name)
	}
	for _, d := range s.Devices {
		if !strings.HasPrefix(d, "/dev/") || path.Clean(d) != d || !clean(d) || slices.Contains(kept.Devices, d) {
			return fmt.Errorf("Source %s: name distinct block devices, such as /dev/vda", s.Name)
		}
		kept.Devices = append(kept.Devices, d)
	}
	if s.Snapshot == "" {
		s.Snapshot = "none"
	}
	if !slices.Contains(agentprotocol.MachineSnapshots, s.Snapshot) {
		return fmt.Errorf("Source %s: read the devices directly (none) or through an LVM snapshot (lvm)", s.Name)
	}
	kept.Snapshot = s.Snapshot
	return nil
}

// recoveryDisks lists the disks a server sees, for mapping a bare-metal
// restore: a server booted into a recovery environment, or one with
// machine images on.
func (m *Module) recoveryDisks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	env := r.URL.Query().Get("environmentId")
	if _, err := m.agentServer(r.Context(), env); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Agent == nil {
		platform.Error(w, 503, "Server agents are unavailable")
		return
	}
	var out bytes.Buffer
	if err := m.Agent(r.Context(), env, "machine-disks", agentprotocol.Backup{Name: "disks"}, &out); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var disks []agentprotocol.RecoveryDisk
	if json.Unmarshal(out.Bytes(), &disks) != nil {
		platform.Error(w, 502, "The server's agent cannot list disks; upgrade it")
		return
	}
	platform.JSON(w, 200, disks)
}

// MachinePlanInput plans a bare-metal restore of a machine capture onto a
// server booted into a recovery environment (EnvironmentID), with each of
// the machine's disks mapped to a disk there. NewIdentity removes the
// restored agent identity, so the machine enrols as a new server.
type MachinePlanInput struct {
	SnapshotID    string            `json:"snapshotId"`
	EnvironmentID string            `json:"environmentId"`
	Disks         map[string]string `json:"disks"`
	NewIdentity   bool              `json:"newIdentity"`
}

func (m *Module) planMachine(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MachinePlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	cs, err := m.capture(r.Context(), in.SnapshotID)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if cs.machine == "" || (cs.part != "files" && cs.part != "layout") {
		platform.Error(w, 400, "This snapshot is not a machine image")
		return
	}
	if len(in.Disks) == 0 || len(in.Disks) > 16 {
		platform.Error(w, 400, "Map each of the machine's disks to restore to a disk on the recovery server")
		return
	}
	for orig, target := range in.Disks {
		if !strings.HasPrefix(orig, "/dev/") || !strings.HasPrefix(target, "/dev/") || !clean(orig) || !clean(target) || path.Clean(target) != target {
			platform.Error(w, 400, "Name disks by their device paths, such as /dev/sda")
			return
		}
	}
	server, err := m.agentServer(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if server == cs.host {
		platform.Error(w, 400, "Choose the recovery environment booted on the machine to restore, not the machine's own agent: a running system cannot rebuild its own disks")
		return
	}
	spec := &agentprotocol.BackupMachineRestore{Snapshot: cs.snapshot, Manifest: cs.manifest, Disks: in.Disks, NewIdentity: in.NewIdentity}
	if cs.part == "layout" {
		spec.Images, err = m.diskImages(r.Context(), cs)
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	p, err := m.planRecovery(r, "machine", cs, in.EnvironmentID, server, recoverySpec{Machine: spec})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

// MachineTestInput tests a machine image on EnvironmentID (by default the
// server that made it).
type MachineTestInput struct {
	EnvironmentID string `json:"environmentId"`
}

func (m *Module) startMachineTest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MachineTestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.PrepareRecoveryTest(r.Context(), RecoveryTest{SnapshotID: r.PathValue("id"), EnvironmentID: in.EnvironmentID, Kind: "machine", Trigger: "manual"})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	if err == nil {
		platform.Audit(m.DB, r, "backup.machine.test", r.PathValue("id"), "queued")
	}
	jobs.Accepted(w, j, err)
}
