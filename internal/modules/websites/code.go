package websites

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// CodeFile is a repository file administrators can open in Code.
type CodeFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Draft is true when the draft changes the file.
	Draft bool `json:"draft"`
}

// CodeTree lists a site's repository files at the head of its branch.
type CodeTree struct {
	Commit string     `json:"commit"`
	Files  []CodeFile `json:"files"`
}

// CodeSource is one file's text live and in the draft.
type CodeSource struct {
	Path string `json:"path"`
	// Live is the text at the head of the branch; empty for a new file.
	Live   string `json:"live"`
	Exists bool   `json:"exists"`
	// Draft is the draft's text when the draft changes the file.
	Draft *string `json:"draft"`
	// Content is true for files in the content directory, which are
	// edited in Content instead while the draft changes them there.
	Content bool `json:"content"`
}

// Draft files are kept with their kind: image (Assets) or code (Code).
const codeSchema = `ALTER TABLE website_draft_assets ADD COLUMN kind text NOT NULL DEFAULT 'image' CHECK(kind IN ('image','code'));`

const (
	maxCodeFile  = 1 << 20
	maxCodeFiles = 5000
)

// codePath accepts repository files outside .git.
func codePath(p string) bool {
	return p != "" && git.ValidPath(p) && !strings.Contains(p, "..") && p != ".git" && !strings.HasPrefix(p, ".git/") && utf8.ValidString(p) && len(p) <= 1024
}

// inContent reports whether a repository path is a content file.
func inContent(s Site, p string) bool {
	return strings.HasPrefix(p, s.ContentDir+"/")
}

func (m *Module) codeTree(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	t, release, err := m.tree(r.Context(), s, "")
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	defer release()
	sizes, err := t.Sizes("")
	if err != nil {
		platform.Error(w, 502, "Could not list the repository: "+err.Error())
		return
	}
	if len(sizes) > maxCodeFiles {
		platform.Error(w, 400, "The repository has more than 5000 files")
		return
	}
	drafted := map[string]bool{}
	rows, err := m.DB.Query(r.Context(), `SELECT path FROM website_draft_assets WHERE site_id=$1 AND kind='code'`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the draft")
		return
	}
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			drafted[p] = true
		}
	}
	rows.Close()
	out := CodeTree{Commit: t.Commit(), Files: []CodeFile{}}
	for p, size := range sizes {
		// Images are managed in Assets.
		if inAssets(s, p) {
			continue
		}
		out.Files = append(out.Files, CodeFile{Path: p, Size: size, Draft: drafted[p]})
		delete(drafted, p)
	}
	for p := range drafted {
		out.Files = append(out.Files, CodeFile{Path: p, Draft: true})
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	platform.JSON(w, 200, out)
}

func (m *Module) codeFile(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !codePath(p) {
		platform.Error(w, 400, "Choose a file in the repository")
		return
	}
	t, release, err := m.tree(r.Context(), s, "")
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository")
		return
	}
	defer release()
	out := CodeSource{Path: p, Content: inContent(s, p)}
	if live, err := t.ReadBytes(p, maxCodeFile); err == nil {
		if bytes.IndexByte(live, 0) >= 0 || !utf8.Valid(live) {
			platform.Error(w, 415, "This is not a text file; images are managed in Assets")
			return
		}
		out.Live, out.Exists = string(live), true
	}
	var draft []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT data FROM website_draft_assets WHERE site_id=$1 AND path=$2 AND kind='code'`, s.ID, p).Scan(&draft); err == nil {
		text := string(draft)
		out.Draft = &text
	}
	if !out.Exists && out.Draft == nil {
		platform.Error(w, 404, "File not found")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) putCode(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !codePath(p) {
		platform.Error(w, 400, "Choose a file in the repository")
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Content) > maxCodeFile || strings.ContainsRune(in.Content, 0) {
		platform.Error(w, 400, "Files edited in Code are text up to 1 MiB")
		return
	}
	if inAssets(s, p) {
		platform.Error(w, 400, "Images are replaced in Assets")
		return
	}
	u := platform.CurrentUser(r)
	if err := m.ensureDraft(r.Context(), s, u.ID); err != nil {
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
	// One file is changed one way: in Content's forms or as code.
	if inContent(s, p) {
		rel := strings.TrimPrefix(p, s.ContentDir+"/")
		for _, op := range d.Operations {
			if op.Path == rel {
				platform.Error(w, 409, "The draft changes this file in Content; discard those changes before editing it as code")
				return
			}
		}
	}
	base := ""
	t, release, err := m.tree(r.Context(), s, d.BaseCommit)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository")
		return
	}
	old, err := t.ReadBytes(p, maxCodeFile)
	release()
	if err == nil {
		if string(old) == in.Content {
			// Back to the original: the draft no longer changes the file.
			_, _ = m.DB.Exec(r.Context(), `DELETE FROM website_draft_assets WHERE site_id=$1 AND path=$2 AND kind='code'`, s.ID, p)
			_, _ = m.touchDraft(r.Context(), s.ID, u.ID)
			m.respondDraft(w, r, s)
			return
		}
		sum := sha256.Sum256(old)
		base = hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256([]byte(in.Content))
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO website_draft_assets(site_id,path,data,sha256,base_sha256,size,kind) VALUES($1,$2,$3,$4,$5,$6,'code')
 ON CONFLICT(site_id,path) DO UPDATE SET data=EXCLUDED.data,sha256=EXCLUDED.sha256,size=EXCLUDED.size`, s.ID, p, []byte(in.Content), hex.EncodeToString(sum[:]), base, len(in.Content)); err != nil {
		platform.Error(w, 500, "Could not save the file")
		return
	}
	if _, err = m.touchDraft(r.Context(), s.ID, u.ID); err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return
	}
	platform.Audit(m.DB, r, "website.code.save", s.Name+":"+p, "ok")
	m.respondDraft(w, r, s)
}

func (m *Module) removeCode(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM website_draft_assets a USING website_drafts d WHERE a.site_id=$1 AND a.path=$2 AND a.kind='code' AND d.site_id=a.site_id AND d.review_state<>'publishing'`, s.ID, p)
	if err != nil {
		platform.Error(w, 500, "Could not discard the file's changes")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "The draft does not change this file")
		return
	}
	if _, err = m.touchDraft(r.Context(), s.ID, platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return
	}
	m.respondDraft(w, r, s)
}
