package secanalytics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// sa5Schema is phase SA5: saved hunting queries (hunt_queries), what the
// secret scanner found in Observe's logs (sec_secret_findings, the secret
// itself never kept: a keyed fingerprint and a masked excerpt), and the
// security reports sent to the Alerters (sec_reports).
const sa5Schema = `
CREATE TABLE hunt_queries(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '', source text NOT NULL, condition text NOT NULL DEFAULT '',
 hours integer NOT NULL DEFAULT 24, server text NOT NULL DEFAULT '', facets jsonb NOT NULL DEFAULT '[]', shared boolean NOT NULL DEFAULT false,
 owner_id text NOT NULL, owner_name text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, last_run_at timestamptz);
CREATE INDEX hunt_queries_owner ON hunt_queries(owner_id);
CREATE TABLE sec_secret_findings(
 id bigserial PRIMARY KEY, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, env_key text NOT NULL DEFAULT '',
 kind text NOT NULL, fingerprint text NOT NULL, origin text NOT NULL DEFAULT '', excerpt text NOT NULL DEFAULT '',
 first_at timestamptz NOT NULL, last_at timestamptz NOT NULL, count integer NOT NULL DEFAULT 1,
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','resolved','false_positive')), note text NOT NULL DEFAULT '',
 status_by text NOT NULL DEFAULT '', status_at timestamptz, alert_key text NOT NULL DEFAULT '', alerted_at timestamptz,
 ip_truncated boolean NOT NULL DEFAULT false, updated_at timestamptz NOT NULL);
CREATE INDEX sec_secret_findings_fp ON sec_secret_findings(fingerprint);
CREATE INDEX sec_secret_findings_at ON sec_secret_findings(last_at DESC, id DESC);
CREATE INDEX sec_secret_findings_env ON sec_secret_findings(environment_id, last_at DESC);
CREATE TABLE sec_reports(
 id uuid PRIMARY KEY, kind text NOT NULL, days integer NOT NULL, channel text NOT NULL DEFAULT 'alerters', actor text NOT NULL DEFAULT '',
 summary text NOT NULL DEFAULT '', at timestamptz NOT NULL);
CREATE INDEX sec_reports_at ON sec_reports(at DESC);
INSERT INTO module_migrations VALUES('secanalytics',5);`

// SecretSettings are the secret scanner's choices, for administrators:
// whether it reads Observe's logs, whether Observe masks secrets in log
// lines as they arrive, and how many alerts it raises in a day.
type SecretSettings struct {
	// Enabled turns the scanner on (off by default).
	Enabled bool `json:"enabled"`
	// MaskAtIngest masks what looks like a secret in every log line Core
	// stores, whatever sent it (off by default; the agent's own log
	// collection masks secrets on the Server already).
	MaskAtIngest bool `json:"maskAtIngest"`
	// Inventory also looks for the values Core keeps in Secrets, whatever
	// they look like (off by default); with or without Enabled.
	Inventory bool `json:"inventory"`
	// AlertsPerDay caps the alerts new findings raise in 24 hours (0-200,
	// 20 by default); findings past it are still recorded.
	AlertsPerDay int `json:"alertsPerDay"`
	Version      int `json:"version"`
}

const secretSettingsKey = "secanalytics.secrets"

func defaultSecretSettings() SecretSettings { return SecretSettings{AlertsPerDay: 20} }

func (s SecretSettings) validate() error {
	if s.AlertsPerDay < 0 || s.AlertsPerDay > 200 {
		return errors.New("New findings raise 0-200 alerts a day")
	}
	return nil
}

// Limits of one scan.
const (
	// secretRead is the most log lines one scan reads; a backlog is read
	// over the next scans.
	secretRead = 50000
	// secretFindingsPerRun is the most findings one scan records.
	secretFindingsPerRun = 500
	// secretScanTime is how long one scan may take.
	secretScanTime = 30 * time.Second
	// secretFirstLook is how far back the first scan reads.
	secretFirstLook = time.Hour
)

// secretState is where the scanner stopped reading.
type secretState struct {
	readTo   time.Time
	lastKeys map[string]bool
	lastRun  *time.Time
	lines    int
	found    int
	note     string
	tookMs   int64
}

func (m *Module) secretSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (SecretSettings, error) {
	s := defaultSecretSettings()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, secretSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		return defaultSecretSettings(), nil
	}
	return s, nil
}

// maskEntry is a tenant's masking choice and fingerprint key, as last read.
type maskEntry struct {
	at  time.Time
	on  bool
	key []byte
}

// MaskLogsAtIngest says whether Observe should mask secrets in log lines
// as they arrive for the context's tenant (the scanner's settings, read at
// most every 10 seconds).
func (m *Module) MaskLogsAtIngest(ctx context.Context) bool {
	on, _ := m.maskState(ctx, false)
	return on
}

func (m *Module) maskState(ctx context.Context, needKey bool) (bool, []byte) {
	t := tenant.Of(ctx)
	m.maskCache.mu.Lock()
	if m.maskCache.by == nil {
		m.maskCache.by = map[tenant.ID]*maskEntry{}
	}
	e := m.maskCache.by[t]
	if e == nil {
		e = &maskEntry{}
		m.maskCache.by[t] = e
	}
	fresh := !e.at.IsZero() && time.Since(e.at) < 10*time.Second
	on, key := e.on, e.key
	m.maskCache.mu.Unlock()
	if !fresh {
		if s, err := m.secretSettings(ctx, m.DB); err == nil {
			on = s.MaskAtIngest
			m.maskCache.mu.Lock()
			e.on, e.at = on, time.Now()
			m.maskCache.mu.Unlock()
		}
	}
	if on && needKey && key == nil {
		if k, err := m.secretKey(ctx); err == nil {
			key = k
			m.maskCache.mu.Lock()
			e.key = k
			m.maskCache.mu.Unlock()
		}
	}
	return on, key
}

// forgetMask drops the cached masking choices after the settings change.
func (m *Module) forgetMask() {
	m.maskCache.mu.Lock()
	for _, e := range m.maskCache.by {
		e.at = time.Time{}
	}
	m.maskCache.mu.Unlock()
}

// MaskLog masks the secrets in a log line before Observe stores it, when
// the settings ask for it (Observe's write path, on any Core). Each secret
// becomes [redacted:<kind>:<fingerprint>], so the scanner still records a
// finding for it without the value.
func (m *Module) MaskLog(ctx context.Context, text string) string {
	if text == "" {
		return text
	}
	on, key := m.maskState(ctx, true)
	if !on {
		return text
	}
	out, _ := secretscan.MaskWith(text, func(mt secretscan.Match, v string) string {
		if key == nil {
			// Without the key the secret is still masked, by kind only.
			return "[redacted:" + mt.Kind + "]"
		}
		return secretscan.Marker(mt.Kind, secretscan.Fingerprint(key, mt.Kind, v))
	})
	return out
}

// secretKeyPurpose binds the sealed fingerprint key to what it is for.
const secretKeyPurpose = "secanalytics.fingerprint"

// secretKeyRow is the settings row holding the sealed fingerprint key.
const secretKeyRow = "secanalytics.secretkey"

var errNoVault = errors.New("the fingerprint key needs Core's master key")

// secretKey is the key of the findings' fingerprints, made once per
// installation and kept sealed with Core's master key in the settings
// ({"sealed": ...}); it is never returned, logged or audited. A key kept in
// clear by an earlier version ({"key": ...}) is sealed in place the first
// time it is read, so existing fingerprints still match.
func (m *Module) secretKey(ctx context.Context) ([]byte, error) {
	if m.Vault == nil {
		return nil, errNoVault
	}
	read := func() (sealed, plain string, err error) {
		var raw []byte
		if err = m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, secretKeyRow).Scan(&raw); err != nil {
			return "", "", err
		}
		var v struct {
			Sealed string `json:"sealed"`
			Key    string `json:"key"`
		}
		_ = json.Unmarshal(raw, &v)
		return v.Sealed, v.Key, nil
	}
	sealed, plain, err := read()
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err == nil && sealed == "" && len(plain) == 64 {
		// Migrate a key kept in clear: seal it, only if nobody changed it.
		raw, _ := json.Marshal(map[string]string{"sealed": m.Vault.SealFor(secretKeyPurpose, secretKeyRow, plain)})
		if _, err = m.DB.Exec(ctx, `UPDATE settings SET value=$2 WHERE key=$1 AND value->>'key'=$3`, secretKeyRow, raw, plain); err != nil {
			return nil, err
		}
		if sealed, _, err = read(); err != nil {
			return nil, err
		}
	}
	if sealed == "" {
		b := make([]byte, 32)
		if _, err = rand.Read(b); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(map[string]string{"sealed": m.Vault.SealFor(secretKeyPurpose, secretKeyRow, hex.EncodeToString(b))})
		if _, err = m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO NOTHING`, secretKeyRow, raw); err != nil {
			return nil, err
		}
		// Another Core may have written its key first.
		if sealed, _, err = read(); err != nil {
			return nil, err
		}
	}
	hexKey, _, err := m.Vault.OpenFor(secretKeyPurpose, secretKeyRow, sealed)
	if err != nil || len(hexKey) != 64 {
		return nil, errors.New("the fingerprint key does not open with this master key")
	}
	return hex.DecodeString(hexKey)
}

// critical kinds raise critical alerts: keys that open systems on their own.
var criticalSecretKinds = map[string]bool{secretscan.PrivateKey: true, secretscan.CloudKey: true, secretscan.GitToken: true,
	secretscan.PaymentKey: true, secretscan.PlatformToken: true, secretscan.APIKey: true, secretscan.Inventory: true}

// originOf names where a log line came from: its container, unit, service
// or file.
func originOf(labels map[string]string) string {
	for _, k := range []string{"container", "container_name", "unit", "service", "service_name", "job", "filename", "file", "source"} {
		if v := labels[k]; v != "" {
			return clip(k+" "+v, 200)
		}
	}
	return ""
}

// excerptOf is a log line as a finding keeps it: every secret masked with
// its kind (never its fingerprint), anything else that looks like a
// credential masked too, cut to about 400 bytes around the secret first.
// Masking runs over the whole line before it is cut, so a cut never leaves
// part of a secret readable.
func excerptOf(body string, ms []secretscan.Match, first secretscan.Match) string {
	if len(body) > secretscan.MaxText {
		body = body[:secretscan.MaxText]
	}
	sorted := slices.Clone(ms)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	var b strings.Builder
	last, at, mark := 0, -1, ""
	for _, mt := range sorted {
		if mt.Start < last || mt.End > len(body) {
			continue
		}
		b.WriteString(body[last:mt.Start])
		marker := "[redacted:" + mt.Kind + "]"
		if mt == first {
			at, mark = b.Len(), marker
		}
		b.WriteString(marker)
		last = mt.End
	}
	b.WriteString(body[last:])
	masked := b.String()
	if at < 0 {
		return clip(search.RedactText(masked), 600)
	}
	prefix, suffix := masked[:at], masked[at+len(mark):]
	// Only the text near the secret is redacted again; a piece cut out of
	// the line loses its partial word at the cut.
	cutPrefix, cutSuffix := len(prefix) > 2000, len(suffix) > 2000
	if cutPrefix {
		prefix = prefix[len(prefix)-2000:]
		if i := strings.IndexAny(prefix, " \t\n"); i >= 0 {
			prefix = prefix[i:]
		} else {
			prefix = ""
		}
	}
	if cutSuffix {
		suffix = suffix[:2000]
		if i := strings.LastIndexAny(suffix, " \t\n"); i >= 0 {
			suffix = suffix[:i]
		} else {
			suffix = ""
		}
	}
	prefix, suffix = search.RedactText(prefix), search.RedactText(suffix)
	if len(prefix) > 150 {
		prefix, cutPrefix = tailBytes(prefix, 150), true
	}
	if len(suffix) > 250 {
		suffix, cutSuffix = clipBytes(suffix, 250), true
	}
	out := prefix + mark + suffix
	if cutPrefix {
		out = "…" + out
	}
	if cutSuffix {
		out += "…"
	}
	return clip(out, 600)
}

// tailBytes is the last n bytes of s or fewer, starting at a whole rune.
func tailBytes(s string, n int) string {
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

// clipBytes is the first n bytes of s or fewer, ending at a whole rune.
func clipBytes(s string, n int) string {
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// secretFound is one secret seen in one line.
type secretFound struct {
	env, server, kind, fp, origin, excerpt string
	at                                     time.Time
	// ids are the secrets of the inventory it is.
	ids []string
}

// scanLines finds secrets in log lines, by pattern and among the known
// ones; it never keeps a value.
func scanLines(key []byte, lines []*Record, patterns bool, known *knownIndex) []secretFound {
	var out []secretFound
	for _, rec := range lines {
		body := rec.text("body")
		ms, of, part := known.find(body)
		fps := make([]string, len(ms))
		for i, v := range of {
			fps[i] = v.fp
		}
		if sure := len(ms); patterns {
			for _, mt := range secretscan.Find(body) {
				// What is known is not also a password or a random string.
				if !slices.ContainsFunc(ms[:sure], func(k secretscan.Match) bool { return mt.Start < k.End && k.Start < mt.End }) {
					ms, of, fps = append(ms, mt), append(of, nil), append(fps, "")
				}
			}
		}
		// Secrets Observe masked at ingest carry their fingerprint.
		if strings.Contains(body, "[redacted:") {
			mk, mfps := secretscan.FindMarkers(body)
			for i, mt := range mk {
				var v *knownValue
				if known != nil {
					v = known.marks[mfps[i]]
				}
				if v != nil {
					mt.Kind, mfps[i] = secretscan.Inventory, v.fp
				} else if !patterns {
					continue
				}
				ms, of, fps = append(ms, mt), append(of, v), append(fps, mfps[i])
			}
		}
		if len(ms) == 0 {
			continue
		}

		labels := map[string]string{}
		for k := range rec.F {
			if strings.HasPrefix(k, "label.") {
				labels[strings.TrimPrefix(k, "label.")] = rec.text(k)
			}
		}
		origin := originOf(labels)
		seen := map[string]bool{}
		for i, mt := range ms {
			fp := fps[i]
			if fp == "" {
				fp = secretscan.Fingerprint(key, mt.Kind, body[mt.Start:mt.End])
			}
			if seen[fp] {
				continue
			}
			seen[fp] = true
			x := secretFound{env: rec.Env, server: rec.Server, kind: mt.Kind, fp: fp, origin: origin, excerpt: excerptOf(body, ms, mt), at: rec.At}
			if slices.Contains(part, true) {
				// Around one line of a longer value may be the rest of it.
				x.excerpt = "[redacted:" + secretscan.Inventory + "]"
			}
			if of[i] != nil {
				x.ids = of[i].ids
			}
			out = append(out, x)
		}
	}
	return out
}

// ScanSecretsOnce reads Observe's logs since the last scan and records the
// secrets in them. It runs on the leader for the platform tenant.
func (m *Module) ScanSecretsOnce(ctx context.Context) error {
	s, err := m.secretSettings(ctx, m.DB)
	if err != nil || !s.Enabled && !s.Inventory {
		return err
	}
	if m.Logs == nil {
		m.noteSecrets(0, 0, errNoLogs.Error(), 0)
		return nil
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, secretScanTime)
	defer cancel()
	key, err := m.secretKey(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	m.mu.Lock()
	st := m.secrets
	if st == nil {
		st = &secretState{lastKeys: map[string]bool{}}
		m.secrets = st
	}
	from := st.readTo.Add(-overlap)
	if st.readTo.IsZero() {
		from = now.Add(-secretFirstLook)
	}
	m.mu.Unlock()
	f, err := m.fetchLogs(ctx, read{scope: scope{Envs: m.allEnvs(ctx), All: true}, From: from, To: now, Limit: secretRead})
	if err != nil {
		m.noteSecrets(0, 0, "Reading logs failed: "+err.Error(), time.Since(start).Milliseconds())
		return err
	}
	keys := make(map[string]bool, len(f.recs))
	var fresh []*Record
	for _, r := range f.recs {
		keys[r.Key] = true
		if !st.lastKeys[r.Key] {
			fresh = append(fresh, r)
		}
	}
	note := ""
	var known *knownIndex
	if s.Inventory {
		if known, err = m.inventoryNow(ctx, key); err != nil {
			slog.WarnContext(ctx, "Secret scanning: the inventory was not read", "error", err)
			note = "The inventory's secrets could not be read, so this scan did not look for them. "
		}
	}
	found := scanLines(key, fresh, s.Enabled, known)
	if err = m.tellLogged(ctx, found); err != nil {
		slog.WarnContext(ctx, "Secret scanning: Secrets was not told", "error", err)
	}
	if f.more {
		note += fmt.Sprintf("More than %d log lines arrived since the last scan; the rest are read next time.", secretRead)
	}
	if len(found) > secretFindingsPerRun {
		note = strings.TrimSpace(note + fmt.Sprintf(" %d secrets were seen in one scan; the first %d were recorded.", len(found), secretFindingsPerRun))
		found = found[:secretFindingsPerRun]
	}
	capped := false
	for _, x := range found {
		c, err := m.recordSecret(ctx, s, x, now)
		if err != nil {
			m.noteSecrets(len(fresh), 0, "Recording a finding failed: "+err.Error(), time.Since(start).Milliseconds())
			return err
		}
		capped = capped || c
	}
	if capped {
		note = strings.TrimSpace(note + fmt.Sprintf(" New findings raised %d alerts in the last day, the most the settings allow; more are recorded without an alert.", s.AlertsPerDay))
	}
	m.mu.Lock()
	st.lastKeys = keys
	if f.more && !f.last.IsZero() {
		st.readTo = f.last
	} else {
		st.readTo = now
	}
	m.mu.Unlock()
	m.noteSecrets(len(fresh), len(found), strings.TrimSpace(note), time.Since(start).Milliseconds())
	return nil
}

func (m *Module) noteSecrets(lines, found int, note string, took int64) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.secrets == nil {
		m.secrets = &secretState{lastKeys: map[string]bool{}}
	}
	m.secrets.lastRun, m.secrets.lines, m.secrets.found, m.secrets.note, m.secrets.tookMs = &now, lines, found, note, took
}

// recordSecret adds a sighting to its finding, or opens one and raises its
// alert. It reports whether the day's alert cap kept an alert back.
func (m *Module) recordSecret(ctx context.Context, s SecretSettings, x secretFound, now time.Time) (bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	// One scanner at a time records findings (the leader's).
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.secrets'))`); err != nil {
		return false, err
	}
	var id int64
	var status string
	err = tx.QueryRow(ctx, `SELECT id,status FROM sec_secret_findings WHERE env_key=$1 AND kind=$2 AND fingerprint=$3 ORDER BY id DESC LIMIT 1`, x.env, x.kind, x.fp).Scan(&id, &status)
	reopen := false
	switch {
	case err == nil && status != "resolved":
		_, err = tx.Exec(ctx, `UPDATE sec_secret_findings SET count=count+1,last_at=GREATEST(last_at,$2),updated_at=$3 WHERE id=$1`, id, x.at, now)
		if err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	case err == nil:
		// A resolved secret seen again is open again: it was not rotated,
		// or it leaked once more.
		reopen = true
		if _, err = tx.Exec(ctx, `UPDATE sec_secret_findings SET count=count+1,last_at=GREATEST(last_at,$2),updated_at=$3,status='open',
 note='Seen again after it was resolved',status_by='',status_at=$3,excerpt=$4,ip_truncated=false WHERE id=$1`, id, x.at, now, x.excerpt); err != nil {
			return false, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		var env any
		if x.env != "" {
			env = x.env
		}
		if err = tx.QueryRow(ctx, `INSERT INTO sec_secret_findings(environment_id,env_key,kind,fingerprint,origin,excerpt,first_at,last_at,updated_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$7,$8) RETURNING id`, env, x.env, x.kind, x.fp, x.origin, x.excerpt, x.at, now).Scan(&id); err != nil {
			return false, err
		}
	default:
		return false, err
	}
	// The day's alerts are capped; past the cap a finding is still
	// recorded, without an alert.
	var raised int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM sec_secret_findings WHERE alerted_at >= $1`, now.Add(-24*time.Hour)).Scan(&raised); err != nil {
		return false, err
	}
	capped := m.Raise == nil || raised >= s.AlertsPerDay
	key := ""
	if !capped {
		key = fmt.Sprintf("security_secret_leak:%d", id)
		if _, err = tx.Exec(ctx, `UPDATE sec_secret_findings SET alert_key=$2,alerted_at=$3 WHERE id=$1`, id, key, now); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	if key == "" {
		return m.Raise != nil && s.AlertsPerDay > 0, nil
	}
	label := secretscan.Label(x.kind)
	where := ""
	if x.origin != "" {
		where = " (" + x.origin + ")"
	}
	on := ""
	if x.server != "" {
		on = " on " + x.server
	}
	msg := fmt.Sprintf("A %s appeared in the logs%s%s. Rotate it where it is used, then mark the finding resolved in Secret Scanning.", strings.ToLower(label), on, where)
	if reopen {
		msg = fmt.Sprintf("A %s that was marked resolved appeared in the logs again%s%s. Rotate it, then mark the finding resolved.", strings.ToLower(label), on, where)
	}
	if x.kind == secretscan.Inventory {
		msg += " Administrators see which one under Secrets, Exposure."
	}
	level := "warning"
	if criticalSecretKinds[x.kind] {
		level = "critical"
	}
	e := alerts.Event{Key: key, Type: alerts.SecuritySecretLeak, Level: level, EnvironmentID: x.env, Title: "Secret in logs: " + label,
		Message: msg, Details: map[string]string{"kind": x.kind, "finding": fmt.Sprint(id), "origin": x.origin}}
	if x.env != "" {
		e.ResourceKind, e.ResourceID, e.ResourceName = "environment", x.env, x.server
		e.Details["server"] = x.server
	}
	if err := m.Raise(ctx, e); err != nil {
		slog.WarnContext(ctx, "Secret scanning: raising an alert failed", "error", err)
	}
	return false, nil
}

// secretUpkeep removes findings past retention that nobody needs any more
// and truncates addresses in excerpts past the full-address period.
func (m *Module) secretUpkeep(ctx context.Context, p periods) error {
	now := m.now()
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_secret_findings WHERE status<>'open' AND updated_at < $1`, now.Add(-p.secrets)); err != nil {
		return err
	}
	cutoff := now.Add(-p.fullIP)
	for {
		rows, err := m.DB.Query(ctx, `SELECT id,excerpt FROM sec_secret_findings WHERE NOT ip_truncated AND last_at < $1 ORDER BY id LIMIT 500`, cutoff)
		if err != nil {
			return err
		}
		type item struct {
			id      int64
			excerpt string
		}
		var items []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.id, &it.excerpt); err != nil {
				rows.Close()
				return err
			}
			items = append(items, it)
		}
		rows.Close()
		if len(items) == 0 {
			return nil
		}
		for _, it := range items {
			if _, err := m.DB.Exec(ctx, `UPDATE sec_secret_findings SET excerpt=$2,ip_truncated=true WHERE id=$1`, it.id, maskText(it.excerpt)); err != nil {
				return err
			}
		}
	}
}

// SecretFinding is a secret seen in the logs, as people see it: its kind,
// where, when and how often, and a masked excerpt; never the value.
type SecretFinding struct {
	ID            int64      `json:"id"`
	EnvironmentID string     `json:"environmentId,omitempty"`
	Server        string     `json:"server,omitempty"`
	Kind          string     `json:"kind"`
	KindLabel     string     `json:"kindLabel"`
	Origin        string     `json:"origin"`
	Excerpt       string     `json:"excerpt"`
	FirstAt       time.Time  `json:"firstAt"`
	LastAt        time.Time  `json:"lastAt"`
	Count         int        `json:"count"`
	Status        string     `json:"status"`
	Note          string     `json:"note"`
	StatusBy      string     `json:"statusBy,omitempty"`
	StatusAt      *time.Time `json:"statusAt,omitempty"`
	Alerted       bool       `json:"alerted"`
	Truncated     bool       `json:"truncated"`
}

// secretFilter narrows a findings list.
type secretFilter struct {
	scope
	Status, Kind, Env string
	Before            int64
	Limit             int
	ID                int64
}

func (m *Module) querySecrets(ctx context.Context, f secretFilter) ([]SecretFinding, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := m.DB.Query(ctx, `SELECT s.id,COALESCE(s.environment_id::text,''),COALESCE(e.name,''),s.kind,s.origin,s.excerpt,s.first_at,s.last_at,s.count,
 s.status,s.note,s.status_by,s.status_at,s.alert_key<>'',s.ip_truncated
 FROM sec_secret_findings s LEFT JOIN environments e ON e.id=s.environment_id
 WHERE (s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL))
 AND ($3='' OR ($3='all') OR s.status=$3) AND ($4='' OR s.kind=$4) AND ($5='' OR s.environment_id::text=$5)
 AND ($6=0 OR (s.last_at,s.id) < (SELECT b.last_at,b.id FROM sec_secret_findings b WHERE b.id=$6)) AND ($8=0 OR s.id=$8)
 ORDER BY s.last_at DESC, s.id DESC LIMIT $7`, f.Envs, f.All, f.Status, f.Kind, f.Env, f.Before, f.Limit, f.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SecretFinding{}
	for rows.Next() {
		var s SecretFinding
		if err := rows.Scan(&s.ID, &s.EnvironmentID, &s.Server, &s.Kind, &s.Origin, &s.Excerpt, &s.FirstAt, &s.LastAt, &s.Count,
			&s.Status, &s.Note, &s.StatusBy, &s.StatusAt, &s.Alerted, &s.Truncated); err != nil {
			return nil, err
		}
		s.KindLabel = secretscan.Label(s.Kind)
		out = append(out, s)
	}
	return out, rows.Err()
}

// SecretKindCount is open findings of a kind.
type SecretKindCount struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Open  int    `json:"open"`
}

// secretCounts counts findings in scope.
func (m *Module) secretCounts(ctx context.Context, sc scope) (open, new24h, resolved, fp int, byKind []SecretKindCount, err error) {
	scopeSQL := `(s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL))`
	err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE s.status='open'),count(*) FILTER (WHERE s.first_at >= $3),
 count(*) FILTER (WHERE s.status='resolved'),count(*) FILTER (WHERE s.status='false_positive') FROM sec_secret_findings s WHERE `+scopeSQL,
		sc.Envs, sc.All, m.now().Add(-24*time.Hour)).Scan(&open, &new24h, &resolved, &fp)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT s.kind,count(*) FROM sec_secret_findings s WHERE s.status='open' AND `+scopeSQL+` GROUP BY 1`, sc.Envs, sc.All)
	if err != nil {
		return
	}
	defer rows.Close()
	byKind = []SecretKindCount{}
	for rows.Next() {
		var k SecretKindCount
		if err = rows.Scan(&k.Kind, &k.Open); err != nil {
			return
		}
		k.Label = secretscan.Label(k.Kind)
		byKind = append(byKind, k)
	}
	sort.Slice(byKind, func(i, j int) bool {
		if byKind[i].Open != byKind[j].Open {
			return byKind[i].Open > byKind[j].Open
		}
		return byKind[i].Kind < byKind[j].Kind
	})
	err = rows.Err()
	return
}
