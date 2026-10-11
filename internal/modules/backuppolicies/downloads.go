package backuppolicies

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// schemaDownloads (version 12) keeps download tickets: short-lived and
// single-use, for one path of one snapshot, by the user who asked.
const schemaDownloads = `CREATE TABLE backup_download_tickets(token_hash text PRIMARY KEY,snapshot_id uuid NOT NULL REFERENCES backup_snapshots(id) ON DELETE CASCADE,
 path text NOT NULL,archive boolean NOT NULL,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,user_id text NOT NULL,username text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,used_at timestamptz);
INSERT INTO module_migrations VALUES('backuppolicies',12);`

// ticketLifetime is how long a download ticket can be used.
const ticketLifetime = time.Minute

// DownloadInput asks for a download of Path in a snapshot: a file, or, with
// Archive, a directory as a ZIP archive, through EnvironmentID's agent (by
// default as browsing chooses).
type DownloadInput struct {
	Path          string `json:"path"`
	Archive       bool   `json:"archive"`
	EnvironmentID string `json:"environmentId"`
}

// DownloadTicket is a single-use URL for the download, valid until
// ExpiresAt.
type DownloadTicket struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	Server    string    `json:"server"`
	Filename  string    `json:"filename"`
}

func ticketHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// downloadName is the file a download saves as.
func downloadName(p, snapshot string, archive bool) string {
	name := path.Base(p)
	if p == "/" || name == "" || name == "/" {
		name = "snapshot-" + snapshot[:min(8, len(snapshot))]
	}
	if archive {
		name += ".zip"
	}
	return name
}

// downloadTicket issues a ticket for a file or directory of a snapshot.
func (m *Module) downloadTicket(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DownloadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !strings.HasPrefix(in.Path, "/") || path.Clean(in.Path) != in.Path || !clean(in.Path) || len(in.Path) > 4096 {
		platform.Error(w, 400, "Choose an absolute path in the snapshot, such as /srv/app/config.yml")
		return
	}
	var snapshot, host string
	var repository *string
	if m.DB.QueryRow(r.Context(), `SELECT snapshot,host,repository_id::text FROM backup_snapshots WHERE id::text=$1`, r.PathValue("id")).Scan(&snapshot, &host, &repository) != nil {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	if repository == nil {
		platform.Error(w, 409, "This snapshot's repository was removed from WeManageIt; add it again with its password to download from it")
		return
	}
	env, server, err := m.browseServer(r.Context(), in.EnvironmentID, host)
	if err != nil {
		code := 409
		if in.EnvironmentID != "" {
			code = 400
		}
		platform.Error(w, code, err.Error())
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		platform.Error(w, 500, "Could not issue a download")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	u := platform.CurrentUser(r)
	t := DownloadTicket{URL: "/api/backup-downloads/" + token, ExpiresAt: time.Now().Add(ticketLifetime).UTC(), Server: server, Filename: downloadName(in.Path, snapshot, in.Archive)}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO backup_download_tickets(token_hash,snapshot_id,path,archive,environment_id,user_id,username,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		ticketHash(token), r.PathValue("id"), in.Path, in.Archive, env, u.ID, u.Username, t.ExpiresAt); err != nil {
		platform.Error(w, 500, "Could not issue a download")
		return
	}
	// Spent and expired tickets are not kept.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM backup_download_tickets WHERE expires_at<now()-interval '1 day'`)
	platform.JSON(w, 200, t)
}

// download streams a ticket's file or ZIP archive from the snapshot
// through the agent, as it arrives. The ticket works once, for the user
// who asked for it, until it expires.
func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	u := platform.CurrentUser(r)
	var snapshotID, snapshot, dir, env, repository string
	var archive bool
	err := m.DB.QueryRow(r.Context(), `UPDATE backup_download_tickets t SET used_at=now() FROM backup_snapshots s
 WHERE t.token_hash=$1 AND t.used_at IS NULL AND t.expires_at>now() AND t.user_id=$2 AND s.id=t.snapshot_id AND s.repository_id IS NOT NULL
 RETURNING s.id::text,s.snapshot,t.path,t.archive,t.environment_id::text,s.repository_id::text`, ticketHash(r.PathValue("token")), u.ID).
		Scan(&snapshotID, &snapshot, &dir, &archive, &env, &repository)
	if err != nil {
		platform.Error(w, 410, "This download link was used or has expired; start the download again")
		return
	}
	dest, _, err := m.destination(r.Context(), repository)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	if m.Agent == nil {
		platform.Error(w, 503, "Server agents are unavailable")
		return
	}
	name := downloadName(dir, snapshot, archive)
	out := &lazyDownload{w: w, name: name, contentType: "application/octet-stream"}
	if archive {
		out.contentType = "application/zip"
	}
	err = m.agent(r.Context(), env, "download", agentprotocol.Backup{Name: "download", Destinations: []agentprotocol.BackupDestination{dest},
		Download: &agentprotocol.BackupDownload{Snapshot: snapshot, Path: dir, Archive: archive}}, out)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "backup.snapshot.download", dest.Name+"/"+snapshot[:min(8, len(snapshot))]+":"+dir, outcome)
	if err != nil && !out.started {
		platform.Error(w, 502, "Could not download: "+err.Error())
	}
}

// lazyDownload sends the download's headers with its first bytes, so a
// failure before any arrive can still answer with an error.
type lazyDownload struct {
	w                 http.ResponseWriter
	name, contentType string
	started           bool
}

func (l *lazyDownload) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		h := l.w.Header()
		h.Set("Content-Type", l.contentType)
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": l.name}))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		l.w.WriteHeader(200)
	}
	n, err := l.w.Write(p)
	if f, ok := l.w.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}
