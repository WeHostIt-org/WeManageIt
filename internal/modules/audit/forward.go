package audit

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// export streams entries matching the filter, oldest first, as JSON lines
// or CSV, with their sequence numbers and digests so a copy can be checked
// against the chain later.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := parseFilter(r, 100000)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if r.URL.Query().Get("limit") == "" {
		f.Limit = 100000
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "jsonl"
	}
	if format != "jsonl" && format != "csv" {
		platform.Error(w, 400, "format must be jsonl or csv")
		return
	}
	where, args := f.where()
	args = append(args, f.Limit)
	rows, err := m.DB.Query(r.Context(), `SELECT * FROM (SELECT `+eventColumns+` FROM audit WHERE `+where+` ORDER BY id DESC LIMIT $`+strconv.Itoa(len(args))+`) e ORDER BY id`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not export audit history")
		return
	}
	defer rows.Close()
	name := "wemanageit-audit-" + time.Now().UTC().Format("20060102-150405")
	count := 0
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		c := csv.NewWriter(w)
		_ = c.Write([]string{"id", "seq", "at", "category", "actor", "actorId", "action", "resource", "outcome", "address", "details", "digest"})
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				break
			}
			seq := ""
			if e.Seq != nil {
				seq = strconv.FormatInt(*e.Seq, 10)
			}
			_ = c.Write([]string{strconv.FormatInt(e.ID, 10), seq, e.At.UTC().Format(time.RFC3339Nano), e.Category, csvSafe(e.Actor), e.ActorID, csvSafe(e.Action), csvSafe(e.Resource), csvSafe(e.Outcome), e.Address, csvSafe(string(e.Details)), e.Digest})
			count++
		}
		c.Flush()
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.jsonl"`)
		enc := json.NewEncoder(w)
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				break
			}
			_ = enc.Encode(exported{Schema, Product, e})
			count++
		}
	}
	platform.Audit(m.DB, r, "audit.export", "audit", fmt.Sprintf("success: %d entries as %s", count, format))
}

// Schema names the format WeManageIt and WeStreamIt share for audit entries as
// JSON (docs/AUDIT.md#one-format-across-products), and Product says which
// one wrote an entry. Within a version of the schema fields are only added.
const (
	Schema  = "wemanageit.audit/1"
	Product = "WeManageIt"
)

// exported is one JSON line of an export.
type exported struct {
	Schema  string `json:"schema"`
	Product string `json:"product"`
	Event
}

// csvSafe stops spreadsheet programs from running a value as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// Destination forwards the trail to a syslog server or an HTTP collector
// (a SIEM such as Splunk, Elastic or Graylog).
type Destination struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is syslog or http.
	Kind string `json:"kind"`
	// Address is host:port for syslog, or an http(s) URL.
	Address string `json:"address"`
	// Transport is udp, tcp or tls for syslog.
	Transport string `json:"transport"`
	// Format is rfc5424 (JSON message), cef or json for syslog; json
	// (newline-delimited) or splunk (HTTP Event Collector) for http.
	Format string `json:"format"`
	// CA is a PEM certificate authority for TLS and HTTPS, empty for the
	// system's.
	CA string `json:"ca"`
	// HeaderName is sent with HeaderValue (write-only) on HTTP requests,
	// such as Authorization.
	HeaderName string `json:"headerName"`
	HasHeader  bool   `json:"hasHeader"`
	// Categories limits forwarding to these categories; empty sends all.
	Categories []string `json:"categories"`
	// Sources are audit (the trail) and service (Core and worker logs).
	Sources     []string   `json:"sources"`
	Enabled     bool       `json:"enabled"`
	AuditCursor int64      `json:"auditCursor"`
	LogCursor   int64      `json:"logCursor"`
	Lag         int64      `json:"lag"`
	LastSuccess *time.Time `json:"lastSuccess"`
	LastError   string     `json:"lastError"`
	Failures    int        `json:"failures"`
	Version     int        `json:"version"`
	CreatedBy   string     `json:"createdBy"`
}

// DestinationInput creates or changes a destination. HeaderValue keeps the
// saved value when empty unless ClearHeader is set; Backfill (on create)
// forwards existing history too.
type DestinationInput struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Address     string   `json:"address"`
	Transport   string   `json:"transport"`
	Format      string   `json:"format"`
	CA          string   `json:"ca"`
	HeaderName  string   `json:"headerName"`
	HeaderValue string   `json:"headerValue"`
	ClearHeader bool     `json:"clearHeader"`
	Categories  []string `json:"categories"`
	Sources     []string `json:"sources"`
	Enabled     bool     `json:"enabled"`
	Backfill    bool     `json:"backfill"`
	Version     int      `json:"version"`
}

func (in *DestinationInput) validate() error {
	in.Name, in.Address, in.HeaderName = strings.TrimSpace(in.Name), strings.TrimSpace(in.Address), strings.TrimSpace(in.HeaderName)
	if in.Categories == nil {
		in.Categories = []string{}
	}
	if len(in.Sources) == 0 {
		in.Sources = []string{"audit"}
	}
	for _, c := range in.Categories {
		if !contains(Categories, c) {
			return errors.New("Unknown category " + c)
		}
	}
	for _, s := range in.Sources {
		if s != "audit" && s != "service" {
			return errors.New("Sources are audit and service")
		}
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return errors.New("Use a name of 1–80 characters")
	}
	if in.CA != "" {
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(in.CA)) {
			return errors.New("The certificate authority must be PEM certificates")
		}
	}
	switch in.Kind {
	case "syslog":
		if _, port, err := net.SplitHostPort(in.Address); err != nil || port == "" {
			return errors.New("Use host:port for a syslog server")
		}
		if in.Transport == "" {
			in.Transport = "tcp"
		}
		if in.Transport != "udp" && in.Transport != "tcp" && in.Transport != "tls" {
			return errors.New("Syslog transport is udp, tcp or tls")
		}
		if in.Format == "" {
			in.Format = "rfc5424"
		}
		if in.Format != "rfc5424" && in.Format != "cef" && in.Format != "json" {
			return errors.New("Syslog format is rfc5424, cef or json")
		}
		if in.HeaderName != "" || in.HeaderValue != "" {
			return errors.New("Headers apply to HTTP destinations")
		}
	case "http":
		u, err := url.Parse(in.Address)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return errors.New("Use an http(s) URL without credentials; send them in a header")
		}
		in.Transport = ""
		if in.Format == "" {
			in.Format = "json"
		}
		if in.Format != "json" && in.Format != "splunk" {
			return errors.New("HTTP format is json or splunk")
		}
		if in.HeaderName != "" && !validHeader(in.HeaderName) {
			return errors.New("Use a valid header name")
		}
	default:
		return errors.New("Kind is syslog or http")
	}
	if len(in.HeaderValue) > 4096 || strings.ContainsAny(in.HeaderValue, "\r\n") {
		return errors.New("Use a header value of up to 4096 characters on one line")
	}
	return nil
}

func validHeader(s string) bool {
	if len(s) > 100 {
		return false
	}
	for _, c := range s {
		if !(c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

const destinationColumns = `id,name,kind,address,transport,format,ca,header_name,header_value<>'',categories,sources,enabled,audit_cursor,log_cursor,
 GREATEST(COALESCE((SELECT max(seq) FROM audit),0)-audit_cursor,0),last_success,last_error,failures,version,created_by`

func scanDestination(row pgx.Row) (Destination, error) {
	var d Destination
	err := row.Scan(&d.ID, &d.Name, &d.Kind, &d.Address, &d.Transport, &d.Format, &d.CA, &d.HeaderName, &d.HasHeader, &d.Categories, &d.Sources, &d.Enabled, &d.AuditCursor, &d.LogCursor, &d.Lag, &d.LastSuccess, &d.LastError, &d.Failures, &d.Version, &d.CreatedBy)
	if !contains(d.Sources, "audit") {
		d.Lag = 0
	}
	return d, err
}

func (m *Module) destinations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+destinationColumns+` FROM audit_destinations ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load destinations")
		return
	}
	defer rows.Close()
	out := []Destination{}
	for rows.Next() {
		d, err := scanDestination(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read destinations")
			return
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveDestination(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DestinationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the destination")
		return
	}
	defer tx.Rollback(ctx)
	header := ""
	if in.HeaderValue != "" {
		header = m.Vault.Seal(in.HeaderValue)
	}
	action := "audit.destination.update"
	var before any
	if id == "" {
		id, action = platform.ID(), "audit.destination.create"
		// New destinations start at the end unless asked to send history.
		var auditFrom, logFrom int64
		if !in.Backfill {
			_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(seq),0) FROM audit`).Scan(&auditFrom)
			_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM service_logs`).Scan(&logFrom)
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_destinations(id,name,kind,address,transport,format,ca,header_name,header_value,categories,sources,enabled,audit_cursor,log_cursor,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			id, in.Name, in.Kind, in.Address, in.Transport, in.Format, in.CA, in.HeaderName, header, in.Categories, in.Sources, in.Enabled, auditFrom, logFrom, platform.CurrentUser(r).Username)
	} else {
		var old Destination
		old, err = scanDestination(tx.QueryRow(ctx, `SELECT `+destinationColumns+` FROM audit_destinations WHERE id::text=$1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Destination not found")
			return
		}
		if err == nil && old.Version != in.Version {
			platform.Error(w, 409, "The destination changed; reload and try again")
			return
		}
		before = old
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE audit_destinations SET name=$2,kind=$3,address=$4,transport=$5,format=$6,ca=$7,header_name=$8,
 header_value=CASE WHEN $9<>'' THEN $9 WHEN $10 OR $8='' THEN '' ELSE header_value END,categories=$11,sources=$12,enabled=$13,failures=0,retry_at=NULL,version=version+1 WHERE id::text=$1`,
				id, in.Name, in.Kind, in.Address, in.Transport, in.Format, in.CA, in.HeaderName, header, in.ClearHeader, in.Categories, in.Sources, in.Enabled)
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "audit_destinations_name") {
			platform.Error(w, 409, "Another destination has that name")
			return
		}
		platform.Error(w, 500, "Could not save the destination")
		return
	}
	d, err := scanDestination(tx.QueryRow(ctx, `SELECT `+destinationColumns+` FROM audit_destinations WHERE id::text=$1`, id))
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, id, "success", before, d)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the destination")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) removeDestination(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the destination")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	if err = tx.QueryRow(ctx, `DELETE FROM audit_destinations WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Destination not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "audit.destination.delete", r.PathValue("id"), "success", map[string]string{"name": name}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the destination")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testDestination(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	d, header, err := m.loadDestination(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Destination not found")
		return
	}
	u := platform.CurrentUser(r)
	e := Event{Actor: u.Username, ActorID: u.ID, Action: "audit.destination.test", Resource: d.ID, Outcome: "success", Category: "change", Address: platform.ClientAddress(r), At: time.Now(), Details: json.RawMessage(`{"test":true}`)}
	err = m.send(r.Context(), d, header, []record{fromEvent(e)})
	outcome := "success"
	if err != nil {
		outcome = "failed: " + keepShort(err.Error(), 200)
	}
	platform.Audit(m.DB, r, "audit.destination.test", d.ID, outcome)
	if err != nil {
		platform.Error(w, 502, "The destination did not accept the test entry: "+keepShort(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) loadDestination(ctx context.Context, id string) (Destination, string, error) {
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT header_value FROM audit_destinations WHERE id::text=$1`, id).Scan(&sealed); err != nil {
		return Destination{}, "", err
	}
	d, err := scanDestination(m.DB.QueryRow(ctx, `SELECT `+destinationColumns+` FROM audit_destinations WHERE id::text=$1`, id))
	if err != nil || sealed == "" {
		return d, "", err
	}
	header, err := m.Vault.Open(sealed)
	return d, header, err
}

// record is one forwarded line: an audit entry or a service log line.
type record struct {
	// Schema and Product come first and are on audit entries only.
	Schema   string          `json:"schema,omitempty"`
	Product  string          `json:"product,omitempty"`
	Source   string          `json:"source"`
	ID       int64           `json:"id"`
	Seq      int64           `json:"seq,omitempty"`
	At       time.Time       `json:"at"`
	Category string          `json:"category,omitempty"`
	Actor    string          `json:"actor,omitempty"`
	ActorID  string          `json:"actorId,omitempty"`
	Action   string          `json:"action,omitempty"`
	Resource string          `json:"resource,omitempty"`
	Outcome  string          `json:"outcome,omitempty"`
	Address  string          `json:"address,omitempty"`
	Details  json.RawMessage `json:"details,omitempty"`
	Digest   string          `json:"digest,omitempty"`
	Level    string          `json:"level,omitempty"`
	Origin   string          `json:"origin,omitempty"`
	Message  string          `json:"message,omitempty"`
}

func fromEvent(e Event) record {
	rec := record{Schema: Schema, Product: Product, Source: "audit", ID: e.ID, At: e.At, Category: e.Category, Actor: e.Actor, ActorID: e.ActorID, Action: e.Action, Resource: e.Resource, Outcome: e.Outcome, Address: e.Address, Digest: e.Digest}
	if e.Seq != nil {
		rec.Seq = *e.Seq
	}
	if len(e.Details) > 0 && string(e.Details) != "null" {
		rec.Details = e.Details
	}
	return rec
}

// Forward sends new entries to each enabled destination, 500 at a time,
// and moves its cursor only after the destination accepted them, so
// nothing is skipped when a collector is down (delivery is at least
// once). Failing destinations back off up to 15 minutes.
func (m *Module) Forward(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM audit_destinations WHERE enabled AND (retry_at IS NULL OR retry_at<=now())`)
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		for range 20 {
			n, err := m.forwardOne(ctx, id)
			if err != nil || n < 500 {
				break
			}
		}
	}
}

func (m *Module) forwardOne(ctx context.Context, id string) (int, error) {
	d, header, err := m.loadDestination(ctx, id)
	if err != nil {
		return 0, err
	}
	batch := []record{}
	auditTo, logTo := d.AuditCursor, d.LogCursor
	if contains(d.Sources, "audit") {
		rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq>$1 ORDER BY seq LIMIT 500`, d.AuditCursor)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				rows.Close()
				return 0, err
			}
			auditTo = *e.Seq
			// Signed chain heads go everywhere the trail goes.
			if len(d.Categories) == 0 || contains(d.Categories, e.Category) || e.Action == "audit.head" {
				batch = append(batch, fromEvent(e))
			}
		}
		rows.Close()
	}
	logs := 0
	if contains(d.Sources, "service") {
		rows, err := m.DB.Query(ctx, `SELECT id,at,source,level,message FROM service_logs WHERE id>$1 ORDER BY id LIMIT 500`, d.LogCursor)
		if err == nil {
			for rows.Next() {
				var rec record
				if rows.Scan(&rec.ID, &rec.At, &rec.Origin, &rec.Level, &rec.Message) == nil {
					rec.Source, logTo = "service", rec.ID
					batch = append(batch, rec)
					logs++
				}
			}
			rows.Close()
		}
	}
	moved := int(auditTo-d.AuditCursor) + logs
	if moved == 0 {
		return 0, nil
	}
	if len(batch) > 0 {
		if err = m.send(ctx, d, header, batch); err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE audit_destinations SET last_error=$2,failures=failures+1,retry_at=now()+LEAST(interval '15 minutes',make_interval(secs=>5*power(2,LEAST(failures,8)))) WHERE id::text=$1`, id, keepShort(err.Error(), 500))
			return 0, err
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE audit_destinations SET audit_cursor=GREATEST(audit_cursor,$2),log_cursor=GREATEST(log_cursor,$3),last_success=now(),last_error='',failures=0,retry_at=NULL WHERE id::text=$1`, id, auditTo, logTo)
	return max(int(auditTo-d.AuditCursor), logs), err
}

// send delivers records in the destination's format.
func (m *Module) send(ctx context.Context, d Destination, header string, batch []record) error {
	var roots *x509.CertPool
	if d.CA != "" {
		roots = x509.NewCertPool()
		roots.AppendCertsFromPEM([]byte(d.CA))
	}
	if d.Kind == "http" {
		var body bytes.Buffer
		for _, rec := range batch {
			var v any = rec
			if d.Format == "splunk" {
				v = map[string]any{"time": float64(rec.At.UnixMicro()) / 1e6, "host": hostname(), "source": "wemanageit", "sourcetype": "wemanageit:" + rec.Source, "event": rec}
			}
			b, _ := json.Marshal(v)
			body.Write(b)
			body.WriteByte('\n')
		}
		req, err := http.NewRequestWithContext(ctx, "POST", d.Address, &body)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-ndjson")
		req.Header.Set("User-Agent", "WeManageIt/"+version.Version)
		if d.HeaderName != "" && header != "" {
			req.Header.Set(d.HeaderName, header)
		}
		client := m.client
		if roots != nil {
			client = &http.Client{Timeout: 15 * time.Second, Transport: netguard.Transport(&http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}})}
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			return fmt.Errorf("the collector answered %s", res.Status)
		}
		return nil
	}
	dialer := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second})
	var conn net.Conn
	var err error
	switch d.Transport {
	case "tls":
		host, _, _ := net.SplitHostPort(d.Address)
		conn, err = tls.DialWithDialer(dialer, "tcp", d.Address, &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12})
	default:
		conn, err = dialer.DialContext(ctx, d.Transport, d.Address)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	for _, rec := range batch {
		line := syslogLine(d.Format, rec)
		if d.Transport == "udp" {
			if len(line) > 8192 {
				line = line[:8192]
			}
			_, err = conn.Write([]byte(line))
		} else {
			// RFC 6587 octet counting.
			_, err = conn.Write([]byte(strconv.Itoa(len(line)) + " " + line))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "wemanageit"
	}
	return h
}

// severity maps a record to a syslog severity.
func severity(rec record) int {
	switch {
	case rec.Source == "service" && rec.Level == "error":
		return 3
	case rec.Source == "service" && rec.Level == "warn":
		return 4
	case rec.Source == "service":
		return 6
	case rec.Outcome == "denied" || strings.HasPrefix(rec.Outcome, "denied"):
		return 4
	case rec.Outcome == "failed" || strings.HasPrefix(rec.Outcome, "failed") || rec.Outcome == "interrupted":
		return 4
	}
	return 5
}

// syslogLine renders an RFC 5424 message. Audit entries use the
// authpriv facility (10), service logs daemon (3).
func syslogLine(format string, rec record) string {
	facility := 10
	if rec.Source == "service" {
		facility = 3
	}
	msgID := "audit"
	if rec.Source == "service" {
		msgID = "log"
	}
	var msg string
	switch format {
	case "cef":
		msg = cef(rec)
	default:
		b, _ := json.Marshal(rec)
		msg = string(b)
	}
	sd := "-"
	if rec.Source == "audit" {
		sd = fmt.Sprintf(`[wmi@32473 seq="%d" category="%s" outcome="%s"]`, rec.Seq, sdEscape(rec.Category), sdEscape(keepShort(rec.Outcome, 64)))
	}
	return fmt.Sprintf("<%d>1 %s %s wemanageit - %s %s %s", facility*8+severity(rec), rec.At.UTC().Format("2006-01-02T15:04:05.000000Z"), hostname(), msgID, sd, msg)
}

func sdEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`).Replace(s)
}

// cef renders ArcSight Common Event Format.
func cef(rec record) string {
	head := func(s string) string { return strings.NewReplacer(`\`, `\\`, `|`, `\|`).Replace(s) }
	ext := func(s string) string {
		return strings.NewReplacer(`\`, `\\`, `=`, `\=`, "\n", `\n`, "\r", `\r`).Replace(s)
	}
	sev := map[int]int{3: 8, 4: 6, 5: 3, 6: 1}[severity(rec)]
	if rec.Source == "service" {
		return fmt.Sprintf("CEF:0|WeManageIt|WeManageIt|%s|log.%s|%s|%d|rt=%d deviceProcessName=%s msg=%s", head(version.Version), head(rec.Level), head(keepShort(rec.Message, 128)), sev, rec.At.UnixMilli(), ext(rec.Origin), ext(rec.Message))
	}
	return fmt.Sprintf("CEF:0|WeManageIt|WeManageIt|%s|%s|%s|%d|rt=%d suser=%s suid=%s src=%s outcome=%s cat=%s cs1Label=resource cs1=%s cn1Label=seq cn1=%d cs2Label=digest cs2=%s cs3Label=details cs3=%s",
		head(version.Version), head(rec.Action), head(rec.Action), sev, rec.At.UnixMilli(), ext(rec.Actor), ext(rec.ActorID), ext(rec.Address), ext(rec.Outcome), ext(rec.Category), ext(rec.Resource), rec.Seq, rec.Digest, ext(string(rec.Details)))
}
