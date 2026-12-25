// Package versions shows which WeManageIt version Core and each agent run,
// and whether a newer release is published, from a release feed an
// administrator chooses.
package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/origin"
	"wemanageit/internal/pgmaint"
	"wemanageit/internal/platform"
	"wemanageit/internal/releasekey"
	"wemanageit/internal/version"
)

// schema starts a new installation with the feed of whoever built it
// (internal/origin); without one, update checks wait for an address.
var schema = `CREATE TABLE IF NOT EXISTS version_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),feed text NOT NULL DEFAULT '',
 auto_check boolean NOT NULL DEFAULT false,latest text NOT NULL DEFAULT '',latest_url text NOT NULL DEFAULT '',released_at timestamptz,checked_at timestamptz,
 error text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO version_settings(singleton,feed) VALUES(true,'` + strings.ReplaceAll(origin.Feed(), "'", "''") + `') ON CONFLICT DO NOTHING;
ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS feed_token text NOT NULL DEFAULT '';`

// feedTokenPurpose binds the sealed release feed token to its column.
const feedTokenPurpose = "versions.feed_token"

type Module struct {
	DB *pgxpool.Pool
	// Vault seals the release feed's access token.
	Vault *platform.Vault
	// Client and Now are replaced in tests.
	Client  *http.Client
	Now     func() time.Time
	Current string
	// ImageKey names Core's image in the signed release manifest: the
	// edition's image (internal/edition), "server" when empty.
	ImageKey string

	upgrades
	// ownMu guards ownTried, Core's last request for its own release
	// (OwnRelease).
	ownMu    sync.Mutex
	ownTried time.Time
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
	// Missing names what Core does that this agent's version cannot, for
	// agents behind Core.
	Missing []string `json:"missing"`
}

// agentFeatures are what agents gained, by the release that brought them,
// so the page can say what an older agent lacks.
var agentFeatures = []struct{ Version, Feature string }{
	{"1.18.5", "outage checks from servers"},
	{"1.19.0", "signed tasks"},
	{"1.19.0", "website previews"},
	{"1.20.0", "host metrics and logs"},
}

// missing lists the features an agent of version v lacks.
func missing(v string) []string {
	out := []string{}
	for _, f := range agentFeatures {
		if c, ok := Compare(v, f.Version); ok && c < 0 {
			out = append(out, f.Feature+" ("+f.Version+")")
		}
	}
	return out
}

// Overview is Core's version, the newest release, and each agent's.
type Overview struct {
	Core string `json:"core"`
	// Development is true when Core's version is not a release (dev or
	// 0.0.0-git.*), so no release can be compared with it.
	Development bool `json:"development"`
	// Update is available when the newest release is newer than Core,
	// current when not, unknown for development builds or before a check.
	Update string  `json:"update"`
	Latest Release `json:"latest"`
	Feed   string  `json:"feed"`
	// TokenSet says an access token for the feed is stored; it is never
	// returned.
	TokenSet  bool           `json:"tokenSet"`
	AutoCheck bool           `json:"autoCheck"`
	Version   int            `json:"version"`
	Agents    []AgentVersion `json:"agents"`
	// CoreUpgrade says whether Core can be upgraded from here; Upgrade is its
	// latest in-app upgrade, while running or for an hour after.
	CoreUpgrade Eligibility `json:"coreUpgrade"`
	Upgrade     *Upgrade    `json:"upgrade"`
	// AgentUpgrade says whether agents can be upgraded from here at all:
	// they upgrade to Core's version, from its signed release.
	AgentUpgrade Eligibility `json:"agentUpgrade"`
	// Database is what Core last did to its bundled database container
	// (moving it to the pgvector image), when it did anything.
	Database *pgmaint.SwitchStatus `json:"database"`
	// ValkeyNotice: an in-app upgrade added Valkey, and the Compose file
	// does not have the valkey service yet.
	ValkeyNotice *ValkeyNotice `json:"valkeyNotice"`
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
	if _, err = tx.Exec(ctx, schema+telemetrySchema+supporterSchema+upgradeSchema+ownSchema+valkeyAckSchema); err != nil {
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
	mux.HandleFunc("POST /api/versions/valkey-notice/acknowledge", m.acknowledgeValkey)
	mux.HandleFunc("GET /api/desktop/release", m.desktopRelease)
	mux.HandleFunc("GET /api/desktop/release/file", m.desktopDownload)
	mux.HandleFunc("GET /api/supporter", m.getSupporter)
	mux.HandleFunc("PUT /api/supporter", m.saveSupporter)
	mux.HandleFunc("DELETE /api/supporter", m.removeSupporter)
	mux.HandleFunc("GET /api/telemetry", m.getTelemetry)
	mux.HandleFunc("PUT /api/telemetry", m.saveTelemetry)
	mux.HandleFunc("GET /api/telemetry/preview", m.previewTelemetry)
	mux.HandleFunc("POST /api/telemetry/send", m.sendNow)
	m.registerUpgrades(mux)
}

// parse reads X.Y.Z (with an optional v and pre-release); ok is false for
// development builds.
func parse(v string) ([3]int, bool) { return releasekey.Parse3(v) }

// Development reports whether v is not a release version: dev, empty,
// 0.0.0-git.* (CI builds) or anything else that is not X.Y.Z.
func Development(v string) bool {
	_, ok := parse(v)
	return !ok
}

// Compare orders two versions: -1, 0 or 1, and false when either is a
// development build.
func Compare(a, b string) (int, bool) { return releasekey.Compare(a, b) }

func (m *Module) read(ctx context.Context) (Overview, error) {
	o := Overview{Core: m.Current, Development: Development(m.Current), Agents: []AgentVersion{}}
	err := m.DB.QueryRow(ctx, `SELECT feed,feed_token<>'',auto_check,latest,latest_url,released_at,checked_at,error,version FROM version_settings`).
		Scan(&o.Feed, &o.TokenSet, &o.AutoCheck, &o.Latest.Version, &o.Latest.URL, &o.Latest.ReleasedAt, &o.Latest.CheckedAt, &o.Latest.Error, &o.Version)
	if err != nil {
		return o, err
	}
	o.Update = "unknown"
	if c, ok := Compare(o.Latest.Version, o.Core); ok {
		o.Update = map[bool]string{true: "available", false: "current"}[c > 0]
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,a.version,a.platform,a.last_seen,e.kind,a.container,a.image,a.install FROM agents a JOIN environments e ON e.id=a.id WHERE NOT a.revoked ORDER BY e.name`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AgentVersion
		var kind, container, image, install string
		if err = rows.Scan(&a.ID, &a.Name, &a.Version, &a.Platform, &a.LastSeen, &kind, &container, &image, &install); err != nil {
			return o, err
		}
		a.Status, a.Missing = "unknown", []string{}
		if c, ok := Compare(a.Version, o.Core); ok {
			a.Status = map[int]string{-1: "behind", 0: "current", 1: "ahead"}[c]
			if c < 0 {
				a.Missing = missing(a.Version)
			}
		}
		a.Upgrade = agentEligibility(kind, container, image, install)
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
	o.AgentUpgrade = m.agentsReady(r.Context(), o)
	o.Database, _ = pgmaint.Status(r.Context(), m.DB, m.socket(), m.DB.Config().ConnConfig.Host)
	if o.ValkeyNotice = m.valkeyNotice(r.Context()); o.ValkeyNotice != nil {
		if o.ValkeyNotice.AcknowledgedUntil, err = m.valkeyAcknowledged(r.Context(), platform.CurrentUser(r).ID); err != nil {
			platform.Error(w, 500, "Could not load versions")
			return
		}
	}
	if err = m.recentUpgrades(r.Context(), &o); err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	platform.JSON(w, 200, o)
}

// agentsReady says whether agents can be upgraded from here: they upgrade
// to Core's version, by the digest its signed release names, which Core
// reads from the release feed.
func (m *Module) agentsReady(ctx context.Context, o Overview) Eligibility {
	switch {
	case o.Development:
		return Eligibility{Reason: "Core is a development build, which has no signed release for agents; upgrade them where they are deployed"}
	case o.Update == "available":
		return Eligibility{Reason: "Upgrade Core to " + o.Latest.Version + " first; agents then upgrade to Core's version"}
	}
	if _, err := m.signedImage(ctx, "agent", m.Current); err != nil {
		if o.Latest.Error != "" || o.Latest.Version == "" {
			return Eligibility{Reason: "Agents upgrade to the signed release for Core's version (" + m.Current + "), which Core reads from the release feed. Fix the release feed and check again, or upgrade the agents by hand"}
		}
		return Eligibility{Reason: err.Error()}
	}
	return Eligibility{Eligible: true}
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Feed      string `json:"feed"`
		AutoCheck bool   `json:"autoCheck"`
		Version   int    `json:"version"`
		// Token replaces the feed's access token when set; ClearToken
		// removes it. It is sealed and never shown again.
		Token      string `json:"token"`
		ClearToken bool   `json:"clearToken"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Feed, in.Token = strings.TrimSpace(in.Feed), strings.TrimSpace(in.Token)
	u, err := url.Parse(in.Feed)
	if in.Feed != "" && (err != nil || u.Scheme != "https" || u.Host == "" || len(in.Feed) > 2048) {
		platform.Error(w, 400, "The release feed must be an https URL")
		return
	}
	if len(in.Token) > 1024 || strings.ContainsFunc(in.Token, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		platform.Error(w, 400, "The access token must be one line of at most 1024 characters")
		return
	}
	var oldFeed string
	var hadToken bool
	if err = m.DB.QueryRow(r.Context(), `SELECT feed,feed_token<>'' FROM version_settings`).Scan(&oldFeed, &hadToken); err != nil {
		platform.Error(w, 500, "Could not save version settings")
		return
	}
	// A token goes only to the host it was given for: moving the feed to
	// another host without a new token forgets it.
	sealed, setToken := "", in.ClearToken || in.Token != ""
	if old, _ := url.Parse(oldFeed); !setToken && hadToken && (old == nil || u == nil || !strings.EqualFold(old.Host, u.Host)) {
		setToken = true
	}
	if in.Token != "" && !in.ClearToken {
		if m.Vault == nil {
			platform.Error(w, 500, "Core cannot store secrets")
			return
		}
		sealed = m.Vault.SealFor(feedTokenPurpose, "release-feed", in.Token)
	}
	// What another feed said, and its signed manifest, no longer apply.
	tag, err := m.DB.Exec(r.Context(), `UPDATE version_settings SET feed=$1,auto_check=$2 AND $1<>'',auto_check_set=true,version=version+1,
 feed_token=CASE WHEN $4 THEN $5 ELSE feed_token END,
 latest=CASE WHEN feed=$1 THEN latest ELSE '' END,latest_url=CASE WHEN feed=$1 THEN latest_url ELSE '' END,
 released_at=CASE WHEN feed=$1 THEN released_at END,checked_at=CASE WHEN feed=$1 THEN checked_at END,
 error=CASE WHEN feed=$1 THEN error ELSE '' END,manifest=CASE WHEN feed=$1 THEN manifest ELSE '' END,
 manifest_signature=CASE WHEN feed=$1 THEN manifest_signature ELSE '' END
 WHERE version=$3`, in.Feed, in.AutoCheck, in.Version, setToken, sealed)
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
	// A feed that fails is the check's result, recorded in latest.error,
	// not a failure of Core: answer with the overview. A 502 here would
	// also be swapped for an HTML page by many reverse proxies, which the
	// browser cannot read.
	var feedErr *FeedError
	if err := m.Check(r.Context()); errors.Is(err, errNoFeed) {
		platform.Error(w, 400, err.Error())
		return
	} else if err != nil && !errors.As(err, &feedErr) {
		platform.Error(w, 500, "Could not check for a new release")
		return
	}
	m.overview(w, r)
}

// FeedError is a release feed that did not answer with a release; Check
// records its message in latest.error.
type FeedError struct{ Message string }

func (e *FeedError) Error() string { return e.Message }

func feedError(format string, args ...any) error {
	return &FeedError{fmt.Sprintf(format, args...)}
}

var errNoFeed = errors.New("Set a release feed first")

// Check asks the release feed for the newest release and keeps it. The
// feed answers like GitLab's or GitHub's latest-release API. Nothing
// about this installation is sent.
func (m *Module) Check(ctx context.Context) error {
	var feed, sealed string
	if err := m.DB.QueryRow(ctx, `SELECT feed,feed_token FROM version_settings`).Scan(&feed, &sealed); err != nil {
		return err
	}
	if feed == "" {
		return errNoFeed
	}
	token, err := m.feedToken(sealed)
	var release Release
	if err == nil {
		release, err = m.fetch(ctx, feed, token)
	}
	if err != nil {
		if _, dbErr := m.DB.Exec(ctx, `UPDATE version_settings SET checked_at=$1,error=$2`, m.now(), err.Error()); dbErr != nil {
			return dbErr
		}
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE version_settings SET latest=$1,latest_url=$2,released_at=$3,checked_at=$4,error='',manifest=$5,manifest_signature=$6`,
		release.Version, release.URL, release.ReleasedAt, m.now(), release.manifest, release.signature)
	return err
}

// feedToken opens the release feed's sealed access token ("" when none).
func (m *Module) feedToken(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if m.Vault == nil {
		return "", feedError("Core cannot open the release feed's access token")
	}
	token, _, err := m.Vault.OpenFor(feedTokenPurpose, "release-feed", sealed)
	if err != nil {
		return "", feedError("The release feed's access token cannot be opened with this master key; enter it again")
	}
	return token, nil
}

// fetch asks the feed for its latest release. token, when set, is sent as a
// bearer token, which GitLab (personal, project or group access tokens) and
// GitHub both accept; Go drops it on a redirect to another host. Every
// failure is a FeedError that says what came back.
func (m *Module) fetch(ctx context.Context, feed, token string) (Release, error) {
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", feed, nil)
	if err != nil {
		return Release{}, feedError("The release feed's address cannot be used: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return Release{}, feedError("The release feed at %s did not answer", req.URL.Host)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Release{}, feedError("The release feed's answer could not be read (HTTP %d)", res.StatusCode)
	}
	// Where the answer came from, without any query, when the feed
	// redirected (a sign-in page, usually).
	via := ""
	if final := res.Request.URL; final.String() != req.URL.String() {
		via = " after redirecting to " + final.Scheme + "://" + final.Host + final.Path
	}
	contentType := res.Header.Get("Content-Type")
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	isJSON := json.Valid(raw)
	if res.StatusCode != 200 {
		msg := fmt.Sprintf("The release feed answered HTTP %d%s", res.StatusCode, via)
		// GitLab and GitHub say why in JSON: {"message": "404 Project Not Found"}.
		var reply struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if isJSON && json.Unmarshal(raw, &reply) == nil {
			if why := firstLine(reply.Message + reply.Error); why != "" {
				msg += " (" + why + ")"
			}
		}
		switch {
		case res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode == 404:
			if token == "" {
				msg += ". A private project's feed needs an access token with read_api scope; add one, or use a public feed"
			} else {
				msg += ". Check that the access token is valid and can read the project's releases"
			}
		}
		return Release{}, &FeedError{msg}
	}
	switch {
	case len(strings.TrimSpace(string(raw))) == 0:
		return Release{}, feedError("The release feed returned an empty answer (HTTP 200%s)", via)
	case !isJSON:
		msg := fmt.Sprintf("The release feed didn't return JSON (HTTP 200, %s%s)", orUnknown(contentType), via)
		if via != "" || strings.Contains(contentType, "html") {
			msg += "; it may need an access token, or not be a release API"
		}
		return Release{}, &FeedError{msg}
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
	if err = json.Unmarshal(raw, &body); err != nil || body.TagName == "" {
		return Release{}, feedError("The release feed's JSON is not one release with a tag_name; use a latest-release API such as GitLab's …/releases/permalink/latest or GitHub's …/releases/latest")
	}
	v := strings.TrimPrefix(body.TagName, "v")
	if _, ok := parse(v); !ok {
		return Release{}, feedError("The release feed's latest tag is not a version: %s", firstLine(body.TagName))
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

// firstLine shortens text from a feed to one line of at most 200 bytes.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "") + "…"
	}
	return s
}

func orUnknown(contentType string) string {
	if contentType == "" {
		return "no content type"
	}
	return contentType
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
			if err := m.Check(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Release check failed", "error", err)
			}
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
