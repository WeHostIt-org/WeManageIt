package updatebot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// evidence collects what a reviewer needs. Anything that cannot be found
// out is left empty and shown as unknown, never as fine.
func (m *Module) evidence(ctx context.Context, s Source, c contents, list []Update) Evidence {
	e := Evidence{Findings: []Finding{}, Affected: []Affected{}, Monitors: []Link{}}
	notes := false
	if set, err := m.settings(ctx); err == nil {
		notes = set.ReleaseNotes
	}
	seen := map[string]bool{}
	for _, u := range list {
		if seen[u.From+" "+u.To] {
			continue
		}
		seen[u.From+" "+u.To] = true
		f := Finding{From: u.From, To: u.To, Digest: u.Digest}
		name, _, was := imageref.Split(u.From)
		next := u.Digest
		if m.Vulnerabilities != nil {
			if n, ok := m.Vulnerabilities(ctx, name, orReference(was, u.From)); ok {
				f.Before = &n
			}
			n, ok := m.Vulnerabilities(ctx, name, orReference(next, u.To))
			if ok {
				f.After = &n
			}
		}
		if m.Annotations != nil {
			_, tag, _ := imageref.Split(u.To)
			if a, err := m.Annotations(ctx, s.EnvironmentID, imageref.Join(name, tag, "")); err == nil {
				f.Source = sourceLink(a["org.opencontainers.image.source"])
				if notes && f.Source != "" && m.notes != nil {
					f.Notes = m.notes.read(ctx, f.Source, u.To, m.now())
				}
			}
		}
		if m.Policy != nil && s.EnvironmentID != "" {
			if err := m.Policy(ctx, s.EnvironmentID, u.Where, u.To); err != nil {
				f.Policy = sentence(err)
			}
		}
		e.Findings = append(e.Findings, f)
	}
	switch s.Kind {
	case Repository:
		paths := []string{}
		for _, u := range list {
			if !slices.Contains(paths, u.Path) {
				paths = append(paths, u.Path)
			}
		}
		if m.Affected != nil {
			if a, err := m.Affected(ctx, s.TargetID, s.Branch, paths); err == nil && a != nil {
				e.Affected = a
			}
		}
		e.Rollback = "Revert the merge commit in the Git provider, or use Propose Revert in WeManageIt."
	case Stack:
		e.Affected = []Affected{{Kind: Stack, ID: c.stack.ID, Name: c.stack.Name, EnvironmentID: c.stack.EnvironmentID}}
		e.Rollback = "WeManageIt puts the previous images and Compose file back when the Stack is not healthy, and Roll Back does it later."
	case Server:
		for _, u := range list {
			e.Affected = append(e.Affected, Affected{Kind: "container", ID: u.Path, Name: u.Path, EnvironmentID: s.TargetID})
		}
		e.Rollback = "WeManageIt recreates the container with its previous image when it is not healthy, and Roll Back does it later."
	}
	after, _, editErr := edited(c, list, false)
	read := func(path string) (string, bool) {
		if b, ok := after[path]; ok {
			return string(b), true
		}
		s, ok := c.files[path]
		return s, ok
	}
	for i, a := range e.Affected {
		if m.Owner != nil {
			e.Affected[i].OwnerID, e.Affected[i].Owner = m.Owner(ctx, a)
		}
		if m.Readiness != nil {
			e.Affected[i].Readiness = m.Readiness(ctx, a)
		}
		if m.Rules != nil && a.Kind == Stack && editErr == nil {
			e.Affected[i].Rules = m.Rules(ctx, a, read)
		}
		id := a.ID
		if a.Kind == "container" {
			id = a.EnvironmentID + "/" + a.Name
		}
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE resource_kind=$1 AND resource_id=$2 AND resolved_at IS NULL`, a.Kind, id).Scan(&e.Affected[i].Alerts)
		if a.Kind == Stack && m.Policy != nil {
			for j, f := range e.Findings {
				if err := m.Policy(ctx, a.EnvironmentID, a.Name, f.To); err != nil && f.Policy == "" {
					e.Findings[j].Policy = sentence(err)
				}
			}
		}
	}
	if m.Monitors != nil && len(e.Affected) > 0 {
		if l, err := m.Monitors(ctx, e.Affected); err == nil && l != nil {
			e.Monitors = l
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(round(percentile_cont(0.5) WITHIN GROUP (ORDER BY seconds)),0)::int FROM (SELECT seconds FROM updatebot_proposals
 WHERE source_id::text=$1 AND state='applied' AND seconds>0 ORDER BY applied_at DESC LIMIT 10) x`, s.ID).Scan(&e.DowntimeSeconds)
	return e
}

func (n *Counts) text() string {
	if n == nil {
		return "Not scanned"
	}
	return fmt.Sprintf("%d critical, %d high, %d medium, %d low", n.Critical, n.High, n.Medium, n.Low)
}

// code quotes a value for Markdown, also in a table: a backtick would end
// the quote, and a pipe the cell, even inside a quote. A backslash would
// undo the escape of a pipe after it.
func code(s string) string {
	return "`" + strings.NewReplacer("`", "'", "\\", "/", "|", "\\|").Replace(oneLine(s)) + "`"
}

// plain keeps a name a person chose from being read as Markdown, HTML, a
// mention or a quick action.
func plain(s string) string {
	r := []rune{}
	for _, c := range oneLine(s) {
		if strings.ContainsRune("\\`*_{}[]()<>#+!|@~/$", c) {
			r = append(r, '\\')
		}
		r = append(r, c)
	}
	return string(r)
}

// reviewers are the source's, and those of the teams that own what the
// update restarts.
func reviewers(p Policy, e Evidence) []string {
	out := slices.Clone(p.Reviewers)
	for _, o := range p.OwnerReviewers {
		if !slices.ContainsFunc(e.Affected, func(a Affected) bool { return a.OwnerID == o.GroupID }) {
			continue
		}
		for _, r := range o.Reviewers {
			if !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, r) }) {
				out = append(out, r)
			}
		}
	}
	return out
}

var ruleModes = map[string]string{"block": "Refused by a deploy policy", "approve": "Needs approval by a deploy policy", "warn": "Deploy policy warning"}

// describe writes a request's text.
func describe(s Source, w wanted, e Evidence, revert bool) string {
	b := &strings.Builder{}
	if revert {
		b.WriteString("This puts back the versions an update replaced, because a Stack was not healthy after it.\n\n")
	}
	b.WriteString("| Image | From | To | Change | File |\n| --- | --- | --- | --- | --- |\n")
	for i, u := range w.updates {
		if i == 50 {
			fmt.Fprintf(b, "\nAnd %d more.\n", len(w.updates)-i)
			break
		}
		name, from, was := imageref.Split(u.From)
		_, to, next := imageref.Split(u.To)
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s (%s) |\n", code(name), code(short(from, was)), code(short(to, next)), u.Change, code(u.Path), code(u.Where))
	}
	b.WriteString("\n## Evidence\n\n")
	for i, f := range e.Findings {
		if i == 50 {
			break
		}
		name, to, _ := imageref.Split(f.To)
		fmt.Fprintf(b, "- %s\n  - Known vulnerabilities now: %s. After: %s.\n", code(imageref.Join(name, to, "")), f.Before.text(), f.After.text())
		if f.Digest != "" {
			fmt.Fprintf(b, "  - Content looked up for this proposal: %s\n", code(f.Digest))
		}
		if f.Source != "" {
			fmt.Fprintf(b, "  - Source and release notes: <%s>\n", f.Source)
		}
		if f.Policy != "" {
			fmt.Fprintf(b, "  - A policy refuses this image: %s\n", plain(f.Policy))
		}
	}
	b.WriteString("\n## Effect\n\n")
	if len(e.Affected) == 0 {
		b.WriteString("- No Stack in WeManageIt deploys from these files.\n")
	}
	for i, a := range e.Affected {
		if i == 50 {
			break
		}
		state := "no open alerts"
		if a.Alerts > 0 {
			state = fmt.Sprintf("%d open alert(s) now", a.Alerts)
		}
		if a.Owner != "" {
			state += ", owned by " + plain(a.Owner)
		}
		fmt.Fprintf(b, "- %s restarts: %s\n", plain(a.Name), state)
		for _, r := range a.Rules[:min(len(a.Rules), 10)] {
			fmt.Fprintf(b, "  - %s: %s\n", ruleModes[r.Mode], plain(r.Message))
		}
		if len(a.Rules) > 10 {
			fmt.Fprintf(b, "  - And %d more from deploy policies.\n", len(a.Rules)-10)
		}
		for _, r := range a.Readiness {
			level := "below the lowest level"
			if r.Level != "" {
				level = plain(r.Level)
			}
			fmt.Fprintf(b, "  - Readiness of %s: %s (%d%%)\n", plain(r.Service), level, r.Score)
		}
	}
	if len(e.Monitors) > 0 {
		names := []string{}
		for _, l := range e.Monitors[:min(len(e.Monitors), 20)] {
			names = append(names, plain(l.Name))
		}
		fmt.Fprintf(b, "- Watched by: %s\n", strings.Join(names, ", "))
	}
	if e.DowntimeSeconds > 0 {
		fmt.Fprintf(b, "- Expected interruption: about %s, as the last updates took.\n", time.Duration(e.DowntimeSeconds)*time.Second)
	} else {
		b.WriteString("- Expected interruption: unknown. Each container restarts once.\n")
	}
	head := "\n## Release Notes\n"
	for i, f := range e.Findings {
		if f.Notes == nil || i == 5 {
			continue
		}
		name, _, _ := imageref.Split(f.To)
		fmt.Fprintf(b, "%s\n%s %s, from <%s>:\n\n%s", head, code(name), code(f.Notes.Version), f.Notes.URL, fenced(f.Notes.Text))
		if f.Notes.Cut {
			b.WriteString("\nThere is more on that page.\n")
		}
		head = ""
	}
	fmt.Fprintf(b, "\n## Going Back\n\n%s\n\nWeManageIt keeps this branch up to date until someone else commits to it. Close the request to leave these versions out.\n", e.Rollback)
	return b.String()
}

func short(tag, digest string) string {
	if digest == "" {
		return tag
	}
	return strings.TrimPrefix(tag+"@"+digest[:min(len(digest), 19)], "@")
}

// oldest is when the first of the updates was seen as available.
func (m *Module) oldest(ctx context.Context, s Source, list []Update) *time.Time {
	var at *time.Time
	for _, u := range list {
		var t *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT since FROM updatebot_images WHERE source_id::text=$1 AND path=$2 AND place=$3 AND reference=$4`, s.ID, u.Path, u.Where, u.From).Scan(&t)
		if t != nil && (at == nil || t.Before(*at)) {
			at = t
		}
	}
	return at
}

func (m *Module) attach(ctx context.Context, s Source, id string, list []Update) {
	_, _ = m.DB.Exec(ctx, `UPDATE updatebot_images SET proposal_id=NULL WHERE proposal_id::text=$1`, id)
	for _, u := range list {
		_, _ = m.DB.Exec(ctx, `UPDATE updatebot_images SET proposal_id=$5 WHERE source_id::text=$1 AND path=$2 AND place=$3 AND reference=$4`, s.ID, u.Path, u.Where, u.From, id)
	}
}

// propose opens a new proposal.
func (m *Module) propose(ctx context.Context, s Source, c contents, w wanted, out io.Writer) error {
	p, err := m.insert(ctx, s, c, w, "")
	if err != nil {
		return err
	}
	if s.Kind == Repository {
		if err = m.push(ctx, s, c, w, p, false); err != nil {
			return err
		}
		p, _ = m.proposal(ctx, p.ID)
	}
	fmt.Fprintf(out, "Proposed %q. %s\n", p.Title, p.URL)
	m.event(ctx, s.ID, p.ID, "opened", "Proposed "+p.Title)
	m.notify(ctx, "opened", p, fmt.Sprintf("%d image(s) in %s, %s.", len(p.Updates), s.Name, p.Change))
	return nil
}

func (m *Module) insert(ctx context.Context, s Source, c contents, w wanted, revertOf string) (Proposal, error) {
	id := platform.ID()
	title := oneLine(fill(s.Policy.Title, s, w, ""))
	if revertOf != "" {
		title = "Revert: " + revertOf
	}
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	e := m.evidence(ctx, s, c, w.updates)
	now := m.now()
	_, err := m.DB.Exec(ctx, `INSERT INTO updatebot_proposals(id,source_id,key,signature,title,state,change,updates,evidence,revert,since,created_at,updated_at)
 VALUES($1,$2,$3,$4,$5,'open',$6,$7,$8,$9,$10,$11,$11)`, id, s.ID, w.key, w.signature(), title, w.change, jsonOf(w.updates), jsonOf(e), revertOf != "", m.oldest(ctx, s, w.updates), now)
	if err != nil {
		return Proposal{}, err
	}
	if revertOf == "" {
		m.attach(ctx, s, id, w.updates)
	}
	return m.proposal(ctx, id)
}

// push puts a proposal's files on its branch and opens or updates its
// request.
func (m *Module) push(ctx context.Context, s Source, c contents, w wanted, p Proposal, back bool) error {
	files, hashes, err := edited(c, w.updates, false)
	if err == nil {
		branch := branchFor(s, w.key)
		// The last commit the bot put on this branch, from this proposal or
		// an earlier one: only that may be replaced.
		var last string
		_ = m.DB.QueryRow(ctx, `SELECT commit FROM updatebot_proposals WHERE source_id::text=$1 AND branch=$2 AND commit<>'' ORDER BY updated_at DESC LIMIT 1`, s.ID, branch).Scan(&last)
		message := fill(s.Policy.Message, s, w, p.Title)
		if back {
			message = p.Title
		}
		var change git.Change
		var request git.Request
		change, request, err = m.Git.ProposeUpdate(ctx, s.TargetID, git.Proposal{Branch: branch, Base: s.Branch, Replaces: last, Files: files, Message: message, Title: p.Title,
			Description: describe(s, w, p.Evidence, back), Labels: s.Policy.Labels, Reviewers: reviewers(s.Policy, p.Evidence), Number: p.Number})
		if err == nil {
			if p.Number > 0 {
				request = p.request // An open request keeps where it leads.
			}
			_, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET branch=$2,commit=$3,base=$4,files=$5,number=$6,url=CASE WHEN $7<>'' THEN $7 ELSE url END,message=$8,checks='',conflict=false,updated_at=$9,request=$10 WHERE id::text=$1`,
				p.ID, branch, change.Commit, c.base, jsonOf(hashes), request.Number, change.URL, change.Note, m.now(), jsonOf(request))
			m.audit(ctx, s, p, "update-bot.push", "success", map[string]any{"request": request.Number, "branch": branch, "commit": change.Commit, "target": s.base, "revert": back})
			return err
		}
	}
	// Kept open without a commit, so the next scan tries again.
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET message=$2,updated_at=$3 WHERE id::text=$1`, p.ID, sentence(err), m.now())
	m.event(ctx, s.ID, p.ID, "failed", "Could not propose "+p.Title+": "+sentence(err))
	return err
}

// rewrite makes an open proposal say what the images call for now.
func (m *Module) rewrite(ctx context.Context, s Source, c contents, w wanted, p Proposal) error {
	if p.Edited || p.Tampered != "" {
		return nil // Someone else works on its branch or request.
	}
	changed := p.signature == w.signature() && moved(p.Updates, w.updates)
	title := oneLine(fill(s.Policy.Title, s, w, ""))
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	e := m.evidence(ctx, s, c, w.updates)
	if _, err := m.DB.Exec(ctx, `UPDATE updatebot_proposals SET title=$2,signature=$3,change=$4,updates=$5,evidence=$6,message='',updated_at=$7 WHERE id::text=$1 AND state='open'`,
		p.ID, title, w.signature(), w.change, jsonOf(w.updates), jsonOf(e), m.now()); err != nil {
		return err
	}
	m.attach(ctx, s, p.ID, w.updates)
	p, err := m.proposal(ctx, p.ID)
	if err != nil {
		return err
	}
	if s.Kind == Repository {
		if err = m.push(ctx, s, c, w, p, false); err != nil {
			return err
		}
	}
	if changed {
		m.event(ctx, s.ID, p.ID, "changed", p.Title+": the registry serves other content for the same version, so it needs a new review")
	}
	m.event(ctx, s.ID, p.ID, "updated", "Updated "+p.Title)
	return nil
}

// supersede closes a proposal nothing is left of, with its request while
// the branch is still the bot's.
func (m *Module) supersede(ctx context.Context, p Proposal, why string) {
	if p.Kind == Repository && p.Number > 0 && !p.Edited && p.Tampered == "" && m.Git != nil {
		var repo string
		_ = m.DB.QueryRow(ctx, `SELECT repository_id::text FROM updatebot_sources WHERE id::text=$1`, p.SourceID).Scan(&repo)
		if err := m.Git.CloseRequest(ctx, repo, p.Number); err != nil {
			why += " Its request could not be closed: " + sentence(err)
		}
	}
	m.finish(ctx, p, Superseded, why)
}

// finish ends a proposal.
func (m *Module) finish(ctx context.Context, p Proposal, state, message string) {
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state=$2,message=$3,updated_at=$4,watch_until=NULL,applied_at=CASE WHEN $2='applied' THEN COALESCE(applied_at,$4) ELSE applied_at END
 WHERE id::text=$1 AND state IN ('open','applying','watching')`, p.ID, state, message, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_images SET proposal_id=NULL WHERE proposal_id::text=$1`, p.ID)
	m.event(ctx, p.SourceID, p.ID, state, p.Title+": "+message)
	switch state {
	case Applied:
		m.notify(ctx, "applied", p, message)
	case Broken, RolledBack:
		m.notify(ctx, "failed", p, message)
	}
}

func (m *Module) notify(ctx context.Context, event string, p Proposal, message string) {
	if m.Notify == nil {
		return
	}
	if s, err := m.settings(ctx); err != nil || !s.Notify {
		return
	}
	m.Notify(context.WithoutCancel(ctx), Notice{Event: event, ProposalID: p.ID, Source: p.Source, Title: p.Title, Message: message, URL: p.URL})
}

// ---- requests at the provider -------------------------------------------------

// refreshSource reads a source's open requests: those that are due, or all
// of them before a scan. A provider that asks to be left alone is.
func (m *Module) refreshSource(ctx context.Context, s Source, all bool) {
	list, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state='open' AND p.number>0 AND ($2 OR p.refresh_at IS NULL OR p.refresh_at<=$3) ORDER BY p.refresh_at NULLS FIRST,p.id`, s.ID, all, m.now())
	if err != nil {
		return
	}
	for _, p := range list {
		if ctx.Err() != nil {
			return
		}
		var limited *git.LimitedError
		if err := m.refresh(ctx, s, p); errors.As(err, &limited) {
			return
		}
	}
}

// again says when a request is read next: after the set interval, twice as
// long after each failure in a row up to six hours, or when the provider
// allows it.
func again(now time.Time, every time.Duration, failures int, err error) time.Time {
	var limited *git.LimitedError
	if errors.As(err, &limited) && limited.Until.After(now.Add(every)) {
		return limited.Until
	}
	for range min(failures, 12) {
		every *= 2
	}
	return now.Add(max(min(every, 6*time.Hour), time.Minute))
}

// refresh reads a request and carries on with what happened to it.
func (m *Module) refresh(ctx context.Context, s Source, p Proposal) error {
	st, err := m.Git.RequestStatus(ctx, s.TargetID, p.Number)
	failures := 0
	if err != nil {
		failures = p.failures + 1
	}
	every := 5 * time.Minute
	if set, e := m.settings(ctx); e == nil {
		every = time.Duration(set.RefreshMinutes) * time.Minute
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET refresh_at=$2,refresh_failures=$3 WHERE id::text=$1`, p.ID, again(m.now(), every, failures, err), failures)
	if err != nil && st.State == "" {
		_, _ = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET message=$2 WHERE id::text=$1 AND state='open'`, p.ID, sentence(err))
		return err
	}
	switch st.State {
	case git.RequestMerged:
		if why := p.request.Landed(st.Request); why != "" {
			m.tampered(ctx, s, p, why)
			m.finish(ctx, p, Closed, "Merged in the Git provider, but not where it was opened for: "+why+".")
			return nil
		}
		return m.merged(ctx, s, p, "Merged in the Git provider.")
	case git.RequestClosed:
		m.finish(ctx, p, Closed, "Closed in the Git provider, so these versions are not proposed again.")
		return nil
	}
	if why := p.request.Differs(st.Request); why != "" {
		m.tampered(ctx, s, p, why)
		return nil
	}
	taken := st.Commit != p.Commit
	if taken && !p.Edited {
		m.event(ctx, s.ID, p.ID, "edited", "Someone else committed to "+p.Branch+", so the bot leaves it alone")
	}
	_, err = m.DB.Exec(ctx, `UPDATE updatebot_proposals SET checks=$2,edited=$3,conflict=$4 WHERE id::text=$1 AND state='open'`, p.ID, st.Checks, taken, st.Conflict)
	if err == nil && st.Conflict && !p.Conflict && !taken && s.Policy.AutoRebase {
		_, _ = m.DB.Exec(ctx, `UPDATE updatebot_sources SET next_scan=$2 WHERE id::text=$1`, s.ID, m.now())
	}
	return err
}

// tampered marks a proposal whose request is not the one the bot opened:
// it is never merged from here again, and people are told once.
func (m *Module) tampered(ctx context.Context, s Source, p Proposal, why string) {
	message := "The request was changed at the provider: " + why + ". Check who changed it, and close or merge it there."
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET tampered=$2,message=$3,updated_at=$4 WHERE id::text=$1 AND tampered=''`, p.ID, why, message, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	m.event(ctx, s.ID, p.ID, "tampered", p.Title+": "+message)
	m.audit(ctx, s, p, "update-bot.request.changed", "refused", map[string]any{"reason": why})
	m.notify(ctx, "tampered", p, message)
}

// merged starts watching what a merge deploys.
func (m *Module) merged(ctx context.Context, s Source, p Proposal, message string) error {
	if len(p.Evidence.Affected) == 0 {
		m.finish(ctx, p, Applied, message)
		return nil
	}
	now := m.now()
	_, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='watching',message=$2,applied_at=$3,watch_until=$4,baseline=$5,updated_at=$3 WHERE id::text=$1 AND state IN ('open','applying')`,
		p.ID, message+" Watching the Stacks it deploys.", now, now.Add(time.Duration(s.Policy.WatchMinutes)*time.Minute), m.unhealthy(ctx, p))
	m.event(ctx, s.ID, p.ID, "merged", p.Title+": "+message)
	return err
}

// unhealthy lists the containers of a proposal's Stacks that are not well.
func (m *Module) unhealthy(ctx context.Context, p Proposal) []string {
	out := []string{}
	for _, a := range p.Evidence.Affected {
		if a.Kind != Stack || m.Updates == nil {
			continue
		}
		names, err := m.members(ctx, a.EnvironmentID, a.Name, nil)
		if err != nil {
			continue
		}
		states, err := m.Updates.States(ctx, a.EnvironmentID, names)
		if err != nil {
			continue
		}
		for _, c := range states {
			if c.Health == "unhealthy" || (!c.Running && c.Health != "missing") {
				out = append(out, a.Name+"/"+c.Name)
			}
		}
	}
	return out
}

// watch judges a merged proposal: new trouble fails it, and proposes the
// way back when the source asks for that; a quiet window keeps it.
func (m *Module) watch(ctx context.Context, s Source, p Proposal) {
	bad := []string{}
	for _, n := range m.unhealthy(ctx, p) {
		if !slices.Contains(p.baseline, n) {
			bad = append(bad, n)
		}
	}
	if len(bad) == 0 {
		if p.watchUntil != nil && !m.now().Before(*p.watchUntil) {
			m.finish(ctx, p, Applied, fmt.Sprintf("Merged, and healthy for %d minutes.", s.Policy.WatchMinutes))
		}
		return
	}
	message := "After the merge these are not healthy: " + strings.Join(bad, ", ") + "."
	if s.Policy.RevertOnFailure && !p.Revert {
		// There is one try at this, so it does not share the short time a
		// round has for the source.
		long, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		url, err := m.revert(long, s, p)
		done()
		if err != nil {
			message += " The revert could not be proposed: " + sentence(err)
		} else {
			message += " A revert waits for review: " + url
		}
	}
	m.finish(ctx, p, Broken, message)
}

// revert proposes the versions a merged proposal replaced. It is never
// merged automatically.
func (m *Module) revert(ctx context.Context, s Source, p Proposal) (string, error) {
	if m.Git == nil {
		return "", errors.New("This edition has no Git repositories")
	}
	c, err := m.read(ctx, s)
	if err != nil {
		return "", err
	}
	w := wanted{key: "revert:" + p.ID, change: p.Change}
	for _, u := range p.Updates {
		w.updates = append(w.updates, Update{Path: u.Path, Where: u.Where, Kind: u.Kind, From: u.To, To: u.From, Change: u.Change, Line: u.Line})
	}
	if _, _, err = edited(c, w.updates, false); err != nil {
		return "", err
	}
	r, err := m.insert(ctx, s, c, w, p.Title)
	if err != nil {
		return "", err
	}
	if err = m.push(ctx, s, c, w, r, true); err != nil {
		m.finish(ctx, r, Closed, sentence(err))
		return "", err
	}
	r, err = m.proposal(ctx, r.ID)
	m.event(ctx, s.ID, r.ID, "opened", "Proposed "+r.Title)
	return r.URL, err
}

// merge merges a request at the commit the bot wrote.
func (m *Module) merge(ctx context.Context, s Source, p Proposal, by platform.User, automatic bool) error {
	actor := by.Username
	if err := m.owned(ctx, s); err != nil {
		return err
	}
	if p.Number == 0 || p.Commit == "" {
		return errors.New("This proposal has no open request; merge its branch in the Git provider")
	}
	if p.Edited {
		return errors.New("Someone else committed to this branch; review and merge it in the Git provider")
	}
	if p.Tampered != "" {
		return errors.New("The request was changed at the provider: " + p.Tampered + ". It is not merged from here")
	}
	if p.request.Target != s.base {
		return errors.New("The source follows another branch than this request merges into; look for updates again")
	}
	if m.Decide != nil {
		if err := m.Decide(ctx, change(s, p, by)); err != nil {
			return err
		}
	}
	// Claimed first, so two people, or a person and the bot, merge once.
	tag, err := m.DB.Exec(ctx, `UPDATE updatebot_proposals SET state='applying',actor=$2,automatic=$3,job_id=NULL,updated_at=$4 WHERE id::text=$1 AND state='open'`, p.ID, actor, automatic, m.now())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("This proposal is no longer open")
	}
	done, err := m.Git.Merge(ctx, s.TargetID, p.request, p.Commit)
	if errors.Is(err, git.ErrRequestChanged) {
		m.tampered(ctx, s, p, err.Error()[strings.LastIndex(err.Error(), ": ")+2:])
		if done {
			m.finish(ctx, p, Broken, sentence(err)+" Check the branch it went to.")
			return err
		}
	}
	if automatic {
		outcome := "success"
		if err != nil {
			outcome = "failure"
		}
		m.audit(ctx, s, p, "update-bot.merge.automatic", outcome, nil)
	}
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_proposals SET state='open',message=$2,updated_at=$3 WHERE id::text=$1 AND state='applying'`, p.ID, "Not merged: "+sentence(err), m.now())
		return err
	}
	p.State = Applying
	return m.merged(ctx, s, p, "Merged by "+actor+".")
}
