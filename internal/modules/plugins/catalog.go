package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// The official catalog is published by the wemanageit-plugins repository's
// CI to its public GitLab package registry and signed with WeHostIt's key.
// Every installation has it and reads it without a token; a token can be
// set for a private mirror. It has two channels: stable lists only plugin
// API 1 versions, for WeManageIt before plugin API 2, which refuses a
// catalog listing anything newer; v2 lists every version, and this Core
// offers the newest one of each plugin it can run.
const (
	OfficialID         = "00000000-0000-4000-8000-000000000001"
	OfficialName       = "WeManageIt"
	DefaultOfficialURL = "https://git.wehostit.org/api/v4/projects/wehostit_public%2Fwemanageit-plugins/packages/generic/catalog/v2/index.json"
	// DefaultOfficialKey is the official catalog's public key; the private
	// key signs it in wemanageit-plugins CI. WMI_OFFICIAL_CATALOG_KEY
	// overrides it.
	DefaultOfficialKey = "ed25519:8anMiKOI6s+RlqRWDL89ZpilqjvYxOaHH7k5jiTXHVI="
)

// Token types say how a catalog's read token is sent: GitLab deploy
// tokens, GitLab personal, project or group access tokens, or a bearer
// token.
var tokenHeaders = map[string]string{"deploy": "Deploy-Token", "private": "PRIVATE-TOKEN", "bearer": "Authorization"}

// refreshAfter is how old the official catalog may get before the
// Marketplace fetches it again.
const refreshAfter = 6 * time.Hour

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
	index      *pluginkit.Index
	token      string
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
	entry      *pluginkit.Entry
	catalogURL string
}

// Market is the Marketplace page: what can be installed, what is, the
// catalogs and anything they could not offer.
type Market struct {
	Offers    []Offer     `json:"offers"`
	Installed []Installed `json:"installed"`
	Catalogs  []Catalog   `json:"catalogs"`
	Notes     []string    `json:"notes"`
}

// ensureOfficial keeps the official catalog's row in step with this
// build's address and key, dropping an index verified with other ones.
func (m *Module) ensureOfficial(ctx context.Context) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO plugin_catalogs(id,name,url,public_key,tier,official) VALUES($1,$2,$3,$4,'official',true)
	 ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url,public_key=EXCLUDED.public_key,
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,public_key,tier,official,token,token_type,index_json,fetched_at,last_error FROM plugin_catalogs ORDER BY official DESC,created_at,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Catalog{}
	for rows.Next() {
		var c Catalog
		var index []byte
		var sealed string
		if err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.PublicKey, &c.Tier, &c.Official, &sealed, &c.TokenType, &index, &c.FetchedAt, &c.Error); err != nil {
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
	return Catalog{}, errors.New("Catalog not found")
}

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
			out = append(out, Offer{Manifest: e.Manifest, Digest: e.Manifest.Digest(), Tier: c.Tier, Source: c.ID, SourceName: c.Name, Size: e.Size, Operations: m.describe(e.Manifest.Operations()), entry: e, catalogURL: c.URL})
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
	// The official catalog is fetched when it is stale, or has never been
	// tried; a failure is recorded and shown, and Refresh tries again.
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
	platform.JSON(w, 200, Market{Offers: offers, Installed: installed, Catalogs: cats, Notes: notes})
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

// fetch reads up to limit bytes from an address.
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
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Could not reach %s", u.Host)
	}
	defer resp.Body.Close()
	switch {
	case (resp.StatusCode == 401 || resp.StatusCode == 403) && a.token == "":
		return nil, fmt.Errorf("%s needs an access token (%s)", u.Host, resp.Status)
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return nil, fmt.Errorf("%s refused the access token (%s)", u.Host, resp.Status)
	case resp.StatusCode == 404 && a.token == "":
		return nil, fmt.Errorf("%s answered 404; the catalog may need an access token", u.Host)
	case resp.StatusCode != 200:
		return nil, fmt.Errorf("%s answered %s", u.Host, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Could not read %s", raw)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than allowed", raw)
	}
	return b, nil
}

// load fetches and verifies a catalog's index and signature.
func (m *Module) load(ctx context.Context, a access, key string) (*pluginkit.Index, error) {
	if key == "" {
		return nil, errors.New("No public key is configured for this catalog")
	}
	index, err := m.fetch(ctx, a.url, 4<<20, a)
	if err != nil {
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

// refresh fetches a catalog again. A failure keeps the last index it
// verified and records the error.
func (m *Module) refresh(ctx context.Context, c Catalog) error {
	x, err := m.load(ctx, access{c.URL, c.token, c.TokenType}, c.PublicKey)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_catalogs SET last_error=$2 WHERE id::text=$1`, c.ID, err.Error())
		return err
	}
	index, _ := json.Marshal(x)
	_, err = m.DB.Exec(ctx, `UPDATE plugin_catalogs SET index_json=$2,fetched_at=now(),last_error='' WHERE id::text=$1`, c.ID, index)
	return err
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
	case strings.EqualFold(in.Name, OfficialName) || in.URL == m.OfficialURL:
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
	if _, err := pluginkit.ParsePublicKey(in.PublicKey); err != nil {
		platform.Error(w, 400, "The public key "+err.Error())
		return
	}
	x, err := m.load(r.Context(), access{in.URL, in.Token, in.TokenType}, in.PublicKey)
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
	_, err = m.DB.Exec(r.Context(), `INSERT INTO plugin_catalogs(id,name,url,public_key,tier,token,token_type,index_json,fetched_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now())`, id, in.Name, in.URL, in.PublicKey, in.Tier, sealed, in.TokenType, index)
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
