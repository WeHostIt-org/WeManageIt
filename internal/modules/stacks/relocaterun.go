package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// Relocate Stack on Core: the preview, the execution that moves a Stack
// into its Server's projects directory, and the removal of the directory it
// left. What touches files runs on the Server (relocate.go).

// KeptDirectory is a directory a Stack was moved out of, still on its
// Server.
type KeptDirectory struct {
	Path string `json:"path"`
	// MovedAt is when the Stack was moved, and To where it runs since.
	MovedAt time.Time `json:"movedAt"`
	To      string    `json:"to"`
}

// relocationState is stacks.relocation.
type relocationState struct {
	// To is the directory the last move put the Stack in.
	To   string          `json:"to,omitempty"`
	Kept []KeptDirectory `json:"kept,omitempty"`
}

// setRelocation fills a loaded Stack's relocation fields.
func (s *Stack) setRelocation(raw []byte) {
	var state relocationState
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &state)
	}
	s.KeptDirectories = state.Kept
	w := s.Configuration.WorkingDirectory
	s.Relocatable = w != "" && w != state.To && !strings.Contains(w, "/wemanageit-agent/projects/")
}

// RelocateInput is how a Stack is moved.
type RelocateInput struct {
	Version int `json:"version"`
	// Checksums compares the copy with the original by content; without it
	// the files' count, sizes, modes and owners are compared.
	Checksums bool `json:"checksums"`
	// KeepStopped leaves the Stack stopped after the move.
	KeepStopped bool `json:"keepStopped"`
}

// RemoveOldDirectoryInput names the directory to remove.
type RemoveOldDirectoryInput struct {
	Path string `json:"path"`
}

// relocateJob is a queued move or removal. The fields it shares with
// execution let whatever reads Compose executions name its Stack.
type relocateJob struct {
	Action      string
	Name        string
	StackID     string
	Environment environments.Environment
	Input       RelocateInput
	Path        string `json:",omitempty"`
}

// relocateLimit is how long a move may take: agents stop long tasks after
// a day.
const relocateLimit = 24 * time.Hour

// relocateRestoreLimit is how long putting a Stack back may take.
const relocateRestoreLimit = 10 * time.Minute

func (m *Module) registerRelocate(mux *http.ServeMux) {
	m.Jobs.HandleLong("compose.relocate", m.runRelocate, relocateLimit)
	m.Jobs.HandleLong("compose.remove-old-directory", m.runRemoveOldDirectory, relocateLimit)
	mux.HandleFunc("POST /api/stacks/{id}/relocate/preview", m.relocatePlan)
	mux.HandleFunc("POST /api/stacks/{id}/relocate", m.relocateStart)
	mux.HandleFunc("DELETE /api/stacks/{id}/relocate/old-directory", m.removeOldDirectory)
}

// relocateRequest is what the Server needs to move a Stack.
func relocateRequest(s Stack, e environments.Environment, variables map[string]string) agentprotocol.RelocateRequest {
	in := agentprotocol.RelocateRequest{Project: s.Name, Source: s.Configuration.WorkingDirectory, Definition: s.Definition}
	if strings.HasPrefix(e.Endpoint, "unix://") {
		in.EnvironmentID = e.ID
	}
	if g := s.Configuration.Git; s.Configuration.Source == "git" && g != nil {
		in.RunDirectory = g.RunDirectory
	}
	in.Options, _ = json.Marshal(ExecutionOptions{Configuration: s.Configuration, Variables: variables, Security: restrictionsFor(e.Security)})
	return in
}

// onServer runs one step of a move on the Stack's Server.
func (m *Module) onServer(ctx context.Context, e environments.Environment, op string, in agentprotocol.RelocateRequest, out io.Writer) (agentprotocol.RelocatePreview, error) {
	var p agentprotocol.RelocatePreview
	switch {
	case strings.HasPrefix(e.Endpoint, "agent://"):
		if m.Environments == nil || m.Environments.AgentStackRelocate == nil {
			return p, errors.New("Agent transport unavailable")
		}
		err := m.Environments.AgentStackRelocate(ctx, strings.TrimPrefix(e.Endpoint, "agent://"), op, in, &p, out)
		return p, err
	case strings.HasPrefix(e.Endpoint, "unix://"):
		got, err := m.Relocate(ctx, op, in, e, out)
		if got != nil {
			p = *got
		}
		return p, err
	}
	return p, errors.New("Moving a Stack's directory needs the agent, or Core's local engine")
}

// usesDirectory reports whether a Stack's settings name dir, a directory
// in it or, for its working directory, one above it.
func usesDirectory(c Configuration, dir string) bool {
	in := func(p, d string) bool { return p == d || strings.HasPrefix(p, d+"/") }
	if w := c.WorkingDirectory; w != "" && (in(w, dir) || in(dir, w)) {
		return true
	}
	for _, f := range append(slices.Clone(c.HostFiles), c.HostEnvFiles...) {
		if in(f, dir) {
			return true
		}
	}
	return false
}

// sharing lists the other Stacks of a Server that use dir.
func (m *Module) sharing(ctx context.Context, s Stack, dir string) ([]Stack, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND id::text<>$2 ORDER BY name`, s.EnvironmentID, s.ID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	out := []Stack{}
	for _, id := range ids {
		o, err := m.load(ctx, id)
		if err != nil {
			return nil, err
		}
		if usesDirectory(o.Configuration, dir) {
			out = append(out, o)
		}
	}
	return out, nil
}

// planRelocate previews a move: what the Server says, and what Core knows
// of other Stacks and of who manages this one. named reports the Stacks the
// person asking may see.
func (m *Module) planRelocate(ctx context.Context, s Stack, e environments.Environment, in agentprotocol.RelocateRequest, named func(id string) bool) (agentprotocol.RelocatePreview, error) {
	p, err := m.onServer(ctx, e, agentprotocol.RelocatePreviewOp, in, io.Discard)
	if err != nil {
		return p, err
	}
	others, err := m.sharing(ctx, s, in.Source)
	if err != nil {
		return p, errors.New("Could not check which other Stacks use the directory")
	}
	for _, o := range others {
		name := "Another Stack on this Server"
		if named(o.ID) {
			name = "The Stack " + o.Name
		}
		p.Blockers = append(p.Blockers, name+" also uses "+in.Source)
	}
	c := s.Configuration
	for _, f := range append(slices.Clone(c.HostFiles), c.HostEnvFiles...) {
		if !strings.HasPrefix(f, in.Source+"/") {
			p.Warnings = append(p.Warnings, "The file "+f+" is outside the directory and stays where it is")
		}
	}
	for _, key := range CommandActions {
		if sc, ok := c.script(key); ok && strings.Contains(sc.Command, in.Source) {
			p.Warnings = append(p.Warnings, "The "+key+" command names the old directory. Change it after the move")
		}
	}
	if m.Owner != nil {
		if owner, err := m.Owner(ctx, s.EnvironmentID, s.Name, s.Definition); err == nil && owner != nil && owner.Kind == "sync" {
			p.Warnings = append(p.Warnings, "The Resource Sync "+owner.Name+" manages this Stack. Change the working directory in its repository too, or it sets the old one again")
		}
	}
	return p, nil
}

// relocatable loads a Stack that can be moved, or answers why not.
func (m *Module) relocatable(w http.ResponseWriter, r *http.Request) (Stack, environments.Environment, bool) {
	var e environments.Environment
	s, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return s, e, false
	}
	if s.Configuration.WorkingDirectory == "" {
		platform.Error(w, 409, "This Stack has no working directory of its own, so there is nothing to move")
		return s, e, false
	}
	if len(s.Configuration.Deliveries) > 0 {
		platform.Error(w, 409, "This Stack gets secrets as files. Deliver them as variables, move it, and set them back")
		return s, e, false
	}
	e, _, err = m.Environments.Get(r.Context(), s.EnvironmentID)
	if err != nil {
		platform.Error(w, 409, "Environment unavailable")
		return s, e, false
	}
	return s, e, true
}

// relocatePlan answers POST /api/stacks/{id}/relocate/preview.
func (m *Module) relocatePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, e, ok := m.relocatable(w, r)
	if !ok {
		return
	}
	reach := platform.Reaching(r, "read")
	p, err := m.planRelocate(r.Context(), s, e, relocateRequest(s, e, nil), func(id string) bool { return reach("stack", id) })
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

// relocateStart answers POST /api/stacks/{id}/relocate: it queues the move.
func (m *Module) relocateStart(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RelocateInput
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if m.stackLocked(w, r, r.PathValue("id")) {
		return
	}
	s, e, ok := m.relocatable(w, r)
	if !ok {
		return
	}
	if in.Version != 0 && in.Version != s.Version {
		platform.Error(w, 409, "Stack changed; reload before moving it")
		return
	}
	// Moving a Stack with scripts changes where its commands run, as
	// editing its working directory does.
	if s.Configuration.HasScripts() {
		if err := mayChangeCommands(r, s.EnvironmentID, s.ID); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	in.Version = s.Version
	m.queueRelocation(w, r, s, e, "stack.relocate", map[string]any{"from": s.Configuration.WorkingDirectory, "checksums": in.Checksums, "keepStopped": in.KeepStopped},
		"compose.relocate", relocateJob{Action: "relocate", Name: s.Name, StackID: s.ID, Environment: e, Input: in})
}

// removeOldDirectory answers DELETE /api/stacks/{id}/relocate/old-directory.
// It deletes files on the Server, so it takes an administrator who may also
// write to the Server.
func (m *Module) removeOldDirectory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RemoveOldDirectoryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	// A permission on the Stack alone, or a right that covers this request,
	// is not enough: in role mode Reaching lets those through.
	if _, delegated := platform.DelegationFrom(r.Context()); delegated || platform.CurrentUser(r).Role != "admin" || !platform.Reaching(r, "write")("server", s.EnvironmentID) {
		platform.Error(w, 403, "Removing the old directory deletes files on the Server, which only an administrator with write access to the Server may do")
		return
	}
	if err := m.mayRemove(r.Context(), s, in.Path); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	e, _, err := m.Environments.Get(r.Context(), s.EnvironmentID)
	if err != nil {
		platform.Error(w, 409, "Environment unavailable")
		return
	}
	m.queueRelocation(w, r, s, e, "stack.old-directory.remove", map[string]any{"path": in.Path},
		"compose.remove-old-directory", relocateJob{Action: "remove-old-directory", Name: s.Name, StackID: s.ID, Environment: e, Path: in.Path})
}

func (m *Module) queueRelocation(w http.ResponseWriter, r *http.Request, s Stack, e environments.Environment, action string, details map[string]any, kind string, payload relocateJob) {
	prepared, err := jobs.Prepare(kind, "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, payload)
	if err != nil {
		platform.Error(w, 500, "Could not queue the execution")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err == nil {
		details["job"] = j.ID
		_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, s.ID, "success", details))
		j = m.withoutHiddenServer(r, s.ID, j)
	}
	jobs.Accepted(w, j, err)
}

// mayRemove checks that dir is a directory the Stack was moved out of and
// that no Stack uses it.
func (m *Module) mayRemove(ctx context.Context, s Stack, dir string) error {
	if !cleanAbsolute(dir) || !slices.ContainsFunc(s.KeptDirectories, func(k KeptDirectory) bool { return k.Path == dir }) {
		return errors.New("That is not an old directory of this Stack")
	}
	if usesDirectory(s.Configuration, dir) {
		return errors.New("The Stack uses " + dir + " again, so it is not removed")
	}
	others, err := m.sharing(ctx, s, dir)
	if err != nil {
		return errors.New("Could not check which other Stacks use the directory")
	}
	if len(others) > 0 {
		return errors.New("Another Stack on this Server uses " + dir + ", so it is not removed")
	}
	return nil
}

// placedAt is a Stack's configuration once its directory is dest: a Git
// Stack uses the projects directory like any other, and a Stack of host
// files runs there with the files that moved.
func placedAt(c Configuration, source, dest string) Configuration {
	if c.Source == "git" {
		c.WorkingDirectory = ""
		return c
	}
	moved := func(list []string) []string {
		out := slices.Clone(list)
		for i, f := range out {
			if rest, ok := strings.CutPrefix(f, source+"/"); ok {
				out[i] = path.Join(dest, rest)
			}
		}
		return out
	}
	c.WorkingDirectory, c.HostFiles, c.HostEnvFiles = dest, moved(c.HostFiles), moved(c.HostEnvFiles)
	return c
}

func (m *Module) relocateJob(ctx context.Context, raw json.RawMessage) (in relocateJob, s Stack, e environments.Environment, tls *environments.TLSCredentials, err error) {
	if json.Unmarshal(raw, &in) != nil || in.StackID == "" {
		return in, s, e, tls, errors.New("Invalid saved relocation")
	}
	if s, err = m.load(ctx, in.StackID); err != nil {
		return in, s, e, tls, errors.New("Stack not found or configuration unavailable")
	}
	if e, tls, err = m.Environments.Get(ctx, s.EnvironmentID); err != nil {
		return in, s, e, tls, errors.New("Environment unavailable")
	}
	return in, s, e, tls, nil
}

// runRelocate moves a Stack. Until its containers run from the new
// directory, any failure starts them again from the old one, which is never
// written to.
func (m *Module) runRelocate(ctx context.Context, raw json.RawMessage, output io.Writer) (result error) {
	in, s, e, tls, err := m.relocateJob(ctx, raw)
	if err != nil {
		return err
	}
	if s.Version != in.Input.Version || s.Configuration.WorkingDirectory == "" || len(s.Configuration.Deliveries) > 0 {
		return errors.New("The Stack changed since the move was queued. Preview it again")
	}
	given, consumer, err := m.given(ctx, s)
	if err != nil {
		return err
	}
	variables, err := m.resolve(given, s.Configuration)
	if err != nil {
		return err
	}
	secrets := []string{}
	for _, v := range variables {
		secrets = append(secrets, v)
	}
	out := sharedvalues.NewRedactor(output, secrets)
	defer out.Finish(&result)
	run := jobs.ExecutionID(ctx)
	if run == "" {
		run = platform.ID()
	}
	source := s.Configuration.WorkingDirectory
	req := relocateRequest(s, e, variables)
	req.Run, req.Checksums = run, in.Input.Checksums
	plan, err := m.planRelocate(ctx, s, e, req, func(string) bool { return false })
	if err != nil {
		return err
	}
	if len(plan.Blockers) > 0 {
		return errors.New("Nothing was changed. " + strings.Join(plan.Blockers, ". "))
	}
	for _, w := range plan.Warnings {
		fmt.Fprintln(out, w+".")
	}
	req.Containers, req.ComposeFiles, req.EnvFiles = plan.Containers, plan.ComposeFiles, plan.EnvFiles
	running := slices.ContainsFunc(plan.Containers, func(c agentprotocol.RelocateContainer) bool { return c.Running })
	req.Stopped = in.Input.KeepStopped || !running

	// How the Stack runs from the new directory: as it is deployed now, at
	// the commit it runs, without its deploy steps.
	next := placedAt(s.Configuration, source, plan.Destination)
	start := next
	start.PrePull, start.PreBuild, start.DestroyBeforeDeploy = false, false, false
	if start.Source == "git" && start.Git != nil {
		g := *start.Git
		g.Reclone = false
		if s.GitCommit != "" {
			g.Commit = s.GitCommit
		}
		start.Git = &g
	}
	if err := validateConfiguration(next, s.Definition); err != nil {
		return fmt.Errorf("Nothing was changed. The Stack cannot run from %s: %w", plan.Destination, err)
	}
	exec := execution{Action: "deploy", Name: s.Name, Definition: s.Definition, Environment: e, TLS: tls, StackID: s.ID,
		Options: &ExecutionOptions{Configuration: start, Variables: variables, RelocatedFrom: source}}
	exec.Options.givenTo(consumer)
	if req.Stopped {
		exec.Action = "create"
	}
	if start.Source == "git" && len(plan.Containers) > 0 {
		// Fetched before anything stops, so a repository that cannot be
		// reached costs no downtime.
		checkout, _, err := m.fetchGit(ctx, exec, out)
		if err != nil {
			return fmt.Errorf("Nothing was changed. The Stack's commit could not be fetched: %w", err)
		}
		start.Git.Commit = checkout.Commit
		checkout.Close()
	}

	stopped := time.Now()
	restore := func(cause error) error {
		fmt.Fprintf(out, "\n%v\nPutting the Stack back in %s.\n", cause, source)
		again, cancel := context.WithTimeout(context.WithoutCancel(ctx), relocateRestoreLimit)
		defer cancel()
		if m.DB != nil {
			m.unrecordGit(again, s)
		}
		_, err := m.onServer(again, e, agentprotocol.RelocateRestoreOp, req, out)
		m.auditRelocation(again, s, "failure", map[string]any{"from": source, "to": plan.Destination, "job": run, "restored": err == nil})
		if err != nil {
			return fmt.Errorf("%w. The Stack could NOT be started again from %s: %v. That directory is unchanged; deploy the Stack to start it", cause, source, err)
		}
		return fmt.Errorf("%w. The Stack runs from %s as before, and that directory is unchanged", cause, source)
	}
	if _, err := m.onServer(ctx, e, agentprotocol.RelocateCopyOp, req, out); err != nil {
		// The Server starts the Stack again itself; this covers one that
		// was lost on the way.
		return restore(err)
	}
	if len(plan.Containers) > 0 {
		payload, err := json.Marshal(exec)
		if err != nil {
			return restore(err)
		}
		if err = m.execute(ctx, payload, out); err != nil {
			return restore(fmt.Errorf("The Stack did not start from the new directory: %w", err))
		}
		if _, err = m.onServer(ctx, e, agentprotocol.RelocateCheckOp, req, out); err != nil {
			return restore(fmt.Errorf("The Stack did not come up from the new directory: %w", err))
		}
	}
	if err := m.saveRelocated(context.WithoutCancel(ctx), s, plan.Destination); err != nil {
		return restore(err)
	}
	m.auditRelocation(context.WithoutCancel(ctx), s, "success", map[string]any{"from": source, "to": plan.Destination, "job": run})
	fmt.Fprintf(out, "%s now runs from %s", s.Name, plan.Destination)
	switch {
	case len(plan.Containers) == 0:
		fmt.Fprint(out, ". It had no containers, so none were started")
	case req.Stopped:
		fmt.Fprint(out, " and was left stopped")
	default:
		fmt.Fprintf(out, " after %s of downtime", time.Since(stopped).Round(time.Second))
	}
	fmt.Fprintf(out, ".\nThe old directory was kept at %s. Remove it on the Stack's page when you no longer need it.\n", source)
	return nil
}

// auditRelocation records how a move ended.
func (m *Module) auditRelocation(ctx context.Context, s Stack, outcome string, details map[string]any) {
	if m.DB == nil {
		return
	}
	entry := platform.AuditEntry{Action: "stack.relocated", Resource: s.ID, Outcome: outcome, Details: details}
	_ = m.DB.QueryRow(ctx, `SELECT u.id::text,u.username FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1`, jobs.ExecutionID(ctx)).Scan(&entry.ActorID, &entry.Actor)
	if entry.Actor == "" {
		entry.Actor = "system"
	}
	_ = platform.WriteAudit(ctx, m.DB, entry)
}

// unrecordGit puts back the commit a Git Stack had before a move that was
// undone.
func (m *Module) unrecordGit(ctx context.Context, s Stack) {
	if s.Configuration.Source == "git" {
		_, _ = m.DB.Exec(ctx, `UPDATE stacks SET definition=$2,git_commit=$3 WHERE id::text=$1 AND git_commit<>$3`, s.ID, m.Vault.Seal(s.Definition), s.GitCommit)
	}
}

// saveRelocated records where a moved Stack runs and the directory it
// left. Settings changed meanwhile are kept, except the ones that say where
// it runs.
func (m *Module) saveRelocated(ctx context.Context, s Stack, dest string) error {
	source := s.Configuration.WorkingDirectory
	for range 5 {
		now, err := m.load(ctx, s.ID)
		if err != nil {
			return errors.New("The Stack's new directory could not be saved")
		}
		if now.Configuration.WorkingDirectory != source || now.Configuration.Source != s.Configuration.Source {
			return errors.New("The Stack's working directory was changed during the move")
		}
		raw, _ := json.Marshal(placedAt(now.Configuration, source, dest))
		kept := slices.DeleteFunc(slices.Clone(now.KeptDirectories), func(k KeptDirectory) bool { return k.Path == source })
		state, _ := json.Marshal(relocationState{To: dest, Kept: append(kept, KeptDirectory{Path: source, MovedAt: time.Now().UTC(), To: dest})})
		tag, err := m.DB.Exec(ctx, `UPDATE stacks SET configuration=$2,relocation=$3,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$4`, s.ID, m.Vault.Seal(string(raw)), string(state), now.Version)
		if err != nil {
			return errors.New("The Stack's new directory could not be saved")
		}
		if tag.RowsAffected() == 1 {
			return nil
		}
	}
	return errors.New("The Stack kept changing, so its new directory could not be saved")
}

// runRemoveOldDirectory removes a directory a Stack was moved out of.
func (m *Module) runRemoveOldDirectory(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	in, s, e, _, err := m.relocateJob(ctx, raw)
	if err != nil {
		return err
	}
	if err = m.mayRemove(ctx, s, in.Path); err != nil {
		return err
	}
	req := relocateRequest(s, e, nil)
	req.Source, req.Options, req.Definition = in.Path, nil, ""
	if _, err = m.onServer(ctx, e, agentprotocol.RelocateRemoveOp, req, out); err != nil {
		return err
	}
	_, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE stacks SET relocation=jsonb_set(relocation,'{kept}',(SELECT COALESCE(jsonb_agg(k),'[]') FROM jsonb_array_elements(relocation->'kept') k WHERE k->>'path'<>$2)) WHERE id::text=$1 AND relocation ? 'kept'`, s.ID, in.Path)
	if err != nil {
		return errors.New("The directory was removed, but the Stack still lists it. Remove it again to clear the notice")
	}
	return nil
}
