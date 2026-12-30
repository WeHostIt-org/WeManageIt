package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// The official catalog is published by the wemanageit-plugins repository's
// CI and signed with its key. Its address is the build's
// (internal/origin) or WMI_OFFICIAL_CATALOG_URL; without either, a new
// installation has no official catalog. It is read without a token; a token
// can be set for a private mirror. It has three channels: v3 lists every version,
// and this Core offers the newest one of each plugin it can run; v2 is
// frozen for WeManageIt 1.15 to 1.35, which refuse an index over their
// limit (4 MiB up to 1.24), so they keep the catalog as it was and are
// asked to update to see newer plugins; stable lists only plugin API 1
// versions, for WeManageIt before plugin API 2.
const (
	OfficialID   = "00000000-0000-4000-8000-000000000001"
	OfficialName = "WeManageIt"
	// DefaultOfficialKey lists the official catalog's public keys; the
	// private key signs it in wemanageit-plugins CI. To rotate, a release
	// adds the next key here, CI then signs with it, and a later release
	// drops the old key and lists it in RevokedKeys. WMI_OFFICIAL_CATALOG_KEY
	// replaces the list (keys separated by commas).
	DefaultOfficialKey = "ed25519:8anMiKOI6s+RlqRWDL89ZpilqjvYxOaHH7k5jiTXHVI="
	// OfficialChannel is the channel this Core reads: an index read from an
	// address that ends in it and names another channel is refused.
	OfficialChannel = "v3"
	// frozenChannel is the official catalog's earlier channel, which this
	// Core reads only while a v3 address beside it has no index yet.
	frozenChannel = "v2"
)

// RevokedKeys are catalog keys never trusted again, whichever catalog or
// WMI_OFFICIAL_CATALOG_KEY lists them: retired or leaked publisher keys.
var RevokedKeys = []string{}

// legacyUntil ends the transition for indexes without a channel, serial
// and expiry: until then they are accepted with a warning, after it they
// are refused. A catalog that has published a serial never goes back.
var legacyUntil = time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)

// Token types say how a catalog's read token is sent: GitLab deploy
// tokens, GitLab personal, project or group access tokens, or a bearer
// token.
var tokenHeaders = map[string]string{"deploy": "Deploy-Token", "private": "PRIVATE-TOKEN", "bearer": "Authorization"}

// refreshAfter is how old any catalog may get before Core reads it again
// (RunCatalogs), and retryAfter how soon it tries again after a failure.
const refreshAfter, retryAfter = 6 * time.Hour, time.Hour

// Catalog is a signed catalog: the official one, or one an administrator
// added. Its read token is never returned; TokenSaved says one is saved.
type Catalog struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	URL        string     `json:"url"`
	PublicKey  string     `json:"publicKey"`
	Tier       string     `json:"tier"`
	Official   bool       `json:"official"`
	TokenSaved bool       `json:"tokenSaved"`
	TokenType  string     `json:"tokenType"`
	FetchedAt  *time.Time `json:"fetchedAt"`
	Error      string     `json:"error"`
	Plugins    int        `json:"plugins"`
	// Channel and Serial are the newest index this installation accepted
	// from the catalog: an older serial or another channel is refused.
	// Expires is when the index it holds stops being offered.
	Channel string     `json:"channel"`
	Serial  int64      `json:"serial"`
	Expires *time.Time `json:"expires"`
	index   *pluginkit.Index
	token   string
}

// CatalogInput adds a catalog: its index address, the publisher's public
// key, whether it is the organization's own (private) or not, and an
// optional read token.
type CatalogInput struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	Tier      string `json:"tier"`
	Token     string `json:"token"`
	TokenType string `json:"tokenType"`
}

// TokenInput sets or clears a catalog's read token.
type TokenInput struct {
	Token     string `json:"token"`
	TokenType string `json:"tokenType"`
}

// Offer is a plugin version that can be installed: the manifest to review
// and the digest the installation must match.
type Offer struct {
	Manifest   pluginkit.Manifest `json:"manifest"`
	Digest     string             `json:"digest"`
	Tier       string             `json:"tier"`
	Source     string             `json:"source"`
	SourceName string             `json:"sourceName"`
	Size       int                `json:"size"`
	// Operations are the WeManageIt operations the plugin asks for.
	Operations []Operation `json:"operations"`
	// Retired says why the catalog no longer offers the plugin for new
	// installs (such as "Built into Core"), and RetiredNote what to do
	// instead. A retired plugin is listed only while it is installed; it
	// can be updated and uninstalled, not installed anew.
	Retired     string `json:"retired,omitempty"`
	RetiredNote string `json:"retiredNote,omitempty"`
	entry       *pluginkit.Entry
	catalogURL  string
}

// maxRetired and maxRetiredNote cap what a catalog says about a retired
// plugin, as shown on the Marketplace.
const maxRetired, maxRetiredNote = 40, 300

// clip shortens s to at most n characters.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// retirement is why a catalog retired a plugin and what to do instead,
// from any of its entries (publishers mark them all).
func retirement(entries []pluginkit.Entry, id string) (string, string) {
	for _, e := range entries {
		if e.Manifest.ID == id && strings.TrimSpace(e.Retired) != "" {
			return clip(e.Retired, maxRetired), clip(e.RetiredNote, maxRetiredNote)
		}
	}
	return "", ""
}

// Market is the Marketplace page: what can be installed, what is, the
// catalogs and anything they could not offer.
type Market struct {
	Offers    []Offer     `json:"offers"`
	Installed []Installed `json:"installed"`
	Catalogs  []Catalog   `json:"catalogs"`
	Notes     []string    `json:"notes"`
	// Categories are the shelves, with labels, definitions and rail
	// headings; a plugin whose category is not listed is shelved as other.
	Categories []pluginkit.Category `json:"categories"`
}

// ensureOfficial keeps the official catalog's row in step with this
// build's address and keys, dropping an index verified with other ones.
// The serial it reached is kept across a key rotation, but not when the
// address changes.
func (m *Module) ensureOfficial(ctx context.Context) error {
	// A demo's database is read-only (internal/demo): what is there stays.
	if platform.DatabaseReadOnly(ctx) {
		return nil
	}
	if m.OfficialURL == "" {
		// No address is known: one saved by an earlier version stays.
		return nil
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO plugin_catalogs(id,name,url,public_key,tier,official) VALUES($1,$2,$3,$4,'official',true)
	 ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url,public_key=EXCLUDED.public_key,
	  serial=CASE WHEN plugin_catalogs.url=EXCLUDED.url THEN plugin_catalogs.serial ELSE 0 END,
	  channel=CASE WHEN plugin_catalogs.url=EXCLUDED.url THEN plugin_catalogs.channel ELSE '' END,
	  index_json=CASE WHEN plugin_catalogs.url=EXCLUDED.url AND plugin_catalogs.public_key=EXCLUDED.public_key THEN plugin_catalogs.index_json END,
	  fetched_at=CASE WHEN plugin_catalogs.url=EXCLUDED.url AND plugin_catalogs.public_key=EXCLUDED.public_key THEN plugin_catalogs.fetched_at END,
	  last_error=CASE WHEN plugin_catalogs.url=EXCLUDED.url AND plugin_catalogs.public_key=EXCLUDED.public_key THEN plugin_catalogs.last_error ELSE '' END`,
		OfficialID, OfficialName, m.OfficialURL, m.OfficialKey)
	return err
}

func (m *Module) catalogs(ctx context.Context) ([]Catalog, error) {
	if err := m.ensureOfficial(ctx); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,public_key,tier,official,token,token_type,index_json,fetched_at,last_error,serial,channel FROM plugin_catalogs ORDER BY official DESC,created_at,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Catalog{}
	for rows.Next() {
		var c Catalog
		var index []byte
		var sealed string
		if err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.PublicKey, &c.Tier, &c.Official, &sealed, &c.TokenType, &index, &c.FetchedAt, &c.Error, &c.Serial, &c.Channel); err != nil {
			return nil, err
		}
		if sealed != "" {
			if c.token, err = m.Vault.Open(sealed); err != nil {
				return nil, errors.New("A catalog's token could not be decrypted")
			}
			c.TokenSaved = true
		}
		if index != nil {
			c.index = &pluginkit.Index{}
			if json.Unmarshal(index, c.index) != nil {
				c.index = nil
			} else {
				c.Plugins = len(c.index.Plugins)
				if !c.index.Expires.IsZero() {
					c.Expires = &c.index.Expires
				}
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) catalog(ctx context.Context, id string) (Catalog, error) {
	cats, err := m.catalogs(ctx)
	if err != nil {
		return Catalog{}, err
	}
	for _, c := range cats {
		if c.ID == id {
			return c, nil
		}
	}
	return Catalog{}, errNoCatalog
}

var errNoCatalog = errors.New("Catalog not found")

// Offers lists the newest version of each plugin. The official catalog
// comes first and keeps its plugins' IDs; between other catalogs, the one
// added first keeps an ID.
func (m *Module) Offers(ctx context.Context) ([]Offer, []Catalog, []string, error) {
	notes := []string{}
	cats, err := m.catalogs(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	out := []Offer{}
	owner := map[string]string{}
	if len(cats) == 0 || !cats[0].Official {
		notes = append(notes, "Official plugins are not available: this WeManageIt build names no official catalog. Set WMI_OFFICIAL_CATALOG_URL.")
	}
	for _, c := range cats {
		if c.index == nil {
			if c.Official {
				notes = append(notes, officialNote(c))
			}
			continue
		}
		for _, s := range c.index.Skipped {
			notes = append(notes, fmt.Sprintf("%s offers %s; update WeManageIt to install it.", c.Name, s))
		}
		// An expired index still reserves its plugins' IDs, but offers
		// nothing: it may be an old copy kept from its publisher's fixes.
		expired := !c.index.Legacy() && !now().Before(c.index.Expires)
		switch {
		case expired:
			notes = append(notes, fmt.Sprintf("%s's index expired on %s, so its plugins are not offered. Refresh it under Catalogs; if that fails, its publisher must publish it again.", c.Name, c.index.Expires.UTC().Format(time.DateOnly)))
		case c.index.Legacy():
			notes = append(notes, fmt.Sprintf("%s's index has no serial or expiry, so WeManageIt cannot tell whether it is current. Ask its publisher to publish it again; from %s such indexes are refused.", c.Name, legacyUntil.Format(time.DateOnly)))
		}
		newest := map[string]*pluginkit.Entry{}
		for i := range c.index.Plugins {
			e := &c.index.Plugins[i]
			if cur, ok := newest[e.Manifest.ID]; !ok || pluginkit.CompareVersions(e.Manifest.Version, cur.Manifest.Version) > 0 {
				newest[e.Manifest.ID] = e
			}
		}
		for id, e := range newest {
			if o, taken := owner[id]; taken && o != c.ID {
				notes = append(notes, fmt.Sprintf("%s offers %s, which %s already provides; it is not shown.", c.Name, id, sourceLabel(o, cats)))
				continue
			}
			owner[id] = c.ID
			if expired {
				continue
			}
			o := Offer{Manifest: e.Manifest, Digest: e.Manifest.Digest(), Tier: c.Tier, Source: c.ID, SourceName: c.Name, Size: e.Size, Operations: m.describe(e.Manifest.Operations()), entry: e, catalogURL: c.URL}
			o.Retired, o.RetiredNote = retirement(c.index.Plugins, id)
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Manifest.Name) < strings.ToLower(out[j].Manifest.Name)
	})
	return out, cats, notes, nil
}

// officialNote explains why official plugins are missing.
func officialNote(c Catalog) string {
	switch {
	case c.PublicKey == "":
		return "Official plugins are not available: this WeManageIt build has no official catalog key. Set WMI_OFFICIAL_CATALOG_KEY."
	case c.Error != "":
		return "Official plugins could not be loaded: " + c.Error + ". Refresh the WeManageIt catalog under Catalogs to try again."
	}
	return "Official plugins have not been loaded yet. Refresh the WeManageIt catalog under Catalogs."
}

func sourceLabel(source string, cats []Catalog) string {
	for _, c := range cats {
		if c.ID == source {
			return c.Name
		}
	}
	return "another catalog"
}

func (m *Module) marketplace(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// RunCatalogs reads every catalog in the background. The official one is
	// also fetched here when it is stale or has never been tried, so a new
	// installation lists plugins the first time the page opens; a failure is
	// recorded and shown, and Refresh tries again.
	if c, err := m.catalog(r.Context(), OfficialID); err == nil && c.PublicKey != "" &&
		((c.FetchedAt == nil && c.Error == "") || (c.FetchedAt != nil && time.Since(*c.FetchedAt) > refreshAfter)) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		_ = m.refresh(ctx, c)
		cancel()
	}
	offers, cats, notes, err := m.Offers(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Marketplace: "+err.Error())
		return
	}
	installed, err := m.Plugins(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load plugins")
		return
	}
	platform.JSON(w, 200, Market{Offers: listedOffers(offers, installed), Installed: installed, Catalogs: cats, Notes: notes, Categories: pluginkit.CategoryList})
}

// listedOffers leaves out retired plugins that are not installed: nothing
// is left to manage, and they cannot be installed anew.
func listedOffers(offers []Offer, installed []Installed) []Offer {
	out := make([]Offer, 0, len(offers))
	for _, o := range offers {
		if o.Retired == "" || slices.ContainsFunc(installed, func(i Installed) bool { return i.ID == o.Manifest.ID }) {
			out = append(out, o)
		}
	}
	return out
}

func (m *Module) listCatalogs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.catalogs(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load catalogs")
		return
	}
	platform.JSON(w, 200, out)
}

// checkURL allows https, or http to this machine for testing.
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && pluginkit.Loopback(raw))) {
		return nil, errors.New("Use an https address, such as https://plugins.example.com/index.json")
	}
	return u, nil
}

// access is how a catalog is read: its address and read token. The token
// is only sent to the catalog's own host.
type access struct {
	url, token, tokenType string
}

// redirect follows a catalog's redirects only to addresses checkURL
// allows, and drops the read token when one leaves the host it was sent
// to: Go keeps custom headers such as Deploy-Token on every hop.
func redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if _, err := checkURL(req.URL.String()); err != nil {
		return fmt.Errorf("refused a redirect to %s, which is not https", req.URL.Redacted())
	}
	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		for _, h := range tokenHeaders {
			req.Header.Del(h)
		}
	}
	return nil
}

// maxIndex is the largest catalog index read. Each entry carries its
// plugin's whole manifest: the official catalog passed 4 MiB with 217
// versions, about 19 KiB each, so 64 MiB holds over 3,000, about 16 times
// today's. It stays bounded because the index is held in memory twice
// while it is checked (the bytes and the parsed entries) and is parsed
// again from the database on every Marketplace load.
const maxIndex = 64 << 20

// sizeLabel names a limit in the largest whole unit.
func sizeLabel(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// catalogStatus is an answer other than 200 from a catalog's host.
type catalogStatus struct {
	code int
	msg  string
}

func (e *catalogStatus) Error() string { return e.msg }

// indexMissing is a catalog address that answered 404 for its index.
type indexMissing struct{ error }

func (e indexMissing) Unwrap() error { return e.error }

// fetch reads up to limit bytes from an address. A larger answer is
// refused before it is parsed: one that says its size is not read at all,
// and one that does not is read only to limit and one byte more.
func (m *Module) fetch(ctx context.Context, raw string, limit int64, a access) ([]byte, error) {
	u, err := checkURL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	if base, err := url.Parse(a.url); err == nil && a.token != "" && strings.EqualFold(base.Host, u.Host) {
		header := tokenHeaders[a.tokenType]
		if header == "" {
			header = tokenHeaders["deploy"]
		}
		value := a.token
		if a.tokenType == "bearer" {
			value = "Bearer " + a.token
		}
		req.Header.Set(header, value)
	}
	client := *m.HTTP
	client.CheckRedirect = redirect
	resp, err := client.Do(req)
	if err != nil {
		var refused *url.Error
		if errors.As(err, &refused) && strings.Contains(refused.Err.Error(), "refused a redirect") {
			return nil, fmt.Errorf("%s %s", u.Host, refused.Err.Error())
		}
		return nil, fmt.Errorf("Could not reach %s", u.Host)
	}
	defer resp.Body.Close()
	switch {
	case (resp.StatusCode == 401 || resp.StatusCode == 403) && a.token == "":
		return nil, fmt.Errorf("%s needs an access token (%s)", u.Host, resp.Status)
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return nil, fmt.Errorf("%s refused the access token (%s)", u.Host, resp.Status)
	case resp.StatusCode == 404 && a.token == "":
		return nil, &catalogStatus{404, fmt.Sprintf("%s answered 404; the catalog may need an access token", u.Host)}
	case resp.StatusCode != 200:
		return nil, &catalogStatus{resp.StatusCode, fmt.Sprintf("%s answered %s", u.Host, resp.Status)}
	}
	tooLarge := fmt.Errorf("%s is larger than the %s WeManageIt reads", raw, sizeLabel(limit))
	if resp.ContentLength > limit {
		return nil, tooLarge
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Could not read %s", raw)
	}
	if int64(len(b)) > limit {
		return nil, tooLarge
	}
	return b, nil
}

// load fetches and verifies a catalog's index and signature.
func (m *Module) load(ctx context.Context, a access, key string) (*pluginkit.Index, error) {
	if key == "" {
		return nil, errors.New("No public key is configured for this catalog")
	}
	key, err := trustedKeys(key)
	if err != nil {
		return nil, err
	}
	index, err := m.fetch(ctx, a.url, maxIndex, a)
	if err != nil {
		var s *catalogStatus
		if errors.As(err, &s) && s.code == http.StatusNotFound {
			return nil, indexMissing{err}
		}
		return nil, err
	}
	sig, err := m.fetch(ctx, signatureURL(a.url), 4<<10, a)
	if err != nil {
		return nil, fmt.Errorf("The catalog has no signature: %w", err)
	}
	x, err := pluginkit.Verify(index, string(sig), key)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(a.url)
	for _, e := range x.Plugins {
		ref, err := url.Parse(e.Bundle)
		if err != nil {
			return nil, fmt.Errorf("catalog entry %s has an invalid bundle address", e.Manifest.ID)
		}
		if _, err = checkURL(base.ResolveReference(ref).String()); err != nil {
			return nil, fmt.Errorf("catalog entry %s: bundles must be served over https", e.Manifest.ID)
		}
	}
	return x, nil
}

// signatureURL is the index's address with .sig added to its path, keeping
// any query.
func signatureURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw + ".sig"
	}
	u.Path += ".sig"
	if u.RawPath != "" {
		u.RawPath += ".sig"
	}
	return u.String()
}

// trustedKeys drops revoked keys from a catalog's key list.
func trustedKeys(list string) (string, error) {
	keys := []string{}
	for _, k := range pluginkit.SplitKeys(list) {
		if !revoked(k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return "", errors.New("Every public key of this catalog has been revoked")
	}
	return strings.Join(keys, ","), nil
}

func revoked(key string) bool {
	for _, r := range RevokedKeys {
		if strings.TrimSpace(r) == strings.TrimSpace(key) {
			return true
		}
	}
	return false
}

// now is the clock indexes are checked against; tests move it.
var now = time.Now

// fresh refuses an index older than the serial a catalog already reached,
// from another channel than the one expected or pinned, or expired.
// Indexes without serials are accepted until legacyUntil, unless the
// catalog already published a serial.
func fresh(x *pluginkit.Index, c Catalog, expect string) error {
	t := now()
	if x.Legacy() {
		switch {
		case c.Serial > 0:
			return fmt.Errorf("The catalog index has no serial, but this catalog already published serial %d; it may have been rolled back", c.Serial)
		case !t.Before(legacyUntil):
			return fmt.Errorf("The catalog index has no channel, serial or expiry, which WeManageIt refuses since %s; its publisher must publish it again", legacyUntil.Format(time.DateOnly))
		}
		return nil
	}
	if expect == "" {
		expect = c.Channel
	}
	switch {
	case expect != "" && x.Channel != expect:
		return fmt.Errorf("The catalog index is for the %q channel, not %q", x.Channel, expect)
	case x.Serial < c.Serial:
		return fmt.Errorf("The catalog index has serial %d, older than serial %d already read; it may have been rolled back", x.Serial, c.Serial)
	case !t.Before(x.Expires):
		return fmt.Errorf("The catalog index expired on %s; its publisher must publish it again", x.Expires.UTC().Format(time.DateOnly))
	}
	return nil
}

// downgrade refuses installing an older version over a newer one, which a
// rolled-back catalog or a stale upload could offer, unless the
// administrator asked for it.
func (m *Module) downgrade(ctx context.Context, id, version string, allow bool) error {
	var installed string
	_ = m.DB.QueryRow(ctx, `SELECT version FROM plugins WHERE id=$1`, id).Scan(&installed)
	if installed != "" && !allow && pluginkit.CompareVersions(version, installed) < 0 {
		return fmt.Errorf("%s %s is installed, so installing %s would downgrade it; set allowDowngrade to do that on purpose", id, installed, version)
	}
	return nil
}

// channel is the channel a catalog's index must name before one is pinned:
// the official one's, when its address ends in the channel.
func (m *Module) channel(c Catalog) string {
	if c.Official && strings.HasSuffix(c.URL, "/"+OfficialChannel+"/index.json") {
		return OfficialChannel
	}
	return ""
}

// frozenURL is the frozen v2 index beside the official catalog's v3
// address, or "" for any other catalog or address.
func frozenURL(c Catalog) string {
	suffix := "/" + OfficialChannel + "/index.json"
	if !c.Official || !strings.HasSuffix(c.URL, suffix) {
		return ""
	}
	return strings.TrimSuffix(c.URL, suffix) + "/" + frozenChannel + "/index.json"
}

// pinBundles makes every bundle address in an index absolute against the
// address it was read from, so installing fetches them from there and not
// from the catalog's own address.
func pinBundles(x *pluginkit.Index, from string) {
	base, _ := url.Parse(from)
	for i := range x.Plugins {
		if ref, err := url.Parse(x.Plugins[i].Bundle); err == nil {
			x.Plugins[i].Bundle = base.ResolveReference(ref).String()
		}
	}
}

// refresh fetches a catalog again. A failure keeps the last index it
// verified and records the error.
//
// The official catalog's v3 index may not be published yet when this Core
// first runs: while its address answers 404 and no v3 index was ever
// accepted, the frozen v2 index beside it is read instead, verified the
// same way. Once v3 was accepted, v2 is never read again, so a missing v3
// cannot roll the catalog back.
func (m *Module) refresh(ctx context.Context, c Catalog) error {
	a, expect := access{c.URL, c.token, c.TokenType}, m.channel(c)
	x, err := m.load(ctx, a, c.PublicKey)
	frozen := frozenURL(c)
	var missing indexMissing
	if frozen != "" && c.Channel != OfficialChannel && errors.As(err, &missing) {
		a.url, expect = frozen, frozenChannel
		if x, err = m.load(ctx, a, c.PublicKey); err == nil {
			pinBundles(x, frozen)
		}
	}
	// Moving from the frozen channel to v3, the serial reached on v2 says
	// nothing about v3's.
	upgrade := err == nil && frozen != "" && c.Channel == frozenChannel && x.Channel == OfficialChannel
	if upgrade {
		c.Serial, c.Channel = 0, ""
	}
	if err == nil {
		err = fresh(x, c, expect)
	}
	if err == nil {
		index, _ := json.Marshal(x)
		// The serial is checked again here, so two refreshes cannot race
		// an older index in.
		tag, e := m.DB.Exec(ctx, `UPDATE plugin_catalogs SET index_json=$2,fetched_at=now(),checked_at=now(),last_error='',
		  serial=CASE WHEN $5 THEN $3 ELSE GREATEST(serial,$3) END,channel=CASE WHEN $4='' THEN channel ELSE $4 END
		 WHERE id::text=$1 AND (($5 AND channel=$6) OR (serial<=$3 AND (channel='' OR $4='' OR channel=$4)))`,
			c.ID, index, x.Serial, x.Channel, upgrade, frozenChannel)
		switch {
		case e != nil:
			return e
		case tag.RowsAffected() == 0:
			err = errors.New("A newer catalog index was read meanwhile; refresh again")
		default:
			return nil
		}
	}
	// A read cut short, such as by Core stopping, says nothing about the catalog.
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_catalogs SET last_error=$2,checked_at=now() WHERE id::text=$1`, c.ID, err.Error())
	return err
}

// RunCatalogs keeps every catalog current until ctx ends, so new versions
// show without anyone choosing Refresh and an index is renewed well before
// it expires.
func (m *Module) RunCatalogs(ctx context.Context) {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		m.refreshDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// refreshDue reads again each catalog last tried over refreshAfter ago, or
// over retryAfter ago when that try failed. Each is claimed in the database
// first, so several Core replicas read it once between them. One catalog's
// failure is recorded on it and does not hold up the others.
func (m *Module) refreshDue(ctx context.Context) {
	// A demo's database is read-only: nothing could be saved.
	if platform.DatabaseReadOnly(ctx) {
		return
	}
	cats, err := m.catalogs(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Could not list the plugin catalogs to refresh", "error", err)
		return
	}
	for _, c := range cats {
		// A build without an official key cannot verify that catalog.
		if c.PublicKey == "" {
			continue
		}
		tag, err := m.DB.Exec(ctx, `UPDATE plugin_catalogs SET checked_at=now() WHERE id::text=$1
		 AND COALESCE(checked_at,fetched_at,'-infinity')<now()-make_interval(secs=>CASE WHEN last_error<>'' THEN $3::float8 ELSE $2::float8 END)`,
			c.ID, refreshAfter.Seconds(), retryAfter.Seconds())
		if err != nil {
			slog.WarnContext(ctx, "Could not refresh a plugin catalog", "catalog", c.Name, "error", err)
			continue
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		one, cancel := context.WithTimeout(ctx, time.Minute)
		if err := m.refresh(one, c); err != nil {
			slog.WarnContext(ctx, "Could not refresh a plugin catalog", "catalog", c.Name, "error", err)
		}
		cancel()
	}
}

func validTokenType(t string) bool {
	_, ok := tokenHeaders[t]
	return ok || t == ""
}

func (m *Module) addCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CatalogInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.URL, in.PublicKey, in.Token = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), strings.TrimSpace(in.PublicKey), strings.TrimSpace(in.Token)
	if in.Tier == "" {
		in.Tier = TierCommunity
	}
	switch {
	case in.Name == "" || len(in.Name) > 60:
		platform.Error(w, 400, "Use a name up to 60 characters")
		return
	case strings.EqualFold(in.Name, OfficialName) || m.OfficialURL != "" && in.URL == m.OfficialURL:
		platform.Error(w, 400, "That is the official catalog, which every installation already has")
		return
	case in.Tier != TierCommunity && in.Tier != TierPrivate:
		platform.Error(w, 400, "Choose community, or private for your organization's own catalog")
		return
	case !validTokenType(in.TokenType):
		platform.Error(w, 400, "Choose a deploy, private or bearer token")
		return
	}
	if _, err := checkURL(in.URL); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err := pluginkit.ParsePublicKeys(in.PublicKey); err != nil {
		platform.Error(w, 400, "The public key "+err.Error())
		return
	}
	x, err := m.load(r.Context(), access{in.URL, in.Token, in.TokenType}, in.PublicKey)
	if err == nil {
		err = fresh(x, Catalog{}, "")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	index, _ := json.Marshal(x)
	sealed := ""
	if in.Token != "" {
		sealed = m.Vault.Seal(in.Token)
	}
	id := platform.ID()
	_, err = m.DB.Exec(r.Context(), `INSERT INTO plugin_catalogs(id,name,url,public_key,tier,token,token_type,index_json,fetched_at,checked_at,serial,channel) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now(),now(),$9,$10)`, id, in.Name, in.URL, in.PublicKey, in.Tier, sealed, in.TokenType, index, x.Serial, x.Channel)
	if err != nil {
		platform.Error(w, 409, "A catalog with this name or address already exists")
		return
	}
	platform.Audit(m.DB, r, "plugin.catalog.add", in.URL, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

// saveToken sets or clears a catalog's read token, then fetches it again.
// The token is saved even when the fetch fails, so the error shows why.
func (m *Module) saveToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TokenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	if !validTokenType(in.TokenType) {
		platform.Error(w, 400, "Choose a deploy, private or bearer token")
		return
	}
	id := r.PathValue("id")
	sealed := ""
	if in.Token != "" {
		sealed = m.Vault.Seal(in.Token)
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE plugin_catalogs SET token=$2,token_type=$3,last_error='' WHERE id::text=$1`, id, sealed, in.TokenType)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	platform.Audit(m.DB, r, "plugin.catalog.token", id, "success")
	c, err := m.catalog(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	if err = m.refresh(r.Context(), c); err != nil {
		platform.Error(w, 400, "Saved the token, but the catalog could not be read: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if r.PathValue("id") == OfficialID {
		platform.Error(w, 400, "The official catalog cannot be removed; clear its token to stop using it")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM plugin_catalogs WHERE id::text=$1 AND NOT official`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	platform.Audit(m.DB, r, "plugin.catalog.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) refreshCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.catalog(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if err = m.refresh(r.Context(), c); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
