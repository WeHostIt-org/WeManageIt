package actions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
	"wemanageit/internal/sharedvalues"
)

// DependencySettings are the installation-wide dependency settings:
// private registries and the dependency cache.
type DependencySettings struct {
	// Registries are private registries by ecosystem.
	Registries map[string]Registry `json:"registries"`
	Cache      CacheSettings       `json:"cache"`
}

// CacheSettings control the per-server cache volumes and their S3 copies.
type CacheSettings struct {
	// RetentionDays removes cache volumes unused for this long (default 30).
	RetentionDays int         `json:"retentionDays"`
	S3            *S3Settings `json:"s3,omitempty"`
}

// S3Settings name a bucket that distributes caches between servers. The
// keys are names of Shared configuration secrets.
type S3Settings struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix,omitempty"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	PathStyle bool   `json:"pathStyle,omitempty"`
}

const cacheVolume = "wmi-deps-cache"

func (m *Module) dependencySettings(ctx context.Context) DependencySettings {
	var s DependencySettings
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT settings FROM action_dependency_settings`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	if s.Cache.RetentionDays <= 0 {
		s.Cache.RetentionDays = 30
	}
	return s
}

// secret reads one Shared configuration value.
func (m *Module) secret(ctx context.Context, name string) (string, error) {
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, map[string]string{"V": name})
	if err != nil {
		return "", err
	}
	v, ok := values["V"]
	if !ok {
		return "", fmt.Errorf("Shared configuration value %s is missing", name)
	}
	return v, nil
}

// registryFor resolves an ecosystem's private registry and its credential.
func (m *Module) registryFor(ctx context.Context, ecosystem string) (*registryAccess, error) {
	reg, ok := m.dependencySettings(ctx).Registries[ecosystem]
	if !ok || reg.URL == "" {
		return nil, nil
	}
	access := &registryAccess{Registry: reg}
	if reg.Credential != "" {
		// It goes to the registry and not to the Action.
		v, err := m.secret(sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "registry", ID: ecosystem, Name: ecosystem, Print: sharedvalues.Print(reg)}), reg.Credential)
		if err != nil {
			return nil, fmt.Errorf("Registry credential: %w", err)
		}
		if user, pass, ok := strings.Cut(v, ":"); ok {
			access.User, access.Password = user, pass
		} else {
			access.Token = strings.TrimSpace(v)
		}
	}
	return access, nil
}

// s3Client connects to the cache bucket, or returns nil when none is set.
func (m *Module) s3Client(ctx context.Context) (*s3.Client, string, error) {
	c := m.dependencySettings(ctx).Cache.S3
	if c == nil || c.Bucket == "" {
		return nil, "", nil
	}
	// They go to the bucket and not to the Action.
	ctx = sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "cache", ID: "s3", Name: c.Bucket, Print: sharedvalues.Print(c)})
	access, err := m.secret(ctx, c.AccessKey)
	if err != nil {
		return nil, "", err
	}
	key, err := m.secret(ctx, c.SecretKey)
	if err != nil {
		return nil, "", err
	}
	prefix := strings.Trim(c.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &s3.Client{Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, AccessKey: access, SecretKey: key, PathStyle: c.PathStyle,
		HTTP: &http.Client{Timeout: 30 * time.Minute}}, prefix, nil
}

// actionImage is the image an Action runs in.
func actionImage(rt Runtime, s Settings) string {
	if rt.Kind == "deno" {
		return "deno"
	}
	if s.Image != "" {
		return s.Image
	}
	return rt.Image
}

// manifest works out an Action's dependencies in its workspace.
func (m *Module) manifest(ctx context.Context, workspaceID, actionID, runtime string, settings Settings, script, codebase string) (*Manifest, map[string]string, error) {
	rt, ok := RuntimeByID(runtime)
	if !ok {
		return nil, nil, errors.New("Unknown runtime")
	}
	shared, err := m.sharedModules(ctx, workspaceID, actionID, runtime, script)
	if err != nil {
		return nil, nil, err
	}
	total := 0
	for _, body := range shared {
		total += len(body)
	}
	if total > 2<<20 {
		return nil, nil, errors.New("Shared modules can total at most 2 MiB")
	}
	ecosystem := EcosystemFor(runtime)
	if ecosystem == "" {
		return nil, shared, nil
	}
	sets, err := m.sets(ctx, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	var local []string
	if codebase != "" {
		_ = m.DB.QueryRow(ctx, `SELECT top FROM action_codebases WHERE hash=$1`, codebase).Scan(&local)
	}
	reg, _ := m.dependencySettings(ctx).Registries[ecosystem]
	man, err := manifestFor(depInput{Runtime: runtime, Image: actionImage(rt, settings), Script: script, Shared: shared, Sets: sets, Local: local, Registry: reg.fingerprint()})
	return man, shared, err
}

// prepare adds what a run needs besides its script: shared modules, its
// dependencies and their lock when one exists.
func (m *Module) prepare(ctx context.Context, p *payload, workspaceID string) error {
	man, shared, err := m.manifest(ctx, workspaceID, p.ActionID, p.Runtime, p.Settings, p.Script, p.Codebase)
	if err != nil {
		return err
	}
	p.Shared, p.Manifest = shared, man
	if man != nil {
		if l, _ := m.storedLock(ctx, man.Key); l != nil {
			p.LockKey = l.Key
		}
	}
	return nil
}

func (m *Module) storedLock(ctx context.Context, key string) (*Lock, error) {
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT lock FROM action_locks WHERE key=$1`, key).Scan(&raw); err != nil {
		return nil, err
	}
	var l Lock
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

// storeLock keeps a lock; the first lock stored for a manifest wins, so
// runs that resolved at the same time agree on it.
func (m *Module) storeLock(ctx context.Context, l *Lock) (*Lock, error) {
	raw, _ := json.Marshal(l)
	if _, err := m.DB.Exec(ctx, `INSERT INTO action_locks(key,ecosystem,installer,lock) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, l.Key, l.Ecosystem, l.Installer, raw); err != nil {
		return nil, err
	}
	return m.storedLock(ctx, l.Key)
}

// lockFor finds or resolves the lock for a run's manifest.
func (m *Module) lockFor(ctx context.Context, p payload, resolve func() (*Lock, error), out io.Writer) (*Lock, error) {
	if l, err := m.storedLock(ctx, p.Manifest.Key); err == nil {
		return l, nil
	}
	fmt.Fprintf(out, "Resolving %d %s requirements…\n", len(p.Manifest.Deps), p.Manifest.Ecosystem)
	l, err := resolve()
	if err != nil {
		return nil, fmt.Errorf("Could not resolve the dependencies: %w", err)
	}
	l.Key, l.Ecosystem, l.Installer, l.ResolvedAt = p.Manifest.Key, p.Manifest.Ecosystem, p.Manifest.Installer, time.Now().UTC()
	l.Packages = lockPackages(l.Installer, l.Files)
	if l, err = m.storeLock(ctx, l); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Locked %d packages.\n", len(l.Packages))
	return l, nil
}

// mount is a volume mounted into a container.
type mount struct {
	Volume, Target string
	ReadOnly       bool
}

// tool is a container that resolves or installs.
type tool struct {
	Image  string
	Script string
	Files  map[string]string
	Env    []string
	Mounts []mount
	// Read lists files under /work to return after a successful run.
	Read []string
	// After runs while the finished container still exists.
	After func(id string) error
	Label string
}

// ensureImage pulls an image onto the server when it lacks it.
func (m *Module) ensureImage(ctx context.Context, e *containers.Engine, environmentID, image string, out io.Writer) error {
	if _, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(image)+"/json", nil); err != nil {
		var engineErr *containers.EngineError
		if !errors.As(err, &engineErr) || engineErr.Status != 404 || m.Pull == nil {
			return err
		}
		fmt.Fprintf(out, "Pulling %s…\n", image)
		if err = m.Pull(ctx, environmentID, image, out); err != nil {
			return fmt.Errorf("Could not pull %s: %w", image, err)
		}
	}
	return nil
}

func mountsConfig(mounts []mount) []map[string]any {
	out := []map[string]any{}
	for _, mt := range mounts {
		out = append(out, map[string]any{"Type": "volume", "Source": mt.Volume, "Target": mt.Target, "ReadOnly": mt.ReadOnly})
	}
	return out
}

// runTool runs a script in a short-lived container and returns the files
// it was asked to read.
func (m *Module) runTool(ctx context.Context, e *containers.Engine, environmentID string, t tool, out io.Writer) (map[string]string, error) {
	stream := *e.HTTP
	stream.Timeout = 0
	if err := m.ensureImage(ctx, e, environmentID, t.Image, out); err != nil {
		return nil, err
	}
	config := map[string]any{
		"Image": t.Image, "WorkingDir": "/work", "Entrypoint": []string{"sh", "-c"}, "Cmd": []string{"cd \"$WORK\" || exit 1\n" + t.Script},
		"Env":        append([]string{"HOME=/tmp", "WORK=/work", "DEPS=/deps", "CACHE=/cache"}, t.Env...),
		"Labels":     map[string]string{"wemanageit.deps": t.Label},
		"HostConfig": map[string]any{"Init": true, "Mounts": mountsConfig(t.Mounts)},
	}
	b, err := e.Call(ctx, "POST", "/containers/create", config)
	if err != nil {
		return nil, fmt.Errorf("Could not create the container: %w", err)
	}
	var created struct{ ID string }
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return nil, errors.New("Docker did not return the container")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = e.Call(cleanup, "DELETE", "/containers/"+created.ID+"?force=true&v=true", nil)
	}()
	archive, err := workArchive(t.Files, nil, nil)
	if err != nil {
		return nil, err
	}
	res, err := request(ctx, e, &stream, "PUT", "/containers/"+created.ID+"/archive?path=%2F", "application/x-tar", bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Could not copy files into the container: %w", err)
	}
	res.Body.Close()
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		return nil, fmt.Errorf("Could not start the container: %w", err)
	}
	if res, err = request(ctx, e, &stream, "GET", "/containers/"+created.ID+"/logs?follow=true&stdout=true&stderr=true", "", nil); err != nil {
		return nil, err
	}
	err = streamLogs(res.Body, out)
	res.Body.Close()
	if ctx.Err() != nil {
		return nil, errors.New("Stopped")
	}
	if err != nil {
		return nil, err
	}
	if res, err = request(ctx, e, &stream, "POST", "/containers/"+created.ID+"/wait", "", nil); err != nil {
		return nil, err
	}
	var waited struct{ StatusCode int }
	err = json.NewDecoder(res.Body).Decode(&waited)
	res.Body.Close()
	if err != nil {
		return nil, errors.New("Could not read the exit status")
	}
	if waited.StatusCode != 0 {
		return nil, fmt.Errorf("%s exited with status %d", t.Image, waited.StatusCode)
	}
	files := map[string]string{}
	for _, name := range t.Read {
		body, ok := readFile(ctx, e, &stream, created.ID, "/work/"+name, 16<<20)
		if !ok {
			return nil, fmt.Errorf("%s was not written", name)
		}
		files[name] = string(body)
	}
	if t.After != nil {
		if err = t.After(created.ID); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// resolveInContainer resolves a manifest with its installer's tools on the
// Action's server.
func (m *Module) resolveInContainer(ctx context.Context, e *containers.Engine, environmentID, image string, p payload, out io.Writer) (*Lock, error) {
	spec := installerSpecs[p.Manifest.Installer]
	reg, err := m.registryFor(ctx, p.Manifest.Ecosystem)
	if err != nil {
		return nil, err
	}
	files, env := manifestFiles(p.Manifest, p.Script, reg)
	for name, body := range spec.Helpers {
		files[name] = body
	}
	toolImage := spec.Tool
	if toolImage == "" {
		toolImage = image
	}
	got, err := m.runTool(ctx, e, environmentID, tool{Image: toolImage, Script: spec.Resolve, Files: files, Env: append(append([]string{}, spec.Env...), env...),
		Mounts: []mount{{Volume: cacheVolume, Target: "/cache"}}, Read: spec.Lockfiles, Label: "resolve"}, out)
	if err != nil {
		return nil, err
	}
	return &Lock{Files: got}, nil
}

// cacheKey names the installed packages of a lock for an image.
func cacheKey(l *Lock, toolImage, image string) string {
	names := sortedKeys(l.Files)
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%s\n", l.Installer, toolImage, image)
	for _, n := range names {
		fmt.Fprintf(h, "%s\n%d\n%s", n, len(l.Files[n]), l.Files[n])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ensureInstalled makes sure the server has a cache volume with the lock's
// packages installed: one it already has, one copied from S3, or a new
// install. It returns the volume.
func (m *Module) ensureInstalled(ctx context.Context, e *containers.Engine, environmentID, image string, man *Manifest, l *Lock, script string, out io.Writer) (string, error) {
	spec := installerSpecs[l.Installer]
	toolImage := spec.Tool
	if toolImage == "" {
		toolImage = image
	}
	key := cacheKey(l, toolImage, image)
	volume := "wmi-deps-" + key[:40]
	ready := func() bool {
		var ok bool
		if m.DB.QueryRow(ctx, `SELECT ready FROM action_dep_caches WHERE environment_id::text=$1 AND key=$2`, environmentID, key).Scan(&ok) != nil || !ok {
			return false
		}
		_, err := e.Call(ctx, "GET", "/volumes/"+volume, nil)
		return err == nil
	}
	touch := func() {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE action_dep_caches SET used_at=now() WHERE environment_id::text=$1 AND key=$2`, environmentID, key)
	}
	if ready() {
		touch()
		fmt.Fprintln(out, "Using the installed dependencies.")
		return volume, nil
	}
	// One install per server and cache at a time.
	// The lock lives on a connection of its own (platform.LockConn keys it by
	// current_schema() too), never on a pooled one held across the install,
	// and the wait for it is bounded.
	unlock, err := m.lockDeps(ctx, depsLockKey(environmentID, key))
	if err != nil {
		return "", err
	}
	defer unlock()
	if ready() {
		touch()
		return volume, nil
	}
	// Start from an empty volume: an earlier install may have failed.
	_, _ = e.Call(ctx, "DELETE", "/volumes/"+volume+"?force=true", nil)
	if _, err = e.Call(ctx, "POST", "/volumes/create", map[string]any{"Name": volume, "Labels": map[string]string{"wemanageit.deps": l.Installer, "wemanageit.deps.key": key}}); err != nil {
		return "", fmt.Errorf("Could not create the dependency volume: %w", err)
	}
	client, prefix, err := m.s3Client(ctx)
	if err != nil {
		fmt.Fprintf(out, "The S3 dependency cache is unavailable: %v\n", err)
		client = nil
	}
	object := prefix + "wmi-deps/" + l.Installer + "/" + key + ".tar.gz"
	fromS3 := false
	if client != nil {
		if exists, err := client.Exists(ctx, object); err != nil {
			fmt.Fprintf(out, "Could not check the S3 dependency cache: %v\n", err)
		} else if exists {
			fmt.Fprintln(out, "Copying the dependencies from the S3 cache…")
			if err = m.restoreCache(ctx, e, environmentID, toolImage, volume, client, object, out); err != nil {
				fmt.Fprintf(out, "Could not use the S3 copy (%v); installing instead.\n", err)
				_, _ = e.Call(ctx, "DELETE", "/volumes/"+volume+"?force=true", nil)
				if _, err = e.Call(ctx, "POST", "/volumes/create", map[string]any{"Name": volume, "Labels": map[string]string{"wemanageit.deps": l.Installer, "wemanageit.deps.key": key}}); err != nil {
					return "", err
				}
			} else {
				fromS3 = true
			}
		}
	}
	if !fromS3 {
		reg, err := m.registryFor(ctx, man.Ecosystem)
		if err != nil {
			return "", err
		}
		files, env := manifestFiles(man, script, reg)
		for name, body := range spec.Helpers {
			files[name] = body
		}
		for name, body := range l.Files {
			files[name] = body
		}
		fmt.Fprintf(out, "Installing %d packages…\n", len(l.Packages))
		t := tool{Image: toolImage, Script: spec.Install, Files: files, Env: append(append([]string{}, spec.Env...), env...), Label: "install",
			Mounts: []mount{{Volume: volume, Target: "/deps"}, {Volume: cacheVolume, Target: "/cache"}}}
		if client != nil {
			t.After = func(id string) error {
				if err := m.uploadCache(ctx, e, id, client, object); err != nil {
					fmt.Fprintf(out, "Could not copy the dependencies to S3: %v\n", err)
				} else {
					fmt.Fprintln(out, "Copied the dependencies to the S3 cache.")
				}
				return nil
			}
		}
		if _, err = m.runTool(ctx, e, environmentID, t, out); err != nil {
			_, _ = e.Call(context.WithoutCancel(ctx), "DELETE", "/volumes/"+volume+"?force=true", nil)
			return "", fmt.Errorf("Could not install the dependencies: %w", err)
		}
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO action_dep_caches(environment_id,key,volume,installer,image,packages,from_s3,ready) VALUES($1,$2,$3,$4,$5,$6,$7,true)
ON CONFLICT (environment_id,key) DO UPDATE SET ready=true,used_at=now(),from_s3=EXCLUDED.from_s3`, environmentID, key, volume, l.Installer, image, len(l.Packages), fromS3)
	if err != nil {
		return "", err
	}
	m.pruneCaches(ctx, e, environmentID, key, out)
	return volume, nil
}

// uploadCache copies /deps of a finished install container to S3 as a
// gzipped tar, through a temporary file so the upload has a length.
func (m *Module) uploadCache(ctx context.Context, e *containers.Engine, id string, client *s3.Client, object string) error {
	stream := *e.HTTP
	stream.Timeout = 0
	res, err := request(ctx, e, &stream, "GET", "/containers/"+id+"/archive?path=%2Fdeps", "", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.CreateTemp("", "wmi-deps-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	gz := gzip.NewWriter(f)
	if _, err = io.Copy(gz, res.Body); err != nil {
		return err
	}
	if err = gz.Close(); err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return client.Put(ctx, object, f, size, "application/gzip")
}

// restoreCache fills a volume from an S3 copy through a container that
// mounts it and never starts.
func (m *Module) restoreCache(ctx context.Context, e *containers.Engine, environmentID, image, volume string, client *s3.Client, object string, out io.Writer) error {
	if err := m.ensureImage(ctx, e, environmentID, image, out); err != nil {
		return err
	}
	b, err := e.Call(ctx, "POST", "/containers/create", map[string]any{"Image": image, "Entrypoint": []string{"true"},
		"Labels": map[string]string{"wemanageit.deps": "restore"}, "HostConfig": map[string]any{"Mounts": mountsConfig([]mount{{Volume: volume, Target: "/deps"}})}})
	if err != nil {
		return err
	}
	var created struct{ ID string }
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return errors.New("Docker did not return the container")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = e.Call(cleanup, "DELETE", "/containers/"+created.ID+"?force=true", nil)
	}()
	body, err := client.Get(ctx, object)
	if err != nil {
		return err
	}
	defer body.Close()
	gz, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	stream := *e.HTTP
	stream.Timeout = 0
	res, err := request(ctx, e, &stream, "PUT", "/containers/"+created.ID+"/archive?path=%2F", "application/x-tar", gz)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// pruneCaches removes this server's cache volumes that no run used within
// the retention period. Volumes in use stay.
func (m *Module) pruneCaches(ctx context.Context, e *containers.Engine, environmentID, keep string, out io.Writer) {
	days := m.dependencySettings(ctx).Cache.RetentionDays
	rows, err := m.DB.Query(ctx, `SELECT key,volume FROM action_dep_caches WHERE environment_id::text=$1 AND key<>$2 AND used_at < now() - make_interval(days => $3)`, environmentID, keep, days)
	if err != nil {
		return
	}
	type stale struct{ key, volume string }
	var old []stale
	for rows.Next() {
		var s stale
		if rows.Scan(&s.key, &s.volume) == nil {
			old = append(old, s)
		}
	}
	rows.Close()
	for _, s := range old {
		if _, err := e.Call(ctx, "DELETE", "/volumes/"+s.volume, nil); err != nil && !isNotFound(err) {
			continue
		}
		_, _ = m.DB.Exec(ctx, `DELETE FROM action_dep_caches WHERE environment_id::text=$1 AND key=$2`, environmentID, s.key)
		fmt.Fprintf(out, "Removed the unused dependency cache %s.\n", s.volume)
	}
}

func isNotFound(err error) bool {
	var engineErr *containers.EngineError
	return errors.As(err, &engineErr) && engineErr.Status == 404
}

// readFile copies one file out of a container.
func readFile(ctx context.Context, e *containers.Engine, client *http.Client, id, path string, limit int64) ([]byte, bool) {
	res, err := request(ctx, e, client, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(path), "", nil)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	tr := tar.NewReader(res.Body)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, false
		}
		if h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA {
			b, err := io.ReadAll(io.LimitReader(tr, limit+1))
			if err != nil || int64(len(b)) > limit {
				return nil, false
			}
			return b, true
		}
	}
}

// containerDeps prepares a container run's dependencies: the lock, the
// installed volume, and the files, links, environment and mounts the run
// needs.
func (m *Module) containerDeps(ctx context.Context, e *containers.Engine, rt Runtime, image string, p payload, files map[string]string, links map[string]string, out io.Writer) ([]string, []mount, error) {
	if p.Manifest == nil {
		return nil, nil, nil
	}
	spec := installerSpecs[p.Manifest.Installer]
	l, err := m.lockFor(ctx, p, func() (*Lock, error) {
		return m.resolveInContainer(ctx, e, p.Settings.EnvironmentID, image, p, out)
	}, out)
	if err != nil {
		return nil, nil, err
	}
	volume, err := m.ensureInstalled(ctx, e, p.Settings.EnvironmentID, image, p.Manifest, l, p.Script, out)
	if err != nil {
		return nil, nil, err
	}
	reg, err := m.registryFor(ctx, p.Manifest.Ecosystem)
	if err != nil {
		return nil, nil, err
	}
	// Run files carry no credentials: those stay in the tools' environment
	// and in files (.npmrc, .netrc) that runs never get.
	manifest, _ := manifestFiles(p.Manifest, p.Script, reg)
	for _, name := range spec.RunFiles {
		if body, ok := l.Files[name]; ok {
			files[name] = body
		} else if body, ok := manifest[name]; ok {
			files[name] = body
		}
	}
	env := append([]string{}, spec.RunEnv...)
	switch p.Manifest.Installer {
	case "npm", "bun":
		links["node_modules"] = "/deps/node_modules"
	case "cargo":
		// Each run builds its own binary next to the shared dependencies.
		files["Cargo.toml"] = strings.Replace(manifest["Cargo.toml"], `name = "main"`, `name = "wmi_`+shortID(p.Job)+`"`, 1)
	case "nuget":
		files[rt.File] = pinCSharp(p.Script, l)
	}
	fmt.Fprintf(out, "Dependencies: %d packages from %s.\n", len(l.Packages), p.Manifest.Ecosystem)
	return env, []mount{{Volume: volume, Target: "/deps", ReadOnly: !spec.Writable}}, nil
}

// denoDeps locks a Deno run's imports on Core: deno cache writes deno.lock
// on the first run of a manifest, and later runs check against it. Bare
// imports map to npm packages through an import map.
func (m *Module) denoDeps(ctx context.Context, deno, dir string, p payload, out io.Writer) ([]string, error) {
	if p.Manifest == nil {
		return []string{"--no-lock"}, nil
	}
	imports := map[string]string{}
	for _, d := range p.Manifest.Deps {
		target := "npm:" + d.Name
		if d.Version != "" {
			target += "@" + d.Version
		}
		imports[d.Name] = target
		imports[d.Name+"/"] = "npm:/" + strings.TrimPrefix(target, "npm:") + "/"
	}
	importMap, _ := json.MarshalIndent(map[string]any{"imports": imports}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "import_map.json"), importMap, 0600); err != nil {
		return nil, err
	}
	reg, err := m.registryFor(ctx, "npm")
	if err != nil {
		return nil, err
	}
	var regEnv []string
	if reg != nil {
		regEnv = append(regEnv, "NPM_CONFIG_REGISTRY="+reg.URL)
	}
	l, err := m.lockFor(ctx, p, func() (*Lock, error) {
		if reg != nil {
			if err := os.WriteFile(filepath.Join(dir, ".npmrc"), []byte(npmrc(reg)), 0600); err != nil {
				return nil, err
			}
			defer os.Remove(filepath.Join(dir, ".npmrc"))
		}
		// Lock only what comes from outside: an entry that imports the
		// packages and remote modules the script and its shared modules
		// name, so local files (codebases) need not be present.
		var entry strings.Builder
		seen := map[string]bool{}
		for _, src := range append([]string{p.Script}, mapValues(p.Shared)...) {
			for _, m := range tsImports.FindAllStringSubmatch(src, -1) {
				spec := m[1]
				remote := strings.HasPrefix(spec, "npm:") || strings.HasPrefix(spec, "jsr:") || strings.HasPrefix(spec, "https:") || strings.HasPrefix(spec, "http:")
				if remote && !seen[spec] {
					seen[spec] = true
					fmt.Fprintf(&entry, "import %q;\n", spec)
				}
			}
		}
		for _, d := range p.Manifest.Deps {
			if !seen[d.Name] && !strings.Contains(d.Name, ":") {
				seen[d.Name] = true
				fmt.Fprintf(&entry, "import %q;\n", d.Name)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, ".wmi-deps.ts"), []byte(entry.String()), 0600); err != nil {
			return nil, err
		}
		defer os.Remove(filepath.Join(dir, ".wmi-deps.ts"))
		cmd := exec.CommandContext(ctx, deno, "cache", "--quiet", "--no-config", "--lock=deno.lock", "--import-map=import_map.json", ".wmi-deps.ts")
		cmd.Dir = dir
		cmd.Env = append(denoEnv(dir, m.DenoDir), regEnv...)
		cmd.Stdout, cmd.Stderr = out, out
		platform.IsolateCommand(cmd)
		if err := cmd.Run(); err != nil {
			return nil, err
		}
		body, err := os.ReadFile(filepath.Join(dir, "deno.lock"))
		if err != nil {
			return nil, errors.New("Deno did not write a lock")
		}
		return &Lock{Files: map[string]string{"deno.lock": string(body)}}, nil
	}, out)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, "deno.lock"), []byte(l.Files["deno.lock"]), 0600); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Dependencies: %d packages, locked.\n", len(l.Packages))
	return []string{"--lock=deno.lock", "--frozen", "--import-map=import_map.json"}, nil
}

// denoEnv is the environment Deno runs with on Core.
func denoEnv(dir, denoDir string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DENO_DIR=" + denoDir, "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1"}
	for _, name := range []string{"SystemRoot", "PATHEXT", "ComSpec", "windir", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA"} {
		if v := os.Getenv(name); v != "" { // Required by Deno on Windows development hosts.
			env = append(env, name+"="+v)
		}
	}
	return env
}

// lockPayload asks for a manifest to be resolved ahead of its runs.
type lockPayload struct {
	ActionID string            `json:"actionId"`
	Name     string            `json:"name"`
	Runtime  string            `json:"runtime"`
	Settings Settings          `json:"settings"`
	Script   string            `json:"script"`
	Shared   map[string]string `json:"shared,omitempty"`
	Manifest *Manifest         `json:"manifest"`
}

// executeLock resolves a manifest: on the Action's server for container
// runtimes, on Core for Deno.
func (m *Module) executeLock(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var lp lockPayload
	if err := json.Unmarshal(raw, &lp); err != nil || lp.Manifest == nil {
		return errors.New("Invalid dependency payload")
	}
	rt, ok := RuntimeByID(lp.Runtime)
	if !ok {
		return errors.New("Unknown runtime")
	}
	p := payload{ActionID: lp.ActionID, Name: lp.Name, Runtime: lp.Runtime, Settings: lp.Settings, Script: lp.Script, Shared: lp.Shared, Manifest: lp.Manifest}
	if _, err := m.storedLock(ctx, p.Manifest.Key); err == nil {
		fmt.Fprintln(out, "The dependencies are already locked.")
		return nil
	}
	if rt.Kind == "deno" {
		deno, err := exec.LookPath(m.Deno)
		if err != nil {
			return errors.New("Deno is not installed on Core")
		}
		dir, err := os.MkdirTemp("", "wmi-lock-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		files := map[string]string{"action.ts": p.Script}
		for name, body := range p.Shared {
			files[name] = body
		}
		for name, body := range files {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		_, err = m.denoDeps(ctx, deno, dir, p, out)
		return err
	}
	if m.Engine == nil {
		return errors.New("Container runtimes are unavailable")
	}
	e, err := m.Engine(ctx, p.Settings.EnvironmentID)
	if err != nil {
		return fmt.Errorf("Server unavailable: %w", err)
	}
	defer e.Close()
	image := actionImage(rt, p.Settings)
	_, err = m.lockFor(ctx, p, func() (*Lock, error) {
		return m.resolveInContainer(ctx, e, p.Settings.EnvironmentID, image, p, out)
	}, out)
	return err
}

// queueLock resolves an Action's dependencies ahead of its runs, unless they
// are locked already. It returns the job, or "" when none was needed.
func (m *Module) queueLock(ctx context.Context, u platform.User, a Action) (string, error) {
	man, shared, err := m.manifest(ctx, a.WorkspaceID, a.ID, a.Runtime, a.Settings, a.Script, a.Codebase)
	if err != nil || man == nil {
		return "", err
	}
	if _, err := m.storedLock(ctx, man.Key); err == nil {
		return "", nil
	}
	rt, _ := RuntimeByID(a.Runtime)
	if rt.Kind == "container" && a.Settings.EnvironmentID == "" {
		return "", nil
	}
	j, err := m.Jobs.Enqueue(ctx, u, "action.lock", "action-lock:"+man.Key, "Dependencies: "+a.Name,
		lockPayload{ActionID: a.ID, Name: a.Name, Runtime: a.Runtime, Settings: a.Settings, Script: a.Script, Shared: shared, Manifest: man})
	if err != nil {
		return "", err
	}
	return j.ID, nil
}

// sortedPackages orders a manifest's dependencies for display.
func sortedPackages(deps []Dep) []Dep {
	out := append([]Dep(nil), deps...)
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		out = append(out, m[k])
	}
	return out
}
