package updatebot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/imageref"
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
	tag, err := m.DB.Exec(ctx, `UPDATE updatebot_proposals SET state='applying',actor=$2,automatic=$3,message='',updated_at=$4 WHERE id::text=$1 AND state='open'`, p.ID, actor.Username, automatic, m.now())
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
	var problem error
	if problem = m.blocked(ctx, s, p); problem != nil {
		// Nothing was touched, so it stays open for later.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='open',message=$2,updated_at=$3 WHERE id::text=$1 AND state='applying'`, p.ID, sentence(problem), m.now())
		m.event(ctx, s.ID, p.ID, "blocked", p.Title+": "+sentence(problem))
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
		return errors.New(sentence(problem) + " " + message)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET seconds=$2 WHERE id::text=$1`, p.ID, int(m.now().Sub(started).Seconds())+1)
	m.finish(ctx, p, Applied, message)
	fmt.Fprintln(out, message)
	return nil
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
	files, _, err := edited(contents{files: map[string]string{stackPath: f.Definition}}, p.Updates, back)
	if err != nil {
		return f, err
	}
	return f, m.SaveStack(ctx, f.ID, f.Version, string(files[stackPath]), platform.User{Username: actor})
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
		return "Applied, and healthy after it.", false, nil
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

// soon looks at a source, or at every one, again on the next round.
func (m *Module) soon(ctx context.Context, source string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_sources SET next_scan=LEAST(next_scan,$2::timestamptz) WHERE $1='' OR id::text=$1`, source, m.now())
}

func (m *Module) healthy(ctx context.Context, env string, before []updates.ContainerState, out io.Writer) error {
	wait := m.Updates.HealthWindow(ctx)
	fmt.Fprintf(out, "Watching health for %s.\n", wait)
	if _, problem := m.Updates.Healthy(ctx, env, before, wait); problem != "" {
		return errors.New(problem)
	}
	return nil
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
		return "Applied, and healthy after it.", false, nil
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

func (m *Module) runRollback(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	in, s, p, err := m.loadApply(ctx, raw)
	if err != nil {
		return err
	}
	if p.State != Applied || len(p.previous) == 0 {
		return errors.New("Only an applied update can be rolled back")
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

// Tick does one round of Run.
func (m *Module) Tick(ctx context.Context) {
	settings, err := m.settings(ctx)
	if err != nil {
		return
	}
	// A job that never ran or died leaves its proposal applying.
	_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals p SET state='failed',message='The execution ended before it finished. Check the Stack or container.',updated_at=$1
 FROM jobs j WHERE p.state='applying' AND j.id=p.job_id AND j.state IN ('failed','cancelled') AND p.updated_at<$1::timestamptz-interval '1 minute'`, m.now())
	sources, err := m.sources(ctx)
	if err != nil {
		return
	}
	for _, s := range sources {
		if ctx.Err() != nil {
			return
		}
		if !slices.Contains(m.Kinds, s.Kind) {
			continue
		}
		if s.Kind == Repository {
			// What was merged is watched even while the bot is off.
			if list, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state='watching'`, s.ID); err == nil {
				for _, p := range list {
					m.watch(ctx, s, p)
				}
			}
		}
		if !settings.Enabled || !s.Enabled {
			continue
		}
		if s.Kind == Repository {
			m.refreshSource(ctx, s)
		}
		if s.Policy.Auto {
			m.automatic(ctx, s)
		}
		m.due(ctx, s)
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
	list, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state='open' AND NOT p.revert ORDER BY p.created_at`, s.ID)
	if err != nil {
		return
	}
	for _, p := range list {
		why := m.refuseAutomatic(ctx, s, p)
		if why == "" {
			actor, ok := m.owner(ctx, s)
			if !ok {
				return
			}
			if s.Kind == Repository {
				err = m.merge(platform.WithAutomation(ctx, "update-bot"), s, p, actor.Username, true)
			} else {
				_, err = m.queueApply(platform.WithAutomation(ctx, "update-bot"), s, p, actor, true)
			}
			if err == nil {
				return
			}
			why = sentence(err)
		}
		if why != p.Message {
			_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET message=$2 WHERE id::text=$1 AND state='open'`, p.ID, why)
		}
	}
}

// refuseAutomatic says why a proposal waits for a person or for later.
func (m *Module) refuseAutomatic(ctx context.Context, s Source, p Proposal) string {
	for _, u := range p.Updates {
		if !imageref.Within(u.Change, s.Policy.AutoReach) {
			return "Waits for a person: it is bigger than this source applies by itself."
		}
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
	if m.Frozen != nil {
		servers, stacks := touched(s, p)
		actor := platform.User{ID: s.ownerID, Username: s.Owner, Role: "admin"}
		why, err := m.Frozen(platform.WithChangeOrigin(ctx, platform.OriginAutomation), servers, stacks, actor)
		if err != nil {
			return "Waits: the change calendar could not be read."
		}
		if why != "" {
			return "Waits: " + why
		}
	}
	return ""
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
