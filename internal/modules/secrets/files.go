package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/secretscan"
	"wemanageit/internal/sharedvalues"
)

// Config files (docs/CONFIG-FILES.md): trees of named files whose text may
// refer to secrets. A tree takes its parent's files and values over and may
// replace each. The text is stored as it was written, never with the
// secrets in it; those are put in when the files are delivered.
//
// Trees, values and assignments are administrators' work: an assignment is
// what lets a Server have the files.

const filesSchema = `
CREATE TABLE config_trees(
 id uuid PRIMARY KEY, parent_id uuid REFERENCES config_trees(id), name text NOT NULL, description text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, archived_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL);
CREATE UNIQUE INDEX config_trees_name ON config_trees(COALESCE(parent_id::text,''),name) WHERE archived_at IS NULL;
CREATE TABLE config_versions(
 tree_id uuid NOT NULL REFERENCES config_trees(id), number integer NOT NULL, body text NOT NULL, note text NOT NULL DEFAULT '',
 username text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(tree_id,number));
CREATE TABLE config_checkpoints(
 tree_id uuid NOT NULL, number integer NOT NULL, name text NOT NULL, username text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tree_id,name), FOREIGN KEY(tree_id,number) REFERENCES config_versions(tree_id,number));
CREATE TABLE config_assignments(
 id uuid PRIMARY KEY, tree_id uuid NOT NULL REFERENCES config_trees(id), folder text NOT NULL,
 target_kind text NOT NULL CHECK(target_kind IN ('server','host_group','stack')), target_ref text NOT NULL, target_name text NOT NULL,
 uid integer NOT NULL DEFAULT 0, gid integer NOT NULL DEFAULT 0, production boolean NOT NULL DEFAULT false, reload jsonb NOT NULL DEFAULT '[]',
 released jsonb NOT NULL DEFAULT '{}', reason text NOT NULL, created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), ends_at timestamptz, ended_at timestamptz);
CREATE UNIQUE INDEX config_assignments_folder ON config_assignments(folder) WHERE ended_at IS NULL;
CREATE TABLE config_deliveries(
 assignment_id uuid NOT NULL REFERENCES config_assignments(id), server_id text NOT NULL, state text NOT NULL CHECK(state IN ('delivered','failed','offline')),
 digest text NOT NULL DEFAULT '', versions jsonb NOT NULL DEFAULT '{}', message text NOT NULL DEFAULT '', swap boolean NOT NULL DEFAULT false, path text NOT NULL DEFAULT '',
 delivered_at timestamptz, checked_at timestamptz NOT NULL DEFAULT now(), drift_at timestamptz, PRIMARY KEY(assignment_id,server_id));
ALTER TABLE secret_settings_requests ADD COLUMN files_open boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('secrets',8);`

const (
	filesPurpose = "config-files"
	releaseKind  = "files.release"
	maxTrees     = 500
	maxDepth     = 8
	maxValues    = 200
)

// TreeFile is one file of a tree. Content is left out of answers when the
// file is sensitive: it can be replaced, not read.
type TreeFile struct {
	Path      string `json:"path"`
	Mode      string `json:"mode"` // Octal, 0400 to 0770.
	Sensitive bool   `json:"sensitive"`
	// Hidden: the file of a parent tree is not in this one.
	Hidden  bool   `json:"hidden"`
	Content string `json:"content"`
	// Keep: the content stays what it is (for a sensitive file).
	Keep bool `json:"keep,omitempty"`
	// From is the tree an effective file comes from. Refs are the secrets
	// and values its text names.
	From string   `json:"from,omitempty"`
	Refs []string `json:"refs,omitempty"`
}

type treeBody struct {
	Files  []TreeFile        `json:"files"`
	Values map[string]string `json:"values"`
}

// Tree is a tree in a list.
type Tree struct {
	ID          string     `json:"id"`
	ParentID    string     `json:"parentId"`
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Description string     `json:"description"`
	Version     int        `json:"version"`
	Files       int        `json:"files"`
	Assignments int        `json:"assignments"`
	ArchivedAt  *time.Time `json:"archivedAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	UpdatedBy   string     `json:"updatedBy"`
}

// TreeDetail is one tree: what it sets itself, and what comes out of it
// with its parents.
type TreeDetail struct {
	Tree
	Own       []TreeFile        `json:"own"`
	Effective []TreeFile        `json:"effective"`
	Values    map[string]string `json:"values"`
	Inherited map[string]string `json:"inherited"`
	// Problem is why it could not be delivered now, if it could not.
	Problem     string        `json:"problem"`
	Versions    []TreeVersion `json:"versions"`
	Checkpoints []Checkpoint  `json:"checkpoints"`
	// Withheld: texts and values were left out, as an AI client asked.
	Withheld bool `json:"withheld"`
}

// TreeVersion is one saved state of a tree.
type TreeVersion struct {
	Number    int       `json:"number"`
	Note      string    `json:"note"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"createdAt"`
}

// Checkpoint names a version known to work.
type Checkpoint struct {
	Name      string    `json:"name"`
	Number    int       `json:"number"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"createdAt"`
}

// TreeInput creates or changes a tree.
type TreeInput struct {
	Name        string            `json:"name"`
	ParentID    string            `json:"parentId"`
	Description string            `json:"description"`
	Files       []TreeFile        `json:"files"`
	Values      map[string]string `json:"values"`
	Note        string            `json:"note"`
	// Version is the one the change was made from.
	Version int `json:"version"`
}

// TreeChange is one difference between two versions. Lines are only there
// for a file that is not sensitive in either.
type TreeChange struct {
	Path string `json:"path"`
	// What is added, removed, changed or hidden; for a value the path is
	// its name after "value ".
	What   string `json:"what"`
	Before string `json:"before"`
	After  string `json:"after"`
	Masked bool   `json:"masked"`
}

var (
	treeName  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	valueName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	fileRef   = regexp.MustCompile(`\$?\$\{(secret|value):([^}\n]*)(\}?)`)
)

func (m *Module) registerFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config-trees", m.listTrees)
	mux.HandleFunc("POST /api/config-trees", m.createTree)
	mux.HandleFunc("GET /api/config-trees/{id}", m.getTree)
	mux.HandleFunc("PUT /api/config-trees/{id}", m.saveTree)
	mux.HandleFunc("POST /api/config-trees/{id}/archive", m.archiveTree)
	mux.HandleFunc("POST /api/config-trees/{id}/checkpoints", m.addCheckpoint)
	mux.HandleFunc("POST /api/config-trees/{id}/restore", m.restoreTree)
	mux.HandleFunc("GET /api/config-trees/{id}/compare", m.compareTree)
	mux.HandleFunc("GET /api/config-assignments", m.listAssignments)
	mux.HandleFunc("POST /api/config-assignments", m.assign)
	mux.HandleFunc("POST /api/config-assignments/{id}/release", m.release)
	mux.HandleFunc("POST /api/config-assignments/{id}/end", m.endAssignment)
	mux.HandleFunc("POST /api/config-deliveries/sync", m.syncNow)
}

var _ = platform.AuditSecrets("POST /api/config-trees", "files.*.content", "values.*")
var _ = platform.AuditSecrets("PUT /api/config-trees/{id}", "files.*.content", "values.*")

// ---- the text --------------------------------------------------------------

// fileRefs lists what a text names: "secret:NAME" and "value:NAME".
func fileRefs(text string) []string {
	out := []string{}
	for _, x := range fileRef.FindAllStringSubmatch(text, -1) {
		if s := x[1] + ":" + x[2]; !strings.HasPrefix(x[0], "$$") && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// checkRefs refuses a reference that can never be resolved. values allows
// ${value:...}: a value's own text may only name secrets.
func checkRefs(where, text string, values bool) error {
	for _, x := range fileRef.FindAllStringSubmatch(text, -1) {
		if strings.HasPrefix(x[0], "$$") {
			continue
		}
		if x[3] == "" {
			return errors.New(where + " has a reference without its closing brace")
		}
		if x[1] == "value" {
			if !values || !valueName.MatchString(x[2]) {
				return errors.New(where + " has a reference to a value that is not possible: " + cut(x[2]))
			}
			continue
		}
		if secretref.Is(x[2]) {
			if _, err := secretref.Parse(x[2]); err == nil {
				continue
			}
		} else if sharedvalues.ValidName(x[2]) {
			continue
		}
		return errors.New(where + " has a reference to a secret that is not possible")
	}
	return nil
}

func cut(s string) string {
	if len(s) > 60 {
		return s[:60]
	}
	return s
}

// fill puts what get answers in place of the references of one kind.
// "$${secret:X}" stays as the text "${secret:X}".
func fill(text, kind string, last bool, get func(string) (string, error)) (string, error) {
	var failed error
	out := fileRef.ReplaceAllStringFunc(text, func(s string) string {
		x := fileRef.FindStringSubmatch(s)
		if strings.HasPrefix(s, "$$") {
			if last {
				return s[1:]
			}
			return s
		}
		if x[1] != kind {
			return s
		}
		v, err := get(x[2])
		if err != nil && failed == nil {
			failed = err
		}
		return v
	})
	return out, failed
}

func (in *TreeInput) check(old treeBody) error {
	in.Name, in.Description, in.Note = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Note)
	if !treeName.MatchString(in.Name) {
		return errors.New("A name has 1 to 63 small letters, digits, dots, dashes or underscores")
	}
	if len(in.Description) > 500 || len(in.Note) > 500 {
		return errors.New("Use at most 500 characters for the description and the note")
	}
	if len(in.Files) > agentprotocol.MaxSecretCount || len(in.Values) > maxValues {
		return errors.New("A tree has at most 100 files and 200 values")
	}
	before := map[string]TreeFile{}
	for _, f := range old.Files {
		before[f.Path] = f
	}
	seen, size := map[string]bool{}, 0
	for i := range in.Files {
		f := &in.Files[i]
		f.From, f.Refs = "", nil
		if err := agentprotocol.CheckSecretPath(f.Path); err != nil {
			return fmt.Errorf("%s: %w", cut(f.Path), err)
		}
		if seen[f.Path] {
			return errors.New("The file " + f.Path + " is there twice")
		}
		seen[f.Path] = true
		if f.Hidden {
			f.Content, f.Keep, f.Sensitive, f.Mode = "", false, false, "0400"
			continue
		}
		if f.Mode == "" {
			f.Mode = "0400"
		}
		if n, err := parseMode(f.Mode); err != nil {
			return err
		} else {
			f.Mode = fmt.Sprintf("%04o", n)
		}
		if f.Keep {
			was, ok := before[f.Path]
			if !ok || was.Hidden {
				return errors.New("The file " + f.Path + " has no content to keep")
			}
			if was.Sensitive && !f.Sensitive {
				return errors.New("Give the content of " + f.Path + " again to make it readable")
			}
			f.Content, f.Keep = was.Content, false
		}
		if len(f.Content) > agentprotocol.MaxSecretFile || !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) {
			return errors.New("The file " + f.Path + " must be text of at most 128 KB")
		}
		size += len(f.Content)
		if err := checkRefs("The file "+f.Path, f.Content, true); err != nil {
			return err
		}
		// A readable file is for text with references. A secret written
		// into it would be shown to every administrator without a reveal.
		if !f.Sensitive && looksSecret(f.Content) {
			return errors.New("The file " + f.Path + " seems to hold a secret. Mark it as sensitive, or use a reference to a secret instead.")
		}
	}
	if size > agentprotocol.MaxSecretFiles {
		return errors.New("The files are larger than 512 KB together")
	}
	if in.Values == nil {
		in.Values = map[string]string{}
	}
	for k, v := range in.Values {
		if !valueName.MatchString(k) || len(v) > 4096 {
			return errors.New("A value's name has letters, digits and underscores, and its text at most 4,096 characters")
		}
		if err := checkRefs("The value "+k, v, false); err != nil {
			return err
		}
		if looksSecret(k + "=" + v) {
			return errors.New("The value " + k + " seems to hold a secret. Use a reference to a secret instead.")
		}
	}
	return nil
}

// looksSecret says whether a text holds a secret itself. References to one
// are what should be there instead.
func looksSecret(text string) bool {
	return len(secretscan.FindAll(fileRef.ReplaceAllLiteralString(text, "${REF}"))) > 0
}

func parseMode(s string) (uint32, error) {
	var n uint32
	if _, err := fmt.Sscanf(s, "%o", &n); err != nil || len(s) < 3 || len(s) > 4 || n&^0o770 != 0 || n&0o400 == 0 {
		return 0, errors.New("A file's mode is between 0400 and 0770")
	}
	return n, nil
}

// ---- reading ---------------------------------------------------------------

func bodyID(tree string, number int) string { return fmt.Sprintf("%s/%d", tree, number) }

func (m *Module) body(ctx context.Context, q querier, tree string, number int) (b treeBody, err error) {
	var sealed string
	if err = q.QueryRow(ctx, `SELECT body FROM config_versions WHERE tree_id::text=$1 AND number=$2`, tree, number).Scan(&sealed); err != nil {
		return b, err
	}
	raw, err := m.Vault.OpenBound(filesPurpose, bodyID(tree, number), sealed)
	if err != nil {
		return b, errors.New("A version of the files cannot be opened")
	}
	return b, json.Unmarshal([]byte(raw), &b)
}

func (m *Module) storeBody(ctx context.Context, tx pgx.Tx, tree string, number int, b treeBody, note, username string) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO config_versions(tree_id,number,body,note,username) VALUES($1::uuid,$2,$3,$4,$5)`, tree, number, m.Vault.SealFor(filesPurpose, bodyID(tree, number), string(raw)), note, username)
	return err
}

const treeColumns = `t.id::text,COALESCE(t.parent_id::text,''),t.name,t.description,t.version,t.archived_at,t.updated_at,t.updated_by,(SELECT count(*) FROM config_assignments a WHERE a.tree_id=t.id AND a.ended_at IS NULL)`

// trees reads every tree, with its path.
func (m *Module) trees(ctx context.Context) (map[string]Tree, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+treeColumns+` FROM config_trees t`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Tree{}
	for rows.Next() {
		var t Tree
		if err = rows.Scan(&t.ID, &t.ParentID, &t.Name, &t.Description, &t.Version, &t.ArchivedAt, &t.UpdatedAt, &t.UpdatedBy, &t.Assignments); err != nil {
			return nil, err
		}
		out[t.ID] = t
	}
	for id, t := range out {
		names := []string{}
		for _, x := range chain(out, id) {
			names = append(names, x.Name)
		}
		t.Path = strings.Join(names, "/")
		out[id] = t
	}
	return out, rows.Err()
}

// chain is a tree with its parents, the topmost first.
func chain(all map[string]Tree, id string) []Tree {
	out := []Tree{}
	for id != "" && len(out) <= maxDepth {
		t, ok := all[id]
		if !ok {
			break
		}
		out = append(out, t)
		id = t.ParentID
	}
	slices.Reverse(out)
	return out
}

// merged is what a tree comes to with its parents, at the given versions
// (the latest where one is missing).
type merged struct {
	files    map[string]TreeFile
	values   map[string]string
	versions map[string]int
}

func (m *Module) merge(ctx context.Context, all map[string]Tree, id string, at map[string]int) (merged, error) {
	return m.mergeWith(ctx, m.DB, all, id, at, "", treeBody{})
}

// mergeWith is merge as if one tree had another body.
func (m *Module) mergeWith(ctx context.Context, q querier, all map[string]Tree, id string, at map[string]int, instead string, body treeBody) (merged, error) {
	out := merged{map[string]TreeFile{}, map[string]string{}, map[string]int{}}
	for _, t := range chain(all, id) {
		n := t.Version
		if v, ok := at[t.ID]; ok {
			n = v
		}
		b := body
		if t.ID != instead {
			var err error
			if b, err = m.body(ctx, q, t.ID, n); err != nil {
				return out, err
			}
		}
		out.versions[t.ID] = n
		for _, f := range b.Files {
			if f.From = t.Path; f.Hidden {
				delete(out.files, f.Path)
			} else {
				out.files[f.Path] = f
			}
		}
		maps.Copy(out.values, b.Values)
	}
	return out, nil
}

// secretsNamed are the secrets and references a body names anywhere, also
// in values no file uses yet.
func (b treeBody) secretsNamed() []string {
	out := []string{}
	add := func(text string) {
		for _, r := range fileRefs(text) {
			if name, ok := strings.CutPrefix(r, "secret:"); ok && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	for _, f := range b.Files {
		add(f.Content)
	}
	for _, v := range b.Values {
		add(v)
	}
	return out
}

// newSecrets are the secrets a change of a tree brings in: those it did not
// name before, and those it makes appear in the files of the tree or of one
// below it, for example by taking away a value that hid its parent's.
func (m *Module) newSecrets(ctx context.Context, q querier, all map[string]Tree, id string, before, after treeBody) ([]string, error) {
	had, out := before.secretsNamed(), []string{}
	add := func(names, had []string) {
		for _, n := range names {
			if !slices.Contains(had, n) && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	add(after.secretsNamed(), had)
	for _, t := range all {
		if t.ArchivedAt != nil || !slices.ContainsFunc(chain(all, t.ID), func(p Tree) bool { return p.ID == id }) {
			continue
		}
		was, err := m.mergeWith(ctx, q, all, t.ID, nil, id, before)
		if err != nil {
			return nil, err
		}
		is, err := m.mergeWith(ctx, q, all, t.ID, nil, id, after)
		if err != nil {
			return nil, err
		}
		add(is.secretsIn(), was.secretsIn())
	}
	slices.Sort(out)
	return out, nil
}

// secretsIn are the secrets and backend references the files need.
func (x merged) secretsIn() []string {
	out := []string{}
	add := func(text string) {
		for _, r := range fileRefs(text) {
			if name, ok := strings.CutPrefix(r, "secret:"); ok && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	for _, f := range x.files {
		add(f.Content)
		for _, r := range fileRefs(f.Content) {
			if name, ok := strings.CutPrefix(r, "value:"); ok {
				add(x.values[name])
			}
		}
	}
	slices.Sort(out)
	return out
}

// check says what stands in the way of a delivery, without reading a value.
func (m *Module) problem(ctx context.Context, x merged) string {
	if len(x.files) == 0 {
		return "It has no files"
	}
	for _, path := range slices.Sorted(maps.Keys(x.files)) {
		for _, r := range fileRefs(x.files[path].Content) {
			if name, ok := strings.CutPrefix(r, "value:"); ok {
				if _, ok := x.values[name]; !ok {
					return "The file " + path + " needs the value " + name + ", which is not set"
				}
			}
		}
	}
	for _, name := range x.secretsIn() {
		if secretref.Is(name) {
			continue
		}
		var there bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, name).Scan(&there); err != nil || !there {
			return "The secret " + name + " does not exist"
		}
	}
	return ""
}

// render makes the files to deliver. When anything is missing it answers
// an error and no file at all.
func (m *Module) render(ctx context.Context, x merged) (out []agentprotocol.SecretFile, sensitive []string, err error) {
	if s := m.problem(ctx, x); s != "" {
		return nil, nil, errors.New(s)
	}
	names, bindings := x.secretsIn(), map[string]string{}
	for i, n := range names {
		bindings[fmt.Sprintf("S%d", i)] = n
	}
	// Whoever named them, or assigned the files, was asked then (disclosed).
	resolved, err := sharedvalues.Resolve(sharedvalues.Settled(ctx), m.DB, m.Vault, bindings)
	if err != nil {
		return nil, nil, err
	}
	byName := map[string]string{}
	for i, n := range names {
		byName[n] = resolved[fmt.Sprintf("S%d", i)]
	}
	used := false
	secret := func(name string) (string, error) {
		used = true
		v, ok := byName[name]
		if !ok {
			return "", errors.New("The secret " + name + " does not exist")
		}
		return v, nil
	}
	out = []agentprotocol.SecretFile{}
	for _, path := range slices.Sorted(maps.Keys(x.files)) {
		f := x.files[path]
		// One pass: what a secret or a value brings in is never read as a
		// reference again.
		var failed error
		used = f.Sensitive
		text := fileRef.ReplaceAllStringFunc(f.Content, func(s string) string {
			r := fileRef.FindStringSubmatch(s)
			if strings.HasPrefix(s, "$$") {
				return s[1:]
			}
			var v string
			var err error
			if r[1] == "secret" {
				v, err = secret(r[2])
			} else {
				v, err = fill(x.values[r[2]], "secret", true, secret)
			}
			if err != nil && failed == nil {
				failed = fmt.Errorf("The file %s: %w", path, err)
			}
			return v
		})
		if failed != nil {
			return nil, nil, failed
		}
		mode, err := parseMode(f.Mode)
		if err != nil {
			return nil, nil, err
		}
		if used {
			sensitive = append(sensitive, path)
		}
		out = append(out, agentprotocol.SecretFile{Path: path, Mode: mode, Content: []byte(text)})
	}
	return out, sensitive, nil
}

// ---- trees over the API ------------------------------------------------------

func (m *Module) listTrees(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	all, err := m.trees(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	out := []Tree{}
	for _, t := range all {
		if x, err := m.merge(r.Context(), all, t.ID, nil); err == nil {
			t.Files = len(x.files)
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Tree) int { return strings.Compare(a.Path+" "+a.ID, b.Path+" "+b.ID) })
	platform.JSON(w, 200, out)
}

// shown is a file as an answer has it.
func shown(f TreeFile) TreeFile {
	f.Refs = fileRefs(f.Content)
	if f.Sensitive {
		f.Content = ""
	}
	return f
}

func (m *Module) tree(ctx context.Context, id string) (out TreeDetail, err error) {
	all, err := m.trees(ctx)
	if err != nil {
		return out, err
	}
	t, ok := all[id]
	if !ok {
		return out, pgx.ErrNoRows
	}
	out.Tree, out.Own, out.Effective, out.Inherited = t, []TreeFile{}, []TreeFile{}, map[string]string{}
	own, err := m.body(ctx, m.DB, id, t.Version)
	if err != nil {
		return out, err
	}
	for _, f := range own.Files {
		out.Own = append(out.Own, shown(f))
	}
	out.Values = own.Values
	x, err := m.merge(ctx, all, id, nil)
	if err != nil {
		return out, err
	}
	for _, path := range slices.Sorted(maps.Keys(x.files)) {
		out.Effective = append(out.Effective, shown(x.files[path]))
	}
	out.Files, out.Problem = len(x.files), m.problem(ctx, x)
	if t.ParentID != "" {
		up, err := m.merge(ctx, all, t.ParentID, nil)
		if err != nil {
			return out, err
		}
		out.Inherited = up.values
	}
	rows, err := m.DB.Query(ctx, `SELECT number,note,username,created_at FROM config_versions WHERE tree_id::text=$1 ORDER BY number DESC LIMIT 200`, id)
	if err != nil {
		return out, err
	}
	if out.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TreeVersion]); err != nil {
		return out, err
	}
	rows, err = m.DB.Query(ctx, `SELECT name,number,username,created_at FROM config_checkpoints WHERE tree_id::text=$1 ORDER BY created_at DESC`, id)
	if err != nil {
		return out, err
	}
	out.Checkpoints, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Checkpoint])
	return out, err
}

// aiSees says whether whoever asks may read the text and values of config
// files: everybody but an AI client, unless the settings allow it.
func (m *Module) aiSees(ctx context.Context) bool {
	if _, ai := platform.AIPrincipalFrom(ctx); !ai {
		return true
	}
	s, err := m.settings(ctx, m.DB)
	return err == nil && s.AIFiles
}

// withhold leaves names and references, and takes texts and values out.
func (t *TreeDetail) withhold() {
	t.Withheld = true
	for _, list := range [][]TreeFile{t.Own, t.Effective} {
		for i := range list {
			list[i].Content = ""
		}
	}
	for _, values := range []map[string]string{t.Values, t.Inherited} {
		for k := range values {
			values[k] = ""
		}
	}
}

func (m *Module) answerTree(w http.ResponseWriter, r *http.Request, id string, status int) {
	t, err := m.tree(r.Context(), id)
	if err == nil && !m.aiSees(r.Context()) {
		t.withhold()
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Config files not found")
	case err != nil:
		platform.Error(w, 500, "Could not load the config files")
	default:
		platform.JSON(w, status, t)
	}
}

func (m *Module) getTree(w http.ResponseWriter, r *http.Request) {
	if reader(w, r) {
		m.answerTree(w, r, r.PathValue("id"), 200)
	}
}

func (m *Module) createTree(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in TreeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(treeBody{}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), platform.ID()
	all, err := m.trees(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	if in.ParentID != "" {
		p, ok := all[in.ParentID]
		if !ok || p.ArchivedAt != nil || len(chain(all, in.ParentID)) >= maxDepth {
			platform.Error(w, 400, "Choose another parent: it is archived, gone or 8 levels deep")
			return
		}
	}
	if len(all) >= maxTrees {
		platform.Error(w, 409, "There are 500 trees already")
		return
	}
	path := in.Name
	if in.ParentID != "" {
		path = all[in.ParentID].Path + "/" + in.Name
	}
	all[id] = Tree{ID: id, ParentID: in.ParentID, Name: in.Name, Path: path}
	secrets, err := m.newSecrets(ctx, m.DB, all, id, treeBody{}, treeBody{in.Files, in.Values})
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	if !m.mayDisclose(w, r, secrets, "the config files "+path, sharedvalues.Print(in.Files, in.Values), in.Note) {
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO config_trees(id,parent_id,name,description,updated_by) VALUES($1,NULLIF($2,'')::uuid,$3,$4,$5)`, id, in.ParentID, in.Name, in.Description, u.Username); err != nil {
			return err
		}
		if err := m.storeBody(ctx, tx, id, 1, treeBody{in.Files, in.Values}, in.Note, u.Username); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.files.create", "config-tree/"+in.Name, "success", nil, map[string]any{"files": paths(in.Files), "note": in.Note, "references": secrets})
	})
	if taken(err) {
		platform.Error(w, 409, "There is a tree with this name here already")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not create the config files")
		return
	}
	m.answerTree(w, r, id, 201)
}

func paths(files []TreeFile) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

// change stores a new version of a tree, made by next from the current one.
func (m *Module) change(w http.ResponseWriter, r *http.Request, action string, version int, next func(ctx context.Context, tx pgx.Tx, name string, now treeBody) (TreeInput, error)) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	all, err := m.trees(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the config files")
		return
	}
	var wrong, waits error
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name, description string
		var current int
		if err := tx.QueryRow(ctx, `SELECT name,description,version FROM config_trees WHERE id::text=$1 AND archived_at IS NULL FOR UPDATE`, id).Scan(&name, &description, &current); err != nil {
			return err
		}
		if version != 0 && version != current {
			return errConflict
		}
		now, err := m.body(ctx, tx, id, current)
		if err != nil {
			return err
		}
		in, err := next(ctx, tx, name, now)
		if err != nil {
			wrong = err
			return err
		}
		if in.Name == "" {
			in.Name, in.Description = name, description
		}
		if err = in.check(now); err != nil {
			wrong = err
			return err
		}
		secrets, err := m.newSecrets(ctx, tx, all, id, now, treeBody{in.Files, in.Values})
		if err != nil {
			return err
		}
		place := "the config files " + all[id].Path
		if len(secrets) > 0 {
			to, err := m.reached(ctx, all, id)
			if err != nil {
				return err
			}
			if to != "" {
				place += " on " + to
			}
		}
		if err = m.disclosed(ctx, u, secrets, place, sharedvalues.Print(in.Files, in.Values), in.Note); err != nil {
			waits = err
			return err
		}
		if err = m.storeBody(ctx, tx, id, current+1, treeBody{in.Files, in.Values}, in.Note, u.Username); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE config_trees SET name=$2,description=$3,version=version+1,updated_at=now(),updated_by=$4 WHERE id::text=$1`, id, in.Name, in.Description, u.Username); err != nil {
			return err
		}
		changed := []string{}
		for _, c := range compare(now, treeBody{in.Files, in.Values}) {
			changed = append(changed, c.What+" "+c.Path)
		}
		return platform.AuditTx(ctx, tx, r, action, "config-tree/"+in.Name, "success", nil, map[string]any{"version": current + 1, "changes": changed, "note": in.Note, "references": secrets})
	})
	switch {
	case wrong != nil:
		platform.Error(w, 400, wrong.Error())
	case waits != nil:
		platform.Error(w, 409, waits.Error())
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Config files not found")
	case errors.Is(err, errConflict):
		platform.Error(w, 409, "The files changed since you opened them; reload and try again")
	case taken(err):
		platform.Error(w, 409, "There is a tree with this name here already")
	case err != nil:
		platform.Error(w, 500, "Could not save the config files")
	default:
		m.wakeFiles()
		m.answerTree(w, r, id, 200)
	}
}

func (m *Module) saveTree(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in TreeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Version < 1 {
		platform.Error(w, 400, "Say which version you changed")
		return
	}
	if !treeName.MatchString(strings.TrimSpace(in.Name)) {
		platform.Error(w, 400, "A name has 1 to 63 small letters, digits, dots, dashes or underscores")
		return
	}
	m.change(w, r, "secret.files.update", in.Version, func(context.Context, pgx.Tx, string, treeBody) (TreeInput, error) { return in, nil })
}

// CheckpointInput names a version.
type CheckpointInput struct {
	Name   string `json:"name"`
	Number int    `json:"number"`
}

func (m *Module) addCheckpoint(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CheckpointInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		platform.Error(w, 400, "Give the checkpoint a name of at most 80 characters")
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO config_checkpoints(tree_id,number,name,username) SELECT v.tree_id,v.number,$3,$4 FROM config_versions v JOIN config_trees t ON t.id=v.tree_id WHERE v.tree_id::text=$1 AND v.number=CASE WHEN $2=0 THEN t.version ELSE $2 END`, id, in.Number, in.Name, platform.CurrentUser(r).Username)
	if taken(err) {
		platform.Error(w, 409, "There is a checkpoint with this name already")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the checkpoint")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Version not found")
		return
	}
	platform.Audit(m.DB, r, "secret.files.checkpoint", "config-tree/"+id, "success")
	m.answerTree(w, r, id, 201)
}

// RestoreInput goes back to a version or a checkpoint.
type RestoreInput struct {
	Number     int    `json:"number"`
	Checkpoint string `json:"checkpoint"`
	Note       string `json:"note"`
}

// restoreTree makes a new version from an old one, so nothing is lost.
func (m *Module) restoreTree(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in RestoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	m.change(w, r, "secret.files.restore", 0, func(ctx context.Context, tx pgx.Tx, _ string, _ treeBody) (out TreeInput, err error) {
		if in.Checkpoint != "" {
			if err = tx.QueryRow(ctx, `SELECT number FROM config_checkpoints WHERE tree_id::text=$1 AND name=$2`, id, in.Checkpoint).Scan(&in.Number); err != nil {
				return out, errors.New("Checkpoint not found")
			}
		}
		old, err := m.body(ctx, tx, id, in.Number)
		if err != nil {
			return out, errors.New("Version not found")
		}
		note := fmt.Sprintf("Restored version %d", in.Number)
		if in.Note != "" {
			note += ": " + in.Note
		}
		return TreeInput{Files: old.Files, Values: old.Values, Note: note}, nil
	})
}

// archiveTree puts a tree away. Its versions stay. One that is assigned or
// has children cannot be.
func (m *Module) archiveTree(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	var in struct {
		Restore bool `json:"restore"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var tag int64
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		statement := `UPDATE config_trees t SET archived_at=now() WHERE id::text=$1 AND archived_at IS NULL AND NOT EXISTS(SELECT 1 FROM config_assignments a WHERE a.tree_id=t.id AND a.ended_at IS NULL) AND NOT EXISTS(SELECT 1 FROM config_trees c WHERE c.parent_id=t.id AND c.archived_at IS NULL)`
		action := "secret.files.archive"
		if in.Restore {
			statement, action = `UPDATE config_trees t SET archived_at=NULL WHERE id::text=$1 AND archived_at IS NOT NULL AND NOT EXISTS(SELECT 1 FROM config_trees p WHERE p.id=t.parent_id AND p.archived_at IS NOT NULL)`, "secret.files.unarchive"
		}
		x, err := tx.Exec(ctx, statement, id)
		if err != nil {
			return err
		}
		if tag = x.RowsAffected(); tag == 0 {
			return nil
		}
		return platform.AuditTx(ctx, tx, r, action, "config-tree/"+id, "success", nil, nil)
	})
	if taken(err) {
		platform.Error(w, 409, "There is a tree with this name here already")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the config files")
		return
	}
	if tag == 0 {
		platform.Error(w, 409, "End its assignments and archive the trees below it first")
		return
	}
	m.answerTree(w, r, id, 200)
}

// compare lists what differs. The text of a sensitive file is never in it.
func compare(a, b treeBody) []TreeChange {
	out := []TreeChange{}
	before, after := map[string]TreeFile{}, map[string]TreeFile{}
	for _, f := range a.Files {
		before[f.Path] = f
	}
	for _, f := range b.Files {
		after[f.Path] = f
	}
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, p := range slices.Sorted(maps.Keys(all)) {
		x, had := before[p]
		y, has := after[p]
		c := TreeChange{Path: p, What: "changed", Masked: x.Sensitive || y.Sensitive}
		switch {
		case !has:
			c.What = "removed"
		case y.Hidden && !x.Hidden:
			c.What = "hidden"
		case !had:
			c.What = "added"
		case x.Content == y.Content && x.Mode == y.Mode && x.Hidden == y.Hidden && x.Sensitive == y.Sensitive:
			continue
		}
		if !c.Masked {
			c.Before, c.After = x.Content, y.Content
		}
		out = append(out, c)
	}
	names := maps.Clone(a.Values)
	if names == nil {
		names = map[string]string{}
	}
	maps.Copy(names, b.Values)
	for _, k := range slices.Sorted(maps.Keys(names)) {
		x, had := a.Values[k]
		y, has := b.Values[k]
		c := TreeChange{Path: "value " + k, What: "changed", Before: x, After: y}
		switch {
		case !has:
			c.What = "removed"
		case !had:
			c.What = "added"
		case x == y:
			continue
		}
		out = append(out, c)
	}
	return out
}

func (m *Module) compareTree(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	var from, to int
	_, err1 := fmt.Sscan(r.URL.Query().Get("from"), &from)
	_, err2 := fmt.Sscan(r.URL.Query().Get("to"), &to)
	if err1 != nil || err2 != nil {
		platform.Error(w, 400, "Say which two versions to compare")
		return
	}
	id := r.PathValue("id")
	a, err := m.body(r.Context(), m.DB, id, from)
	var b treeBody
	if err == nil {
		b, err = m.body(r.Context(), m.DB, id, to)
	}
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	changes := compare(a, b)
	if !m.aiSees(r.Context()) {
		for i := range changes {
			changes[i].Before, changes[i].After, changes[i].Masked = "", "", true
		}
	}
	platform.JSON(w, 200, changes)
}
func taken(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.Code == "23505"
}
