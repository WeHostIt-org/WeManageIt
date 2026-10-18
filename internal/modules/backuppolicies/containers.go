package backuppolicies

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

var containerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// validateContainerSource checks a container source: the container's name,
// how it is made consistent, and the commands run inside it for exec.
func validateContainerSource(s *Source, kept *Source) error {
	if !containerNamePattern.MatchString(s.Container) {
		return fmt.Errorf("Source %s: enter the container's name, such as postgres-1", s.Name)
	}
	if s.Consistency == "" {
		s.Consistency = "none"
	}
	if !slices.Contains(agentprotocol.Consistencies, s.Consistency) {
		return fmt.Errorf("Source %s: make the copy consistent with none, exec, pause or stop", s.Name)
	}
	for _, cmd := range [][]string{s.PreExec, s.PostExec} {
		if len(cmd) > 64 {
			return fmt.Errorf("Source %s: use at most 64 arguments in a command", s.Name)
		}
		for _, a := range cmd {
			if len(a) > 4096 || strings.ContainsRune(a, 0) {
				return fmt.Errorf("Source %s: command arguments are limited to 4096 characters", s.Name)
			}
		}
	}
	if s.Consistency == "exec" && len(s.PreExec) == 0 {
		return fmt.Errorf("Source %s: give the command to run in the container before the copy, such as pg_dumpall -f /var/lib/postgresql/data/dump.sql", s.Name)
	}
	if s.Consistency != "exec" && (len(s.PreExec) > 0 || len(s.PostExec) > 0) {
		return fmt.Errorf("Source %s: commands in the container run only with exec consistency", s.Name)
	}
	if s.Timeout < 0 || s.Timeout > 86400 {
		return fmt.Errorf("Source %s: use a timeout of 0–86400 seconds", s.Name)
	}
	kept.Container, kept.Consistency, kept.IncludeImage, kept.Timeout = s.Container, s.Consistency, s.IncludeImage, s.Timeout
	if len(s.PreExec) > 0 {
		kept.PreExec = append([]string{}, s.PreExec...)
	}
	if len(s.PostExec) > 0 {
		kept.PostExec = append([]string{}, s.PostExec...)
	}
	return nil
}

// ContainerPlanInput plans restoring a container capture (a catalog
// snapshot of a container source) onto EnvironmentID: by default the
// server that made it. Mode alongside creates it as Name (default: the
// original name) with new volumes and its bind mounts' data under
// BindRoot; replace stops and renames the original on its own server and
// takes its place.
type ContainerPlanInput struct {
	SnapshotID    string `json:"snapshotId"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Mode          string `json:"mode"`
	BindRoot      string `json:"bindRoot"`
	DropPorts     bool   `json:"dropPorts"`
	Start         bool   `json:"start"`
}

func (m *Module) planContainer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ContainerPlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	cs, err := m.capture(r.Context(), in.SnapshotID)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if cs.container == "" || cs.part != "data" {
		platform.Error(w, 400, "This snapshot is not a container capture; restore its files instead")
		return
	}
	switch {
	case in.Name != "" && !containerNamePattern.MatchString(in.Name):
		platform.Error(w, 400, "Use a container name of letters, digits, _, . and -")
		return
	case in.Mode != "alongside" && in.Mode != "replace":
		platform.Error(w, 400, "Restore the container alongside the original (alongside) or in its place (replace)")
		return
	case in.BindRoot != "" && (!clean(in.BindRoot) || !absolute(in.BindRoot)):
		platform.Error(w, 400, "Restore bind mounts' data into an absolute directory, such as /srv/restored")
		return
	}
	env, server, err := m.browseServer(r.Context(), in.EnvironmentID, cs.host)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if in.Mode == "replace" && server != cs.host {
		platform.Error(w, 400, "Replacing restores onto the server the container ran on; restore it alongside on another server")
		return
	}
	spec := &agentprotocol.BackupContainerRestore{Snapshot: cs.snapshot, Manifest: cs.manifest, ImageSnapshot: cs.image, Name: in.Name, Mode: in.Mode,
		BindRoot: in.BindRoot, Suffix: strings.ReplaceAll(platform.ID(), "-", "")[:8], DropPorts: in.DropPorts, Start: in.Start}
	p, err := m.planRecovery(r, "container", cs, env, server, recoverySpec{Container: spec})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

// ContainerTestInput tests restoring a container capture on EnvironmentID
// (by default its own server): the container runs for Window seconds
// (30 by default) without a network, then is removed with its data.
type ContainerTestInput struct {
	EnvironmentID string `json:"environmentId"`
	Window        int    `json:"window"`
}

func (m *Module) startContainerTest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ContainerTestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Window == 0 {
		in.Window = 30
	}
	if in.Window < 5 || in.Window > 600 {
		platform.Error(w, 400, "Watch the restored container for 5–600 seconds")
		return
	}
	p, err := m.PrepareRecoveryTest(r.Context(), RecoveryTest{SnapshotID: r.PathValue("id"), EnvironmentID: in.EnvironmentID, Kind: "container", Window: in.Window, Trigger: "manual"})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	if err == nil {
		platform.Audit(m.DB, r, "backup.container.test", r.PathValue("id"), "queued")
	}
	jobs.Accepted(w, j, err)
}
