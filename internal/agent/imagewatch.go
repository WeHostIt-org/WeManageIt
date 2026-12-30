package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/imageref"
)

// The supply chain rules for containers that start without a deployment
// through Core (agentprotocol.ImageRulesTask): the agent keeps the rules Core
// sent, looks at every container that starts, and asks Core about an image
// the rules do not accept yet. While Core cannot be reached, the kept rules
// decide, and Core hears of it later.

const (
	// imageEvery is how often a refused start is told again for the same
	// container and image.
	imageEvery = time.Hour
	// imageSave is how often the time up to which starts were seen is kept.
	imageSave = 5 * time.Minute
	// imagePending bounds the starts kept for Core.
	imagePending = 200
	// imageParallel bounds the starts looked at at once.
	imageParallel = 4
)

type imageWatch struct {
	c    *Client
	file string
	now  func() time.Time
	// post asks Core; tests replace it. retry is the pause between tries.
	post  func(ctx context.Context, in agentprotocol.ImageStarts) (agentprotocol.ImageVerdicts, int, error)
	retry time.Duration

	changed chan struct{}
	mu      sync.Mutex
	kept    imageState
	// told are the starts reported lately, and handled the ones looked at.
	told    map[string]time.Time
	handled map[string]time.Time
	// made are containers created through this agent, whose first start is
	// part of work Core has checked already, or does not check.
	made  map[string]time.Time
	saved time.Time
}

// imageState is what outlives the agent.
type imageState struct {
	Rules agentprotocol.ImageRules `json:"rules"`
	// Seen is the time up to which starts were looked at.
	Seen    time.Time                  `json:"seen"`
	Pending []agentprotocol.ImageStart `json:"pending"`
}

// createdContainers notes the containers the agent creates through Docker's
// API, for a task of Core's or by itself. Compose does not go through it.
type createdContainers struct {
	next  http.RoundTripper
	watch *imageWatch
}

func (t *createdContainers) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.next.RoundTrip(r)
	if err != nil || res.StatusCode != http.StatusCreated || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/containers/create") {
		return res, err
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(raw))
	var created struct{ ID string }
	if json.Unmarshal(raw, &created) == nil && created.ID != "" {
		t.watch.mu.Lock()
		t.watch.made[created.ID] = t.watch.now()
		t.watch.mu.Unlock()
	}
	return res, nil
}

func newImageWatch(c *Client) *imageWatch {
	w := &imageWatch{c: c, file: filepath.Join(filepath.Dir(c.config.StateFile), "image-rules.json"), now: time.Now, retry: 5 * time.Second,
		changed: make(chan struct{}, 1), told: map[string]time.Time{}, handled: map[string]time.Time{}, made: map[string]time.Time{}}
	c.docker.Transport = &createdContainers{next: c.docker.Transport, watch: w}
	w.post = func(ctx context.Context, in agentprotocol.ImageStarts) (agentprotocol.ImageVerdicts, int, error) {
		var out agentprotocol.ImageVerdicts
		status, err := c.post(ctx, "images/started", in, &out, true)
		return out, status, err
	}
	if raw, err := os.ReadFile(w.file); err == nil {
		if json.Unmarshal(raw, &w.kept) != nil {
			w.kept = imageState{}
		}
	}
	return w
}

// save keeps the state; the lock is held.
func (w *imageWatch) save() {
	raw, err := json.Marshal(w.kept)
	if err == nil {
		tmp := w.file + ".tmp"
		if err = os.WriteFile(tmp, raw, 0600); err == nil {
			err = os.Rename(tmp, w.file)
		}
	}
	if err != nil {
		slog.Warn("The supply chain rules could not be kept; they are lost when the agent restarts", "error", err)
	}
	w.saved = w.now()
}

// set takes new rules from Core.
func (w *imageWatch) set(rules agentprotocol.ImageRules) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if rules.Mode == agentprotocol.ImageStartsAllow {
		w.kept.Seen, w.kept.Pending = time.Time{}, nil
	} else if w.kept.Seen.IsZero() {
		// What runs already is not a start.
		w.kept.Seen = w.now()
	}
	if w.kept.Rules.Revision != rules.Revision {
		w.told = map[string]time.Time{}
	}
	w.kept.Rules = rules
	w.save()
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

func (w *imageWatch) on() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.kept.Rules.Mode == agentprotocol.ImageStartsWarn || w.kept.Rules.Mode == agentprotocol.ImageStartsStop
}

// imageRules answers an ImageRulesTask.
func (c *Client) imageRules(task agentprotocol.Task, out io.Writer) error {
	var in agentprotocol.ImageRules
	if err := json.Unmarshal(task.Body, &in); err != nil {
		return err
	}
	c.images.set(in)
	return json.NewEncoder(out).Encode(agentprotocol.ImageRulesReply{Revision: in.Revision})
}

// run watches Docker while there are rules to hold starts to.
func (w *imageWatch) run(ctx context.Context) {
	for ctx.Err() == nil {
		if !w.on() {
			select {
			case <-ctx.Done():
			case <-w.changed:
			}
			continue
		}
		w.watch(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(w.retry):
		}
	}
}

// watch looks at what started since the agent last looked, then at every
// start, until Docker's events end or the rules are switched off.
func (w *imageWatch) watch(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var work sync.WaitGroup
	defer work.Wait()
	slots := make(chan struct{}, imageParallel)
	look := func(id string) {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		work.Add(1)
		go func() {
			defer func() { <-slots; work.Done() }()
			w.started(ctx, id)
		}()
	}
	from := w.now()
	filters := url.QueryEscape(`{"event":["start"],"type":["container"]}`)
	events, err := w.c.dockerStream(ctx, "GET", "/events?since="+strconv.FormatInt(from.Unix(), 10)+"&filters="+filters, nil, "")
	if err != nil {
		return
	}
	// Closing the stream ends the read below.
	stop := context.AfterFunc(ctx, func() { events.Close() })
	defer func() { stop(); events.Close() }()
	var running []listedContainer
	if err = w.c.dockerJSON(ctx, "GET", "/containers/json", nil, &running); err != nil {
		return
	}
	for _, c := range running {
		look(c.ID)
	}
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.changed:
				if !w.on() {
					cancel()
					return
				}
			case <-t.C:
				w.keepUp(ctx)
			}
		}
	}()
	w.keepUp(ctx)
	d := json.NewDecoder(events)
	for {
		var e struct {
			Action string
			Actor  struct{ ID string }
		}
		if err := d.Decode(&e); err != nil {
			return
		}
		if e.Action == "start" && e.Actor.ID != "" {
			look(e.Actor.ID)
		}
	}
}

// keepUp tells Core what was decided without it, and keeps the time up to
// which starts were seen.
func (w *imageWatch) keepUp(ctx context.Context) {
	w.mu.Lock()
	pending, revision := slices.Clone(w.kept.Pending), w.kept.Rules.Revision
	now := w.now()
	for _, seen := range []map[string]time.Time{w.told, w.handled, w.made} {
		for k, at := range seen {
			if now.Sub(at) > imageEvery {
				delete(seen, k)
			}
		}
	}
	// Not past the start being looked at now.
	if seen := now.Add(-3 * time.Minute); seen.After(w.kept.Seen) && now.Sub(w.saved) >= imageSave {
		w.kept.Seen = seen
		w.save()
	}
	w.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	pending = pending[:min(len(pending), 20)]
	if _, _, err := w.post(ctx, agentprotocol.ImageStarts{Revision: revision, Starts: pending}); err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.kept.Pending = slices.DeleteFunc(w.kept.Pending, func(s agentprotocol.ImageStart) bool { return slices.Contains(pending, s) })
	w.save()
}

// started looks at one container that runs.
func (w *imageWatch) started(ctx context.Context, id string) {
	var ct struct {
		ID, Name, Image string
		Config          struct {
			Image  string
			Labels map[string]string
		}
		State struct {
			Running   bool
			StartedAt time.Time
		}
	}
	if err := w.c.dockerJSON(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil, &ct); err != nil || !ct.State.Running || w.c.ownContainer(ct.ID) {
		return
	}
	key := ct.ID + ct.State.StartedAt.String()
	w.mu.Lock()
	_, done := w.handled[key]
	old := !ct.State.StartedAt.After(w.kept.Seen)
	w.handled[key] = w.now()
	_, made := w.made[ct.ID]
	delete(w.made, ct.ID)
	rules := w.kept.Rules
	w.mu.Unlock()
	if done || old || made {
		return
	}
	concerns, block, _ := rules.Concerns(ct.Image, w.names(ctx, ct.Config.Image, ct.Image))
	if !concerns {
		return
	}
	start := agentprotocol.ImageStart{Container: ct.ID, Name: strings.TrimPrefix(ct.Name, "/"), Reference: ct.Config.Image, ImageID: ct.Image, At: ct.State.StartedAt}
	accepted, known := w.ask(ctx, rules, start, block)
	if ctx.Err() != nil {
		return
	}
	if !known {
		accepted = !block
	}
	if !accepted && rules.Mode == agentprotocol.ImageStartsStop && !keepsRunning(ct.Config.Labels) {
		err := w.c.dockerJSON(ctx, "POST", "/containers/"+url.PathEscape(ct.ID)+"/stop", nil, nil)
		start.Stopped = err == nil
		if err != nil {
			slog.WarnContext(ctx, "A container whose image the supply chain rules refuse could not be stopped", "container", start.Name, "image", start.Reference, "error", err)
		} else {
			slog.WarnContext(ctx, "Stopped a container: the supply chain rules refuse its image", "container", start.Name, "image", start.Reference)
		}
	}
	if known && !start.Stopped {
		return
	}
	// Core hears what was decided without it, and what was stopped.
	start.Decided = !known
	w.mu.Lock()
	defer w.mu.Unlock()
	w.kept.Pending = append(w.kept.Pending, start)
	if over := len(w.kept.Pending) - imagePending; over > 0 {
		w.kept.Pending = slices.Delete(w.kept.Pending, 0, over)
	}
	w.save()
}

// names are the repositories an image goes by on this server: the one the
// container names, and unless it was pulled under that, the others.
func (w *imageWatch) names(ctx context.Context, reference, id string) []string {
	own, _, _ := imageref.Split(reference)
	own = imageref.Full(own)
	var image struct{ RepoDigests []string }
	if w.c.dockerJSON(ctx, "GET", "/images/"+url.PathEscape(id)+"/json", nil, &image) != nil {
		return []string{own}
	}
	names := []string{}
	for _, d := range image.RepoDigests {
		name, _, _ := imageref.Split(d)
		if name = imageref.Full(name); name == own {
			return []string{own}
		}
		names = append(names, name)
	}
	if !strings.HasPrefix(id, reference) && !strings.HasPrefix(strings.TrimPrefix(id, "sha256:"), reference) {
		names = append(names, own)
	}
	return names
}

// ask asks Core about a start; known is false when Core did not answer.
// Core may have to read a registry first, which takes longer than one
// request may: it goes on, and a later try finds the result.
func (w *imageWatch) ask(ctx context.Context, rules agentprotocol.ImageRules, start agentprotocol.ImageStart, block bool) (accepted, known bool) {
	key := start.Container + start.ImageID
	w.mu.Lock()
	_, told := w.told[key]
	w.mu.Unlock()
	if told && (rules.Mode != agentprotocol.ImageStartsStop || !block) {
		return true, true
	}
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return false, false
			case <-time.After(w.retry):
			}
		}
		out, status, err := w.post(ctx, agentprotocol.ImageStarts{Revision: rules.Revision, Starts: []agentprotocol.ImageStart{start}})
		if err != nil || len(out.Verdicts) != 1 {
			// A Core that does not know these posts will not learn it soon.
			if status >= 400 && status < 500 {
				break
			}
			continue
		}
		w.mu.Lock()
		w.told[key] = w.now()
		// Until Core sends its rules again, which then have it too.
		if accepted = out.Verdicts[0].Accepted; accepted && block && w.kept.Rules.Revision == rules.Revision && !slices.Contains(w.kept.Rules.Accepted, start.ImageID) {
			w.kept.Rules.Accepted = append(slices.Clone(w.kept.Rules.Accepted), start.ImageID)
		}
		w.mu.Unlock()
		return accepted, true
	}
	return false, false
}

// keepsRunning reports containers that are only reported: a Swarm would
// start its task again and again, and WeManageIt's own have to run for
// anybody to change a rule.
func keepsRunning(labels map[string]string) bool {
	if labels["com.docker.swarm.task.id"] != "" {
		return true
	}
	switch labels["com.docker.compose.project"] {
	case "wemanageit", "wemanageit-agent", "wemanageit-demo":
		return true
	}
	return false
}
