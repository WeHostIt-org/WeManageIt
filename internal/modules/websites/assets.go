package websites

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// Asset is an image in one of the site's asset directories.
type Asset struct {
	// Path is repository-relative; URL is where the site serves it.
	Path string `json:"path"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
	// Draft is true when the draft replaces or adds this image.
	Draft      bool        `json:"draft"`
	References []Reference `json:"references"`
}

// Reference is a content value naming an asset.
type Reference struct {
	File    string `json:"file"`
	Pointer string `json:"pointer"`
}

// DraftAsset is an image the draft adds or replaces.
type DraftAsset struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	// New is true when the base commit has no file at Path.
	New bool `json:"new"`
}

// Assets lists a site's images at the head of its branch.
type Assets struct {
	Commit string  `json:"commit"`
	Assets []Asset `json:"assets"`
}

const assetSchema = `CREATE TABLE website_draft_assets(site_id uuid NOT NULL REFERENCES website_drafts(site_id) ON DELETE CASCADE,path text NOT NULL,
 data bytea NOT NULL,sha256 text NOT NULL,base_sha256 text NOT NULL DEFAULT '',size integer NOT NULL,PRIMARY KEY(site_id,path));`

const (
	maxAsset       = 8 << 20
	maxDraftAssets = 50
)

// imageTypes maps image extensions to their media type.
var imageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".svg": "image/svg+xml"}

// sniff reports whether data looks like the image type its extension
// names, so a file cannot pretend to be an image.
func sniff(ext string, data []byte) bool {
	switch ext {
	case ".png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	case ".jpg", ".jpeg":
		return bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF})
	case ".gif":
		return bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))
	case ".webp":
		return len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	case ".avif":
		return len(data) > 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis")
	case ".ico":
		return bytes.HasPrefix(data, []byte{0, 0, 1, 0})
	case ".svg":
		head := strings.ToLower(string(data[:min(len(data), 1024)]))
		return strings.Contains(head, "<svg")
	}
	return false
}

// treeCache keeps a few fetched commits open for reading images. A tree
// evicted while someone reads it closes when they are done.
type treeCache struct {
	mu      sync.Mutex
	entries map[string]*cachedTree
	order   []string
}

type cachedTree struct {
	tree    *git.Tree
	refs    int
	evicted bool
}

func (c *treeCache) open(key string, fetch func() (*git.Tree, error)) (*git.Tree, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		t, err := fetch()
		if err != nil {
			return nil, nil, err
		}
		if c.entries == nil {
			c.entries = map[string]*cachedTree{}
		}
		e = &cachedTree{tree: t}
		c.entries[key] = e
		c.order = append(c.order, key)
		for len(c.order) > 4 {
			old := c.entries[c.order[0]]
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
			old.evicted = true
			if old.refs == 0 {
				old.tree.Close()
			}
		}
	}
	e.refs++
	release := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		e.refs--
		if e.evicted && e.refs == 0 {
			e.tree.Close()
		}
	}
	return e.tree, release, nil
}

// tree opens the site's repository at a commit (the head when empty) for
// reading images; call release when done.
func (m *Module) tree(ctx context.Context, s Site, commit string) (*git.Tree, func(), error) {
	r, c, err := m.source(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	if commit == "" {
		if commit, err = remoteHead(ctx, r, c); err != nil {
			return nil, nil, err
		}
	}
	return m.trees.open(s.RepositoryID+"@"+commit, func() (*git.Tree, error) {
		// Cached trees outlive the request that opened them, so their
		// commands run without its context; the fetch is still bounded.
		bg, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(2*time.Minute, cancel)
		t, err := git.OpenTree(bg, r, c, commit)
		if !timer.Stop() || err != nil {
			cancel()
			if err == nil {
				t.Close()
				err = errors.New("Reading the repository took too long")
			}
			return nil, err
		}
		return t, nil
	})
}

// assetURL is where the site serves a file of an asset directory: the
// directory's own path is not part of the URL (public/x.png is /x.png).
func assetURL(s Site, p string) string {
	for _, d := range s.AssetDirs {
		if strings.HasPrefix(p, d+"/") {
			return "/" + strings.TrimPrefix(p, d+"/")
		}
	}
	return "/" + p
}

// inAssets reports whether a repository path is an image in an asset
// directory.
func inAssets(s Site, p string) bool {
	if !git.ValidPath(p) || strings.Contains(p, "..") {
		return false
	}
	if _, ok := imageTypes[strings.ToLower(path.Ext(p))]; !ok {
		return false
	}
	for _, d := range s.AssetDirs {
		if strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

// references finds content string values naming each URL.
func references(files map[string][]byte, urls map[string]string) map[string][]Reference {
	out := map[string][]Reference{}
	for name, body := range files {
		if !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		var v any
		if json.Unmarshal(body, &v) != nil {
			continue
		}
		var walk func(any, string)
		walk = func(v any, pointer string) {
			switch x := v.(type) {
			case string:
				if p, ok := urls[x]; ok {
					out[p] = append(out[p], Reference{File: name, Pointer: pointer})
				}
			case map[string]any:
				for k, child := range x {
					walk(child, pointer+"/"+escapeToken(k))
				}
			case []any:
				for i, child := range x {
					walk(child, pointer+"/"+itoa(i))
				}
			}
		}
		walk(v, "")
	}
	for p := range out {
		sort.Slice(out[p], func(i, j int) bool {
			a, b := out[p][i], out[p][j]
			return a.File < b.File || (a.File == b.File && a.Pointer < b.Pointer)
		})
	}
	return out
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func (m *Module) draftAssets(ctx context.Context, siteID string) ([]DraftAsset, error) {
	return m.draftFiles(ctx, siteID, "image")
}

// draftFiles lists the draft's files of one kind: image or code.
func (m *Module) draftFiles(ctx context.Context, siteID, kind string) ([]DraftAsset, error) {
	rows, err := m.DB.Query(ctx, `SELECT path,size,sha256,base_sha256='' FROM website_draft_assets WHERE site_id=$1 AND kind=$2 ORDER BY path`, siteID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DraftAsset{}
	for rows.Next() {
		var a DraftAsset
		if err := rows.Scan(&a.Path, &a.Size, &a.SHA256, &a.New); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) assets(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	t, release, err := m.tree(r.Context(), s, "")
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	defer release()
	out := Assets{Commit: t.Commit(), Assets: []Asset{}}
	urls := map[string]string{}
	seen := map[string]int{}
	for _, d := range s.AssetDirs {
		sizes, err := t.Sizes(d)
		if err != nil {
			platform.Error(w, 502, "Could not list "+d+": "+err.Error())
			return
		}
		for p, size := range sizes {
			if !inAssets(s, p) {
				continue
			}
			seen[p] = len(out.Assets)
			out.Assets = append(out.Assets, Asset{Path: p, URL: assetURL(s, p), Size: size, References: []Reference{}})
			urls[assetURL(s, p)] = p
		}
	}
	drafted, err := m.draftAssets(r.Context(), s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the draft's images")
		return
	}
	for _, a := range drafted {
		if i, ok := seen[a.Path]; ok {
			out.Assets[i].Draft, out.Assets[i].Size = true, int64(a.Size)
			continue
		}
		out.Assets = append(out.Assets, Asset{Path: a.Path, URL: assetURL(s, a.Path), Size: int64(a.Size), Draft: true, References: []Reference{}})
		urls[assetURL(s, a.Path)] = a.Path
	}
	// References come from the content as the draft leaves it.
	_, files, err := m.files(r.Context(), s, "")
	if err == nil {
		if d, e := m.loadDraft(r.Context(), s); e == nil && len(d.Operations) > 0 {
			if _, base, e := m.files(r.Context(), s, d.BaseCommit); e == nil {
				if changed, _, e := apply(base, d.Operations); e == nil {
					merged := map[string][]byte{}
					for k, v := range files {
						merged[k] = v
					}
					for k, v := range changed {
						merged[k] = v
					}
					files = merged
				}
			}
		}
		refs := references(files, urls)
		for i := range out.Assets {
			if r := refs[out.Assets[i].Path]; r != nil {
				out.Assets[i].References = r
			}
		}
	}
	sort.Slice(out.Assets, func(i, j int) bool { return out.Assets[i].Path < out.Assets[j].Path })
	platform.JSON(w, 200, out)
}

// assetFile serves an image, from the draft when it replaces it and
// draft=1 is asked for. Images are served inert: no scripts run even
// when an SVG is opened directly.
func (m *Module) assetFile(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !inAssets(s, p) {
		platform.Error(w, 400, "Choose an image in the site's asset directories")
		return
	}
	var data []byte
	if r.URL.Query().Get("draft") == "1" {
		err := m.DB.QueryRow(r.Context(), `SELECT data FROM website_draft_assets WHERE site_id=$1 AND path=$2`, s.ID, p).Scan(&data)
		if err != nil {
			data = nil
		}
	}
	if data == nil {
		t, release, err := m.tree(r.Context(), s, "")
		if err != nil {
			platform.Error(w, 502, "Could not read the site's repository")
			return
		}
		data, err = t.ReadBytes(p, maxAsset)
		release()
		if err != nil {
			platform.Error(w, 404, "Image not found")
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", imageTypes[strings.ToLower(path.Ext(p))])
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=60")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

// ensureDraft starts a draft at the branch head when there is none, and
// returns its version.
func (m *Module) ensureDraft(ctx context.Context, s Site, user string) error {
	head, _, err := m.files(ctx, s, "")
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO website_drafts(site_id,base_commit,operations,updated_by) VALUES($1,$2,'[]',$3) ON CONFLICT(site_id) DO NOTHING`, s.ID, head, user)
	return err
}

// touchDraft records an edit: a new version and no review.
func (m *Module) touchDraft(ctx context.Context, siteID, user string) (bool, error) {
	tag, err := m.DB.Exec(ctx, `UPDATE website_drafts SET version=version+1,updated_by=$2,updated_at=now(),review_state='editing',requested_by=NULL,approved_by=NULL,review_note=''
 WHERE site_id=$1 AND review_state<>'publishing'`, siteID, user)
	return tag.RowsAffected() > 0, err
}

func (m *Module) putAsset(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !inAssets(s, p) {
		platform.Error(w, 400, "Choose a path for a PNG, JPEG, GIF, WebP, AVIF, ICO or SVG image in the site's asset directories")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxAsset+1))
	if err != nil {
		platform.Error(w, 400, "Could not read the image")
		return
	}
	if len(data) > maxAsset {
		platform.Error(w, 413, "Images are limited to 8 MiB")
		return
	}
	ext := strings.ToLower(path.Ext(p))
	if len(data) == 0 || !sniff(ext, data) {
		platform.Error(w, 400, "The file is not a "+strings.TrimPrefix(ext, ".")+" image")
		return
	}
	u := platform.CurrentUser(r)
	if err = m.ensureDraft(r.Context(), s, u.ID); err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	d, err := m.loadDraft(r.Context(), s)
	if err != nil {
		platform.Error(w, 500, "Could not load the draft")
		return
	}
	if d.ReviewState == "publishing" {
		platform.Error(w, 409, "These changes are being published; edit again once publishing finishes")
		return
	}
	var count int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM website_draft_assets WHERE site_id=$1 AND path<>$2 AND kind='image'`, s.ID, p).Scan(&count)
	if count >= maxDraftAssets {
		platform.Error(w, 400, "A draft holds at most 50 images; publish or discard some first")
		return
	}
	// The base is the file the draft replaces, at the draft's base commit.
	base := ""
	if t, release, err := m.tree(r.Context(), s, d.BaseCommit); err == nil {
		if old, err := t.ReadBytes(p, maxAsset); err == nil {
			sum := sha256.Sum256(old)
			base = hex.EncodeToString(sum[:])
		}
		release()
	} else {
		platform.Error(w, 502, "Could not read the site's repository")
		return
	}
	sum := sha256.Sum256(data)
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO website_draft_assets(site_id,path,data,sha256,base_sha256,size) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(site_id,path) DO UPDATE SET data=EXCLUDED.data,sha256=EXCLUDED.sha256,size=EXCLUDED.size,kind='image'`, s.ID, p, data, hex.EncodeToString(sum[:]), base, len(data)); err != nil {
		platform.Error(w, 500, "Could not save the image")
		return
	}
	if _, err = m.touchDraft(r.Context(), s.ID, u.ID); err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return
	}
	platform.Audit(m.DB, r, "website.asset.save", s.Name+":"+p, "ok")
	m.respondDraft(w, r, s)
}

func (m *Module) removeAsset(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM website_draft_assets a USING website_drafts d WHERE a.site_id=$1 AND a.path=$2 AND a.kind='image' AND d.site_id=a.site_id AND d.review_state<>'publishing'`, s.ID, p)
	if err != nil {
		platform.Error(w, 500, "Could not remove the image from the draft")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "The draft does not change this image")
		return
	}
	if _, err = m.touchDraft(r.Context(), s.ID, platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return
	}
	m.respondDraft(w, r, s)
}

// assetWrites returns the draft's images to commit, refusing any whose
// file changed on the branch since the draft replaced it.
func (m *Module) assetWrites(ctx context.Context, s Site, head string) (map[string][]byte, []Change, error) {
	rows, err := m.DB.Query(ctx, `SELECT path,data,sha256,base_sha256,size,kind FROM website_draft_assets WHERE site_id=$1 ORDER BY path`, s.ID)
	if err != nil {
		return nil, nil, err
	}
	type entry struct {
		path, sum, base, kind string
		data                  []byte
		size                  int
	}
	list := []entry{}
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.path, &e.data, &e.sum, &e.base, &e.size, &e.kind); err != nil {
			rows.Close()
			return nil, nil, err
		}
		list = append(list, e)
	}
	rows.Close()
	if len(list) == 0 {
		return map[string][]byte{}, []Change{}, nil
	}
	t, release, err := m.tree(ctx, s, head)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	out := map[string][]byte{}
	changes := []Change{}
	for _, e := range list {
		current := ""
		if old, err := t.ReadBytes(e.path, maxAsset); err == nil {
			sum := sha256.Sum256(old)
			current = hex.EncodeToString(sum[:])
		}
		if current != e.base {
			what := "image"
			if e.kind == "code" {
				what = "file"
			}
			return nil, nil, errors.New(e.path + ": " + ErrConflict.Error() + "; the " + what + " changed on the branch after the draft changed it")
		}
		out[e.path] = e.data
		before, _ := json.Marshal(map[string]any{"sha256": e.base})
		after, _ := json.Marshal(map[string]any{"sha256": e.sum, "size": e.size})
		if e.base == "" {
			before = json.RawMessage("null")
		}
		changes = append(changes, Change{Path: e.path, Op: e.kind, Before: before, After: after, Changed: true})
	}
	return out, changes, nil
}
