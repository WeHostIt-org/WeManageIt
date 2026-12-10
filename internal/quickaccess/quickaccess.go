// Package quickaccess holds each person's Quick Access favourites: the
// pages they starred and the views they pinned, in their own order, and
// the administrator's default favourites (defaults.go). An entry
// names a page by its stable Sections key (workspace/page, such as
// observe/alert-rules; web/src/lib/sections.ts makes the keys from the web's
// page registry), never by its link, so it follows the page when the page is
// renamed or moved. A view also keeps an in-app link.
//
// A favourite is a shortcut, not a permission: it never grants access, and
// an entry whose page is gone or no longer open to the person is shown as
// unavailable, never deleted for them. Like Sections, these are personal
// preferences, so changes are not audited; the administrator's defaults
// are, like section policies.
package quickaccess

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// Schema adds the entries and the person's Recent list length. Rows go with
// their account.
const Schema = `
CREATE TABLE IF NOT EXISTS quick_access(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('page','view')),page_key text NOT NULL CHECK(page_key ~ '^[a-z0-9-]{1,60}/[a-z0-9-]{1,60}$'),
 href text NOT NULL DEFAULT '',label text NOT NULL DEFAULT '',position integer NOT NULL DEFAULT 0,created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS quick_access_page ON quick_access(user_id,page_key) WHERE kind='page';
CREATE UNIQUE INDEX IF NOT EXISTS quick_access_view ON quick_access(user_id,href) WHERE kind='view';
ALTER TABLE users ADD COLUMN IF NOT EXISTS quick_access_recent integer NOT NULL DEFAULT 5;
CREATE TABLE IF NOT EXISTS quick_access_defaults(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),scope text NOT NULL CHECK(scope IN ('instance','group','user')),
 scope_id text NOT NULL DEFAULT '',kind text NOT NULL CHECK(kind IN ('page','view')),page_key text NOT NULL CHECK(page_key ~ '^[a-z0-9-]{1,60}/[a-z0-9-]{1,60}$'),
 href text NOT NULL DEFAULT '',label text NOT NULL DEFAULT '',position integer NOT NULL DEFAULT 0,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS quick_access_defaults_page ON quick_access_defaults(scope,scope_id,page_key) WHERE kind='page';
CREATE UNIQUE INDEX IF NOT EXISTS quick_access_defaults_view ON quick_access_defaults(scope,scope_id,href) WHERE kind='view';
CREATE TABLE IF NOT EXISTS quick_access_seeded(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,default_id uuid NOT NULL,
 seeded_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(user_id,default_id));
`

// The kinds of entry.
const (
	Page = "page"
	View = "view"
)

// DefaultLimit is how many entries a person may keep unless the instance
// administrator sets another number (Settings, Workspace).
const (
	DefaultLimit = 100
	MinLimit     = 10
	MaxLimit     = 1000
	// DefaultRecent is how many recently opened pages the Quick Access menu
	// lists under the favourites; MaxRecent the most a person may choose.
	DefaultRecent = 5
	MaxRecent     = 20
	maxLabel      = 80
	maxHref       = 2000
)

// Limit is the cap to apply: the administrator's setting, or the default
// when it is unset or out of range.
func Limit(setting int) int {
	if setting < MinLimit || setting > MaxLimit {
		return DefaultLimit
	}
	return setting
}

// InstanceLimit reads the administrator's cap (the general settings'
// quickAccessLimit) and applies Limit to it.
func InstanceLimit(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) int {
	var limit int
	_ = q.QueryRow(ctx, `SELECT COALESCE((value->>'quickAccessLimit')::int,0) FROM settings WHERE key='general'`).Scan(&limit)
	return Limit(limit)
}

// Item is one favourite.
type Item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// PageKey is the page's Sections key, workspace/page.
	PageKey string `json:"pageKey"`
	// Href is a view's in-app link (#observe/explore?…); empty for a page.
	Href string `json:"href,omitempty"`
	// Label is the person's own name for it; empty shows the page's title.
	Label string `json:"label,omitempty"`
	// Position orders the entries of one workspace, from 0.
	Position int `json:"position"`
	// HiddenByAdmin says an administrator set the page or its workspace to
	// Always Hidden for the person: the entry is kept but not shown. A
	// person's own hiding does not hide a favourite.
	HiddenByAdmin bool      `json:"hiddenByAdmin,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Workspace is the workspace part of the entry's page key.
func (i Item) Workspace() string { ws, _, _ := strings.Cut(i.PageKey, "/"); return ws }

// List is a person's Quick Access.
type List struct {
	Items []Item `json:"items"`
	// Limit is the most entries they may keep.
	Limit int `json:"limit"`
	// Recent is how many recently opened pages the menu lists.
	Recent int `json:"recent"`
}

// Input adds an entry, or names one in a full save (ID keeps an existing
// entry's creation time).
type Input struct {
	ID      string `json:"id,omitempty"`
	Kind    string `json:"kind"`
	PageKey string `json:"pageKey"`
	Href    string `json:"href,omitempty"`
	Label   string `json:"label,omitempty"`
}

// Save replaces the whole list: its order is the order of items, workspace
// by workspace. Recent, when set, changes the Recent list's length.
type Save struct {
	Items  []Input `json:"items"`
	Recent *int    `json:"recent,omitempty"`
}

// Rename sets an entry's label; empty goes back to the page's title.
type Rename struct {
	Label string `json:"label"`
}

// Move places an entry at position among its workspace's entries.
type Move struct {
	Position int `json:"position"`
}

// Errors the API answers with 400, 404 or 409.
var (
	ErrKind      = errors.New("kind must be page or view")
	ErrPageKey   = errors.New("pageKey must name a page as workspace/page, such as observe/alert-rules, in a workspace this server has")
	ErrHref      = errors.New("href must be a link inside WeManageIt: a path starting with / or a link starting with #, without a scheme or host")
	ErrPageHref  = errors.New("A page entry takes no href; pin a view to keep a link")
	ErrLabel     = errors.New("Use a label of up to 80 characters on one line")
	ErrSecret    = errors.New("Labels and links must not hold API keys, tokens, passwords or other secrets")
	ErrDuplicate = errors.New("That is already in your Quick Access")
	ErrNotFound  = errors.New("Quick Access entry not found")
	ErrRecent    = errors.New("recent must be from 0 to 20")
)

// LimitError says the person has as many entries as they may keep.
type LimitError struct{ Limit int }

func (e LimitError) Error() string {
	return "Quick Access holds at most " + strconv.Itoa(e.Limit) + " entries. Remove one to add another."
}

var pageKeyPattern = regexp.MustCompile(`^[a-z0-9-]{1,60}/[a-z0-9-]{1,60}$`)

// ValidPageKey says whether k names a page in one of the workspaces this
// server has. Core does not keep the web's list of pages: an entry for a
// page the web no longer has is kept and shown as unavailable.
func ValidPageKey(k string) bool {
	if !pageKeyPattern.MatchString(k) || !sections.ValidKey(k) {
		return false
	}
	ws, _, _ := strings.Cut(k, "/")
	return pluginkit.ValidArea(ws)
}

// sensitive are words that, as a query parameter's name, carry a secret.
var sensitive = regexp.MustCompile(`(?i)(token|secret|password|passwd|pwd|api[-_]?key|apikey|auth|session|credential|private[-_]?key|signature|sig)$`)

// secretShaped finds text that looks like a credential: WeManageIt API
// keys, bearer tokens, JWTs and common provider tokens.
var secretShaped = regexp.MustCompile(`(?i)(\bwmi_[a-z0-9_-]{8,}|\bbearer\s+[a-z0-9._~+/-]{8,}|\beyJ[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}|\b(ghp|gho|ghs|glpat|xox[abpr])[-_][a-z0-9_-]{8,}|-----BEGIN)`)

// ValidHref checks a view's link: an in-app path or fragment only. Absolute
// URLs, protocol-relative links (//host), backslashes, javascript: and any
// other scheme, spaces and control characters are refused, as are query
// parameters named like secrets.
func ValidHref(h string) error {
	if h == "" || len(h) > maxHref || !utf8.ValidString(h) {
		return ErrHref
	}
	if strings.IndexFunc(h, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 || strings.Contains(h, `\`) {
		return ErrHref
	}
	switch {
	case strings.HasPrefix(h, "#"):
	case strings.HasPrefix(h, "/") && !strings.HasPrefix(h, "//"):
	default:
		return ErrHref
	}
	// The part before any # must not parse as having a scheme or host.
	path := h
	if i := strings.Index(h, "#"); i >= 0 {
		path = h[:i]
	}
	if path != "" {
		u, err := url.Parse(path)
		if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
			return ErrHref
		}
	}
	if secretShaped.MatchString(h) {
		return ErrSecret
	}
	// Query strings may sit before the fragment or inside it (#page?…).
	for _, part := range strings.Split(h, "?")[1:] {
		part, _, _ = strings.Cut(part, "#")
		q, err := url.ParseQuery(part)
		if err != nil {
			return ErrHref
		}
		for k := range q {
			if sensitive.MatchString(k) {
				return ErrSecret
			}
		}
	}
	return nil
}

// CleanLabel trims a label and checks it.
func CleanLabel(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxLabel || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", ErrLabel
	}
	if secretShaped.MatchString(s) {
		return "", ErrSecret
	}
	return s, nil
}

// Check validates and cleans one entry.
func (in Input) Check() (Input, error) {
	in.PageKey = strings.TrimSpace(in.PageKey)
	switch in.Kind {
	case Page:
		if in.Href != "" {
			return in, ErrPageHref
		}
	case View:
		if err := ValidHref(in.Href); err != nil {
			return in, err
		}
	default:
		return in, ErrKind
	}
	if !ValidPageKey(in.PageKey) {
		return in, ErrPageKey
	}
	var err error
	in.Label, err = CleanLabel(in.Label)
	return in, err
}

// Querier reads and writes in the database or a transaction.
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Load reads a person's entries, workspace by workspace in their order, and
// marks those an administrator hid from them.
func Load(ctx context.Context, q Querier, userID string, limit int) (List, error) {
	out := List{Items: []Item{}, Limit: limit, Recent: DefaultRecent}
	_ = q.QueryRow(ctx, `SELECT quick_access_recent FROM users WHERE id::text=$1`, userID).Scan(&out.Recent)
	rows, err := q.Query(ctx, `SELECT id::text,kind,page_key,href,label,position,created_at FROM quick_access WHERE user_id::text=$1
 ORDER BY split_part(page_key,'/',1),position,created_at,id`, userID)
	if err != nil {
		return out, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Item, error) {
		var i Item
		return i, row.Scan(&i.ID, &i.Kind, &i.PageKey, &i.Href, &i.Label, &i.Position, &i.CreatedAt)
	})
	if err != nil {
		return out, err
	}
	if len(items) > 0 {
		if e, err := sections.ForUser(ctx, q, userID); err == nil {
			for n := range items {
				items[n].HiddenByAdmin = HiddenByAdmin(e, items[n].PageKey)
			}
		}
		out.Items = items
	}
	return out, nil
}

// HiddenByAdmin is the rule for showing a favourite against Sections: a
// person's own hiding never hides a page they starred, an administrator's
// Always Hidden (on the page or its workspace) always does.
func HiddenByAdmin(e sections.Effective, pageKey string) bool { return e.AlwaysHidden(pageKey) }

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// Add appends an entry to the end of its workspace's entries.
func Add(ctx context.Context, tx pgx.Tx, userID string, in Input, limit int) (string, error) {
	in, err := in.Check()
	if err != nil {
		return "", err
	}
	// One person's writes queue behind each other, so the cap holds.
	if _, err = tx.Exec(ctx, `SELECT 1 FROM users WHERE id::text=$1 FOR UPDATE`, userID); err != nil {
		return "", err
	}
	var count, next int
	if err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(position) FILTER (WHERE split_part(page_key,'/',1)=split_part($2,'/',1)),-1)+1
 FROM quick_access WHERE user_id::text=$1`, userID, in.PageKey).Scan(&count, &next); err != nil {
		return "", err
	}
	if count >= limit {
		return "", LimitError{limit}
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO quick_access(user_id,kind,page_key,href,label,position) VALUES($1::uuid,$2,$3,$4,$5,$6) RETURNING id::text`,
		userID, in.Kind, in.PageKey, in.Href, in.Label, next).Scan(&id)
	if uniqueViolation(err) {
		return "", ErrDuplicate
	}
	return id, err
}

// SetLabel renames one of the person's entries.
func SetLabel(ctx context.Context, q Querier, userID, id, label string) error {
	label, err := CleanLabel(label)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `UPDATE quick_access SET label=$3 WHERE user_id::text=$1 AND id::text=$2`, userID, id, label)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Remove takes one of the person's entries out of their Quick Access.
func Remove(ctx context.Context, tx pgx.Tx, userID, id string) error {
	var ws string
	err := tx.QueryRow(ctx, `DELETE FROM quick_access WHERE user_id::text=$1 AND id::text=$2 RETURNING split_part(page_key,'/',1)`, userID, id).Scan(&ws)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return renumber(ctx, tx, userID, ws)
}

// renumber closes the gaps in one workspace's positions.
func renumber(ctx context.Context, tx pgx.Tx, userID, ws string) error {
	_, err := tx.Exec(ctx, `UPDATE quick_access q SET position=o.n FROM (SELECT id,row_number() OVER (ORDER BY position,created_at,id)-1 AS n
 FROM quick_access WHERE user_id::text=$1 AND split_part(page_key,'/',1)=$2) o WHERE q.id=o.id AND q.position<>o.n`, userID, ws)
	return err
}

// MoveTo places one entry at position among its workspace's entries
// (clamped to the ends).
func MoveTo(ctx context.Context, tx pgx.Tx, userID, id string, position int) error {
	var ws string
	err := tx.QueryRow(ctx, `SELECT split_part(page_key,'/',1) FROM quick_access WHERE user_id::text=$1 AND id::text=$2 FOR UPDATE`, userID, id).Scan(&ws)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id::text FROM quick_access WHERE user_id::text=$1 AND split_part(page_key,'/',1)=$2 ORDER BY position,created_at,id`, userID, ws)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(s string) bool { return s == id })
	position = max(0, min(position, len(ids)))
	ids = slices.Insert(ids, position, id)
	for n, x := range ids {
		if _, err = tx.Exec(ctx, `UPDATE quick_access SET position=$3 WHERE user_id::text=$1 AND id::text=$2`, userID, x, n); err != nil {
			return err
		}
	}
	return nil
}

// Replace stores the whole list in the order given: entries the list no
// longer names are removed, entries it names by ID keep their creation time.
func Replace(ctx context.Context, tx pgx.Tx, userID string, in Save, limit int) error {
	if in.Recent != nil && (*in.Recent < 0 || *in.Recent > MaxRecent) {
		return ErrRecent
	}
	if len(in.Items) > limit {
		return LimitError{limit}
	}
	clean := make([]Input, 0, len(in.Items))
	pages, views := map[string]bool{}, map[string]bool{}
	for _, it := range in.Items {
		c, err := it.Check()
		if err != nil {
			return err
		}
		seen := pages
		key := c.PageKey
		if c.Kind == View {
			seen, key = views, c.Href
		}
		if seen[key] {
			return ErrDuplicate
		}
		seen[key] = true
		clean = append(clean, c)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id::text=$1 FOR UPDATE`, userID); err != nil {
		return err
	}
	created := map[string]time.Time{}
	rows, err := tx.Query(ctx, `SELECT id::text,created_at FROM quick_access WHERE user_id::text=$1`, userID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var at time.Time
		if rows.Scan(&id, &at) == nil {
			created[id] = at
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM quick_access WHERE user_id::text=$1`, userID); err != nil {
		return err
	}
	positions := map[string]int{}
	now := time.Now()
	for _, c := range clean {
		ws, _, _ := strings.Cut(c.PageKey, "/")
		at, kept := created[c.ID]
		id := c.ID
		if !kept {
			at, id = now, ""
		}
		if _, err = tx.Exec(ctx, `INSERT INTO quick_access(id,user_id,kind,page_key,href,label,position,created_at)
 VALUES(COALESCE(NULLIF($1,'')::uuid,gen_random_uuid()),$2::uuid,$3,$4,$5,$6,$7,$8)`, id, userID, c.Kind, c.PageKey, c.Href, c.Label, positions[ws], at); err != nil {
			return err
		}
		positions[ws]++
	}
	if in.Recent != nil {
		_, err = tx.Exec(ctx, `UPDATE users SET quick_access_recent=$2 WHERE id::text=$1`, userID, *in.Recent)
	}
	return err
}
