package notify

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
)

// ManageRight lets people who are not administrators create and change
// sources (later also event types, routes and templates).
const ManageRight = "notifications.manage"

// SecretPurpose seals a source's secrets for their row.
const SecretPurpose = "notify.source"

// SecretOverlap is how long the previous secret is accepted after a rotation.
const SecretOverlap = 24 * time.Hour

// Source is where events come from: WeManageIt itself, or a webhook.
// Secrets are never returned; HasSecret says one is set.
type Source struct {
	ID           string       `json:"id"`
	Slug         string       `json:"slug"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Kind         string       `json:"kind"`
	Mode         string       `json:"mode"`
	Enabled      bool         `json:"enabled"`
	Verification Verification `json:"verification"`
	Mapping      Mapping      `json:"mapping"`
	AllowCIDRs   []string     `json:"allowCidrs"`
	RatePerMin   int          `json:"ratePerMin"`
	// Endpoint is the address senders post to; for the path method it ends
	// in {token}, the secret.
	Endpoint  string `json:"endpoint"`
	HasSecret bool   `json:"hasSecret"`
	// PreviousSecretUntil is when the secret replaced by a rotation stops
	// being accepted; null when none is.
	PreviousSecretUntil *time.Time `json:"previousSecretUntil"`
	LastEventAt         *time.Time `json:"lastEventAt"`
	LastError           string     `json:"lastError"`
	RejectedCount       int64      `json:"rejectedCount"`
	// Events24h counts the events recorded from the source in the last 24
	// hours.
	Events24h int64     `json:"events24h"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// DeletedAt is set for sources in Trash.
	DeletedAt *time.Time `json:"deletedAt"`
	// Settings are a plugin source's settings without its secrets, and
	// SecretSettings name the secret ones that are set (plugin API 8).
	Settings       map[string]string `json:"settings,omitempty"`
	SecretSettings []string          `json:"secretSettings,omitempty"`
	// PolledAt is when a poll source was last checked; PluginMissing is
	// set when the plugin a source comes from is not installed.
	PolledAt      *time.Time `json:"polledAt,omitempty"`
	PluginMissing bool       `json:"pluginMissing,omitempty"`
}

// SourceInput creates or changes a source.
type SourceInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	// Preset (on creation) fills in verification and mapping left out.
	Preset       string        `json:"preset"`
	Enabled      *bool         `json:"enabled"`
	Verification *Verification `json:"verification"`
	Mapping      *Mapping      `json:"mapping"`
	AllowCIDRs   []string      `json:"allowCidrs"`
	RatePerMin   int           `json:"ratePerMin"`
	// Secret (on creation) sets the secret instead of generating one.
	Secret string `json:"secret"`
	// Settings are a plugin source's settings; a secret left empty keeps
	// the saved one.
	Settings map[string]string `json:"settings,omitempty"`
	Version  int               `json:"version"`
}

// SourceSecret carries a new secret, once.
type SourceSecret struct {
	Source Source `json:"source"`
	Secret string `json:"secret"`
	// Endpoint is the address with the token filled in, for the path method.
	Endpoint string `json:"endpoint"`
}

// Sample is a captured payload, with secret-looking values masked.
type Sample struct {
	ID         int64          `json:"id"`
	ReceivedAt time.Time      `json:"receivedAt"`
	Headers    map[string]any `json:"headers"`
	Body       any            `json:"body"`
}

// Reject is a refused request: when, why and from where, never its body.
type Reject struct {
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
	Address string    `json:"address"`
}

// MapPreviewInput maps a sample, or a pasted payload, without recording it.
type MapPreviewInput struct {
	SampleID int64             `json:"sampleId"`
	Body     json.RawMessage   `json:"body"`
	Headers  map[string]string `json:"headers"`
	// Mapping, when set, is tried instead of the saved one.
	Mapping *Mapping `json:"mapping"`
}

// MapPreview is what a payload maps to.
type MapPreview struct {
	Dropped bool    `json:"dropped"`
	Event   *Mapped `json:"event"`
	Error   string  `json:"error"`
}

// SourceTest is the outcome of sending a payload through a source.
type SourceTest struct {
	Status  string `json:"status"`
	EventID int64  `json:"eventId"`
	Error   string `json:"error"`
}

func (m *Module) registerSources(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/source-presets", m.presets)
	mux.HandleFunc("GET /api/notify/sources", m.listSources)
	mux.HandleFunc("POST /api/notify/sources", m.createSource)
	mux.HandleFunc("GET /api/notify/sources/{id}", m.getSource)
	mux.HandleFunc("PUT /api/notify/sources/{id}", m.updateSource)
	mux.HandleFunc("DELETE /api/notify/sources/{id}", m.deleteSource)
	mux.HandleFunc("POST /api/notify/sources/{id}/restore", m.restoreSource)
	mux.HandleFunc("POST /api/notify/sources/{id}/rotate-secret", m.rotateSecret)
	mux.HandleFunc("GET /api/notify/sources/{id}/samples", m.samples)
	mux.HandleFunc("GET /api/notify/sources/{id}/rejects", m.rejects)
	mux.HandleFunc("POST /api/notify/sources/{id}/map-preview", m.mapPreview)
	mux.HandleFunc("POST /api/notify/sources/{id}/test", m.testSource)
}

const sourceColumns = `id::text,slug,name,description,kind,mode,enabled,verification,mapping,allow_cidrs::text[],rate_per_min,secret IS NOT NULL,
 secret_previous_until,last_event_at,last_error,rejected_count,version,created_at,updated_at,deleted_at,poll,polled_at`

func (m *Module) scanSource(ctx context.Context, row pgx.Row) (Source, error) {
	var s Source
	var conf pollConfig
	err := row.Scan(&s.ID, &s.Slug, &s.Name, &s.Description, &s.Kind, &s.Mode, &s.Enabled, &s.Verification, &s.Mapping, &s.AllowCIDRs, &s.RatePerMin,
		&s.HasSecret, &s.PreviousSecretUntil, &s.LastEventAt, &s.LastError, &s.RejectedCount, &s.Version, &s.CreatedAt, &s.UpdatedAt, &s.DeletedAt, &conf, &s.PolledAt)
	if strings.HasPrefix(s.Kind, "plugin:") {
		s.Settings, s.SecretSettings = conf.Settings, conf.Secrets
		if s.Settings == nil {
			s.Settings = map[string]string{}
		}
		if s.SecretSettings == nil {
			s.SecretSettings = []string{}
		}
	}
	if s.AllowCIDRs == nil {
		s.AllowCIDRs = []string{}
	}
	if s.PreviousSecretUntil != nil && !s.PreviousSecretUntil.After(m.now()) {
		s.PreviousSecretUntil = nil
	}
	if s.Mode == "webhook" {
		s.Endpoint = m.base(ctx) + "/hooks/notify/" + s.Slug
		if s.Verification.Method == "path" {
			s.Endpoint += "/{token}"
		}
	}
	return s, err
}

func (m *Module) base(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	return strings.TrimRight(m.Base(ctx), "/")
}

// manager lets administrators (and holders of the managing right, raised
// for these routes) change sources.
func manager(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin")
}

func (m *Module) presets(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	out := make([]Preset, 0, len(Presets))
	for _, p := range Presets {
		p.Mode = "webhook"
		out = append(out, p)
	}
	platform.JSON(w, 200, append(out, m.pluginPresets(r.Context())...))
}

func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	trash := r.URL.Query().Get("trash") == "true"
	rows, err := m.DB.Query(r.Context(), `SELECT `+sourceColumns+` FROM notify_sources WHERE (deleted_at IS NOT NULL)=$1 ORDER BY mode<>'internal',lower(name)`, trash)
	if err != nil {
		platform.Error(w, 500, "Could not read sources")
		return
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		s, err := m.scanSource(r.Context(), rows)
		if err != nil {
			platform.Error(w, 500, "Could not read sources")
			return
		}
		out = append(out, s)
	}
	if err := m.countEvents(r.Context(), out); err != nil {
		platform.Error(w, 500, "Could not read sources")
		return
	}
	platform.JSON(w, 200, out)
}

// countEvents fills in Events24h for sources.
func (m *Module) countEvents(ctx context.Context, list []Source) error {
	for i, s := range list {
		if strings.HasPrefix(s.Kind, "plugin:") {
			_, ok := m.preset(ctx, s.Kind)
			list[i].PluginMissing = !ok
		}
	}
	ids := make([]string, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT source_id::text,count(*) FROM notify_events WHERE source_id::text=ANY($1) AND received_at >= $2 GROUP BY source_id`, ids, m.now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		counts[id] = n
	}
	for i := range list {
		list[i].Events24h = counts[list[i].ID]
	}
	return rows.Err()
}

func (m *Module) source(ctx context.Context, id string) (Source, error) {
	return m.scanSource(ctx, m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM notify_sources WHERE id::text=$1`, id))
}

func (m *Module) getSource(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	s, err := m.source(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Source not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the source")
		return
	}
	list := []Source{s}
	if err := m.countEvents(r.Context(), list); err != nil {
		platform.Error(w, 500, "Could not read the source")
		return
	}
	platform.JSON(w, 200, list[0])
}

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	slugDrop    = regexp.MustCompile(`[^a-z0-9]+`)
)

// slugOf derives a slug from a name.
func slugOf(name string) string {
	s := strings.Trim(slugDrop.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 50 {
		s = strings.TrimRight(s[:50], "-")
	}
	if len(s) < 2 {
		s = "source"
	}
	return s
}

// newSecret is 32 random bytes, URL-safe.
func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whs_" + base64.RawURLEncoding.EncodeToString(b)
}

// cidrs normalises allowed addresses: single addresses become /32 or /128.
func cidrs(in []string) ([]string, error) {
	out := []string{}
	if len(in) > 50 {
		return nil, errors.New("allowCidrs can hold at most 50 entries")
	}
	for _, c := range in {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if !strings.Contains(c, "/") {
			if ip := net.ParseIP(c); ip != nil && ip.To4() != nil {
				c += "/32"
			} else {
				c += "/128"
			}
		}
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			return nil, errors.New("allowCidrs: " + c + " is not an address or CIDR range")
		}
		out = append(out, n.String())
	}
	return out, nil
}

type inputError string

func (e inputError) Error() string { return string(e) }

// clean checks an input; current is the saved source when changing one,
// p the preset when creating one.
func clean(in *SourceInput, current *Source, p Preset) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Slug = strings.TrimSpace(in.Slug)
	if in.Name == "" || len(in.Name) > 80 {
		return inputError("A source needs a name of up to 80 characters")
	}
	if len(in.Description) > 500 {
		return inputError("description must be under 500 characters")
	}
	if in.Slug != "" && !slugPattern.MatchString(in.Slug) {
		return inputError("slug must be 2–63 lowercase letters, digits and dashes, starting with a letter or digit")
	}
	if current == nil {
		if in.Verification == nil {
			v := p.Verification
			in.Verification = &v
		}
		if in.Mapping == nil {
			mp := p.Mapping
			in.Mapping = &mp
		}
		if in.Secret != "" && (len(in.Secret) < 16 || len(in.Secret) > 256 || strings.ContainsFunc(in.Secret, func(r rune) bool { return r < 0x21 || r > 0x7e })) {
			return inputError("secret must be 16–256 visible characters, or left out to generate one")
		}
	} else {
		if in.Verification == nil {
			v := current.Verification
			in.Verification = &v
		}
		if in.Mapping == nil {
			mp := current.Mapping
			in.Mapping = &mp
		}
	}
	mode := p.Mode
	if current != nil {
		mode = current.Mode
	}
	if mode == "poll" {
		// A plugin's poll source takes no requests.
		in.Verification, in.Mapping = &Verification{}, &Mapping{}
	} else {
		if err := in.Verification.normalize(); err != nil {
			return inputError(err.Error())
		}
		if _, err := in.Mapping.compile(); err != nil {
			return inputError(err.Error())
		}
	}
	list, err := cidrs(in.AllowCIDRs)
	if err != nil {
		return inputError(err.Error())
	}
	in.AllowCIDRs = list
	if in.RatePerMin == 0 {
		in.RatePerMin = 60
	}
	if in.RatePerMin < 1 || in.RatePerMin > 6000 {
		return inputError("ratePerMin must be 1–6000")
	}
	return nil
}

// audited is an input without its secret.
func audited(in SourceInput) SourceInput {
	in.Secret = ""
	return in
}

func (m *Module) createSource(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Preset == "" {
		in.Preset = "generic"
	}
	if in.RatePerMin == 0 {
		in.RatePerMin = m.Settings(ctx).SourceRatePerMin
	}
	p, ok := m.preset(ctx, in.Preset)
	switch {
	case !ok:
		platform.Error(w, 400, "Unknown preset "+in.Preset)
		return
	case p.Problem != "":
		platform.Error(w, 400, p.Problem)
		return
	}
	if err := clean(&in, nil, p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Vault == nil {
		platform.Error(w, 503, "Secrets cannot be sealed")
		return
	}
	id := uuid.NewString()
	plain, secrets, err := settingsFor(p.Settings, in.Settings, nil)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	conf, sealedSettings, err := m.sealSettings(id, plain, secrets)
	if err != nil {
		platform.Error(w, 500, "Could not seal the settings")
		return
	}
	secret := in.Secret
	if secret == "" {
		secret = newSecret()
	}
	var sealed []byte
	if p.Mode == "webhook" {
		sealed = []byte(m.Vault.SealFor(SecretPurpose, id, secret))
	} else {
		secret = ""
	}
	enabled := in.Enabled == nil || *in.Enabled
	explicit := in.Slug != ""
	slug := in.Slug
	if slug == "" {
		slug = slugOf(in.Name)
	}
	for attempt := 1; attempt <= 20; attempt++ {
		err = m.tx(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO notify_sources(id,slug,name,description,kind,mode,enabled,verification,mapping,secret,allow_cidrs,rate_per_min,created_by,poll,poll_secret)
 VALUES($1,$2,$3,$4,$5,$13,$6,$7,$8,$9,$10::text[]::cidr[],$11,$12,$14,$15)`,
				id, slug, in.Name, in.Description, in.Preset, enabled, in.Verification, in.Mapping, sealed,
				in.AllowCIDRs, in.RatePerMin, nullUUID(platform.CurrentUser(r).ID), p.Mode, conf, sealedSettings)
			if err != nil {
				return err
			}
			// The preset's event types join the catalog; types already
			// there, from another source of the kind, stay as they are.
			origin := "source"
			if p.Plugin != "" {
				origin = "plugin"
			}
			for _, t := range p.EventTypes {
				if _, err := tx.Exec(ctx, `INSERT INTO notify_event_types(key,label,description,source_id,origin,default_severity,confirmed) VALUES($1,$2,$3,$4,$6,$5,true) ON CONFLICT(key) DO NOTHING`,
					t.Key, t.Label, t.Description, id, t.DefaultSeverity, origin); err != nil {
					return err
				}
			}
			return platform.AuditTx(ctx, tx, r, "notify.source.create", id, "success", nil, audited(in))
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23505" || explicit {
			break
		}
		// The derived slug is taken: try name-2, name-3, then random endings.
		suffix := "-" + string(rune('0'+attempt+1))
		if attempt >= 8 {
			suffix = "-" + strings.ToLower(newSecret()[4:10])
		}
		slug = slugOf(in.Name) + suffix
		slug = strings.ReplaceAll(slug, "_", "-")
	}
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			platform.Error(w, 409, "Another source (perhaps in Trash) uses the slug "+slug)
			return
		}
		slog.ErrorContext(r.Context(), "Notifications: creating a source failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not save the source")
		return
	}
	s, err := m.source(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not read the source")
		return
	}
	platform.JSON(w, 201, m.secretOut(ctx, s, secret))
}

func (m *Module) secretOut(ctx context.Context, s Source, secret string) SourceSecret {
	out := SourceSecret{Source: s, Secret: secret, Endpoint: s.Endpoint}
	if s.Verification.Method == "path" {
		out.Endpoint = m.base(ctx) + "/hooks/notify/" + s.Slug + "/" + secret
	}
	return out
}

func nullUUID(id string) any {
	if _, err := uuid.Parse(id); err != nil {
		return nil
	}
	return id
}

func (m *Module) tx(ctx context.Context, f func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// editable loads a source that may be changed: not WeManageIt's own.
func (m *Module) editable(w http.ResponseWriter, r *http.Request) (Source, bool) {
	s, err := m.source(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Source not found")
	case err != nil:
		platform.Error(w, 500, "Could not read the source")
	case s.Mode == "internal":
		platform.Error(w, 400, "WeManageIt's own source cannot be changed")
	default:
		return s, true
	}
	return s, false
}

func (m *Module) updateSource(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	current, ok := m.editable(w, r)
	if !ok {
		return
	}
	if current.DeletedAt != nil {
		platform.Error(w, 409, "Restore the source from Trash before changing it")
		return
	}
	if in.Version == 0 {
		platform.Error(w, 400, "Current version required")
		return
	}
	if in.Slug == "" {
		in.Slug = current.Slug
	}
	in.Secret = ""
	ctx := r.Context()
	if err := clean(&in, &current, Preset{}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A plugin source's settings change only when sent, against its
	// plugin's current settings.
	conf, sealedSettings, keep := pollConfig{Settings: current.Settings, Secrets: current.SecretSettings}, []byte(nil), true
	if in.Settings != nil && strings.HasPrefix(current.Kind, "plugin:") {
		p, ok := m.preset(ctx, current.Kind)
		if !ok {
			platform.Error(w, 409, "The plugin that provides this source is not installed, so its settings cannot change")
			return
		}
		saved, err := m.sourceSecrets(ctx, m.DB, current.ID)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		plain, secrets, err := settingsFor(p.Settings, in.Settings, saved)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if conf, sealedSettings, err = m.sealSettings(current.ID, plain, secrets); err != nil {
			platform.Error(w, 500, "Could not seal the settings")
			return
		}
		keep = false
	}
	enabled := current.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notify_sources SET slug=$2,name=$3,description=$4,enabled=$5,verification=$6,mapping=$7,allow_cidrs=$8::text[]::cidr[],
 rate_per_min=$9,version=version+1,updated_at=now(),poll=CASE WHEN $11 THEN poll ELSE $12 END,poll_secret=CASE WHEN $11 THEN poll_secret ELSE $13 END
 WHERE id::text=$1 AND version=$10 AND deleted_at IS NULL`,
			current.ID, in.Slug, in.Name, in.Description, enabled, in.Verification, in.Mapping, in.AllowCIDRs, in.RatePerMin, in.Version, keep, conf, sealedSettings)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inputError("changed")
		}
		return platform.AuditTx(ctx, tx, r, "notify.source.update", current.ID, "success", current, audited(in))
	})
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg) && pg.Code == "23505":
		platform.Error(w, 409, "Another source (perhaps in Trash) uses the slug "+in.Slug)
		return
	case err != nil && err.Error() == "changed":
		platform.Error(w, 409, "The source changed since you opened it; reload it and try again")
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "Notifications: updating a source failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not save the source")
		return
	}
	s, _ := m.source(ctx, current.ID)
	platform.JSON(w, 200, s)
}

// deleteSource moves a source to Trash: its endpoint stops accepting
// requests, and its events stay.
func (m *Module) deleteSource(w http.ResponseWriter, r *http.Request) {
	m.trash(w, r, true)
}

func (m *Module) restoreSource(w http.ResponseWriter, r *http.Request) {
	m.trash(w, r, false)
}

func (m *Module) trash(w http.ResponseWriter, r *http.Request, del bool) {
	if !manager(w, r) {
		return
	}
	current, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	action, query := "notify.source.restore", `UPDATE notify_sources SET deleted_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NOT NULL`
	if del {
		action, query = "notify.source.delete", `UPDATE notify_sources SET deleted_at=now(),version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NULL`
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, query, current.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, current.ID, "success", nil, map[string]string{"name": current.Name, "slug": current.Slug})
	})
	if err != nil {
		platform.Error(w, 500, "Could not change the source")
		return
	}
	s, _ := m.source(ctx, current.ID)
	platform.JSON(w, 200, s)
}

// rotateSecret replaces the secret; the previous one is accepted for
// SecretOverlap so senders can be updated without losing events.
func (m *Module) rotateSecret(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	current, ok := m.editable(w, r)
	if !ok {
		return
	}
	if m.Vault == nil {
		platform.Error(w, 503, "Secrets cannot be sealed")
		return
	}
	ctx := r.Context()
	secret := newSecret()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE notify_sources SET secret_previous=secret,secret_previous_until=CASE WHEN secret IS NULL THEN NULL ELSE $3::timestamptz END,
 secret=$2,version=version+1,updated_at=now() WHERE id::text=$1`, current.ID, []byte(m.Vault.SealFor(SecretPurpose, current.ID, secret)), m.now().Add(SecretOverlap)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.source.rotate-secret", current.ID, "success", nil, map[string]string{"name": current.Name})
	})
	if err != nil {
		platform.Error(w, 500, "Could not rotate the secret")
		return
	}
	s, _ := m.source(ctx, current.ID)
	platform.JSON(w, 200, m.secretOut(ctx, s, secret))
}

// secrets are the secrets a source accepts now: the current one, and the
// previous one within its overlap.
func (m *Module) secrets(ctx context.Context, id string) []string {
	if m.Vault == nil {
		return nil
	}
	var cur, prev []byte
	var until *time.Time
	if m.DB.QueryRow(ctx, `SELECT secret,secret_previous,secret_previous_until FROM notify_sources WHERE id::text=$1`, id).Scan(&cur, &prev, &until) != nil {
		return nil
	}
	out := []string{}
	if s, _, err := m.Vault.OpenFor(SecretPurpose, id, string(cur)); err == nil && len(cur) > 0 {
		out = append(out, s)
	}
	if until != nil && until.After(m.now()) && len(prev) > 0 {
		if s, _, err := m.Vault.OpenFor(SecretPurpose, id, string(prev)); err == nil {
			out = append(out, s)
		}
	}
	return out
}

func (m *Module) samples(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,received_at,headers,body FROM notify_source_samples WHERE source_id::text=$1 ORDER BY id DESC LIMIT 5`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read samples")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Sample, error) {
		var s Sample
		return s, row.Scan(&s.ID, &s.ReceivedAt, &s.Headers, &s.Body)
	})
	if err != nil {
		platform.Error(w, 500, "Could not read samples")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) rejects(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT at,reason,coalesce(host(address),'') FROM notify_source_rejects WHERE source_id::text=$1 ORDER BY id DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read rejected requests")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Reject, error) {
		var x Reject
		return x, row.Scan(&x.At, &x.Reason, &x.Address)
	})
	if err != nil {
		platform.Error(w, 500, "Could not read rejected requests")
		return
	}
	platform.JSON(w, 200, out)
}

// payload is the template data for a sample or a pasted body.
func (m *Module) payload(ctx context.Context, s Source, in MapPreviewInput) (body any, headers map[string]any, sampleID *int64, err error) {
	headers = map[string]any{}
	if in.SampleID != 0 {
		err = m.DB.QueryRow(ctx, `SELECT headers,body FROM notify_source_samples WHERE id=$1 AND source_id::text=$2`, in.SampleID, s.ID).Scan(&headers, &body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil, inputError("Sample not found")
		}
		id := in.SampleID
		return body, headers, &id, err
	}
	if len(in.Body) == 0 {
		return nil, nil, nil, inputError("Send sampleId, or body with a payload")
	}
	if err = json.Unmarshal(in.Body, &body); err != nil {
		return nil, nil, nil, inputError("body must be JSON")
	}
	for k, v := range in.Headers {
		headers[strings.ReplaceAll(strings.ToLower(k), "-", "_")] = v
	}
	return body, headers, nil, nil
}

func (m *Module) mapPreview(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in MapPreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	body, headers, _, err := m.payload(ctx, s, in)
	var ie inputError
	if errors.As(err, &ie) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the sample")
		return
	}
	mapping := s.Mapping
	if in.Mapping != nil {
		mapping = *in.Mapping
	}
	out := MapPreview{}
	c, err := mapping.compile()
	if err == nil {
		var e Mapped
		e, out.Dropped, err = c.run(templateData(body, headers, map[string]any{}, s.Slug, s.Name))
		if err == nil && !out.Dropped {
			if e.Severity == "" {
				e.Severity = m.defaultSeverity(ctx, e.Type)
			}
			out.Event = &e
		}
	}
	if err != nil {
		out.Error = err.Error()
	}
	platform.JSON(w, 200, out)
}

func (m *Module) defaultSeverity(ctx context.Context, typ string) string {
	sev := "info"
	_ = m.DB.QueryRow(ctx, `SELECT default_severity FROM notify_event_types WHERE key=$1`, typ).Scan(&sev)
	return sev
}

// testSource sends a sample or pasted payload through the source's mapping
// and records the event, as a delivery from the sender would.
func (m *Module) testSource(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in MapPreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Mapping = nil
	s, ok := m.editable(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	body, headers, sampleID, err := m.payload(ctx, s, in)
	var ie inputError
	if errors.As(err, &ie) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the sample")
		return
	}
	res, err := m.ingest(ctx, s, delivery{body: body, headers: headers, query: map[string]any{}, sampleID: sampleID})
	if err != nil {
		slog.ErrorContext(r.Context(), "Notifications: testing a source failed", "source", s.Slug, "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not record the event")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "notify.source.test",
		Resource: s.ID, Outcome: "success", Address: platform.ClientAddress(r), Details: map[string]any{"status": res.Status, "eventId": res.EventID}})
	platform.JSON(w, 200, res)
}
