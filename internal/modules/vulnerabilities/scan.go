package vulnerabilities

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
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// Settings returns the vulnerability settings.
func (m *Module) Settings(ctx context.Context) (Settings, error) { return m.settings(ctx) }

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT auto_scan,scope,max_age_hours,auto_refresh,db_repository,full_scan,full_scan_time,full_scan_day,skip_programs,version FROM vuln_settings`).
		Scan(&s.AutoScan, &s.Scope, &s.MaxAgeHours, &s.AutoRefresh, &s.DBRepository, &s.FullScan, &s.FullScanTime, &s.FullScanDay, &s.SkipPrograms, &s.Version)
	return s, err
}

// stale reports whether a database is older than the settings allow.
func (m *Module) stale(db *vulnscan.DB, s Settings) bool {
	return db == nil || db.UpdatedAt == nil || m.now().Sub(*db.UpdatedAt) > time.Duration(s.MaxAgeHours)*time.Hour
}

// workdir is a temporary directory under Dir for one artifact.
func (m *Module) workdir() (string, error) {
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(m.Dir, "work-")
}

func compress(b []byte) []byte {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	w.Write(b)
	w.Close()
	return out.Bytes()
}

func decompress(b []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// sbomInfo detects an SBOM's format and counts its components.
func sbomInfo(b []byte) (format string, components int, err error) {
	var doc struct {
		BOMFormat   string            `json:"bomFormat"`
		Components  []json.RawMessage `json:"components"`
		SPDXVersion string            `json:"spdxVersion"`
		Packages    []json.RawMessage `json:"packages"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return "", 0, errors.New("The SBOM is not JSON")
	}
	switch {
	case doc.BOMFormat == "CycloneDX":
		return "cyclonedx", len(doc.Components), nil
	case strings.HasPrefix(doc.SPDXVersion, "SPDX-"):
		return "spdx", len(doc.Packages), nil
	}
	return "", 0, errors.New("Use a CycloneDX or SPDX JSON SBOM")
}

// saveArtifact stores an SBOM. Images are kept once per image ID and
// platform; hosts and imports replace their SBOM.
func (m *Module) saveArtifact(ctx context.Context, kind, identity, platformName, name string, digests []string, sbom []byte, generator string) (string, error) {
	format, components, err := sbomInfo(sbom)
	if err != nil {
		return "", err
	}
	return m.storeArtifact(ctx, kind, identity, platformName, name, digests, sbom, generator, format, components)
}

// storeArtifact is saveArtifact for an SBOM that was read already.
func (m *Module) storeArtifact(ctx context.Context, kind, identity, platformName, name string, digests []string, sbom []byte, generator, format string, components int) (string, error) {
	if digests == nil {
		digests = []string{}
	}
	raw, _ := json.Marshal(digests)
	var id string
	err := m.DB.QueryRow(ctx, `INSERT INTO vuln_artifacts(id,kind,identity,platform,name,digests,sbom,format,generator,components) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(kind,identity,platform) DO UPDATE SET name=EXCLUDED.name,digests=EXCLUDED.digests,sbom=EXCLUDED.sbom,format=EXCLUDED.format,generator=EXCLUDED.generator,components=EXCLUDED.components
 RETURNING id`, platform.ID(), kind, identity, platformName, name, raw, compress(sbom), format, generator, components).Scan(&id)
	if err == nil && m.ArtifactSaved != nil {
		m.ArtifactSaved(ctx, id)
	}
	return id, err
}

// imageUse is a container (running, with its published ports) or a tag
// using an image.
type imageUse struct {
	kind, name, reference string
	running               bool
	ports                 []string
	// project is a container's Compose project, empty when it has none.
	project string
}

// inventory lists the image IDs on a server with the containers that use
// them, and with scope images also every image by its tag.
func inventory(ctx context.Context, e *containers.Engine, scope string) (map[string][]imageUse, error) {
	out := map[string][]imageUse{}
	b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ImageID string
		Image   string
		Names   []string
		State   string
		Labels  map[string]string
		Ports   []struct {
			PublicPort  int
			PrivatePort int
			Type        string
		}
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.ImageID == "" {
			continue
		}
		name := c.ImageID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		ports := []string{}
		for _, p := range c.Ports {
			if p.PublicPort > 0 {
				if port := fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type); !slices.Contains(ports, port) {
					ports = append(ports, port)
				}
			}
		}
		running := c.State == "running"
		if !running {
			ports = []string{}
		}
		out[c.ImageID] = append(out[c.ImageID], imageUse{"container", name, c.Image, running, ports, c.Labels["com.docker.compose.project"]})
	}
	if scope != "images" {
		return out, nil
	}
	b, err = e.Call(ctx, "GET", "/images/json", nil)
	if err != nil {
		return nil, err
	}
	var images []struct {
		ID       string `json:"Id"`
		RepoTags []string
	}
	if err = json.Unmarshal(b, &images); err != nil {
		return nil, err
	}
	for _, i := range images {
		name := i.ID
		if len(i.RepoTags) > 0 && i.RepoTags[0] != "<none>:<none>" {
			name = i.RepoTags[0]
		}
		out[i.ID] = append(out[i.ID], imageUse{"image", name, name, false, []string{}, ""})
	}
	return out, nil
}

func short(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	return id[:min(12, len(id))]
}

// Time limits of a scan's stages. Every call that reads from a server, or
// runs Trivy, has one, so a stalled export or SBOM ends that image (or that
// step's rescan) instead of the whole run waiting with no end.
var (
	// exportIdle: an image export that sends no data for this long has
	// stalled, and is stopped. Docker streams exports as it writes them.
	exportIdle = 3 * time.Minute
	// imageLimit bounds one image: its export and its SBOM.
	imageLimit = 30 * time.Minute
	// matchLimit bounds matching one SBOM against the advisory database.
	matchLimit = 10 * time.Minute
	// rescanLimit bounds a remediation step's rescan of a server.
	rescanLimit = 60 * time.Minute
)

// errNoSBOM is the error of an image whose SBOM a verification rescan does
// not make: the step did not change it, and it has none yet.
var errNoSBOM = errors.New("no SBOM yet, and the step did not change it")

// imageArtifact returns the artifact for an image, making its SBOM from a
// docker save archive the first time the image ID is seen (unless create
// is false: then errNoSBOM).
func (m *Module) imageArtifact(ctx context.Context, e *containers.Engine, imageID string, create bool, out io.Writer) (string, bool, error) {
	b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(imageID)+"/json", nil)
	if err != nil {
		return "", false, err
	}
	var image struct {
		ID                        string `json:"Id"`
		RepoTags, RepoDigests     []string
		Os, Architecture, Variant string
	}
	if err = json.Unmarshal(b, &image); err != nil || image.ID == "" {
		return "", false, errors.New("Invalid image inspection")
	}
	platformName := image.Os + "/" + image.Architecture
	if image.Variant != "" {
		platformName += "/" + image.Variant
	}
	// The platform the server has: a multi-platform image's inspection may
	// name another one than the one pulled.
	if local := localPlatform(ctx, e, image.ID, platformName); local != "" {
		platformName = local
	}
	name := image.ID
	if len(image.RepoTags) > 0 && image.RepoTags[0] != "<none>:<none>" {
		name = image.RepoTags[0]
	} else if len(image.RepoDigests) > 0 {
		name = image.RepoDigests[0]
	}
	var id string
	err = m.DB.QueryRow(ctx, `SELECT id FROM vuln_artifacts WHERE kind='image' AND identity=$1 AND platform=$2`, image.ID, platformName).Scan(&id)
	if err == nil {
		// The same image ID is the same content; only names may differ.
		raw, _ := json.Marshal(image.RepoDigests)
		_, err = m.DB.Exec(ctx, `UPDATE vuln_artifacts SET name=$2,digests=$3 WHERE id=$1`, id, name, raw)
		return id, false, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if !create {
		return "", false, errNoSBOM
	}
	fmt.Fprintf(out, "Making an SBOM of %s (%s, %s).\n", name, short(image.ID), platformName)
	dir, err := m.workdir()
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(dir)
	// The export and the SBOM within the image's time.
	ictx, cancel := context.WithTimeout(ctx, imageLimit)
	defer cancel()
	archive := filepath.Join(dir, "image.tar")
	if err = exportImage(ictx, e, image.ID, platformName, archive); err != nil {
		return "", false, timedOut(ictx, ctx, err, "The export and SBOM of the image", imageLimit)
	}
	sbomPath := filepath.Join(dir, "sbom.json")
	// Trivy reads Docker archives and OCI layouts; exports may be either.
	if err = vulnscan.ScanExport(archive, image.ID, platformName, func(input string) error { return m.Scanner.ImageSBOM(ictx, input, sbomPath) }); err != nil {
		return "", false, timedOut(ictx, ctx, err, "The export and SBOM of the image", imageLimit)
	}
	sbom, err := os.ReadFile(sbomPath)
	if err != nil {
		return "", false, err
	}
	version, _, _ := m.Scanner.Version(ctx)
	id, err = m.saveArtifact(ctx, "image", image.ID, platformName, name, image.RepoDigests, sbom, "trivy "+version)
	return id, true, err
}

// exportPath is where an engine exports an image. From API 1.48 (Docker 28)
// it asks for only the platform scanned: otherwise Docker's containerd
// image store exports every platform of a multi-platform image, and fails
// part-way on those it never pulled. Engines otherwise use API 1.47 at
// most (prefix), so this request names 1.48 itself.
func exportPath(prefix, apiVersion, imageID, platformName string) string {
	path := "/images/" + url.PathEscape(imageID) + "/get"
	var major, minor int
	parts := strings.Split(platformName, "/")
	if _, err := fmt.Sscanf(apiVersion, "%d.%d", &major, &minor); err != nil || major != 1 || minor < 48 || len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return prefix + path
	}
	p := at148(prefix) + path
	spec := map[string]string{"os": parts[0], "architecture": parts[1]}
	if len(parts) > 2 {
		spec["variant"] = parts[2]
	}
	raw, _ := json.Marshal(spec)
	return p + "?platform=" + url.QueryEscape(string(raw))
}

// timedOut says that a stage ran out of its own time (ctx is the stage's,
// parent the caller's), or returns err as it is.
func timedOut(ctx, parent context.Context, err error, what string, limit time.Duration) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
		return fmt.Errorf("%s did not finish within %s, so it was stopped", what, limit)
	}
	return err
}

// localPlatform is the platform of an image the server has, when its
// inspection names one the server does not have: Docker's containerd image
// store names a multi-platform image by its index, and inspects it as the
// engine's default platform even when only another one was pulled (an
// export for that platform then fails with "does not provide the
// specified platform"). Empty when the inspection's platform is there, or
// the engine cannot say (before API 1.48).
func localPlatform(ctx context.Context, e *containers.Engine, imageID, inspected string) string {
	var major, minor int
	if _, err := fmt.Sscanf(e.APIVersion, "%d.%d", &major, &minor); err != nil || major != 1 || minor < 48 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var image struct {
		Manifests []struct {
			Kind      string
			Available bool
			ImageData *struct{ Platform ociPlatform }
		}
	}
	if !getAt148(ctx, e, "/images/"+url.PathEscape(imageID)+"/json?manifests=1", &image) {
		return ""
	}
	available := []string{}
	for _, m := range image.Manifests {
		if m.Kind != "image" || !m.Available || m.ImageData == nil {
			continue
		}
		if p := m.ImageData.Platform.String(); p != "" && !slices.Contains(available, p) {
			available = append(available, p)
		}
	}
	if len(available) == 0 {
		return ""
	}
	// Several platforms on the server: the one its containers run (running
	// ones first) is the one to scan.
	if len(available) > 1 {
		if p := containerPlatform(ctx, e, imageID); slices.Contains(available, p) {
			if p == inspected {
				return ""
			}
			return p
		}
	}
	if slices.Contains(available, inspected) {
		return ""
	}
	return available[0]
}

// ociPlatform is a platform as Docker's API gives it.
type ociPlatform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant"`
}

// String is os/architecture[/variant], or "" when it names no platform.
func (p ociPlatform) String() string {
	if p.OS == "" || p.OS == "unknown" {
		return ""
	}
	s := p.OS + "/" + p.Architecture
	if p.Variant != "" {
		s += "/" + p.Variant
	}
	return s
}

// at148 is an engine's path prefix (Engine.Prefix) asking for API 1.48,
// which the engine's own prefix (1.47 at most) does not reach.
func at148(prefix string) string {
	if i := strings.LastIndex(prefix, "/v1."); i >= 0 {
		return prefix[:i] + "/v1.48"
	}
	return strings.TrimRight(prefix, "/") + "/v1.48"
}

// getAt148 reads path from the engine at API 1.48 into v.
func getAt148(ctx context.Context, e *containers.Engine, path string, v any) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", e.Base+at148(e.Prefix)+path, nil)
	if err != nil {
		return false
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(v) == nil
}

// containerPlatform is the platform the image's containers run, from
// their image manifests (API 1.48): a running container's first, else a
// stopped one's; "" when none says.
func containerPlatform(ctx context.Context, e *containers.Engine, imageID string) string {
	filters, _ := json.Marshal(map[string][]string{"ancestor": {imageID}})
	var list []struct {
		ImageID                 string
		State                   string
		ImageManifestDescriptor *struct{ Platform *ociPlatform }
	}
	if !getAt148(ctx, e, "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), &list) {
		return ""
	}
	stopped := ""
	for _, c := range list {
		if c.ImageID != imageID || c.ImageManifestDescriptor == nil || c.ImageManifestDescriptor.Platform == nil {
			continue
		}
		p := c.ImageManifestDescriptor.Platform.String()
		if p == "" {
			continue
		}
		if c.State == "running" {
			return p
		}
		if stopped == "" {
			stopped = p
		}
	}
	return stopped
}

// errExportStalled ends an export that sent nothing for exportIdle.
var errExportStalled = errors.New("export stalled")

// idleReader resets its timer whenever data arrives.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	idle  time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.idle)
	}
	return n, err
}

// exportImage saves an image (docker save) to archive. An export that sends
// nothing for exportIdle (before or during the transfer) is stopped: the
// request's context ends, which also ends an agent's stream of it. When
// Docker says the image does not provide the platform asked for, it is
// exported once more without naming one.
func exportImage(ctx context.Context, e *containers.Engine, imageID, platformName, archive string) error {
	err := exportOnce(ctx, e, imageID, platformName, archive)
	if err != nil && platformName != "" && strings.Contains(err.Error(), "does not provide the specified platform") && ctx.Err() == nil {
		if again := exportOnce(ctx, e, imageID, "", archive); again == nil {
			return nil
		}
	}
	return err
}

func exportOnce(ctx context.Context, e *containers.Engine, imageID, platformName, archive string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(exportIdle, func() { cancel(errExportStalled) })
	defer stall.Stop()
	failed := func(err error) error {
		if errors.Is(context.Cause(ctx), errExportStalled) {
			return fmt.Errorf("Could not export the image: Docker sent no data for %s, so the export was stopped", exportIdle)
		}
		return fmt.Errorf("Could not export the image: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", e.Base+exportPath(e.Prefix, e.APIVersion, imageID, platformName), nil)
	if err != nil {
		return err
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return failed(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(&idleReader{res.Body, stall, exportIdle}, 4096))
		var m struct{ Message string }
		if json.Unmarshal(b, &m) == nil && m.Message != "" {
			return fmt.Errorf("Could not export the image (HTTP %d): %s", res.StatusCode, m.Message)
		}
		return fmt.Errorf("Could not export the image (HTTP %d)", res.StatusCode)
	}
	f, err := os.Create(archive)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, &idleReader{res.Body, stall, exportIdle})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return failed(err)
	}
	return nil
}

// hostArtifact makes the SBOM of a server's operating system packages from
// the package databases its agent sends.
func (m *Module) hostArtifact(ctx context.Context, envID, agentID, name string, out io.Writer) (string, error) {
	if m.Packages == nil {
		return "", errors.New("Server agents are unavailable")
	}
	fmt.Fprintf(out, "Reading the packages installed on %s.\n", name)
	dir, err := m.workdir()
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, imageLimit)
	defer cancel()
	var archive bytes.Buffer
	if err = m.Packages(ctx, agentID, &archive); err != nil {
		return "", timedOut(ctx, parent, err, "Reading the packages", imageLimit)
	}
	root := filepath.Join(dir, "root")
	files, err := extractPackages(&archive, root)
	if err != nil {
		return "", err
	}
	if files == 0 {
		return "", errors.New("The agent found no operating system or package database files under its -host-root")
	}
	if w := windowsPackages(root); w != nil {
		id, err := m.saveArtifact(ctx, "host", envID, "host", name, nil, windowsSBOM(w), windowsGenerator)
		if settings, settingsErr := m.settings(ctx); err == nil && settingsErr == nil && settings.AutoRefresh {
			// What could not be downloaded is said with the results.
			_ = m.refreshWindows(ctx, id, out)
		}
		return id, err
	}
	sbomPath := filepath.Join(dir, "sbom.json")
	if err = m.Scanner.RootfsSBOM(ctx, root, sbomPath); err != nil {
		return "", timedOut(ctx, parent, err, "The SBOM of the packages", imageLimit)
	}
	sbom, err := os.ReadFile(sbomPath)
	if err != nil {
		return "", err
	}
	version, _, _ := m.Scanner.Version(ctx)
	return m.saveArtifact(ctx, "host", envID, "host", name, nil, sbom, "trivy "+version)
}

// extractPackages writes the agent's archive of package files below root,
// accepting only regular files with plain relative names.
func extractPackages(r io.Reader, root string) (int, error) {
	tr := tar.NewReader(r)
	files := 0
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return files, errors.New("The agent sent an unreadable package archive")
		}
		name := path.Clean(h.Name)
		if h.Typeflag != tar.TypeReg || name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			continue
		}
		if total += h.Size; total > 512<<20 {
			return files, errors.New("The package archive is too large")
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return files, err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return files, err
		}
		_, err = io.Copy(f, io.LimitReader(tr, h.Size))
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return files, err
		}
		files++
	}
}

// uncertainty explains why a finding's affected or fixed state is not
// settled, or returns "".
func uncertainty(f vulnscan.Finding, coverage, os string) string {
	reasons := []string{}
	switch f.Status {
	case "unknown", "under_investigation":
		reasons = append(reasons, "The advisory source has not decided whether this version is affected")
	case "fix_deferred", "will_not_fix", "end_of_life":
		reasons = append(reasons, "The distribution reports "+strings.ReplaceAll(f.Status, "_", " ")+"; no fixed version is planned")
	}
	if vulnscan.Provisional(f.Advisory) {
		reasons = append(reasons, "Provisional identifier: no CVE has been assigned yet")
	}
	if f.Severity == "UNKNOWN" {
		reasons = append(reasons, "The severity has not been rated yet")
	}
	if coverage == "eosl" {
		reasons = append(reasons, os+" is past its end of support, so fix information may be out of date")
	}
	return strings.Join(reasons, ". ")
}

type existing struct {
	id, pkg, installed, fixed, status, severity string
	resolved, seen                              bool
	scanners                                    []string
	evidence                                    map[string]Evidence
}

func describeDB(db *vulnscan.DB) string {
	if db == nil || db.UpdatedAt == nil {
		return "an unknown advisory database"
	}
	return "the advisory database of " + db.UpdatedAt.UTC().Format("2006-01-02 15:04 UTC")
}

// scanArtifact matches an artifact's SBOM against the advisory database and
// records the scan and the findings' changes.
func (m *Module) scanArtifact(ctx context.Context, id string, out io.Writer) (Scan, error) {
	scan := Scan{ID: platform.ID(), JobID: jobs.Current(ctx), Scanner: "trivy", At: m.now()}
	var name string
	var stored []byte
	if err := m.DB.QueryRow(ctx, `SELECT name,sbom FROM vuln_artifacts WHERE id=$1`, id).Scan(&name, &stored); err != nil {
		return scan, errors.New("The artifact was deleted")
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return scan, err
	}
	sbom, err := decompress(stored)
	if err != nil {
		return scan, err
	}
	dir, err := m.workdir()
	if err != nil {
		return scan, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "sbom.json")
	if err = os.WriteFile(file, sbom, 0600); err != nil {
		return scan, err
	}
	mctx, cancel := context.WithTimeout(ctx, matchLimit)
	report, scanErr := m.matchSBOM(mctx, sbom, file)
	if scanErr != nil {
		scanErr = timedOut(mctx, ctx, scanErr, "Matching against the advisory database", matchLimit)
	}
	cancel()
	scan.ScannerVersion, scan.Adapter = report.Version, report.Adapter
	if report.Scanner != "" {
		scan.Scanner = report.Scanner
	}
	if report.Adapter == "" {
		scan.Adapter = vulnscan.TrivyAdapter
	}
	if scanErr != nil {
		scan.Status, scan.Error = "error", scanErr.Error()
	} else {
		db := report.DB
		scan.DB = &db
		scan.Status = report.Coverage
		if m.stale(&db, settings) {
			scan.Status = "stale"
		}
		notes, _ := json.Marshal(report.Notes)
		ecosystems, _ := json.Marshal(report.Ecosystems)
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_artifacts SET os=$2,coverage=$3,notes=$4,ecosystems=$5 WHERE id=$1`, id, report.OS, report.Coverage, notes, ecosystems); err != nil {
			return scan, err
		}
		if err = m.record(ctx, id, report, &scan); err != nil {
			return scan, err
		}
	}
	dbJSON, _ := json.Marshal(scan.DB)
	var job any
	if scan.JobID != "" {
		job = scan.JobID
	}
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO vuln_scans(id,artifact_id,job_id,scanner,scanner_version,adapter,db,status,error,findings,new,resolved,at,advisories) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		scan.ID, id, job, scan.Scanner, scan.ScannerVersion, scan.Adapter, dbJSON, scan.Status, scan.Error, scan.Findings, scan.New, scan.Resolved, scan.At, scan.Advisories); err != nil {
		return scan, err
	}
	switch scan.Status {
	case "error":
		fmt.Fprintf(out, "  %s: not scanned: %s\n", name, scan.Error)
		return scan, errors.New(name + ": " + scan.Error)
	case "unsupported":
		fmt.Fprintf(out, "  %s: not checked: %s\n", name, strings.Join(report.Notes, "; "))
	default:
		fmt.Fprintf(out, "  %s: %d findings", name, scan.Findings)
		if scan.Advisories != scan.Findings {
			fmt.Fprintf(out, " of %d advisories", scan.Advisories)
		}
		fmt.Fprintf(out, " (%d new, %d resolved)", scan.New, scan.Resolved)
		if s := scan.churnSummary(5); s != "" {
			fmt.Fprintf(out, "; mostly %s", s)
		}
		if scan.Status == "stale" {
			fmt.Fprintf(out, "; the advisory database is older than %d hours", settings.MaxAgeHours)
		}
		if len(report.Notes) > 0 {
			fmt.Fprintf(out, "; %s", strings.Join(report.Notes, "; "))
		}
		fmt.Fprintln(out, ".")
	}
	return scan, nil
}

// record merges a report into the artifact's findings: new findings,
// changes, reappearances and findings no longer reported, each with an
// event. Findings are never deleted.
func (m *Module) record(ctx context.Context, artifact string, report vulnscan.Report, scan *Scan) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT 1 FROM vuln_artifacts WHERE id=$1 FOR UPDATE`, artifact); err != nil {
		return err
	}
	var os string
	var coverage string
	// A match of an image no server uses any more (its findings resolved as
	// No Longer Deployed), such as a database refresh's rescan that listed
	// it while a scan unlinked it, must not reopen its findings: only a
	// scan that links the image to a server again does.
	var undeployed bool
	if err = tx.QueryRow(ctx, `SELECT os,coverage,kind='image' AND NOT candidate AND NOT EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id)
 FROM vuln_artifacts a WHERE id=$1`, artifact).Scan(&os, &coverage, &undeployed); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id,advisory,package,installed,fixed,status,severity,resolved_at IS NOT NULL,scanners,evidence FROM vuln_findings WHERE artifact_id=$1 ORDER BY resolved_at IS NOT NULL,last_seen DESC,id`, artifact)
	if err != nil {
		return err
	}
	// A finding is an advisory for a package: the installed version is what
	// it was seen in last, so an upgrade that does not fix it keeps it open
	// rather than resolving it and detecting it again.
	known := []*existing{}
	byPackage := map[string][]*existing{}
	for rows.Next() {
		var e existing
		var advisory string
		var evidence []byte
		if err = rows.Scan(&e.id, &advisory, &e.pkg, &e.installed, &e.fixed, &e.status, &e.severity, &e.resolved, &e.scanners, &evidence); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal(evidence, &e.evidence)
		if e.evidence == nil {
			e.evidence = map[string]Evidence{}
		}
		known = append(known, &e)
		byPackage[advisory+"\x00"+e.pkg] = append(byPackage[advisory+"\x00"+e.pkg], &e)
	}
	rows.Close()
	// Each reported finding takes the row of its exact version first (one
	// package can be installed in several versions, as libraries in an
	// image are), then the newest open row, then the newest resolved one.
	match := make([]*existing, len(report.Findings))
	for i, f := range report.Findings {
		for _, e := range byPackage[f.Advisory+"\x00"+f.Package] {
			if !e.seen && e.installed == f.Installed {
				match[i], e.seen = e, true
				break
			}
		}
	}
	for i, f := range report.Findings {
		if match[i] != nil {
			continue
		}
		for _, e := range byPackage[f.Advisory+"\x00"+f.Package] {
			if !e.seen {
				match[i], e.seen = e, true
				break
			}
		}
	}
	now := m.now()
	event := func(id, kind, detail string) error {
		_, err := tx.Exec(ctx, `INSERT INTO vuln_events(finding_id,at,kind,detail) VALUES($1,$2,$3,$4)`, id, now, kind, detail)
		return err
	}
	by := report.Scanner + " " + report.Version + " with " + describeDB(&report.DB)
	for i, f := range report.Findings {
		ev := Evidence{Version: report.Version, Adapter: report.Adapter, DB: &report.DB, Status: f.Status, Fixed: f.Fixed, Severity: f.Severity, Source: f.Source, SeenAt: now}
		uncertain := uncertainty(f, coverage, os)
		e := match[i]
		if e == nil {
			id := platform.ID()
			evidence, _ := json.Marshal(map[string]Evidence{report.Scanner: ev})
			if _, err = tx.Exec(ctx, `INSERT INTO vuln_findings(id,artifact_id,advisory,aliases,package,ecosystem,purl,installed,fixed,status,severity,score,title,url,source,source_url,published,scanners,evidence,uncertain,first_seen,last_seen,src_package)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$21,$22)`,
				id, artifact, f.Advisory, f.Aliases, f.Package, f.Ecosystem, f.PURL, f.Installed, f.Fixed, f.Status, f.Severity, f.Score, f.Title, f.URL, f.Source, f.SourceURL, f.Published,
				[]string{report.Scanner}, evidence, uncertain, now, f.SourcePackage); err != nil {
				return err
			}
			if err = event(id, "detected", "Reported by "+by); err != nil {
				return err
			}
			scan.New++
			scan.churn(f.Package, 0)
			continue
		}
		e.evidence[report.Scanner] = ev
		evidence, _ := json.Marshal(e.evidence)
		scanners := e.scanners
		if !slices.Contains(scanners, report.Scanner) {
			scanners = append(scanners, report.Scanner)
		}
		if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET aliases=$2,ecosystem=$3,purl=$4,fixed=$5,status=$6,severity=$7,score=$8,title=$9,url=$10,source=$11,source_url=$12,published=$13,
 scanners=$14,evidence=$15,uncertain=$16,last_seen=$17,resolved_at=CASE WHEN $20 THEN resolved_at END,installed=$18,src_package=$19,
 workflow=CASE WHEN workflow='verified' AND NOT $20 THEN 'investigating' ELSE workflow END WHERE id=$1`,
			e.id, f.Aliases, f.Ecosystem, f.PURL, f.Fixed, f.Status, f.Severity, f.Score, f.Title, f.URL, f.Source, f.SourceURL, f.Published, scanners, evidence, uncertain, now, f.Installed, f.SourcePackage, undeployed); err != nil {
			return err
		}
		changes := []string{}
		if e.installed != f.Installed {
			changes = append(changes, fmt.Sprintf("installed %s → %s, still affected", e.installed, f.Installed))
		}
		if e.fixed != f.Fixed {
			changes = append(changes, fmt.Sprintf("fixed version %q → %q", e.fixed, f.Fixed))
		}
		if e.status != f.Status {
			changes = append(changes, fmt.Sprintf("status %s → %s", e.status, f.Status))
		}
		if e.severity != f.Severity {
			changes = append(changes, fmt.Sprintf("severity %s → %s", e.severity, f.Severity))
		}
		switch {
		case e.resolved && !undeployed:
			err = event(e.id, "reopened", "Reported again by "+by)
		case len(changes) > 0:
			err = event(e.id, "changed", "Changed by "+by+": "+strings.Join(changes, ", "))
		}
		if err != nil {
			return err
		}
	}
	// A scan that could not read the operating system's packages says
	// nothing about them, so it resolves nothing.
	if report.Coverage != "unsupported" {
		for _, e := range known {
			if e.seen || e.resolved {
				continue
			}
			if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET resolved_at=$2 WHERE id=$1`, e.id, now); err != nil {
				return err
			}
			if err = event(e.id, "resolved", "No longer reported by "+by); err != nil {
				return err
			}
			scan.Resolved++
			scan.churn(e.pkg, 1)
		}
	}
	scan.Findings = len(report.Findings)
	scan.Advisories = advisories(report.Findings)
	return tx.Commit(ctx)
}

// advisories counts findings once per advisory and source package: every
// binary package of one source (linux-image-*, linux-headers-* and
// linux-libc-dev from Debian's linux) carries the same advisories.
func advisories(findings []vulnscan.Finding) int {
	seen := map[string]bool{}
	for _, f := range findings {
		seen[f.Advisory+"\x00"+firstNonEmpty(f.SourcePackage, f.Package)] = true
	}
	return len(seen)
}

// churn counts a scan's new (0) and resolved (1) findings by package.
func (s *Scan) churn(pkg string, kind int) {
	if s.changes == nil {
		s.changes = map[string]*[2]int{}
	}
	if s.changes[pkg] == nil {
		s.changes[pkg] = &[2]int{}
	}
	s.changes[pkg][kind]++
}

// churnSummary names the packages behind a large change, most first.
func (s *Scan) churnSummary(limit int) string {
	if s.New+s.Resolved < 100 {
		return ""
	}
	names := make([]string, 0, len(s.changes))
	for name := range s.changes {
		names = append(names, name)
	}
	total := func(n string) int { return s.changes[n][0] + s.changes[n][1] }
	sort.Slice(names, func(i, j int) bool {
		if total(names[i]) != total(names[j]) {
			return total(names[i]) > total(names[j])
		}
		return names[i] < names[j]
	})
	parts := []string{}
	for _, n := range names[:min(limit, len(names))] {
		c := s.changes[n]
		switch {
		case c[0] > 0 && c[1] > 0:
			parts = append(parts, fmt.Sprintf("%s %d new, %d resolved", n, c[0], c[1]))
		case c[0] > 0:
			parts = append(parts, fmt.Sprintf("%s %d new", n, c[0]))
		default:
			parts = append(parts, fmt.Sprintf("%s %d resolved", n, c[1]))
		}
	}
	return strings.Join(parts, "; ")
}

// executeScan scans a server's images and, for agent servers, its packages.
func (m *Module) executeScan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in ScanRequest
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid scan")
	}
	if err := m.scanEnvironment(ctx, in, out); err != nil {
		return err
	}
	// Look for updates that fix what the scan found, when the policy says so.
	m.queueCandidates(context.WithoutCancel(ctx), in.EnvironmentID)
	return nil
}

// scanEnvironment scans a server, as executions do.
func (m *Module) scanEnvironment(ctx context.Context, in ScanRequest, out io.Writer) error {
	_, err := m.scanServer(ctx, in, nil, out)
	return err
}

// verifyScope narrows the rescan that verifies a remediation step to what
// the step changed: new SBOMs only for the images it put in place (Changed;
// the host's packages when the request says Host), the others keeping the
// SBOMs they have. Failed remembers, for the whole run, the images whose
// export or SBOM failed, so a later step's rescan does not try them again.
type verifyScope struct {
	Changed map[string]bool
	Failed  map[string]string
}

// scanOutcome is what a scan could not read: images without an SBOM, by
// image ID, with why (Unread), and the host's packages when they could not
// be read (HostFailed). Linked is set once the server's links were
// recorded: before that, nothing the scan found is recorded.
type scanOutcome struct {
	Unread     map[string]string
	HostFailed string
	Linked     bool
	// Matched are the artifacts matched against the advisory database, and
	// Complete is set once each was tried.
	Matched  int
	Complete bool
}

// transientExport says whether an image's failure may pass by itself
// (the server or Core could not be reached), so a run tries it again.
func transientExport(err error) bool {
	s := err.Error()
	return strings.Contains(s, "Cannot connect to Docker") || strings.Contains(s, "offline")
}

// planRescan sorts a verification rescan's images: those it makes SBOMs
// for (the step changed them), those it skips because their export already
// failed in this run, and the rest, which keep their SBOMs (or stay
// without one).
func planRescan(ids []string, scope *verifyScope) (made, failed, kept []string) {
	made, failed, kept = []string{}, []string{}, []string{}
	for _, id := range ids {
		switch {
		case scope.Failed[id] != "":
			failed = append(failed, id)
		case scope.Changed[id]:
			made = append(made, id)
		default:
			kept = append(kept, id)
		}
	}
	return made, failed, kept
}

// scanServer scans a server: every image it runs (or has), and for agent
// servers its packages. With a scope (a remediation step's rescan), only
// the images the step changed get new SBOMs and are matched again, and it
// says so in a few lines instead of one per image.
func (m *Module) scanServer(ctx context.Context, in ScanRequest, verify *verifyScope, out io.Writer) (scanOutcome, error) {
	outcome := scanOutcome{Unread: map[string]string{}}
	if m.Scanner == nil {
		return outcome, errors.New("No vulnerability scanner is configured")
	}
	env, credentials, err := m.Environments.Get(ctx, in.EnvironmentID)
	if err != nil {
		return outcome, errors.New("The environment was deleted")
	}
	if env.Kind == "kubernetes" {
		return outcome, errors.New(env.Name + " is a Kubernetes cluster; scans cover Docker servers")
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return outcome, err
	}
	scope := "images used by containers"
	if settings.Scope == "images" {
		scope = "every image"
	}
	if verify == nil {
		fmt.Fprintf(out, "Scanning %s: %s.\n", env.Name, scope)
	}
	images := map[string][]imageUse{}
	e, err := containers.NewEngine(ctx, env, credentials, m.Environments.AgentTransport)
	if err == nil {
		defer e.Close()
		// Image archives outlast the usual request timeout; each image has its
		// own limits (imageArtifact).
		e.HTTP.Timeout = 0
		images, err = inventory(ctx, e, settings.Scope)
	}
	if err != nil && ctx.Err() == nil && m.onWindows(ctx, env.Endpoint) {
		// Docker is rare there; Windows itself is scanned all the same.
		images, err = map[string][]imageUse{}, nil
	}
	if err != nil {
		return outcome, err
	}
	ids := make([]string, 0, len(images))
	for id := range images {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	// What this scan reads, and what it says per image: all of it, or for a
	// step's rescan only what the step changed.
	create := map[string]bool{}
	detail := out
	if verify != nil {
		made, failed, kept := planRescan(ids, verify)
		for _, id := range made {
			create[id] = true
		}
		for _, id := range failed {
			outcome.Unread[id] = verify.Failed[id]
		}
		what := fmt.Sprintf("%d %s the step changed", len(made), plural(len(made), "image", "images"))
		if in.Host {
			what += " and the host packages"
		}
		fmt.Fprintf(out, "  Rescanning %s: %s; %d other %s keep their SBOMs.\n", env.Name, what, len(kept), plural(len(kept), "image", "images"))
		if len(failed) > 0 {
			names := []string{}
			for _, id := range failed {
				names = append(names, short(id))
			}
			fmt.Fprintf(out, "  Not tried again (failed earlier in this run): %s.\n", strings.Join(names, ", "))
		}
		detail = io.Discard
	} else {
		for _, id := range ids {
			create[id] = true
		}
	}
	artifacts, failures := []string{}, []string{}
	type link struct {
		artifact, kind, name, reference string
		running                         bool
		ports                           []string
		project                         string
	}
	links := []link{}
	created := 0
	// The artifacts matched below: all, or for a step's rescan only those of
	// the images it changed and the host's.
	match := []string{}
	// imageOf is each image artifact's image ID.
	imageOf := map[string]string{}
	// Images in use whose SBOM could not be made keep the links they had:
	// the scan says nothing about them.
	unread := []string{}
	// notTried are the unread images a step's rescan did not try (no SBOM,
	// and the step did not change them): unread, so a step whose containers
	// run one is not verified, but not failed either.
	notTried := map[string]bool{}
	for _, imageID := range ids {
		if why := outcome.Unread[imageID]; why != "" {
			failures = append(failures, short(imageID)+": "+why)
			unread = append(unread, imageID)
			continue
		}
		id, isNew, err := m.imageArtifact(ctx, e, imageID, create[imageID], out)
		if errors.Is(err, errNoSBOM) {
			// Not the step's: it keeps its links, and says nothing new.
			unread = append(unread, imageID)
			outcome.Unread[imageID] = err.Error()
			notTried[imageID] = true
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return outcome, ctx.Err()
			}
			fmt.Fprintf(out, "  %s: %v\n", short(imageID), err)
			failures = append(failures, short(imageID)+": "+err.Error())
			unread = append(unread, imageID)
			outcome.Unread[imageID] = err.Error()
			if verify != nil && !transientExport(err) {
				verify.Failed[imageID] = err.Error()
			}
			continue
		}
		if isNew {
			created++
		}
		artifacts = append(artifacts, id)
		imageOf[id] = imageID
		if create[imageID] {
			match = append(match, id)
		}
		for _, use := range images[imageID] {
			links = append(links, link{id, use.kind, use.name, use.reference, use.running, use.ports, use.project})
		}
	}
	imageFailures := len(unread)
	if verify != nil {
		// Images without an SBOM that the step did not change were not
		// tried, so they are not counted as failed.
		imageFailures = 0
		for _, id := range unread {
			if outcome.Unread[id] != "" && !notTried[id] {
				imageFailures++
			}
		}
	}
	host, hostError := "not-agent", ""
	agentID, isAgent := strings.CutPrefix(env.Endpoint, "agent://")
	// A step's rescan reads the host's packages only for a package step;
	// the host keeps its SBOM and link otherwise.
	keepHost := verify != nil && !in.Host
	if (in.Host || isAgent) && !keepHost {
		id, err := m.hostArtifact(ctx, env.ID, agentID, env.Name, detail)
		switch {
		case !isAgent:
			fmt.Fprintln(out, "  Host packages: inventories of a server's own packages need the WeManageIt agent with -host-root.")
			failures = append(failures, "host packages need the agent")
			outcome.HostFailed = "the server has no agent"
		case err != nil:
			if ctx.Err() != nil {
				return outcome, ctx.Err()
			}
			fmt.Fprintf(out, "  Host packages: %v\n", err)
			host, hostError = "failed", err.Error()
			outcome.HostFailed = err.Error()
			if in.Host {
				failures = append(failures, "host packages: "+err.Error())
			}
		default:
			artifacts = append(artifacts, id)
			match = append(match, id)
			host = "covered"
			links = append(links, link{id, "host", env.Name, "", true, []string{}, ""})
		}
	}
	if verify == nil {
		match = artifacts
	}
	// The server's links now match what it runs, except what this scan could
	// not read: images without an SBOM, and the host when its packages
	// could not be read (or were not read).
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return outcome, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM vuln_links l WHERE l.environment_id=$1
 AND NOT (l.artifact_id IN (SELECT id FROM vuln_artifacts WHERE kind='image' AND identity=ANY($2)))
 AND NOT (l.kind='host' AND $3)`, env.ID, unread, host == "failed" || keepHost); err != nil {
		return outcome, err
	}
	for _, l := range links {
		if _, err = tx.Exec(ctx, `INSERT INTO vuln_links(artifact_id,environment_id,kind,resource,reference,seen_at,running,ports,project) VALUES($1,$2,$3,$4,$5,now(),$6,$7,$8) ON CONFLICT DO NOTHING`, l.artifact, env.ID, l.kind, l.name, l.reference, l.running, l.ports, l.project); err != nil {
			return outcome, err
		}
	}
	// Images a fix check pulled are in use now, so their findings count.
	if _, err = tx.Exec(ctx, `UPDATE vuln_artifacts SET candidate=false WHERE candidate AND id IN (SELECT artifact_id FROM vuln_links WHERE environment_id=$1)`, env.ID); err != nil {
		return outcome, err
	}
	// Coverage is kept apart from findings: what was scanned, not what was
	// found. A step's rescan that did not read the host leaves its coverage.
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_coverage(environment_id,scanned_at,scope,images,sboms,failed,host,host_error) VALUES($1,now(),$2,$3,$4,$5,$6,$7)
 ON CONFLICT(environment_id) DO UPDATE SET scanned_at=now(),scope=EXCLUDED.scope,images=EXCLUDED.images,sboms=EXCLUDED.sboms,failed=EXCLUDED.failed,
 host=CASE WHEN $8 THEN vuln_coverage.host ELSE EXCLUDED.host END,host_error=CASE WHEN $8 THEN vuln_coverage.host_error ELSE EXCLUDED.host_error END`,
		env.ID, settings.Scope, len(ids), len(ids)-len(unread), imageFailures, host, hostError, keepHost); err != nil {
		return outcome, err
	}
	if err = tx.Commit(ctx); err != nil {
		return outcome, err
	}
	outcome.Linked = true
	if verify == nil {
		fmt.Fprintf(out, "%d images (%d new SBOMs). Matching against the advisory database:\n", len(ids), created)
	}
	unmatched := 0
	var findings, added, resolved int
	for _, id := range match {
		scan, err := m.scanArtifact(ctx, id, detail)
		if err != nil {
			if ctx.Err() != nil {
				return outcome, ctx.Err()
			}
			if verify != nil {
				fmt.Fprintf(out, "  %v\n", err)
			}
			failures = append(failures, err.Error())
			unmatched++
			// Its findings are not known: the same as not read.
			if imageID := imageOf[id]; imageID != "" {
				outcome.Unread[imageID] = err.Error()
			} else {
				outcome.HostFailed = err.Error()
			}
			continue
		}
		outcome.Matched++
		findings, added, resolved = findings+scan.Findings, added+scan.New, resolved+scan.Resolved
	}
	outcome.Complete = true
	if verify != nil {
		fmt.Fprintf(out, "  Matched %d %s: %d findings (%d new, %d resolved).\n", outcome.Matched, plural(outcome.Matched, "SBOM", "SBOMs"), findings, added, resolved)
	}
	if err = m.prioritizeAll(ctx, detail); err != nil {
		return outcome, err
	}
	// Changes proposed to Git that now run close their findings.
	if err = m.verifyChanges(ctx, env.ID); err != nil {
		return outcome, err
	}
	if err = m.verifyRestarts(ctx, env); err != nil {
		return outcome, err
	}
	// Images no server uses any more stop counting. A scan that missed
	// some of this server's images leaves that to a complete one.
	if len(unread) == 0 && unmatched == 0 {
		n, err := m.resolveUndeployed(ctx)
		if err != nil {
			return outcome, err
		}
		if n > 0 {
			fmt.Fprintf(out, "%d findings resolved: their images are no longer deployed on any Server.\n", n)
		}
	}
	if len(failures) > 0 {
		return outcome, fmt.Errorf("Some of %s could not be scanned: %s", env.Name, strings.Join(failures, "; "))
	}
	if verify == nil {
		fmt.Fprintln(out, "Scan complete.")
	}
	return outcome, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// executeRescan matches stored SBOMs again, without touching servers: all
// of them, or the IDs given.
func (m *Module) executeRescan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ Artifacts []string }
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid rescan")
	}
	if m.Scanner == nil {
		return errors.New("No vulnerability scanner is configured")
	}
	return m.rescan(ctx, in.Artifacts, out)
}

func (m *Module) rescan(ctx context.Context, ids []string, out io.Writer) error {
	if len(ids) == 0 {
		// Images no server uses any more are left out: their findings stay
		// resolved as No Longer Deployed (record keeps them so if one is
		// matched anyway, as when a scan unlinks it meanwhile).
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM vuln_artifacts a WHERE NOT candidate
 AND (kind<>'image' OR EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id)) ORDER BY name`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
	}
	fmt.Fprintf(out, "Matching %d SBOMs against the advisory database:\n", len(ids))
	failures := []string{}
	for _, id := range ids {
		if _, err := m.scanArtifact(ctx, id, out); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, err.Error())
		}
	}
	if err := m.prioritizeAll(ctx, out); err != nil {
		return err
	}
	if len(failures) > 0 {
		return errors.New("Some SBOMs could not be scanned: " + strings.Join(failures, "; "))
	}
	return nil
}

// executeRefresh downloads the advisory database, then matches every SBOM
// again so new advisories show up without scanning servers.
func (m *Module) executeRefresh(ctx context.Context, _ json.RawMessage, out io.Writer) error {
	if m.Scanner == nil {
		return errors.New("No vulnerability scanner is configured")
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	m.Scanner.SetRepository(settings.DBRepository)
	source := settings.DBRepository
	if source == "" {
		source = vulnscan.DefaultTrivyRepository
	}
	fmt.Fprintf(out, "Downloading the advisory database from %s.\n", source)
	_, _ = m.DB.Exec(ctx, `UPDATE vuln_settings SET refresh_attempt=now()`)
	if err = m.Scanner.Refresh(ctx); err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_settings SET refresh_error=$1`, err.Error())
		return err
	}
	_, db, err := m.Scanner.Version(ctx)
	if err != nil {
		return err
	}
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_settings SET refreshed_at=now(),refresh_error='',origin=$1`, "Downloaded from "+source); err != nil {
		return err
	}
	fmt.Fprintf(out, "Database updated %s.\n", describeDB(db))
	// What could not be downloaded is said with the computers' results.
	if err = m.refreshWindows(ctx, "", out); ctx.Err() != nil {
		return err
	}
	return m.rescan(ctx, nil, out)
}

// contentID identifies an imported SBOM by its content.
func contentID(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Reprioritize recomputes every unresolved finding's priority, as when
// ingress evidence changes.
func (m *Module) Reprioritize(ctx context.Context) error {
	return m.reprioritize(ctx, nil)
}

// prioritizeAll updates priorities after scans, which change exposure, and
// re-evaluates exceptions against the findings as they are now.
func (m *Module) prioritizeAll(ctx context.Context, out io.Writer) error {
	if err := m.reprioritize(ctx, nil); err != nil {
		return err
	}
	return m.applyExceptions(ctx, out)
}
