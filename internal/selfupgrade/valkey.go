package selfupgrade

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
)

// Core requires Valkey. An in-app upgrade of Core from a release that ran
// without it adds one when Core runs as a plain Docker (or Compose)
// container: the upgrade helper, which runs the new image, starts a Valkey
// container equivalent to the Compose files' valkey service on Core's
// network, with a random password in a small named volume, and starts the
// new Core with VALKEY_ADDR and VALKEY_PASSWORD_FILE pointing at them.
// Nothing is added when Core's configuration already names a Valkey.

// ValkeyImage is the image the Compose files' valkey service runs (a test
// checks compose.yaml).
const ValkeyImage = "valkey/valkey:9.1.3-alpine@sha256:bf09d58e96d6b4524a15396b65b242bbe18beebbcc15a04d8ee75ddac62fae0b"

const (
	// LabelValkey marks what the upgrade created: server (the Valkey
	// container), password (its volume) or init (the short-lived container
	// that writes the password into the volume).
	LabelValkey = "org.wemanageit.valkey"
	// ValkeyMarker is set on a Core whose Valkey an upgrade added, to the
	// Valkey container's name. Core then tells administrators that the
	// Compose file still lacks the valkey service; recreating Core from a
	// fixed file drops the variable and the notice with it.
	ValkeyMarker = "WMI_VALKEY_PROVISIONED"
	// ValkeySecretDir is where the password volume is mounted, read-only, in
	// Core and in Valkey; ValkeyPasswordFile is the password in it.
	ValkeySecretDir    = "/run/wmi-valkey"
	ValkeyPasswordFile = ValkeySecretDir + "/password"
	valkeyMemory       = "256mb"
	valkeyAlias        = "valkey"
	manualSteps        = "add Valkey by hand as docs/UPGRADES.md describes (Next release: Valkey is required), then upgrade again"
)

// ValkeyTimeout is how long a new Valkey has to report healthy; shortened
// in tests.
var ValkeyTimeout = 2 * time.Minute

// valkeyCommand runs Valkey as the Compose files do: the password goes into
// a config file on a tmpfs, never on a command line or in the environment.
var valkeyCommand = []string{"sh", "-c", "umask 077 && printf 'requirepass \"%s\"\\n' \"$(cat " + ValkeyPasswordFile + ")\" > /run/valkey/valkey.conf && chown valkey:valkey /run/valkey/valkey.conf && exec docker-entrypoint.sh valkey-server /run/valkey/valkey.conf --save '' --appendonly no --maxmemory " + valkeyMemory + " --maxmemory-policy noeviction"}

// Core is the container an upgrade replaces, as far as Valkey is concerned.
type Core struct {
	ID, Name    string
	Env         []string
	Labels      map[string]string
	NetworkMode string
	// Networks are the networks Core is attached to.
	Networks []string
}

// InspectCore reads what PlanValkey needs from a container.
func InspectCore(ctx context.Context, e *containers.Engine, id string) (Core, error) {
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return Core{}, err
	}
	var in struct {
		ID     string `json:"Id"`
		Name   string
		Config struct {
			Env    []string
			Labels map[string]string
		}
		HostConfig      struct{ NetworkMode string }
		NetworkSettings struct{ Networks map[string]json.RawMessage }
	}
	if err = json.Unmarshal(b, &in); err != nil {
		return Core{}, err
	}
	c := Core{ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Env: in.Config.Env, Labels: in.Config.Labels, NetworkMode: in.HostConfig.NetworkMode}
	for name := range in.NetworkSettings.Networks {
		c.Networks = append(c.Networks, name)
	}
	return c, nil
}

func (c Core) env(name string) string {
	for _, v := range c.Env {
		if k, val, ok := strings.Cut(v, "="); ok && k == name {
			return val
		}
	}
	return ""
}

// ValkeyConfigured reports whether Core's configuration names a Valkey.
func (c Core) ValkeyConfigured() bool {
	return c.env("VALKEY_ADDR") != "" || c.env("VALKEY_URL") != ""
}

// ValkeyPlan is the Valkey an upgrade adds.
type ValkeyPlan struct {
	// Container and Volume are the names of the Valkey container and of the
	// volume with its password.
	Container, Volume string
	// Networks are Core's networks Valkey joins, with the alias valkey.
	Networks []string
	// Labels go on the container: Core's Compose project's, so a later
	// `docker compose up` with a file that has the valkey service recreates
	// it instead of failing on its name.
	Labels map[string]string
	// Project is Core's Compose project and ConfigFiles its files, when Core
	// runs under Compose.
	Project, ConfigFiles string
}

// Compose labels.
const (
	composeProject     = "com.docker.compose.project"
	composeService     = "com.docker.compose.service"
	composeNumber      = "com.docker.compose.container-number"
	composeOneoff      = "com.docker.compose.oneoff"
	composeWorkingDir  = "com.docker.compose.project.working_dir"
	composeConfigFiles = "com.docker.compose.project.config_files"
	composeEnvFile     = "com.docker.compose.project.environment_file"
	composeVersion     = "com.docker.compose.version"
)

// PlanValkey decides what an upgrade of c adds: nothing (nil) when its
// configuration names a Valkey, a plan when it runs as a Docker container
// Valkey can join, and an error, before anything changes, for setups the
// upgrade cannot add Valkey to.
func PlanValkey(c Core) (*ValkeyPlan, error) {
	if c.ValkeyConfigured() {
		return nil, nil
	}
	refuse := func(why string) error {
		return fmt.Errorf("This version of Core requires Valkey, and %s, so the upgrade cannot add it. Core was not changed; %s", why, manualSteps)
	}
	switch {
	case c.Labels["com.docker.swarm.service.id"] != "" || c.Labels["com.docker.stack.namespace"] != "":
		return nil, refuse("Core runs as a Docker Swarm service")
	case c.Labels["io.kubernetes.pod.name"] != "" || c.env("KUBERNETES_SERVICE_HOST") != "":
		return nil, refuse("Core runs on Kubernetes")
	case c.NetworkMode == "host" || c.NetworkMode == "none" || strings.HasPrefix(c.NetworkMode, "container:"):
		return nil, refuse("Core's container uses network mode " + c.NetworkMode + ", which another container cannot join by name")
	}
	p := &ValkeyPlan{Container: "wmi-valkey", Volume: "wmi-valkey-secret", Labels: map[string]string{LabelValkey: "server"}}
	project := c.Labels[composeProject]
	networks := []string{}
	for _, n := range c.Networks {
		// Docker's default bridge has no names to resolve.
		if n != "bridge" && n != "host" && n != "none" {
			networks = append(networks, n)
		}
	}
	if project != "" {
		// Compose names containers project-service-number (v2) or
		// project_service_number (v1); follow Core's own name.
		sep := "-"
		if service := c.Labels[composeService]; service != "" && strings.HasPrefix(c.Name, project+"_"+service+"_") {
			sep = "_"
		}
		p.Project, p.ConfigFiles = project, c.Labels[composeConfigFiles]
		p.Container = project + sep + "valkey" + sep + "1"
		p.Volume = project + "_wmi-valkey-secret"
		p.Labels[composeProject] = project
		p.Labels[composeService] = "valkey"
		p.Labels[composeNumber] = "1"
		p.Labels[composeOneoff] = "False"
		for _, k := range []string{composeWorkingDir, composeConfigFiles, composeEnvFile, composeVersion} {
			if v := c.Labels[k]; v != "" {
				p.Labels[k] = v
			}
		}
		// The Compose files put valkey on the project's default network only.
		for _, n := range networks {
			if n == project+"_default" {
				networks = []string{n}
				break
			}
		}
	}
	if len(networks) == 0 {
		return nil, refuse("Core's container is only on Docker's default bridge network, where containers cannot reach each other by name")
	}
	p.Networks = networks
	return p, nil
}

// Additions are what the new Core gets for the planned Valkey: its address
// (the container's name, which no other container on the network can
// share), the password file and the marker for the Compose file notice.
func (p *ValkeyPlan) Additions() containers.SwapAdditions {
	return containers.SwapAdditions{
		Env:    []string{"VALKEY_ADDR=" + p.Container + ":6379", "VALKEY_PASSWORD_FILE=" + ValkeyPasswordFile, ValkeyMarker + "=" + p.Container},
		Mounts: []map[string]any{p.secretMount(true)},
	}
}

func (p *ValkeyPlan) secretMount(readOnly bool) map[string]any {
	return map[string]any{"Type": "volume", "Source": p.Volume, "Target": ValkeySecretDir, "ReadOnly": readOnly}
}

func notFound(err error) bool {
	var engine *containers.EngineError
	return errors.As(err, &engine) && engine.Status == http.StatusNotFound
}

// ProvisionValkey makes sure the planned Valkey runs and is healthy: it
// reuses the container and password an earlier attempt left, and otherwise
// pulls the image, creates the password volume, writes a new random
// password into it and starts the container. The password never leaves
// the volume: it is not logged, not returned and not in any container's
// environment or command line.
func ProvisionValkey(ctx context.Context, e *containers.Engine, p *ValkeyPlan, out io.Writer) error {
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(p.Container)+"/json", nil)
	switch {
	case err == nil:
		var existing struct {
			ID     string `json:"Id"`
			Config struct{ Labels map[string]string }
		}
		if err = json.Unmarshal(b, &existing); err != nil {
			return err
		}
		if existing.Config.Labels[LabelValkey] != "server" {
			return fmt.Errorf("A container named %s already exists and was not added by an upgrade", p.Container)
		}
		fmt.Fprintf(out, "Reusing the Valkey container %s from an earlier upgrade.\n", p.Container)
		if err = connectNetworks(ctx, e, existing.ID, p.Networks); err != nil {
			return err
		}
		if _, err = e.Call(ctx, "POST", "/containers/"+existing.ID+"/start", nil); err != nil {
			return fmt.Errorf("Cannot start %s: %w", p.Container, err)
		}
		return waitValkey(ctx, e, existing.ID, p.Container)
	case !notFound(err):
		return err
	}
	if _, err = Image(ctx, e, ValkeyImage); err != nil {
		fmt.Fprintf(out, "Pulling %s.\n", ValkeyImage)
		if err = Pull(ctx, e, ValkeyImage, "", out); err != nil {
			return err
		}
	}
	if err = ensurePassword(ctx, e, p, out); err != nil {
		return err
	}
	fmt.Fprintf(out, "Creating the Valkey container %s on %s.\n", p.Container, strings.Join(p.Networks, ", "))
	config := map[string]any{
		"Image":  ValkeyImage,
		"Cmd":    valkeyCommand,
		"Labels": p.Labels,
		"Healthcheck": map[string]any{
			"Test":     []string{"CMD-SHELL", "REDISCLI_AUTH=\"$(cat " + ValkeyPasswordFile + ")\" valkey-cli ping | grep -q PONG"},
			"Interval": int64(5 * time.Second),
			"Timeout":  int64(5 * time.Second),
			"Retries":  15,
		},
		"HostConfig": map[string]any{
			"RestartPolicy": map[string]any{"Name": "unless-stopped"},
			"NetworkMode":   p.Networks[0],
			"Mounts":        []map[string]any{p.secretMount(true)},
			"Tmpfs":         map[string]string{"/run/valkey": "size=64k,mode=0755"},
			"SecurityOpt":   []string{"no-new-privileges:true"},
			"CapDrop":       []string{"ALL"},
			"CapAdd":        []string{"CHOWN", "DAC_OVERRIDE", "SETGID", "SETUID"},
		},
		"NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{p.Networks[0]: map[string]any{"Aliases": []string{valkeyAlias}}}},
	}
	b, err = e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape(p.Container), config)
	if err != nil {
		return fmt.Errorf("Cannot create %s: %w", p.Container, err)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return fmt.Errorf("Docker did not create %s", p.Container)
	}
	if err = connectNetworks(ctx, e, created.ID, p.Networks); err != nil {
		return err
	}
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		return fmt.Errorf("Cannot start %s: %w", p.Container, err)
	}
	return waitValkey(ctx, e, created.ID, p.Container)
}

// connectNetworks attaches the container to each network it is not on yet,
// with the alias valkey.
func connectNetworks(ctx context.Context, e *containers.Engine, id string, networks []string) error {
	b, err := e.Call(ctx, "GET", "/containers/"+id+"/json", nil)
	if err != nil {
		return err
	}
	var in struct {
		NetworkSettings struct{ Networks map[string]json.RawMessage }
	}
	_ = json.Unmarshal(b, &in)
	for _, n := range networks {
		if _, ok := in.NetworkSettings.Networks[n]; ok {
			continue
		}
		if _, err := e.Call(ctx, "POST", "/networks/"+url.PathEscape(n)+"/connect", map[string]any{"Container": id, "EndpointConfig": map[string]any{"Aliases": []string{valkeyAlias}}}); err != nil {
			return fmt.Errorf("Cannot attach Valkey to network %s: %w", n, err)
		}
	}
	return nil
}

// ensurePassword creates the password volume when it is missing and writes
// a new random password into it unless it holds one. It writes through a
// container that is created and never started: the password goes to the
// engine in a tar archive, the way `docker cp` copies files.
func ensurePassword(ctx context.Context, e *containers.Engine, p *ValkeyPlan, out io.Writer) error {
	if _, err := e.Call(ctx, "GET", "/volumes/"+url.PathEscape(p.Volume), nil); err != nil {
		if !notFound(err) {
			return err
		}
		if _, err = e.Call(ctx, "POST", "/volumes/create", map[string]any{"Name": p.Volume, "Labels": map[string]string{LabelValkey: "password"}}); err != nil {
			return fmt.Errorf("Cannot create the volume %s: %w", p.Volume, err)
		}
		fmt.Fprintf(out, "Created the volume %s for Valkey's password.\n", p.Volume)
	}
	b, err := e.Call(ctx, "POST", "/containers/create", map[string]any{
		"Image":      ValkeyImage,
		"Entrypoint": []string{"true"},
		"Labels":     map[string]string{LabelValkey: "init"},
		"HostConfig": map[string]any{"NetworkMode": "none", "Mounts": []map[string]any{p.secretMount(false)}},
	})
	if err != nil {
		return fmt.Errorf("Cannot prepare Valkey's password: %w", err)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return errors.New("Docker did not create the container that writes Valkey's password")
	}
	defer func() {
		_, _ = e.Call(context.Background(), "DELETE", "/containers/"+created.ID+"?force=true&v=false", nil)
	}()
	_, err = e.Call(ctx, "HEAD", "/containers/"+created.ID+"/archive?path="+url.QueryEscape(ValkeyPasswordFile), nil)
	if err == nil {
		fmt.Fprintf(out, "Reusing Valkey's password in %s.\n", p.Volume)
		return nil
	}
	if !notFound(err) {
		return fmt.Errorf("Cannot check Valkey's password: %w", err)
	}
	archive, err := passwordArchive()
	if err != nil {
		return err
	}
	if err = putArchive(ctx, e, created.ID, ValkeySecretDir, archive); err != nil {
		return fmt.Errorf("Cannot write Valkey's password: %w", err)
	}
	fmt.Fprintf(out, "Generated a new Valkey password in %s.\n", p.Volume)
	return nil
}

// passwordArchive is a tar archive with a new random password (32 random
// bytes, hex), readable only by root as a Compose secret file would be.
// Core's entrypoint gives its wmi user a private copy.
func passwordArchive() ([]byte, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, errors.New("Cannot generate a password for Valkey")
	}
	password := []byte(hex.EncodeToString(secret))
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := w.WriteHeader(&tar.Header{Name: "password", Mode: 0o400, Size: int64(len(password)), ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
		return nil, err
	}
	if _, err := w.Write(password); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// putArchive extracts a tar archive into path in a container. Engine errors
// carry only Docker's message, never the archive.
func putArchive(ctx context.Context, e *containers.Engine, id, path string, archive []byte) error {
	req, err := http.NewRequestWithContext(ctx, "PUT", e.Base+e.Prefix+"/containers/"+id+"/archive?path="+url.QueryEscape(path), bytes.NewReader(archive))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	res, err := e.HTTP.Do(req)
	if err != nil {
		return errors.New("Cannot connect to Docker")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var msg struct {
			Message string `json:"message"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(b, &msg)
		return &containers.EngineError{Status: res.StatusCode, Message: msg.Message}
	}
	return nil
}

// waitValkey waits until the Valkey container reports healthy.
func waitValkey(ctx context.Context, e *containers.Engine, id, name string) error {
	deadline := time.Now().Add(ValkeyTimeout)
	for time.Now().Before(deadline) {
		s, err := read(ctx, e, id)
		switch {
		case err != nil:
		case s.State.Health != nil && s.State.Health.Status == "healthy":
			return nil
		case s.State.Health != nil && s.State.Health.Status == "unhealthy":
			return fmt.Errorf("Valkey (%s) reports unhealthy", name)
		case !s.State.Running && !s.State.Restarting && s.State.Status == "exited":
			return fmt.Errorf("Valkey (%s) exited with code %d", name, s.State.ExitCode)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
	return fmt.Errorf("Valkey (%s) did not become healthy in time", name)
}

// isServerBinary is true in Core's binary, whose helper adds Valkey; the
// agent's helper never does.
var isServerBinary = false

// MainCore is Main for Core's image: its helper adds Valkey when the Core
// it replaces has none.
func MainCore(args []string) int {
	isServerBinary = true
	return Main(args)
}

// prepareValkey runs before Core is replaced: it returns what the new Core
// needs for its Valkey, adding one when needed, or an error when Core must
// not be touched.
func prepareValkey(ctx context.Context, e *containers.Engine, container string, out io.Writer) (*ValkeyPlan, containers.SwapAdditions, error) {
	if !isServerBinary {
		return nil, containers.SwapAdditions{}, nil
	}
	c, err := InspectCore(ctx, e, container)
	if err != nil {
		return nil, containers.SwapAdditions{}, fmt.Errorf("Cannot read the container to upgrade: %w", err)
	}
	p, err := PlanValkey(c)
	if err != nil || p == nil {
		return nil, containers.SwapAdditions{}, err
	}
	fmt.Fprintf(out, "This version of Core requires Valkey, which %s does not have yet. Adding the Valkey container %s (memory only, no data moved, no published port).\n", c.Name, p.Container)
	if err = ProvisionValkey(ctx, e, p, out); err != nil {
		return nil, containers.SwapAdditions{}, fmt.Errorf("Adding Valkey did not complete (%s). Core was not changed and the previous version keeps running; %s", err, manualSteps)
	}
	fmt.Fprintf(out, "Valkey (%s) is healthy.\n", p.Container)
	return p, p.Additions(), nil
}

// composeFollowUp is the progress output's note after Valkey was added.
func composeFollowUp(p *ValkeyPlan, out io.Writer) {
	if p.Project == "" {
		fmt.Fprintf(out, "Core now uses Valkey in %s. If you recreate Core with `docker run`, keep VALKEY_ADDR, VALKEY_PASSWORD_FILE and the %s volume, or follow docs/UPGRADES.md.\n", p.Container, p.Volume)
		return
	}
	files := p.ConfigFiles
	if files == "" {
		files = "your Compose file"
	}
	fmt.Fprintf(out, "Action needed: %s does not have the valkey service yet. Add it as docs/UPGRADES.md describes before your next `docker compose up`, or Core will be recreated without Valkey and will not start. Settings → Versions shows what to add.\n", files)
}
