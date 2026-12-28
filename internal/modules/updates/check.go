package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

var (
	containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	serviceName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	imageID       = regexp.MustCompile(`^(sha256:)?[a-f0-9]{12,64}$`)
)

// MaxImages bounds the references checked per environment and run.
const MaxImages = 100

// container is a container using an image reference.
type container struct {
	Name, ImageID, Project, Service string
}

// outdated is an image reference with a newer registry digest, and the
// containers still running the old one.
type outdated struct {
	Image, Remote string
	Containers    []container
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }

// execute runs a check: every reference containers use is compared with its
// registry, changes are recorded and notified, and automatic updates queued.
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var c Check
	if json.Unmarshal(raw, &c) != nil {
		return errors.New("Invalid image update check")
	}
	if c.EnvironmentIDs == nil {
		c.EnvironmentIDs = []string{}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE kind<>'kubernetes' AND (cardinality($1::text[])=0 OR id::text=ANY($1)) ORDER BY name`, c.EnvironmentIDs)
	if err != nil {
		return err
	}
	type environment struct{ id, name string }
	var envs []environment
	for rows.Next() {
		var e environment
		if rows.Scan(&e.id, &e.name) == nil {
			envs = append(envs, e)
		}
	}
	rows.Close()
	if len(envs) == 0 {
		fmt.Fprintln(out, "No Docker environments to check.")
		return nil
	}
	var found []Status
	failed, available, queued := 0, 0, 0
	for _, e := range envs {
		updates, fresh, err := m.scan(ctx, e.id, e.name, out, true)
		if err != nil {
			failed++
			fmt.Fprintf(out, "%s: could not check: %v\n", e.name, err)
			continue
		}
		found = append(found, fresh...)
		available += len(updates)
		if c.Apply && len(updates) > 0 {
			queued += m.applyPolicies(ctx, e.id, e.name, updates, out)
		}
	}
	m.notify(ctx, found, out)
	if len(c.EnvironmentIDs) == 0 {
		_, _ = m.DB.Exec(ctx, `UPDATE image_update_settings SET last_run=$1`, m.now())
	}
	fmt.Fprintf(out, "Checked %d environment(s): %d image(s) with updates, %d newly found, %d automatic update(s) queued.\n", len(envs)-failed, available, len(found), queued)
	if failed == len(envs) {
		return errors.New("No environment could be checked")
	}
	return nil
}

// Refresh checks one environment's images again and stores the result, as
// Stacks do after pulling images (online: asking each registry) or after a
// deploy (offline: comparing what now runs with the digests the last check
// found, without registry requests). Nothing is applied automatically.
func (m *Module) Refresh(ctx context.Context, environmentID string, online bool) error {
	if m.Containers == nil || m.Images == nil || (online && m.RemoteDigest == nil) {
		return nil
	}
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1 AND kind<>'kubernetes'`, environmentID).Scan(&name); err != nil {
		return errors.New("Environment unavailable")
	}
	_, fresh, err := m.scan(ctx, environmentID, name, io.Discard, online)
	if err != nil {
		return err
	}
	if online {
		m.notify(ctx, fresh, io.Discard)
	}
	return live.Publish(ctx, m.DB, "/image-updates")
}

// scan checks one environment and stores the result. It returns the
// references with updates and those found for the first time. Offline, it
// reuses the registry digests stored by the last check and leaves references
// that have none as they are.
func (m *Module) scan(ctx context.Context, envID, envName string, out io.Writer, online bool) ([]outdated, []Status, error) {
	known := map[string]string{}
	if !online {
		rows, err := m.DB.Query(ctx, `SELECT image,remote_digest FROM image_update_status WHERE environment_id=$1::uuid AND state IN ('current','available') AND remote_digest<>''`, envID)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var image, digest string
			if rows.Scan(&image, &digest) == nil {
				known[image] = digest
			}
		}
		rows.Close()
	}
	list, err := m.Containers(ctx, envID)
	if err != nil {
		return nil, nil, err
	}
	images, err := m.Images(ctx, envID)
	if err != nil {
		return nil, nil, err
	}
	digests := map[string][]string{}
	for _, img := range images {
		digests[img.ID] = img.Digests
	}
	uses := map[string][]container{}
	for _, row := range list {
		ref := text(row, "Image")
		if ref == "" || imageID.MatchString(ref) || strings.Contains(ref, "@") {
			continue // Run by ID or pinned digest: nothing to follow.
		}
		names, _ := row["Names"].([]any)
		name := ""
		if len(names) > 0 {
			name, _ = names[0].(string)
		}
		labels, _ := row["Labels"].(map[string]any)
		project, _ := labels["com.docker.compose.project"].(string)
		service, _ := labels["com.docker.compose.service"].(string)
		uses[ref] = append(uses[ref], container{Name: strings.TrimPrefix(name, "/"), ImageID: text(row, "ImageID"), Project: project, Service: service})
	}
	refs := make([]string, 0, len(uses))
	for ref := range uses {
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	if len(refs) > MaxImages {
		fmt.Fprintf(out, "%s: checking the first %d of %d images.\n", envName, MaxImages, len(refs))
		refs = refs[:MaxImages]
	}
	// Saved stacks by Compose project name, for redeploy targets.
	saved := map[string]Target{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM stacks WHERE environment_id=$1::uuid`, envID); err == nil {
		for rows.Next() {
			var t Target
			if rows.Scan(&t.ID, &t.Name) == nil {
				t.Kind = "stack"
				saved[t.Name] = t
			}
		}
		rows.Close()
	}
	results := make([]Status, len(refs))
	stale := make([][]container, len(refs))
	skip := make([]bool, len(refs))
	compare := func(i int, ref, remote string) {
		s := &results[i]
		s.RemoteDigest, s.State = remote, "current"
		for _, c := range uses[ref] {
			if !slices.ContainsFunc(digests[c.ImageID], func(d string) bool { return strings.HasSuffix(d, "@"+remote) }) {
				stale[i] = append(stale[i], c)
				s.Outdated = append(s.Outdated, c.Name)
			}
		}
		if len(stale[i]) > 0 {
			s.State = "available"
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	at := m.now()
	for i, ref := range refs {
		s := &results[i]
		*s = Status{EnvironmentID: envID, Environment: envName, Image: ref, CheckedAt: at, Containers: []string{}, Outdated: []string{}, Targets: []Target{}}
		pulled := false
		for _, c := range uses[ref] {
			s.Containers = append(s.Containers, c.Name)
			t, ok := Target{Kind: "container", ID: c.Name, Name: c.Name}, c.Project == ""
			if !ok {
				t, ok = saved[c.Project]
			}
			if ok && !slices.Contains(s.Targets, t) {
				s.Targets = append(s.Targets, t)
			}
			pulled = pulled || len(digests[c.ImageID]) > 0
		}
		if !pulled {
			s.State, s.Message = "local", "Built or loaded on this engine; there is no registry digest to compare"
			continue
		}
		if !online {
			if remote, ok := known[ref]; ok {
				compare(i, ref, remote)
			} else {
				skip[i] = true
			}
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			check, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			remote, err := m.RemoteDigest(check, envID, ref)
			if err != nil {
				s.State, s.Message = "error", err.Error()
				return
			}
			compare(i, ref, remote)
		})
	}
	wg.Wait()
	var updates []outdated
	var fresh []Status
	for i, s := range results {
		if skip[i] {
			continue
		}
		var notified string
		targets, _ := json.Marshal(s.Targets)
		err := m.DB.QueryRow(ctx, `INSERT INTO image_update_status(environment_id,image,state,remote_digest,message,containers,outdated,checked_at,available_since,targets)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $3='available' THEN $8::timestamptz END,$9)
 ON CONFLICT(environment_id,image) DO UPDATE SET state=$3,remote_digest=$4,message=$5,containers=$6,outdated=$7,checked_at=$8,targets=$9,
 available_since=CASE WHEN $3='available' THEN COALESCE(image_update_status.available_since,$8::timestamptz) END
 RETURNING notified_digest`, envID, s.Image, s.State, s.RemoteDigest, s.Message, s.Containers, s.Outdated, s.CheckedAt, targets).Scan(&notified)
		if err != nil {
			return nil, nil, err
		}
		if s.State != "available" {
			continue
		}
		updates = append(updates, outdated{Image: s.Image, Remote: s.RemoteDigest, Containers: stale[i]})
		if notified != s.RemoteDigest {
			_, _ = m.DB.Exec(ctx, `UPDATE image_update_status SET notified_digest=$3 WHERE environment_id=$1::uuid AND image=$2`, envID, s.Image, s.RemoteDigest)
			m.event(ctx, envID, "image", s.Image, s.Image, s.RemoteDigest, "found", "A newer image is available for "+strings.Join(s.Outdated, ", "), "")
			fresh = append(fresh, s)
		}
		fmt.Fprintf(out, "%s: update available for %s (%s).\n", envName, s.Image, strings.Join(s.Outdated, ", "))
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM image_update_status WHERE environment_id=$1::uuid AND NOT image=ANY($2)`, envID, refs); err != nil {
		return nil, nil, err
	}
	return updates, fresh, nil
}

// target is one automatic redeploy: a container, or a stack's services.
type target struct {
	kind, id, name string
	services       []string
	images         []string
	policy         string
	// fullStack redeploys every service but the excluded ones.
	fullStack bool
	excluded  []string
}

// applyPolicies queues redeploys for containers and stacks with automatic
// updates. Each target is updated once per set of new digests; a target that
// is busy is retried at the next check.
func (m *Module) applyPolicies(ctx context.Context, envID, envName string, updates []outdated, out io.Writer) int {
	type policy struct {
		id, kind, target string
		excluded         []string
		fullStack        bool
	}
	policies := map[string]policy{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,target,excluded,full_stack FROM image_update_policies WHERE environment_id=$1::uuid`, envID)
	if err != nil {
		fmt.Fprintf(out, "%s: could not read automatic update settings: %v\n", envName, err)
		return 0
	}
	for rows.Next() {
		var p policy
		if rows.Scan(&p.id, &p.kind, &p.target, &p.excluded, &p.fullStack) == nil {
			policies[p.kind+"/"+p.target] = p
		}
	}
	rows.Close()
	targets := map[string]*target{}
	add := func(key string, t target, image, remote, service string) {
		existing := targets[key]
		if existing == nil {
			existing = &t
			targets[key] = existing
		}
		existing.images = append(existing.images, image+"@"+remote)
		if service != "" && !slices.Contains(existing.services, service) {
			existing.services = append(existing.services, service)
		}
	}
	for _, u := range updates {
		for _, c := range u.Containers {
			if c.Project != "" {
				var stackID, stackName string
				if m.DB.QueryRow(ctx, `SELECT id::text,name FROM stacks WHERE environment_id=$1::uuid AND name=$2`, envID, c.Project).Scan(&stackID, &stackName) != nil {
					continue
				}
				p, ok := policies["stack/"+stackID]
				if !ok {
					continue
				}
				if slices.Contains(p.excluded, c.Service) {
					fmt.Fprintf(out, "%s: %s in %s is excluded from automatic updates.\n", envName, c.Service, stackName)
					continue
				}
				add("stack/"+stackID, target{kind: "stack", id: stackID, name: stackName, policy: p.id, fullStack: p.fullStack, excluded: p.excluded}, u.Image, u.Remote, c.Service)
			} else if p, ok := policies["container/"+c.Name]; ok {
				add("container/"+c.Name, target{kind: "container", id: c.Name, name: c.Name, policy: p.id}, u.Image, u.Remote, "")
			}
		}
	}
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	queued := 0
	for _, k := range keys {
		t := targets[k]
		slices.Sort(t.images)
		slices.Sort(t.services)
		digest := strings.Join(slices.Compact(t.images), ",")
		var done bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM image_update_events WHERE environment_id=$1::uuid AND kind=$2 AND target=$3 AND remote_digest=$4 AND outcome='queued')`, envID, t.kind, t.id, digest).Scan(&done)
		if done {
			continue
		}
		if m.pending(ctx, envID, t.kind, t.id) {
			fmt.Fprintf(out, "%s: held back %s: a data decision after a rollback is pending.\n", envName, t.name)
			continue
		}
		var owner platform.User
		if m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM image_update_policies p JOIN users u ON u.id=p.owner_id WHERE p.id::text=$1 AND u.role='admin' AND u.status='active'`, t.policy).Scan(&owner.ID, &owner.Username, &owner.Role) != nil {
			m.event(ctx, envID, t.kind, t.id, digest, digest, "skipped", "The administrator who turned on automatic updates is no longer an active administrator; turn them on again", "")
			fmt.Fprintf(out, "%s: skipped %s: its automatic updates need to be turned on again by an administrator.\n", envName, t.name)
			continue
		}
		// The backup gate holds back what is not backed up and verified;
		// the next check tries again.
		note := ""
		if m.BackupGate != nil {
			passed, blocked, message, gateErr := m.BackupGate(ctx, envID, t.kind, t.id)
			switch {
			case gateErr != nil:
				m.event(ctx, envID, t.kind, t.id, digest, "", "blocked", "Backup gate: "+gateErr.Error(), "")
				fmt.Fprintf(out, "%s: held back %s: backup gate: %v\n", envName, t.name, gateErr)
				continue
			case blocked:
				m.event(ctx, envID, t.kind, t.id, digest, "", "blocked", message, "")
				fmt.Fprintf(out, "%s: held back %s: %s\n", envName, t.name, message)
				continue
			case !passed:
				note = ". " + message
				fmt.Fprintf(out, "%s: %s: %s\n", envName, t.name, message)
			}
		}
		var p jobs.Prepared
		if t.kind == "stack" {
			services := t.services
			if t.fullStack {
				services, err = m.stackServices(ctx, t.id, t.excluded)
			}
			if err == nil {
				p, err = m.UpdateStack(ctx, t.id, services)
			}
		} else {
			p, err = m.UpdateContainer(ctx, envID, t.id)
		}
		if err == nil {
			p, err = guard(guarded{EnvironmentID: envID, Kind: t.kind, Target: t.id, Name: t.name, Services: t.services, Update: p})
		}
		var j jobs.Job
		if err == nil {
			// An automatic update: freeze windows that hold automatic changes
			// hold it, and the next check tries again.
			j, err = m.Jobs.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginAutomation), owner, p.Kind, p.Resource, p.Label, p.Payload)
		}
		if errors.As(err, new(*jobs.StoppedError)) {
			// A kill switch is on: nothing failed, and the check after it is
			// turned off tries again.
			fmt.Fprintf(out, "%s: %s was not updated: %v.\n", envName, t.name, err)
			continue
		}
		if err != nil {
			// Not recorded as queued, so the next check tries again.
			m.event(ctx, envID, t.kind, t.id, strings.Join(t.images, ", "), "", "failed", err.Error(), "")
			fmt.Fprintf(out, "%s: could not update %s: %v\n", envName, t.name, err)
			continue
		}
		queued++
		what := t.name
		if len(t.services) > 0 {
			what += " (" + strings.Join(t.services, ", ") + ")"
		}
		m.event(ctx, envID, t.kind, t.id, strings.Join(slices.Compact(t.images), ", "), digest, "queued", "Automatic update of "+what+" as "+owner.Username+note, j.ID)
		fmt.Fprintf(out, "%s: queued an automatic update of %s.\n", envName, what)
	}
	return queued
}

// stackServices lists a saved stack's services without the excluded ones, or
// nil to deploy every service.
func (m *Module) stackServices(ctx context.Context, stackID string, excluded []string) ([]string, error) {
	if len(excluded) == 0 {
		return nil, nil
	}
	if m.Services == nil {
		return nil, errors.New("Stack services are unavailable")
	}
	declared, err := m.Services(ctx, stackID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, s := range declared {
		if !slices.Contains(excluded, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Every service of this stack is excluded from updates")
	}
	return out, nil
}

// notify posts newly found updates to the notification address as JSON with
// a text summary, which Slack, Mattermost and Discord-compatible incoming
// webhooks accept.
func (m *Module) notify(ctx context.Context, found []Status, out io.Writer) {
	if len(found) == 0 {
		return
	}
	if m.OnFound != nil {
		m.OnFound(ctx, found)
	}
	_, address, err := m.settings(ctx)
	if err != nil || address == "" {
		return
	}
	lines := []string{fmt.Sprintf("WeManageIt found %d image update(s):", len(found))}
	type item struct {
		Environment  string   `json:"environment"`
		Image        string   `json:"image"`
		RemoteDigest string   `json:"remoteDigest"`
		Containers   []string `json:"containers"`
	}
	items := []item{}
	for _, s := range found {
		lines = append(lines, fmt.Sprintf("• %s on %s (%s)", s.Image, s.Environment, strings.Join(s.Outdated, ", ")))
		items = append(items, item{s.Environment, s.Image, s.RemoteDigest, s.Outdated})
	}
	body, _ := json.Marshal(map[string]any{"text": strings.Join(lines, "\n"), "content": strings.Join(lines, "\n"), "updates": items})
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		var res *http.Response
		if res, err = client.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode < 200 || res.StatusCode > 299 {
				err = fmt.Errorf("HTTP %d", res.StatusCode)
			}
		}
	}
	if err != nil {
		m.event(ctx, "", "", "", "", "", "notify-failed", "Could not send the notification: "+err.Error(), "")
		fmt.Fprintf(out, "Could not send the notification: %v\n", err)
		return
	}
	m.event(ctx, "", "", "", "", "", "notified", fmt.Sprintf("Notified about %d update(s)", len(found)), "")
	fmt.Fprintf(out, "Sent a notification about %d update(s).\n", len(found))
}
