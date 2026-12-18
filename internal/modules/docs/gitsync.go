package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Git sync keeps a space and a folder of a repository of the Git
// integration in step, as Markdown files with front matter (id, title,
// tags): page a/b is a/b.md. Push writes the pages, pull reads the files
// back, both does a pull then a push. Core never checks a repository out,
// so hooks, filters and submodules never run, and only regular files are
// read (links are not followed out of the folder or anywhere else).
//
// A conflict is a page changed here and its file changed in the
// repository since the last sync: the setting winner says which side's
// text wins (the other stays in that side's history: the page's versions,
// or the repository's commits). A file removed from the repository leaves
// its page as it is, reported. Push leaves out every page that not every
// signed-in person may read (a restricted space, or a deny above the
// page) unless an instance administrator chose to include them, typing
// the space's key to confirm; that choice is recorded with their name.
// The sync runs as the person who set it up, who must still administer
// the space, and writes only pages they may edit.

// GitSync is a space's Git sync.
type GitSync struct {
	Configured        bool       `json:"configured"`
	RepositoryID      string     `json:"repositoryId"`
	Path              string     `json:"path"`
	Direction         string     `json:"direction"`
	Winner            string     `json:"winner"`
	Enabled           bool       `json:"enabled"`
	IncludeRestricted bool       `json:"includeRestricted"`
	RestrictedBy      string     `json:"restrictedBy,omitempty"`
	RestrictedAt      *time.Time `json:"restrictedAt,omitempty"`
	OwnerName         string     `json:"ownerName"`
	IntervalMinutes   int        `json:"intervalMinutes"`
	Commit            string     `json:"commit"`
	Status            string     `json:"status"`
	Error             string     `json:"error,omitempty"`
	Report            GitReport  `json:"report"`
	SyncedAt          *time.Time `json:"syncedAt,omitempty"`
	Version           int        `json:"version"`
	// Available says Git repositories can be used here.
	Available bool `json:"available"`
}

// GitSyncInput sets a space's Git sync.
type GitSyncInput struct {
	RepositoryID      string `json:"repositoryId"`
	Path              string `json:"path"`
	Direction         string `json:"direction"`
	Winner            string `json:"winner"`
	Enabled           bool   `json:"enabled"`
	IncludeRestricted bool   `json:"includeRestricted"`
	// ConfirmRestricted is the space's key, typed to include restricted
	// pages.
	ConfirmRestricted string `json:"confirmRestricted"`
	IntervalMinutes   int    `json:"intervalMinutes"`
	// Version is the settings' version they were read with (0 for none).
	Version int `json:"version"`
}

// GitReport is what a sync did, or would do.
type GitReport struct {
	DryRun    bool          `json:"dryRun"`
	Pushed    int           `json:"pushed"`
	Pulled    int           `json:"pulled"`
	Created   int           `json:"created"`
	Conflicts []GitConflict `json:"conflicts"`
	// Restricted counts pages left out of the push.
	Restricted int      `json:"restricted"`
	Removed    []string `json:"removed"`
	Refused    []string `json:"refused"`
}

// GitConflict is a page changed on both sides.
type GitConflict struct {
	Path   string `json:"path"`
	Winner string `json:"winner"`
}

type gitSyncRow struct {
	GitSync
	space, ownerID string
	t              int64
}

func (m *Module) gitSyncRow(ctx context.Context, q querier, space string) (gitSyncRow, error) {
	var g gitSyncRow
	var report []byte
	err := q.QueryRow(ctx, `SELECT repository_id,path,direction,winner,enabled,include_restricted,restricted_by,restricted_at,owner_id,owner_name,interval_minutes,commit,status,error,report,synced_at,version
 FROM docs_git_sync WHERE tenant_id=$1 AND space_id=$2`, tenantOf(ctx), space).Scan(&g.RepositoryID, &g.Path, &g.Direction, &g.Winner, &g.Enabled, &g.IncludeRestricted, &g.RestrictedBy, &g.RestrictedAt,
		&g.ownerID, &g.OwnerName, &g.IntervalMinutes, &g.Commit, &g.Status, &g.Error, &report, &g.SyncedAt, &g.Version)
	g.space, g.t = space, tenantOf(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		g.Direction, g.Winner, g.IntervalMinutes, g.Enabled = "push", "docs", 15, true
		g.Report = emptyReport()
		return g, nil
	}
	if err != nil {
		return g, err
	}
	g.Configured = true
	_ = json.Unmarshal(report, &g.Report)
	fixReport(&g.Report)
	return g, nil
}

func emptyReport() GitReport {
	return GitReport{Conflicts: []GitConflict{}, Removed: []string{}, Refused: []string{}}
}

func fixReport(r *GitReport) {
	if r.Conflicts == nil {
		r.Conflicts = []GitConflict{}
	}
	if r.Removed == nil {
		r.Removed = []string{}
	}
	if r.Refused == nil {
		r.Refused = []string{}
	}
}

func (m *Module) getGitSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.importSpace(ctx, m.viewer(r), r.PathValue("space"))
	if err != nil {
		fail(w, err, "Space")
		return
	}
	g, err := m.gitSyncRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Git sync")
		return
	}
	g.Available = m.GitFiles != nil && m.GitCommit != nil
	platform.JSON(w, 200, g.GitSync)
}

func (m *Module) putGitSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, err := m.importSpace(ctx, v, r.PathValue("space"))
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if m.GitFiles == nil || m.GitCommit == nil {
		platform.Error(w, 409, "Git repositories are not available here")
		return
	}
	var in GitSyncInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Path = strings.Trim(strings.TrimSpace(in.Path), "/")
	switch {
	case !uuidPattern.MatchString(in.RepositoryID) || !m.mayCall(r, "GET", "/api/git/repositories/"+in.RepositoryID+"/snapshot"):
		platform.Error(w, 404, "Repository not found")
		return
	case in.Direction != "push" && in.Direction != "pull" && in.Direction != "both":
		platform.Error(w, 400, "direction is push, pull or both")
		return
	case in.Winner != "docs" && in.Winner != "repository":
		platform.Error(w, 400, "winner is docs or repository")
		return
	case in.IntervalMinutes < 5 || in.IntervalMinutes > 1440:
		platform.Error(w, 400, "Sync every 5 to 1440 minutes")
		return
	}
	if in.Path != "" {
		if _, ok := cleanSourcePath(in.Path); !ok || len(in.Path) > 200 {
			platform.Error(w, 400, "The folder is a path inside the repository, such as docs or wiki/team")
			return
		}
	}
	u := platform.CurrentUser(r)
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		cur, err := m.gitSyncRow(ctx, tx, wd.space.ID)
		if err != nil {
			return err
		}
		if cur.Version != in.Version {
			return refuse(409, "Someone changed this space's Git sync meanwhile; reload and try again")
		}
		include, by, at := cur.IncludeRestricted, cur.RestrictedBy, cur.RestrictedAt
		switch {
		case !in.IncludeRestricted:
			include, by, at = false, "", nil
		case cur.IncludeRestricted:
			// Kept as chosen.
		case !v.Admin:
			return refuse(403, "Only instance administrators may publish restricted pages to a repository")
		case in.ConfirmRestricted != wd.space.Key:
			return refuse(400, "Type the space's key to confirm restricted pages go to the repository")
		default:
			now := time.Now()
			include, by, at = true, u.Username, &now
		}
		_, err = tx.Exec(ctx, `INSERT INTO docs_git_sync(space_id,tenant_id,repository_id,path,direction,winner,enabled,include_restricted,restricted_by,restricted_at,owner_id,owner_name,interval_minutes,next_at,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,now(),$12)
 ON CONFLICT(space_id) DO UPDATE SET repository_id=EXCLUDED.repository_id,path=EXCLUDED.path,direction=EXCLUDED.direction,winner=EXCLUDED.winner,enabled=EXCLUDED.enabled,
 include_restricted=EXCLUDED.include_restricted,restricted_by=EXCLUDED.restricted_by,restricted_at=EXCLUDED.restricted_at,owner_id=EXCLUDED.owner_id,owner_name=EXCLUDED.owner_name,
 interval_minutes=EXCLUDED.interval_minutes,next_at=now(),version=docs_git_sync.version+1,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			wd.space.ID, t, in.RepositoryID, in.Path, in.Direction, in.Winner, in.Enabled, include, by, at, u.ID, u.Username, in.IntervalMinutes)
		return err
	})
	if err != nil {
		fail(w, err, "Git sync")
		return
	}
	platform.Audit(m.DB, r, "docs.git.update", wd.space.ID, "success")
	g, err := m.gitSyncRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Git sync")
		return
	}
	g.Available = true
	platform.JSON(w, 200, g.GitSync)
}

// syncNow syncs a space at once; dry=1 only says what a sync would do.
func (m *Module) syncNow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.importSpace(ctx, m.viewer(r), r.PathValue("space"))
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if m.GitFiles == nil || m.GitCommit == nil {
		platform.Error(w, 409, "Git repositories are not available here")
		return
	}
	g, err := m.gitSyncRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Git sync")
		return
	}
	if !g.Configured {
		platform.Error(w, 409, "Set up this space's Git sync first")
		return
	}
	dry := r.URL.Query().Get("dry") == "1"
	report, err := m.syncSpace(ctx, g, dry)
	if err != nil {
		platform.Audit(m.DB, r, "docs.git.sync", wd.space.ID, "failure")
		platform.Error(w, 502, err.Error())
		return
	}
	if !dry {
		platform.Audit(m.DB, r, "docs.git.sync", wd.space.ID, "success")
	}
	platform.JSON(w, 200, report)
}

// gitBatch syncs one space whose sync is due. Claiming it moves its next
// time on, so other Core nodes leave it.
func (m *Module) gitBatch(ctx context.Context) (int, error) {
	if m.GitFiles == nil || m.GitCommit == nil {
		return 0, nil
	}
	var t int64
	var space string
	err := m.DB.QueryRow(ctx, `UPDATE docs_git_sync SET next_at=now()+make_interval(mins=>interval_minutes) WHERE space_id=(SELECT space_id FROM docs_git_sync WHERE enabled AND next_at<=now() ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING tenant_id,space_id::text`).Scan(&t, &space)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	sctx := tenant.With(ctx, tenant.ID(t))
	g, err := m.gitSyncRow(sctx, m.DB, space)
	if err != nil {
		return 1, err
	}
	if _, err := m.syncSpace(sctx, g, false); err != nil && ctx.Err() == nil {
		slog.Warn("docs: Git sync failed", "space", space, "error", err)
	}
	return 1, nil
}

// gitFile is a page as a file of the repository.
type gitFile struct {
	ID    string   `yaml:"id"`
	Title string   `yaml:"title"`
	Tags  []string `yaml:"tags,omitempty"`
}

// pageFile is a page's text as its file holds it.
func pageFile(id, title string, tags []string, body string) []byte {
	fm, _ := yaml.Marshal(gitFile{ID: id, Title: title, Tags: tags})
	return []byte("---\n" + string(fm) + "---\n\n" + body)
}

// readPageFile reads a file back: its front matter and its text.
func readPageFile(b []byte) (gitFile, string) {
	text := strings.TrimPrefix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\ufeff")
	meta, body := splitMeta(text)
	f := gitFile{ID: strings.TrimSpace(meta["id"]), Title: strings.TrimSpace(meta["title"])}
	for _, t := range strings.Split(meta["tags"], ",") {
		if t = strings.TrimSpace(t); t != "" {
			f.Tags = append(f.Tags, t)
		}
	}
	return f, strings.TrimLeft(body, "\n")
}

// restricted says not every signed-in person of the tenant may read a page.
func (w *world) restricted(id string) bool {
	anyone := Viewer{UserID: "\x00anyone", Groups: map[string]bool{}}
	return Evaluate(anyone, "", w.space.Visibility, w.rules, w.chain(id)) < View
}

type pageState struct {
	file        string
	here, repo  string
	title, body string
	tags        []string
	revision    int
}

// syncSpace pulls and pushes as the space's settings say.
func (m *Module) syncSpace(ctx context.Context, g gitSyncRow, dry bool) (GitReport, error) {
	report := emptyReport()
	report.DryRun = dry
	status := func(st string, err error, commit string) {
		if dry {
			return
		}
		msg := ""
		if err != nil {
			msg = cutBytes(err.Error(), 500)
		}
		b, _ := json.Marshal(report)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE docs_git_sync SET status=$3,error=$4,report=$5,synced_at=now(),commit=CASE WHEN $6='' THEN commit ELSE $6 END WHERE tenant_id=$1 AND space_id=$2`, g.t, g.space, st, msg, b, commit)
	}
	owner := &importRow{createdBy: g.ownerID, createdByName: g.OwnerName, space: g.space, t: g.t}
	wd, err := m.importer(ctx, m.DB, owner)
	if err != nil {
		status("error", err, "")
		return report, err
	}
	root := g.Path
	fileOf := func(id string) string { return path.Join(root, wd.path(id)+".md") }
	// The last synced state of every page.
	states := map[string]*pageState{}
	rows, err := m.DB.Query(ctx, `SELECT f.page_id::text,f.file,f.here_hash,f.repo_hash FROM docs_git_files f WHERE f.tenant_id=$1 AND f.space_id=$2`, g.t, g.space)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var id string
		s := &pageState{}
		if rows.Scan(&id, &s.file, &s.here, &s.repo) == nil {
			states[id] = s
		}
	}
	rows.Close()
	current := func(id string) (*pageState, error) {
		s := &pageState{}
		err := m.DB.QueryRow(ctx, `SELECT title,body,tags,revision FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, g.t, id).Scan(&s.title, &s.body, &s.tags, new(int))
		return s, err
	}
	commitShort := ""
	if g.Direction == "pull" || g.Direction == "both" {
		files, skipped, err := m.GitFiles(ctx, g.RepositoryID, root, 1<<20, 5000)
		if err != nil {
			err = fmt.Errorf("The repository could not be read: %w", err)
			status("error", err, "")
			return report, err
		}
		for _, s := range skipped {
			report.Refused = append(report.Refused, s+": larger than 1 MB")
		}
		if m.GitHead != nil {
			if head, err := m.GitHead(ctx, g.RepositoryID); err == nil && len(head) >= 8 {
				commitShort = head[:8]
			}
		}
		byPath := map[string]string{}
		for id := range wd.nodes {
			if n := wd.nodes[id]; !n.Deleted {
				byPath[wd.path(id)] = id
			}
		}
		seen := map[string]bool{}
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if _, ok := cleanSourcePath(name); !ok {
				report.Refused = append(report.Refused, printable(name)+": not a name Docs can read")
				continue
			}
			if strings.ToLower(path.Ext(name)) != ".md" || hiddenPath(name) {
				continue
			}
			data := files[name]
			f, body := readPageFile(data)
			rel := strings.TrimSuffix(name, path.Ext(name))
			id := ""
			if n := wd.nodes[f.ID]; f.ID != "" && n != nil && !n.Deleted {
				id = f.ID
			} else if p, ok := byPath[rel]; ok {
				id = p
			}
			repoHash := hashOf(string(data))
			if id == "" {
				// A new file: a new page under the page above it.
				segs := strings.Split(rel, "/")
				parent := ""
				if len(segs) > 1 {
					parent = byPath[strings.Join(segs[:len(segs)-1], "/")]
					if parent == "" {
						report.Refused = append(report.Refused, name+": no page above it in the space")
						continue
					}
				}
				slug := Slugify(segs[len(segs)-1], 80)
				lvl := wd.spaceLevel()
				if parent != "" {
					lvl = wd.level(parent)
				}
				switch {
				case slug == "" || !slugPattern.MatchString(slug):
					report.Refused = append(report.Refused, name+": its name is not an address Docs can use")
					continue
				case lvl < Edit:
					report.Refused = append(report.Refused, name+": the sync's owner may not add pages there")
					continue
				case wd.slugTaken(parent, slug, ""):
					report.Refused = append(report.Refused, name+": another page has this address")
					continue
				}
				if err := m.checkContent(ctx, nonEmptyTitle(f.Title, segs[len(segs)-1]), body); err != nil {
					report.Refused = append(report.Refused, name+": "+err.Error())
					continue
				}
				report.Created++
				if dry {
					continue
				}
				id, err = m.syncCreate(ctx, g, wd, parent, slug, nonEmptyTitle(f.Title, segs[len(segs)-1]), f.Tags, body, commitShort)
				if err != nil {
					report.Refused = append(report.Refused, name+": "+err.Error())
					continue
				}
				byPath[wd.path(id)] = id
				cur, _ := current(id)
				here := hashOf(string(pageFile(id, cur.title, cur.tags, cur.body)))
				_ = m.saveState(ctx, g, id, name, here, repoHash)
				seen[id] = true
				continue
			}
			seen[id] = true
			// Restricted pages are not synced unless chosen, either way: a
			// file cannot write to a page the repository never received.
			if wd.restricted(id) && !g.IncludeRestricted {
				report.Refused = append(report.Refused, name+": a restricted page, which this sync leaves out")
				continue
			}
			st := states[id]
			cur, err := current(id)
			if err != nil {
				continue
			}
			here := hashOf(string(pageFile(id, cur.title, cur.tags, cur.body)))
			repoChanged := st == nil || st.repo != repoHash
			hereChanged := st != nil && st.here != here
			if !repoChanged {
				continue
			}
			if st == nil && hashOf(string(pageFile(id, cur.title, cur.tags, cur.body))) == repoHash {
				if !dry {
					_ = m.saveState(ctx, g, id, name, here, repoHash)
				}
				continue
			}
			if hereChanged || st == nil {
				report.Conflicts = append(report.Conflicts, GitConflict{Path: wd.path(id), Winner: g.Winner})
				if g.Winner == "docs" {
					continue
				}
			}
			if wd.level(id) < Edit {
				report.Refused = append(report.Refused, name+": the sync's owner may not edit this page")
				continue
			}
			title := nonEmptyTitle(f.Title, cur.title)
			if err := m.checkContent(ctx, title, body); err != nil {
				report.Refused = append(report.Refused, name+": "+err.Error())
				continue
			}
			report.Pulled++
			if dry {
				continue
			}
			if err := m.syncUpdate(ctx, g, id, title, f.Tags, body, commitShort); err != nil {
				report.Refused = append(report.Refused, name+": "+err.Error())
				continue
			}
			cur, _ = current(id)
			_ = m.saveState(ctx, g, id, name, hashOf(string(pageFile(id, cur.title, cur.tags, cur.body))), repoHash)
		}
		for id, st := range states {
			if !seen[id] && st.repo != "" && (g.Direction == "pull" || g.Direction == "both") {
				if n := wd.nodes[id]; n != nil && !n.Deleted && !(wd.restricted(id) && !g.IncludeRestricted) {
					report.Removed = append(report.Removed, wd.path(id)+": removed from the repository; kept here")
				}
			}
		}
		sort.Strings(report.Removed)
	}
	commit := ""
	if g.Direction == "push" || g.Direction == "both" {
		files := map[string][]byte{}
		owned := []string{}
		ownedSet := map[string]bool{}
		hashes := map[string][2]string{}
		ids := make([]string, 0, len(wd.nodes))
		for id := range wd.nodes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			n := wd.nodes[id]
			if n.Deleted || wd.level(id) < View {
				continue
			}
			if wd.restricted(id) && !g.IncludeRestricted {
				report.Restricted++
				continue
			}
			cur, err := current(id)
			if err != nil {
				continue
			}
			body := pageFile(id, cur.title, cur.tags, cur.body)
			name := fileOf(id)
			files[name] = body
			h := hashOf(string(body))
			hashes[id] = [2]string{name, h}
			if st := states[id]; st == nil || st.here != h || st.file != name {
				report.Pushed++
			}
		}
		// Only files this sync wrote before are replaced or removed (a page
		// moved, renamed, restricted or in the trash); other files of the
		// folder are left alone.
		for _, st := range states {
			if !ownedSet[st.file] {
				ownedSet[st.file] = true
				owned = append(owned, st.file)
			}
		}
		for name := range files {
			if !ownedSet[name] {
				ownedSet[name] = true
				owned = append(owned, name)
			}
		}
		sort.Strings(owned)
		if !dry && (report.Pushed > 0 || len(owned) != len(files)) {
			message := fmt.Sprintf("Docs: %d pages of %s", report.Pushed, wd.space.Name)
			c, _, err := m.GitCommit(ctx, g.RepositoryID, owned, files, message, g.OwnerName)
			if err != nil {
				err = fmt.Errorf("The pages could not be pushed: %w", err)
				status("error", err, "")
				return report, err
			}
			commit = c
		}
		if !dry {
			for id, fh := range hashes {
				_ = m.saveState(ctx, g, id, fh[0], fh[1], fh[1])
			}
			// Pages no longer pushed are no longer tracked.
			for id := range states {
				if _, ok := hashes[id]; !ok {
					_, _ = m.DB.Exec(ctx, `DELETE FROM docs_git_files WHERE tenant_id=$1 AND space_id=$2 AND page_id=$3`, g.t, g.space, id)
				}
			}
		}
	}
	st := "synced"
	if len(report.Conflicts) > 0 || len(report.Refused) > 0 {
		st = "attention"
	}
	status(st, nil, commit)
	return report, nil
}

func nonEmptyTitle(t, fallback string) string {
	if t = cleanTitle(t); t != "Untitled" {
		return t
	}
	return cleanTitle(titleFromPath(fallback))
}

func (m *Module) saveState(ctx context.Context, g gitSyncRow, id, file, here, repo string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO docs_git_files(space_id,tenant_id,page_id,file,here_hash,repo_hash) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(space_id,page_id) DO UPDATE SET file=EXCLUDED.file,here_hash=EXCLUDED.here_hash,repo_hash=EXCLUDED.repo_hash`, g.space, g.t, id, file, here, repo)
	return err
}

// syncCreate adds a page read from the repository.
func (m *Module) syncCreate(ctx context.Context, g gitSyncRow, wd *world, parent, slug, title string, tags []string, body, commit string) (string, error) {
	clean, notes := importTags(tags)
	_ = notes
	id := platform.ID()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, g.space); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,tags,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,$4,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id IS NOT DISTINCT FROM $4::uuid AND deleted_at IS NULL),$5,$6,$7,$8,$9,$10,$9,$10)`,
			id, g.t, g.space, parentArg, slug, title, body, clean, g.ownerID, g.OwnerName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,1,'create',$3,$4,$5,$6,$7,$8)`,
			id, g.t, title, slug, body, strings.TrimSpace("From Git "+commit), g.ownerID, g.OwnerName); err != nil {
			return err
		}
		return refreshLinks(ctx, tx, g.t, g.space, id, body)
	})
	if uniqueViolation(err) {
		return "", errors.New(slugTaken)
	}
	if err != nil {
		return "", err
	}
	wd.nodes[id] = &node{ID: id, ParentID: parent, Slug: slug, Title: title}
	wd.reset()
	return id, nil
}

// syncUpdate saves a page's text from the repository as a new version.
func (m *Module) syncUpdate(ctx context.Context, g gitSyncRow, id, title string, tags []string, body, commit string) error {
	clean, _ := importTags(tags)
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var rev int
		var slug string
		if err := tx.QueryRow(ctx, `SELECT revision,slug FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, g.t, id).Scan(&rev, &slug); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET title=$3,body=$4,tags=$5,revision=revision+1,updated_by=$6,updated_by_name=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`, g.t, id, title, body, clean, g.ownerID, g.OwnerName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'edit',$4,$5,$6,$7,$8,$9)`,
			id, g.t, rev+1, title, slug, body, strings.TrimSpace("From Git "+commit), g.ownerID, g.OwnerName); err != nil {
			return err
		}
		return refreshLinks(ctx, tx, g.t, g.space, id, body)
	})
}
