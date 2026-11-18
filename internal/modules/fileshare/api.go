package fileshare

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Register adds the File Sharing management API to the private mux.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/file-shares", m.listShares)
	mux.HandleFunc("POST /api/file-shares", m.createShare)
	mux.HandleFunc("GET /api/file-shares/sources", m.sources)
	mux.HandleFunc("GET /api/file-shares/{id}", m.getShare)
	mux.HandleFunc("PUT /api/file-shares/{id}", m.updateShare)
	mux.HandleFunc("POST /api/file-shares/{id}/archive", m.setState("archived"))
	mux.HandleFunc("POST /api/file-shares/{id}/restore", m.setState("active"))
	mux.HandleFunc("POST /api/file-shares/{id}/confirm-mount", m.confirmMount)
	mux.HandleFunc("GET /api/file-shares/{id}/usage", m.getUsage)
	mux.HandleFunc("POST /api/file-shares/{id}/usage", m.scanUsage)
	mux.HandleFunc("GET /api/file-shares/{id}/grants", m.listGrants)
	mux.HandleFunc("POST /api/file-shares/{id}/grants", m.createGrant)
	mux.HandleFunc("PUT /api/file-shares/{id}/grants/{grant}", m.updateGrant)
	mux.HandleFunc("DELETE /api/file-shares/{id}/grants/{grant}", m.revokeGrant)
	mux.HandleFunc("GET /api/file-shares/{id}/principals", m.principals)
	mux.HandleFunc("GET /api/file-shares/{id}/activity", m.activity)
	mux.HandleFunc("GET /api/file-sharing/summary", m.summary)
	mux.HandleFunc("GET /api/share-users", m.listShareUsers)
	mux.HandleFunc("POST /api/share-users", m.createShareUser)
	mux.HandleFunc("GET /api/share-users/providers", m.shareProviders)
	mux.HandleFunc("GET /api/share-users/directory", m.findDirectoryAccount)
	mux.HandleFunc("GET /api/share-users/{id}", m.getShareUser)
	mux.HandleFunc("PUT /api/share-users/{id}", m.changeShareUser)
	mux.HandleFunc("POST /api/share-users/{id}/suspend", m.setShareUserState(true))
	mux.HandleFunc("POST /api/share-users/{id}/resume", m.setShareUserState(false))
	mux.HandleFunc("POST /api/share-users/{id}/invite", m.inviteShareUser)
	mux.HandleFunc("POST /api/share-users/{id}/password", m.setShareUserPassword)
	mux.HandleFunc("GET /api/share-users/{id}/secrets", m.userSecrets)
	mux.HandleFunc("POST /api/share-users/{id}/secrets", m.addUserSecret)
	mux.HandleFunc("POST /api/share-users/{id}/secrets/{secret}/revoke", m.revokeUserSecret)
	mux.HandleFunc("GET /api/me/file-access", m.myAccess)
	mux.HandleFunc("POST /api/me/file-access", m.addMyAccess)
	mux.HandleFunc("POST /api/me/file-access/{secret}/revoke", m.revokeMyAccess)
	mux.HandleFunc("GET /api/file-protocols", m.listProtocols)
	mux.HandleFunc("POST /api/file-protocols/sftp/rotate-key", m.rotateKey)
	mux.HandleFunc("PUT /api/file-protocols/{protocol}", m.updateProtocol)
	mux.HandleFunc("GET /api/file-page", m.getFilePage)
	mux.HandleFunc("PUT /api/file-page", m.updateFilePage)
	mux.HandleFunc("POST /api/file-page/domain/verify", m.verifyHostname)
	mux.HandleFunc("GET /api/file-connectors", m.listConnectors)
	mux.HandleFunc("POST /api/file-connectors", m.createConnector)
	mux.HandleFunc("GET /api/file-connectors/servers/{environment}", m.connectorServer)
	mux.HandleFunc("GET /api/file-connectors/{id}", m.getConnector)
	mux.HandleFunc("PUT /api/file-connectors/{id}", m.updateConnector)
	mux.HandleFunc("GET /api/file-sharing/settings", m.getSettings)
	mux.HandleFunc("GET /api/file-connections", m.listConnections)
	mux.HandleFunc("POST /api/file-connections", m.saveConnection)
	mux.HandleFunc("GET /api/file-connections/{id}", m.getConnection)
	mux.HandleFunc("PUT /api/file-connections/{id}", m.saveConnection)
	mux.HandleFunc("POST /api/file-connections/{id}/test", m.testConnection)
	mux.HandleFunc("GET /api/file-connections/{id}/files", m.browseConnection)
	mux.HandleFunc("GET /api/file-connections/{id}/files/download", m.downloadConnection)
	mux.HandleFunc("PUT /api/file-sharing/settings", m.updateSettings)
	mux.HandleFunc("GET /api/transfer-jobs", m.listTransferJobs)
	mux.HandleFunc("POST /api/transfer-jobs", m.saveTransferJob)
	mux.HandleFunc("GET /api/transfer-jobs/{id}", m.getTransferJob)
	mux.HandleFunc("PUT /api/transfer-jobs/{id}", m.saveTransferJob)
	mux.HandleFunc("POST /api/transfer-jobs/{id}/run", m.runTransferJob)
	mux.HandleFunc("GET /api/file-shares/{id}/links", m.listLinks)
	mux.HandleFunc("POST /api/file-shares/{id}/links", m.createLink)
	mux.HandleFunc("POST /api/file-shares/{id}/links/{link}/revoke", m.revokeLink)
}

// Usage is a share's measured usage.
type Usage struct {
	UsedBytes  int64      `json:"usedBytes"`
	QuotaBytes *int64     `json:"quotaBytes"`
	UsedAt     *time.Time `json:"usedAt"`
}

func (m *Module) getUsage(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	platform.JSON(w, 200, Usage{UsedBytes: s.UsedBytes, QuotaBytes: s.QuotaBytes, UsedAt: s.UsedAt})
}

func (m *Module) scanUsage(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	if err := m.rescan(r.Context(), s.ID); err != nil {
		fail(w, err)
		return
	}
	s, _ = m.Get(r.Context(), s.ID)
	platform.JSON(w, 200, Usage{UsedBytes: s.UsedBytes, QuotaBytes: s.QuotaBytes, UsedAt: s.UsedAt})
}

// TransferPage is a page of a share's Activity, newest first.
type TransferPage struct {
	Items []Transfer `json:"items"`
	// Before is the cursor of the next (older) page, 0 at the end.
	Before int64 `json:"before"`
}

// activity reads a share's Activity: File sharing management, a Manage
// grant on it, or the audit right.
func (m *Module) activity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := m.Get(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	u := platform.CurrentUser(r)
	if !m.manager(r) && m.directLevel(ctx, u.ID, s.ID) != "manage" && (m.HasRight == nil || !m.HasRight(ctx, u.ID, "audit.read")) {
		platform.Error(w, 403, "You do not manage this share")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	action := q.Get("action")
	rows, err := m.DB.Query(ctx, `SELECT id,at,coalesce(share_id::text,''),coalesce(user_id::text,''),coalesce(link_id::text,''),who,protocol,action,path,bytes,outcome,
 coalesce(host(client_ip),''),session,detail FROM file_transfers
 WHERE share_id=$1 AND ($2=0 OR id<$2) AND ($3='' OR protocol=$3) AND ($4='' OR user_id::text=$4)
 AND ($5='' OR ($5='uploads' AND action='upload') OR ($5='downloads' AND action='download') OR ($5='changes' AND action IN ('mkdir','rename','delete'))
  OR ($5='signins' AND action LIKE 'signin%') OR ($5='refused' AND outcome LIKE 'refused%'))
 ORDER BY id DESC LIMIT $6`, s.ID, before, q.Get("protocol"), q.Get("user"), action, limit)
	if err != nil {
		fail(w, err)
		return
	}
	page, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Transfer, error) {
		var t Transfer
		err := row.Scan(&t.ID, &t.At, &t.ShareID, &t.UserID, &t.LinkID, &t.Who, &t.Protocol, &t.Action, &t.Path, &t.Bytes, &t.Outcome, &t.Addr, &t.Session, &t.Detail)
		return t, err
	})
	if err != nil {
		fail(w, err)
		return
	}
	out := TransferPage{Items: page}
	if out.Items == nil {
		out.Items = []Transfer{}
	}
	if len(page) == limit {
		out.Before = page[len(page)-1].ID
	}
	platform.JSON(w, 200, out)
}

// Summary is the File Sharing workspace's figures.
type Summary struct {
	Shares            int   `json:"shares"`
	Archived          int   `json:"archived"`
	OnServers         int   `json:"onServers"`
	Volumes           int   `json:"volumes"`
	Gateway           int   `json:"gateway"`
	People            int   `json:"people"`
	ShareUsers        int   `json:"shareUsers"`
	Users             int   `json:"users"`
	Links             int   `json:"links"`
	LinksExpiringSoon int   `json:"linksExpiringSoon"`
	Bytes24h          int64 `json:"bytes24h"`
	Files24h          int   `json:"files24h"`
	Refused24h        int   `json:"refused24h"`
}

func (m *Module) summary(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "File sharing management needed")
		return
	}
	ctx := r.Context()
	var s Summary
	err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='active'),count(*) FILTER (WHERE state='archived'),
 count(*) FILTER (WHERE state='active' AND source IN ('folder','mount')),count(*) FILTER (WHERE state='active' AND source='volume'),
 count(*) FILTER (WHERE state='active' AND source='remote') FROM file_shares`).Scan(&s.Shares, &s.Archived, &s.OnServers, &s.Volumes, &s.Gateway)
	if err != nil {
		fail(w, err)
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(DISTINCT u.id),count(DISTINCT u.id) FILTER (WHERE u.kind='share'),count(DISTINCT u.id) FILTER (WHERE u.kind='person')
 FROM file_share_grants g JOIN file_shares sh ON sh.id=g.share_id AND sh.state='active'
 JOIN users u ON u.status='active' AND `+principalMatch("g", "u.id::text")+` WHERE g.expires_at IS NULL OR g.expires_at>now()`).Scan(&s.People, &s.ShareUsers, &s.Users)
	_ = m.DB.QueryRow(ctx, `SELECT coalesce(sum(bytes) FILTER (WHERE outcome='success' AND action IN ('upload','download')),0),
 count(*) FILTER (WHERE outcome='success' AND action IN ('upload','download')),count(*) FILTER (WHERE outcome LIKE 'refused%')
 FROM file_transfers WHERE at>now()-interval '24 hours'`).Scan(&s.Bytes24h, &s.Files24h, &s.Refused24h)
	m.linkSummary(ctx, &s)
	platform.JSON(w, 200, s)
}

// linkSummary counts active links (phase F5).
func (m *Module) linkSummary(ctx context.Context, s *Summary) {
	if linkSummaryHook != nil {
		linkSummaryHook(ctx, m, s)
	}
}

var linkSummaryHook func(ctx context.Context, m *Module, s *Summary)

// linkCountSQL counts a share's (alias s) active links; phase F5 has them.
var linkCountSQL = `0`

// revokeShareLinks revokes every link of a share (phase F5).
func (m *Module) revokeShareLinks(ctx context.Context, tx pgx.Tx, share, by string) error {
	if revokeLinksHook != nil {
		return revokeLinksHook(ctx, tx, share, by)
	}
	return nil
}

var revokeLinksHook func(ctx context.Context, tx pgx.Tx, share, by string) error
