package pluginkit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// Limits on a bundle: its packed size, file count and each file's size.
const (
	MaxBundle = 5 << 20
	MaxFiles  = 200
	MaxFile   = 1 << 20
)

// Bundle is a plugin's files, with its parsed manifest.
type Bundle struct {
	Manifest *Manifest
	Files    map[string][]byte
}

// Load reads a plugin from a directory tree: plugin.json and the files
// handlers use. Hidden files and directories are skipped.
func Load(fsys fs.FS) (*Bundle, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: only regular files can be packed", p)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		files[p] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return fromFiles(files)
}

func fromFiles(files map[string][]byte) (*Bundle, error) {
	raw, ok := files[ManifestFile]
	if !ok {
		return nil, errors.New("plugin.json is missing")
	}
	if len(files) > MaxFiles {
		return nil, fmt.Errorf("a plugin has up to %d files", MaxFiles)
	}
	names := map[string]bool{}
	for name, b := range files {
		if len(b) > MaxFile {
			return nil, fmt.Errorf("%s is larger than 1 MiB", name)
		}
		names[name] = true
	}
	m, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	if err = m.Validate(names); err != nil {
		return nil, err
	}
	for _, icon := range m.Icons() {
		if err := CheckIcon(files[icon]); err != nil {
			return nil, fmt.Errorf("%s: %w", icon, err)
		}
	}
	return &Bundle{Manifest: m, Files: files}, nil
}

// Pack writes the bundle as a gzipped tar with files in name order and no
// timestamps, so the same files always pack to the same bytes.
func (b *Bundle) Pack() ([]byte, error) {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(b.Files))
	for name := range b.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		body := b.Files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(body); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > MaxBundle {
		return nil, errors.New("the packed plugin is larger than 5 MiB")
	}
	return buf.Bytes(), nil
}

// Read unpacks and checks a bundle. Only regular files with clean relative
// names are accepted.
func Read(packed []byte) (*Bundle, error) {
	if len(packed) > MaxBundle {
		return nil, errors.New("the plugin is larger than 5 MiB")
	}
	gz, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, errors.New("this is not a plugin bundle (.wmip)")
	}
	tr := tar.NewReader(io.LimitReader(gz, 4*MaxBundle))
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("the plugin bundle is damaged")
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || name == "" || path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "..") || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("%s: bundles hold only regular files inside the plugin", h.Name)
		}
		if _, dup := files[name]; dup {
			return nil, fmt.Errorf("%s appears twice", name)
		}
		if h.Size > MaxFile || len(files) >= MaxFiles {
			return nil, errors.New("the plugin has too many or too large files")
		}
		body, err := io.ReadAll(io.LimitReader(tr, MaxFile+1))
		if err != nil {
			return nil, errors.New("the plugin bundle is damaged")
		}
		files[name] = body
	}
	b, err := fromFiles(files)
	if err == nil {
		b.Manifest.From(SHA256(packed))
	}
	return b, err
}

// SHA256 is the hex digest catalogs list for a bundle.
func SHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// URLHost is the host (with a non-default port) of an http or https URL.
func URLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return ""
	}
	return u.Host
}

// Loopback reports whether a URL's host is this machine, where plain http
// is allowed for testing catalogs.
func Loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Index is a catalog: plugins a publisher offers, each with its manifest,
// so they can be reviewed before anything is downloaded.
type Index struct {
	Name string `json:"name"`
	// Channel names the channel the index was published for, Serial grows
	// with every publication and Expires is when the index stops being
	// trusted, so a catalog cannot be rolled back, frozen or swapped for
	// another channel's. Indexes from before they existed have none of
	// them (Legacy).
	Channel string    `json:"channel,omitempty"`
	Serial  int64     `json:"serial,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	Plugins []Entry   `json:"plugins"`
	// Skipped names the entries Verify left out, and why: they need a newer
	// plugin API (id version needs plugin API N), or this Core finds them
	// invalid or without a bundle.
	Skipped []string `json:"skipped,omitempty"`
}

// Entry is one plugin version in a catalog. Bundle is resolved against the
// index's address; SHA256 must match the bundle's bytes.
type Entry struct {
	Manifest Manifest `json:"manifest"`
	Bundle   string   `json:"bundle"`
	SHA256   string   `json:"sha256"`
	Size     int      `json:"size"`
	// Retired, when set, says why the publisher no longer offers the
	// plugin for new installs, such as "Built into Core", and RetiredNote
	// what to do instead. Its versions stay listed so installations that
	// have it can keep updating and uninstalling it. Cores that predate
	// these fields ignore them.
	Retired     string `json:"retired,omitempty"`
	RetiredNote string `json:"retiredNote,omitempty"`
}

// KeyPrefix marks a catalog public key.
const KeyPrefix = "ed25519:"

// GenerateKey makes a catalog signing key pair, as text.
func GenerateKey(rand io.Reader) (public, private string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand)
	if err != nil {
		return "", "", err
	}
	return KeyPrefix + base64.StdEncoding.EncodeToString(pub), KeyPrefix + base64.StdEncoding.EncodeToString(priv.Seed()), nil
}

func decodeKey(s string, size int) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(s), KeyPrefix))
	if !strings.HasPrefix(strings.TrimSpace(s), KeyPrefix) || err != nil || len(b) != size {
		return nil, errors.New("keys look like ed25519: followed by base64")
	}
	return b, nil
}

// ParsePublicKey checks a catalog's public key.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	b, err := decodeKey(s, ed25519.PublicKeySize)
	return ed25519.PublicKey(b), err
}

// SplitKeys splits a list of public keys separated by commas or white
// space. A catalog trusts several keys while its publisher rotates from one
// to the next.
func SplitKeys(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
}

// ParsePublicKeys checks a list of public keys (SplitKeys); it needs at
// least one.
func ParsePublicKeys(s string) ([]ed25519.PublicKey, error) {
	out := []ed25519.PublicKey{}
	for _, k := range SplitKeys(s) {
		key, err := ParsePublicKey(k)
		if err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	if len(out) == 0 {
		return nil, errors.New("keys look like ed25519: followed by base64")
	}
	return out, nil
}

// Sign signs an index's exact bytes with a private key from GenerateKey.
// The signature is base64, saved next to the index as index.json.sig.
func Sign(index []byte, private string) (string, error) {
	seed, err := decodeKey(private, ed25519.SeedSize)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), index)), nil
}

// Verify checks an index's signature and parses it. public may list
// several keys (SplitKeys) and signature may hold several signatures, one
// per line, so a publisher can sign with an old and a new key while it
// rotates; one signature from one of the keys is enough. Entries this Core
// cannot use are left out and named in Skipped.
func Verify(index []byte, signature, public string) (*Index, error) {
	keys, err := ParsePublicKeys(public)
	if err != nil {
		return nil, err
	}
	if !verifyAny(index, signature, keys) {
		return nil, errors.New("the catalog's signature does not match its public key")
	}
	var x Index
	if err = json.Unmarshal(index, &x); err != nil {
		return nil, errors.New("the catalog index is not valid JSON")
	}
	if !x.Legacy() && (x.Channel == "" || x.Serial <= 0 || x.Expires.IsZero()) {
		return nil, errors.New("the catalog index must name its channel, serial and expiry together")
	}
	seen := map[string]bool{}
	// Entries written for a newer plugin API, and entries this Core finds
	// invalid (written for a newer Core) or without a bundle, are left out
	// and named in Skipped rather than failing the catalog, so a publisher
	// can offer them to newer Cores and one bad entry does not hide the
	// others. A catalog listing a version twice is refused: it is not one
	// list.
	all := x.Plugins
	x.Plugins, x.Skipped = []Entry{}, nil
	for i := range all {
		e := &all[i]
		key := e.Manifest.ID + "@" + e.Manifest.Version
		if seen[key] {
			return nil, fmt.Errorf("catalog lists %s twice", key)
		}
		seen[key] = true
		if e.Manifest.API > API {
			x.Skipped = append(x.Skipped, fmt.Sprintf("%s %s needs plugin API %d", e.Manifest.ID, e.Manifest.Version, e.Manifest.API))
			continue
		}
		if err := e.Manifest.Validate(nil); err != nil {
			x.Skipped = append(x.Skipped, fmt.Sprintf("%s %s, which this WeManageIt cannot read (%v)", e.Manifest.ID, e.Manifest.Version, err))
			continue
		}
		if e.Bundle == "" || len(e.SHA256) != 64 {
			x.Skipped = append(x.Skipped, fmt.Sprintf("%s %s, whose entry names no bundle or digest", e.Manifest.ID, e.Manifest.Version))
			continue
		}
		x.Plugins = append(x.Plugins, *e)
	}
	return &x, nil
}

func verifyAny(index []byte, signature string, keys []ed25519.PublicKey) bool {
	for _, line := range strings.Split(signature, "\n") {
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
		if err != nil || len(sig) != ed25519.SignatureSize {
			continue
		}
		for _, key := range keys {
			if ed25519.Verify(key, index, sig) {
				return true
			}
		}
	}
	return false
}

// Legacy reports an index from before channels, serials and expiry, which
// Core accepts with a warning for a transition period.
func (x *Index) Legacy() bool {
	return x.Channel == "" && x.Serial == 0 && x.Expires.IsZero()
}
