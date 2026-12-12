package tenancy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // logos and icons may be uploaded as JPEG
	"image/png"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Branding (phase TN6, docs/TENANTS.md "Branding"). A tenant's Owners and
// Admins give their tenant a logo, an icon, an accent colour for the light
// and the dark theme, and a short text for its sign-in page. There is no
// white-labelling: WeManageIt's own name and mark always stay, and the
// tenant's name is the one the platform gave it (it names the tenant in the
// platform's pages and the tenant switcher, so a tenant cannot pass itself
// off as another, or as the platform). Branding shows to the tenant's
// members inside the tenant, and on the sign-in page of the tenant's own
// verified domain (domains.go); never on the shared sign-in page or at
// /t/<slug>, which confirm nothing about which tenants exist.
//
// Everything here is tenant input: colours must keep Graphite's contrast
// (checked here and in the web app), the sign-in text is plain text shown
// as text, and images are decoded, bounded and re-encoded as PNG before
// they are stored, so no file a tenant uploads is ever served as it came.

// schemaV6 is phase TN6: branding, domains and onboarding. Platform-global
// like the other tenancy tables: only the tenancy module reads and writes
// them, always naming the tenant. Rows are changed, never deleted (a
// domain is marked removed).
const schemaV6 = `
CREATE TABLE tenant_branding(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 accent_light text NOT NULL DEFAULT '' CHECK(accent_light='' OR accent_light ~ '^#[0-9a-f]{6}$'),
 accent_dark text NOT NULL DEFAULT '' CHECK(accent_dark='' OR accent_dark ~ '^#[0-9a-f]{6}$'),
 sign_in_text text NOT NULL DEFAULT '' CHECK(length(sign_in_text)<=500),
 logo bytea CHECK(logo IS NULL OR octet_length(logo)<=524288),
 icon bytea CHECK(icon IS NULL OR octet_length(icon)<=524288),
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
CREATE TABLE tenant_domains(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 domain text NOT NULL CHECK(length(domain) BETWEEN 4 AND 253 AND domain=lower(domain)),
 token text NOT NULL CHECK(length(token)=32),
 status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','verified','removed')),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 checked_at timestamptz,
 check_error text NOT NULL DEFAULT '' CHECK(length(check_error)<=300),
 verified_at timestamptz,
 removed_at timestamptz,
 removed_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX tenant_domains_verified ON tenant_domains(domain) WHERE status='verified';
CREATE UNIQUE INDEX tenant_domains_claim ON tenant_domains(tenant_id,domain) WHERE status<>'removed';
CREATE INDEX tenant_domains_tenant ON tenant_domains(tenant_id,created_at DESC);
CREATE TABLE tenant_onboarding(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 dismissed boolean NOT NULL DEFAULT false,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
INSERT INTO module_migrations VALUES('tenancy',6);`

// Brand is a tenant's branding as its members and its domain's sign-in page
// see it. Images are named, not embedded: they are read from their own
// routes, versioned so a browser never shows an old one.
type Brand struct {
	AccentLight string `json:"accentLight"`
	AccentDark  string `json:"accentDark"`
	SignInText  string `json:"signInText"`
	Logo        bool   `json:"logo"`
	Icon        bool   `json:"icon"`
	Version     int    `json:"version"`
	// UpdatedAt and UpdatedBy are for the tenant's Owners and Admins.
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
}

// BrandInput changes a tenant's colours and sign-in text. Version is the
// branding's current version, 0 before the first save.
type BrandInput struct {
	AccentLight string `json:"accentLight"`
	AccentDark  string `json:"accentDark"`
	SignInText  string `json:"signInText"`
	Version     int    `json:"version"`
}

// BrandAsset is an uploaded image, base64-encoded (PNG or JPEG).
type BrandAsset struct {
	Data string `json:"data"`
}

// Graphite's surfaces, from web/src/graphite.css: canvas, panel, raised
// panel and the selected row, in each theme and its high-contrast variant.
// A tenant's accent stands in for Graphite's (links, focus rings, checked
// controls), so it must read on every one of them.
var (
	lightSurfaces = []string{"#f3f5f7", "#ffffff", "#edf1f4", "#e0f4f7"}
	darkSurfaces  = []string{"#0f1215", "#171b1f", "#20262c", "#12303a", "#080b0d", "#101418"}
)

// MinAccentContrast is WCAG 2.2's contrast for text (1.4.3), which links in
// the accent colour are; it is above what focus rings and controls need.
const MinAccentContrast = 4.5

var hexColour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// luminance is a colour's relative luminance (WCAG 2.2).
func luminance(hex string) float64 {
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	ch := func(c uint64) float64 {
		s := float64(c) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(v>>16&0xff) + 0.7152*ch(v>>8&0xff) + 0.0722*ch(v&0xff)
}

// Contrast is the contrast ratio of two #rrggbb colours.
func Contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// accentProblem says why colour cannot be the accent of a theme ("" when it
// can): it must be #rrggbb and reach MinAccentContrast on each surface.
func accentProblem(colour, theme string) string {
	surfaces := lightSurfaces
	if theme == "dark" {
		surfaces = darkSurfaces
	}
	if !hexColour.MatchString(colour) {
		return "Give the " + theme + " accent as #rrggbb, such as #0b5cad"
	}
	worst := math.Inf(1)
	for _, s := range surfaces {
		worst = math.Min(worst, Contrast(colour, s))
	}
	if worst < MinAccentContrast {
		return fmt.Sprintf("The %s accent %s has a contrast of %.1f:1 on the %s theme's backgrounds; it needs at least %.1f:1. Choose a %s colour.",
			theme, colour, worst, theme, MinAccentContrast, map[string]string{"light": "darker", "dark": "lighter"}[theme])
	}
	return ""
}

// signInText checks the sign-in page's text: plain text of up to 500
// characters, line breaks allowed, no other control characters and no
// invisible format characters (bidirectional overrides and isolates,
// zero-width spaces, line and paragraph separators), which could make the
// text read differently from what it holds, such as reversing an address.
// The zero-width joiner and non-joiner stay: scripts and emoji need them.
func signInText(s string) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if len([]rune(s)) > 500 {
		return s, false
	}
	return s, strings.IndexFunc(s, func(r rune) bool {
		switch {
		case r == '\n' || r == '\u200c' || r == '\u200d':
			return false
		case r == unicode.ReplacementChar:
			return true
		}
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) < 0
}

// Image limits. An upload is at most 256 KiB; it is decoded (PNG or JPEG
// only, the size read from its header before the pixels are), bounded,
// and stored re-encoded as PNG, which drops metadata, scripts, other
// formats hidden in the file and anything a browser could sniff.
const (
	maxUpload   = 256 << 10
	maxStored   = 512 << 10
	maxLogoSide = 1024
	maxIconSide = 512
	minSide     = 16
)

var errImage = errors.New("Upload a PNG or JPEG image")

// cleanImage checks and re-encodes an uploaded logo or icon.
func cleanImage(asset string, raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxUpload {
		return nil, fmt.Errorf("Upload an image of at most %d KB", maxUpload>>10)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, errImage
	}
	w, h := cfg.Width, cfg.Height
	switch asset {
	case "icon":
		if w != h || w < minSide || w > maxIconSide {
			return nil, fmt.Errorf("An icon is square, %d to %d pixels a side", minSide, maxIconSide)
		}
	default:
		if w < minSide || h < minSide || w > maxLogoSide || h > maxLogoSide || w > 8*h || h > 8*w {
			return nil, fmt.Errorf("A logo is %d to %d pixels a side, and at most eight times as wide as it is tall", minSide, maxLogoSide)
		}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errImage
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img); err != nil {
		return nil, errImage
	}
	if out.Len() > maxStored {
		return nil, errors.New("This image is too detailed to store; use a smaller or simpler one")
	}
	return out.Bytes(), nil
}

// brandAssets are the images a tenant may upload.
var brandAssets = map[string]string{"logo": "logo", "icon": "icon"}

// readBrand reads a tenant's branding; a tenant that never saved any has
// the zero Brand.
func readBrand(ctx context.Context, q querier, id tenant.ID) (Brand, error) {
	var b Brand
	var at time.Time
	err := q.QueryRow(ctx, `SELECT accent_light,accent_dark,sign_in_text,logo IS NOT NULL,icon IS NOT NULL,version,updated_at,updated_by FROM tenant_branding WHERE tenant_id=$1`, int64(id)).
		Scan(&b.AccentLight, &b.AccentDark, &b.SignInText, &b.Logo, &b.Icon, &b.Version, &at, &b.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Brand{}, nil
	}
	if err == nil {
		b.UpdatedAt = &at
	}
	return b, err
}

// brandWithheld reports whether the platform withheld branding from the
// tenant (a takedown): it then shows nowhere and cannot be changed.
func brandWithheld(a Access) bool { return containsString(a.withheld, "tenant/branding") }

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// GetBranding is the Branding tab: the tenant's Owners and Admins.
func (m *Module) GetBranding(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	b, err := readBrand(r.Context(), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the branding")
		return
	}
	platform.JSON(w, 200, b)
}

// brandWriter is managing for writes: not support access (the gate already
// refuses it), not while suspended, and a browser session with a recent
// sign-in.
func (m *Module) brandWriter(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := managing(w, r)
	if !ok {
		return a, false
	}
	switch {
	case a.Support != nil:
		platform.Error(w, 403, "Support access is read-only")
		return a, false
	case a.Status == "suspended":
		platform.JSON(w, 403, map[string]any{"error": suspendedNotice, "suspended": true})
		return a, false
	}
	return a, m.stepUp(w, r, true)
}

// PutBranding changes the colours and the sign-in text.
func (m *Module) PutBranding(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in BrandInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.AccentLight, in.AccentDark = strings.ToLower(strings.TrimSpace(in.AccentLight)), strings.ToLower(strings.TrimSpace(in.AccentDark))
	for theme, c := range map[string]string{"light": in.AccentLight, "dark": in.AccentDark} {
		if c == "" {
			continue
		}
		if p := accentProblem(c, theme); p != "" {
			platform.Error(w, 400, p)
			return
		}
	}
	text, ok := signInText(in.SignInText)
	if !ok {
		platform.Error(w, 400, "Use a sign-in text of at most 500 characters, without control characters")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := readBrand(ctx, tx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not save the branding")
		return
	}
	by := platform.CurrentUser(r).Username
	sql := `UPDATE tenant_branding SET accent_light=$2,accent_dark=$3,sign_in_text=$4,updated_by=$5,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND version=$6`
	if in.Version == 0 {
		sql = `INSERT INTO tenant_branding(tenant_id,accent_light,accent_dark,sign_in_text,updated_by) SELECT $1,$2,$3,$4,$5 WHERE $6=0 ON CONFLICT(tenant_id) DO NOTHING`
	}
	tag, err := tx.Exec(ctx, sql, int64(a.Tenant), in.AccentLight, in.AccentDark, text, by, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the branding")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "The branding changed since you opened it; reload and try again")
		return
	}
	details := map[string]any{"before": map[string]any{"accentLight": before.AccentLight, "accentDark": before.AccentDark, "signInText": before.SignInText},
		"after": map[string]any{"accentLight": in.AccentLight, "accentDark": in.AccentDark, "signInText": text}}
	if err := entry(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.branding.update", a.Slug, "success", details)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the branding")
		return
	}
	m.GetBranding(w, r)
}

// PutBrandAsset uploads the logo or the icon.
func (m *Module) PutBrandAsset(w http.ResponseWriter, r *http.Request) {
	m.setAsset(w, r, true)
}

// DeleteBrandAsset removes the logo or the icon (the column is cleared; the
// row stays).
func (m *Module) DeleteBrandAsset(w http.ResponseWriter, r *http.Request) {
	m.setAsset(w, r, false)
}

func (m *Module) setAsset(w http.ResponseWriter, r *http.Request, upload bool) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	col, known := brandAssets[r.PathValue("asset")]
	if !known {
		platform.Error(w, 404, "Not found")
		return
	}
	var img []byte
	details := map[string]any{"asset": col}
	if upload {
		r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
		var in BrandAsset
		if !platform.Decode(w, r, &in) {
			return
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.Data))
		if err != nil {
			platform.Error(w, 400, "Send the image as base64 in data")
			return
		}
		if img, err = cleanImage(col, raw); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		sum := sha256.Sum256(img)
		details["bytes"], details["sha256"] = len(img), hex.EncodeToString(sum[:])
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	by := platform.CurrentUser(r).Username
	// col is one of two fixed names (brandAssets), never the request's text.
	if _, err = tx.Exec(ctx, `INSERT INTO tenant_branding(tenant_id,`+col+`,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id) DO UPDATE SET `+col+`=EXCLUDED.`+col+`,updated_by=EXCLUDED.updated_by,updated_at=now(),version=tenant_branding.version+1`, int64(a.Tenant), img, by); err != nil {
		platform.Error(w, 500, "Could not save the image")
		return
	}
	action := "tenancy.branding.upload"
	if !upload {
		action = "tenancy.branding.remove"
	}
	if err := entry(ctx, tx, a.Tenant, platform.Entry(r, action, col, "success", details)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the image")
		return
	}
	m.GetBranding(w, r)
}

// GetBrandAsset serves the tenant's logo or icon to its members.
func (m *Module) GetBrandAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	m.serveAsset(w, r, a.Tenant, "private")
}

// serveAsset writes a stored image: always PNG (it was re-encoded on
// upload), never sniffed, in a sandbox that runs nothing.
func (m *Module) serveAsset(w http.ResponseWriter, r *http.Request, id tenant.ID, cache string) {
	col, known := brandAssets[r.PathValue("asset")]
	if !known {
		platform.Error(w, 404, "Not found")
		return
	}
	var img []byte
	var version int
	if err := m.DB.QueryRow(r.Context(), `SELECT `+col+`,version FROM tenant_branding WHERE tenant_id=$1 AND `+col+` IS NOT NULL`, int64(id)).Scan(&img, &version); err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	// The address is the same in every tenant (the tenant is a header), so
	// the tag names the tenant and the cache varies by the header.
	etag := `"t` + id.String() + `-` + col + `-` + strconv.Itoa(version) + `"`
	h := w.Header()
	h.Set("Vary", Header)
	h.Set("Content-Type", "image/png")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", cache+", max-age=300")
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(img)
}
