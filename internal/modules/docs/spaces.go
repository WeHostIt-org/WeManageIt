package docs

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// Settings are the Docs workspace's settings, one set per tenant.
type Settings struct {
	// CreateRole is the lowest instance role that may create spaces.
	CreateRole string `json:"createRole"`
	// DefaultVisibility is what a new space starts as: restricted or
	// internal. Public is always a choice made on the space.
	DefaultVisibility string `json:"defaultVisibility"`
	MaxPageKB         int    `json:"maxPageKb"`
	MaxImageMB        int    `json:"maxImageMb"`
	// MaxPageImagesMB and MaxSpaceImagesMB cap the images one page and one
	// space hold in all.
	MaxPageImagesMB  int `json:"maxPageImagesMb"`
	MaxSpaceImagesMB int `json:"maxSpaceImagesMb"`
	AutosaveSeconds  int `json:"autosaveSeconds"`
	// SearchLanguage is the language search reads words in (stemming and
	// stop words); simple reads every word as written.
	SearchLanguage string `json:"searchLanguage"`
	// TocMinHeadings is how many headings a page needs before it shows
	// On This Page (0: never).
	TocMinHeadings int `json:"tocMinHeadings"`
	// FileTypes are the kinds of file (by extension) pages may hold besides
	// images; MaxFileMB is the largest.
	FileTypes []string `json:"fileTypes"`
	MaxFileMB int      `json:"maxFileMb"`
	// SvgImages lets pages hold SVG pictures, cleaned of anything active.
	SvgImages bool `json:"svgImages"`
	// OptimiseImages stores a smaller copy of large PNG and JPEG images,
	// at most MaxImageWidth wide and without their metadata, to show on
	// the page; the original stays available.
	OptimiseImages bool `json:"optimiseImages"`
	MaxImageWidth  int  `json:"maxImageWidth"`
	// ScannerAddress is the installation's malware scanner (clamd,
	// host:port) every upload is checked with; empty for none. Only an
	// administrator of the whole installation sees and sets it; everyone
	// else sees ScannerInstalled. ScannerMaxMB is the largest file it
	// checks: larger files are not scanned. ScannerRequired (per tenant)
	// refuses uploads the scanner did not check.
	ScannerAddress   string `json:"scannerAddress"`
	ScannerInstalled bool   `json:"scannerInstalled"`
	ScannerMaxMB     int    `json:"scannerMaxMb"`
	ScannerRequired  bool   `json:"scannerRequired"`
	// UnscannedDownload is who may download files the scanner did not
	// check: restricted (the person who added it and the page's
	// administrators) or readers (everyone who may read the page).
	UnscannedDownload string    `json:"unscannedDownload"`
	Version           int       `json:"version"`
	UpdatedBy         string    `json:"updatedBy"`
	UpdatedAt         time.Time `json:"updatedAt"`
	// CanCreateSpaces and CanManage describe the caller; CanSetScanner says
	// they administer the whole installation.
	CanCreateSpaces bool `json:"canCreateSpaces"`
	CanManage       bool `json:"canManage"`
	CanSetScanner   bool `json:"canSetScanner"`
	// Tenant says these are the Docs of a tenant, where live blocks, linked
	// assets, Runbooks, imports, Git sync and Route Through do not exist.
	Tenant bool `json:"tenant"`
	// Jobs is the background work still to do, for administrators.
	Jobs *JobProgress `json:"jobs,omitempty"`
}

// SettingsInput changes the settings.
type SettingsInput struct {
	CreateRole        string   `json:"createRole"`
	DefaultVisibility string   `json:"defaultVisibility"`
	MaxPageKB         int      `json:"maxPageKb"`
	MaxImageMB        int      `json:"maxImageMb"`
	MaxPageImagesMB   int      `json:"maxPageImagesMb"`
	MaxSpaceImagesMB  int      `json:"maxSpaceImagesMb"`
	AutosaveSeconds   int      `json:"autosaveSeconds"`
	SearchLanguage    string   `json:"searchLanguage"`
	TocMinHeadings    int      `json:"tocMinHeadings"`
	FileTypes         []string `json:"fileTypes"`
	MaxFileMB         int      `json:"maxFileMb"`
	SvgImages         bool     `json:"svgImages"`
	OptimiseImages    bool     `json:"optimiseImages"`
	MaxImageWidth     int      `json:"maxImageWidth"`
	// ScannerAddress and ScannerMaxMB are for administrators of the whole
	// installation; others leave the address empty (0 keeps the size).
	ScannerAddress    string `json:"scannerAddress"`
	ScannerMaxMB      int    `json:"scannerMaxMb"`
	ScannerRequired   bool   `json:"scannerRequired"`
	UnscannedDownload string `json:"unscannedDownload"`
	Version           int    `json:"version"`
}

// searchLanguages are the languages search may read words in.
var searchLanguages = map[string]bool{"simple": true, "english": true, "danish": true, "dutch": true, "finnish": true, "french": true, "german": true, "italian": true, "norwegian": true, "portuguese": true, "spanish": true, "swedish": true}

func roleRank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "admin": 3}[role]
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	t := tenantOf(ctx)
	if !platform.DatabaseReadOnly(ctx) {
		if _, err := m.DB.Exec(ctx, `INSERT INTO docs_settings(id,tenant_id) VALUES($1,$2) ON CONFLICT(tenant_id) DO NOTHING`, platform.ID(), t); err != nil {
			return Settings{}, err
		}
	}
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT create_role,default_visibility,max_page_kb,max_image_mb,max_page_images_mb,max_space_images_mb,autosave_seconds,version,updated_by,updated_at,
 search_language,toc_min_headings,file_types,max_file_mb,svg_images,optimise_images,max_image_width,scanner_required,unscanned_download FROM docs_settings WHERE tenant_id=$1`, t).
		Scan(&s.CreateRole, &s.DefaultVisibility, &s.MaxPageKB, &s.MaxImageMB, &s.MaxPageImagesMB, &s.MaxSpaceImagesMB, &s.AutosaveSeconds, &s.Version, &s.UpdatedBy, &s.UpdatedAt,
			&s.SearchLanguage, &s.TocMinHeadings, &s.FileTypes, &s.MaxFileMB, &s.SvgImages, &s.OptimiseImages, &s.MaxImageWidth, &s.ScannerRequired, &s.UnscannedDownload)
	if err != nil {
		return s, err
	}
	// The scanner is the installation's.
	addr, maxMB, _ := m.scanner(ctx)
	s.ScannerInstalled, s.ScannerMaxMB = addr != "", maxMB
	return s, nil
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context())
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	u := platform.CurrentUser(r)
	s.CanCreateSpaces = roleRank(roleHere(r.Context(), u)) >= roleRank(s.CreateRole)
	s.CanManage = administers(r.Context(), u)
	s.Tenant = tenant.Of(r.Context()) != tenant.Platform
	if s.CanSetScanner = installAdmin(r.Context()); s.CanSetScanner {
		s.ScannerAddress, _, _ = m.scanner(r.Context())
	}
	if s.CanManage {
		if p, err := m.progress(r.Context()); err == nil {
			s.Jobs = &p
		}
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !administers(r.Context(), platform.CurrentUser(r)) {
		platform.Error(w, 403, "Only administrators change Docs settings")
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case roleRank(in.CreateRole) == 0:
		platform.Error(w, 400, "createRole is viewer, operator or admin")
		return
	case in.DefaultVisibility != "restricted" && in.DefaultVisibility != "internal":
		platform.Error(w, 400, "defaultVisibility is restricted or internal")
		return
	case in.MaxPageKB < 16 || in.MaxPageKB > 1536:
		platform.Error(w, 400, "maxPageKb is between 16 and 1536")
		return
	case in.MaxImageMB < 1 || in.MaxImageMB > 20:
		platform.Error(w, 400, "maxImageMb is between 1 and 20")
		return
	case in.MaxPageImagesMB < 1 || in.MaxPageImagesMB > 1024:
		platform.Error(w, 400, "maxPageImagesMb is between 1 and 1024")
		return
	case in.MaxSpaceImagesMB < 10 || in.MaxSpaceImagesMB > 102400:
		platform.Error(w, 400, "maxSpaceImagesMb is between 10 and 102400")
		return
	case in.MaxPageImagesMB > in.MaxSpaceImagesMB:
		platform.Error(w, 400, "The images per page cannot pass the images per space")
		return
	case in.AutosaveSeconds < 2 || in.AutosaveSeconds > 120:
		platform.Error(w, 400, "autosaveSeconds is between 2 and 120")
		return
	case !searchLanguages[in.SearchLanguage]:
		platform.Error(w, 400, "searchLanguage is not one search can read")
		return
	case in.TocMinHeadings < 0 || in.TocMinHeadings > 20:
		platform.Error(w, 400, "tocMinHeadings is between 0 and 20")
		return
	case in.MaxFileMB < 1 || in.MaxFileMB > 100:
		platform.Error(w, 400, "maxFileMb is between 1 and 100")
		return
	case in.MaxImageWidth < 640 || in.MaxImageWidth > 8000:
		platform.Error(w, 400, "maxImageWidth is between 640 and 8000")
		return
	case in.UnscannedDownload != "" && in.UnscannedDownload != "restricted" && in.UnscannedDownload != "readers":
		platform.Error(w, 400, "unscannedDownload is restricted or readers")
		return
	case in.ScannerMaxMB < 0 || in.ScannerMaxMB > 1024:
		platform.Error(w, 400, "scannerMaxMb is between 1 and 1024")
		return
	}
	types, err := cleanFileTypes(in.FileTypes)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The scanner is the installation's: only an administrator of the
	// whole installation names it; tenants use it and cannot name one.
	scanner := strings.TrimSpace(in.ScannerAddress)
	setScanner := installAdmin(r.Context())
	if !setScanner && (scanner != "" || in.ScannerMaxMB != 0) {
		platform.Error(w, 403, "Only an administrator of the whole installation sets the malware scanner")
		return
	}
	if err := checkScannerAddress(scanner); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	before, err := m.settings(r.Context())
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	if in.UnscannedDownload == "" {
		in.UnscannedDownload = before.UnscannedDownload
	}
	t := tenantOf(r.Context())
	err = pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE docs_settings SET create_role=$2,default_visibility=$3,max_page_kb=$4,max_image_mb=$5,autosave_seconds=$6,version=version+1,updated_by=$7,updated_at=now(),max_page_images_mb=$9,max_space_images_mb=$10,
 search_language=$11,toc_min_headings=$12,file_types=$13,max_file_mb=$14,svg_images=$15,optimise_images=$16,max_image_width=$17,scanner_required=$19,unscanned_download=$22,
 scanner_address=CASE WHEN $20 THEN $18 ELSE scanner_address END,scanner_max_mb=CASE WHEN $20 AND $21>0 THEN $21 ELSE scanner_max_mb END
 WHERE tenant_id=$1 AND version=$8`, t, in.CreateRole, in.DefaultVisibility, in.MaxPageKB, in.MaxImageMB, in.AutosaveSeconds, platform.CurrentUser(r).Username, in.Version, in.MaxPageImagesMB, in.MaxSpaceImagesMB,
			in.SearchLanguage, in.TocMinHeadings, types, in.MaxFileMB, in.SvgImages, in.OptimiseImages, in.MaxImageWidth, scanner, in.ScannerRequired, setScanner, in.ScannerMaxMB, in.UnscannedDownload)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone else changed the Docs settings; reload and try again")
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	// A new search language reads every page again, in small batches after
	// this commit (jobs.go); pages written meanwhile are read in the new
	// language as they are written.
	if before.SearchLanguage != in.SearchLanguage {
		m.wakeUp()
	}
	m.audit(r, "docs.settings.update", "docs")
	m.getSettings(w, r)
}

// Space is a space of pages.
type Space struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	// Visibility is restricted (only the people and groups given access),
	// internal (everyone signed in may read it) or public (readable by
	// everyone signed in, and may be published as a public site once
	// public sites exist; nothing is published by this setting).
	Visibility string     `json:"visibility"`
	OwnerID    string     `json:"ownerId"`
	OwnerName  string     `json:"ownerName"`
	HomePageID string     `json:"homePageId,omitempty"`
	Version    int        `json:"version"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	DeletedAt  *time.Time `json:"deletedAt,omitempty"`
	DeletedBy  string     `json:"deletedBy,omitempty"`
	// Workspaces are the ids of the other workspaces it lists in, such as
	// infrastructure.
	Workspaces []string `json:"workspaces"`
	// Access is the caller's level: view, edit or admin.
	Access string `json:"access"`
	// Pages counts the live pages the caller may read.
	Pages int `json:"pages"`
}

// SpaceInput creates or changes a space.
type SpaceInput struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Visibility  string `json:"visibility"`
	OwnerID     string `json:"ownerId"`
	HomePageID  string `json:"homePageId"`
	Version     int    `json:"version"`
	// Workspaces are the ids of the workspaces it lists in too, such as
	// infrastructure; a change that leaves them out keeps them.
	Workspaces *[]string `json:"workspaces,omitempty"`
}

// Version is the version a change was made against.
type Version struct {
	Version int `json:"version"`
}

const spaceColumns = `id::text,key,name,description,icon,visibility,owner_id,owner_name,COALESCE(home_page_id::text,''),version,created_by,created_at,updated_at,deleted_at,deleted_by,workspaces`

func scanSpace(row pgx.Row) (spaceRow, error) {
	var s spaceRow
	err := row.Scan(&s.ID, &s.Key, &s.Name, &s.Description, &s.Icon, &s.Visibility, &s.OwnerID, &s.OwnerName, &s.HomePageID, &s.Version, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt, &s.DeletedAt, &s.DeletedBy, &s.Workspaces)
	s.deleted = s.DeletedAt != nil
	return s, err
}

// spaceByRef finds a space of the caller's tenant by ID or key.
func (m *Module) spaceByRef(ctx context.Context, ref string) (spaceRow, error) {
	return m.spaceByRefWith(ctx, m.DB, ref)
}

func (m *Module) spaceByRefWith(ctx context.Context, q querier, ref string) (spaceRow, error) {
	col := "key"
	if uuidPattern.MatchString(ref) {
		col = "id::text"
	} else if !keyPattern.MatchString(ref) {
		return spaceRow{}, errNotFound
	}
	s, err := scanSpace(q.QueryRow(ctx, `SELECT `+spaceColumns+` FROM docs_spaces WHERE tenant_id=$1 AND `+col+`=$2`, tenantOf(ctx), ref))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errNotFound
	}
	return s, err
}

// view is the space as the caller sees it, or errNotFound.
func (w *world) view() (Space, error) {
	level := w.spaceLevel()
	readable := 0
	for id, n := range w.nodes {
		if !n.Deleted && w.level(id) >= View {
			readable++
		}
	}
	// A person given access to some pages only still sees the space, so
	// they can reach those pages.
	if level < View && readable == 0 {
		return Space{}, errNotFound
	}
	s := w.space.Space
	s.Access = level.String()
	if level < View {
		s.Access = "pages"
	}
	s.Pages = readable
	if s.HomePageID != "" {
		if n := w.nodes[s.HomePageID]; n == nil || n.Deleted || w.level(s.HomePageID) < View {
			s.HomePageID = ""
		}
	}
	return s, nil
}

func (m *Module) listSpaces(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	deleted := r.URL.Query().Get("deleted") == "true"
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM docs_spaces WHERE tenant_id=$1 AND (deleted_at IS NOT NULL)=$2 ORDER BY lower(name),id`, tenantOf(ctx), deleted)
	if err != nil {
		fail(w, err, "Spaces")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Spaces")
		return
	}
	v := m.viewer(r)
	out := []Space{}
	for _, id := range ids {
		wd, err := m.loadWorld(ctx, v, id, deleted)
		if err != nil {
			continue
		}
		// Deleted spaces are listed to those who may restore them.
		if deleted {
			if wd.spaceLevel() == Admin {
				s := wd.space.Space
				s.Access = "admin"
				out = append(out, s)
			}
			continue
		}
		if s, err := wd.view(); err == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSpace(w http.ResponseWriter, r *http.Request) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	s, err := wd.view()
	if err != nil {
		fail(w, err, "Space")
		return
	}
	platform.JSON(w, 200, s)
}

func checkSpace(in *SpaceInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Key = strings.TrimSpace(in.Key)
	if in.Icon == "" {
		in.Icon = "book"
	}
	switch {
	case in.Name == "" || len([]rune(in.Name)) > 120:
		return refuse(400, "Name the space, in at most 120 characters")
	case !keyPattern.MatchString(in.Key):
		return refuse(400, "The key is 1 to 40 lowercase letters, digits and hyphens, starting and ending with a letter or digit")
	case len([]rune(in.Description)) > 500:
		return refuse(400, "Keep the description to 500 characters")
	case !iconPattern.MatchString(in.Icon) || !Icons[in.Icon]:
		return refuse(400, "Choose one of the offered icons")
	case in.Visibility != "restricted" && in.Visibility != "internal" && in.Visibility != "public":
		return refuse(400, "visibility is restricted, internal or public")
	}
	if in.Workspaces != nil {
		list, err := pluginkit.CleanAreas(*in.Workspaces)
		if err != nil {
			return refuse(400, err.Error())
		}
		in.Workspaces = &list
	}
	return nil
}

// Icons are the icons a space may have (lucide names the web app draws).
var Icons = map[string]bool{"book": true, "book-open": true, "notebook": true, "library": true, "file-text": true, "folder": true,
	"server": true, "shield": true, "wrench": true, "life-buoy": true, "users": true, "graduation-cap": true, "rocket": true,
	"lightbulb": true, "globe": true, "database": true, "cloud": true, "code": true, "clipboard-list": true, "map": true}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (m *Module) createSpace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, err := m.settings(ctx)
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	u := platform.CurrentUser(r)
	if roleRank(roleHere(ctx, u)) < roleRank(st.CreateRole) {
		platform.Error(w, 403, "Your role may not create spaces; an administrator chooses who may in Docs settings")
		return
	}
	var in SpaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Key == "" {
		in.Key = Slugify(in.Name, 40)
	}
	if in.Visibility == "" {
		in.Visibility = st.DefaultVisibility
	}
	if err := checkSpace(&in); err != nil {
		fail(w, err, "Space")
		return
	}
	id := platform.ID()
	_, err = m.DB.Exec(ctx, `INSERT INTO docs_spaces(id,tenant_id,key,name,description,icon,visibility,owner_id,owner_name,created_by,workspaces) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,COALESCE($10::text[],'{}'))`,
		id, tenantOf(ctx), in.Key, in.Name, in.Description, in.Icon, in.Visibility, u.ID, u.Username, in.Workspaces)
	if uniqueViolation(err) {
		platform.Error(w, 409, "That key is not available; choose another")
		return
	}
	if err != nil {
		fail(w, err, "Space")
		return
	}
	m.audit(r, "docs.space.create", id)
	r.SetPathValue("space", id)
	m.writeSpace(w, r, 201)
}

// writeSpace answers the space as the caller now sees it.
func (m *Module) writeSpace(w http.ResponseWriter, r *http.Request, status int) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), true)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	s := wd.space.Space
	s.Access = wd.spaceLevel().String()
	if v, err := wd.view(); err == nil {
		s = v
	}
	platform.JSON(w, status, s)
}

func (m *Module) updateSpace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.loadWorld(ctx, m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	if wd.spaceLevel() < Admin {
		platform.Error(w, 403, "Only the space's administrators change it")
		return
	}
	var in SpaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSpace(&in); err != nil {
		fail(w, err, "Space")
		return
	}
	owner, ownerName := wd.space.OwnerID, wd.space.OwnerName
	if in.OwnerID != "" && in.OwnerID != owner {
		// Only the owner or an instance administrator hands a space over.
		if !wd.v.Admin && wd.v.UserID != owner {
			platform.Error(w, 403, "Only the owner or an administrator changes the owner")
			return
		}
		if err := m.DB.QueryRow(ctx, `SELECT username FROM users u WHERE id::text=$2 AND status='active' AND `+memberOf, tenantOf(ctx), in.OwnerID).Scan(&ownerName); err != nil {
			platform.Error(w, 400, "The new owner must be an active person")
			return
		}
		owner = in.OwnerID
	}
	var home any
	if in.HomePageID != "" {
		n := wd.nodes[in.HomePageID]
		if n == nil || n.Deleted {
			platform.Error(w, 400, "The home page must be a page of this space")
			return
		}
		home = in.HomePageID
	}
	tag, err := m.DB.Exec(ctx, `UPDATE docs_spaces SET key=$3,name=$4,description=$5,icon=$6,visibility=$7,owner_id=$8,owner_name=$9,home_page_id=$10,workspaces=COALESCE($12::text[],workspaces),version=version+1,updated_at=now()
 WHERE tenant_id=$1 AND id=$2 AND version=$11 AND deleted_at IS NULL`, tenantOf(ctx), wd.space.ID, in.Key, in.Name, in.Description, in.Icon, in.Visibility, owner, ownerName, home, in.Version, in.Workspaces)
	if uniqueViolation(err) {
		platform.Error(w, 409, "That key is not available; choose another")
		return
	}
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed this space; reload and try again")
		return
	}
	m.audit(r, "docs.space.update", wd.space.ID)
	r.SetPathValue("space", wd.space.ID)
	m.writeSpace(w, r, 200)
}

// deleteSpace moves a space to the trash: nothing is removed, and it can
// be restored with every page as it was.
func (m *Module) deleteSpace(w http.ResponseWriter, r *http.Request) {
	m.spaceTrash(w, r, true)
}

func (m *Module) restoreSpace(w http.ResponseWriter, r *http.Request) {
	m.spaceTrash(w, r, false)
}

func (m *Module) spaceTrash(w http.ResponseWriter, r *http.Request, remove bool) {
	ctx := r.Context()
	wd, err := m.loadWorld(ctx, m.viewer(r), r.PathValue("space"), true)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	// Rights first, then state: a space in the trash, or one the caller may
	// not see, is not found for anyone but its owner and administrators.
	if !wd.v.Admin && wd.v.UserID != wd.space.OwnerID {
		if _, err := wd.view(); err != nil || wd.space.deleted {
			fail(w, errNotFound, "Space")
			return
		}
		platform.Error(w, 403, "Only the space's owner or an administrator deletes or restores it")
		return
	}
	if wd.space.deleted == remove {
		platform.Error(w, 409, map[bool]string{true: "The space is already in the trash", false: "The space is not in the trash"}[remove])
		return
	}
	var in Version
	if !platform.Decode(w, r, &in) {
		return
	}
	sql := `UPDATE docs_spaces SET deleted_at=now(),deleted_by=$3,version=version+1 WHERE tenant_id=$1 AND id=$2 AND version=$4 AND deleted_at IS NULL`
	action := "docs.space.delete"
	if !remove {
		sql = `UPDATE docs_spaces SET deleted_at=NULL,deleted_by='',version=version+1 WHERE tenant_id=$1 AND id=$2 AND version=$4 AND deleted_at IS NOT NULL AND $3::text IS NOT NULL`
		action = "docs.space.restore"
	}
	tag, err := m.DB.Exec(ctx, sql, tenantOf(ctx), wd.space.ID, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed this space; reload and try again")
		return
	}
	m.audit(r, action, wd.space.ID)
	r.SetPathValue("space", wd.space.ID)
	m.writeSpace(w, r, 200)
}

// Principal is someone a rule may apply to.
type Principal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Principals are the groups and people Applies To offers.
type Principals struct {
	Groups []Principal `json:"groups"`
	People []Principal `json:"people"`
}

// principals lists groups and people for administrators of a space or page
// (only they set rights), so names are not handed to everyone.
func (m *Module) principals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	allowed := v.Admin
	if !allowed {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM docs_spaces WHERE tenant_id=$1 AND deleted_at IS NULL`, tenantOf(ctx))
		if err != nil {
			fail(w, err, "People")
			return
		}
		ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range ids {
			wd, err := m.loadWorld(ctx, v, id, false)
			if err != nil {
				continue
			}
			if wd.spaceLevel() == Admin {
				allowed = true
				break
			}
			for pid, n := range wd.nodes {
				if !n.Deleted && wd.level(pid) == Admin {
					allowed = true
					break
				}
			}
			if allowed {
				break
			}
		}
	}
	if !allowed {
		platform.Error(w, 403, "Only administrators of a space or page choose who it applies to")
		return
	}
	out := Principals{Groups: []Principal{}, People: []Principal{}}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM `+groups+` WHERE tenant_id=$1 ORDER BY lower(name)`, tenantOf(ctx)); err == nil {
		out.Groups, _ = pgx.CollectRows(rows, pgx.RowToStructByPos[Principal])
	}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,username FROM users u WHERE status='active' AND `+personOnly(ctx)+memberOf+` ORDER BY lower(username)`, tenantOf(ctx)); err == nil {
		out.People, _ = pgx.CollectRows(rows, pgx.RowToStructByPos[Principal])
	}
	if out.Groups == nil {
		out.Groups = []Principal{}
	}
	if out.People == nil {
		out.People = []Principal{}
	}
	platform.JSON(w, 200, out)
}

// personOnly leaves service and customer accounts out of the platform's
// people. Members of a tenant are people, and confined work may not read
// the whole row of a user.
func personOnly(ctx context.Context) string {
	if tenant.Of(ctx) != tenant.Platform {
		return ""
	}
	return `COALESCE(to_jsonb(u)->>'kind','person')='person' AND `
}

// memberOf limits a query of users u to the people of tenant $1: members
// of a tenant, or for the platform, people who are not only members of
// other tenants.
const memberOf = `(CASE WHEN $1::bigint=1 THEN NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id<>1) OR EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id=1)
 ELSE EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id=$1) END)`

// TrashItem is a page in the trash with the pages deleted with it.
type TrashItem struct {
	PageID    string    `json:"pageId"`
	SpaceID   string    `json:"spaceId"`
	SpaceName string    `json:"spaceName"`
	Title     string    `json:"title"`
	Path      string    `json:"path"`
	Pages     int       `json:"pages"`
	DeletedAt time.Time `json:"deletedAt"`
	DeletedBy string    `json:"deletedBy"`
	// ParentInTrash says the page above it is in the trash too, so it
	// returns with it or at a new place.
	ParentInTrash bool `json:"parentInTrash"`
}

// Trash lists deleted spaces and deleted pages.
type Trash struct {
	Spaces []Space     `json:"spaces"`
	Pages  []TrashItem `json:"pages"`
}

// trash lists what the caller may restore: pages deleted from spaces they
// can open, where they may edit, and spaces they own or administer.
func (m *Module) trash(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t := tenantOf(ctx)
	v := m.viewer(r)
	out := Trash{Spaces: []Space{}, Pages: []TrashItem{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM docs_spaces WHERE tenant_id=$1 ORDER BY lower(name),id`, t)
	if err != nil {
		fail(w, err, "Trash")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Trash")
		return
	}
	for _, id := range ids {
		wd, err := m.loadWorld(ctx, v, id, true)
		if err != nil {
			continue
		}
		if wd.space.deleted {
			if v.Admin || v.UserID == wd.space.OwnerID {
				s := wd.space.Space
				s.Access = "admin"
				out.Spaces = append(out.Spaces, s)
			}
			continue
		}
		prows, err := m.DB.Query(ctx, `SELECT id::text,title,deleted_at,deleted_by,deleted_batch::text FROM docs_pages WHERE tenant_id=$1 AND space_id=$2 AND deleted_root ORDER BY deleted_at DESC`, t, wd.space.ID)
		if err != nil {
			continue
		}
		type root struct {
			id, title, by, batch string
			at                   time.Time
		}
		var roots []root
		for prows.Next() {
			var x root
			if prows.Scan(&x.id, &x.title, &x.at, &x.by, &x.batch) == nil {
				roots = append(roots, x)
			}
		}
		prows.Close()
		for _, x := range roots {
			// Listed exactly when the caller may restore it.
			if wd.level(x.id) < Edit {
				continue
			}
			ids, err := m.batchOf(ctx, m.DB, x.batch)
			if err != nil || !wd.mayRestore(ids) {
				continue
			}
			item := TrashItem{PageID: x.id, SpaceID: wd.space.ID, SpaceName: wd.space.Name, Title: x.title, Path: wd.shownPath(x.id), Pages: len(ids), DeletedAt: x.at, DeletedBy: x.by}
			if n := wd.nodes[x.id]; n != nil && n.ParentID != "" {
				if pn := wd.nodes[n.ParentID]; pn == nil || pn.Deleted {
					item.ParentInTrash = true
				}
			}
			out.Pages = append(out.Pages, item)
		}
	}
	sort.SliceStable(out.Pages, func(i, j int) bool { return out.Pages[i].DeletedAt.After(out.Pages[j].DeletedAt) })
	platform.JSON(w, 200, out)
}
