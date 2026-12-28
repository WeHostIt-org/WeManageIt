package fileshare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// Right is File sharing management (docs/design/file-sharing.md §14):
// shares, grants and links on every share, Share Users, File Connections
// and Transfer Jobs; not protocol settings or connectors.
const Right = "files.share"

// Protocols a share may be reached over. web is the File Share page.
var shareProtocols = []string{"web", "sftp", "scp", "webdav", "ftps", "smb", "nfs"}

// Share is a named pointer, with its own permissions, to a place holding
// files.
type Share struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Slug          string     `json:"slug"`
	Description   string     `json:"description"`
	Source        string     `json:"source"`
	EnvironmentID string     `json:"environmentId,omitempty"`
	Server        string     `json:"server,omitempty"`
	Path          string     `json:"path"`
	MountIdentity string     `json:"mountIdentity,omitempty"`
	Volume        string     `json:"volume,omitempty"`
	ConnectionID  string     `json:"connectionId,omitempty"`
	Connection    string     `json:"connection,omitempty"`
	ReadOnly      bool       `json:"readOnly"`
	AllowSystem   bool       `json:"allowSystem"`
	QuotaBytes    *int64     `json:"quotaBytes"`
	UsedBytes     int64      `json:"usedBytes"`
	UsedAt        *time.Time `json:"usedAt"`
	MaxFileBytes  *int64     `json:"maxFileBytes"`
	Protocols     []string   `json:"protocols"`
	ShowHidden    bool       `json:"showHidden"`
	Anonymous     Anonymous  `json:"anonymous"`
	State         string     `json:"state"`
	MountChanged  bool       `json:"mountChanged"`
	CreatedBy     string     `json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	Version       int        `json:"version"`
	// HostManagement and AllowChanges are the server's switches; Writable
	// says whether grants above Read work now, and WritesUnavailable why
	// not.
	HostManagement    bool   `json:"hostManagement"`
	AllowChanges      bool   `json:"allowChanges"`
	Writable          bool   `json:"writable"`
	WritesUnavailable string `json:"writesUnavailable,omitempty"`
	Grants            int    `json:"grants"`
	Links             int    `json:"links"`
	// Manage says whether the caller manages this share (the right, or a
	// Manage grant); Level is the caller's own grant level, if any.
	Manage bool   `json:"manage"`
	Level  string `json:"level,omitempty"`
}

// Anonymous is a share's anonymous access over protocols (phase F5):
// read-only unless Upload, which only an instance administrator turns on.
type Anonymous struct {
	Protocols []string `json:"protocols"`
	Upload    bool     `json:"upload"`
}

// ShareInput creates or changes a share. The source (and its server, path,
// volume or connection) is fixed once created.
type ShareInput struct {
	Name          string     `json:"name"`
	Slug          string     `json:"slug"`
	Description   string     `json:"description"`
	Source        string     `json:"source"`
	EnvironmentID string     `json:"environmentId"`
	Path          string     `json:"path"`
	Volume        string     `json:"volume"`
	ConnectionID  string     `json:"connectionId"`
	ReadOnly      bool       `json:"readOnly"`
	AllowSystem   bool       `json:"allowSystem"`
	QuotaBytes    *int64     `json:"quotaBytes"`
	MaxFileBytes  *int64     `json:"maxFileBytes"`
	Protocols     []string   `json:"protocols"`
	ShowHidden    bool       `json:"showHidden"`
	Anonymous     *Anonymous `json:"anonymous"`
	Version       int        `json:"version"`
}

const shareColumns = `s.id,s.name,s.slug,s.description,s.source,coalesce(s.environment_id::text,''),coalesce(e.name,''),s.path,s.mount_identity,s.volume,
 coalesce(s.connection_id::text,''),coalesce((SELECT fc.name FROM file_connections fc WHERE fc.id=s.connection_id),''),s.read_only,s.allow_system,s.quota_bytes,s.used_bytes,s.used_at,s.max_file_bytes,s.protocols,s.show_hidden,s.anonymous,
 s.state,s.mount_changed,coalesce(cu.username,''),s.created_at,s.updated_at,s.version,
 coalesce((SELECT enabled FROM host_management WHERE environment_id=s.environment_id),false),
 coalesce((SELECT allowed FROM host_file_changes WHERE environment_id=s.environment_id),false),
 (SELECT count(*) FROM file_share_grants g WHERE g.share_id=s.id)`

const shareFrom = ` FROM file_shares s LEFT JOIN environments e ON e.id=s.environment_id LEFT JOIN users cu ON cu.id=s.created_by`

func scanShare(row pgx.Row) (Share, error) {
	var s Share
	var anon []byte
	err := row.Scan(&s.ID, &s.Name, &s.Slug, &s.Description, &s.Source, &s.EnvironmentID, &s.Server, &s.Path, &s.MountIdentity, &s.Volume,
		&s.ConnectionID, &s.Connection, &s.ReadOnly, &s.AllowSystem, &s.QuotaBytes, &s.UsedBytes, &s.UsedAt, &s.MaxFileBytes, &s.Protocols, &s.ShowHidden, &anon,
		&s.State, &s.MountChanged, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt, &s.Version, &s.HostManagement, &s.AllowChanges, &s.Grants)
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal(anon, &s.Anonymous)
	if s.Anonymous.Protocols == nil {
		s.Anonymous.Protocols = []string{}
	}
	s.Writable, s.WritesUnavailable = writable(s)
	return s, nil
}

// writable says whether grants above Read work on a share now, and why
// not.
func writable(s Share) (bool, string) {
	switch {
	case s.ReadOnly:
		return false, "The share is read only"
	case s.Source == "remote":
		return true, ""
	case !s.HostManagement:
		return false, "Host Management is off on " + s.Server
	case !s.AllowChanges:
		return false, "Allow File Changes is off on " + s.Server + ": grants work as Read until an administrator turns it on"
	case s.Source == "volume":
		return false, "Read Only on This Server: the agent never changes Docker's data folder (/var/lib/docker)"
	}
	return true, ""
}

// Get loads one share by id or slug.
func (m *Module) Get(ctx context.Context, idOrSlug string) (Share, error) {
	where := `s.slug=$1`
	if uuidPattern.MatchString(idOrSlug) {
		where = `s.id=$1`
	}
	s, err := scanShare(m.DB.QueryRow(ctx, `SELECT `+shareColumns+shareFrom+` WHERE `+where, idOrSlug))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errNoShare
	}
	return s, err
}

var errNoShare = &hostinfo.Error{Status: 404, Message: "Share not found"}

// manager reports whether the caller manages every share (the right).
func (m *Module) manager(r *http.Request) bool {
	u := platform.CurrentUser(r)
	if u.Role == "admin" {
		return true
	}
	return m.HasRight != nil && m.HasRight(r.Context(), u.ID, Right)
}

// shareFor loads a share the caller manages: with the right, or (when
// grantOK) a Manage grant on it. Anyone else gets 404 or 403.
func (m *Module) shareFor(w http.ResponseWriter, r *http.Request, grantOK bool) (Share, bool) {
	s, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return s, false
	}
	if m.manager(r) {
		s.Manage = true
		return s, true
	}
	if grantOK {
		if level := m.directLevel(r.Context(), platform.CurrentUser(r).ID, s.ID); level == "manage" {
			s.Manage, s.Level = true, level
			return s, true
		}
	}
	platform.Error(w, 403, "You do not manage this share")
	return s, false
}

// directLevel is the highest grant level a person holds on a share
// (directly, through a group or a directory group), ignoring addresses
// and protocols: what they may administer, not what a connection may do.
func (m *Module) directLevel(ctx context.Context, userID, shareID string) string {
	grants, err := m.grantsOf(ctx, userID, shareID)
	if err != nil {
		return ""
	}
	best := ""
	for _, g := range grants {
		if levelRank[g.Level] > levelRank[best] {
			best = g.Level
		}
	}
	return best
}

func fail(w http.ResponseWriter, err error) {
	var h *hostinfo.Error
	switch {
	case errors.As(err, &h):
		platform.Error(w, h.Status, h.Message)
	case errors.Is(err, context.DeadlineExceeded):
		platform.Error(w, 504, "The server did not answer in time")
	default:
		slog.Error("File Sharing request failed", "error", err)
		platform.Error(w, 500, "File Sharing could not complete the request")
	}
}

func (m *Module) listShares(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		state = "active"
	}
	if state != "active" && state != "archived" && state != "all" {
		platform.Error(w, 400, "state must be active, archived or all")
		return
	}
	u := platform.CurrentUser(r)
	all := m.manager(r)
	args := []any{state, "%" + strings.ToLower(strings.TrimSpace(q.Get("q"))) + "%"}
	where := ` WHERE ($1='all' OR s.state=$1) AND (lower(s.name) LIKE $2 OR s.slug LIKE $2 OR lower(s.path) LIKE $2 OR lower(coalesce(e.name,'')) LIKE $2)`
	if !all {
		// Shares the person holds a Manage grant on.
		args = append(args, u.ID)
		where += ` AND s.id IN (SELECT share_id FROM file_share_grants g WHERE g.level='manage' AND ` + principalMatch("g", "$3") + `)`
	}
	rows, err := m.DB.Query(ctx, `SELECT `+shareColumns+`,`+linkCountSQL+shareFrom+where+` ORDER BY lower(s.name)`, args...)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []Share{}
	for rows.Next() {
		var s Share
		var anon []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Slug, &s.Description, &s.Source, &s.EnvironmentID, &s.Server, &s.Path, &s.MountIdentity, &s.Volume,
			&s.ConnectionID, &s.Connection, &s.ReadOnly, &s.AllowSystem, &s.QuotaBytes, &s.UsedBytes, &s.UsedAt, &s.MaxFileBytes, &s.Protocols, &s.ShowHidden, &anon,
			&s.State, &s.MountChanged, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt, &s.Version, &s.HostManagement, &s.AllowChanges, &s.Grants, &s.Links); err != nil {
			fail(w, err)
			return
		}
		_ = json.Unmarshal(anon, &s.Anonymous)
		if s.Anonymous.Protocols == nil {
			s.Anonymous.Protocols = []string{}
		}
		s.Writable, s.WritesUnavailable = writable(s)
		s.Manage = true
		out = append(out, s)
	}
	if rows.Err() != nil {
		fail(w, rows.Err())
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getShare(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	s.Links = m.linkCount(r.Context(), s.ID)
	platform.JSON(w, 200, s)
}

func (m *Module) linkCount(ctx context.Context, share string) int {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT `+linkCountSQL+` FROM file_shares s WHERE s.id=$1`, share).Scan(&n)
	return n
}

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	// systemFolders are refused as a share or inside one, and so is a
	// folder containing one, unless an instance administrator allows it
	// with step-up (docs/design/file-sharing.md §4). The agent's own
	// protected list applies to changes whatever Core allows.
	systemFolders = []string{"/proc", "/sys", "/dev", "/etc", "/root", "/boot", "/run", "/var/run", "/var/lib/docker",
		"/var/lib/containerd", "/var/lib/postgresql", "/var/lib/wemanageit", "/var/lib/wemanageit-agent", "/usr", "/bin", "/sbin", "/lib", "/lib64"}
)

// systemFolder names the system folder p is, lies in or contains.
func systemFolder(p string) string {
	for _, s := range systemFolders {
		if p == s || strings.HasPrefix(p, s+"/") || strings.HasPrefix(s, p+"/") {
			return s
		}
	}
	return ""
}

// checkInput validates the fields every share has.
func checkInput(in *ShareInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Slug = strings.TrimSpace(in.Slug)
	in.Description = strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || len(in.Name) > 120:
		return &hostinfo.Error{Status: 400, Message: "Name is required (at most 120 characters)"}
	case !slugPattern.MatchString(in.Slug):
		return &hostinfo.Error{Status: 400, Message: "Slug must be lowercase letters, digits and dashes, starting with a letter or digit (at most 63)"}
	case len(in.Description) > 1000:
		return &hostinfo.Error{Status: 400, Message: "Description is at most 1000 characters"}
	case in.QuotaBytes != nil && *in.QuotaBytes <= 0, in.MaxFileBytes != nil && *in.MaxFileBytes <= 0:
		return &hostinfo.Error{Status: 400, Message: "Quota and Max File Size must be positive, or empty for none"}
	}
	if in.Protocols == nil {
		in.Protocols = []string{"web", "sftp", "scp", "webdav"}
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, p := range in.Protocols {
		if !slices.Contains(shareProtocols, p) {
			return &hostinfo.Error{Status: 400, Message: "Unknown protocol " + p}
		}
		if !seen[p] {
			seen[p] = true
			clean = append(clean, p)
		}
	}
	in.Protocols = clean
	return nil
}

func (m *Module) createShare(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Creating shares needs File sharing management")
		return
	}
	var in ShareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkInput(&in); err != nil {
		fail(w, err)
		return
	}
	ctx := r.Context()
	s := Share{ID: platform.ID(), Source: in.Source}
	switch in.Source {
	case "folder", "mount":
		p, err := hostinfo.CleanPath(in.Path)
		if err != nil || p == "/" {
			platform.Error(w, 400, "Path must be an absolute folder on the server, not / itself")
			return
		}
		s.Path = p
		if sys := systemFolder(p); sys != "" {
			if !in.AllowSystem {
				platform.Error(w, 400, p+" is or contains the system folder "+sys+"; an instance administrator can allow it with Allow System Folder")
				return
			}
			if platform.CurrentUser(r).Role != "admin" {
				platform.Error(w, 403, "Only an instance administrator can share a system folder")
				return
			}
			if m.StepUp == nil || !m.StepUp(w, r) {
				if m.StepUp == nil {
					platform.Error(w, 403, "System folders cannot be shared on this Core")
				}
				return
			}
			s.AllowSystem = true
		}
	case "volume":
		in.Volume = strings.TrimSpace(in.Volume)
		if in.Volume == "" {
			platform.Error(w, 400, "Volume is required")
			return
		}
		s.Volume = in.Volume
	case "remote":
		// A gateway share: a folder on a File Connection, checked through it.
		c, err := m.connection(ctx, in.ConnectionID)
		if err != nil {
			platform.Error(w, 400, "Choose a File Connection")
			return
		}
		p, err := CleanPath(in.Path)
		if err != nil {
			fail(w, err)
			return
		}
		fs, err := m.openRemote(ctx, c, c.SavedByID, p)
		if err == nil {
			var e Entry
			if e, err = fs.Stat(ctx, "/"); err == nil && e.Type != "directory" {
				err = badRequest(p + " is not a folder on " + c.Name)
			}
		}
		if err != nil {
			if errors.Is(err, errNotFound) {
				err = badRequest("No folder " + p + " on " + c.Name)
			}
			fail(w, err)
			return
		}
		s.Path, s.ConnectionID = p, c.ID
		if slices.Contains(in.Protocols, "nfs") || slices.Contains(in.Protocols, "smb") {
			platform.Error(w, 400, "Gateway shares are served over the web, SFTP, SCP, WebDAV and FTPS")
			return
		}
	default:
		platform.Error(w, 400, "Source must be folder, mount, volume or remote")
		return
	}
	if s.Source == "remote" {
		m.insertShare(w, r, s, in)
		return
	}
	src, err := m.serverSource(ctx, in.EnvironmentID)
	if err != nil {
		fail(w, err)
		return
	}
	if !src.HostManagement {
		platform.Error(w, 400, "Turn on Host Management on this server before sharing its files")
		return
	}
	s.EnvironmentID = in.EnvironmentID
	switch in.Source {
	case "mount":
		mounts, err := m.mounts(ctx, src.agent)
		if err != nil {
			fail(w, err)
			return
		}
		found := false
		for _, mt := range mounts {
			if mt.Path == s.Path {
				found, s.MountIdentity = true, mt.Identity
			}
		}
		if !found {
			platform.Error(w, 400, s.Path+" is not a mount point on this server")
			return
		}
	case "volume":
		if m.Volumes == nil {
			platform.Error(w, 400, "Docker volumes cannot be shared on this Core")
			return
		}
		vols, err := m.Volumes(ctx, in.EnvironmentID)
		if err != nil {
			platform.Error(w, 502, "Could not list the server's Docker volumes: "+err.Error())
			return
		}
		i := slices.IndexFunc(vols, func(v Volume) bool { return v.Name == s.Volume })
		switch {
		case i < 0:
			platform.Error(w, 400, "No volume "+s.Volume+" on this server's Docker")
			return
		case vols[i].Driver != "local":
			platform.Error(w, 400, "Only local-driver volumes can be shared; "+s.Volume+" uses "+vols[i].Driver)
			return
		case !strings.HasPrefix(vols[i].Mountpoint, "/"):
			platform.Error(w, 400, "Docker did not report where "+s.Volume+" is stored")
			return
		}
		s.Path = path.Clean(vols[i].Mountpoint)
	}
	// The folder must exist and be a folder, seen by the agent.
	if err := m.checkFolder(ctx, src.agent, s.Path); err != nil {
		fail(w, err)
		return
	}
	m.insertShare(w, r, s, in)
}

// insertShare saves a checked new share.
func (m *Module) insertShare(w http.ResponseWriter, r *http.Request, s Share, in ShareInput) {
	ctx := r.Context()
	anon := Anonymous{Protocols: []string{}}
	anonJSON, _ := json.Marshal(anon)
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO file_shares(id,name,slug,description,source,environment_id,path,mount_identity,volume,read_only,allow_system,quota_bytes,max_file_bytes,protocols,show_hidden,anonymous,created_by,connection_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		s.ID, in.Name, in.Slug, in.Description, s.Source, nullable(s.EnvironmentID), s.Path, s.MountIdentity, s.Volume, in.ReadOnly, s.AllowSystem, in.QuotaBytes, in.MaxFileBytes,
		in.Protocols, in.ShowHidden, anonJSON, nullable(u.ID), nullable(s.ConnectionID))
	if err != nil {
		if unique(err) {
			platform.Error(w, 409, "A share with this name or slug already exists")
			return
		}
		fail(w, err)
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.share.create", s.ID, "success",
		map[string]any{"name": in.Name, "slug": in.Slug, "source": s.Source, "server": s.EnvironmentID, "connection": s.ConnectionID, "path": s.Path, "volume": s.Volume, "allowSystem": s.AllowSystem})); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	go m.rescan(context.WithoutCancel(ctx), s.ID)
	created, err := m.Get(ctx, s.ID)
	if err != nil {
		fail(w, err)
		return
	}
	created.Manage = true
	platform.JSON(w, 201, created)
}

func unique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (m *Module) updateShare(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Changing shares needs File sharing management")
		return
	}
	s, ok := m.shareFor(w, r, false)
	if !ok {
		return
	}
	var in ShareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Source != "" && in.Source != s.Source {
		platform.Error(w, 400, "The source cannot change; archive this share and create another")
		return
	}
	if in.Slug == "" {
		in.Slug = s.Slug
	}
	if err := checkInput(&in); err != nil {
		fail(w, err)
		return
	}
	if in.Version != s.Version {
		platform.Error(w, 409, "This share changed since you opened it; reload and try again")
		return
	}
	anon := s.Anonymous
	if in.Anonymous != nil {
		// Anonymous access over protocols is read-only: uploads from people
		// nobody knows go through a drop-box link instead.
		if in.Anonymous.Upload {
			platform.Error(w, 400, "Anonymous access is read-only; use a drop-box link for uploads")
			return
		}
		next := Anonymous{Protocols: []string{}}
		for _, p := range in.Anonymous.Protocols {
			if !slices.Contains(anonymousProtocols, p) {
				platform.Error(w, 400, "Anonymous access is for sftp, scp, webdav and ftps")
				return
			}
			if !slices.Contains(next.Protocols, p) {
				next.Protocols = append(next.Protocols, p)
			}
		}
		for _, p := range next.Protocols {
			if !slices.Contains(anon.Protocols, p) && platform.CurrentUser(r).Role != "admin" {
				platform.Error(w, 403, "Only an instance administrator can turn on anonymous access")
				return
			}
		}
		anon = next
	}
	anonJSON, _ := json.Marshal(anon)
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE file_shares SET name=$2,slug=$3,description=$4,read_only=$5,quota_bytes=$6,max_file_bytes=$7,protocols=$8,show_hidden=$9,anonymous=$10,
 updated_at=now(),version=version+1 WHERE id=$1 AND version=$11`,
		s.ID, in.Name, in.Slug, in.Description, in.ReadOnly, in.QuotaBytes, in.MaxFileBytes, in.Protocols, in.ShowHidden, anonJSON, in.Version)
	if err != nil {
		if unique(err) {
			platform.Error(w, 409, "A share with this name or slug already exists")
			return
		}
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This share changed since you opened it; reload and try again")
		return
	}
	before := map[string]any{"name": s.Name, "slug": s.Slug, "readOnly": s.ReadOnly, "quotaBytes": s.QuotaBytes, "maxFileBytes": s.MaxFileBytes, "protocols": s.Protocols, "showHidden": s.ShowHidden, "anonymous": s.Anonymous}
	after := map[string]any{"name": in.Name, "slug": in.Slug, "readOnly": in.ReadOnly, "quotaBytes": in.QuotaBytes, "maxFileBytes": in.MaxFileBytes, "protocols": in.Protocols, "showHidden": in.ShowHidden, "anonymous": anon}
	if err = platform.AuditTx(ctx, tx, r, "fileshare.share.update", s.ID, "success", before, after); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.changed(s.ID)
	out, _ := m.Get(ctx, s.ID)
	out.Manage = true
	platform.JSON(w, 200, out)
}

// setState archives or restores a share. Archiving refuses all access at
// once and revokes the share's links; restoring keeps them revoked.
func (m *Module) setState(state string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.manager(r) {
			platform.Error(w, 403, "Archiving shares needs File sharing management")
			return
		}
		s, ok := m.shareFor(w, r, false)
		if !ok {
			return
		}
		if state == "active" && s.Source != "remote" && s.EnvironmentID == "" {
			platform.Error(w, 409, "This share's server was removed, so it cannot be restored")
			return
		}
		ctx := r.Context()
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			fail(w, err)
			return
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `UPDATE file_shares SET state=$2,updated_at=now(),version=version+1 WHERE id=$1`, s.ID, state); err != nil {
			fail(w, err)
			return
		}
		action := "fileshare.share.restore"
		if state == "archived" {
			action = "fileshare.share.archive"
			if err = m.revokeLinks(ctx, tx, s.ID, platform.CurrentUser(r).ID); err != nil {
				fail(w, err)
				return
			}
		}
		if err = platform.AuditTx(ctx, tx, r, action, s.ID, "success", map[string]string{"state": s.State}, map[string]string{"state": state}); err != nil {
			fail(w, err)
			return
		}
		if err = tx.Commit(ctx); err != nil {
			fail(w, err)
			return
		}
		m.changed(s.ID)
		out, _ := m.Get(ctx, s.ID)
		out.Manage = true
		platform.JSON(w, 200, out)
	}
}

// confirmMount accepts the disk now mounted at a mount share's path.
func (m *Module) confirmMount(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Confirming a mount needs File sharing management")
		return
	}
	s, ok := m.shareFor(w, r, false)
	if !ok {
		return
	}
	if s.Source != "mount" {
		platform.Error(w, 400, "Only disk or mount shares have a mount to confirm")
		return
	}
	ctx := r.Context()
	src, err := m.serverSource(ctx, s.EnvironmentID)
	if err != nil {
		fail(w, err)
		return
	}
	mounts, err := m.mounts(ctx, src.agent)
	if err != nil {
		fail(w, err)
		return
	}
	i := slices.IndexFunc(mounts, func(mt Mount) bool { return mt.Path == s.Path })
	if i < 0 {
		platform.Error(w, 409, s.Path+" is not mounted on the server now")
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE file_shares SET mount_identity=$2,mount_changed=false,updated_at=now(),version=version+1 WHERE id=$1`, s.ID, mounts[i].Identity); err != nil {
		fail(w, err)
		return
	}
	platform.Audit(m.DB, r, "fileshare.share.update", s.ID, "mount confirmed: "+mounts[i].Identity)
	m.changed(s.ID)
	out, _ := m.Get(ctx, s.ID)
	out.Manage = true
	platform.JSON(w, 200, out)
}

// changed forgets cached state about a share (mount checks), so a change
// applies to the next request.
func (m *Module) changed(share string) {
	m.mu.Lock()
	delete(m.mountChecked, share)
	m.mu.Unlock()
}

// serverSource is a server a share can live on: an agent-managed
// environment, with its switches.
type serverSource struct {
	agent          string
	HostManagement bool `json:"hostManagement"`
	AllowChanges   bool `json:"allowChanges"`
}

func (m *Module) serverSource(ctx context.Context, env string) (serverSource, error) {
	var s serverSource
	var endpoint string
	if !uuidPattern.MatchString(env) {
		return s, &hostinfo.Error{Status: 400, Message: "Server is required"}
	}
	err := m.DB.QueryRow(ctx, `SELECT e.endpoint,coalesce((SELECT enabled FROM host_management WHERE environment_id=e.id),false),
 coalesce((SELECT allowed FROM host_file_changes WHERE environment_id=e.id),false) FROM environments e WHERE e.id=$1`, env).Scan(&endpoint, &s.HostManagement, &s.AllowChanges)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, &hostinfo.Error{Status: 404, Message: "Server not found"}
	}
	if err != nil {
		return s, err
	}
	agent, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok {
		return s, &hostinfo.Error{Status: 400, Message: "Only servers with an agent can share files"}
	}
	s.agent = agent
	return s, nil
}

// hostTask runs a host task (list or read) on an agent and decodes its
// JSON answer into out.
func (m *Module) hostTask(ctx context.Context, agent, action, p string, out any) error {
	if m.AgentHost == nil {
		return &hostinfo.Error{Status: 502, Message: "Agent transport unavailable"}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := m.AgentHost(ctx, agent, action, p)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return &hostinfo.Error{Status: 502, Message: "Upgrade this server's agent to share files"}
		}
		return &hostinfo.Error{Status: 502, Message: err.Error()}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 12<<20))
	if err != nil {
		return &hostinfo.Error{Status: 502, Message: "Host request interrupted"}
	}
	if res.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		status := res.StatusCode
		if status != 400 && status != 403 && status != 404 {
			status = 502
		}
		if e.Error == "" {
			e.Error = "Host request failed"
		}
		return &hostinfo.Error{Status: status, Message: e.Error}
	}
	if json.Unmarshal(b, out) != nil {
		return &hostinfo.Error{Status: 502, Message: "Invalid agent response"}
	}
	return nil
}

// checkFolder checks that p is a folder on the agent's host.
func (m *Module) checkFolder(ctx context.Context, agent, p string) error {
	var listing hostinfo.Listing
	if err := m.hostTask(ctx, agent, "list", p, &listing); err != nil {
		var h *hostinfo.Error
		if errors.As(err, &h) && h.Status == 404 {
			return &hostinfo.Error{Status: 400, Message: p + " does not exist on the server"}
		}
		if errors.As(err, &h) && h.Status == 400 {
			return &hostinfo.Error{Status: 400, Message: p + " is not a folder the agent can read: " + h.Message}
		}
		return err
	}
	return nil
}

// Mount is a mounted filesystem a server offers as a share source.
type Mount struct {
	Path     string `json:"path"`
	Device   string `json:"device"`
	FSType   string `json:"fsType"`
	Identity string `json:"identity"`
}

// Volume is a Docker volume a server offers.
type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
}

// pseudoFS are mounts that hold no files to share.
var pseudoFS = map[string]bool{"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "tmpfs": true, "cgroup": true, "cgroup2": true, "securityfs": true,
	"pstore": true, "bpf": true, "tracefs": true, "debugfs": true, "mqueue": true, "hugetlbfs": true, "configfs": true, "fusectl": true, "autofs": true,
	"rpc_pipefs": true, "nsfs": true, "overlay": true, "squashfs": true, "binfmt_misc": true, "efivarfs": true, "ramfs": true}

// mounts lists the server's mounted filesystems (from init's mount table)
// with their filesystem UUIDs where /dev/disk/by-uuid names them.
func (m *Module) mounts(ctx context.Context, agent string) ([]Mount, error) {
	var table hostinfo.File
	if err := m.hostTask(ctx, agent, "read", "/proc/1/mounts", &table); err != nil {
		return nil, err
	}
	uuids := map[string]string{}
	var byUUID hostinfo.Listing
	if m.hostTask(ctx, agent, "list", "/dev/disk/by-uuid", &byUUID) == nil {
		for _, e := range byUUID.Entries {
			if e.Target != "" {
				uuids[path.Base(e.Target)] = e.Name
			}
		}
	}
	out := []Mount{}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(table.Content), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || pseudoFS[f[2]] || !strings.HasPrefix(f[1], "/") {
			continue
		}
		p := unescapeMount(f[1])
		if seen[p] || strings.HasPrefix(p, "/proc") || strings.HasPrefix(p, "/sys") || strings.HasPrefix(p, "/dev") || strings.HasPrefix(p, "/run") || strings.HasPrefix(p, "/snap/") {
			continue
		}
		seen[p] = true
		mt := Mount{Path: p, Device: f[0], FSType: f[2]}
		if id, ok := uuids[path.Base(f[0])]; ok && strings.HasPrefix(f[0], "/dev/") {
			mt.Identity = id
		}
		out = append(out, mt)
	}
	return out, nil
}

// unescapeMount decodes the octal escapes of a mount table path.
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var n int
			if _, err := fmt.Sscanf(s[i+1:i+4], "%o", &n); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Sources is what a server offers for new shares.
type Sources struct {
	HostManagement bool     `json:"hostManagement"`
	AllowChanges   bool     `json:"allowChanges"`
	Mounts         []Mount  `json:"mounts"`
	Volumes        []Volume `json:"volumes"`
	// Problems says why mounts or volumes could not be listed.
	Problems []string `json:"problems"`
}

func (m *Module) sources(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "Creating shares needs File sharing management")
		return
	}
	ctx := r.Context()
	env := r.URL.Query().Get("environment")
	src, err := m.serverSource(ctx, env)
	if err != nil {
		fail(w, err)
		return
	}
	out := Sources{HostManagement: src.HostManagement, AllowChanges: src.AllowChanges, Mounts: []Mount{}, Volumes: []Volume{}, Problems: []string{}}
	if src.HostManagement {
		if mounts, err := m.mounts(ctx, src.agent); err == nil {
			out.Mounts = mounts
		} else {
			out.Problems = append(out.Problems, "Mounts: "+err.Error())
		}
	}
	if m.Volumes != nil {
		if vols, err := m.Volumes(ctx, env); err == nil {
			out.Volumes = vols
		} else {
			out.Problems = append(out.Problems, "Docker volumes: "+err.Error())
		}
	}
	platform.JSON(w, 200, out)
}
