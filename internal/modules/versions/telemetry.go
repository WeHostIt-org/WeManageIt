package versions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// retiredCollector is the SHA-256 of the address that was the default until
// WeManageIt stopped having one: nothing is ever sent to its makers. The
// report goes only to a collector an administrator enters. A setting that
// still names that address is turned off and cleared when Core starts, and it
// is refused when saved.
const retiredCollector = "a8db0f71d44af6d8377df9dd76f8b03b2493c4e26c89ffbcdbe0e9ce675889bf"

func retired(collector string) bool {
	sum := sha256.Sum256([]byte(collector))
	return hex.EncodeToString(sum[:]) == retiredCollector
}

// MaxTelemetryBytes bounds a telemetry report.
const MaxTelemetryBytes = 4096

const telemetrySchema = `CREATE TABLE IF NOT EXISTS telemetry_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),enabled boolean NOT NULL DEFAULT false,
 collector text NOT NULL DEFAULT '',installation text NOT NULL DEFAULT '',sent_at timestamptz,last_report jsonb,error text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1);
INSERT INTO telemetry_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
UPDATE telemetry_settings SET enabled=false,collector='',installation='',sent_at=NULL,last_report=NULL,error='',version=version+1 WHERE encode(sha256(convert_to(collector,'UTF8')),'hex')='` + retiredCollector + `';`

// Report is everything telemetry sends: a random installation ID, the
// build and platform, bucketed counts and which features are used. No
// names, addresses, contents, secrets or vulnerability data.
type Report struct {
	Schema       int               `json:"schema"`
	Installation string            `json:"installation"`
	Version      string            `json:"version"`
	OS           string            `json:"os"`
	Arch         string            `json:"arch"`
	Database     string            `json:"database"`
	Counts       map[string]string `json:"counts"`
	Agents       map[string]string `json:"agentPlatforms"`
	Features     map[string]bool   `json:"features"`
}

// TelemetrySettings is whether telemetry is on, where it goes, and what
// was last sent.
type TelemetrySettings struct {
	Enabled    bool       `json:"enabled"`
	Collector  string     `json:"collector"`
	SentAt     *time.Time `json:"sentAt"`
	LastReport *Report    `json:"lastReport"`
	Error      string     `json:"error"`
	Version    int        `json:"version"`
}

// bucket turns a count into a range, so exact sizes are never sent.
func bucket(n int) string {
	switch {
	case n == 0:
		return "0"
	case n == 1:
		return "1"
	case n <= 5:
		return "2-5"
	case n <= 20:
		return "6-20"
	case n <= 100:
		return "21-100"
	}
	return "100+"
}

// count runs a count query, 0 when its table does not exist (a module that
// never started).
func (m *Module) count(ctx context.Context, query string) int {
	var n int
	if m.DB.QueryRow(ctx, query).Scan(&n) != nil {
		return 0
	}
	return n
}

// report builds the telemetry report with an installation ID.
func (m *Module) report(ctx context.Context, installation string) Report {
	r := Report{Schema: 1, Installation: installation, Version: m.Current, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Counts: map[string]string{}, Agents: map[string]string{}, Features: map[string]bool{}}
	var server string
	if m.DB.QueryRow(ctx, `SHOW server_version`).Scan(&server) == nil {
		if major, _, ok := strings.Cut(server, "."); ok {
			r.Database = "postgresql " + strings.Fields(major)[0]
		}
	}
	counts := map[string]string{
		"environments":   `SELECT count(*) FROM environments`,
		"agents":         `SELECT count(*) FROM agents WHERE NOT revoked`,
		"stacks":         `SELECT count(*) FROM stacks`,
		"users":          `SELECT count(*) FROM users WHERE status='active'`,
		"backupPolicies": `SELECT count(*) FROM backup_policies`,
		"repositories":   `SELECT count(*) FROM backup_repositories`,
		"procedures":     `SELECT count(*) FROM procedures`,
	}
	for k, q := range counts {
		r.Counts[k] = bucket(m.count(ctx, q))
	}
	if rows, err := m.DB.Query(ctx, `SELECT platform,count(*) FROM agents WHERE NOT revoked AND platform<>'' GROUP BY platform`); err == nil {
		for rows.Next() {
			var p string
			var n int
			if rows.Scan(&p, &n) == nil && versionLike(p) && len(r.Agents) < 16 {
				r.Agents[p] = bucket(n)
			}
		}
		rows.Close()
	}
	features := map[string]string{
		"backups":            `SELECT count(*) FROM backup_policies WHERE enabled`,
		"kubernetes":         `SELECT count(*) FROM environments WHERE kind='kubernetes'`,
		"proxmox":            `SELECT count(*) FROM proxmox_integrations`,
		"singleSignOn":       `SELECT count(*) FROM auth_providers WHERE enabled`,
		"vulnerabilityScans": `SELECT count(*) FROM vuln_scans`,
		"alerters":           `SELECT count(*) FROM alerters WHERE enabled`,
	}
	for k, q := range features {
		r.Features[k] = m.count(ctx, q) > 0
	}
	return r
}

// versionLike accepts platform strings such as linux/amd64.
func versionLike(s string) bool {
	if len(s) > 32 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '/') {
			return false
		}
	}
	return true
}

func (m *Module) telemetrySettings(ctx context.Context) (TelemetrySettings, string, error) {
	var s TelemetrySettings
	var installation string
	var last []byte
	err := m.DB.QueryRow(ctx, `SELECT enabled,collector,installation,sent_at,last_report,error,version FROM telemetry_settings`).
		Scan(&s.Enabled, &s.Collector, &installation, &s.SentAt, &last, &s.Error, &s.Version)
	if len(last) > 0 {
		var r Report
		if json.Unmarshal(last, &r) == nil {
			s.LastReport = &r
		}
	}
	return s, installation, err
}

func (m *Module) getTelemetry(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, _, err := m.telemetrySettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load telemetry settings")
		return
	}
	platform.JSON(w, 200, s)
}

// previewTelemetry shows exactly what would be sent now.
func (m *Module) previewTelemetry(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_, installation, _ := m.telemetrySettings(r.Context())
	if installation == "" {
		installation = "(a random ID, made when telemetry is turned on)"
	}
	platform.JSON(w, 200, m.report(r.Context(), installation))
}

// saveTelemetry turns telemetry on (with a new random installation ID) or
// off (forgetting the ID), and sets the collector.
func (m *Module) saveTelemetry(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Enabled   bool   `json:"enabled"`
		Collector string `json:"collector"`
		Version   int    `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Collector = strings.TrimSpace(in.Collector)
	if in.Collector != "" || in.Enabled {
		if u, err := url.Parse(in.Collector); err != nil || u.Scheme != "https" || u.Host == "" || len(in.Collector) > 2048 {
			platform.Error(w, 400, "The collector must be an https URL")
			return
		}
	}
	if retired(in.Collector) {
		platform.Error(w, 400, "WeManageIt sends nothing to its makers. Enter a collector of your own")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE telemetry_settings SET enabled=$1,collector=$2,
 installation=CASE WHEN $1 AND installation='' THEN $3 WHEN NOT $1 THEN '' ELSE installation END,
 sent_at=CASE WHEN $1 THEN sent_at END,last_report=CASE WHEN $1 THEN last_report END,error='',version=version+1 WHERE version=$4`,
		in.Enabled, in.Collector, platform.ID(), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save telemetry settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "telemetry."+map[bool]string{true: "enable", false: "disable"}[in.Enabled], "telemetry", "success")
	m.getTelemetry(w, r)
}

// SendTelemetry sends a report when telemetry is on and a week has passed
// (or force).
func (m *Module) SendTelemetry(ctx context.Context, force bool) error {
	s, installation, err := m.telemetrySettings(ctx)
	if err != nil || !s.Enabled || installation == "" {
		return err
	}
	if !force && s.SentAt != nil && m.now().Sub(*s.SentAt) < 7*24*time.Hour {
		return nil
	}
	report := m.report(ctx, installation)
	body, _ := json.Marshal(report)
	if len(body) > MaxTelemetryBytes {
		return errors.New("The telemetry report is larger than its bound")
	}
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.Collector, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := client.Do(req)
	message := ""
	if err != nil {
		message = "The collector did not answer"
	} else {
		res.Body.Close()
		if res.StatusCode >= 300 {
			message = "The collector answered HTTP " + strconv.Itoa(res.StatusCode)
		}
	}
	if message != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE telemetry_settings SET error=$1`, message)
		return errors.New(message)
	}
	_, err = m.DB.Exec(ctx, `UPDATE telemetry_settings SET sent_at=$1,last_report=$2,error='' WHERE enabled`, m.now(), body)
	return err
}

func (m *Module) sendNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := m.SendTelemetry(r.Context(), true); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = errors.New("Telemetry is off")
		}
		platform.Error(w, 502, err.Error())
		return
	}
	m.getTelemetry(w, r)
}
