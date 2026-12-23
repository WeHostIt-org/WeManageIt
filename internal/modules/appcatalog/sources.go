package appcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Source is a catalog an administrator added: a directory of a saved Git
// repository, or an https address.
type Source struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	URL          string `json:"url"`
	RepositoryID string `json:"repositoryId"`
	Path         string `json:"path"`
	// PublicKey, when set, refuses the catalog unless its index is signed
	// with it.
	PublicKey    string     `json:"publicKey"`
	AllowPrivate bool       `json:"allowPrivate"`
	Enabled      bool       `json:"enabled"`
	Version      int        `json:"version"`
	Apps         int        `json:"apps"`
	SyncedAt     *time.Time `json:"syncedAt"`
	CheckedAt    *time.Time `json:"checkedAt"`
	Error        string     `json:"error"`
	Revision     string     `json:"revision"`
	// Serial and PublishedAt are the last accepted index's own. An index
	// with a lower serial is refused.
	Serial      int64      `json:"serial"`
	PublishedAt *time.Time `json:"publishedAt"`
	index       string
	Skipped     []appmanifest.Skipped `json:"skipped"`
}

// SourceInput adds or changes a catalog.
type SourceInput struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	URL          string `json:"url"`
	RepositoryID string `json:"repositoryId"`
	Path         string `json:"path"`
	PublicKey    string `json:"publicKey"`
	AllowPrivate bool   `json:"allowPrivate"`
	Enabled      *bool  `json:"enabled"`
	Version      int    `json:"version"`
}

const maxSources = 50

func (m *Module) sources(ctx context.Context, id string) ([]Source, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.name,s.kind,s.url,COALESCE(s.repository_id::text,''),s.path,s.public_key,s.allow_private,s.enabled,s.version,
 (SELECT count(*) FROM appcat_apps a WHERE a.source=s.id::text),s.synced_at,s.checked_at,s.sync_error,s.revision,s.skipped,s.serial,s.published_at,s.index_sha FROM appcat_sources s WHERE $1='' OR s.id::text=$1 ORDER BY s.name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var s Source
		var skipped []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Kind, &s.URL, &s.RepositoryID, &s.Path, &s.PublicKey, &s.AllowPrivate, &s.Enabled, &s.Version, &s.Apps, &s.SyncedAt, &s.CheckedAt, &s.Error, &s.Revision, &skipped, &s.Serial, &s.PublishedAt, &s.index); err != nil {
			return nil, err
		}
		if json.Unmarshal(skipped, &s.Skipped) != nil || s.Skipped == nil {
			s.Skipped = []appmanifest.Skipped{}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	out, err := m.sources(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load the catalogs")
		return
	}
	platform.JSON(w, 200, out)
}

// address checks an address Core fetches for an administrator.
func address(raw string) (*url.URL, error) {
	u, err := appmanifest.WebLink(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Fragment != "" {
		return nil, errors.New("Use an https address without a user name or password")
	}
	return u, nil
}

func (in *SourceInput) validate() error {
	in.Name, in.URL, in.Path, in.PublicKey = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), strings.Trim(strings.TrimSpace(in.Path), "/"), strings.TrimSpace(in.PublicKey)
	if in.Name == "" || !printable(in.Name, 80) {
		return errors.New("Enter a name of up to 80 characters")
	}
	if in.PublicKey != "" {
		if _, err := pluginkit.ParsePublicKeys(in.PublicKey); err != nil {
			return errors.New("The public key looks like ed25519: followed by base64")
		}
	}
	switch in.Kind {
	case "git":
		if !uuidPattern.MatchString(in.RepositoryID) {
			return errors.New("Choose a Git repository")
		}
		if in.Path != "" && !appmanifest.SafePath(in.Path) {
			return errors.New("Enter a directory of the repository, such as catalog")
		}
		in.URL, in.AllowPrivate = "", false
	case "url":
		u, err := address(in.URL)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(u.Path, "/"+appmanifest.IndexFile) || u.RawQuery != "" {
			return errors.New("Enter the address of the catalog's " + appmanifest.IndexFile)
		}
		in.RepositoryID, in.Path = "", ""
	default:
		return errors.New("Choose a Git repository or an address")
	}
	return nil
}

// same says a change of a catalog leaves where it is read from and what it
// is checked with as they were.
const same = `(kind=$3 AND url=$4 AND repository_id IS NOT DISTINCT FROM NULLIF($5,'')::uuid AND path=$6 AND public_key=$7)`

// overHTTPS refuses a repository Git would reach another way.
func (m *Module) overHTTPS(ctx context.Context, repository string) error {
	var at string
	if m.DB.QueryRow(ctx, `SELECT url FROM git_repositories WHERE id=$1`, repository).Scan(&at) != nil {
		return errors.New("That Git repository is no longer there")
	}
	if u, err := url.Parse(at); err != nil || u.Scheme != "https" {
		return errors.New("Catalogs are read over https; choose a repository with an https address")
	}
	return nil
}

func (m *Module) saveSource(w http.ResponseWriter, r *http.Request) {
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	ctx, who := r.Context(), platform.CurrentUser(r).Username
	if in.Kind == "git" {
		if m.GitFiles == nil {
			platform.Error(w, 400, "Git repositories are not available")
			return
		}
		if err := m.overHTTPS(ctx, in.RepositoryID); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	id := r.PathValue("id")
	if id == "" {
		var n int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM appcat_sources`).Scan(&n)
		if n >= maxSources {
			platform.Error(w, 409, fmt.Sprintf("Add at most %d catalogs", maxSources))
			return
		}
		id = platform.ID()
		if _, err := m.DB.Exec(ctx, `INSERT INTO appcat_sources(id,name,kind,url,repository_id,path,public_key,allow_private,enabled,updated_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10)`,
			id, in.Name, in.Kind, in.URL, in.RepositoryID, in.Path, in.PublicKey, in.AllowPrivate, enabled, who); err != nil {
			platform.Error(w, 409, "A catalog with this name exists")
			return
		}
	} else {
		if !uuidPattern.MatchString(id) {
			platform.Error(w, 404, "Catalog not found")
			return
		}
		tag, err := m.DB.Exec(ctx, `UPDATE appcat_sources SET name=$2,kind=$3,url=$4,repository_id=NULLIF($5,'')::uuid,path=$6,public_key=$7,allow_private=$8,enabled=$9,updated_by=$10,updated_at=now(),version=version+1,
 serial=CASE WHEN `+same+` THEN serial ELSE 0 END,published_at=CASE WHEN `+same+` THEN published_at END,index_sha=CASE WHEN `+same+` THEN index_sha ELSE '' END WHERE id=$1 AND version=$11`,
			id, in.Name, in.Kind, in.URL, in.RepositoryID, in.Path, in.PublicKey, in.AllowPrivate, enabled, who, in.Version)
		if err != nil {
			platform.Error(w, 409, "A catalog with this name exists")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This catalog changed or was removed since you opened it")
			return
		}
		// Apps read from another place, or checked with another key, are
		// not signed with this one.
		if _, err := m.DB.Exec(ctx, `UPDATE appcat_apps SET signed=false WHERE source=$1 AND EXISTS(SELECT 1 FROM appcat_sources WHERE id::text=$1 AND index_sha='')`, id); err != nil {
			platform.Error(w, 500, "Could not save the catalog")
			return
		}
	}
	platform.Audit(m.DB, r, "appcatalog.source.save", id, "success")
	if enabled {
		_ = m.sync(ctx, id)
	}
	m.sendSource(w, r, id)
}

func (m *Module) sendSource(w http.ResponseWriter, r *http.Request, id string) {
	list, err := m.sources(r.Context(), id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) removeSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Catalog storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `DELETE FROM appcat_sources WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not remove the catalog")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM appcat_apps WHERE source=$1`, id); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not remove the catalog")
		return
	}
	platform.Audit(m.DB, r, "appcatalog.source.remove", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) syncNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	list, err := m.sources(r.Context(), id)
	if err != nil || len(list) == 0 || !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	outcome := "success"
	if m.sync(r.Context(), id) != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "appcatalog.source.sync", id, outcome)
	m.sendSource(w, r, id)
}

// Run reads every enabled catalog again every six hours. Nothing about
// this instance is sent: each read is a plain download.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM appcat_sources WHERE enabled AND (checked_at IS NULL OR checked_at<now()-interval '6 hours')`)
		ids := []string{}
		if err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
		}
		for _, id := range ids {
			_ = m.sync(ctx, id)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// maxCatalog and maxFiles bound what one catalog may download in all.
const (
	maxCatalog = 32 << 20
	maxFiles   = 4 * appmanifest.MaxApps
)

// follows refuses an index that is older than the last one accepted, or
// that changed under the same serial.
func (s Source) follows(x *appmanifest.Index, sha string) error {
	switch {
	case x.Serial < s.Serial:
		return fmt.Errorf("The catalog's serial is %d, but %d was read before. This is an old copy, or its serial was reset", x.Serial, s.Serial)
	case x.Serial > 0 && x.Serial == s.Serial && s.index != "" && sha != s.index:
		return errors.New("The catalog changed but its serial did not. Write its index again with wmi catalog index")
	}
	return nil
}

// sync reads a catalog and replaces what it offered. A catalog that cannot
// be read, or whose signature does not match, keeps the apps it had.
func (m *Module) sync(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	list, err := m.sources(ctx, id)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("Catalog not found")
	}
	s := list[0]
	var get func(string, int64) ([]byte, error)
	revision, indexed := "", ""
	if s.Kind == "git" {
		if m.GitFiles == nil {
			err = errors.New("Git repositories are not available")
		} else if err = m.overHTTPS(ctx, s.RepositoryID); err == nil {
			var files map[string][]byte
			revision, files, err = m.GitFiles(ctx, s.RepositoryID, s.Path, maxFiles, maxCatalog)
			sum := 0
			for _, b := range files {
				sum += len(b)
			}
			if err == nil && (len(files) > maxFiles || sum > maxCatalog) {
				err = fmt.Errorf("The catalog holds more than %d files or %d MiB", maxFiles, maxCatalog>>20)
			}
			get = func(name string, limit int64) ([]byte, error) {
				b, ok := files[name]
				if !ok {
					return nil, errors.New("The catalog has no file " + name)
				}
				if int64(len(b)) > limit {
					return nil, errors.New(name + " is too large")
				}
				return b, nil
			}
		}
	} else {
		var base *url.URL
		if base, err = address(s.URL); err == nil {
			client, left := m.client(s.AllowPrivate), int64(maxCatalog)
			get = func(name string, limit int64) ([]byte, error) {
				u := *base
				u.Path = path.Join(path.Dir(base.Path), name)
				b, err := fetch(ctx, client, u.String(), min(limit, left))
				left -= int64(len(b))
				return b, err
			}
		}
	}
	var apps []appmanifest.Loaded
	var skipped []appmanifest.Skipped
	var x *appmanifest.Index
	if err == nil {
		x, apps, skipped, err = appmanifest.Load(func(name string, limit int64) ([]byte, error) {
			b, err := get(name, limit)
			if name == appmanifest.IndexFile {
				indexed = appmanifest.Digest(b)
			}
			return b, err
		}, s.PublicKey)
	}
	if err == nil {
		err = s.follows(x, indexed)
	}
	if err != nil {
		msg := err.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE appcat_sources SET checked_at=now(),sync_error=$2 WHERE id=$1`, id, strings.ToValidUTF8(msg, ""))
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Only the definition that was read may store its apps: the catalog
	// may have been changed, or removed, meanwhile.
	raw, _ := json.Marshal(skipped)
	tag, err := tx.Exec(ctx, `UPDATE appcat_sources SET checked_at=now(),synced_at=now(),sync_error='',revision=$3,skipped=$4,serial=$5,published_at=NULLIF($6,'')::timestamptz,index_sha=$7 WHERE id=$1 AND version=$2 AND serial<=$5`,
		id, s.Version, revision, raw, x.Serial, x.Date, indexed)
	if err != nil || tag.RowsAffected() == 0 {
		return errors.Join(errors.New("The catalog changed while it was read"), err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM appcat_apps WHERE source=$1`, id); err != nil {
		return err
	}
	for _, a := range apps {
		if _, err = tx.Exec(ctx, `INSERT INTO appcat_apps(source,app,manifest,signed) VALUES($1,$2,$3,$4)`, id, a.Manifest.ID, string(a.Raw), s.PublicKey != ""); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// client fetches for an administrator: https only, checked against the
// address each connection really uses, so neither a name nor a redirect
// leads into the private network unless the catalog says it may.
func (m *Module) client(allowPrivate bool) *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{DialContext: netguard.GuardedDialer(allowPrivate, 10*time.Second).DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, MaxResponseHeaderBytes: 64 << 10, DisableKeepAlives: false, IdleConnTimeout: 10 * time.Second, MaxIdleConnsPerHost: 2, ForceAttemptHTTP2: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if _, err := address(req.URL.String()); err != nil {
				return errors.New("refused a redirect that is not https")
			}
			return nil
		},
	}
}

func fetch(ctx context.Context, client *http.Client, raw string, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, errors.New("The catalog is larger than 32 MiB")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, netguard.ErrPrivate), errors.Is(err, netguard.ErrMetadata):
			return nil, fmt.Errorf("%s is a private address", req.URL.Hostname())
		case strings.Contains(err.Error(), "refused a redirect"):
			return nil, fmt.Errorf("%s redirects to an address that is not https", req.URL.Hostname())
		}
		return nil, fmt.Errorf("Could not reach %s", req.URL.Hostname())
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered %d for %s", req.URL.Hostname(), resp.StatusCode, path.Base(req.URL.Path))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Could not read from %s", req.URL.Hostname())
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is too large", path.Base(req.URL.Path))
	}
	return b, nil
}

// ImportInput converts a definition of another format: its files' texts,
// or their addresses.
type ImportInput struct {
	Format     string `json:"format"`
	Main       string `json:"main"`
	Compose    string `json:"compose"`
	MainURL    string `json:"mainUrl"`
	ComposeURL string `json:"composeUrl"`
}

// Converted is what an import made of a definition.
type Converted struct {
	Apps    []appmanifest.Imported `json:"apps"`
	Skipped []appmanifest.Skipped  `json:"skipped"`
}

// importDefinition converts and answers; nothing is saved.
func (m *Module) importDefinition(w http.ResponseWriter, r *http.Request) {
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	for _, f := range []struct {
		text *string
		from string
	}{{&in.Main, in.MainURL}, {&in.Compose, in.ComposeURL}} {
		if f.from == "" {
			continue
		}
		u, err := address(f.from)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		b, err := fetch(ctx, m.client(false), u.String(), appmanifest.MaxImport)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		*f.text = string(b)
	}
	apps, skipped, err := appmanifest.Import(in.Format, in.Main, in.Compose)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "appcatalog.import", in.Format, "success")
	platform.JSON(w, 200, Converted{apps, skipped})
}

// CheckResult is a manifest's problems and what it would do.
type CheckResult struct {
	Problems   []appmanifest.Problem   `json:"problems"`
	Manifest   *appmanifest.Manifest   `json:"manifest"`
	Inspection *appmanifest.Inspection `json:"inspection"`
}

func checkText(s string) CheckResult {
	out := CheckResult{Problems: []appmanifest.Problem{}}
	a, err := appmanifest.Parse([]byte(s))
	if err != nil {
		var p appmanifest.Problems
		if errors.As(err, &p) {
			out.Problems = p
		} else {
			out.Problems = append(out.Problems, appmanifest.Problem{Field: "manifest", Message: err.Error()})
		}
		return out
	}
	out.Manifest = a
	if in, err := a.Preview(); err == nil {
		out.Inspection = &in
	}
	return out
}

func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if platform.Decode(w, r, &in) {
		platform.JSON(w, 200, checkText(in.Text))
	}
}

// saveApp adds or replaces an app of this instance's own catalog.
func (m *Module) saveApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text   string `json:"text"`
		Origin string `json:"origin"`
		// Replace allows changing an app that is there already.
		Replace bool `json:"replace"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	res := checkText(in.Text)
	if res.Manifest == nil {
		platform.Error(w, 400, appmanifest.Problems(res.Problems).Error())
		return
	}
	if !printable(in.Origin, 200) {
		platform.Error(w, 400, "The origin is too long")
		return
	}
	query := `INSERT INTO appcat_apps(source,app,manifest,origin,updated_by) VALUES('imported',$1,$2,$3,$4) ON CONFLICT(source,app) DO `
	if in.Replace {
		query += `UPDATE SET manifest=$2,origin=CASE WHEN $3='' THEN appcat_apps.origin ELSE $3 END,updated_by=$4,updated_at=now()`
	} else {
		query += `NOTHING`
	}
	tag, err := m.DB.Exec(r.Context(), query, res.Manifest.ID, in.Text, in.Origin, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the app")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "An app with the id "+res.Manifest.ID+" was added before")
		return
	}
	platform.Audit(m.DB, r, "appcatalog.app.save", res.Manifest.ID, "success")
	platform.JSON(w, 200, map[string]string{"source": ImportedSource, "id": res.Manifest.ID})
}

func (m *Module) removeApp(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("source") != ImportedSource {
		platform.Error(w, 409, "Only apps added here can be removed one by one")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM appcat_apps WHERE source='imported' AND app=$1`, r.PathValue("app"))
	if err != nil {
		platform.Error(w, 500, "Could not remove the app")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "App not found")
		return
	}
	platform.Audit(m.DB, r, "appcatalog.app.remove", r.PathValue("app"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
