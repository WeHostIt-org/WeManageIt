package websites

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imagebuild"
	"wemanageit/internal/platform"
)

// Previews build a site's own source with its Dockerfile on a server with
// the agent and run it as a short-lived container. They are served only at
// <random label>.<preview domain>, an origin apart from WeManageIt's: Core
// answers nothing else there, sends no cookies to the site, and wraps every
// answer in a sandboxing Content-Security-Policy, so a site's scripts run in
// an opaque origin that cannot reach WeManageIt.

// Preview states.
const (
	PreviewBuilding = "building"
	PreviewStarting = "starting"
	PreviewReady    = "ready"
	PreviewFailed   = "failed"
	PreviewExpired  = "expired"
)

const previewSchema = `ALTER TABLE website_sites ADD COLUMN preview_environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 ADD COLUMN preview_dockerfile text NOT NULL DEFAULT 'Dockerfile',ADD COLUMN preview_port integer NOT NULL DEFAULT 80;
ALTER TABLE website_settings ADD COLUMN preview_domain text NOT NULL DEFAULT '',ADD COLUMN preview_minutes integer NOT NULL DEFAULT 60;
CREATE TABLE website_previews(id uuid PRIMARY KEY,site_id uuid REFERENCES website_sites(id) ON DELETE SET NULL,
 source text NOT NULL CHECK(source IN ('live','draft')),commit text NOT NULL,draft_version integer NOT NULL DEFAULT 0,digest text NOT NULL,
 host text NOT NULL UNIQUE,origin text NOT NULL DEFAULT '',environment_id text NOT NULL,image text NOT NULL,container text NOT NULL,port integer NOT NULL,
 state text NOT NULL CHECK(state IN ('building','starting','ready','failed','expired')),step text NOT NULL DEFAULT '',log text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '',
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),ready_at timestamptz,expires_at timestamptz NOT NULL);
CREATE INDEX website_previews_site ON website_previews(site_id,created_at DESC);`

// Preview is a build of a site's live commit or its draft, running for a
// limited time at its own address.
type Preview struct {
	ID string `json:"id"`
	// Source is live (the deployed commit, or the branch head before any
	// release) or draft.
	Source       string `json:"source"`
	Commit       string `json:"commit"`
	DraftVersion int    `json:"draftVersion"`
	// State is building, starting, ready, failed or expired; Step says
	// what a building or starting preview is doing now.
	State string `json:"state"`
	Step  string `json:"step"`
	Log   string `json:"log"`
	Error string `json:"error"`
	// URL is the preview's own address; empty until it is ready.
	URL         string     `json:"url"`
	Environment string     `json:"environment"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	ReadyAt     *time.Time `json:"readyAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	// server is the ID of the server it runs on.
	server string
}

// PreviewSettings is where previews are served and how long they run.
type PreviewSettings struct {
	// Domain is the parent of every preview's host: a preview is served at
	// p-<random>.<domain>. Point a wildcard DNS record (and certificate) for
	// it at WeManageIt. Empty turns previews off.
	Domain string `json:"domain"`
	// Minutes is how long a preview runs once ready (10–1440).
	Minutes int `json:"minutes"`
}

// Previewer builds and runs previews; the server sets each function from
// the agents, builds, registries and containers modules.
type Previewer struct {
	// Agent returns the agent ID an environment runs, "" when it has none.
	Agent func(ctx context.Context, environmentID string) (string, error)
	// Build builds spec on an agent from a source archive.
	Build func(ctx context.Context, agentID string, spec, dockerConfig []byte, archive string, out io.Writer) error
	// RegistryConfig returns registry credentials for pulling base images.
	RegistryConfig func(ctx context.Context, environmentID string) ([]byte, error)
	// Start runs a preview container; State reports whether it runs, with
	// its last log lines when not; Remove removes it and its image.
	Start  func(ctx context.Context, environmentID, name, image, preview string, port int) error
	State  func(ctx context.Context, environmentID, name string) (bool, string, error)
	Remove func(ctx context.Context, environmentID, name, image string) error
	// Relay makes a GET or HEAD to a preview container through its agent.
	Relay func(ctx context.Context, agentID, preview, container, method, path string, header http.Header) (*http.Response, error)
}

// previewBuildTimeout bounds fetching, building and starting a preview.
const previewBuildTimeout = 30 * time.Minute

const (
	// maxPreviewsPerSite and maxPreviews bound previews building or running.
	maxPreviewsPerSite = 4
	maxPreviews        = 20
	// maxPreviewSource bounds a preview's source archive.
	maxPreviewSource = 256 << 20
)

var (
	labelPattern  = regexp.MustCompile(`^p-[a-z2-7]{24}$`)
	previewLabels = base32.StdEncoding.WithPadding(base32.NoPadding)
)

// newLabel is a preview host's random first label: 120 bits.
func newLabel() string {
	b := make([]byte, 15)
	_, _ = rand.Read(b)
	return "p-" + strings.ToLower(previewLabels.EncodeToString(b))
}

func (m *Module) previewSettings(ctx context.Context) (PreviewSettings, error) {
	var p PreviewSettings
	err := m.DB.QueryRow(ctx, `SELECT preview_domain,preview_minutes FROM website_settings WHERE id=1`).Scan(&p.Domain, &p.Minutes)
	return p, err
}

func (m *Module) getPreviewSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.previewSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, p)
}

// hostOnly is a Host header without its port, lower-case.
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

func (m *Module) putPreviewSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PreviewSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Domain = strings.ToLower(strings.Trim(strings.TrimSpace(in.Domain), "."))
	if in.Minutes == 0 {
		in.Minutes = 60
	}
	if in.Minutes < 10 || in.Minutes > 1440 {
		platform.Error(w, 400, "Previews run for 10 to 1440 minutes")
		return
	}
	if in.Domain != "" {
		core := hostOnly(r.Host)
		switch {
		case len(in.Domain) > 200 || !domainPattern.MatchString(in.Domain):
			platform.Error(w, 400, in.Domain+" is not a domain name")
			return
		case core == in.Domain || strings.HasSuffix(core, "."+in.Domain) && labelPattern.MatchString(strings.TrimSuffix(core, "."+in.Domain)):
			// Previews must never share WeManageIt's own origin.
			platform.Error(w, 400, "Use a domain apart from WeManageIt's own address, such as preview.example.com")
			return
		}
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE website_settings SET preview_domain=$1,preview_minutes=$2 WHERE id=1`, in.Domain, in.Minutes); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	m.domains.set(in.Domain)
	platform.Audit(m.DB, r, "website.preview.settings", in.Domain, "ok")
	platform.JSON(w, 200, in)
}

const previewColumns = `p.id::text,p.source,p.commit,p.draft_version,p.state,p.step,p.log,p.error,p.host,COALESCE(e.name,''),p.created_by,p.created_at,p.ready_at,p.expires_at,COALESCE(p.environment_id::text,'')`

func scanPreview(row pgx.Row, scheme string) (Preview, error) {
	var p Preview
	var host string
	err := row.Scan(&p.ID, &p.Source, &p.Commit, &p.DraftVersion, &p.State, &p.Step, &p.Log, &p.Error, &host, &p.Environment, &p.CreatedBy, &p.CreatedAt, &p.ReadyAt, &p.ExpiresAt, &p.server)
	if p.State == PreviewReady {
		p.URL = scheme + "://" + host + "/"
	}
	return p, err
}

// requestScheme is the scheme browsers reach WeManageIt with, used for
// preview links.
func requestScheme(r *http.Request) string {
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https"
	}
	return "http"
}

func (m *Module) previews(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+previewColumns+` FROM website_previews p LEFT JOIN environments e ON e.id::text=p.environment_id
 WHERE p.site_id=$1 ORDER BY p.created_at DESC LIMIT 20`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load previews")
		return
	}
	defer rows.Close()
	// Site membership does not reveal the server previews run on.
	reach := platform.Reaching(r, "read")
	out := []Preview{}
	for rows.Next() {
		p, err := scanPreview(rows, requestScheme(r))
		if err != nil {
			platform.Error(w, 500, "Could not load previews")
			return
		}
		if p.server != "" && !reach("server", p.server) {
			p.Environment = ""
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

// previewSource is what a preview builds: a commit, and for a draft the
// files it writes over that commit.
type previewSource struct {
	source, commit string
	version        int
	digest         string
}

// resolvePreview decides what a live or draft preview builds.
func (m *Module) resolvePreview(ctx context.Context, s Site, source string) (previewSource, error) {
	p := previewSource{source: source}
	h := sha256.New()
	switch source {
	case "live":
		err := m.DB.QueryRow(ctx, `SELECT commit FROM website_releases WHERE site_id=$1 AND state='live' AND commit<>'' ORDER BY deployed_at DESC NULLS LAST LIMIT 1`, s.ID).Scan(&p.commit)
		if errors.Is(err, pgx.ErrNoRows) {
			r, c, err := m.source(ctx, s)
			if err != nil {
				return p, err
			}
			if p.commit, err = remoteHead(ctx, r, c); err != nil {
				return p, err
			}
		} else if err != nil {
			return p, err
		}
	case "draft":
		d, err := m.loadDraft(ctx, s)
		if err != nil {
			return p, err
		}
		if d.Version == 0 || d.empty() {
			return p, errNoDraft
		}
		p.commit, p.version = d.BaseCommit, d.Version
		ops, _ := json.Marshal(d.Operations)
		h.Write(ops)
		for _, a := range append(d.Assets, d.Code...) {
			fmt.Fprintf(h, "\n%s=%s", a.Path, a.SHA256)
		}
	default:
		return p, errors.New("Choose live or draft")
	}
	fmt.Fprintf(h, "\n%s\n%s\n%s\n%s:%d", p.source, p.commit, s.ContentDir, s.PreviewDockerfile, s.PreviewPort)
	p.digest = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

var errNoDraft = errors.New("There is no draft to preview")

// startPreview builds and runs a preview of the site's live commit or its
// draft, or returns the matching preview that is building or running,
// extending its time.
func (m *Module) startPreview(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	var in struct {
		Source string `json:"source"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	settings, err := m.previewSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	if settings.Domain == "" {
		platform.Error(w, 409, "Previews are off: an administrator sets the preview domain in Websites settings")
		return
	}
	envID := s.PreviewEnvironmentID
	if envID == "" {
		envID = s.EnvironmentID
	}
	if envID == "" || m.Previewer.Agent == nil || m.Previewer.Build == nil || m.Previewer.Start == nil || m.Previewer.Relay == nil {
		platform.Error(w, 409, "Choose a server for previews in the site's connection")
		return
	}
	if agent, err := m.Previewer.Agent(r.Context(), envID); err != nil || agent == "" {
		platform.Error(w, 409, "Previews build and run on a server with the agent; choose one in the site's connection")
		return
	}
	src, err := m.resolvePreview(r.Context(), s, in.Source)
	switch {
	case errors.Is(err, errNoDraft):
		platform.Error(w, 409, err.Error())
		return
	case err != nil && in.Source != "live" && in.Source != "draft":
		platform.Error(w, 400, err.Error())
		return
	case err != nil:
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	u := platform.CurrentUser(r)
	ttl := time.Duration(settings.Minutes) * time.Minute
	// The same source already building or running is reused.
	var id string
	err = m.DB.QueryRow(r.Context(), `UPDATE website_previews SET expires_at=CASE WHEN state='ready' THEN greatest(expires_at,now()+$3::interval) ELSE expires_at END,updated_at=now()
 WHERE site_id=$1 AND digest=$2 AND state IN ('building','starting','ready') AND expires_at>now() RETURNING id::text`, s.ID, src.digest, ttl.String()).Scan(&id)
	if err == nil {
		m.respondPreview(w, r, id, 200)
		return
	}
	var site, all int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FILTER (WHERE site_id=$1),count(*) FROM website_previews WHERE state IN ('building','starting','ready')`, s.ID).Scan(&site, &all)
	if site >= maxPreviewsPerSite || all >= maxPreviews {
		platform.Error(w, 429, "Too many previews are running; stop one or wait for one to expire")
		return
	}
	id = platform.ID()
	short := strings.ReplaceAll(id, "-", "")[:12]
	image := "wmi-preview/" + strings.ReplaceAll(s.ID, "-", "")[:12] + ":" + short
	host := newLabel() + "." + settings.Domain
	origin := requestScheme(r) + "://" + r.Host
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO website_previews(id,site_id,source,commit,draft_version,digest,host,origin,environment_id,image,container,port,state,step,created_by,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'building','Queued',$13,now()+$14::interval)`, id, s.ID, src.source, src.commit, src.version, src.digest, host, origin, envID, image,
		"wmi-preview-"+short, s.PreviewPort, u.Username, (previewBuildTimeout + ttl).String()); err != nil {
		platform.Error(w, 500, "Could not start the preview")
		return
	}
	platform.Audit(m.DB, r, "website.preview", s.Name, src.source)
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		ctx, cancel := context.WithTimeout(context.Background(), previewBuildTimeout)
		defer cancel()
		m.runPreview(ctx, id, s, src, ttl)
	}()
	m.respondPreview(w, r, id, 202)
}

func (m *Module) respondPreview(w http.ResponseWriter, r *http.Request, id string, status int) {
	p, err := scanPreview(m.DB.QueryRow(r.Context(), `SELECT `+previewColumns+` FROM website_previews p LEFT JOIN environments e ON e.id::text=p.environment_id WHERE p.id::text=$1`, id), requestScheme(r))
	if err != nil {
		platform.Error(w, 500, "Could not load the preview")
		return
	}
	if p.server != "" && !platform.Reaching(r, "read")("server", p.server) {
		p.Environment = ""
	}
	platform.JSON(w, status, p)
}

// stopPreview removes a preview before it expires.
func (m *Module) stopPreview(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	var env, container, image string
	err := m.DB.QueryRow(r.Context(), `UPDATE website_previews SET state='expired',step='',expires_at=least(expires_at,now()),updated_at=now()
 WHERE id::text=$1 AND site_id=$2 RETURNING environment_id,container,image`, r.PathValue("preview"), s.ID).Scan(&env, &container, &image)
	if err != nil {
		platform.Error(w, 404, "Preview not found")
		return
	}
	if m.Previewer.Remove != nil {
		_ = m.Previewer.Remove(r.Context(), env, container, image)
	}
	platform.Audit(m.DB, r, "website.preview.stop", s.Name, "ok")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// previewLog appends to a preview's log as it builds.
type previewLog struct {
	m  *Module
	id string
}

func (l previewLog) Write(p []byte) (int, error) {
	_, err := l.m.DB.Exec(context.Background(), `UPDATE website_previews SET log=right(log || $2, 65536),updated_at=now() WHERE id=$1`, l.id, string(p))
	return len(p), err
}

func (m *Module) previewStep(id, state, step string) {
	_, _ = m.DB.Exec(context.Background(), `UPDATE website_previews SET state=$2,step=$3,updated_at=now() WHERE id=$1 AND state IN ('building','starting')`, id, state, step)
}

// runPreview fetches the source, builds it on the agent, starts the
// container and waits until the site answers.
func (m *Module) runPreview(ctx context.Context, id string, s Site, src previewSource, ttl time.Duration) {
	out := previewLog{m, id}
	var env, image, container string
	var port int
	_ = m.DB.QueryRow(ctx, `SELECT environment_id,image,container,port FROM website_previews WHERE id=$1`, id).Scan(&env, &image, &container, &port)
	started := false
	fail := func(err error) {
		msg := err.Error()
		fmt.Fprintln(out, msg)
		_, _ = m.DB.Exec(context.Background(), `UPDATE website_previews SET state='failed',step='',error=$2,updated_at=now() WHERE id=$1 AND state IN ('building','starting')`, id, msg)
		if started && m.Previewer.Remove != nil {
			_ = m.Previewer.Remove(context.Background(), env, container, image)
		}
	}
	agent, err := m.Previewer.Agent(ctx, env)
	if err != nil || agent == "" {
		fail(errors.New("The preview server has no agent"))
		return
	}
	m.previewStep(id, PreviewBuilding, "Fetching the source")
	fmt.Fprintf(out, "Fetching %s at %s.\n", s.Repository, src.commit[:min(12, len(src.commit))])
	dir, err := os.MkdirTemp("", "wmi-preview-")
	if err != nil {
		fail(err)
		return
	}
	defer os.RemoveAll(dir)
	archive := filepath.Join(dir, "source.tar")
	if err = m.previewArchive(ctx, s, src, archive, out); err != nil {
		fail(fmt.Errorf("Could not prepare the source: %v", err))
		return
	}
	m.previewStep(id, PreviewBuilding, "Building the image")
	spec := imagebuild.Spec{Context: ".", Dockerfile: s.PreviewDockerfile, Images: []string{image}, Labels: map[string]string{"wemanageit.preview": id}}
	if err = imagebuild.Validate(spec); err != nil {
		fail(err)
		return
	}
	encoded, _ := json.Marshal(spec)
	var dockerConfig []byte
	if m.Previewer.RegistryConfig != nil {
		// Registry credentials let the build pull private base images; the
		// site's own runtime secrets are never part of a preview.
		if dockerConfig, err = m.Previewer.RegistryConfig(ctx, env); err != nil {
			fail(fmt.Errorf("Could not read registry credentials: %v", err))
			return
		}
	}
	fmt.Fprintf(out, "Building %s with %s on the agent.\n", image, s.PreviewDockerfile)
	if err = m.Previewer.Build(ctx, agent, encoded, dockerConfig, archive, out); err != nil {
		fail(fmt.Errorf("The build failed: %v", err))
		return
	}
	m.previewStep(id, PreviewStarting, "Starting the container")
	started = true
	if err = m.Previewer.Start(ctx, env, container, image, id, port); err != nil {
		fail(fmt.Errorf("Could not start the preview: %v", err))
		return
	}
	m.previewStep(id, PreviewStarting, "Waiting for the site to answer")
	deadline := time.Now().Add(m.timings().PreviewStartWait)
	for {
		res, err := m.Previewer.Relay(ctx, agent, id, container, "GET", "/", http.Header{})
		if err == nil {
			res.Body.Close()
			fmt.Fprintf(out, "The site answered %d on port %d.\n", res.StatusCode, port)
			break
		}
		if m.Previewer.State != nil {
			if running, logs, stateErr := m.Previewer.State(ctx, env, container); stateErr == nil && !running {
				fmt.Fprintln(out, strings.TrimSpace(logs))
				fail(errors.New("The preview container stopped before the site answered; its last output is in the log"))
				return
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			fail(fmt.Errorf("The site did not answer on port %d within %s: %v. Check the port in the site's connection", port, m.timings().PreviewStartWait, err))
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(2*time.Second, m.timings().PreviewStartWait/10)):
		}
	}
	_, _ = m.DB.Exec(context.Background(), `UPDATE website_previews SET state='ready',step='',ready_at=now(),expires_at=now()+$2::interval,updated_at=now() WHERE id=$1 AND state='starting'`, id, ttl.String())
	fmt.Fprintf(out, "Ready for %s.\n", ttl)
}

// previewArchive writes the source a preview builds: the commit's archive
// and, for a draft, its content, image and code changes written over it.
func (m *Module) previewArchive(ctx context.Context, s Site, src previewSource, archive string, out io.Writer) error {
	t, release, err := m.tree(ctx, s, src.commit)
	if err != nil {
		return err
	}
	defer release()
	overrides := map[string][]byte{}
	if src.source == "draft" {
		d, err := m.loadDraft(ctx, s)
		if err != nil {
			return err
		}
		if d.Version != src.version {
			return errors.New("The draft changed while the preview started; start it again")
		}
		_, files, err := m.files(ctx, s, src.commit)
		if err != nil {
			return err
		}
		changed, _, err := apply(files, d.Operations)
		if err != nil {
			return err
		}
		for name, body := range changed {
			overrides[path.Join(s.ContentDir, name)] = body
		}
		writes, _, err := m.assetWrites(ctx, s, src.commit)
		if err != nil {
			return err
		}
		for name, body := range writes {
			overrides[name] = body
		}
		fmt.Fprintf(out, "Applying %d changed files from draft version %d.\n", len(overrides), d.Version)
	}
	if len(overrides) == 0 {
		f, err := os.Create(archive)
		if err != nil {
			return err
		}
		err = t.Archive(f, maxPreviewSource)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return err
	}
	base := archive + ".base"
	f, err := os.Create(base)
	if err != nil {
		return err
	}
	err = t.Archive(f, maxPreviewSource)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	in, err := os.Open(base)
	if err != nil {
		return err
	}
	defer in.Close()
	o, err := os.Create(archive)
	if err != nil {
		return err
	}
	err = overlay(in, o, overrides)
	if closeErr := o.Close(); err == nil {
		err = closeErr
	}
	return err
}

// overlay copies a tar archive, replacing the files named in overrides
// and adding those it does not have.
func overlay(in io.Reader, out io.Writer, overrides map[string][]byte) error {
	r, w := tar.NewReader(in), tar.NewWriter(out)
	done := map[string]bool{}
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path.Clean(h.Name), "./")
		if body, ok := overrides[name]; ok && h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
			if err = w.WriteHeader(h); err != nil {
				return err
			}
			if _, err = w.Write(body); err != nil {
				return err
			}
			done[name] = true
			continue
		}
		if err = w.WriteHeader(h); err != nil {
			return err
		}
		if _, err = io.Copy(w, r); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		if !done[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		body := overrides[name]
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0)}); err != nil {
			return err
		}
		if _, err := w.Write(body); err != nil {
			return err
		}
	}
	return w.Close()
}

// sweepPreviews removes expired previews and those of disconnected sites.
func (m *Module) sweepPreviews(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE website_previews SET state='expired',step='',updated_at=now()
 WHERE state IN ('ready','starting','building') AND (expires_at<=now() OR site_id IS NULL) RETURNING environment_id,container,image`)
	if err != nil {
		return
	}
	type target struct{ env, container, image string }
	list := []target{}
	for rows.Next() {
		var t target
		if rows.Scan(&t.env, &t.container, &t.image) == nil {
			list = append(list, t)
		}
	}
	rows.Close()
	for _, t := range list {
		if m.Previewer.Remove != nil {
			_ = m.Previewer.Remove(ctx, t.env, t.container, t.image)
		}
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM website_previews WHERE state IN ('expired','failed') AND updated_at<now()-interval '7 days'`)
}

// startPreviews ends previews interrupted while building or starting, then
// removes expired previews every sweep interval.
func (m *Module) startPreviews(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `UPDATE website_previews SET state='failed',step='',error='WeManageIt stopped while the preview was being built. Start it again.',updated_at=now()
 WHERE state IN ('building','starting') RETURNING environment_id,container,image`)
	if err != nil {
		return err
	}
	type target struct{ env, container, image string }
	list := []target{}
	for rows.Next() {
		var t target
		if rows.Scan(&t.env, &t.container, &t.image) == nil {
			list = append(list, t)
		}
	}
	rows.Close()
	go func() {
		for _, t := range list {
			if m.Previewer.Remove != nil {
				_ = m.Previewer.Remove(ctx, t.env, t.container, t.image)
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.timings().PreviewSweep):
				m.sweepPreviews(ctx)
			}
		}
	}()
	return rows.Err()
}

// previewDomains caches the preview domain for routing requests by host.
type previewDomains struct {
	mu     sync.Mutex
	domain string
	loaded time.Time
}

func (d *previewDomains) set(domain string) {
	d.mu.Lock()
	d.domain, d.loaded = domain, time.Now()
	d.mu.Unlock()
}

func (m *Module) previewDomain(ctx context.Context) string {
	d := &m.domains
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.loaded) > 30*time.Second {
		var domain string
		if m.DB.QueryRow(ctx, `SELECT preview_domain FROM website_settings WHERE id=1`).Scan(&domain) == nil {
			d.domain = domain
		}
		d.loaded = time.Now()
	}
	return d.domain
}

// previewRequestHeaders are passed on to a preview; cookies, credentials
// and forwarding headers never are.
var previewRequestHeaders = []string{"Accept", "Accept-Language", "If-None-Match", "If-Modified-Since", "Range", "User-Agent"}

// previewResponseDrops are a preview's headers that are not passed on.
var previewResponseDrops = []string{"Set-Cookie", "Set-Cookie2", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Access-Control-Allow-Headers",
	"Access-Control-Allow-Methods", "Access-Control-Expose-Headers", "Clear-Site-Data", "Strict-Transport-Security", "Public-Key-Pins", "Alt-Svc", "Refresh",
	"Content-Security-Policy-Report-Only", "Service-Worker-Allowed", "Link", "Location", "Connection", "Keep-Alive", "Transfer-Encoding", "Content-Length"}

// PreviewHosts serves previews at their own hosts below the preview
// domain. Only GET and HEAD of a ready preview answer there; WeManageIt's
// app, API and everything else are not found. Other hosts go to next.
func (m *Module) PreviewHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := hostOnly(r.Host)
		domain := ""
		if strings.Count(host, ".") >= 2 {
			domain = m.previewDomain(r.Context())
		}
		label, ok := strings.CutSuffix(host, "."+domain)
		if domain == "" || !ok || !labelPattern.MatchString(label) {
			next.ServeHTTP(w, r)
			return
		}
		m.servePreview(w, r, host)
	})
}

// previewPage answers on a preview host for anything that is not the
// preview: plain text, never a page of WeManageIt's.
func previewPage(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// previewCSP sandboxes a preview: its scripts run in an opaque origin
// without cookies or storage, it may be framed only by the WeManageIt
// address that started it, and it cannot submit forms or change its base.
func previewCSP(origin string) string {
	ancestors := "'none'"
	if origin != "" && !strings.ContainsAny(origin, " ;,\r\n") {
		ancestors = origin
	}
	return "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; frame-ancestors " + ancestors + "; form-action 'none'; base-uri 'self'; object-src 'none'"
}

func (m *Module) servePreview(w http.ResponseWriter, r *http.Request, host string) {
	var id, env, container, origin string
	err := m.DB.QueryRow(r.Context(), `SELECT id::text,environment_id,container,origin FROM website_previews WHERE host=$1 AND state='ready' AND expires_at>now()`, host).Scan(&id, &env, &container, &origin)
	if err != nil {
		previewPage(w, 404, "This preview has expired or does not exist. Start a new one in WeManageIt.")
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		previewPage(w, 405, "Previews answer GET and HEAD only.")
		return
	}
	if r.URL.Path == BridgePath {
		h := w.Header()
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		w.WriteHeader(200)
		if r.Method != "HEAD" {
			_, _ = w.Write(bridgeScript(origin))
		}
		return
	}
	target := r.URL.RequestURI()
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || len(target) > 8192 {
		previewPage(w, 400, "Invalid address.")
		return
	}
	agent, err := m.Previewer.Agent(r.Context(), env)
	if err != nil || agent == "" || m.Previewer.Relay == nil {
		previewPage(w, 502, "The preview's server is not reachable.")
		return
	}
	header := http.Header{}
	for _, k := range previewRequestHeaders {
		if v := r.Header.Get(k); v != "" {
			header.Set(k, v)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	res, err := m.Previewer.Relay(ctx, agent, id, container, r.Method, target, header)
	if err != nil {
		previewPage(w, 502, "The preview did not answer: "+err.Error())
		return
	}
	defer res.Body.Close()
	h := w.Header()
	for k, v := range res.Header {
		h[k] = v
	}
	for _, k := range previewResponseDrops {
		h.Del(k)
	}
	// Redirects stay on the preview's own host.
	if loc := res.Header.Get("Location"); loc != "" && res.StatusCode >= 300 && res.StatusCode < 400 {
		if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
			h.Set("Location", loc)
		}
	}
	h.Add("Content-Security-Policy", previewCSP(origin))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	var body io.Reader = io.LimitReader(res.Body, 32<<20)
	// HTML pages get the bridge, so the editor can follow them.
	if r.Method == "GET" && injectable(res) {
		page, err := io.ReadAll(io.LimitReader(res.Body, maxInjected+1))
		if err != nil {
			previewPage(w, 502, "The preview's answer was cut off.")
			return
		}
		if len(page) <= maxInjected {
			page = inject(page)
			body = bytes.NewReader(page)
		} else {
			body = io.MultiReader(bytes.NewReader(page), io.LimitReader(res.Body, 32<<20-int64(len(page))))
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method != "HEAD" {
		_, _ = io.Copy(w, body)
	}
}
