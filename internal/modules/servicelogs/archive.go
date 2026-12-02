package servicelogs

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
)

// Service logs can be archived to S3-compatible storage: each complete
// hour becomes one gzip-compressed JSON-lines object, written once the
// hour is over and before retention removes its lines from the database.

// Archive is where service logs are archived and how archiving went.
type Archive struct {
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	PathStyle bool   `json:"pathStyle"`
	AccessKey string `json:"accessKey"`
	// HasSecret reports that a secret key is stored; it is never shown.
	HasSecret bool `json:"hasSecret"`
	// Through is the end of the last hour archived: lines before it are in
	// storage.
	Through *time.Time `json:"through"`
	LastRun *time.Time `json:"lastRun"`
	Objects int        `json:"objects"`
	Error   string     `json:"error"`
	Version int        `json:"version"`
}

// ArchiveInput changes the archive. An empty secretKey keeps the stored
// one; set clearSecret to remove it.
type ArchiveInput struct {
	Enabled     bool   `json:"enabled"`
	Endpoint    string `json:"endpoint"`
	Region      string `json:"region"`
	Bucket      string `json:"bucket"`
	Prefix      string `json:"prefix"`
	PathStyle   bool   `json:"pathStyle"`
	AccessKey   string `json:"accessKey"`
	SecretKey   string `json:"secretKey"`
	ClearSecret bool   `json:"clearSecret"`
	Version     int    `json:"version"`
}

// stored is the settings row; the secret key is sealed with the vault.
type stored struct {
	Archive
	Secret string `json:"secret"`
}

// maxHoursPerRun bounds one archiving run, so a long outage of the
// storage catches up over several runs.
const maxHoursPerRun = 48

// archiveLock is held, on a connection of its own, while one Core
// archives, so several Cores never write the same hour at once.
const archiveLock = ":wmi.servicelogs.archive"

func (m *Module) loadArchive(ctx context.Context) (stored, error) {
	var s stored
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='service_log_archive'`).Scan(&raw)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	s.HasSecret = s.Secret != ""
	return s, nil
}

func (m *Module) saveArchive(ctx context.Context, s *stored, expected int) (bool, error) {
	s.Version = expected + 1
	s.HasSecret = s.Secret != ""
	raw, _ := json.Marshal(s)
	tag, err := m.DB.Exec(ctx, `UPDATE settings SET value=$1 WHERE key='service_log_archive' AND (value->>'version')::int=$2`, raw, expected)
	return err == nil && tag.RowsAffected() == 1, err
}

// client builds the storage client from the settings.
func (m *Module) client(s stored) (*s3.Client, error) {
	secret := ""
	if s.Secret != "" {
		var err error
		if secret, err = m.Vault.Open(s.Secret); err != nil {
			return nil, errors.New("The stored secret key could not be decrypted")
		}
	}
	c := &s3.Client{Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, AccessKey: s.AccessKey, SecretKey: secret, PathStyle: s.PathStyle, HTTP: m.HTTP}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 2 * time.Minute}
	}
	return c, nil
}

// key names an hour's object: prefix/service-logs/2026/10/21/14.jsonl.gz
// (UTC).
func key(prefix string, hour time.Time) string {
	p := strings.Trim(prefix, "/")
	if p != "" {
		p += "/"
	}
	return p + hour.UTC().Format("service-logs/2006/01/02/15") + ".jsonl.gz"
}

func validArchive(in *ArchiveInput) error {
	in.Endpoint, in.Bucket, in.Prefix = strings.TrimSpace(in.Endpoint), strings.TrimSpace(in.Bucket), strings.Trim(strings.TrimSpace(in.Prefix), "/")
	in.Region, in.AccessKey = strings.TrimSpace(in.Region), strings.TrimSpace(in.AccessKey)
	if in.Region == "" {
		in.Region = "us-east-1"
	}
	if !in.Enabled && in.Endpoint == "" {
		return nil
	}
	u, err := url.Parse(in.Endpoint)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return errors.New("The endpoint must be an http or https URL, such as https://s3.eu-west-1.amazonaws.com")
	case in.Bucket == "" || len(in.Bucket) > 63 || strings.ContainsAny(in.Bucket, "/ "):
		return errors.New("Name the bucket (up to 63 characters, no slashes)")
	case len(in.Prefix) > 200 || strings.Contains(in.Prefix, ".."):
		return errors.New("Use a prefix of up to 200 characters without ..")
	case in.AccessKey == "" || len(in.AccessKey) > 256:
		return errors.New("Give the access key")
	}
	// An address or localhost cannot carry the bucket in the host name.
	if h := u.Hostname(); net.ParseIP(h) != nil || h == "localhost" {
		in.PathStyle = true
	}
	return nil
}

func (m *Module) getArchive(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.loadArchive(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the archive settings")
		return
	}
	platform.JSON(w, 200, s.Archive)
}

// putArchive saves the archive. Turning it on writes and deletes a probe
// object first, so a wrong endpoint, bucket or key is refused at once.
func (m *Module) putArchive(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ArchiveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validArchive(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	s, err := m.loadArchive(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the archive settings")
		return
	}
	s.Enabled, s.Endpoint, s.Region, s.Bucket, s.Prefix, s.PathStyle, s.AccessKey = in.Enabled, in.Endpoint, in.Region, in.Bucket, in.Prefix, in.PathStyle, in.AccessKey
	switch {
	case in.SecretKey != "":
		s.Secret = m.Vault.Seal(in.SecretKey)
	case in.ClearSecret:
		s.Secret = ""
	}
	if s.Enabled {
		if s.Secret == "" {
			platform.Error(w, 400, "Give the secret key")
			return
		}
		c, err := m.client(s)
		if err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			probe := strings.TrimPrefix(strings.Trim(s.Prefix, "/")+"/service-logs/.wemanageit-check", "/")
			if err = c.Put(ctx, probe, strings.NewReader("ok\n"), 3, "text/plain"); err == nil {
				_ = c.Delete(ctx, probe)
			}
			cancel()
		}
		if err != nil {
			platform.Error(w, 400, "The storage refused a test write: "+err.Error())
			return
		}
		// Start from the oldest line still kept, so nothing kept is skipped.
		if s.Through == nil {
			var oldest *time.Time
			_ = m.DB.QueryRow(r.Context(), `SELECT min(at) FROM service_logs`).Scan(&oldest)
			start := time.Now().UTC().Truncate(time.Hour)
			if oldest != nil {
				start = oldest.UTC().Truncate(time.Hour)
			}
			s.Through = &start
		}
	}
	s.Error = ""
	ok, err := m.saveArchive(r.Context(), &s, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the archive settings")
		return
	}
	if !ok {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "service_logs.archive", "service_logs", "success")
	platform.JSON(w, 200, s.Archive)
}

// runArchive archives now, for administrators, and returns the result.
func (m *Module) runArchive(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	m.flush(ctx)
	_, err := m.ArchiveNow(ctx)
	s, lerr := m.loadArchive(r.Context())
	if lerr != nil {
		platform.Error(w, 500, "Could not load the archive settings")
		return
	}
	if err != nil && s.Error == "" {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, s.Archive)
}

// archiveMu keeps one archiving run per process; the database lock keeps
// one across Cores.
var archiveMu sync.Mutex

// ArchiveNow writes every complete hour not archived yet (up to
// maxHoursPerRun) and returns how many objects it wrote. It does nothing
// when archiving is off or another Core is archiving.
func (m *Module) ArchiveNow(ctx context.Context) (int, error) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	conn, err := platform.LockConn(ctx, m.DB, archiveLock, false)
	if err != nil || conn == nil {
		return 0, err
	}
	defer conn.Close(context.Background())
	s, err := m.loadArchive(ctx)
	if err != nil || !s.Enabled || s.Through == nil {
		return 0, err
	}
	c, err := m.client(s)
	if err != nil {
		return 0, m.record(ctx, s, 0, err)
	}
	now := m.clock().UTC()
	written := 0
	hour := s.Through.UTC().Truncate(time.Hour)
	for ; written < maxHoursPerRun && !hour.Add(time.Hour).After(now.Add(-time.Minute)); hour = hour.Add(time.Hour) {
		if err = m.archiveHour(ctx, c, s.Prefix, hour); err != nil {
			break
		}
		next := hour.Add(time.Hour)
		s.Through = &next
		written++
	}
	return written, m.record(ctx, s, written, err)
}

// record saves how a run went: the hours archived, and the error that
// stopped it.
func (m *Module) record(ctx context.Context, s stored, written int, failure error) error {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := m.clock().UTC()
	msg := ""
	if failure != nil {
		msg = failure.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, err := m.DB.Exec(c, `UPDATE settings SET value=value||jsonb_build_object('through',$1::timestamptz,'lastRun',$2::timestamptz,'error',$3::text,
 'objects',COALESCE((value->>'objects')::int,0)+$4) WHERE key='service_log_archive'`, s.Through, now, msg, written)
	if failure != nil {
		slog.ErrorContext(ctx, "Service log archive failed", "error", failure)
		return failure
	}
	return err
}

// archiveHour writes one hour's lines, oldest first, as gzip-compressed
// JSON lines. An hour without lines is written too, so the archive shows
// it was covered.
func (m *Module) archiveHour(ctx context.Context, c *s3.Client, prefix string, hour time.Time) error {
	qctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rows, err := m.DB.Query(qctx, `SELECT at,source,level,message FROM service_logs WHERE at>=$1 AND at<$2 ORDER BY at,id`, hour, hour.Add(time.Hour))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	enc := json.NewEncoder(zw)
	lines := 0
	for rows.Next() {
		var l struct {
			At      time.Time `json:"at"`
			Source  string    `json:"source"`
			Level   string    `json:"level"`
			Message string    `json:"message"`
		}
		if err = rows.Scan(&l.At, &l.Source, &l.Level, &l.Message); err != nil {
			rows.Close()
			return err
		}
		if err = enc.Encode(l); err != nil {
			rows.Close()
			return err
		}
		lines++
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if err = zw.Close(); err != nil {
		return err
	}
	pctx, pcancel := context.WithTimeout(ctx, 2*time.Minute)
	defer pcancel()
	if err = c.Put(pctx, key(prefix, hour), &buf, int64(buf.Len()), "application/gzip"); err != nil {
		return fmt.Errorf("writing %s (%d lines): %w", key(prefix, hour), lines, err)
	}
	return nil
}

// archivedThrough is the end of the last archived hour while archiving is
// on, so retention never removes lines that are not in storage yet.
func (m *Module) archivedThrough(ctx context.Context) *time.Time {
	s, err := m.loadArchive(ctx)
	if err != nil || !s.Enabled {
		return nil
	}
	return s.Through
}

func (m *Module) clock() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
