package fileshare

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
)

// Public links (design §11): a token in the URL (/s/<token>) that opens a
// folder or one file to download, optionally to upload into, or a drop box
// to upload only. Only the token's SHA-256 is stored; it is shown once.
// A link acts as its creator while they still may: when their access
// ends or drops below what the link needs, the link stops working.

const (
	linkTokenPrefix = "wms_"
	linkMaxDays     = 365
	linkLockAfter   = 10
	linkLockFor     = 15 * time.Minute
	linkCookieLife  = time.Hour
)

// Link is a public link, never its token.
type Link struct {
	ID             string     `json:"id"`
	ShareID        string     `json:"shareId"`
	Kind           string     `json:"kind"`
	Path           string     `json:"path"`
	Target         string     `json:"target"`
	AllowUpload    bool       `json:"allowUpload"`
	Protected      bool       `json:"protected"`
	ExpiresAt      time.Time  `json:"expiresAt"`
	MaxDownloads   *int       `json:"maxDownloads"`
	Downloads      int        `json:"downloads"`
	Uploads        int        `json:"uploads"`
	MaxUploadBytes *int64     `json:"maxUploadBytes"`
	Notify         bool       `json:"notify"`
	Label          string     `json:"label"`
	Message        string     `json:"message"`
	Hint           string     `json:"hint"`
	CreatedBy      string     `json:"createdBy"`
	CreatedByName  string     `json:"createdByName"`
	CreatedAt      time.Time  `json:"createdAt"`
	RevokedAt      *time.Time `json:"revokedAt"`
	LockedUntil    *time.Time `json:"lockedUntil,omitempty"`
	// State is active, expired, revoked, limit (downloads used up) or
	// locked (too many wrong passwords).
	State string `json:"state"`
}

// LinkInput makes a link.
type LinkInput struct {
	Kind           string    `json:"kind"`
	Path           string    `json:"path"`
	AllowUpload    bool      `json:"allowUpload"`
	Password       string    `json:"password"`
	ExpiresAt      time.Time `json:"expiresAt"`
	MaxDownloads   *int      `json:"maxDownloads"`
	MaxUploadBytes *int64    `json:"maxUploadBytes"`
	Notify         bool      `json:"notify"`
	Label          string    `json:"label"`
	Message        string    `json:"message"`
}

// LinkCreated is a new link with its URL and token, shown this once.
type LinkCreated struct {
	Link  Link   `json:"link"`
	Token string `json:"token"`
	URL   string `json:"url"`
}

const linkColumns = `l.id::text,l.share_id::text,l.kind,l.path,l.target,l.allow_upload,l.password_hash<>'',l.expires_at,l.max_downloads,l.downloads,l.uploads,
 l.max_upload_bytes,l.notify_user,l.label,l.message,l.hint,coalesce(l.created_by::text,''),coalesce(nullif(u.display_name,''),u.username,''),l.created_at,l.revoked_at,l.locked_until
 FROM file_share_links l LEFT JOIN users u ON u.id=l.created_by`

func scanLink(row pgx.Row) (Link, error) {
	var l Link
	err := row.Scan(&l.ID, &l.ShareID, &l.Kind, &l.Path, &l.Target, &l.AllowUpload, &l.Protected, &l.ExpiresAt, &l.MaxDownloads, &l.Downloads, &l.Uploads,
		&l.MaxUploadBytes, &l.Notify, &l.Label, &l.Message, &l.Hint, &l.CreatedBy, &l.CreatedByName, &l.CreatedAt, &l.RevokedAt, &l.LockedUntil)
	if err != nil {
		return l, err
	}
	now := time.Now()
	switch {
	case l.RevokedAt != nil:
		l.State = "revoked"
	case !l.ExpiresAt.After(now):
		l.State = "expired"
	case l.MaxDownloads != nil && l.Downloads >= *l.MaxDownloads:
		l.State = "limit"
	case l.LockedUntil != nil && l.LockedUntil.After(now):
		l.State = "locked"
	default:
		l.State = "active"
	}
	return l, nil
}

func init() {
	linkCountSQL = `(SELECT count(*) FROM file_share_links l WHERE l.share_id=s.id AND l.revoked_at IS NULL AND l.expires_at>now())`
	revokeLinksHook = func(ctx context.Context, tx pgx.Tx, share, by string) error {
		_, err := tx.Exec(ctx, `UPDATE file_share_links SET revoked_at=now(),revoked_by=$2 WHERE share_id::text=$1 AND revoked_at IS NULL`, share, nullable(by))
		return err
	}
	linkSummaryHook = func(ctx context.Context, m *Module, s *Summary) {
		_ = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE l.expires_at<now()+interval '3 days') FROM file_share_links l JOIN file_shares s ON s.id=l.share_id AND s.state='active'
 WHERE l.revoked_at IS NULL AND l.expires_at>now()`).Scan(&s.Links, &s.LinksExpiringSoon)
	}
}

func newLinkToken() (token string, digest []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token = linkTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return token, linkDigest(token)
}

func linkDigest(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// creatorAccess is what a link's creator may do in a share now: File
// sharing managers everything; others what their grants give for links
// (grants limited to addresses never make links: a visitor's address is
// not the creator's).
func (m *Module) creatorAccess(ctx context.Context, userID, shareID string) (Access, bool) {
	s, err := m.Get(ctx, shareID)
	if err != nil || s.State != "active" {
		return Access{}, false
	}
	var role string
	_ = m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND kind='person'`, userID).Scan(&role)
	if role == "admin" || (role != "" && m.HasRight != nil && m.HasRight(ctx, userID, Right)) {
		a := Access{Share: s, Level: "manage", Caps: capsOf("manage")}
		if !s.Writable {
			a.Caps.Create, a.Caps.Modify = false, false
		}
		return a, slices0(s.Protocols, "web")
	}
	list, err := m.Accessible(ctx, Caller{UserID: userID, Protocol: "link"})
	if err != nil {
		return Access{}, false
	}
	for _, a := range list {
		if a.Share.ID == shareID && a.Unavailable == "" {
			return a, true
		}
	}
	return Access{}, false
}

func slices0(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// linkNeeds says whether access is enough for a link.
func linkNeeds(l Link, a Access) bool {
	switch {
	case l.Kind == "dropbox":
		return a.Caps.Create
	case l.AllowUpload:
		return a.Caps.Download && a.Caps.List && a.Caps.Create
	}
	return a.Caps.Download && (a.Caps.List || l.Target == "file")
}

// makeLink checks and creates a link on a share for creator.
func (m *Module) makeLink(ctx context.Context, r *http.Request, s Share, creator platform.User, in LinkInput) (LinkCreated, error) {
	in.Kind = strings.TrimSpace(in.Kind)
	if in.Kind != "files" && in.Kind != "dropbox" {
		return LinkCreated{}, badRequest("kind must be files or dropbox")
	}
	if s.State != "active" {
		return LinkCreated{}, &hostinfo.Error{Status: 409, Message: "The share is archived"}
	}
	if !slices0(s.Protocols, "web") {
		return LinkCreated{}, badRequest("Links are web pages: allow Web on the share first")
	}
	a, ok := m.creatorAccess(ctx, creator.ID, s.ID)
	if !ok {
		return LinkCreated{}, &hostinfo.Error{Status: 403, Message: "Your access to this share does not allow links (a grant limited to addresses never does)"}
	}
	clean, err := CleanPath(in.Path)
	if err != nil {
		return LinkCreated{}, err
	}
	fs, err := m.OpenShare(ctx, a, Caller{UserID: creator.ID, Username: creator.Username, Protocol: "link"})
	if err != nil {
		return LinkCreated{}, err
	}
	target := "folder"
	if clean != "/" {
		e, err := fs.fs.Stat(ctx, clean)
		if err != nil {
			return LinkCreated{}, &hostinfo.Error{Status: 400, Message: "No such file or folder in the share: " + clean}
		}
		if err := fs.visible(clean); err != nil {
			return LinkCreated{}, &hostinfo.Error{Status: 400, Message: "No such file or folder in the share: " + clean}
		}
		switch e.Type {
		case "directory":
		case "file":
			target = "file"
		default:
			return LinkCreated{}, badRequest("Links are to a folder or a file")
		}
	}
	if in.Kind == "dropbox" && target != "folder" {
		return LinkCreated{}, badRequest("A drop box is a folder")
	}
	if target == "file" && in.AllowUpload {
		return LinkCreated{}, badRequest("Uploads go into a folder; link to one")
	}
	l := Link{Kind: in.Kind, Path: clean, Target: target, AllowUpload: in.AllowUpload && in.Kind == "files"}
	if !linkNeeds(l, a) {
		need := "Read"
		if l.Kind == "dropbox" || l.AllowUpload {
			need = "Upload Only or Read And Write"
		}
		if l.AllowUpload {
			need = "Read And Write"
		}
		return LinkCreated{}, &hostinfo.Error{Status: 403, Message: "This link needs " + need + " on the share, which you do not hold"}
	}
	now := time.Now()
	if in.ExpiresAt.IsZero() {
		return LinkCreated{}, badRequest("Expiry is required")
	}
	if !in.ExpiresAt.After(now) {
		return LinkCreated{}, badRequest("Expiry must be in the future")
	}
	latest := now.Add(linkMaxDays * 24 * time.Hour)
	if a.Expires != nil && a.Expires.Before(latest) {
		latest = *a.Expires
	}
	if in.ExpiresAt.After(latest.Add(time.Minute)) {
		return LinkCreated{}, badRequest("Expiry can be at most " + latest.UTC().Format("2 Jan 2006") + " (365 days, and no later than your own access)")
	}
	if in.MaxDownloads != nil && (*in.MaxDownloads < 1 || *in.MaxDownloads > 1_000_000) {
		return LinkCreated{}, badRequest("Download Limit must be from 1 to 1,000,000")
	}
	if in.MaxUploadBytes != nil && *in.MaxUploadBytes < 1 {
		return LinkCreated{}, badRequest("Upload Size Limit must be at least 1 byte")
	}
	if in.Password != "" && (len(in.Password) < 8 || len(in.Password) > 72) {
		return LinkCreated{}, badRequest("A link password is 8 to 72 bytes")
	}
	in.Label, in.Message = strings.TrimSpace(in.Label), strings.TrimSpace(in.Message)
	if in.Label == "" {
		in.Label = s.Name
		if clean != "/" {
			in.Label = path.Base(clean)
		}
	}
	if utf8.RuneCountInString(in.Label) > 120 || utf8.RuneCountInString(in.Message) > 1000 {
		return LinkCreated{}, badRequest("Label: at most 120 characters; message: at most 1000")
	}
	var hash string
	if in.Password != "" {
		b, err := bcrypt.GenerateFromPassword([]byte(in.Password), auth.PasswordCost)
		if err != nil {
			return LinkCreated{}, err
		}
		hash = string(b)
	}
	token, digest := newLinkToken()
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return LinkCreated{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO file_share_links(id,share_id,digest,hint,kind,path,target,allow_upload,password_hash,expires_at,max_downloads,max_upload_bytes,notify_user,label,message,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		id, s.ID, digest, token[len(token)-4:], l.Kind, clean, target, l.AllowUpload, hash, in.ExpiresAt, in.MaxDownloads, in.MaxUploadBytes, in.Notify, in.Label, in.Message, creator.ID); err != nil {
		return LinkCreated{}, err
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.link.create", s.ID+":"+id, "success",
		map[string]any{"kind": l.Kind, "path": clean, "allowUpload": l.AllowUpload, "password": hash != "", "expiresAt": in.ExpiresAt, "maxDownloads": in.MaxDownloads, "hint": token[len(token)-4:]})); err != nil {
		return LinkCreated{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return LinkCreated{}, err
	}
	out, err := scanLink(m.DB.QueryRow(ctx, `SELECT `+linkColumns+` WHERE l.id=$1`, id))
	if err != nil {
		return LinkCreated{}, err
	}
	return LinkCreated{Link: out, Token: token, URL: m.linkBase(ctx, r) + "/s/" + token}, nil
}

// linkBase is the address links start with.
func (m *Module) linkBase(ctx context.Context, r *http.Request) string {
	var hostname string
	_ = m.DB.QueryRow(ctx, `SELECT hostname FROM file_page_settings WHERE state='verified'`).Scan(&hostname)
	if hostname != "" {
		return "https://" + hostname
	}
	if m.PublicURL != nil {
		if u := strings.TrimRight(m.PublicURL(ctx), "/"); u != "" {
			return u
		}
	}
	scheme := "https"
	if r.TLS == nil && !m.Secure {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func (m *Module) listLinks(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	m.writeLinks(w, r, s.ID, "")
}

func (m *Module) writeLinks(w http.ResponseWriter, r *http.Request, shareID, creator string) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+linkColumns+` WHERE l.share_id::text=$1 AND ($2='' OR l.created_by::text=$2) ORDER BY l.revoked_at IS NOT NULL, l.expires_at<now(), l.created_at DESC LIMIT 500`, shareID, creator)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			fail(w, err)
			return
		}
		out = append(out, l)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createLink(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	var in LinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	out, err := m.makeLink(r.Context(), r, s, platform.CurrentUser(r), in)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 201, out)
}

func (m *Module) revokeLink(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	m.revoke(w, r, s.ID, r.PathValue("link"), "")
}

func (m *Module) revoke(w http.ResponseWriter, r *http.Request, shareID, linkID, creator string) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE file_share_links SET revoked_at=now(),revoked_by=$3 WHERE id::text=$1 AND share_id::text=$2 AND revoked_at IS NULL AND ($4='' OR created_by::text=$4)`, linkID, shareID, nullable(u.ID), creator)
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "No such active link")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.link.revoke", shareID+":"+linkID, "success", nil)); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Links on the File Share page, for Manage grants: their own links.
func (m *Module) portalLinks(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	if s.Access.Level != "manage" {
		platform.Error(w, 403, "Links need a Manage grant")
		return
	}
	m.writeLinks(w, r, s.Access.Share.ID, platform.CurrentUser(r).ID)
}

func (m *Module) portalCreateLink(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	if s.Access.Level != "manage" {
		platform.Error(w, 403, "Links need a Manage grant")
		return
	}
	var in LinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	out, err := m.makeLink(r.Context(), r, s.Access.Share, platform.CurrentUser(r), in)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 201, out)
}

func (m *Module) portalRevokeLink(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	if s.Access.Level != "manage" {
		platform.Error(w, 403, "Links need a Manage grant")
		return
	}
	m.revoke(w, r, s.Access.Share.ID, r.PathValue("link"), platform.CurrentUser(r).ID)
}

// The public side: /s/{token}/… (no session).

// RegisterLinks adds the public link routes to mux. GET /s/{token} itself
// is the File Share app's page, served with the web files.
func (m *Module) RegisterLinks(mux *http.ServeMux) {
	mux.HandleFunc("GET /s/{token}/info", m.linkInfo)
	mux.HandleFunc("POST /s/{token}/unlock", m.linkUnlock)
	mux.HandleFunc("GET /s/{token}/list", m.linkList)
	mux.HandleFunc("GET /s/{token}/download", m.linkDownload)
	mux.HandleFunc("HEAD /s/{token}/download", m.linkDownload)
	mux.HandleFunc("GET /s/{token}/zip", m.linkZip)
	mux.HandleFunc("POST /s/{token}/uploads", m.linkUploadStart)
	mux.HandleFunc("PATCH /s/{token}/uploads/{id}", m.linkUploadPiece)
	mux.HandleFunc("POST /s/{token}/uploads/{id}/commit", m.linkUploadCommit)
}

var errLinkGone = &hostinfo.Error{Status: 404, Message: "This link does not exist, has expired or was revoked"}

// linkView is a link opened for a visitor: the share as the creator may
// use it, narrowed to the link's folder or file and to what the link
// allows.
type linkView struct {
	Link
	fs *ShareFS
}

func linkHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}

// findLink looks a token up: active, not expired, not revoked.
func (m *Module) findLink(ctx context.Context, token string) (Link, error) {
	if !strings.HasPrefix(token, linkTokenPrefix) || len(token) > 100 {
		return Link{}, errLinkGone
	}
	l, err := scanLink(m.DB.QueryRow(ctx, `SELECT `+linkColumns+` WHERE l.digest=$1`, linkDigest(token)))
	if err != nil || l.State == "revoked" || l.State == "expired" {
		return Link{}, errLinkGone
	}
	return l, nil
}

// openLink checks a visitor's request against a link, its password and
// its creator's access, and opens the share for it.
func (m *Module) openLink(w http.ResponseWriter, r *http.Request, unlocked bool) (*linkView, bool) {
	linkHeaders(w)
	ctx := r.Context()
	l, err := m.findLink(ctx, r.PathValue("token"))
	if err != nil {
		fail(w, err)
		return nil, false
	}
	if l.Protected && !unlocked && !m.unlockedBy(r, l) {
		platform.JSON(w, 401, map[string]any{"error": "This link needs its password", "password": true})
		return nil, false
	}
	a, ok := m.creatorAccess(ctx, l.CreatedBy, l.ShareID)
	if !ok || !linkNeeds(l, a) {
		platform.Error(w, 410, "This link no longer works: the person who shared it no longer has the access it needs")
		return nil, false
	}
	// The link's own powers, never more than the creator's.
	caps := Caps{}
	switch {
	case l.Kind == "dropbox":
		caps.Create = true
	default:
		caps.List, caps.Download = l.Target == "folder", true
		caps.Create = l.AllowUpload
	}
	a.Caps = Caps{List: caps.List && a.Caps.List, Download: caps.Download && a.Caps.Download, Create: caps.Create && a.Caps.Create}
	addr, _ := netip.ParseAddr(platform.ClientIP(r))
	c := Caller{Protocol: "link", Addr: addr, Session: "link-" + l.ID[:8]}
	fs, err := m.OpenShare(ctx, a, c)
	if err != nil {
		fail(w, err)
		return nil, false
	}
	fs.LinkID, fs.Who = l.ID, "Link “"+l.Label+"”"
	return &linkView{Link: l, fs: fs}, true
}

// inside maps a visitor's path to the share: under the link's folder, or
// the linked file itself.
func (v *linkView) inside(p string) (string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	if v.Target == "file" {
		if clean != "/" && clean != "/"+path.Base(v.Path) {
			return "", errNotFound
		}
		return v.Path, nil
	}
	return path.Join(v.Path, clean), nil
}

// outside is a share path as the visitor sees it, from the link's folder.
func (v *linkView) outside(p string) string {
	rel := strings.TrimPrefix(p, strings.TrimSuffix(v.Path, "/"))
	if rel == "" {
		rel = "/"
	}
	return rel
}

// The password cookie: the link id, expiry and an HMAC with a key derived
// from the master key, bound to that link.
func (m *Module) cookieName(r *http.Request) string {
	if r.TLS != nil || m.Secure {
		return "__Host-wms"
	}
	return "wms"
}

func (m *Module) cookieMAC(id string, exp int64) string {
	key := []byte("fileshare.links")
	if m.Vault != nil {
		key = m.Vault.DeriveLive("fileshare.link-cookie")
	}
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "%s\n%d", id, exp)
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Module) unlockedBy(r *http.Request, l Link) bool {
	c, err := r.Cookie(m.cookieName(r))
	if err != nil {
		return false
	}
	f := strings.Split(c.Value, ".")
	if len(f) != 3 || f[0] != l.ID {
		return false
	}
	exp, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(f[2]), []byte(m.cookieMAC(l.ID, exp))) == 1
}

// LinkInfo is what a visitor's page shows before and after the password.
type LinkInfo struct {
	Label          string    `json:"label"`
	Kind           string    `json:"kind"`
	Target         string    `json:"target"`
	Name           string    `json:"name"`
	SharedBy       string    `json:"sharedBy"`
	ExpiresAt      time.Time `json:"expiresAt"`
	Protected      bool      `json:"protected"`
	Unlocked       bool      `json:"unlocked"`
	AllowUpload    bool      `json:"allowUpload"`
	MaxUploadBytes *int64    `json:"maxUploadBytes"`
	DownloadsLeft  *int      `json:"downloadsLeft"`
	Message        string    `json:"message"`
	Title          string    `json:"title"`
	State          string    `json:"state"`
	Size           int64     `json:"size"`
}

func (m *Module) linkInfo(w http.ResponseWriter, r *http.Request) {
	linkHeaders(w)
	ctx := r.Context()
	l, err := m.findLink(ctx, r.PathValue("token"))
	if err != nil {
		fail(w, err)
		return
	}
	info := LinkInfo{Label: l.Label, Kind: l.Kind, Target: l.Target, Name: path.Base(l.Path), SharedBy: l.CreatedByName, ExpiresAt: l.ExpiresAt,
		Protected: l.Protected, AllowUpload: l.AllowUpload, MaxUploadBytes: l.MaxUploadBytes, Message: l.Message, Title: "File Share", State: l.State}
	if p, err := m.filePage(ctx); err == nil {
		info.Title = p.Title
	}
	info.Unlocked = !l.Protected || m.unlockedBy(r, l)
	if l.MaxDownloads != nil {
		left := max(*l.MaxDownloads-l.Downloads, 0)
		info.DownloadsLeft = &left
	}
	if a, ok := m.creatorAccess(ctx, l.CreatedBy, l.ShareID); !ok || !linkNeeds(l, a) {
		info.State = "unavailable"
	} else if info.Unlocked && l.Target == "file" {
		if fs, err := m.OpenShare(ctx, a, Caller{Protocol: "link"}); err == nil {
			if e, err := fs.fs.Stat(ctx, l.Path); err == nil {
				info.Size = e.Size
			}
		}
	}
	if !info.Unlocked {
		// Before the password: only what the password page shows.
		info.Message, info.Name, info.DownloadsLeft, info.MaxUploadBytes = "", "", nil, nil
	}
	platform.JSON(w, 200, info)
}

func (m *Module) linkUnlock(w http.ResponseWriter, r *http.Request) {
	linkHeaders(w)
	ctx := r.Context()
	l, err := m.findLink(ctx, r.PathValue("token"))
	if err != nil {
		fail(w, err)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ip := platform.ClientIP(r)
	if m.SignIn != nil && m.SignIn.LinkLimited(ip) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	if l.State == "locked" {
		platform.JSON(w, 423, map[string]any{"error": "This link is locked for 15 minutes after too many wrong passwords", "locked": true})
		return
	}
	var hash string
	var failures int
	_ = m.DB.QueryRow(ctx, `SELECT password_hash,failures FROM file_share_links WHERE id::text=$1`, l.ID).Scan(&hash, &failures)
	if hash == "" {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if len(in.Password) > 72 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		var n int
		_ = m.DB.QueryRow(ctx, `UPDATE file_share_links SET failures=failures+1 WHERE id::text=$1 RETURNING failures`, l.ID).Scan(&n)
		entry := platform.AuditEntry{Actor: "link", Action: "fileshare.link.unlock-failed", Resource: l.ShareID + ":" + l.ID, Outcome: "failed", Address: ip}
		if n >= linkLockAfter {
			_, _ = m.DB.Exec(ctx, `UPDATE file_share_links SET failures=0,locked_until=now()+make_interval(secs=>$2) WHERE id::text=$1`, l.ID, linkLockFor.Seconds())
			entry.Action, entry.Outcome = "fileshare.link.locked", "locked for 15 minutes"
			m.notifyCreator(context.WithoutCancel(ctx), l, "A link was locked", fmt.Sprintf("Your link “%s” was locked for 15 minutes after %d wrong passwords from %s.", l.Label, linkLockAfter, ip))
		}
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, entry)
		left := linkLockAfter - n
		if n >= linkLockAfter {
			platform.JSON(w, 423, map[string]any{"error": "This link is locked for 15 minutes after too many wrong passwords", "locked": true})
			return
		}
		platform.JSON(w, 403, map[string]any{"error": "That password is not right", "attemptsLeft": left})
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE file_share_links SET failures=0 WHERE id::text=$1`, l.ID)
	exp := time.Now().Add(linkCookieLife).Unix()
	if l.ExpiresAt.Unix() < exp {
		exp = l.ExpiresAt.Unix()
	}
	http.SetCookie(w, &http.Cookie{Name: m.cookieName(r), Value: l.ID + "." + strconv.FormatInt(exp, 10) + "." + m.cookieMAC(l.ID, exp),
		Path: "/", HttpOnly: true, Secure: r.TLS != nil || m.Secure, SameSite: http.SameSiteStrictMode, MaxAge: int(time.Until(time.Unix(exp, 0)).Seconds())})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) notifyCreator(ctx context.Context, l Link, subject, body string) {
	if m.Accounts == nil || l.CreatedBy == "" {
		return
	}
	if err := m.Accounts.MailUser(ctx, l.CreatedBy, subject, body); err != nil {
		slog.ErrorContext(ctx, "File Sharing: link notification not sent", "link_id", l.ID, "error", err)
	}
}

func (m *Module) linkList(w http.ResponseWriter, r *http.Request) {
	v, ok := m.openLink(w, r, false)
	if !ok {
		return
	}
	if v.Kind == "dropbox" || v.Target == "file" {
		platform.Error(w, 403, "This link does not list files")
		return
	}
	p, err := v.inside(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	list, err := v.fs.List(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, Listing{Path: v.outside(p), Entries: list})
}

// countDownload counts a download that starts at the beginning, refusing
// once the limit is reached.
func (m *Module) countDownload(ctx context.Context, v *linkView, r *http.Request) error {
	if h := r.Header.Get("Range"); h != "" && !strings.HasPrefix(strings.TrimSpace(h), "bytes=0-") {
		if v.MaxDownloads != nil && v.Downloads >= *v.MaxDownloads {
			return &hostinfo.Error{Status: 410, Message: "This link's download limit is reached"}
		}
		return nil
	}
	if r.Method == http.MethodHead {
		return nil
	}
	var n int
	err := m.DB.QueryRow(ctx, `UPDATE file_share_links SET downloads=downloads+1 WHERE id::text=$1 AND (max_downloads IS NULL OR downloads<max_downloads) RETURNING downloads`, v.ID).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return &hostinfo.Error{Status: 410, Message: "This link's download limit is reached"}
	}
	if err == nil && v.MaxDownloads != nil && n == *v.MaxDownloads && v.Notify {
		go m.notifyCreator(context.WithoutCancel(ctx), v.Link, "A link reached its download limit", fmt.Sprintf("Your link “%s” was downloaded %d times and stopped working.", v.Label, n))
	}
	return err
}

func (m *Module) linkDownload(w http.ResponseWriter, r *http.Request) {
	v, ok := m.openLink(w, r, false)
	if !ok {
		return
	}
	if v.Kind == "dropbox" {
		platform.Error(w, 403, "A drop box never downloads")
		return
	}
	p, err := v.inside(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	// The link may not list (one file): look at the file itself.
	clean, err := v.fs.clean(p)
	if err != nil {
		fail(w, err)
		return
	}
	if e, err := v.fs.fs.Stat(r.Context(), clean); err != nil || e.Type != "file" {
		fail(w, errNotFound)
		return
	}
	if err := m.countDownload(r.Context(), v, r); err != nil {
		fail(w, err)
		return
	}
	v.fs.ServeDownload(w, r, p)
}

func (m *Module) linkZip(w http.ResponseWriter, r *http.Request) {
	v, ok := m.openLink(w, r, false)
	if !ok {
		return
	}
	if v.Kind == "dropbox" || v.Target == "file" {
		platform.Error(w, 403, "This link does not download folders")
		return
	}
	p, err := v.inside(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	if err := m.countDownload(r.Context(), v, r); err != nil {
		fail(w, err)
		return
	}
	v.fs.ServeZip(w, r, p)
}

// LinkUploadInput starts an upload through a link: the file's name (in
// the folder the visitor is in) and size. A name that exists gets " (2)".
type LinkUploadInput struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// freeName finds a name that does not exist: "name (2).ext" and so on.
func (s *ShareFS) freeName(ctx context.Context, p string) (string, error) {
	if _, err := s.fs.Stat(ctx, p); err != nil {
		return p, nil
	}
	dir, base := path.Split(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i < 1000; i++ {
		next := path.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := s.fs.Stat(ctx, next); err != nil {
			return next, nil
		}
	}
	return "", &hostinfo.Error{Status: 409, Message: "Too many files with that name"}
}

func (m *Module) linkUploadStart(w http.ResponseWriter, r *http.Request) {
	v, ok := m.openLink(w, r, false)
	if !ok {
		return
	}
	if !v.fs.Access.Caps.Create {
		platform.Error(w, 403, "This link does not take uploads")
		return
	}
	var in LinkUploadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if v.MaxUploadBytes != nil && in.Size > *v.MaxUploadBytes {
		platform.Error(w, 413, fmt.Sprintf("Files through this link can be at most %d bytes", *v.MaxUploadBytes))
		return
	}
	p, err := v.inside(in.Path)
	if err != nil || p == v.Path {
		fail(w, badRequest("Give the file's name"))
		return
	}
	if v.Kind == "dropbox" && path.Dir(p) != v.Path {
		// A drop box takes files, not folders.
		p = path.Join(v.Path, path.Base(p))
	}
	ctx := r.Context()
	// Resume an upload of the same name from this link first.
	var resume string
	_ = m.DB.QueryRow(ctx, `SELECT path FROM file_upload_parts WHERE share_id::text=$1 AND user_id::text=$2 AND path LIKE $3 AND size=$4 ORDER BY touched_at DESC LIMIT 1`,
		v.ShareID, v.ID, strings.TrimSuffix(p, path.Ext(p))+"%", in.Size).Scan(&resume)
	if resume == "" {
		if p, err = v.fs.freeName(ctx, p); err != nil {
			fail(w, err)
			return
		}
	} else {
		p = resume
	}
	up, err := v.fs.StartUpload(ctx, v.ID, PortalUploadInput{Path: p, Size: in.Size})
	if err != nil {
		uploadError(w, err)
		return
	}
	up.Path = v.outside(up.Path)
	platform.JSON(w, 200, up)
}

// linkUpload finds an upload this link started.
func (m *Module) linkUpload(w http.ResponseWriter, r *http.Request) (*linkView, string, bool) {
	v, ok := m.openLink(w, r, false)
	if !ok {
		return nil, "", false
	}
	id := r.PathValue("id")
	var found bool
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(r.Context(), `SELECT true FROM file_upload_parts WHERE id=$1 AND user_id::text=$2 AND share_id::text=$3`, id, v.ID, v.ShareID).Scan(&found) != nil {
		platform.Error(w, 404, "Upload not found; start it again")
		return nil, "", false
	}
	if !v.fs.Access.Caps.Create {
		fail(w, errDenied)
		return nil, "", false
	}
	return v, id, true
}

func (m *Module) linkUploadPiece(w http.ResponseWriter, r *http.Request) {
	v, id, ok := m.linkUpload(w, r)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		platform.Error(w, 400, "offset (the bytes already sent) is required")
		return
	}
	if v.MaxUploadBytes != nil && offset+r.ContentLength > *v.MaxUploadBytes {
		platform.Error(w, 413, fmt.Sprintf("Files through this link can be at most %d bytes", *v.MaxUploadBytes))
		return
	}
	pl, err := v.fs.place()
	if err != nil {
		fail(w, err)
		return
	}
	body := &deadlineReader{r: r.Body, rc: http.NewResponseController(w)}
	up, err := m.writeUpload(r.Context(), pl, v.ID, id, offset, r.ContentLength, body)
	if err != nil {
		uploadError(w, err)
		return
	}
	up.Path = v.outside(up.Path)
	platform.JSON(w, 200, up)
}

// LinkCommitInput finishes a link upload; Name is who uploaded, as they
// typed it (optional), for Activity.
type LinkCommitInput struct {
	SHA256 string `json:"sha256,omitempty"`
	Name   string `json:"name,omitempty"`
}

func (m *Module) linkUploadCommit(w http.ResponseWriter, r *http.Request) {
	v, id, ok := m.linkUpload(w, r)
	if !ok {
		return
	}
	var in LinkCommitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		if utf8.RuneCountInString(name) > 80 {
			name = string([]rune(name)[:80])
		}
		v.fs.Who += " (" + strings.Map(func(r rune) rune {
			if r < 32 {
				return -1
			}
			return r
		}, name) + ")"
	}
	pl, err := v.fs.place()
	if err != nil {
		fail(w, err)
		return
	}
	ctx := r.Context()
	entry, up, err := m.commitUpload(ctx, pl, v.ID, id, in.SHA256)
	var off *Offset
	if up.Path != "" && !errors.As(err, &off) {
		if err == nil {
			m.addUsage(ctx, v.ShareID, up.Size)
			_, _ = m.DB.Exec(ctx, `UPDATE file_share_links SET uploads=uploads+1 WHERE id::text=$1`, v.ID)
			if v.Notify {
				go m.notifyCreator(context.WithoutCancel(ctx), v.Link, "A file arrived through your link",
					fmt.Sprintf("%s uploaded %s (%d bytes) through your link “%s”.", v.fs.Who, path.Base(up.Path), up.Size, v.Label))
			}
		}
		v.fs.Record(ctx, "upload", up.Path, up.Size, outcome(err))
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	out := Entry{Name: path.Base(up.Path), Type: "file", Size: up.Size}
	if entry != nil {
		out = Entry{Name: entry.Name, Type: entry.Type, Size: entry.Size, Modified: entry.Modified}
	}
	platform.JSON(w, 200, out)
}
