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
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// InstallInput installs or updates a plugin: the offer reviewed (its
// source, ID and version) and the manifest digest the review showed.
// Source is a catalog's ID, or upload:<id> for an uploaded bundle.
//
// An update that adds grants (pluginkit.Manifest.Grants) lists each in
// Grants, as the administrator's consent. A plugin's source is part of
// its identity: replacing one installed from another source needs
// ReplaceSource, and wipes its connections and stored data.
type InstallInput struct {
	Source        string   `json:"source"`
	ID            string   `json:"id"`
	Version       string   `json:"version"`
	Digest        string   `json:"digest"`
	Grants        []string `json:"grants,omitempty"`
	ReplaceSource bool     `json:"replaceSource,omitempty"`
	// AllowDowngrade installs an older version than the one installed.
	AllowDowngrade bool `json:"allowDowngrade,omitempty"`
}

// officialPrefix starts the IDs only the official catalog may use.
const officialPrefix = "wemanageit."

// sameSource says whether two sources are the same for a plugin's
// identity: the same catalog, or uploads (each has its own upload ID).
func sameSource(a, b string) bool {
	if strings.HasPrefix(a, "upload:") && strings.HasPrefix(b, "upload:") {
		return true
	}
	return a == b
}

// added lists the grants next has that prev did not.
func added(next, prev []string) []string {
	out := []string{}
	for _, g := range next {
		if !slices.Contains(prev, g) {
			out = append(out, g)
		}
	}
	return out
}

// checkUpdate refuses an install over a plugin from another source without
// ReplaceSource, and one that adds grants the administrator did not
// consent to, answering with what is needed.
func (m *Module) checkUpdate(w http.ResponseWriter, r *http.Request, in InstallInput, next *pluginkit.Manifest) bool {
	prev, _, err := m.Plugin(r.Context(), in.ID)
	if errors.Is(err, errNotInstalled) {
		return true
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the installed plugin")
		return false
	}
	if !sameSource(prev.Source, in.Source) {
		if !in.ReplaceSource {
			platform.JSON(w, 409, map[string]any{"error": fmt.Sprintf("%s is installed from %s. Installing it from another source replaces it: its connections and stored data are wiped. Confirm to replace it.", prev.Manifest.Name, prev.SourceName),
				"replaceSource": true, "installedFrom": prev.SourceName})
			return false
		}
		// A replacement starts afresh, so everything it may do is new.
		prev.Manifest = pluginkit.Manifest{}
	}
	if missing := added(added(next.Grants(), prev.Manifest.Grants()), in.Grants); len(missing) > 0 {
		platform.JSON(w, 409, map[string]any{"error": "This version asks for more than the installed one: review and allow " + strings.Join(missing, ", "), "grants": missing})
		return false
	}
	return true
}

// Upload is a bundle staged for review before it is installed.
type Upload struct {
	ID       string             `json:"id"`
	Source   string             `json:"source"`
	Manifest pluginkit.Manifest `json:"manifest"`
	Digest   string             `json:"digest"`
	SHA256   string             `json:"sha256"`
	Size     int                `json:"size"`
	// Operations are the WeManageIt operations the plugin asks for.
	Operations []Operation `json:"operations"`
	// Grants are everything it may do (pluginkit.Manifest.Grants), for
	// an update's consent.
	Grants []string `json:"grants"`
}

type installPayload struct {
	InstallInput
	Tier       string `json:"tier"`
	SourceName string `json:"sourceName"`
	Bundle     string `json:"bundle,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	// Actor is who asked for the installation.
	Actor string `json:"actor"`
}

// upload stages a .wmip bundle sent as the request body. It is checked and
// returned for review; nothing is installed until install names it.
func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pluginkit.MaxBundle+1))
	if err != nil {
		platform.Error(w, 400, "The plugin is larger than 5 MiB")
		return
	}
	b, err := pluginkit.Read(body)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err = m.ownedByOfficial(r.Context(), b.Manifest.ID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	manifest, _ := json.Marshal(b.Manifest)
	id := platform.ID()
	sum := pluginkit.SHA256(body)
	// Staged uploads that were never installed are dropped after a day.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM plugin_uploads WHERE created_at < now() - interval '1 day'`)
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO plugin_uploads(id,bundle,sha256,manifest,uploaded_by) VALUES($1,$2,$3,$4,$5)`, id, body, sum, manifest, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not stage the plugin")
		return
	}
	platform.JSON(w, 200, Upload{ID: id, Source: "upload:" + id, Manifest: *b.Manifest, Digest: b.Manifest.Digest(), SHA256: sum, Size: len(body),
		Operations: m.describe(b.Manifest.Operations()), Grants: b.Manifest.Grants()})
}

// ownedByOfficial refuses a plugin from anywhere but the official catalog
// that takes an official plugin's ID: one in the official namespace, which
// needs no index to check and so holds when the index is not loaded, one
// installed from the official catalog, or one its index lists.
func (m *Module) ownedByOfficial(ctx context.Context, id string) error {
	if strings.HasPrefix(id, officialPrefix) {
		return fmt.Errorf("IDs starting with %s are reserved for official plugins; install %s from the Marketplace", officialPrefix, id)
	}
	var tier string
	if err := m.DB.QueryRow(ctx, `SELECT tier FROM plugins WHERE id=$1`, id).Scan(&tier); err == nil && tier == TierOfficial {
		return fmt.Errorf("%s is an official plugin; update it from the Marketplace", id)
	}
	c, err := m.catalog(ctx, OfficialID)
	if errors.Is(err, errNoCatalog) {
		return nil // this installation has no official catalog
	}
	if err != nil || c.index == nil {
		return err
	}
	for _, e := range c.index.Plugins {
		if e.Manifest.ID == id {
			return fmt.Errorf("%s is an official plugin; install it from the Marketplace", id)
		}
	}
	return nil
}

// install queues a plugin.install execution for a reviewed offer.
func (m *Module) install(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in InstallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p := installPayload{InstallInput: in, Actor: platform.CurrentUser(r).Username}
	if strings.HasPrefix(in.Source, "upload:") {
		var raw []byte
		err := m.DB.QueryRow(r.Context(), `SELECT manifest FROM plugin_uploads WHERE id::text=$1`, strings.TrimPrefix(in.Source, "upload:")).Scan(&raw)
		var man pluginkit.Manifest
		if err != nil || json.Unmarshal(raw, &man) != nil {
			platform.Error(w, 404, "The uploaded plugin is no longer staged; upload it again")
			return
		}
		if man.ID != in.ID || man.Version != in.Version || man.Digest() != in.Digest {
			platform.Error(w, 409, "The uploaded plugin is not the one you reviewed")
			return
		}
		if _, err = m.operations(man.Operations()); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if err = m.ownedByOfficial(r.Context(), man.ID); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if !m.checkUpdate(w, r, in, &man) {
			return
		}
		p.Tier, p.SourceName = TierLocal, "Uploaded file"
	} else {
		offers, _, _, err := m.Offers(r.Context())
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		var offer *Offer
		for i := range offers {
			if offers[i].Source == in.Source && offers[i].Manifest.ID == in.ID {
				offer = &offers[i]
			}
		}
		switch {
		case offer == nil:
			platform.Error(w, 404, "This plugin is not offered by that catalog")
			return
		case offer.Manifest.Version != in.Version || offer.Digest != in.Digest:
			platform.Error(w, 409, "The catalog changed since you reviewed this plugin; review it again")
			return
		}
		// A retired plugin is not installed anew; one already installed can
		// still be updated.
		if offer.Retired != "" {
			if _, _, err := m.Plugin(r.Context(), in.ID); errors.Is(err, errNotInstalled) {
				platform.Error(w, 410, offer.Manifest.Name+" is retired ("+offer.Retired+") and can no longer be installed")
				return
			} else if err != nil {
				platform.Error(w, 500, "Could not read the installed plugin")
				return
			}
		}
		if _, err = m.operations(offer.Manifest.Operations()); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if offer.Source != OfficialID {
			if err = m.ownedByOfficial(r.Context(), in.ID); err != nil {
				platform.Error(w, 409, err.Error())
				return
			}
		}
		if !m.checkUpdate(w, r, in, &offer.Manifest) {
			return
		}
		p.Tier, p.SourceName = offer.Tier, offer.SourceName
		if offer.entry != nil {
			base, _ := url.Parse(offer.catalogURL)
			ref, _ := url.Parse(offer.entry.Bundle)
			p.Bundle, p.SHA256 = base.ResolveReference(ref).String(), offer.entry.SHA256
		}
	}
	if err := m.downgrade(r.Context(), in.ID, in.Version, in.AllowDowngrade); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	job, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "plugin.install", "plugin:"+in.ID, "Install "+in.ID+" "+in.Version, p)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 202, job)
}

// installWait is how long an install may wait to start before it fails
// with the reason, and installTimeout how long it may run. Installs have
// their own execution slots, so they only wait when executions are paused
// or several installs run at once.
var (
	installWait    = 10 * time.Minute
	installTimeout = 10 * time.Minute
)

// expireInstalls fails installs that could not start in installWait, so
// the Marketplace shows why instead of "Installing… (pending)" forever.
func (m *Module) expireInstalls(ctx context.Context) {
	if m.Jobs == nil {
		return
	}
	if n, err := m.Jobs.ExpirePending(ctx, "plugin.install", installWait); err != nil {
		slog.ErrorContext(ctx, "Plugin installs waiting to start could not be checked", "error", err)
	} else if n > 0 {
		slog.WarnContext(ctx, "Plugin installs did not start in time and were marked failed", "count", n, "wait", installWait)
	}
}

// runInstall fetches and checks the bundle, then installs it, keeping the
// plugin's connection when it is an update.
func (m *Module) runInstall(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	var p installPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if strings.HasPrefix(p.ID, officialPrefix) && p.Source != OfficialID {
		return fmt.Errorf("IDs starting with %s are reserved for official plugins; nothing was installed", officialPrefix)
	}
	var packed []byte
	switch {
	case strings.HasPrefix(p.Source, "upload:"):
		var sum string
		if err := m.DB.QueryRow(ctx, `SELECT bundle,sha256 FROM plugin_uploads WHERE id::text=$1`, strings.TrimPrefix(p.Source, "upload:")).Scan(&packed, &sum); err != nil {
			return errors.New("The uploaded plugin is no longer staged; upload it again")
		}
		fmt.Fprintf(out, "Reading uploaded plugin %s %s (sha256 %s)\n", p.ID, p.Version, sum)
	default:
		fmt.Fprintf(out, "Downloading %s\n", p.Bundle)
		c, err := m.catalog(ctx, p.Source)
		if err != nil {
			return err
		}
		b, err := m.fetch(ctx, p.Bundle, pluginkit.MaxBundle, access{c.URL, c.token, c.TokenType})
		if err != nil {
			return err
		}
		if got := pluginkit.SHA256(b); got != p.SHA256 {
			return fmt.Errorf("The bundle's sha256 is %s, but the signed catalog lists %s; nothing was installed", got, p.SHA256)
		}
		fmt.Fprintf(out, "Bundle matches the signed catalog (sha256 %s)\n", p.SHA256)
		packed = b
	}
	b, err := pluginkit.Read(packed)
	if err != nil {
		return err
	}
	if b.Manifest.ID != p.ID || b.Manifest.Version != p.Version || b.Manifest.Digest() != p.Digest {
		return errors.New("The bundle's manifest is not the one that was reviewed; nothing was installed")
	}
	if err = m.validateCore(b.Manifest); err != nil {
		return err
	}
	if _, err = m.operations(b.Manifest.Operations()); err != nil {
		return err
	}
	manifest, _ := json.Marshal(b.Manifest)
	if err = m.downgrade(ctx, p.ID, p.Version, p.AllowDowngrade); err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = m.busy(ctx, tx, p.ID); err != nil {
		return fmt.Errorf("%w; nothing was installed", err)
	}
	var previous, source string
	_ = tx.QueryRow(ctx, `SELECT version,source FROM plugins WHERE id=$1 FOR UPDATE`, p.ID).Scan(&previous, &source)
	replaced := previous != "" && !sameSource(source, p.Source)
	if replaced {
		if !p.ReplaceSource {
			return errors.New("The plugin is installed from another source, and replacing it was not confirmed; nothing was installed")
		}
		// Another source's plugin is another plugin: nothing the old one
		// kept carries over.
		for _, table := range []string{"plugin_store", "plugin_secrets", "plugin_connections", "plugin_event_sources", "plugin_events", "plugin_schedule_runs", "plugin_hook_keys", "plugin_environments",
			"plugin_tenants", "plugin_tenant_connections", "plugin_tenant_store", "plugin_tenant_secrets", "plugin_workspaces", "plugin_scopes", "plugin_sessions", "plugin_connection_links", "plugin_approval_requests", "plugin_reads"} {
			if _, err = tx.Exec(ctx, `DELETE FROM `+table+` WHERE plugin=$1`, p.ID); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `DELETE FROM plugin_tokens WHERE plugin_id=$1`, p.ID); err != nil {
			return err
		}
		fmt.Fprintf(out, "Replacing %s %s from another source: its connections and stored data were wiped.\n", p.ID, previous)
	}
	_, err = tx.Exec(ctx, `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	 ON CONFLICT(id) DO UPDATE SET version=$2,tier=$3,source=$4,source_name=$5,manifest=$6,digest=$7,bundle=$8,sha256=$9,updated_at=now(),revision=plugins.revision+1,tested_at=NULL,test_ok=NULL,test_error='',
	  connection=CASE WHEN $11 THEN '' ELSE plugins.connection END,area=CASE WHEN $11 THEN '' ELSE plugins.area END,installed_by=CASE WHEN $11 THEN $10 ELSE plugins.installed_by END`,
		p.ID, p.Version, p.Tier, p.Source, p.SourceName, manifest, p.Digest, packed, pluginkit.SHA256(packed), p.Actor, replaced)
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.forgetNodes()
	if replaced {
		previous = ""
	}
	if strings.HasPrefix(p.Source, "upload:") {
		_, _ = m.DB.Exec(ctx, `DELETE FROM plugin_uploads WHERE id::text=$1`, strings.TrimPrefix(p.Source, "upload:"))
	}
	m.syncFlowTemplates(ctx, b, p.Actor, out)
	if b.Manifest.API >= 3 && b.Manifest.Install != "" {
		m.afterInstall(ctx, b.Manifest, p.Actor, out)
	}
	if previous != "" {
		fmt.Fprintf(out, "Updated %s from %s to %s. Its connection was kept; test it again.\n", b.Manifest.Name, previous, p.Version)
	} else {
		fmt.Fprintf(out, "Installed %s %s. Open Integrations > %s to connect it.\n", b.Manifest.Name, p.Version, pageTitle(b.Manifest))
	}
	return nil
}

// afterInstall runs the plugin's install handler as the administrator who
// installed it. Its failure is reported; the plugin stays installed.
func (m *Module) afterInstall(ctx context.Context, manifest *pluginkit.Manifest, actor string, out io.Writer) {
	var u Caller
	_ = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username=$1`, actor).Scan(&u.ID, &u.Username, &u.Role)
	inv := invocation{Install: true, Log: out}
	if u.ID != "" {
		inv.Caller = &u
	}
	res, err := m.Run(withInvocation(ctx, inv), manifest.ID, manifest.Install, nil)
	switch {
	case err != nil:
		fmt.Fprintf(out, "The plugin's install step could not run: %v\n", err)
	case res.Error != "":
		fmt.Fprintf(out, "The plugin's install step failed: %s\n", res.Error)
		if res.Logs != "" {
			fmt.Fprintln(out, res.Logs)
		}
	default:
		var outcome struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(res.Result, &outcome) == nil && outcome.Message != "" {
			fmt.Fprintln(out, outcome.Message)
		}
	}
}

func pageTitle(m *pluginkit.Manifest) string {
	if m.Page != nil {
		return m.Page.Title
	}
	return m.Name
}
