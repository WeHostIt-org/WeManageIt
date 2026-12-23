package actions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// A codebase is a gzipped tar of files deployed with an Action: a project
// directory, or a bundle built locally. Runs unpack it into their working
// directory, next to the script, which can import from it. Codebases are
// stored once per content, encrypted, under CodebaseDir.

const (
	maxCodebase         = 50 << 20
	maxCodebaseUnpacked = 200 << 20
	maxCodebaseFiles    = 10000
)

// Codebase describes an uploaded codebase.
type Codebase struct {
	Hash       string    `json:"hash"`
	Size       int64     `json:"size"`
	Unpacked   int64     `json:"unpacked"`
	Files      int       `json:"files"`
	Top        []string  `json:"top"`
	UploadedBy string    `json:"uploadedBy"`
	UploadedAt time.Time `json:"uploadedAt"`
	// List names the first files, for display.
	List []string `json:"list,omitempty"`
}

var codebaseHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// codebaseEntry is one file or directory of a codebase.
type codebaseEntry struct {
	Name string
	Dir  bool
	Mode int64
	Body []byte
}

// readCodebase checks a codebase archive and lists its entries: regular
// files and directories with relative, clean paths, within the limits.
func readCodebase(raw []byte) ([]codebaseEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("Upload a gzipped tar archive (.tar.gz)")
	}
	tr := tar.NewReader(gz)
	var out []codebaseEntry
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("The archive is damaged")
		}
		name := strings.TrimPrefix(path.Clean(strings.ReplaceAll(h.Name, `\`, "/")), "./")
		if name == "." || name == "" {
			continue
		}
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || !utf8.ValidString(name) || len(name) > 512 {
			return nil, fmt.Errorf("The archive has an unsafe path: %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			out = append(out, codebaseEntry{Name: name, Dir: true, Mode: 0o755})
		case tar.TypeReg, tar.TypeRegA:
			total += h.Size
			if total > maxCodebaseUnpacked {
				return nil, errors.New("A codebase can unpack to at most 200 MiB")
			}
			body, err := io.ReadAll(io.LimitReader(tr, h.Size))
			if err != nil {
				return nil, errors.New("The archive is damaged")
			}
			mode := int64(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			out = append(out, codebaseEntry{Name: name, Mode: mode, Body: body})
		case tar.TypeXGlobalHeader, tar.TypeXHeader:
		default:
			return nil, fmt.Errorf("The archive has a link or special file: %q. Include only files and directories", h.Name)
		}
		if len(out) > maxCodebaseFiles {
			return nil, errors.New("A codebase can have at most 10,000 files")
		}
	}
	if len(out) == 0 {
		return nil, errors.New("The archive is empty")
	}
	return out, nil
}

func topLevel(entries []codebaseEntry) []string {
	var top []string
	for _, e := range entries {
		first := strings.Split(e.Name, "/")[0]
		for _, ext := range []string{".py", ".ts", ".js", ".rb", ".php"} {
			first = strings.TrimSuffix(first, ext)
		}
		if !slices.Contains(top, first) {
			top = append(top, first)
		}
	}
	slices.Sort(top)
	return top
}

func (m *Module) codebasePath(hash string) string {
	return filepath.Join(m.CodebaseDir, hash+".bin")
}

// openCodebase reads and checks a stored codebase.
func (m *Module) openCodebase(hash string) ([]codebaseEntry, error) {
	if !codebaseHash.MatchString(hash) {
		return nil, errors.New("Unknown codebase")
	}
	sealed, err := os.ReadFile(m.codebasePath(hash))
	if err != nil {
		return nil, errors.New("The codebase is missing from Core's data directory")
	}
	raw, err := m.Vault.OpenFile(string(sealed))
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256([]byte(raw)); hex.EncodeToString(sum[:]) != hash {
		return nil, errors.New("The stored codebase was changed")
	}
	return readCodebase([]byte(raw))
}

// uploadCodebase stores a codebase archive (the request body) and returns
// its description. Uploading the same archive again returns the same hash.
func (m *Module) uploadCodebase(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCodebase))
	if err != nil {
		platform.Error(w, 413, "A codebase archive can be at most 50 MiB")
		return
	}
	entries, err := readCodebase(raw)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	var unpacked int64
	files := 0
	for _, e := range entries {
		if !e.Dir {
			unpacked += int64(len(e.Body))
			files++
		}
	}
	if err = os.MkdirAll(m.CodebaseDir, 0700); err != nil {
		platform.Error(w, 500, "Could not store the codebase")
		return
	}
	if _, err = os.Stat(m.codebasePath(hash)); err != nil {
		tmp := m.codebasePath(hash) + ".tmp"
		if err = os.WriteFile(tmp, []byte(m.Vault.Seal(string(raw))), 0600); err == nil {
			err = os.Rename(tmp, m.codebasePath(hash))
		}
		if err != nil {
			platform.Error(w, 500, "Could not store the codebase")
			return
		}
	}
	user := platform.CurrentUser(r).Username
	_, err = m.DB.Exec(r.Context(), `INSERT INTO action_codebases(hash,size,unpacked,files,top,uploaded_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
		hash, len(raw), unpacked, files, topLevel(entries), user)
	if err != nil {
		platform.Error(w, 500, "Could not record the codebase")
		return
	}
	platform.Audit(m.DB, r, "action.codebase.upload", hash, "success")
	m.pruneCodebases(r)
	c, err := m.codebaseInfo(r, hash)
	if err != nil {
		platform.Error(w, 500, "Could not load the codebase")
		return
	}
	platform.JSON(w, 200, c)
}

func (m *Module) codebaseInfo(r *http.Request, hash string) (Codebase, error) {
	var c Codebase
	err := m.DB.QueryRow(r.Context(), `SELECT hash,size,unpacked,files,top,uploaded_by,uploaded_at FROM action_codebases WHERE hash=$1`, hash).
		Scan(&c.Hash, &c.Size, &c.Unpacked, &c.Files, &c.Top, &c.UploadedBy, &c.UploadedAt)
	return c, err
}

func (m *Module) getCodebase(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.codebaseInfo(r, r.PathValue("hash"))
	if err != nil {
		platform.Error(w, 404, "Codebase not found")
		return
	}
	entries, err := m.openCodebase(c.Hash)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	c.List = []string{}
	for _, e := range entries {
		if !e.Dir && len(c.List) < 500 {
			c.List = append(c.List, e.Name)
		}
	}
	platform.JSON(w, 200, c)
}

// pruneCodebases removes codebases no Action, draft or version uses, a day
// after their upload.
func (m *Module) pruneCodebases(r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `DELETE FROM action_codebases c WHERE uploaded_at < now() - interval '1 day'
 AND NOT EXISTS (SELECT 1 FROM actions a WHERE a.codebase=c.hash OR a.draft->>'codebase'=c.hash)
 AND NOT EXISTS (SELECT 1 FROM action_versions v WHERE v.codebase=c.hash) RETURNING hash`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if rows.Scan(&hash) == nil {
			_ = os.Remove(m.codebasePath(hash))
		}
	}
}

// validCodebase checks that a referenced codebase exists.
func (m *Module) validCodebase(r *http.Request, hash string, runtime string) error {
	if hash == "" {
		return nil
	}
	if rt, _ := RuntimeByID(runtime); rt.Kind == "sql" {
		return errors.New("SQL Actions have no codebase")
	}
	if _, err := m.codebaseInfo(r, hash); err != nil {
		return errors.New("Upload the codebase before using it")
	}
	return nil
}

// writeCodebase unpacks a codebase into a directory, for Deno runs.
func writeCodebase(dir string, entries []codebaseEntry) error {
	for _, e := range entries {
		target := filepath.Join(dir, filepath.FromSlash(e.Name))
		if e.Dir {
			if err := os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(target, e.Body, 0600); err != nil {
			return err
		}
	}
	return nil
}

// Reseal moves the stored codebases on this Core to another master key
// (internal/keyring).
func (m *Module) Reseal(ctx context.Context, dry bool, reseal func(string) (string, bool)) (int, error) {
	files, err := filepath.Glob(filepath.Join(m.CodebaseDir, "*.bin"))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, path := range files {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		sealed, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return n, errors.New("Could not read a stored codebase")
		}
		next, changed := reseal(string(sealed))
		if !changed {
			continue
		}
		n++
		if dry {
			continue
		}
		if err = os.WriteFile(path+".tmp", []byte(next), 0600); err == nil {
			err = os.Rename(path+".tmp", path)
		}
		if err != nil {
			return n, errors.New("Could not store a codebase")
		}
	}
	return n, nil
}
