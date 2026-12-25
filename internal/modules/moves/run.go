package moves

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
)

func decodeBase64(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// mover is one move in progress, with the steps to undo on failure.
type mover struct {
	m        *Module
	ctx      context.Context
	out      io.Writer
	in       Request
	plan     Plan
	src, dst *containers.Engine
	source   source
	undo     []func(context.Context)
	switched bool
}

func (r *mover) step(format string, args ...any) { fmt.Fprintf(r.out, format+"\n", args...) }

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

type counter struct {
	io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += int64(n)
	return n, err
}

// copyPath copies a path of a source container into the same path of a
// destination container through Docker's archive API, keeping owners and
// permissions. Data streams through Core, or through a temporary file on
// Core for agent-managed destinations.
func (r *mover) copyPath(srcID, dstID, target string) (int64, error) {
	ctx := r.ctx
	req, err := http.NewRequestWithContext(ctx, "GET", r.src.Base+r.src.Prefix+"/containers/"+srcID+"/archive?path="+url.QueryEscape(target), nil)
	if err != nil {
		return 0, err
	}
	res, err := r.src.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("read from the source: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return 0, fmt.Errorf("read from the source: Docker answered %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	body := &counter{Reader: res.Body}
	put := r.dst.Prefix + "/containers/" + dstID + "/archive?copyUIDGID=1&path=" + url.QueryEscape(path.Dir(target))
	var answer *http.Response
	if agent, ok := strings.CutPrefix(r.plan.destinationEndpoint(), "agent://"); ok {
		tmp, err := os.CreateTemp("", "wmi-move-*.tar")
		if err != nil {
			return 0, err
		}
		defer os.Remove(tmp.Name())
		_, err = io.Copy(tmp, body)
		if closeErr := tmp.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return body.n, fmt.Errorf("read from the source: %w", err)
		}
		if r.m.Upload == nil {
			return body.n, errors.New("agent uploads are unavailable")
		}
		answer, err = r.m.Upload(ctx, agent, "PUT", put, "application/x-tar", tmp.Name())
		if err != nil {
			return body.n, err
		}
	} else {
		up, err := http.NewRequestWithContext(ctx, "PUT", r.dst.Base+put, body)
		if err != nil {
			return 0, err
		}
		up.Header.Set("Content-Type", "application/x-tar")
		if answer, err = r.dst.HTTP.Do(up); err != nil {
			return body.n, fmt.Errorf("write to the destination: %w", err)
		}
	}
	defer answer.Body.Close()
	if answer.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(answer.Body, 2048))
		message := strings.TrimSpace(string(b))
		if answer.StatusCode == 400 && strings.Contains(strings.ToLower(message), "eof") {
			message += " (upgrade the agent on the destination)"
		}
		return body.n, fmt.Errorf("write to the destination: Docker answered %d: %s", answer.StatusCode, message)
	}
	io.Copy(io.Discard, answer.Body)
	return body.n, nil
}

func (p Plan) destinationEndpoint() string { return p.destinationURL }

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) (result error) {
	var in Request
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid saved move")
	}
	p, s, src, dst, err := m.plan(ctx, in)
	for _, e := range []*containers.Engine{src, dst} {
		if e != nil {
			defer e.Close()
		}
	}
	if err != nil {
		return err
	}
	if len(p.Blockers) > 0 {
		return errors.New("The move can no longer run: " + strings.Join(p.Blockers, "; "))
	}
	// Asked before anything stops: creating it on the destination would be
	// refused.
	if err := m.ready(ctx, in, p); err != nil {
		return err
	}
	env, _, _ := m.Environments.Get(ctx, in.Destination)
	p.destinationURL = env.Endpoint
	r := &mover{m: m, ctx: ctx, out: out, in: in, plan: p, src: src, dst: dst, source: s}
	r.step("Moving %s from %s to %s.", p.Name, p.Source.Name, p.Destination.Name)
	for _, w := range p.Warnings {
		r.step("Note: %s.", w)
	}
	defer func() {
		if result == nil {
			return
		}
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		r.step("\nThe move failed (%v). Rolling back.", result)
		for i := len(r.undo) - 1; i >= 0; i-- {
			r.undo[i](rollback)
		}
		r.step("Rolled back: %s runs on %s as before. Nothing on %s was kept.", p.Name, p.Source.Name, p.Destination.Name)
	}()
	if s.kind == "container" {
		return r.container()
	}
	return r.stack()
}

// stop stops the source's running containers and undoes it on failure.
func (r *mover) stop() {
	for _, c := range r.plan.containers {
		if !c.in.State.Running {
			continue
		}
		id := c.in.ID
		r.step("Stopping %s on %s.", strings.TrimPrefix(c.in.Name, "/"), r.plan.Source.Name)
		if err := call(r.ctx, r.src, "POST", "/containers/"+id+"/stop?t=30", nil, nil); err != nil {
			r.step("Warning: could not stop %s: %v", c.in.Name, err)
		}
		r.undo = append(r.undo, func(ctx context.Context) {
			if err := call(ctx, r.src, "POST", "/containers/"+id+"/start", nil, nil); err != nil {
				r.step("Rollback needs attention: start %s on %s: %v", c.in.Name, r.plan.Source.Name, err)
			}
		})
	}
}

// networks creates the external networks the workload uses.
func (r *mover) networks() error {
	for _, n := range r.plan.Networks {
		if n.Action != "create" {
			continue
		}
		var spec struct {
			Driver     string
			Internal   bool
			Attachable bool
			EnableIPv6 bool
			Options    map[string]string
			Labels     map[string]string
			IPAM       map[string]any
		}
		if err := call(r.ctx, r.src, "GET", "/networks/"+url.PathEscape(n.Name), nil, &spec); err != nil {
			return fmt.Errorf("read network %s: %w", n.Name, err)
		}
		r.step("Creating network %s on %s.", n.Name, r.plan.Destination.Name)
		body := map[string]any{"Name": n.Name, "Driver": spec.Driver, "Internal": spec.Internal, "Attachable": spec.Attachable, "EnableIPv6": spec.EnableIPv6, "Options": spec.Options, "Labels": spec.Labels, "IPAM": spec.IPAM, "CheckDuplicate": true}
		if err := call(r.ctx, r.dst, "POST", "/networks/create", body, nil); err != nil {
			return fmt.Errorf("create network %s: %w", n.Name, err)
		}
		name := n.Name
		r.undo = append(r.undo, func(ctx context.Context) { _ = call(ctx, r.dst, "DELETE", "/networks/"+url.PathEscape(name), nil, nil) })
	}
	return nil
}

// volumes creates named volumes on the destination as on the source, so
// their drivers, options and labels match.
func (r *mover) volumes(compose bool) error {
	for _, v := range r.plan.Volumes {
		if anonymous(v.Name) {
			continue
		}
		var spec struct {
			Driver  string
			Options map[string]string
			Labels  map[string]string
		}
		if err := call(r.ctx, r.src, "GET", "/volumes/"+url.PathEscape(v.Name), nil, &spec); err != nil {
			return fmt.Errorf("read volume %s: %w", v.Name, err)
		}
		// Compose creates its own volumes from the definition.
		if compose && spec.Labels["com.docker.compose.project"] == r.source.project {
			r.undoVolume(v.Name)
			continue
		}
		r.step("Creating volume %s on %s.", v.Name, r.plan.Destination.Name)
		if err := call(r.ctx, r.dst, "POST", "/volumes/create", map[string]any{"Name": v.Name, "Driver": spec.Driver, "DriverOpts": spec.Options, "Labels": spec.Labels}, nil); err != nil {
			return fmt.Errorf("create volume %s: %w", v.Name, err)
		}
		r.undoVolume(v.Name)
	}
	return nil
}

func (r *mover) undoVolume(name string) {
	r.undo = append(r.undo, func(ctx context.Context) {
		_ = call(ctx, r.dst, "DELETE", "/volumes/"+url.PathEscape(name), nil, nil)
	})
}

func anonymous(name string) bool {
	if len(name) != 64 {
		return false
	}
	for _, c := range name {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// copyData copies volumes and directory binds from each source container
// into its counterpart, each volume or directory once.
func (r *mover) copyData(pairs map[string]string) error {
	copyVolume := map[string]bool{}
	for _, v := range r.plan.Volumes {
		copyVolume[v.Name] = v.Copy
	}
	copyBind := map[string]bool{}
	for _, b := range r.plan.Binds {
		copyBind[b.Source] = b.Copy
	}
	done := map[string]bool{}
	var total int64
	for _, c := range r.plan.containers {
		dstID := pairs[c.in.ID]
		if dstID == "" {
			return fmt.Errorf("%s was not created on %s", strings.TrimPrefix(c.in.Name, "/"), r.plan.Destination.Name)
		}
		for _, mnt := range c.in.Mounts {
			key, label := "", ""
			switch {
			case mnt.Type == "volume" && copyVolume[mnt.Name]:
				key, label = "volume:"+mnt.Name, "volume "+mnt.Name
				if anonymous(mnt.Name) {
					key = "anonymous:" + c.in.ID + mnt.Destination
					label = "anonymous volume at " + mnt.Destination
				}
			case mnt.Type == "bind" && copyBind[mnt.Source]:
				key, label = "bind:"+mnt.Source, mnt.Source
			default:
				continue
			}
			if done[key] {
				continue
			}
			done[key] = true
			r.step("Copying %s (%s)…", label, strings.TrimPrefix(c.in.Name, "/"))
			n, err := r.copyPath(c.in.ID, dstID, mnt.Destination)
			if err != nil {
				return fmt.Errorf("copy %s: %w", label, err)
			}
			total += n
			r.step("Copied %s.", size(n))
		}
	}
	if len(done) > 0 {
		r.step("Copied %s of data in all.", size(total))
	}
	return nil
}

// verify waits until every container that ran on the source runs on the
// destination, and is healthy where it has a health check.
func (r *mover) verify(project, name string) error {
	key := func(c containerState) string {
		if project != "" {
			return c.service + "/" + c.number
		}
		return strings.TrimPrefix(c.in.Name, "/")
	}
	wanted := map[string]bool{}
	for _, c := range r.plan.containers {
		if c.in.State.Running {
			wanted[key(c)] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	wait := r.m.Wait
	if wait == 0 {
		wait = 3 * time.Minute
	}
	deadline := time.Now().Add(wait)
	for {
		states, err := list(r.ctx, r.dst, project, name)
		if err != nil {
			return err
		}
		ready, starting, problems := 0, 0, []string{}
		for _, c := range states {
			if !wanted[key(c)] {
				continue
			}
			label := strings.TrimPrefix(c.in.Name, "/")
			switch {
			case !c.in.State.Running:
				problems = append(problems, label+" is "+c.in.State.Status)
			case c.in.State.Health != nil && c.in.State.Health.Status == "unhealthy":
				problems = append(problems, label+" is unhealthy")
			case c.in.State.Health != nil && c.in.State.Health.Status == "starting":
				starting++
			default:
				ready++
			}
		}
		if ready == len(wanted) {
			r.step("Everything runs on %s.", r.plan.Destination.Name)
			return nil
		}
		if time.Now().After(deadline) {
			if len(problems) == 0 && ready+starting == len(wanted) {
				r.step("Note: health checks are still starting after %s; the move is complete.", wait)
				return nil
			}
			if len(problems) == 0 {
				problems = append(problems, fmt.Sprintf("%d of %d containers run", ready, len(wanted)))
			}
			return fmt.Errorf("it does not run properly on %s: %s", r.plan.Destination.Name, strings.Join(problems, "; "))
		}
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// retire removes the source's containers, or keeps them stopped without
// restarting. Volumes stay.
func (r *mover) retire() {
	for _, c := range r.plan.containers {
		name := strings.TrimPrefix(c.in.Name, "/")
		if r.in.RemoveSource {
			if err := call(r.ctx, r.src, "DELETE", "/containers/"+c.in.ID+"?force=true&v=false", nil, nil); err != nil {
				r.step("Warning: could not remove %s from %s: %v", name, r.plan.Source.Name, err)
			}
		} else if err := call(r.ctx, r.src, "POST", "/containers/"+c.in.ID+"/update", map[string]any{"RestartPolicy": map[string]any{"Name": "no", "MaximumRetryCount": 0}}, nil); err != nil {
			r.step("Warning: %s on %s may restart with its server: %v", name, r.plan.Source.Name, err)
		}
	}
	if r.in.RemoveSource && r.source.kind != "container" {
		var nets []struct{ Id, Name string }
		f, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + r.source.project}})
		if call(r.ctx, r.src, "GET", "/networks?filters="+url.QueryEscape(string(f)), nil, &nets) == nil {
			for _, n := range nets {
				_ = call(r.ctx, r.src, "DELETE", "/networks/"+n.Id, nil, nil)
			}
		}
	}
	kept := []string{}
	for _, v := range r.plan.Volumes {
		if !anonymous(v.Name) {
			kept = append(kept, v.Name)
		}
	}
	if r.in.RemoveSource {
		r.step("Removed the containers from %s.", r.plan.Source.Name)
	} else {
		r.step("The containers on %s are kept stopped and will not restart with the server.", r.plan.Source.Name)
	}
	if len(kept) > 0 {
		r.step("Its volumes on %s are kept as a copy (%s); delete them under Volumes once %s works as expected.", r.plan.Source.Name, strings.Join(kept, ", "), r.plan.Destination.Name)
	}
}

// switchRecords points the saved stack or deployment, and the policies and
// Alerter rules naming it, at the destination.
func (r *mover) switchRecords() error {
	tx, err := r.m.DB.Begin(r.ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(r.ctx)
	from, to := r.source.env, r.in.Destination
	switch r.source.kind {
	case "stack":
		_, err = tx.Exec(r.ctx, `UPDATE stacks SET environment_id=$3,version=version+1,updated_at=now() WHERE id::text=$1 AND environment_id::text=$2`, r.source.id, from, to)
		if err == nil {
			_, err = tx.Exec(r.ctx, `UPDATE image_update_policies SET environment_id=$3 WHERE kind='stack' AND target=$1 AND environment_id::text=$2`, r.source.id, from, to)
		}
	case "git":
		_, err = tx.Exec(r.ctx, `UPDATE git_repositories SET environment_id=$3,version=version+1 WHERE id::text=$1 AND environment_id::text=$2`, r.source.id, from, to)
	case "container":
		_, err = tx.Exec(r.ctx, `UPDATE image_update_policies SET environment_id=$3 WHERE kind='container' AND target=$1 AND environment_id::text=$2`, r.source.name, from, to)
		if err == nil {
			old, next := `"`+from+"/"+r.source.name+`"`, `"`+to+"/"+r.source.name+`"`
			_, err = tx.Exec(r.ctx, `UPDATE alerters SET allow=replace(allow::text,$1,$2)::jsonb,block=replace(block::text,$1,$2)::jsonb WHERE allow::text LIKE '%'||$1||'%' OR block::text LIKE '%'||$1||'%'`, old, next)
		}
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(r.ctx); err != nil {
		return err
	}
	r.switched = true
	r.undo = append(r.undo, func(ctx context.Context) {
		switch r.source.kind {
		case "stack":
			_, _ = r.m.DB.Exec(ctx, `UPDATE stacks SET environment_id=$2,version=version+1 WHERE id::text=$1`, r.source.id, from)
			_, _ = r.m.DB.Exec(ctx, `UPDATE image_update_policies SET environment_id=$3 WHERE kind='stack' AND target=$1 AND environment_id::text=$2`, r.source.id, to, from)
		case "git":
			_, _ = r.m.DB.Exec(ctx, `UPDATE git_repositories SET environment_id=$2,version=version+1 WHERE id::text=$1`, r.source.id, from)
		case "container":
			_, _ = r.m.DB.Exec(ctx, `UPDATE image_update_policies SET environment_id=$3 WHERE kind='container' AND target=$1 AND environment_id::text=$2`, r.source.name, to, from)
		}
	})
	return nil
}

func (r *mover) compose(action string) error {
	if r.source.kind == "git" {
		if r.m.GitCompose == nil {
			return errors.New("Git deployments cannot run here")
		}
		return r.m.GitCompose(r.ctx, r.source.id, action, r.out)
	}
	if r.m.StackCompose == nil {
		return errors.New("Compose cannot run here")
	}
	return r.m.StackCompose(r.ctx, r.source.id, action, r.out)
}

func (r *mover) stack() error {
	p := r.plan
	if !p.Deployed {
		if err := r.switchRecords(); err != nil {
			return err
		}
		r.step("Moved the definition of %s to %s. Deploy it there when you are ready.", p.Name, p.Destination.Name)
		return nil
	}
	r.stop()
	if err := r.networks(); err != nil {
		return err
	}
	if err := r.volumes(true); err != nil {
		return err
	}
	if err := r.switchRecords(); err != nil {
		return err
	}
	r.step("Creating the containers on %s without starting them.", p.Destination.Name)
	r.undo = append(r.undo, func(ctx context.Context) {
		created, _ := list(ctx, r.dst, r.source.project, "")
		for _, c := range created {
			_ = call(ctx, r.dst, "DELETE", "/containers/"+c.in.ID+"?force=true&v=true", nil, nil)
		}
		var nets []struct{ Id string }
		f, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + r.source.project}})
		if call(ctx, r.dst, "GET", "/networks?filters="+url.QueryEscape(string(f)), nil, &nets) == nil {
			for _, n := range nets {
				_ = call(ctx, r.dst, "DELETE", "/networks/"+n.Id, nil, nil)
			}
		}
	})
	if err := r.compose("create"); err != nil {
		return err
	}
	created, err := list(r.ctx, r.dst, r.source.project, "")
	if err != nil {
		return err
	}
	pairs := map[string]string{}
	for _, c := range p.containers {
		for _, d := range created {
			if d.service == c.service && d.number == c.number {
				pairs[c.in.ID] = d.in.ID
			}
		}
	}
	if err := r.copyData(pairs); err != nil {
		return err
	}
	r.step("Starting %s on %s.", p.Name, p.Destination.Name)
	if err := r.compose("start"); err != nil {
		return err
	}
	if err := r.verify(r.source.project, ""); err != nil {
		return err
	}
	r.undo = nil
	r.retire()
	r.step("Moved %s to %s.", p.Name, p.Destination.Name)
	return nil
}

func (m *Module) ready(ctx context.Context, in Request, p Plan) error {
	switch {
	case m.Ready == nil:
		return nil
	case in.Kind == "container":
		return m.Ready(ctx, "container", in.EnvironmentID+"/"+p.Name)
	case in.Kind == "stack" && p.Deployed:
		return m.Ready(ctx, "stack", in.ID)
	}
	return nil
}

func (r *mover) container() error {
	p := r.plan
	c := p.containers[0]
	r.stop()
	if err := r.networks(); err != nil {
		return err
	}
	if err := r.volumes(false); err != nil {
		return err
	}
	image := c.in.Config.Image
	if r.m.Pull != nil {
		r.step("Pulling %s on %s.", image, p.Destination.Name)
		if err := r.m.Pull(r.ctx, r.in.Destination, image, r.out); err != nil {
			// A locally built image may already be there.
			if call(r.ctx, r.dst, "GET", "/images/"+url.PathEscape(image)+"/json", nil, nil) != nil {
				return fmt.Errorf("the image %s is not available on %s: %w", image, p.Destination.Name, err)
			}
			r.step("Using the image already on %s.", p.Destination.Name)
		}
	}
	config := createConfig(c)
	name := strings.TrimPrefix(c.in.Name, "/")
	// The deploy policies, then the supply chain rules, as for a new container.
	if r.m.Rules != nil {
		if err := r.m.Rules(r.ctx, environments.Environment{ID: r.in.Destination, Name: p.Destination.Name}, name, config, r.out); err != nil {
			return err
		}
	}
	content := ""
	if r.m.Check != nil {
		var err error
		if content, err = r.m.Check(r.ctx, r.in.Destination, name, image, r.out); err != nil {
			return err
		}
	}
	var created struct {
		ID string `json:"Id"`
	}
	r.step("Creating %s on %s.", name, p.Destination.Name)
	if err := call(r.ctx, r.dst, "POST", "/containers/create?name="+url.QueryEscape(name), config, &created); err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	r.undo = append(r.undo, func(ctx context.Context) {
		_ = call(ctx, r.dst, "DELETE", "/containers/"+created.ID+"?force=true&v=true", nil, nil)
	})
	if content != "" {
		var made struct{ Image string }
		if err := call(r.ctx, r.dst, "GET", "/containers/"+created.ID+"/json", nil, &made); err != nil {
			return err
		}
		if made.Image != content {
			return containers.ErrOtherContent
		}
	}
	if len(r.source.bindings) > 0 && r.m.Record != nil {
		if err := r.m.Record(r.ctx, r.in.Destination, created.ID, name, r.source.bindings); err != nil {
			return err
		}
	}
	if err := r.copyData(map[string]string{c.in.ID: created.ID}); err != nil {
		return err
	}
	if err := r.switchRecords(); err != nil {
		return err
	}
	if c.in.State.Running {
		r.step("Starting %s on %s.", name, p.Destination.Name)
		if err := call(r.ctx, r.dst, "POST", "/containers/"+created.ID+"/start", nil, nil); err != nil {
			return fmt.Errorf("start %s: %w", name, err)
		}
		if err := r.verify("", name); err != nil {
			return err
		}
	}
	r.undo = nil
	r.retire()
	r.step("Moved %s to %s.", name, p.Destination.Name)
	return nil
}

// createConfig rebuilds a container's create request from its inspection,
// leaving out what belongs to the old host (runtime addresses, endpoint IDs
// and the hostname Docker generated).
func createConfig(c containerState) map[string]any {
	cfg := map[string]any{}
	if raw, ok := c.raw["Config"].(map[string]any); ok {
		for k, v := range raw {
			cfg[k] = v
		}
	}
	id := c.in.ID
	if h, _ := cfg["Hostname"].(string); h == id || (len(id) >= 12 && h == id[:12]) {
		delete(cfg, "Hostname")
	}
	cfg["HostConfig"] = c.raw["HostConfig"]
	endpoints := map[string]any{}
	for name, network := range c.in.NetworkSettings.Networks {
		endpoint := map[string]any{}
		for _, key := range []string{"IPAMConfig", "Links", "DriverOpts"} {
			if network[key] != nil {
				endpoint[key] = network[key]
			}
		}
		aliases := []string{}
		if list, ok := network["Aliases"].([]any); ok {
			for _, a := range list {
				if s, _ := a.(string); s != "" && s != id && (len(id) < 12 || s != id[:12]) {
					aliases = append(aliases, s)
				}
			}
		}
		if len(aliases) > 0 {
			endpoint["Aliases"] = aliases
		}
		endpoints[name] = endpoint
	}
	cfg["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpoints}
	return cfg
}
