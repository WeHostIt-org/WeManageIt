// Package versions shows which WeManageIt version Core and each agent run,
// and whether a newer release is published, from a release feed an
// administrator chooses.
package versions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// DefaultFeed is the project's latest-release API.
const DefaultFeed = "https://git.wehostit.org/api/v4/projects/wehostit_staff%2FWeManageIt/releases/permalink/latest"

const schema = `CREATE TABLE IF NOT EXISTS version_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),feed text NOT NULL DEFAULT '',
 auto_check boolean NOT NULL DEFAULT false,latest text NOT NULL DEFAULT '',latest_url text NOT NULL DEFAULT '',released_at timestamptz,checked_at timestamptz,
 error text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO version_settings(singleton,feed) VALUES(true,'` + DefaultFeed + `') ON CONFLICT DO NOTHING;`

type Module struct {
	DB *pgxpool.Pool
	// Client and Now are replaced in tests.
	Client  *http.Client
	Now     func() time.Time
	Current string

	upgrades
}

// Release is the newest published release and when it was checked.
type Release struct {
	Version    string     `json:"version"`
	URL        string     `json:"url"`
	ReleasedAt *time.Time `json:"releasedAt"`
	CheckedAt  *time.Time `json:"checkedAt"`
	Error      string     `json:"error"`
	// manifest and signature are the signed image digests from the release
	// description (see manifest.go), base64.
	manifest, signature string
}

// AgentVersion is the version an agent last reported.
type AgentVersion struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Version  string    `json:"version"`
	Platform string    `json:"platform"`
	LastSeen time.Time `json:"lastSeen"`
	// Upgrade says whether it can be upgraded from Core; LastUpgrade is its
	// latest in-app upgrade, while running or for an hour after.
	Upgrade     Eligibility `json:"upgrade"`
	LastUpgrade *Upgrade    `json:"lastUpgrade"`
	// Status is current, behind (older than Core), ahead (newer than
	// Core), unknown (development build or not reported).
	Status string `json:"status"`
}

// Overview is Core's version, the newest release, and each agent's.
type Overview struct {
	Core string `json:"core"`
	// Update is available when the newest release is newer than Core,
	// current when not, unknown for development builds or before a check.
	Update    string         `json:"update"`
	Latest    Release        `json:"latest"`
	Feed      string         `json:"feed"`
	AutoCheck bool           `json:"autoCheck"`
	Version   int            `json:"version"`
	Agents    []AgentVersion `json:"agents"`
	// CoreUpgrade says whether Core can be upgraded from here; Upgrade is its
	// latest in-app upgrade, while running or for an hour after.
	CoreUpgrade Eligibility `json:"coreUpgrade"`
	Upgrade     *Upgrade    `json:"upgrade"`
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.versions.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+telemetrySchema+upgradeSchema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Current: version.Version}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/versions", m.overview)
	mux.HandleFunc("PUT /api/versions/settings", m.save)
	mux.HandleFunc("POST /api/versions/check", m.checkNow)
	mux.HandleFunc("GET /api/telemetry", m.getTelemetry)
	mux.HandleFunc("PUT /api/telemetry", m.saveTelemetry)
	mux.HandleFunc("GET /api/telemetry/preview", m.previewTelemetry)
	mux.HandleFunc("POST /api/telemetry/send", m.sendNow)
	m.registerUpgrades(mux)
}

// parse reads X.Y.Z (with an optional v and pre-release); ok is false for
// development builds.
func parse(v string) ([3]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		if strings.HasPrefix(v, "0.0.0-git") {
			return [3]int{}, false
		}
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// Compare orders two versions: -1, 0 or 1, and false when either is a
// development build.
func Compare(a, b string) (int, bool) {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := range 3 {
		if x[i] != y[i] {
			if x[i] < y[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func (m *Module) read(ctx context.Context) (Overview, error) {
	o := Overview{Core: m.Current, Agents: []AgentVersion{}}
	err := m.DB.QueryRow(ctx, `SELECT feed,auto_check,latest,latest_url,released_at,checked_at,error,version FROM version_settings`).
		Scan(&o.Feed, &o.AutoCheck, &o.Latest.Version, &o.Latest.URL, &o.Latest.ReleasedAt, &o.Latest.CheckedAt, &o.Latest.Error, &o.Version)
	if err != nil {
		return o, err
	}
	o.Update = "unknown"
	if c, ok := Compare(o.Latest.Version, o.Core); ok {
		o.Update = map[bool]string{true: "available", false: "current"}[c > 0]
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,a.version,a.platform,a.last_seen,e.kind,a.container,a.image FROM agents a JOIN environments e ON e.id=a.id WHERE NOT a.revoked ORDER BY e.name`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AgentVersion
		var kind, container, image string
		if err = rows.Scan(&a.ID, &a.Name, &a.Version, &a.Platform, &a.LastSeen, &kind, &container, &image); err != nil {
			return o, err
		}
		a.Status = "unknown"
		if c, ok := Compare(a.Version, o.Core); ok {
			a.Status = map[int]string{-1: "behind", 0: "current", 1: "ahead"}[c]
		}
		a.Upgrade = agentEligibility(kind, container, image)
		o.Agents = append(o.Agents, a)
	}
	return o, rows.Err()
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	o, err := m.read(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	o.CoreUpgrade, _ = m.coreEligibility(r.Context(), false)
	if err = m.recentUpgrades(r.Context(), &o); err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Feed      string `json:"feed"`
		AutoCheck bool   `json:"autoCheck"`
		Version   int    `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Feed = strings.TrimSpace(in.Feed)
	if u, err := url.Parse(in.Feed); in.Feed != "" && (err != nil || u.Scheme != "https" || u.Host == "" || len(in.Feed) > 2048) {
		platform.Error(w, 400, "The release feed must be an https URL")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE version_settings SET feed=$1,auto_check=$2 AND $1<>'',auto_check_set=true,version=version+1 WHERE version=$3`, in.Feed, in.AutoCheck, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save version settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "versions.settings", "versions", "success")
	m.overview(w, r)
}

func (m *Module) checkNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := m.Check(r.Context()); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.overview(w, r)
}

// Check asks the release feed for the newest release and keeps it. The
// feed answers like GitLab's or GitHub's latest-release API. Nothing
// about this installation is sent.
func (m *Module) Check(ctx context.Context) error {
	var feed string
	if err := m.DB.QueryRow(ctx, `SELECT feed FROM version_settings`).Scan(&feed); err != nil {
		return err
	}
	if feed == "" {
		return errors.New("Set a release feed first")
	}
	release, err := m.fetch(ctx, feed)
	message := ""
	if err != nil {
		message = err.Error()
		_, _ = m.DB.Exec(ctx, `UPDATE version_settings SET checked_at=$1,error=$2`, m.now(), message)
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE version_settings SET latest=$1,latest_url=$2,released_at=$3,checked_at=$4,error='',manifest=$5,manifest_signature=$6`,
		release.Version, release.URL, release.ReleasedAt, m.now(), release.manifest, release.signature)
	return err
}

func (m *Module) fetch(ctx context.Context, feed string) (Release, error) {
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", feed, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := client.Do(req)
	if err != nil {
		return Release{}, errors.New("The release feed did not answer")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return Release{}, errors.New("The release feed answered HTTP " + strconv.Itoa(res.StatusCode))
	}
	var body struct {
		TagName     string     `json:"tag_name"`
		ReleasedAt  *time.Time `json:"released_at"`
		PublishedAt *time.Time `json:"published_at"`
		HTMLURL     string     `json:"html_url"`
		// The release notes: description on GitLab, body on GitHub.
		Description string `json:"description"`
		Body        string `json:"body"`
		Links       struct {
			Self string `json:"self"`
		} `json:"_links"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return Release{}, errors.New("The release feed answered in a form WeManageIt does not read")
	}
	v := strings.TrimPrefix(body.TagName, "v")
	if _, ok := parse(v); !ok {
		return Release{}, errors.New("The release feed's latest tag is not a version: " + body.TagName)
	}
	r := Release{Version: v, URL: body.Links.Self, ReleasedAt: body.ReleasedAt}
	r.manifest, r.signature = extractManifest(body.Description + "\n" + body.Body)
	if r.URL == "" {
		r.URL = body.HTMLURL
	}
	if r.ReleasedAt == nil {
		r.ReleasedAt = body.PublishedAt
	}
	return r, nil
}

// Run checks the feed daily when automatic checks are on, and sends
// telemetry weekly when it is on.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		var auto bool
		var checked *time.Time
		if m.DB.QueryRow(ctx, `SELECT auto_check,checked_at FROM version_settings`).Scan(&auto, &checked) == nil && auto && (checked == nil || m.now().Sub(*checked) > 24*time.Hour) {
			_ = m.Check(ctx)
		}
		// Weekly, when an administrator turned telemetry on.
		_ = m.SendTelemetry(ctx, false)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
