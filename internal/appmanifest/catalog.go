package appmanifest

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/pluginkit"
)

// A catalog is a directory with an index, IndexFile, that names every
// app's manifest and its SHA-256. The index's signature, SignatureFile,
// covers the exact bytes of the index and so every manifest.
const (
	IndexFile     = "catalog.yaml"
	SignatureFile = "catalog.yaml.sig"
	// MaxIndex and MaxApps bound a catalog.
	MaxIndex = 1 << 20
	MaxApps  = 500
)

// Index lists a catalog's apps.
type Index struct {
	SchemaVersion int    `yaml:"schemaVersion" json:"schemaVersion"`
	Name          string `yaml:"name" json:"name"`
	// Serial grows with every change and Date says when it was made. The
	// signature covers both, so an old index cannot be passed off as the
	// current one.
	Serial int64   `yaml:"serial,omitempty" json:"serial"`
	Date   string  `yaml:"date,omitempty" json:"date"`
	Apps   []Entry `yaml:"apps" json:"apps"`
}

// Entry is one app of a catalog. Path is relative to the index.
type Entry struct {
	ID     string `yaml:"id" json:"id"`
	Path   string `yaml:"path" json:"path"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// ParseIndex reads an index and checks its paths stay inside the catalog.
func ParseIndex(raw []byte) (*Index, error) {
	if len(raw) > MaxIndex {
		return nil, errors.New("The catalog index is larger than 1 MiB")
	}
	if err := plainYAML(raw); err != nil {
		return nil, fmt.Errorf("The catalog index: %w", err)
	}
	var x Index
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&x); err != nil {
		return nil, fmt.Errorf("The catalog index is not valid: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if x.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("This WeManageIt reads catalog version %d", SchemaVersion)
	}
	if !text(x.Name, 80, false) {
		return nil, errors.New("The catalog's name is too long")
	}
	if x.Serial < 0 {
		return nil, errors.New("The catalog's serial is a number from 1")
	}
	if x.Serial > 0 || x.Date != "" {
		if at, err := time.Parse(time.RFC3339, x.Date); err != nil || x.Serial == 0 {
			return nil, errors.New("The catalog's serial comes with a date such as 2026-01-31T12:00:00Z")
		} else if at.After(time.Now().Add(24 * time.Hour)) {
			return nil, errors.New("The catalog's date is in the future")
		}
	}
	if len(x.Apps) == 0 || len(x.Apps) > MaxApps {
		return nil, fmt.Errorf("A catalog lists 1 to %d apps", MaxApps)
	}
	seen := map[string]bool{}
	for _, a := range x.Apps {
		if !idPattern.MatchString(a.ID) || seen[a.ID] {
			return nil, fmt.Errorf("The catalog lists %q twice or with an id that is not valid", clip(a.ID))
		}
		seen[a.ID] = true
		if !SafePath(a.Path) {
			return nil, fmt.Errorf("%s: %q is not a path inside the catalog", a.ID, clip(a.Path))
		}
		if len(a.SHA256) != 64 || strings.Trim(a.SHA256, "0123456789abcdef") != "" {
			return nil, fmt.Errorf("%s: its sha256 is 64 hexadecimal digits", a.ID)
		}
	}
	return &x, nil
}

// SafePath accepts a plain relative path that stays below its start.
func SafePath(p string) bool {
	if p == "" || len(p) > 200 || path.IsAbs(p) || path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
		return false
	}
	return strings.Trim(p, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-/") == ""
}

// Verify checks an index's signature with any of the public keys
// (ed25519: followed by base64, several separated by spaces).
func Verify(index []byte, signature, public string) error {
	keys, err := pluginkit.ParsePublicKeys(public)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(signature, "\n") {
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
		if err != nil || len(sig) != ed25519.SignatureSize {
			continue
		}
		for _, k := range keys {
			if ed25519.Verify(k, index, sig) {
				return nil
			}
		}
	}
	return errors.New("The catalog's signature does not match its public key")
}

// Skipped is an app a catalog lists and this Core cannot offer.
type Skipped struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Loaded is a manifest with the exact text it was read from.
type Loaded struct {
	Manifest *Manifest
	Raw      []byte
}

// Load reads a catalog through get, which returns the file at a path
// relative to the index. public, when set, requires a matching signature.
// An app that is not valid, or whose file is not the one the index names,
// is left out and reported; the others still load.
func Load(get func(name string, limit int64) ([]byte, error), public string) (*Index, []Loaded, []Skipped, error) {
	raw, err := get(IndexFile, MaxIndex)
	if err != nil {
		return nil, nil, nil, err
	}
	if public != "" {
		sig, err := get(SignatureFile, 8<<10)
		if err != nil {
			return nil, nil, nil, errors.New("The catalog has a public key here but no readable signature (" + SignatureFile + ")")
		}
		if err := Verify(raw, string(sig), public); err != nil {
			return nil, nil, nil, err
		}
	}
	x, err := ParseIndex(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	if public != "" && x.Serial == 0 {
		return nil, nil, nil, errors.New("The signed catalog has no serial, so an old copy could not be told from a new one. Write its index again with wmi catalog index, then sign it")
	}
	out, skipped := []Loaded{}, []Skipped{}
	for _, a := range x.Apps {
		b, err := get(a.Path, MaxManifest)
		if err == nil && Digest(b) != a.SHA256 {
			err = errors.New("the file is not the one the catalog index names")
		}
		var m *Manifest
		if err == nil {
			m, err = Parse(b)
		}
		if err == nil && m.ID != a.ID {
			err = fmt.Errorf("the manifest is for %s", m.ID)
		}
		if err != nil {
			skipped = append(skipped, Skipped{a.ID, err.Error()})
			continue
		}
		out = append(out, Loaded{m, b})
	}
	return x, out, skipped, nil
}

// Finding is one result of linting a catalog.
type Finding struct {
	Path string `json:"path"`
	// Level is error or warning.
	Level   string `json:"level"`
	Message string `json:"message"`
}

// Lint checks every apps/<id>/app.yaml of a catalog directory: each
// manifest, that its directory carries its id, that required apps exist,
// and what a reviewer should look at.
func Lint(dir fs.FS) ([]Entry, []Finding, error) {
	files, err := fs.Glob(dir, "apps/*/app.yaml")
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		return nil, nil, errors.New("No apps found: put each manifest at apps/<id>/app.yaml")
	}
	slices.Sort(files)
	entries, found := []Entry{}, []Finding{}
	manifests := []*Manifest{}
	for _, f := range files {
		add := func(level, format string, args ...any) {
			found = append(found, Finding{f, level, fmt.Sprintf(format, args...)})
		}
		raw, err := fs.ReadFile(dir, f)
		if err != nil {
			return nil, nil, err
		}
		m, err := Parse(raw)
		if err != nil {
			var p Problems
			if errors.As(err, &p) {
				for _, x := range p {
					add("error", "%s: %s", x.Field, x.Message)
				}
			} else {
				add("error", "%s", err)
			}
			continue
		}
		if path.Base(path.Dir(f)) != m.ID {
			add("error", "the directory is named %s but the app's id is %s", path.Base(path.Dir(f)), m.ID)
		}
		if in, err := m.Preview(); err == nil {
			for _, r := range in.Risks {
				add("warning", "%s: %s", r.Service, r.Detail)
			}
			if len(in.Volumes) > 0 && len(m.Backup.Volumes) == 0 && len(m.Backup.Dumps) == 0 {
				add("warning", "keeps data in volumes but names nothing to back up")
			}
		}
		if m.Links.Source == "" {
			add("warning", "links.source: say where the app's source code is")
		}
		manifests = append(manifests, m)
		entries = append(entries, Entry{ID: m.ID, Path: f, SHA256: Digest(raw)})
	}
	for _, m := range manifests {
		for _, r := range m.Requires {
			if !slices.ContainsFunc(manifests, func(o *Manifest) bool { return o.ID == r }) {
				found = append(found, Finding{"apps/" + m.ID + "/app.yaml", "error", "requires " + r + ", which this catalog does not have"})
			}
		}
	}
	return entries, found, nil
}

// BuildIndex writes the index of a catalog directory's apps. serial is
// higher than the last one's.
func BuildIndex(name string, serial int64, at time.Time, entries []Entry) ([]byte, error) {
	raw, err := yaml.Marshal(Index{SchemaVersion: SchemaVersion, Name: name, Serial: serial, Date: at.UTC().Format(time.RFC3339), Apps: entries})
	if err != nil {
		return nil, err
	}
	_, err = ParseIndex(raw)
	return raw, err
}
