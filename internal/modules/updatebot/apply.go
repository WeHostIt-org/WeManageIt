package updatebot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/updates"
	"wemanageit/internal/platform"
)

// applyInput is a queued update of a saved Stack or a container. Its IDs
// are what the change calendar reads.
type applyInput struct {
	ProposalID    string `json:"proposalId"`
	EnvironmentID string `json:"environmentId"`
	StackID       string `json:"stackId,omitempty"`
	Actor         string `json:"actor"`
}

// target is what an in-app proposal changes: a Stack, or one container.
func target(s Source, p Proposal) (kind, id string) {
	if s.Kind == Stack {
		return Stack, s.TargetID
	}
	return "container", p.Updates[0].Path
}

// blocked says why a proposal must not be applied now, whoever asks.
func (m *Module) blocked(ctx context.Context, s Source, p Proposal) error {
	for _, f := range p.Evidence.Findings {
		if f.Policy != "" {
			return errors.New("A policy refuses " + f.To + ": " + f.Policy)
		}
	}
	for _, a := range p.Evidence.Affected {
		for _, r := range a.Rules {
			if r.Mode == "block" {
				return errors.New("A deploy policy refuses " + a.Name + ": " + r.Message)
			}
		}
	}
	type at struct{ env, kind, id, name string }
	list := []at{}
	if s.Kind == Repository {
		for _, a := range p.Evidence.Affected {
			list = append(list, at{a.EnvironmentID, a.Kind, a.ID, a.Name})
		}
	} else {
		kind, id := target(s, p)
		list = append(list, at{s.EnvironmentID, kind, id, s.TargetName})
	}
	for _, a := range list {
		if m.Updates != nil && m.Decisions && m.Updates.Pending(ctx, a.env, a.kind, a.id) {
			return errors.New("A rolled-back update of " + a.name + " left a data decision; answer it under Image Updates first")
		}
		// A project that is not a saved Stack has nothing to look up.
		if m.BackupGate == nil || a.id == "" {
			continue
		}
		passed, stop, message, err := m.BackupGate(ctx, a.env, a.kind, a.id)
		if err != nil {
			return errors.New("Backup gate: " + err.Error())
		}
		if stop || (!passed && s.Policy.RequireBackup) {
			return errors.New(message)
		}
	}
	return nil
}

// queueApply claims an in-app proposal and queues its update as actor.
func (m *Module) queueApply(ctx context.Context, s Source, p Proposal, actor platform.User, automatic bool) (jobs.Job, error) {
	if s.EnvironmentID == "" {
		return jobs.Job{}, errors.New("The source has no Server")
	}
	if err := m.owned(ctx, s); err != nil {
		return jobs.Job{}, err
	}
	kind, id := target(s, p)
	in := applyInput{ProposalID: p.ID, EnvironmentID: s.EnvironmentID, Actor: actor.Username}
	var resource string
	var err error
	if kind == Stack {
		in.StackID = id
		var like jobs.Prepared
		if like, err = m.RedeployStack(ctx, id, nil); err == nil {
			resource = like.Resource
		}
	} else {
		resource, err = m.ContainerResource(ctx, s.EnvironmentID, id)
	}
	if err != nil {
		return jobs.Job{}, err
	}
	tag, err := m.DB.Exec(ctx, `UPDATE updatebot_proposals SET state='applying',actor=$2,automatic=$3,message='',job_id=NULL,updated_at=$4 WHERE id::text=$1 AND state='open'`, p.ID, actor.Username, automatic, m.now())
	if err != nil {
		return jobs.Job{}, err
	}
	if tag.RowsAffected() == 0 {
		return jobs.Job{}, errors.New("This proposal is no longer open")
	}
	j, err := m.Jobs.Enqueue(ctx, actor, "updatebot.apply", resource, p.Title, in)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='open',message=$2 WHERE id::text=$1 AND state='applying'`, p.ID, sentence(err))
		return j, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET job_id=$2 WHERE id::text=$1`, p.ID, j.ID)
	m.event(ctx, s.ID, p.ID, "applying", "Applying "+p.Title+" for "+actor.Username)
	if automatic {
		m.audit(ctx, s, p, "update-bot.apply.automatic", "started", map[string]any{"job": j.ID})
	}
	return j, nil
}

// members lists a Compose project's containers, of some services when
// given.
func (m *Module) members(ctx context.Context, env, project string, services []string) ([]string, error) {
	list, err := m.Containers(ctx, env)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, row := range list {
		labels, _ := row["Labels"].(map[string]any)
		p, _ := labels["com.docker.compose.project"].(string)
		service, _ := labels["com.docker.compose.service"].(string)
		names, _ := row["Names"].([]any)
		if p != project || len(names) == 0 || (len(services) > 0 && !slices.Contains(services, service)) {
			continue
		}
		name, _ := names[0].(string)
		out = append(out, strings.TrimPrefix(name, "/"))
	}
	slices.Sort(out)
	return out, nil
}

func (m *Module) loadApply(ctx context.Context, raw json.RawMessage) (applyInput, Source, Proposal, error) {
	var in applyInput
	if json.Unmarshal(raw, &in) != nil {
		return in, Source{}, Proposal{}, errors.New("Invalid update")
	}
	p, err := m.proposal(ctx, in.ProposalID)
	if err != nil {
		return in, Source{}, p, errors.New("The proposal no longer exists")
	}
	s, err := m.source(ctx, p.SourceID)
	return in, s, p, err
}

// runApply applies an in-app proposal, watches its health for the image
// updates' health window and puts everything back when it is not well.
func (m *Module) runApply(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	in, s, p, err := m.loadApply(ctx, raw)
	if err != nil {
		return err
	}
	if p.State != Applying || len(p.Updates) == 0 {
		return errors.New("The proposal is not waiting to be applied")
	}
	started := m.now()
	// Known from here on, whatever happened when it was queued.
	if id := jobs.ExecutionID(ctx); id != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET job_id=$2,updated_at=$3 WHERE id::text=$1 AND state='applying'`, p.ID, id, started)
	}
	if p.Automatic {
		// It may have waited for other work, so what allowed it is asked
		// again.
		if why := m.allowed(ctx, s, p); why != "" {
			m.release(ctx, p, why)
			m.audit(ctx, s, p, "update-bot.apply.automatic", "held back", map[string]any{"reason": why})
			return errors.New(why)
		}
	}
	problem := m.owned(ctx, s)
	if problem == nil {
		problem = m.blocked(ctx, s, p)
	}
	if problem != nil {
		// Nothing was touched, so it stays open for later.
		m.release(ctx, p, sentence(problem))
		m.notify(ctx, "blocked", p, sentence(problem))
		return problem
	}
	var message string
	var back bool
	if s.Kind == Stack {
		message, back, problem = m.applyStack(ctx, s, p, in.Actor, out)
	} else {
		message, back, problem = m.applyContainer(ctx, s, p, out)
	}
	if problem != nil {
		state := Broken
		if back {
			state = RolledBack
		}
		m.finish(ctx, p, state, sentence(problem)+" "+message)
		if p.Automatic {
			m.audit(ctx, s, p, "update-bot.apply.automatic", "failure", map[string]any{"rolledBack": back})
		}
		return errors.New(sentence(problem) + " " + message)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET seconds=$2 WHERE id::text=$1`, p.ID, int(m.now().Sub(started).Seconds())+1)
	m.finish(ctx, p, Applied, message)
	if p.Automatic {
		m.audit(ctx, s, p, "update-bot.apply.automatic", "success", nil)
	}
	fmt.Fprintln(out, message)
	return nil
}

// allowed says why a queued automatic update may not go on, or returns an
// empty string.
func (m *Module) allowed(ctx context.Context, s Source, p Proposal) string {
	settings, err := m.settings(ctx)
	switch {
	case err != nil:
		return "Waits: the settings could not be read."
	case !settings.Enabled || !s.Enabled:
		return "Waits: looking for updates is turned off."
	case !s.Policy.Auto:
		return "Waits for a person: the source applies nothing by itself any more."
	case !s.Policy.ApplyWindow.Contains(m.now()):
		return "Waits for the time updates are applied."
	}
	if why := m.refuseAutomatic(ctx, s, p); why != "" {
		return why
	}
	// The calendar let it through when it was queued; a freeze may have
	// begun while it waited.
	if m.Blocked != nil {
		why, err := m.Blocked(platform.WithChangeOrigin(ctx, platform.OriginAutomation), change(s, p, platform.User{ID: s.ownerID, Username: s.Owner, Role: "admin"}))
		if err != nil {
			return "Waits: the change calendar could not be read."
		}
		if why != "" {
			return "Waits: " + why
		}
	}
	return m.recheck(ctx, s, p)
}

// owned refuses a target that is a tenant's: it is theirs to update.
func (m *Module) owned(ctx context.Context, s Source) error {
	if m.Owned == nil {
		return nil
	}
	why, err := m.Owned(ctx, s.Kind, s.TargetID)
	if err == nil && why == "" && s.Kind == Repository && s.EnvironmentID != "" {
		why, err = m.Owned(ctx, Server, s.EnvironmentID)
	}
	if err != nil {
		return err
	}
	if why != "" {
		return errors.New(why)
	}
	return nil
}

// audit records what the bot does by itself: who let it (the source's
// owner), under which source and policy, and what it changed.
func (m *Module) audit(ctx context.Context, s Source, p Proposal, action, outcome string, more map[string]any) {
	if m.Audit == nil {
		return
	}
	changed := []string{}
	for i, u := range p.Updates {
		if i == 50 {
			break
		}
		changed = append(changed, u.Path+": "+u.From+" to "+u.To+" ("+u.Digest+")")
	}
	details := map[string]any{"source": s.ID, "sourceName": s.Name, "sourceVersion": s.Version, "allowedBy": s.Owner, "title": p.Title, "images": changed,
		"policy": map[string]any{"updates": s.Policy.Reach, "pin": s.Policy.Pin, "automatic": s.Policy.Auto, "automaticUpTo": s.Policy.AutoReach, "window": s.Policy.ApplyWindow, "withoutChecks": s.Policy.AutoWithoutChecks, "requireBackup": s.Policy.RequireBackup}}
	if p.Number > 0 {
		details["request"], details["branch"], details["commit"], details["target"] = p.Number, p.Branch, p.Commit, p.request.Target
	}
	for k, v := range more {
		details[k] = v
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := m.Audit(ctx, platform.AuditEntry{Actor: "update-bot", Action: action, Resource: p.ID, Outcome: outcome, Category: "change", Details: details}); err != nil {
		slog.ErrorContext(ctx, "Update proposals: an audit entry could not be written", "action", action, "proposal_id", p.ID, "error", err)
	}
}

func (m *Module) remember(ctx context.Context, p Proposal, before []updates.ContainerState) error {
	_, err := m.DB.Exec(ctx, `UPDATE updatebot_proposals SET previous=$2 WHERE id::text=$1`, p.ID, jsonOf(before))
	return err
}

func services(p Proposal) []string {
	out := []string{}
	for _, u := range p.Updates {
		if !slices.Contains(out, u.Where) {
			out = append(out, u.Where)
		}
	}
	slices.Sort(out)
	return out
}

// stackEdit changes a saved Stack's images, one way or back.
func (m *Module) stackEdit(ctx context.Context, s Source, p Proposal, actor string, back bool) (StackFile, error) {
	f, err := m.Stack(ctx, s.TargetID)
	if err != nil {
		return f, err
	}
	if f.Refusal != "" {
		return f, errors.New(f.Refusal)
	}
	files, _, err := edited(contents{files: map[string]string{StackPath: f.Definition}}, p.Updates, back)
	if err != nil {
		return f, err
	}
	return f, m.SaveStack(ctx, f.ID, f.Version, string(files[StackPath]), platform.User{Username: actor})
}

func (m *Module) applyStack(ctx context.Context, s Source, p Proposal, actor string, out io.Writer) (string, bool, error) {
	f, err := m.Stack(ctx, s.TargetID)
	if err != nil {
		return "", false, err
	}
	if m.Policy != nil {
		for _, u := range p.Updates {
			if err := m.Policy(ctx, f.EnvironmentID, u.Where, u.To); err != nil {
				return "Nothing was changed.", false, err
			}
		}
	}
	names, err := m.members(ctx, f.EnvironmentID, f.Name, services(p))
	if err != nil {
		return "Nothing was changed.", false, err
	}
	before, err := m.Updates.States(ctx, f.EnvironmentID, names)
	if err != nil {
		return "Nothing was changed.", false, err
	}
	for _, c := range before {
		fmt.Fprintf(out, "Before: %s runs %s.\n", c.Name, c.Image)
	}
	if err = m.remember(ctx, p, before); err != nil {
		return "Nothing was changed.", false, err
	}
	if err = m.fetch(ctx, f.EnvironmentID, p, out); err != nil {
		return "Nothing was changed.", false, err
	}
	if _, err = m.stackEdit(ctx, s, p, actor, false); err != nil {
		return "Nothing was changed.", false, err
	}
	fmt.Fprintln(out, "Saved the new versions in the Compose file.")
	// The reviewed images are on the Server, so nothing is pulled again.
	deploy, err := m.RedeployStack(ctx, f.ID, services(p))
	if err == nil {
		err = m.Jobs.RunNow(ctx, deploy, out)
	}
	if err == nil {
		err = m.healthy(ctx, f.EnvironmentID, before, out)
	}
	if err == nil {
		return m.outcome(ctx), false, nil
	}
	fmt.Fprintf(out, "%s Rolling back.\n", sentence(err))
	rolled, back := m.restoreStack(context.WithoutCancel(ctx), s, p, actor, before, out)
	return rolled + m.data(ctx, s, p, before), back, err
}

// fetch puts exactly the content that was reviewed on a Server: each image is
// pulled by its digest, then given its tag when the file names only that.
func (m *Module) fetch(ctx context.Context, env string, p Proposal, out io.Writer) error {
	done := map[string]bool{}
	for _, u := range p.Updates {
		if done[u.To] {
			continue
		}
		done[u.To] = true
		if !imageref.ValidDigest(u.Digest) {
			return errors.New("The proposal does not say which content was reviewed; look for updates again")
		}
		name, _, digest := imageref.Split(u.To)
		exact := imageref.Join(name, "", u.Digest)
		if err := m.Pull(ctx, env, exact, out); err != nil {
			return err
		}
		if digest == "" {
			if err := m.TagImage(ctx, env, exact, u.To); err != nil {
				return fmt.Errorf("could not name %s: %w", u.To, err)
			}
		}
	}
	return nil
}

// served checks that the registries still serve the content that was
// reviewed, for what is deployed by its tag later.
func (m *Module) served(ctx context.Context, s Source, p Proposal) error {
	for _, u := range p.Updates {
		if _, _, digest := imageref.Split(u.To); digest != "" || p.Revert {
			continue
		}
		now, err := m.Digest(ctx, s.EnvironmentID, u.To)
		if err != nil {
			return err
		}
		if now != u.Digest {
			m.soon(ctx, s.ID)
			return errors.New("The registry serves other content for " + u.To + " than when it was proposed. It is proposed again with that content")
		}
	}
	return nil
}

// soon looks at a source again on the next round, or at the latest ten
// minutes after its last scan; an empty source means every one, at once.
func (m *Module) soon(ctx context.Context, source string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_sources SET next_scan=LEAST(next_scan,CASE WHEN $1='' THEN $2::timestamptz ELSE GREATEST($2::timestamptz,last_scan+interval '10 minutes') END) WHERE $1='' OR id::text=$1`, source, m.now())
}

func (m *Module) healthy(ctx context.Context, env string, before []updates.ContainerState, out io.Writer) error {
	wait := m.Updates.HealthWindow(ctx)
	if wait <= 0 {
		fmt.Fprintln(out, "The health check is off (0 seconds under Image Updates), so nothing is watched and a bad version is not rolled back.")
		return nil
	}
	fmt.Fprintf(out, "Watching health for %s.\n", wait)
	if _, problem := m.Updates.Healthy(ctx, env, before, wait); problem != "" {
		return errors.New(problem)
	}
	return nil
}

// outcome is an applied update's message. Without a health check, it does
// not claim health.
func (m *Module) outcome(ctx context.Context) string {
	if m.Updates.HealthWindow(ctx) <= 0 {
		return "Applied. Its health was not checked: the health check is off under Image Updates."
	}
	return "Applied, and healthy after it."
}

// data leaves a data decision when the new version could write data and
// this edition can answer one.
func (m *Module) data(ctx context.Context, s Source, p Proposal, before []updates.ContainerState) string {
	if !m.Decisions {
		return ""
	}
	kind, id := target(s, p)
	name := s.TargetName
	if kind != Stack {
		name = id
	}
	if reason := m.Updates.AskAboutData(ctx, s.EnvironmentID, kind, id, name, before); reason != "" {
		return " " + reason + ": decide under Image Updates whether to keep it or restore it from the backup before the update."
	}
	return ""
}

// retag names each container's previous image as before, so a deploy
// without pulling runs exactly it.
func (m *Module) retag(ctx context.Context, env string, before []updates.ContainerState) error {
	for _, c := range before {
		if c.ImageID == "" || c.Image == "" || strings.Contains(c.Image, "@") || strings.HasPrefix(c.Image, "sha256:") {
			continue
		}
		if err := m.TagImage(ctx, env, c.ImageID, c.Image); err != nil {
			return fmt.Errorf("could not name the previous image of %s: %w", c.Name, err)
		}
	}
	return nil
}

func (m *Module) restoreStack(ctx context.Context, s Source, p Proposal, actor string, before []updates.ContainerState, out io.Writer) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	f, err := m.stackEdit(ctx, s, p, actor, true)
	if err == nil {
		err = m.retag(ctx, f.EnvironmentID, before)
	}
	var deploy jobs.Prepared
	if err == nil {
		deploy, err = m.RedeployStack(ctx, f.ID, services(p))
	}
	if err == nil {
		err = m.Jobs.RunNow(ctx, deploy, out)
	}
	if err == nil {
		err = m.same(ctx, f.EnvironmentID, before)
	}
	if err != nil {
		return "The rollback failed: " + sentence(err), false
	}
	return "The previous versions run again.", true
}

// same checks that the containers run the images they ran before.
func (m *Module) same(ctx context.Context, env string, before []updates.ContainerState) error {
	names := []string{}
	for _, c := range before {
		names = append(names, c.Name)
	}
	after, err := m.Updates.States(ctx, env, names)
	if err != nil {
		return err
	}
	for i, c := range after {
		if before[i].ImageID != "" && c.ImageID != before[i].ImageID {
			return errors.New(c.Name + " does not run its previous image")
		}
	}
	return nil
}

func (m *Module) applyContainer(ctx context.Context, s Source, p Proposal, out io.Writer) (string, bool, error) {
	u, env := p.Updates[0], s.EnvironmentID
	if m.Policy != nil {
		if err := m.Policy(ctx, env, u.Path, u.To); err != nil {
			return "Nothing was changed.", false, err
		}
	}
	before, err := m.Updates.States(ctx, env, []string{u.Path})
	if err != nil {
		return "Nothing was changed.", false, err
	}
	if len(before) != 1 || before[0].Image != u.From {
		return "Nothing was changed.", false, errors.New("The container no longer runs " + u.From)
	}
	if err = m.remember(ctx, p, before); err != nil {
		return "Nothing was changed.", false, err
	}
	if err = m.fetch(ctx, env, p, out); err != nil {
		return "Nothing was changed.", false, err
	}
	kept, _, err := m.ReplaceImage(ctx, env, u.Path, u.To, false, out)
	if err == nil {
		err = m.healthy(ctx, env, before, out)
	}
	if err == nil {
		// The previous image stays on the Server for a later rollback; the
		// stopped original is not needed any more.
		m.drop(ctx, env, kept, out)
		return m.outcome(ctx), false, nil
	}
	now, stateErr := m.Updates.States(ctx, env, []string{u.Path})
	if kept == "" && stateErr == nil && len(now) == 1 && now[0].ImageID == before[0].ImageID {
		return "The container was left as it was.", false, err
	}
	fmt.Fprintf(out, "%s Rolling back.\n", sentence(err))
	rolled, back := m.restoreContainer(context.WithoutCancel(ctx), env, u, before, out)
	if back {
		m.drop(ctx, env, kept, out)
	} else if kept != "" {
		rolled += " The original is kept stopped as " + kept + "."
	}
	return rolled + m.data(ctx, s, p, before), back, err
}

func (m *Module) drop(ctx context.Context, env, name string, out io.Writer) {
	if name == "" || m.RemoveContainer == nil {
		return
	}
	if err := m.RemoveContainer(context.WithoutCancel(ctx), env, name); err != nil {
		fmt.Fprintf(out, "The stopped original %s could not be removed: %s\n", name, sentence(err))
	}
}

func (m *Module) restoreContainer(ctx context.Context, env string, u Update, before []updates.ContainerState, out io.Writer) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	err := m.retag(ctx, env, before)
	var kept string
	if err == nil {
		kept, _, err = m.ReplaceImage(ctx, env, u.Path, u.From, false, out)
	}
	if err == nil {
		err = m.same(ctx, env, before)
	}
	if err != nil {
		return "The rollback failed: " + sentence(err), false
	}
	m.drop(ctx, env, kept, out)
	return "The previous version runs again.", true
}

// queueRollback queues the way back of an applied in-app proposal.
func (m *Module) queueRollback(ctx context.Context, s Source, p Proposal, actor platform.User) (jobs.Job, error) {
	kind, id := target(s, p)
	in := applyInput{ProposalID: p.ID, EnvironmentID: s.EnvironmentID, Actor: actor.Username}
	var resource string
	var err error
	if kind == Stack {
		in.StackID = id
		var like jobs.Prepared
		like, err = m.RedeployStack(ctx, id, nil)
		resource = like.Resource
	} else {
		resource, err = m.ContainerResource(ctx, s.EnvironmentID, id)
	}
	if err != nil {
		return jobs.Job{}, err
	}
	return m.Jobs.Enqueue(ctx, actor, "updatebot.rollback", resource, "Roll back "+p.Title, in)
}

// still checks that what a proposal applied is what runs now. Something
// newer would be undone by going back to before the proposal.
func (m *Module) still(ctx context.Context, s Source, p Proposal) error {
	if s.Kind == Server {
		u := p.Updates[0]
		now, err := m.Updates.States(ctx, s.EnvironmentID, []string{u.Path})
		if err != nil {
			return err
		}
		if len(now) != 1 || now[0].Image != u.To {
			return errors.New("The container " + u.Path + " does not run " + u.To + " any more, so rolling back would undo a later change. Change its image by hand if you want the older one")
		}
		return nil
	}
	f, err := m.Stack(ctx, s.TargetID)
	if err != nil {
		return err
	}
	if f.Refusal != "" {
		return errors.New(f.Refusal)
	}
	if _, _, err = edited(contents{files: map[string]string{StackPath: f.Definition}}, p.Updates, true); err != nil {
		return fmt.Errorf("The Compose file changed since this update, so rolling back would undo a later change (%w)", err)
	}
	for _, u := range p.Updates {
		names, err := m.members(ctx, f.EnvironmentID, f.Name, []string{u.Where})
		if err != nil {
			return err
		}
		now, err := m.Updates.States(ctx, f.EnvironmentID, names)
		if err != nil {
			return err
		}
		for _, c := range now {
			if c.Image != u.To {
				return errors.New("The container " + c.Name + " does not run " + u.To + " any more, so rolling back would undo a later change. Deploy the Stack first, or change its Compose file by hand")
			}
		}
	}
	return nil
}

func (m *Module) runRollback(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	in, s, p, err := m.loadApply(ctx, raw)
	if err != nil {
		return err
	}
	if p.State != Applied || len(p.previous) == 0 {
		return errors.New("Only an applied update can be rolled back")
	}
	if err = m.owned(ctx, s); err != nil {
		return err
	}
	if err = m.still(ctx, s, p); err != nil {
		m.event(ctx, s.ID, p.ID, "blocked", p.Title+" was not rolled back: "+sentence(err))
		return err
	}
	var message string
	var ok bool
	if s.Kind == Stack {
		message, ok = m.restoreStack(ctx, s, p, in.Actor, p.previous, out)
	} else {
		message, ok = m.restoreContainer(ctx, s.EnvironmentID, p.Updates[0], p.previous, out)
	}
	if !ok {
		m.event(ctx, s.ID, p.ID, "failed", p.Title+": "+message)
		return errors.New(message)
	}
	message = "Rolled back by " + in.Actor + ". " + message
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='rolled-back',message=$2,updated_at=$3 WHERE id::text=$1`, p.ID, message, m.now())
	m.event(ctx, s.ID, p.ID, RolledBack, p.Title+": "+message)
	fmt.Fprintln(out, message)
	return nil
}

// ---- schedule ---------------------------------------------------------------

// Run scans sources when they are due, follows open requests, watches
// merged ones and applies what a source allows.
func (m *Module) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Limits on one round of Run: how many providers and Servers are asked at
// once, how long the sources of one may take together, and how long a
// claimed proposal may go without news before it is looked into.
const (
	atOnce     = 8
	perHost    = time.Minute
	perSource  = 45 * time.Second
	staleClaim = 5 * time.Minute
)

// Tick does one round of Run. Sources at one provider take turns, and
// providers do not wait for each other: a slow one costs only its own.
func (m *Module) Tick(ctx context.Context) {
	settings, err := m.settings(ctx)
	if err != nil {
		return
	}
	m.recover(ctx)
	sources, err := m.sources(ctx)
	if err != nil {
		return
	}
	sources = slices.DeleteFunc(sources, func(s Source) bool { return !slices.Contains(m.Kinds, s.Kind) })
	groups := map[string][]Source{}
	for _, s := range sources {
		key := s.ID
		if s.Kind == Repository && s.host != "" {
			key = "host:" + s.host
		}
		groups[key] = append(groups[key], s)
	}
	slots := make(chan struct{}, atOnce)
	var wait sync.WaitGroup
	for _, list := range groups {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			host, cancel := context.WithTimeout(ctx, m.limit(perHost))
			defer cancel()
			for _, s := range list {
				if host.Err() != nil {
					return
				}
				one, done := context.WithTimeout(host, m.limit(perSource))
				m.round(one, settings, s)
				done()
			}
		}()
	}
	wait.Wait()
	if !settings.Enabled {
		return
	}
	for _, s := range sources {
		if ctx.Err() != nil {
			return
		}
		if s.Enabled {
			m.due(ctx, s)
		}
	}
}

// round carries on with one source's proposals.
func (m *Module) round(ctx context.Context, settings Settings, s Source) {
	if s.Kind == Repository {
		// What was merged is watched even while the bot is off.
		if list, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state='watching'`, s.ID); err == nil {
			for _, p := range list {
				m.watch(ctx, s, p)
			}
		}
	}
	if !settings.Enabled || !s.Enabled {
		return
	}
	if s.Kind == Repository {
		m.refreshSource(ctx, s, false)
	}
	if s.Policy.Auto {
		m.automatic(ctx, s)
	}
}

// recover looks into proposals that were claimed and then forgotten: Core
// stopped between claiming one and finishing it. It runs when Core starts
// and on every round.
func (m *Module) recover(ctx context.Context) {
	now := m.now()
	// An execution that never ran, died or is gone leaves its proposal.
	_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals p SET state='failed',message='The execution ended before it finished. Check the Stack or container.',updated_at=$1
 WHERE p.state='applying' AND p.job_id IS NOT NULL AND p.updated_at<$1::timestamptz-interval '1 minute' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id=p.job_id AND j.state NOT IN ('succeeded','failed','cancelled'))`, now)
	list, err := m.proposals(ctx, `p.state='applying' AND p.job_id IS NULL AND p.updated_at<$1`, now.Add(-staleClaim))
	if err != nil {
		return
	}
	for _, p := range list {
		if p.Kind != Repository {
			// It never got its execution, so nothing was touched. One that
			// was queued after all finds the proposal open and stops.
			m.release(ctx, p, "Applying it was interrupted before it began.")
			continue
		}
		s, err := m.source(ctx, p.SourceID)
		if err != nil || m.Git == nil {
			continue
		}
		one, done := context.WithTimeout(ctx, m.limit(perSource))
		m.resume(one, s, p)
		done()
	}
}

// resume finds out what became of a merge that was interrupted. While the
// provider does not answer, the claim stays and is looked into again.
func (m *Module) resume(ctx context.Context, s Source, p Proposal) {
	st, err := m.Git.RequestStatus(ctx, s.TargetID, p.Number)
	if err != nil && st.State == "" {
		return
	}
	switch why := p.request.Landed(st.Request); {
	case why != "":
		m.tampered(ctx, s, p, why)
		m.finish(ctx, p, Broken, "Merging it was interrupted, and the request is not the one that was opened: "+why+".")
	case st.State == git.RequestMerged:
		_ = m.merged(ctx, s, p, "Merged by "+p.Actor+". Core stopped before it was recorded.")
	case st.State == git.RequestClosed:
		m.finish(ctx, p, Closed, "Closed in the Git provider, so these versions are not proposed again.")
	default:
		m.release(ctx, p, "Merging it was interrupted. The request is still open.")
	}
}

// release opens a claimed proposal again.
func (m *Module) release(ctx context.Context, p Proposal, why string) {
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='open',message=$2,updated_at=$3 WHERE id::text=$1 AND state='applying'`, p.ID, why, m.now())
	if err == nil && tag.RowsAffected() > 0 {
		m.event(ctx, p.SourceID, p.ID, "blocked", p.Title+": "+why)
	}
}

func (m *Module) due(ctx context.Context, s Source) {
	// Claimed by moving next_scan, so several replicas scan once.
	tag, err := m.DB.Exec(ctx, `UPDATE updatebot_sources SET next_scan=$2::timestamptz+make_interval(mins=>interval_minutes) WHERE id::text=$1 AND enabled AND next_scan<=$2`, s.ID, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	actor, ok := m.owner(ctx, s)
	if !ok {
		return
	}
	if _, err = m.queueScan(ctx, s, actor); err != nil {
		m.event(ctx, s.ID, "", "failed", "Could not start the scan: "+sentence(err))
	}
}

// owner is the administrator a source acts as: whoever saved it last, who
// must still be one.
func (m *Module) owner(ctx context.Context, s Source) (platform.User, bool) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, s.ownerID).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE updatebot_sources SET error='It runs as '||$2||', who is no longer an active administrator. Save it again to take it over.' WHERE id::text=$1`, s.ID, s.Owner)
		return u, false
	}
	return u, true
}

// automatic applies what a source allows, one proposal per round.
func (m *Module) automatic(ctx context.Context, s Source) {
	if !s.Policy.ApplyWindow.Contains(m.now()) {
		return
	}
	list, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state='open' AND NOT p.revert AND (p.auto_at IS NULL OR p.auto_at<=$2) ORDER BY p.created_at`, s.ID, m.now())
	if err != nil {
		return
	}
	for _, p := range list {
		if ctx.Err() != nil {
			return
		}
		why := m.refuseAutomatic(ctx, s, p)
		if why == "" && s.Kind == Repository {
			// Its checks may have changed since they were last read.
			if err = m.refresh(ctx, s, p); err != nil {
				why = "Waits: " + sentence(err)
			} else if p, err = m.proposal(ctx, p.ID); err != nil || p.State != Open {
				continue
			} else {
				why = m.refuseAutomatic(ctx, s, p)
			}
		}
		if why == "" {
			if why = m.recheck(ctx, s, p); why != "" {
				// Registries were asked, so not every round.
				_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET auto_at=$2 WHERE id::text=$1`, p.ID, m.now().Add(10*time.Minute))
			}
		}
		if why == "" {
			actor, ok := m.owner(ctx, s)
			if !ok {
				return
			}
			auto := platform.WithChangeOrigin(platform.WithAutomation(ctx, "update-bot"), platform.OriginAutomation)
			if s.Kind == Repository {
				err = m.merge(auto, s, p, actor, true)
			} else {
				_, err = m.queueApply(auto, s, p, actor, true)
			}
			if err == nil {
				return
			}
			why = sentence(err)
			if _, until, frozen := platform.FrozenChange(err); frozen {
				why = "Waits: " + why
				next := m.now().Add(10 * time.Minute)
				if until != nil && until.Before(next) {
					next = *until
				}
				_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET auto_at=$2 WHERE id::text=$1`, p.ID, next)
			}
		}
		if why != p.Message {
			_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET message=$2 WHERE id::text=$1 AND state='open'`, p.ID, why)
		}
	}
}

// recheck decides every image of a proposal again, right before it is
// applied by itself: rules, ignored images, the source and what the
// registry serves may have changed since it was written.
func (m *Module) recheck(ctx context.Context, s Source, p Proposal) string {
	settings, err := m.settings(ctx)
	if err != nil {
		return "Waits: the settings could not be read."
	}
	rules, err := m.rules(ctx)
	if err != nil {
		return "Waits: the rules could not be read."
	}
	ignores, err := m.ignores(ctx)
	if err != nil {
		return "Waits: the ignored images could not be read."
	}
	ask := m.asker(s.EnvironmentID, settings.PublicHosts)
	for _, u := range p.Updates {
		if s.Kind != Stack && !included(s, u.Path) {
			m.soon(ctx, s.ID)
			return "Waits: the source leaves out " + u.Path + " now."
		}
		img := ask.decide(ctx, s, rules, ignores, place{u.Path, imageref.Pin{Kind: u.Kind, Where: u.Where, Line: u.Line, Reference: u.From}})
		switch {
		case img.State == Failed:
			return "Waits: " + img.Message
		case img.State != Outdated:
			m.soon(ctx, s.ID)
			return strings.TrimSpace("Waits: " + u.From + " is left as it is now. " + img.Message)
		case img.Target != u.To || img.digest != u.Digest:
			m.soon(ctx, s.ID)
			return "Waits: there is a newer version of " + u.From + ", or other content for this one. It is proposed again first."
		}
	}
	return ""
}

// refuseAutomatic says why a proposal waits for a person or for later.
func (m *Module) refuseAutomatic(ctx context.Context, s Source, p Proposal) string {
	for _, u := range p.Updates {
		if !imageref.Within(u.Change, s.Policy.AutoReach) {
			return "Waits for a person: it is bigger than this source applies by itself."
		}
	}
	if s.Kind != Repository && m.Updates.HealthWindow(ctx) <= 0 {
		return "Waits for a person: the health check is off under Image Updates, so a bad version would not be rolled back."
	}
	if s.Kind == Repository {
		switch {
		case p.Tampered != "":
			return "Waits for a person: the request was changed at the provider."
		case p.Number == 0 || p.Edited:
			return "Waits for a person: its branch is not the bot's alone."
		case p.Conflict:
			return "Waits: the request conflicts with its branch."
		case p.Checks == "failed":
			return "Waits: its checks failed."
		case p.Checks == "none" && !s.Policy.AutoWithoutChecks:
			return "Waits for a person: the request has no checks."
		case p.Checks != "passed" && p.Checks != "none":
			return "Waits for its checks."
		}
	}
	if err := m.blocked(ctx, s, p); err != nil {
		return "Waits: " + sentence(err)
	}
	return ""
}

// change describes a proposal to the change calendar.
func change(s Source, p Proposal, actor platform.User) Change {
	servers, stacks := touched(s, p)
	return Change{Resource: "update-proposal:" + p.ID, Label: p.Title, Servers: servers, Stacks: stacks, Actor: actor}
}

// touched lists the Servers and Stacks a proposal changes.
func touched(s Source, p Proposal) (servers, stacks []string) {
	for _, a := range p.Evidence.Affected {
		if a.EnvironmentID != "" && !slices.Contains(servers, a.EnvironmentID) {
			servers = append(servers, a.EnvironmentID)
		}
		if a.Kind == Stack && !slices.Contains(stacks, a.ID) {
			stacks = append(stacks, a.ID)
		}
	}
	if s.EnvironmentID != "" && s.Kind != Repository && !slices.Contains(servers, s.EnvironmentID) {
		servers = append(servers, s.EnvironmentID)
	}
	return servers, stacks
}

// limit is a time limit of a round, or Patience where that is longer.
func (m *Module) limit(d time.Duration) time.Duration { return max(d, m.Patience) }
