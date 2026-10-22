package backuppolicies

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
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
// default the server that made the snapshot; another one needs
// ConfirmServer, its name).
type DownloadInput struct {
	Path          string `json:"path"`
	Archive       bool   `json:"archive"`
	EnvironmentID string `json:"environmentId"`
	ConfirmServer string `json:"confirmServer"`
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
	if err := confirmServer(server, host, in.ConfirmServer); err != nil {
		platform.Error(w, 400, err.Error())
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
	out := &lazyDownload{w: w, rc: http.NewResponseController(w), name: name, contentType: "application/octet-stream"}
	if archive {
		out.contentType = "application/zip"
	}
	// A download can take longer than the server's write timeout: the
	// deadline moves on while it streams.
	stop := out.keepAlive(downloadExtendEvery)
	err = m.agent(r.Context(), env, "download", agentprotocol.Backup{Name: "download", Destinations: []agentprotocol.BackupDestination{dest},
		Download: &agentprotocol.BackupDownload{Snapshot: snapshot, Path: dir, Archive: archive}}, out)
	stop()
	// The download succeeded only if the agent finished and every byte
	// reached the client.
	err = downloadOutcome(err, out.writeErr(), r.Context().Err())
	outcome, details := "success", map[string]any{"bytes": out.bytes, "environmentId": env}
	if err != nil {
		outcome, details["error"] = "failed", err.Error()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "backup.snapshot.download", dest.Name+"/"+snapshot[:min(8, len(snapshot))]+":"+dir, outcome, details))
	cancel()
	if err != nil {
		if !out.started {
			platform.Error(w, 502, "Could not download: "+err.Error())
			return
		}
		// Part of the file went out with 200: break the connection so the
		// browser reports a failed download instead of saving a truncated
		// file as complete.
		panic(http.ErrAbortHandler)
	}
}

// downloadOutcome is why a download failed, or nil when the agent finished
// and the client received everything.
func downloadOutcome(agentErr, writeErr, ctxErr error) error {
	switch {
	case agentErr != nil:
		return agentErr
	case writeErr != nil:
		return errors.New("Sending to the browser failed: " + writeErr.Error())
	case ctxErr != nil:
		return errors.New("The browser stopped the download: " + ctxErr.Error())
	}
	return nil
}

// downloadWriteWindow is how long one write to the client may take; the
// write deadline moves on every downloadExtendEvery while a download
// streams, and before each write.
const (
	downloadWriteWindow = 2 * time.Minute
	downloadExtendEvery = 15 * time.Second
)

// lazyDownload sends the download's headers with its first bytes, so a
// failure before any arrive can still answer with an error. It keeps the
// first write error and moves the write deadline on while it streams.
type lazyDownload struct {
	w                 http.ResponseWriter
	rc                *http.ResponseController
	name, contentType string

	mu       sync.Mutex
	started  bool
	bytes    int64
	err      error
	extended time.Time
}

// extend moves the response's write deadline downloadWriteWindow past now;
// l.mu is held.
func (l *lazyDownload) extend(now time.Time) {
	if l.rc == nil {
		return
	}
	// Writers that cannot set deadlines have no server write timeout to
	// extend either.
	_ = l.rc.SetWriteDeadline(now.Add(downloadWriteWindow))
	l.extended = now
}

// keepAlive extends the write deadline now and every interval until the
// returned stop is called, so pauses in the agent's stream (a large
// directory being zipped) do not hit the server's write timeout.
func (l *lazyDownload) keepAlive(interval time.Duration) (stop func()) {
	l.mu.Lock()
	l.extend(time.Now())
	l.mu.Unlock()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-t.C:
				l.mu.Lock()
				if l.err == nil {
					l.extend(now)
				}
				l.mu.Unlock()
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// writeErr is the first error writing to the client.
func (l *lazyDownload) writeErr() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

func (l *lazyDownload) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return 0, l.err
	}
	if now := time.Now(); now.Sub(l.extended) >= downloadExtendEvery {
		l.extend(now)
	}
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
	l.bytes += int64(n)
	if err == nil && l.rc != nil {
		if ferr := l.rc.Flush(); ferr != nil && !errors.Is(ferr, http.ErrNotSupported) {
			err = ferr
		}
	}
	if err != nil {
		l.err = err
	}
	return n, err
}
