package plugins

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// builtinFS holds WeManageIt's official plugins, one directory each.
//
//go:embed all:builtin
var builtinFS embed.FS

// SourceBuiltin is the source of official plugins.
const SourceBuiltin = "builtin"

// builtin loads the official plugins once.
func (m *Module) builtin() ([]*pluginkit.Bundle, error) {
	m.builtinOnce.Do(func() {
		if m.Builtin != nil {
			return
		}
		dirs, err := fs.ReadDir(builtinFS, "builtin")
		if err != nil {
			m.builtinErr = err
			return
		}
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			sub, _ := fs.Sub(builtinFS, "builtin/"+d.Name())
			b, err := pluginkit.Load(sub)
			if err != nil {
				m.builtinErr = fmt.Errorf("official plugin %s: %w", d.Name(), err)
				return
			}
			m.Builtin = append(m.Builtin, b)
		}
	})
	return m.Builtin, m.builtinErr
}

// Catalog is a signed catalog an administrator added.
type Catalog struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	URL       string     `json:"url"`
	PublicKey string     `json:"publicKey"`
	Tier      string     `json:"tier"`
	FetchedAt *time.Time `json:"fetchedAt"`
	Error     string     `json:"error"`
	Plugins   int        `json:"plugins"`
	index     *pluginkit.Index
	created   time.Time
}

// CatalogInput adds a catalog: its index address, the publisher's public
// key, and whether it is the organization's own (private) or not.
type CatalogInput struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	Tier      string `json:"tier"`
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
	entry      *pluginkit.Entry
	catalogURL string
	bundle     *pluginkit.Bundle
}

// Market is the Marketplace page: what can be installed, what is, the
// catalogs and anything they could not offer.
type Market struct {
	Offers    []Offer     `json:"offers"`
	Installed []Installed `json:"installed"`
	Catalogs  []Catalog   `json:"catalogs"`
	Notes     []string    `json:"notes"`
}

func (m *Module) catalogs(ctx context.Context) ([]Catalog, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,public_key,tier,index_json,fetched_at,last_error,created_at FROM plugin_catalogs ORDER BY created_at,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Catalog{}
	for rows.Next() {
		var c Catalog
		var index []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.PublicKey, &c.Tier, &index, &c.FetchedAt, &c.Error, &c.created); err != nil {
			return nil, err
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

// Offers lists the newest version of each plugin. Official plugins keep
// their IDs: a catalog offering the same ID is ignored, and between
// catalogs the one added first keeps an ID.
func (m *Module) Offers(ctx context.Context) ([]Offer, []Catalog, []string, error) {
	notes := []string{}
	builtin, err := m.builtin()
	if err != nil {
		return nil, nil, nil, err
	}
	out := []Offer{}
	owner := map[string]string{}
	for _, b := range builtin {
		owner[b.Manifest.ID] = SourceBuiltin
		out = append(out, Offer{Manifest: *b.Manifest, Digest: b.Manifest.Digest(), Tier: TierOfficial, Source: SourceBuiltin, SourceName: "WeManageIt", bundle: b})
	}
	cats, err := m.catalogs(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, c := range cats {
		if c.index == nil {
			continue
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
			out = append(out, Offer{Manifest: e.Manifest, Digest: e.Manifest.Digest(), Tier: c.Tier, Source: c.ID, SourceName: c.Name, Size: e.Size, entry: e, catalogURL: c.URL})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Manifest.Name) < strings.ToLower(out[j].Manifest.Name)
	})
	sort.Strings(notes)
	return out, cats, notes, nil
}

func sourceLabel(source string, cats []Catalog) string {
	if source == SourceBuiltin {
		return "WeManageIt"
	}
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

// get reads up to limit bytes from an address.
func (m *Module) fetch(ctx context.Context, raw string, limit int64) ([]byte, error) {
	if _, err := checkURL(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Could not reach %s", raw)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered %s", raw, resp.Status)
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
func (m *Module) load(ctx context.Context, raw, key string) (*pluginkit.Index, error) {
	index, err := m.fetch(ctx, raw, 4<<20)
	if err != nil {
		return nil, err
	}
	sig, err := m.fetch(ctx, raw+".sig", 4<<10)
	if err != nil {
		return nil, fmt.Errorf("The catalog has no signature (%s.sig): %w", raw, err)
	}
	x, err := pluginkit.Verify(index, string(sig), key)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(raw)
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

func (m *Module) addCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CatalogInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.URL, in.PublicKey = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), strings.TrimSpace(in.PublicKey)
	if in.Tier == "" {
		in.Tier = TierCommunity
	}
	if in.Name == "" || len(in.Name) > 60 {
		platform.Error(w, 400, "Use a name up to 60 characters")
		return
	}
	if in.Tier != TierCommunity && in.Tier != TierPrivate {
		platform.Error(w, 400, "Choose community, or private for your organization's own catalog")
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
	x, err := m.load(r.Context(), in.URL, in.PublicKey)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	index, _ := json.Marshal(x)
	id := platform.ID()
	_, err = m.DB.Exec(r.Context(), `INSERT INTO plugin_catalogs(id,name,url,public_key,tier,index_json,fetched_at) VALUES($1,$2,$3,$4,$5,$6,now())`, id, in.Name, in.URL, in.PublicKey, in.Tier, index)
	if err != nil {
		platform.Error(w, 409, "A catalog with this name or address already exists")
		return
	}
	platform.Audit(m.DB, r, "plugin.catalog.add", in.URL, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM plugin_catalogs WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	platform.Audit(m.DB, r, "plugin.catalog.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// refreshCatalog fetches a catalog again. A failure keeps the last index
// it verified and records the error.
func (m *Module) refreshCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var raw, key string
	id := r.PathValue("id")
	if err := m.DB.QueryRow(r.Context(), `SELECT url,public_key FROM plugin_catalogs WHERE id::text=$1`, id).Scan(&raw, &key); err != nil {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	x, err := m.load(r.Context(), raw, key)
	if err != nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE plugin_catalogs SET last_error=$2 WHERE id::text=$1`, id, err.Error())
		platform.Error(w, 400, err.Error())
		return
	}
	index, _ := json.Marshal(x)
	if _, err = m.DB.Exec(r.Context(), `UPDATE plugin_catalogs SET index_json=$2,fetched_at=now(),last_error='' WHERE id::text=$1`, id, index); err != nil {
		platform.Error(w, 500, "Could not save the catalog")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
