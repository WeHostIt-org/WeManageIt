package websites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// readFiles reads every file at or below dir of a commit.
var readFiles = git.Files

// remoteHead lists the commit at the head of a branch.
var remoteHead = git.RemoteHead

// Draft is a site's shared set of unpublished changes: operations on
// content files at a base commit.
type Draft struct {
	BaseCommit string `json:"baseCommit"`
	// HeadCommit is the branch head now; it differs from BaseCommit when
	// the site changed since the draft started.
	HeadCommit string      `json:"headCommit"`
	Version    int         `json:"version"`
	Operations []Operation `json:"operations"`
	UpdatedBy  string      `json:"updatedBy"`
	UpdatedAt  *time.Time  `json:"updatedAt"`
	// ReviewState is editing, review (requested), approved or publishing.
	ReviewState string `json:"reviewState"`
	RequestedBy string `json:"requestedBy"`
	ApprovedBy  string `json:"approvedBy"`
	// ReviewNote is the requester's or reviewer's note, or why
	// publishing failed.
	ReviewNote string `json:"reviewNote"`
	// Files are the changed content files with the draft applied.
	Files   []DraftFile `json:"files"`
	Changes []Change    `json:"changes"`
	// Assets are the images the draft adds or replaces.
	Assets []DraftAsset `json:"assets"`
	// Code are the files administrators change in Code.
	Code []DraftAsset `json:"code"`
}

// DraftFile is a content file with the draft applied.
type DraftFile struct {
	Path   string          `json:"path"`
	Source string          `json:"source"`
	Value  json.RawMessage `json:"value"`
}

// Change is one operation with the value it replaces.
type Change struct {
	Path    string          `json:"path"`
	Pointer string          `json:"pointer"`
	Op      string          `json:"op"`
	Before  json.RawMessage `json:"before"`
	After   json.RawMessage `json:"after"`
	Changed bool            `json:"changed"`
}

const maxOperations = 1000

// contentCache keeps recently read content by repository, commit and
// directory, so drafts do not fetch the same commit repeatedly.
type contentCache struct {
	mu      sync.Mutex
	entries map[string]map[string][]byte
	order   []string
}

func (c *contentCache) get(key string) (map[string][]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *contentCache) put(key string, files map[string][]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]map[string][]byte{}
	}
	if _, ok := c.entries[key]; !ok {
		c.order = append(c.order, key)
	}
	c.entries[key] = files
	for len(c.order) > 16 {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
}

// files reads the content directory at a commit (the branch head when
// empty), returning the commit read.
func (m *Module) files(ctx context.Context, s Site, commit string) (string, map[string][]byte, error) {
	r, c, err := m.source(ctx, s)
	if err != nil {
		return "", nil, err
	}
	// The head is listed without fetching, so an unchanged branch is read
	// from the cache.
	if commit == "" {
		if h, err := remoteHead(ctx, r, c); err == nil {
			commit = h
		}
	}
	if commit != "" {
		if files, ok := m.cache.get(s.RepositoryID + "@" + commit + ":" + s.ContentDir); ok {
			return commit, files, nil
		}
	}
	head, files, err := readFiles(ctx, r, c, commit, s.ContentDir)
	if err != nil {
		return "", nil, err
	}
	m.cache.put(s.RepositoryID+"@"+head+":"+s.ContentDir, files)
	return head, files, nil
}

// apply runs operations in order against content files, returning the
// changed files and the change list. A base that no longer matches is a
// conflict.
func apply(files map[string][]byte, ops []Operation) (map[string][]byte, []Change, error) {
	out := map[string][]byte{}
	changes := []Change{}
	for i, op := range ops {
		src, ok := out[op.Path]
		if !ok {
			if src, ok = files[op.Path]; !ok {
				return nil, nil, fmt.Errorf("Change %d: %s is not a content file", i+1, op.Path)
			}
		}
		root, err := parse(src)
		if err != nil {
			return nil, nil, fmt.Errorf("Change %d: %s: %v", i+1, op.Path, err)
		}
		before := json.RawMessage("null")
		if parts, err := splitPointer(op.Pointer); err == nil && op.Op != "insert" {
			if n, err := lookup(root, parts); err == nil {
				before = json.RawMessage(src[n.start:n.end])
			}
		}
		next, err := Apply(src, op)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				return nil, nil, fmt.Errorf("Change %d (%s %s): %w", i+1, op.Path, op.Pointer, err)
			}
			return nil, nil, fmt.Errorf("Change %d (%s %s): %v", i+1, op.Path, op.Pointer, err)
		}
		out[op.Path] = next
		after := op.Value
		if op.Op == "remove" {
			after = json.RawMessage("null")
		}
		changes = append(changes, Change{Path: op.Path, Pointer: op.Pointer, Op: op.Op, Before: compact(before), After: compact(after), Changed: !sameJSON(before, after) || op.Op != "set"})
	}
	return out, changes, nil
}

func compact(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return json.RawMessage("null")
	}
	b, _ := json.Marshal(v)
	return b
}

// validOps checks operation shape and fills each missing base with the
// value it replaces at the base commit.
func validOps(ops []Operation) error {
	if len(ops) > maxOperations {
		return fmt.Errorf("A draft holds at most %d changes; publish or discard some first", maxOperations)
	}
	for i := range ops {
		op := &ops[i]
		if op.Op != "set" && op.Op != "insert" && op.Op != "remove" {
			return fmt.Errorf("Change %d: unknown operation %q", i+1, op.Op)
		}
		if op.Path == "" || strings.Contains(op.Path, "..") || strings.HasPrefix(op.Path, "/") || !strings.HasSuffix(strings.ToLower(op.Path), ".json") {
			return fmt.Errorf("Change %d: choose a content file", i+1)
		}
		if _, err := splitPointer(op.Pointer); err != nil {
			return fmt.Errorf("Change %d: %v", i+1, err)
		}
		if op.Op != "remove" && len(op.Value) == 0 {
			return fmt.Errorf("Change %d needs a value", i+1)
		}
		if op.Op == "remove" {
			op.Value = nil
		}
		if len(op.Value) > maxContentBytes || len(op.Base) > maxContentBytes {
			return fmt.Errorf("Change %d is larger than 1 MiB", i+1)
		}
	}
	return nil
}

// fillBases records, for operations without a base, the value they
// replace when applied in order to the base files.
func fillBases(files map[string][]byte, ops []Operation) {
	cur := map[string][]byte{}
	for i := range ops {
		op := &ops[i]
		src, ok := cur[op.Path]
		if !ok {
			src = files[op.Path]
		}
		if op.Base == nil && op.Op != "insert" {
			if root, err := parse(src); err == nil {
				if parts, err := splitPointer(op.Pointer); err == nil {
					if n, err := lookup(root, parts); err == nil {
						op.Base = json.RawMessage(append([]byte(nil), src[n.start:n.end]...))
					} else if op.Op == "set" {
						op.Base = json.RawMessage("null")
					}
				}
			}
		}
		if next, err := Apply(src, *op); err == nil {
			cur[op.Path] = next
		}
	}
}

func (m *Module) loadDraft(ctx context.Context, s Site) (Draft, error) {
	d := Draft{Operations: []Operation{}, Files: []DraftFile{}, Changes: []Change{}, Assets: []DraftAsset{}, Code: []DraftAsset{}, ReviewState: "editing"}
	var ops []byte
	err := m.DB.QueryRow(ctx, `SELECT d.base_commit,d.operations,d.version,COALESCE(u.username,''),d.updated_at,d.review_state,COALESCE(q.username,''),COALESCE(a.username,''),d.review_note
 FROM website_drafts d LEFT JOIN users u ON u.id=d.updated_by LEFT JOIN users q ON q.id=d.requested_by LEFT JOIN users a ON a.id=d.approved_by WHERE d.site_id=$1`, s.ID).Scan(&d.BaseCommit, &ops, &d.Version, &d.UpdatedBy, &d.UpdatedAt, &d.ReviewState, &d.RequestedBy, &d.ApprovedBy, &d.ReviewNote)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	if err == nil {
		if err := json.Unmarshal(ops, &d.Operations); err != nil {
			return d, err
		}
		if d.Assets, err = m.draftAssets(ctx, s.ID); err != nil {
			return d, err
		}
		if d.Code, err = m.draftFiles(ctx, s.ID, "code"); err != nil {
			return d, err
		}
	}
	return d, nil
}

// empty reports whether a draft changes nothing.
func (d Draft) empty() bool { return len(d.Operations) == 0 && len(d.Assets) == 0 && len(d.Code) == 0 }

// describeDraft fills a draft's head commit, applied files and changes.
func (m *Module) describeDraft(ctx context.Context, s Site, d *Draft) error {
	head, _, err := m.files(ctx, s, "")
	if err != nil {
		return err
	}
	d.HeadCommit = head
	if d.BaseCommit == "" {
		d.BaseCommit = head
	}
	if len(d.Operations) == 0 {
		return nil
	}
	_, base, err := m.files(ctx, s, d.BaseCommit)
	if err != nil {
		return err
	}
	out, changes, err := apply(base, d.Operations)
	if err != nil {
		return err
	}
	d.Changes = changes
	for _, path := range sortedPaths(out) {
		var v any
		_ = json.Unmarshal(out[path], &v)
		value, _ := json.Marshal(v)
		d.Files = append(d.Files, DraftFile{Path: path, Source: string(out[path]), Value: value})
	}
	return nil
}

func sortedPaths(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for k := range files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *Module) draft(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	d, err := m.loadDraft(r.Context(), s)
	if err != nil {
		platform.Error(w, 500, "Could not load the draft")
		return
	}
	if err = m.describeDraft(r.Context(), s, &d); err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	platform.JSON(w, 200, d)
}

type draftInput struct {
	Version    int         `json:"version"`
	BaseCommit string      `json:"baseCommit"`
	Operations []Operation `json:"operations"`
}

var commitPattern = func(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	var in draftInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Operations == nil {
		in.Operations = []Operation{}
	}
	if err := validOps(in.Operations); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if current, err := m.loadDraft(r.Context(), s); err == nil && current.ReviewState == "publishing" {
		platform.Error(w, 409, "These changes are being published; edit again once publishing finishes")
		return
	}
	// One file is changed one way: in Content's forms or as code.
	for _, op := range in.Operations {
		var code bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM website_draft_assets WHERE site_id=$1 AND path=$2 AND kind='code')`, s.ID, s.ContentDir+"/"+op.Path).Scan(&code)
		if code {
			platform.Error(w, 409, op.Path+" is changed as code in this draft; discard that change in Code before editing it here")
			return
		}
	}
	if !commitPattern(in.BaseCommit) {
		platform.Error(w, 400, "baseCommit is the commit the draft starts from")
		return
	}
	_, base, err := m.files(r.Context(), s, in.BaseCommit)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's content at "+in.BaseCommit+": "+err.Error())
		return
	}
	fillBases(base, in.Operations)
	if _, _, err := apply(base, in.Operations); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.writeDraft(w, r, s, in.Version, in.BaseCommit, in.Operations) {
		return
	}
	m.respondDraft(w, r, s)
}

// writeDraft stores the operations if the draft is still at version.
func (m *Module) writeDraft(w http.ResponseWriter, r *http.Request, s Site, version int, base string, ops []Operation) bool {
	raw, _ := json.Marshal(ops)
	user := platform.CurrentUser(r).ID
	var err error
	var n int64
	if version == 0 {
		var res interface{ RowsAffected() int64 }
		res, err = m.DB.Exec(r.Context(), `INSERT INTO website_drafts(site_id,base_commit,operations,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(site_id) DO NOTHING`, s.ID, base, raw, user)
		if err == nil {
			n = res.RowsAffected()
		}
	} else {
		var res interface{ RowsAffected() int64 }
		res, err = m.DB.Exec(r.Context(), `UPDATE website_drafts SET base_commit=$2,operations=$3,updated_by=$4,updated_at=now(),version=version+1,
 review_state='editing',requested_by=NULL,approved_by=NULL,review_note='' WHERE site_id=$1 AND version=$5 AND review_state<>'publishing'`, s.ID, base, raw, user, version)
		if err == nil {
			n = res.RowsAffected()
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the draft")
		return false
	}
	if n == 0 {
		platform.Error(w, 409, "Someone else changed this draft; reload to see their changes")
		return false
	}
	return true
}

func (m *Module) respondDraft(w http.ResponseWriter, r *http.Request, s Site) {
	d, err := m.loadDraft(r.Context(), s)
	if err == nil {
		err = m.describeDraft(r.Context(), s, &d)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the draft")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) discardDraft(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM website_drafts WHERE site_id=$1 AND review_state<>'publishing'`, s.ID); err != nil {
		platform.Error(w, 500, "Could not discard the draft")
		return
	}
	platform.Audit(m.DB, r, "website.draft.discard", s.Name, "ok")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// rebase moves a draft onto the branch head when none of its changes
// touch a value that changed upstream.
func (m *Module) rebase(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	d, err := m.loadDraft(r.Context(), s)
	if err != nil || d.Version == 0 {
		platform.Error(w, 404, "There is no draft to update")
		return
	}
	if d.ReviewState == "publishing" {
		platform.Error(w, 409, "These changes are being published")
		return
	}
	head, files, err := m.files(r.Context(), s, "")
	if err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	if _, _, err := apply(files, d.Operations); err != nil {
		if errors.Is(err, ErrConflict) {
			platform.Error(w, 409, err.Error()+". Discard that change or edit it again on the new version.")
			return
		}
		platform.Error(w, 409, err.Error())
		return
	}
	if _, _, err := m.assetWrites(r.Context(), s, head); err != nil {
		platform.Error(w, 409, err.Error()+". Keep the original or replace it again on the new version.")
		return
	}
	if !m.writeDraft(w, r, s, in.Version, head, d.Operations) {
		return
	}
	m.respondDraft(w, r, s)
}
