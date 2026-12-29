package stacks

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

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Pull Images pulls a Stack's images again on its Server, whatever is
// already there, and reports for each service the image its reference named
// before and after and the one its containers run. Containers keep running
// the image they started with: Recreate (a deploy from the images on the
// Server) or Pull and Redeploy moves them to what was pulled.

// ImageVersion is a local image: its ID and the registry digest it was
// pulled by.
type ImageVersion struct {
	ID     string `json:"id,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// PulledImage is one service's image in a pull.
type PulledImage struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	// Running is the image the service's containers run (none when it has
	// none); Before and After are the image its reference named.
	Running ImageVersion `json:"running"`
	Before  ImageVersion `json:"before"`
	After   ImageVersion `json:"after"`
	// State is updated (a newer image was pulled), current, built (the
	// service builds its image), pinned (pinned by digest), missing (not on
	// the Server after the pull), skipped (Compose did not pull it, so it
	// was not compared with its registry) or unknown (the image could not
	// be read).
	State string `json:"state"`
	// Recreate reports containers running another image than the one their
	// reference names now.
	Recreate bool `json:"recreate"`
}

// PullResult is the outcome of one Pull Images run.
type PullResult struct {
	JobID    string        `json:"jobId"`
	StackID  string        `json:"stackId"`
	Services []PulledImage `json:"services"`
	// Failed is set when Compose pull failed; the images it did pull are
	// still listed.
	Failed   string    `json:"failed,omitempty"`
	PulledAt time.Time `json:"pulledAt"`
}

// localImage is an image on the engine.
type localImage struct {
	ID      string   `json:"Id"`
	Tags    []string `json:"RepoTags"`
	Digests []string `json:"RepoDigests"`
}

// imageSnapshot is what a project's services run and the engine's images.
type imageSnapshot struct {
	// Running maps services to the image ID their containers run, Refs to
	// the reference they were created from.
	Running map[string]string
	Refs    map[string]string
	Images  []localImage
}

var pullJobID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// readImages reads a project's containers and the engine's images.
func (m *Module) readImages(ctx context.Context, environmentID, project string) (imageSnapshot, error) {
	if m.snapshot != nil {
		return m.snapshot(ctx, environmentID, project)
	}
	s := imageSnapshot{Running: map[string]string{}, Refs: map[string]string{}}
	rows, err := m.inventory(ctx, environmentID, project)
	if err != nil {
		return s, err
	}
	e, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return s, err
	}
	engine, err := containers.NewEngine(ctx, e, tls, m.Environments.AgentTransport)
	if err != nil {
		return s, err
	}
	defer engine.Close()
	for _, c := range rows {
		service := c.Labels["com.docker.compose.service"]
		if _, seen := s.Running[service]; seen {
			continue
		}
		s.Running[service] = c.ImageID
		ref := c.Image
		// The list shows an image ID once the reference has moved on; the
		// container's own configuration keeps the reference.
		if ref == "" || ref == c.ImageID || strings.HasPrefix(ref, "sha256:") || hexID.MatchString(ref) {
			var inspected struct{ Config struct{ Image string } }
			if b, err := engine.Call(ctx, "GET", "/containers/"+c.ID+"/json", nil); err == nil && json.Unmarshal(b, &inspected) == nil {
				ref = inspected.Config.Image
			}
		}
		s.Refs[service] = ref
	}
	b, err := engine.Call(ctx, "GET", "/images/json", nil)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s.Images)
	return s, err
}

// RunningImages are the references a Stack's services were started from.
func (m *Module) RunningImages(ctx context.Context, environmentID, project string) (map[string]string, error) {
	s, err := m.readImages(ctx, environmentID, project)
	return s.Refs, err
}

var hexID = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

// normalTag is the form the engine lists a tag in: Docker Hub's host and
// library/ dropped, latest when untagged.
func normalTag(ref string) string {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "docker.io/"), "index.docker.io/")
	ref = strings.TrimPrefix(ref, "library/")
	if i := strings.LastIndex(ref, ":"); i < 0 || i < strings.LastIndex(ref, "/") {
		ref += ":latest"
	}
	return ref
}

// repository is a tag's repository, for matching its registry digests.
func repository(tag string) string {
	if i := strings.LastIndex(tag, ":"); i > strings.LastIndex(tag, "/") {
		return tag[:i]
	}
	return tag
}

// version is the image with an ID, and the digest it has for ref's
// repository (or its first digest).
func (s imageSnapshot) version(id, ref string) ImageVersion {
	for _, img := range s.Images {
		if img.ID != id {
			continue
		}
		v := ImageVersion{ID: id}
		repo := repository(normalTag(ref))
		for _, d := range img.Digests {
			name, digest, _ := strings.Cut(d, "@")
			if v.Digest == "" || repository(normalTag(name+":x")) == repo {
				v.Digest = digest
			}
		}
		return v
	}
	if id == "" {
		return ImageVersion{}
	}
	return ImageVersion{ID: id}
}

// tagged is the image a reference names on the engine.
func (s imageSnapshot) tagged(ref string) ImageVersion {
	want := normalTag(ref)
	for _, img := range s.Images {
		for _, t := range img.Tags {
			if normalTag(t) == want {
				return s.version(img.ID, ref)
			}
		}
	}
	return ImageVersion{}
}

// comparePull reports each service's images from snapshots taken before and
// after a pull. declared are the Stack's services as saved (a Git Stack's
// may be empty); only lists the services pulled, all when empty.
func comparePull(declared []DeclaredService, only []string, before, after imageSnapshot) []PulledImage {
	services := map[string]DeclaredService{}
	for _, d := range declared {
		services[d.Name] = d
	}
	for name := range before.Running {
		if _, ok := services[name]; !ok {
			services[name] = DeclaredService{Name: name}
		}
	}
	names := make([]string, 0, len(services))
	for name := range services {
		if len(only) == 0 || slices.Contains(only, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	out := []PulledImage{}
	for _, name := range names {
		d := services[name]
		ref := before.Refs[name]
		if ref == "" && !strings.Contains(d.Image, "$") {
			ref = d.Image
		}
		p := PulledImage{Service: name, Image: ref}
		if running := before.Running[name]; running != "" {
			p.Running = before.version(running, ref)
		}
		switch {
		case ref == "" && d.Build:
			p.State = "built"
		case ref == "":
			p.State = "unknown"
		case strings.Contains(ref, "@"):
			p.State = "pinned"
		default:
			p.Before, p.After = before.tagged(ref), after.tagged(ref)
			switch {
			case p.After.ID == "" && d.Build:
				p.State = "built"
			case p.After.ID == "":
				p.State = "missing"
			case p.After.ID != p.Before.ID:
				p.State = "updated"
			default:
				p.State = "current"
			}
			p.Recreate = p.Running.ID != "" && p.After.ID != "" && p.Running.ID != p.After.ID
		}
		out = append(out, p)
	}
	return out
}

// pullProgress follows Compose pull's output for each service's state and
// reports it as WMI_PROGRESS lines, which executions show as progress.
type pullProgress struct {
	mu     sync.Mutex
	w      io.Writer
	line   []byte
	order  []string
	states map[string]string
	images map[string]string
}

var pullEvent = regexp.MustCompile(`^\s*(?:Image\s+)?(\S+)\s+(Pulling|Pulled|Skipped|Error|Warning|Interrupted)\b`)

func newPullProgress(w io.Writer, services []PulledImage) *pullProgress {
	p := &pullProgress{w: w, states: map[string]string{}, images: map[string]string{}}
	for _, s := range services {
		p.order = append(p.order, s.Service)
		p.images[s.Service] = s.Image
		p.states[s.Service] = "waiting"
		if s.State == "built" || s.State == "pinned" || s.State == "unknown" {
			p.states[s.Service] = "skipped"
		}
	}
	return p
}

func (p *pullProgress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, err := p.w.Write(b)
	p.line = append(p.line, b...)
	for {
		i := bytes.IndexAny(p.line, "\r\n")
		if i < 0 {
			break
		}
		p.observe(string(p.line[:i]))
		p.line = p.line[i+1:]
	}
	if len(p.line) > 4096 {
		p.line = p.line[len(p.line)-4096:]
	}
	return n, err
}

// observe moves a service on when a line names it or its image.
func (p *pullProgress) observe(line string) {
	match := pullEvent.FindStringSubmatch(line)
	if match == nil {
		return
	}
	state := map[string]string{"Pulling": "pulling", "Pulled": "pulled", "Skipped": "skipped", "Error": "failed", "Warning": "failed", "Interrupted": "failed"}[match[2]]
	changed := false
	for _, s := range p.order {
		if (s == match[1] || p.images[s] == match[1]) && p.states[s] != state {
			p.states[s], changed = state, true
		}
	}
	if changed {
		p.report("")
	}
}

// report writes the services' states on a progress line.
func (p *pullProgress) report(message string) {
	type item struct {
		Service string `json:"service"`
		Image   string `json:"image"`
		State   string `json:"state"`
	}
	items := []item{}
	done := 0
	for _, s := range p.order {
		items = append(items, item{s, p.images[s], p.states[s]})
		if p.states[s] != "waiting" && p.states[s] != "pulling" {
			done++
		}
	}
	percent := 100.0
	if len(p.order) > 0 {
		percent = float64(done*100) / float64(len(p.order))
	}
	if message == "" {
		message = fmt.Sprintf("%d of %d images done", done, len(p.order))
	}
	raw, _ := json.Marshal(map[string]any{"percent": percent, "message": message, "images": items})
	fmt.Fprintf(p.w, "\nWMI_PROGRESS %s\n", raw)
}

// state is a service's state from Compose's output so far.
func (p *pullProgress) state(service string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.states[service]
}

// finish settles every service still waiting or pulling.
func (p *pullProgress) finish(services []PulledImage, failed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range services {
		switch {
		case s.State == "updated":
			p.states[s.Service] = "updated"
		case s.State == "current" && p.states[s.Service] != "failed":
			p.states[s.Service] = "current"
		case p.states[s.Service] == "waiting" || p.states[s.Service] == "pulling":
			if failed {
				p.states[s.Service] = "failed"
			} else {
				p.states[s.Service] = "skipped"
			}
		}
	}
	p.report("Pull finished")
}

// pull runs Pull Images: compose.pull with Options.Pull, between two reads
// of the Server's images.
func (m *Module) pull(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in execution
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid saved Compose execution")
	}
	if in.Options == nil || !in.Options.Pull || in.StackID == "" {
		// Executions queued before Pull Images ran the vulnerability gate's
		// pull of missing images only.
		return m.execute(ctx, raw, out)
	}
	jobID := jobs.ExecutionID(ctx)
	if jobID == "" {
		jobID = jobs.Current(ctx)
	}
	declared := DeclaredServices(in.Definition)
	before, err := m.readImages(ctx, in.Environment.ID, in.Name)
	if err != nil {
		fmt.Fprintf(out, "Could not read the images on the Server before pulling: %v\n", err)
		before = imageSnapshot{}
	}
	planned := comparePull(declared, in.Options.Services, before, before)
	progress := newPullProgress(out, planned)
	progress.report("Pulling images")
	pullErr := m.execute(ctx, raw, progress)
	after, err := m.readImages(context.WithoutCancel(ctx), in.Environment.ID, in.Name)
	if err != nil {
		fmt.Fprintf(out, "Could not read the images on the Server after pulling: %v\n", err)
		after = imageSnapshot{}
	}
	result := PullResult{JobID: jobID, StackID: in.StackID, Services: comparePull(declared, in.Options.Services, before, after), PulledAt: time.Now().UTC()}
	if pullErr != nil {
		result.Failed = pullErr.Error()
	}
	// An image Compose skipped was never compared with its registry, so it
	// is not reported as the latest.
	for i, s := range result.Services {
		if s.State == "current" && progress.state(s.Service) == "skipped" {
			result.Services[i].State = "skipped"
		}
	}
	progress.finish(result.Services, pullErr != nil)
	changed := []string{}
	for _, s := range result.Services {
		if s.Recreate {
			changed = append(changed, s.Service)
		}
		switch s.State {
		case "updated":
			fmt.Fprintf(out, "%s: pulled a newer %s (%s → %s).\n", s.Service, s.Image, shortImage(s.Before), shortImage(s.After))
		case "current":
			fmt.Fprintf(out, "%s: %s is already the latest.\n", s.Service, s.Image)
		case "skipped":
			fmt.Fprintf(out, "%s: Compose skipped %s, so it was not checked for a newer image.\n", s.Service, s.Image)
		}
	}
	if len(changed) > 0 {
		fmt.Fprintf(out, "Recreate %s to run the pulled images.\n", strings.Join(changed, ", "))
	}
	if m.DB != nil && jobID != "" {
		m.savePull(context.WithoutCancel(ctx), result)
	}
	if m.RefreshUpdates != nil {
		refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		if err := m.RefreshUpdates(refresh, in.Environment.ID, true); err != nil {
			fmt.Fprintf(out, "Could not refresh image updates: %v\n", err)
		}
		cancel()
	}
	return pullErr
}

// shortImage shortens an image's digest, or its ID without one.
func shortImage(v ImageVersion) string {
	s := v.Digest
	if s == "" {
		s = v.ID
	}
	if s == "" {
		return "none"
	}
	s = strings.TrimPrefix(s, "sha256:")
	return s[:min(12, len(s))]
}

func (m *Module) savePull(ctx context.Context, r PullResult) {
	raw, _ := json.Marshal(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO stack_image_pulls(job_id,stack_id,pulled_at,result) VALUES($1::uuid,$2::uuid,$3,$4) ON CONFLICT(job_id) DO UPDATE SET result=$4,pulled_at=$3`, r.JobID, r.StackID, r.PulledAt, raw); err != nil {
		return
	}
	// The last ten pulls of each Stack are kept.
	_, _ = tx.Exec(ctx, `DELETE FROM stack_image_pulls WHERE stack_id=$1::uuid AND job_id NOT IN (SELECT job_id FROM stack_image_pulls WHERE stack_id=$1::uuid ORDER BY pulled_at DESC LIMIT 10)`, r.StackID)
	_ = live.Publish(ctx, tx, "/stacks/"+r.StackID+"/pull")
	_ = tx.Commit(ctx)
}

// pullResult reads one pull's result, for its execution.
func (m *Module) pullResult(ctx context.Context, jobID string) json.RawMessage {
	var raw json.RawMessage
	if m.DB.QueryRow(ctx, `SELECT result FROM stack_image_pulls WHERE job_id::text=$1`, jobID).Scan(&raw) != nil {
		return nil
	}
	return raw
}

// latestPull returns a Stack's latest Pull Images result, or the one of
// ?job=<execution>.
func (m *Module) latestPull(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var exists bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stacks WHERE id::text=$1)`, id).Scan(&exists) != nil || !exists {
		platform.Error(w, 404, "Stack not found")
		return
	}
	job := r.URL.Query().Get("job")
	if job != "" && !pullJobID.MatchString(job) {
		platform.Error(w, 400, "Invalid execution")
		return
	}
	var raw json.RawMessage
	err := m.DB.QueryRow(r.Context(), `SELECT result FROM stack_image_pulls WHERE stack_id::text=$1 AND ($2='' OR job_id::text=$2) ORDER BY pulled_at DESC LIMIT 1`, id, job).Scan(&raw)
	if err != nil {
		platform.JSON(w, 200, nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
