package vulnscan

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// TrivyAdapter versions how WeManageIt calls Trivy and reads its reports.
const TrivyAdapter = "trivy/1"

// DefaultTrivyRepository describes where Trivy downloads its database from
// when no repository is configured.
const DefaultTrivyRepository = "Trivy's default (mirror.gcr.io/aquasec/trivy-db, then ghcr.io/aquasecurity/trivy-db)"

// ErrNoDB means the scanner has no advisory database yet.
var ErrNoDB = errors.New("The advisory database has not been downloaded yet. Refresh it, or upload an offline copy")

// Trivy runs the trivy executable with its cache in CacheDir. SBOMs are
// generated without network access; only Refresh downloads.
type Trivy struct {
	Binary, CacheDir string
	mu               sync.Mutex
	dbRepository     string
}

// SetRepository sets the registry repository Refresh downloads the
// database from; empty uses Trivy's defaults.
func (t *Trivy) SetRepository(repository string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dbRepository = repository
}

func (t *Trivy) repository() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dbRepository
}

func (t *Trivy) binary() string {
	if t.Binary == "" {
		return "trivy"
	}
	return t.Binary
}

func (t *Trivy) run(ctx context.Context, stdout io.Writer, args ...string) error {
	path, err := exec.LookPath(t.binary())
	if err != nil {
		return errors.New("Trivy is not installed on Core. The server image includes it; for other installs, put trivy on PATH or set TRIVY_BINARY")
	}
	cmd := exec.CommandContext(ctx, path, append(args, "--cache-dir", t.CacheDir, "--quiet")...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(os.Environ(), "TRIVY_NO_PROGRESS=true", "TRIVY_DISABLE_VEX_NOTICE=true")
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	if err = cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case strings.Contains(message, "cannot be specified on the first run"):
			return ErrNoDB
		}
		message = trivyError(message)
		if message == "" {
			message = err.Error()
		}
		return errors.New("Trivy: " + message)
	}
	return nil
}

var trivyLog = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\S+\s+(FATAL|ERROR|WARN|INFO|DEBUG)\s+`)

// trivyError is Trivy's error on one line: from its FATAL line on, which
// with several sources tried lists each one's error ("* ..."), without the
// log prefixes.
func trivyError(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i, l := range lines {
		if strings.Contains(l, "FATAL") {
			lines = lines[i:]
			break
		}
	}
	parts := []string{}
	for _, l := range lines {
		l = strings.TrimSpace(trivyLog.ReplaceAllString(strings.TrimSpace(l), ""))
		l = strings.TrimSpace(strings.TrimPrefix(l, "Fatal error"))
		if l != "" {
			parts = append(parts, l)
		}
	}
	message := strings.Join(parts, " ")
	if len(message) > 4000 {
		message = message[:4000] + "…"
	}
	return message
}

// Version reports Trivy's version and its database, if any.
func (t *Trivy) Version(ctx context.Context) (string, *DB, error) {
	var out bytes.Buffer
	if err := t.run(ctx, &out, "version", "--format", "json"); err != nil {
		return "", nil, err
	}
	var v struct {
		Version         string
		VulnerabilityDB *struct {
			Version                             int
			UpdatedAt, NextUpdate, DownloadedAt *time.Time
		}
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return "", nil, errors.New("Trivy reported an unreadable version")
	}
	if v.VulnerabilityDB == nil {
		return v.Version, nil, nil
	}
	db := &DB{Version: fmt.Sprint(v.VulnerabilityDB.Version), UpdatedAt: v.VulnerabilityDB.UpdatedAt, NextUpdate: v.VulnerabilityDB.NextUpdate, DownloadedAt: v.VulnerabilityDB.DownloadedAt, Source: t.repository()}
	if db.Source == "" {
		db.Source = DefaultTrivyRepository
	}
	return v.Version, db, nil
}

// Refresh downloads the latest advisory database.
func (t *Trivy) Refresh(ctx context.Context) error {
	args := []string{"image", "--download-db-only"}
	if repository := t.repository(); repository != "" {
		args = append(args, "--db-repository", repository)
	}
	return t.run(ctx, io.Discard, args...)
}

// ImportDB installs an offline copy of the database: the db.tar.gz archive
// of the trivy-db OCI artifact, with trivy.db and metadata.json.
func (t *Trivy) ImportDB(archive io.Reader) error {
	dir := filepath.Join(t.CacheDir, "db")
	if err := os.MkdirAll(t.CacheDir, 0700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(t.CacheDir, "db-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	buffered := bufioReader(archive)
	var reader io.Reader = buffered
	if head, _ := buffered.Peek(2); len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return errors.New("The upload is not a gzip-compressed tar archive")
		}
		defer gz.Close()
		reader = gz
	}
	tr := tar.NewReader(reader)
	found := map[string]bool{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errors.New("The upload is not a Trivy database archive")
		}
		name := filepath.Base(h.Name)
		if h.Typeflag != tar.TypeReg || (name != "trivy.db" && name != "metadata.json") {
			continue
		}
		f, err := os.OpenFile(filepath.Join(staging, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(tr, 8<<30))
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		found[name] = true
	}
	if !found["trivy.db"] || !found["metadata.json"] {
		return errors.New("The archive needs trivy.db and metadata.json, as in the db.tar.gz of ghcr.io/aquasecurity/trivy-db:2")
	}
	raw, err := os.ReadFile(filepath.Join(staging, "metadata.json"))
	var meta struct {
		Version   int
		UpdatedAt time.Time
	}
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Version == 0 {
		return errors.New("The archive's metadata.json is not Trivy database metadata")
	}
	// Record when this copy arrived, as a download would.
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	fields["DownloadedAt"] = time.Now().UTC()
	raw, _ = json.Marshal(fields)
	if err = os.WriteFile(filepath.Join(staging, "metadata.json"), raw, 0600); err != nil {
		return err
	}
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if err = os.Rename(dir, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.Rename(staging, dir); err != nil {
		_ = os.Rename(old, dir)
		return err
	}
	return os.RemoveAll(old)
}

// ImageSBOM writes a CycloneDX SBOM of a docker save archive to out.
func (t *Trivy) ImageSBOM(ctx context.Context, archive, out string) error {
	return t.run(ctx, io.Discard, "image", "--input", archive, "--format", "cyclonedx", "--output", out, "--skip-java-db-update", "--offline-scan")
}

// RootfsSBOM writes a CycloneDX SBOM of a directory, such as a server's
// package databases, to out.
func (t *Trivy) RootfsSBOM(ctx context.Context, dir, out string) error {
	return t.run(ctx, io.Discard, "rootfs", dir, "--format", "cyclonedx", "--output", out, "--skip-java-db-update", "--offline-scan")
}

// SPDX converts an SBOM to SPDX JSON.
func (t *Trivy) SPDX(ctx context.Context, sbom string) ([]byte, error) {
	var out bytes.Buffer
	err := t.run(ctx, &out, "sbom", sbom, "--format", "spdx-json", "--scanners", "license", "--skip-db-update", "--offline-scan")
	return out.Bytes(), err
}

// Scan matches an SBOM (CycloneDX or SPDX JSON) against the database as it
// is; databases change only through Refresh and ImportDB.
func (t *Trivy) Scan(ctx context.Context, sbom string) (Report, error) {
	version, db, err := t.Version(ctx)
	if err != nil {
		return Report{}, err
	}
	if db == nil {
		return Report{}, ErrNoDB
	}
	var out bytes.Buffer
	if err = t.run(ctx, &out, "sbom", sbom, "--format", "json", "--scanners", "vuln", "--skip-db-update", "--offline-scan"); err != nil {
		return Report{}, err
	}
	r, err := ParseTrivy(out.Bytes())
	if err != nil {
		return r, err
	}
	r.Version, r.DB = version, *db
	return r, nil
}

// trivyOS lists the operating systems Trivy has advisories for.
var trivyOS = []string{"alpine", "wolfi", "chainguard", "redhat", "centos", "rocky", "alma", "amazon", "oracle", "cbl-mariner", "azurelinux", "debian", "ubuntu", "opensuse", "opensuse-leap", "opensuse-tumbleweed", "opensuse.leap", "opensuse.tumbleweed", "sles", "slem", "suse linux enterprise server", "suse linux enterprise micro", "photon", "echo", "minimos", "bottlerocket", "coreos", "fedora"}

// ParseTrivy reads a Trivy JSON report.
func ParseTrivy(b []byte) (Report, error) {
	var raw struct {
		Trivy    struct{ Version string }
		Metadata struct {
			OS *struct {
				Family, Name string
				EOSL         bool
			}
		}
		Results []struct {
			Target, Class, Type string
			Packages            []json.RawMessage
			Vulnerabilities     []struct {
				VulnerabilityID, PkgID, PkgName, InstalledVersion, FixedVersion, Status, Severity, PrimaryURL, Title string
				VendorIDs                                                                                            []string
				PkgIdentifier                                                                                        struct{ PURL, UID string }
				DataSource                                                                                           *struct{ ID, Name, URL string }
				CVSS                                                                                                 map[string]struct{ V3Score, V2Score float64 }
				PublishedDate                                                                                        *time.Time
			}
		}
	}
	r := Report{Scanner: "trivy", Adapter: TrivyAdapter, Notes: []string{}, Ecosystems: []string{}, Findings: []Finding{}}
	if err := json.Unmarshal(b, &raw); err != nil {
		return r, errors.New("Trivy wrote an unreadable report")
	}
	r.Version = raw.Trivy.Version
	osPackages, langPackages := false, false
	for _, result := range raw.Results {
		r.Packages += len(result.Packages)
		if result.Type != "" && !slices.Contains(r.Ecosystems, result.Type) {
			r.Ecosystems = append(r.Ecosystems, result.Type)
		}
		switch result.Class {
		case "os-pkgs":
			osPackages = true
		case "lang-pkgs":
			langPackages = true
		}
		// Source packages, by the package's UID or ID.
		sources := map[string]string{}
		for _, raw := range result.Packages {
			var p struct {
				ID, SrcName string
				Identifier  struct{ UID string }
			}
			if json.Unmarshal(raw, &p) == nil && p.SrcName != "" {
				sources[p.ID] = p.SrcName
				if p.Identifier.UID != "" {
					sources["uid:"+p.Identifier.UID] = p.SrcName
				}
			}
		}
		for _, v := range result.Vulnerabilities {
			source := sources[v.PkgID]
			if v.PkgIdentifier.UID != "" && sources["uid:"+v.PkgIdentifier.UID] != "" {
				source = sources["uid:"+v.PkgIdentifier.UID]
			}
			f := Finding{SourcePackage: source, Advisory: v.VulnerabilityID, Aliases: v.VendorIDs, Package: v.PkgName, Ecosystem: result.Type, PURL: v.PkgIdentifier.PURL,
				Installed: v.InstalledVersion, Fixed: v.FixedVersion, Status: v.Status, Severity: strings.ToUpper(v.Severity), Title: v.Title, URL: v.PrimaryURL, Published: v.PublishedDate}
			if f.Status == "" {
				f.Status = "unknown"
			}
			if !slices.Contains(Severities, f.Severity) {
				f.Severity = "UNKNOWN"
			}
			if v.DataSource != nil {
				f.Source, f.SourceURL = v.DataSource.Name, v.DataSource.URL
			}
			for _, c := range v.CVSS {
				f.Score = max(f.Score, c.V3Score, c.V2Score)
			}
			r.Findings = append(r.Findings, f)
		}
	}
	r.Findings = Normalize(r.Findings)
	r.Coverage = "supported"
	switch {
	case raw.Metadata.OS != nil && raw.Metadata.OS.Family != "":
		r.OS = strings.TrimSpace(raw.Metadata.OS.Family + " " + raw.Metadata.OS.Name)
		family := strings.ToLower(raw.Metadata.OS.Family)
		if !osPackages && !slices.Contains(trivyOS, family) {
			r.Coverage = "unsupported"
			r.Notes = append(r.Notes, "Trivy has no advisories for "+r.OS+"; its packages were not checked")
		} else if raw.Metadata.OS.EOSL {
			r.Coverage = "eosl"
			r.Notes = append(r.Notes, r.OS+" is past its end of support; its distribution may no longer publish advisories, so findings can be missing")
		}
	case langPackages:
		r.Notes = append(r.Notes, "No operating system was detected; only language packages were checked")
	default:
		r.Coverage = "unsupported"
		r.Notes = append(r.Notes, "No operating system or language packages Trivy understands were found")
	}
	return r, nil
}

func bufioReader(r io.Reader) *bufio.Reader { return bufio.NewReaderSize(r, 64<<10) }
