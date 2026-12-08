// Package selfupgrade upgrades a WeManageIt container (Core or an agent)
// that runs the :latest image, from inside the application.
//
// A container cannot replace itself, so the requester pulls the new image
// and starts a short-lived helper container from it, with the Docker socket
// mounted. The helper (the image's own binary, run as `upgrade-self`)
// replaces the target with a copy running the new image, waits until it is
// healthy, and removes the old container; when the new one does not become
// healthy it puts the old one back. Its output stays in its log, which the
// requester reads, with its exit code, once it has finished.
package selfupgrade

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
)

// Labels on helper containers.
const (
	LabelRole   = "org.wemanageit.upgrade"
	LabelID     = "org.wemanageit.upgrade.id"
	LabelTarget = "org.wemanageit.upgrade.target"
	LabelTo     = "org.wemanageit.upgrade.to"
	// VersionLabel is the release an image was built for.
	VersionLabel = "org.opencontainers.image.version"
)

// Command is the argument that runs the helper.
const Command = "upgrade-self"

// Durations, shortened in tests.
var (
	Settle        = 3 * time.Second
	HealthTimeout = 3 * time.Minute
	SteadyFor     = 20 * time.Second
	poll          = 2 * time.Second
)

var ownID = regexp.MustCompile(`/([0-9a-f]{64})/(?:userdata/)?(?:hostname|hosts|resolv\.conf)\s`)

// ParseMountinfo finds the container ID in /proc/self/mountinfo: Docker and
// Podman bind-mount the container's hostname, hosts and resolv.conf from a
// directory named after it.
func ParseMountinfo(mountinfo string) string {
	if m := ownID.FindStringSubmatch(mountinfo); m != nil {
		return m[1]
	}
	return ""
}

// OwnContainer is the ID of the container this process runs in, or empty
// outside a container.
func OwnContainer() string {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	return ParseMountinfo(string(b))
}

// Eligible reports whether an image reference follows the newest release:
// tagged latest or untagged, and not pinned to a digest. Otherwise reason
// says why not.
func Eligible(image string) (ok bool, reason string) {
	if image == "" {
		return false, "The image is not known"
	}
	if strings.Contains(image, "@") {
		return false, "The image is pinned to a digest; upgrade it where it is deployed"
	}
	name := image[strings.LastIndex(image, "/")+1:]
	if i := strings.LastIndex(name, ":"); i >= 0 && name[i+1:] != "latest" {
		return false, "The image is pinned to " + name[i+1:] + "; change the tag where it is deployed, or use :latest to upgrade from here"
	}
	return true, ""
}

// Target is a container to upgrade.
type Target struct {
	ID, Name string
	// Image is the reference it was created from; ImageID what it runs.
	Image, ImageID string
	// Socket is where the container reaches the engine: SocketSource on the
	// host, SocketTarget inside the container.
	SocketSource, SocketTarget string
}

// Inspect reads a container to upgrade.
func Inspect(ctx context.Context, e *containers.Engine, id string) (Target, error) {
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return Target{}, err
	}
	var in struct {
		ID     string `json:"Id"`
		Name   string
		Image  string
		Config struct{ Image string }
		Mounts []struct{ Type, Source, Destination string }
	}
	if err = json.Unmarshal(b, &in); err != nil {
		return Target{}, err
	}
	t := Target{ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Image: in.Config.Image, ImageID: in.Image}
	for _, m := range in.Mounts {
		if m.Type == "bind" && (strings.HasSuffix(m.Destination, "/docker.sock") || strings.HasSuffix(m.Destination, "/podman.sock")) {
			t.SocketSource, t.SocketTarget = m.Source, m.Destination
		}
	}
	return t, nil
}

// Pull pulls image, with auth as X-Registry-Auth when set, writing progress
// to out.
func Pull(ctx context.Context, e *containers.Engine, image, auth string, out io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, "POST", e.Base+e.Prefix+"/images/create?fromImage="+url.QueryEscape(image), nil)
	if err != nil {
		return err
	}
	if auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
	}
	client := *e.HTTP
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var msg struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(b, &msg)
		return fmt.Errorf("The pull of %s failed: %s", image, strings.TrimSpace(msg.Message))
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	last := ""
	for scanner.Scan() {
		var event struct{ Status, Error string }
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		if event.Error != "" {
			return fmt.Errorf("The pull of %s failed: %s", image, event.Error)
		}
		// Layer progress is noise; keep the summary lines.
		if event.Status != "" && event.Status != last && !strings.HasPrefix(event.Status, "Downloading") && !strings.HasPrefix(event.Status, "Extracting") && !strings.HasPrefix(event.Status, "Waiting") {
			fmt.Fprintln(out, event.Status)
			last = event.Status
		}
	}
	return scanner.Err()
}

// Repository is an image reference without its tag or digest, and Tag its
// tag (latest when it has none).
func Repository(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

// Tag is an image reference's tag, latest when it has none.
func Tag(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[i+1:]
	}
	return "latest"
}

// LocalImage is a local image: its ID, the release it was built for, and
// the registry digests it was pulled by.
type LocalImage struct {
	ID, Version string
	RepoDigests []string
}

// HasDigest reports whether the image was pulled by digest (sha256:…).
func (i LocalImage) HasDigest(digest string) bool {
	for _, d := range i.RepoDigests {
		if strings.HasSuffix(d, "@"+digest) {
			return true
		}
	}
	return false
}

// Image reads a local image.
func Image(ctx context.Context, e *containers.Engine, ref string) (LocalImage, error) {
	b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(ref)+"/json", nil)
	if err != nil {
		return LocalImage{}, err
	}
	var img struct {
		ID          string `json:"Id"`
		RepoDigests []string
		Config      struct{ Labels map[string]string }
	}
	if err = json.Unmarshal(b, &img); err != nil {
		return LocalImage{}, err
	}
	return LocalImage{ID: img.ID, Version: img.Config.Labels[VersionLabel], RepoDigests: img.RepoDigests}, nil
}

// TagImage tags the local image ref as image (repository:tag), so that the
// helper, which runs image, uses what was pulled by digest.
func TagImage(ctx context.Context, e *containers.Engine, ref, image string) error {
	_, err := e.Call(ctx, "POST", "/images/"+url.PathEscape(ref)+"/tag?repo="+url.QueryEscape(Repository(image))+"&tag="+url.QueryEscape(Tag(image)), nil)
	return err
}

// StartHelper starts the helper from imageID (the pulled image) to replace
// t, labelled with the upgrade's id and the version it installs.
func StartHelper(ctx context.Context, e *containers.Engine, t Target, imageID, id, to string) (string, error) {
	if t.SocketSource == "" {
		return "", errors.New("The container has no Docker socket mounted, which the upgrade needs")
	}
	config := map[string]any{
		"Image":  imageID,
		"Cmd":    []string{Command, "-container", t.ID, "-image", t.Image, "-socket", t.SocketTarget},
		"Labels": map[string]string{LabelRole: "helper", LabelID: id, LabelTarget: t.Name, LabelTo: to},
		"HostConfig": map[string]any{
			"Binds":         []string{t.SocketSource + ":" + t.SocketTarget},
			"RestartPolicy": map[string]any{"Name": "no"},
			"NetworkMode":   "none",
		},
	}
	name := "wmi-upgrade-" + strings.ReplaceAll(id, "-", "")[:12]
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape(name), config)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return "", errors.New("Docker did not create the upgrade helper")
	}
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		_, _ = e.Call(context.Background(), "DELETE", "/containers/"+created.ID+"?force=true", nil)
		return "", err
	}
	return created.ID, nil
}

// Helper is a helper container and, once it has exited, its outcome.
type Helper struct {
	Container, ID, Target, To string
	Running                   bool
	ExitCode                  int
	Log                       string
}

// Helpers lists the helper containers on an engine.
func Helpers(ctx context.Context, e *containers.Engine) ([]Helper, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {LabelRole + "=helper"}})
	b, err := e.Call(ctx, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(filters)), nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID     string `json:"Id"`
		State  string
		Labels map[string]string
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	out := []Helper{}
	for _, c := range list {
		h := Helper{Container: c.ID, ID: c.Labels[LabelID], Target: c.Labels[LabelTarget], To: c.Labels[LabelTo], Running: c.State == "running" || c.State == "created" || c.State == "restarting"}
		if !h.Running {
			var state struct{ State struct{ ExitCode int } }
			if b, err := e.Call(ctx, "GET", "/containers/"+c.ID+"/json", nil); err == nil && json.Unmarshal(b, &state) == nil {
				h.ExitCode = state.State.ExitCode
			}
			if b, err := e.Call(ctx, "GET", "/containers/"+c.ID+"/logs?stdout=true&stderr=true&tail=300", nil); err == nil {
				h.Log = containers.DecodeLogs(b)
			}
		}
		out = append(out, h)
	}
	return out, nil
}

// Remove deletes a finished helper.
func Remove(ctx context.Context, e *containers.Engine, container string) error {
	_, err := e.Call(ctx, "DELETE", "/containers/"+url.PathEscape(container)+"?force=true", nil)
	return err
}

// Main runs the helper from the command line (args after Command) and
// returns the process exit code.
func Main(args []string) int {
	flags := flag.NewFlagSet(Command, flag.ContinueOnError)
	container := flags.String("container", "", "Container to upgrade")
	image := flags.String("image", "", "Image reference to run, already pulled")
	socket := flags.String("socket", "/var/run/docker.sock", "Docker socket")
	if err := flags.Parse(args); err != nil || *container == "" || *image == "" {
		fmt.Fprintln(os.Stderr, "Usage: upgrade-self -container <id> -image <reference> [-socket <path>]")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	e, err := containers.NewEngine(ctx, environments.Environment{Name: "local", Endpoint: "unix://" + *socket}, nil)
	if err != nil {
		fmt.Fprintln(os.Stdout, "Cannot reach Docker:", err)
		return 1
	}
	defer e.Close()
	if err = Run(ctx, e, *container, *image, os.Stdout); err != nil {
		fmt.Fprintln(os.Stdout, err)
		return 1
	}
	return 0
}

type state struct {
	Name       string
	Image      string
	HostConfig struct{ RestartPolicy map[string]any }
	State      struct {
		Status     string
		Running    bool
		Restarting bool
		ExitCode   int
		Health     *struct{ Status string }
	}
	RestartCount int
}

func read(ctx context.Context, e *containers.Engine, id string) (state, error) {
	var s state
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil)
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	s.Name = strings.TrimPrefix(s.Name, "/")
	return s, err
}

// Run replaces container with a copy running image, waits until it is
// healthy, and removes the original; when it does not become healthy, it
// restores the original and returns why.
func Run(ctx context.Context, e *containers.Engine, container, image string, out io.Writer) error {
	// Let the requester finish answering before it is stopped.
	time.Sleep(Settle)
	// Core's helper adds Valkey first when the Core it replaces has none;
	// when that fails, Core is not touched.
	valkey, add, err := prepareValkey(ctx, e, container, out)
	if err != nil {
		return err
	}
	err = replace(ctx, e, container, image, add, out)
	if valkey != nil {
		if err != nil {
			fmt.Fprintf(out, "The Valkey container %s and its password volume %s were left in place; they are harmless, and the next upgrade reuses them.\n", valkey.Container, valkey.Volume)
		} else {
			composeFollowUp(valkey, out)
		}
	}
	return err
}

// Replace is Run without the wait for the requester: Core uses it to move
// its database container to another image.
func Replace(ctx context.Context, e *containers.Engine, container, image string, out io.Writer) error {
	return replace(ctx, e, container, image, containers.SwapAdditions{}, out)
}

func replace(ctx context.Context, e *containers.Engine, container, image string, add containers.SwapAdditions, out io.Writer) error {
	old, err := read(ctx, e, container)
	if err != nil {
		return fmt.Errorf("Cannot read the container to upgrade: %w", err)
	}
	fmt.Fprintf(out, "Replacing %s with %s.\n", old.Name, image)
	backup, err := containers.SwapImageAdding(ctx, e, container, image, add, out)
	if err != nil {
		return fmt.Errorf("The upgrade did not complete and the previous version was kept: %w", err)
	}
	fmt.Fprintf(out, "Waiting for %s to become healthy.\n", old.Name)
	if err = waitHealthy(ctx, e, old.Name); err == nil {
		if _, err := e.Call(ctx, "DELETE", "/containers/"+url.PathEscape(backup)+"?v=false", nil); err != nil {
			fmt.Fprintf(out, "Upgraded, but the previous container %s could not be removed: %s\n", backup, err)
		}
		fmt.Fprintf(out, "Upgraded %s.\n", old.Name)
		return nil
	}
	fmt.Fprintf(out, "%s. Restoring the previous version.\n", err)
	recovery, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if rollbackErr := rollback(recovery, e, old, backup); rollbackErr != nil {
		return fmt.Errorf("The new version did not become healthy (%s) and the previous one could not be restored: %w. Start %s by hand", err, rollbackErr, backup)
	}
	return fmt.Errorf("The new version did not become healthy (%s); the previous version was restored", err)
}

// waitHealthy waits until the container reports healthy or, without a
// health check, runs steadily for SteadyFor.
func waitHealthy(ctx context.Context, e *containers.Engine, name string) error {
	deadline := time.Now().Add(HealthTimeout)
	var since time.Time
	restarts := -1
	for time.Now().Before(deadline) {
		s, err := read(ctx, e, name)
		switch {
		case err != nil:
			since = time.Time{}
		case s.State.Health != nil && s.State.Health.Status == "healthy":
			return nil
		case s.State.Health != nil && s.State.Health.Status == "unhealthy":
			return errors.New("The new container reports unhealthy")
		case !s.State.Running && !s.State.Restarting && s.State.Status == "exited":
			return fmt.Errorf("The new container exited with code %d", s.State.ExitCode)
		case s.State.Health == nil && s.State.Running:
			if restarts != s.RestartCount {
				restarts, since = s.RestartCount, time.Now()
			} else if time.Since(since) >= SteadyFor {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
	return errors.New("The new container did not become healthy in time")
}

// rollback removes the replacement (named like the original) and puts the
// original, kept as backup, back in its place.
func rollback(ctx context.Context, e *containers.Engine, old state, backup string) error {
	name := url.PathEscape(old.Name)
	_, _ = e.Call(ctx, "POST", "/containers/"+name+"/stop?t=10", nil)
	if _, err := e.Call(ctx, "DELETE", "/containers/"+name+"?v=false", nil); err != nil {
		return err
	}
	if _, err := e.Call(ctx, "POST", "/containers/"+url.PathEscape(backup)+"/rename?name="+url.QueryEscape(old.Name), nil); err != nil {
		return err
	}
	if _, err := e.Call(ctx, "POST", "/containers/"+name+"/update", map[string]any{"RestartPolicy": old.HostConfig.RestartPolicy}); err != nil {
		return err
	}
	_, err := e.Call(ctx, "POST", "/containers/"+name+"/start", nil)
	return err
}
