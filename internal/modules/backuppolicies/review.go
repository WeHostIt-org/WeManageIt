package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
)

var errNoAgents = errors.New("Server agents are unavailable")

// PolicyReview is the body of a policy review: the policy as it would be
// saved, and the saved policy it changes.
type PolicyReview struct {
	PolicyInput
	ID string `json:"id"`
}

// review answers with what saving a backup policy would do: what it backs
// up, where to, what it runs on the Server and what it forgets. It asks the
// Server which sources it can read and opens the repositories without
// changing them; nothing is saved or backed up.
func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PolicyReview
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	repositories, err := m.checkInput(ctx, &in.PolicyInput)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	server, _ := m.agentServer(ctx, in.EnvironmentID)
	out := platform.Review{Action: "Save Policy"}
	var before *Policy
	if in.ID != "" {
		p, _, err := m.Get(ctx, in.ID)
		if err != nil {
			platform.Error(w, 404, "Backup policy not found")
			return
		}
		before = &p
	}
	out.Fact("Policy", in.Name)
	out.Fact("Server", server)
	switch {
	case in.Schedule == "":
		out.Fact("Schedule", "Only when started by hand")
	default:
		out.Fact("Schedule", in.Schedule+" ("+in.Timezone+")")
		if next, err := schedules.Next(in.Schedule, in.Timezone, m.now()); err == nil && in.Enabled {
			out.Fact("Next run", next.UTC().Format("2006-01-02 15:04")+" UTC")
		}
	}
	out.Fact("Keeps", retentionText(in.Retention))

	if before != nil && before.Version != in.Version {
		out.Check("Unchanged since you opened it", platform.CheckUnmet, "This backup policy changed; reload it")
	}
	var taken bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_policies WHERE name=$1 AND id::text<>$2)`, in.Name, in.ID).Scan(&taken) == nil && taken {
		out.Check("Name is free", platform.CheckUnmet, "Another backup policy already uses this name")
	} else {
		out.Check("Name is free", platform.CheckMet, "")
	}
	m.reviewSources(ctx, &out, server, in.PolicyInput)
	m.reviewRepositories(ctx, &out, in.EnvironmentID, server, repositories)

	commands := []string{}
	for _, h := range in.Hooks {
		commands = append(commands, h.Name)
		detail := "Runs before the backup"
		switch h.Phase {
		case "post":
			detail = "Runs after the backup"
		case "check":
			detail = "Runs after a test restore"
		}
		out.Change(platform.ReviewChange{Name: h.Name, Kind: "Hook", Effect: "start", Detail: detail + ", on every run", Where: server})
	}
	if len(commands) > 0 {
		out.Effect("Hooks run commands on " + server)
	}
	stops := []string{}
	for _, s := range in.Sources {
		if s.Consistency == "stop" || s.Consistency == "pause" {
			stops = append(stops, firstOf(s.Container, s.Name))
		}
	}
	if len(stops) > 0 {
		out.Effect("Containers stop or pause while they are copied: " + strings.Join(stops, ", "))
	}
	if in.Retention != nil {
		text := "Each run forgets snapshots outside what the policy keeps"
		if in.Retention.Prune {
			text += " and deletes their data"
		}
		out.Effect(text)
	} else {
		out.Effect("Nothing is ever forgotten; repositories grow until you set what to keep")
	}
	if len(in.Env) > 0 {
		names := []string{}
		for k := range in.Env {
			names = append(names, k)
		}
		slices.Sort(names)
		out.Uses("Variables", strings.Join(names, ", "), "Sealed in WeManageIt; passed to the policy's hooks and commands on "+server)
	}
	out.Uses("Permission", "Administrator", "Backup policies")
	if !in.Enabled {
		out.Effect("The policy is off: its schedule does not run")
	}
	platform.SendReview(w, out)
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func retentionText(r *agentprotocol.BackupRetention) string {
	if r == nil {
		return "Every snapshot"
	}
	parts := []string{}
	for _, p := range []struct {
		n    int
		word string
	}{{r.Last, "last"}, {r.Hourly, "hourly"}, {r.Daily, "daily"}, {r.Weekly, "weekly"}, {r.Monthly, "monthly"}, {r.Yearly, "yearly"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.word))
		}
	}
	return strings.Join(parts, ", ")
}

// reviewSources asks the Server which of the policy's sources it can read
// now.
func (m *Module) reviewSources(ctx context.Context, out *platform.Review, server string, in PolicyInput) {
	items, err := m.resolve(ctx, in.EnvironmentID, server, in.Sources, in.Excludes)
	if err != nil {
		out.Check("Sources can be read", platform.CheckWarning, "The Server did not answer: "+err.Error())
		for _, s := range in.Sources {
			out.Change(platform.ReviewChange{Name: s.Name, Kind: "Source", Effect: "change", Detail: "Backed up on every run", Where: server})
		}
		return
	}
	missed := 0
	for _, it := range items {
		c := platform.ReviewChange{Name: it.Target, Kind: "Source", Effect: "change", Detail: "Backed up as " + it.Source, Where: server}
		if !it.Protected {
			missed++
			c.Effect, c.Detail = "skip", "Not backed up: "+it.Reason
		}
		out.Change(c)
	}
	if missed > 0 {
		out.Check("Sources can be read", platform.CheckWarning, fmt.Sprintf("%d of %d are not backed up", missed, len(items)))
	} else {
		out.Check("Sources can be read", platform.CheckMet, "")
	}
}

// reviewRepositories opens the repositories from the Server, without
// recording the result.
func (m *Module) reviewRepositories(ctx context.Context, out *platform.Review, environmentID, server string, repositories []string) {
	names := []string{}
	dests := []agentprotocol.BackupDestination{}
	for _, id := range repositories {
		dest, enabled, err := m.destination(ctx, id)
		if err != nil {
			out.Check("Repositories open", platform.CheckUnmet, err.Error())
			return
		}
		scope := "Its stored password and account open it from " + server
		if !enabled {
			scope = "Off: runs leave it out"
			out.Check("Repository "+dest.Name, platform.CheckWarning, "This repository is off, so nothing is saved to it")
		} else {
			dests = append(dests, dest)
		}
		names = append(names, dest.Name)
		out.Uses("Repository", dest.Name, scope)
	}
	out.Fact("Saves to", strings.Join(names, ", "))
	if len(dests) == 0 {
		return
	}
	checks, err := m.check(ctx, environmentID, dests)
	if err != nil {
		out.Check("Repositories open", platform.CheckWarning, "They were not tested: "+err.Error())
		return
	}
	for _, c := range checks {
		label := "Repository " + c.Name + " opens"
		switch c.State {
		case "wrong-password":
			out.Check(label, platform.CheckUnmet, "Its password does not open it")
		case "unreachable":
			out.Check(label, platform.CheckUnmet, "It cannot be reached from "+server+": "+c.Message)
		case "uninitialized":
			out.Check(label, platform.CheckMet, "It is empty; the first backup creates it")
		default:
			out.Check(label, platform.CheckMet, "")
		}
	}
}

// resolve asks a Server which of these sources it can back up now.
func (m *Module) resolve(ctx context.Context, environmentID, server string, sources []Source, excludes []string) ([]agentprotocol.BackupItem, error) {
	if m.Agent == nil {
		return nil, errNoAgents
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := m.agent(ctx, environmentID, "resolve", agentprotocol.Backup{Name: "preview", Host: server, Sources: toAgent(sources), Excludes: excludes}, &out); err != nil {
		return nil, err
	}
	items := []agentprotocol.BackupItem{}
	if json.Unmarshal(out.Bytes(), &items) != nil {
		return nil, errors.New("The server's agent sent an invalid answer; upgrade it")
	}
	return items, nil
}
