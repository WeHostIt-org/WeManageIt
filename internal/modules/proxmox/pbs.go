package proxmox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Proxmox Backup Server (PBS) is part of the Proxmox area: servers linked
// to a cluster as backup targets, or on their own, each with its own API
// token and pinned certificate. They replace the retired PBS plugin
// (wemanageit.pbs), whose connections are carried over under the same IDs
// (pbscompat.go). A server only reads until an administrator turns on
// Allow changes.
const pbsSchema = `CREATE TABLE IF NOT EXISTS proxmox_pbs_servers(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,token_id text NOT NULL,
 token_secret text NOT NULL DEFAULT '',fingerprint text NOT NULL DEFAULT '',allow_changes boolean NOT NULL DEFAULT false,cluster_id uuid,via_server text NOT NULL DEFAULT '',
 carried_from text NOT NULL DEFAULT '',carried_at timestamptz,legacy jsonb,webhook_secret text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),checked_at timestamptz,check_error text NOT NULL DEFAULT '',polled_at timestamptz,poll_error text NOT NULL DEFAULT '',
 poll_since bigint NOT NULL DEFAULT 0,webhook_at timestamptz,webhook_events bigint NOT NULL DEFAULT 0,webhook_rejected bigint NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS proxmox_pbs_events(id uuid PRIMARY KEY,server_id uuid NOT NULL,source text NOT NULL,type text NOT NULL,key text NOT NULL DEFAULT '',
 dedupe text NOT NULL DEFAULT '',title text NOT NULL DEFAULT '',message text NOT NULL DEFAULT '',resolve boolean NOT NULL DEFAULT false,data jsonb,
 outcome text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_pbs_events_dedupe ON proxmox_pbs_events(server_id,dedupe) WHERE dedupe<>'';
CREATE INDEX IF NOT EXISTS proxmox_pbs_events_at ON proxmox_pbs_events(server_id,at DESC);
ALTER TABLE proxmox_pbs_servers ADD COLUMN IF NOT EXISTS cluster_store text NOT NULL DEFAULT '';
ALTER TABLE proxmox_pbs_servers ADD COLUMN IF NOT EXISTS cluster_ns text NOT NULL DEFAULT '';
ALTER TABLE proxmox_pbs_servers ADD COLUMN IF NOT EXISTS protection jsonb;
ALTER TABLE proxmox_pbs_servers ADD COLUMN IF NOT EXISTS protection_at timestamptz;
CREATE TABLE IF NOT EXISTS proxmox_pbs_carried(id uuid PRIMARY KEY,source text NOT NULL,name text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT now());
INSERT INTO proxmox_pbs_carried(id,source,name,at) SELECT id,carried_from,name,COALESCE(carried_at,now()) FROM proxmox_pbs_servers WHERE carried_from<>'' ON CONFLICT (id) DO NOTHING;
CREATE TABLE IF NOT EXISTS proxmox_pbs_carry_runs(id bigserial PRIMARY KEY,trigger text NOT NULL,carried integer NOT NULL DEFAULT 0,at timestamptz NOT NULL DEFAULT now());`

// PBSServer is a Proxmox Backup Server as the API shows it; the token's
// secret and the webhook's secret are never returned.
type PBSServer struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	URL          string     `json:"url"`
	TokenID      string     `json:"tokenId"`
	Fingerprint  string     `json:"fingerprint"`
	AllowChanges bool       `json:"allowChanges"`
	ClusterID    string     `json:"clusterId"`
	ViaServer    string     `json:"viaServer"`
	ClusterStore string     `json:"clusterStore"`
	ClusterNS    string     `json:"clusterNs"`
	HasSecret    bool       `json:"hasSecret"`
	CarriedFrom  string     `json:"carriedFrom"`
	CarriedAt    *time.Time `json:"carriedAt"`
	Version      int        `json:"version"`
	CheckedAt    *time.Time `json:"checkedAt"`
	CheckError   string     `json:"checkError"`
	PolledAt     *time.Time `json:"polledAt"`
	PollError    string     `json:"pollError"`
	Webhook      bool       `json:"webhook"`
	WebhookAt    *time.Time `json:"webhookAt"`
	WebhookCount int64      `json:"webhookEvents"`
	Rejected     int64      `json:"webhookRejected"`
}

// PBSInput adds or changes a server. An empty TokenSecret keeps the saved
// one; ClusterID links it to a Proxmox VE cluster as a backup target.
type PBSInput struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	TokenID      string `json:"tokenId"`
	TokenSecret  string `json:"tokenSecret"`
	Fingerprint  string `json:"fingerprint"`
	AllowChanges bool   `json:"allowChanges"`
	ClusterID    string `json:"clusterId"`
	ViaServer    string `json:"viaServer"`
	// ClusterStore and ClusterNS name the datastore and namespace the
	// linked cluster backs up to; its guests' protection is read there.
	ClusterStore string `json:"clusterStore"`
	ClusterNS    string `json:"clusterNs"`
	Version      int    `json:"version"`
}

const pbsColumns = `id::text,name,url,token_id,fingerprint,allow_changes,COALESCE(cluster_id::text,''),via_server,cluster_store,cluster_ns,token_secret<>'',carried_from,carried_at,version,
 checked_at,check_error,polled_at,poll_error,webhook_secret<>'',webhook_at,webhook_events,webhook_rejected`

func scanPBS(row pgx.Row) (PBSServer, error) {
	var s PBSServer
	err := row.Scan(&s.ID, &s.Name, &s.URL, &s.TokenID, &s.Fingerprint, &s.AllowChanges, &s.ClusterID, &s.ViaServer, &s.ClusterStore, &s.ClusterNS, &s.HasSecret, &s.CarriedFrom, &s.CarriedAt,
		&s.Version, &s.CheckedAt, &s.CheckError, &s.PolledAt, &s.PollError, &s.Webhook, &s.WebhookAt, &s.WebhookCount, &s.Rejected)
	return s, err
}

// pbsNamespace is a namespace path: up to seven levels.
var pbsNamespace = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,30}(/[A-Za-z0-9_][A-Za-z0-9._-]{0,30}){0,6}$`)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// RegisterPBS adds the Proxmox Backup Server routes. They are part of the
// Proxmox area and, with the vzdump backups, of the WeRecoverIt edition.
func (m *Module) RegisterPBS(mux, public *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-pbs", m.listPBS)
	mux.HandleFunc("POST /api/proxmox-pbs", m.savePBS)
	mux.HandleFunc("PUT /api/proxmox-pbs/{id}", m.savePBS)
	mux.HandleFunc("DELETE /api/proxmox-pbs/{id}", m.removePBS)
	mux.HandleFunc("POST /api/proxmox-pbs/{id}/test", m.testPBS)
	mux.HandleFunc("POST /api/proxmox-pbs/{id}/call/{handler}", m.callPBS)
	mux.HandleFunc("GET /api/proxmox-pbs/{id}/events", m.pbsEvents)
	mux.HandleFunc("POST /api/proxmox-pbs/{id}/webhook-secret", m.pbsWebhookSecret)
	mux.HandleFunc("GET /api/proxmox-pbs-handlers", m.pbsHandlerList)
	mux.HandleFunc("GET /api/proxmox-pbs-migration", m.pbsMigration)
	mux.HandleFunc("POST /api/proxmox-pbs-migration", m.pbsMigrate)
	mux.HandleFunc("GET /api/proxmox/{id}/pbs-protection", m.pbsProtection)
	if public != nil {
		public.HandleFunc("POST /hooks/proxmox-pbs/{id}/notifications", m.pbsWebhook)
	}
}

func (m *Module) listPBS(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+pbsColumns+` FROM proxmox_pbs_servers ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load the backup servers")
		return
	}
	defer rows.Close()
	out := []PBSServer{}
	for rows.Next() {
		s, err := scanPBS(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the backup servers")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

// pbsAddress checks a server's HTTPS address and returns its origin.
func pbsAddress(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("Enter the server's HTTPS address without a path, such as https://pbs.example.org:8007")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (m *Module) savePBS(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PBSInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.TokenID, in.ViaServer = strings.TrimSpace(in.Name), strings.TrimSpace(in.TokenID), strings.TrimSpace(in.ViaServer)
	in.Fingerprint, in.ClusterID = normalizeFingerprint(in.Fingerprint), strings.TrimSpace(in.ClusterID)
	address, addrErr := pbsAddress(in.URL)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	case addrErr != nil:
		platform.Error(w, 400, addrErr.Error())
		return
	case !tokenPattern.MatchString(in.TokenID):
		platform.Error(w, 400, "Enter the API token ID as user@realm!name, such as wemanageit@pbs!ops")
		return
	case in.Fingerprint != "" && !fingerprintPattern.MatchString(in.Fingerprint):
		platform.Error(w, 400, "Enter the certificate's SHA-256 fingerprint, 64 hexadecimal digits (colons allowed)")
		return
	case len(in.TokenSecret) > 512 || strings.ContainsAny(in.TokenSecret, "\x00\r\n"):
		platform.Error(w, 400, "Enter the token's secret as Proxmox Backup Server shows it")
		return
	case in.ClusterID != "" && !uuidPattern.MatchString(in.ClusterID):
		platform.Error(w, 400, "Choose a Proxmox cluster, or none")
		return
	case in.ViaServer != "" && !uuidPattern.MatchString(in.ViaServer):
		platform.Error(w, 400, "Choose a Server whose agent reaches the backup server, or none")
		return
	}
	if in.ViaServer != "" && in.Fingerprint != "" {
		// The agent's relay checks the certificate against the system's
		// authorities; it cannot pin one.
		platform.Error(w, 400, "A pinned fingerprint cannot be checked through a Server's agent. Give the backup server a certificate the agent's system trusts and clear the fingerprint, or reach it directly")
		return
	}
	in.ClusterStore, in.ClusterNS = strings.TrimSpace(in.ClusterStore), strings.Trim(strings.TrimSpace(in.ClusterNS), "/")
	if (in.ClusterStore != "" && !pbsName.MatchString(in.ClusterStore)) || (in.ClusterNS != "" && !pbsNamespace.MatchString(in.ClusterNS)) || (in.ClusterNS != "" && in.ClusterStore == "") {
		platform.Error(w, 400, "Name the datastore (and optionally the namespace) the cluster backs up to, as Proxmox Backup Server shows them")
		return
	}
	if in.ClusterID != "" {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM proxmox_integrations WHERE id::text=$1)`, in.ClusterID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "That Proxmox cluster does not exist")
			return
		}
	}
	user := platform.CurrentUser(r)
	if in.ViaServer != "" {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.ViaServer).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "That Server does not exist")
			return
		}
		if m.CanExecute != nil && !m.CanExecute(r.Context(), user.ID, "server", in.ViaServer) {
			platform.Error(w, 403, "You may not run things on that Server, so you cannot reach a backup server through it")
			return
		}
	}
	var cluster any
	if in.ClusterID != "" {
		cluster = in.ClusterID
	}
	id := r.PathValue("id")
	version := 1
	var err error
	// What changed, for the audit record: a new address, agent or pin drops
	// the saved secret, so a token is never sent somewhere it was not
	// entered for; these and turning on Allow changes need a recent sign-in.
	changes := map[string]any{}
	if id != "" {
		var old PBSInput
		if m.DB.QueryRow(r.Context(), `SELECT url,via_server,fingerprint,allow_changes,token_id FROM proxmox_pbs_servers WHERE id::text=$1`, id).
			Scan(&old.URL, &old.ViaServer, &old.Fingerprint, &old.AllowChanges, &old.TokenID) != nil {
			platform.Error(w, 404, "Backup server not found")
			return
		}
		moved := old.URL != address || old.ViaServer != in.ViaServer || old.Fingerprint != in.Fingerprint
		if moved && in.TokenSecret == "" {
			platform.Error(w, 400, "The address, the Server it is reached through or the fingerprint changed: enter the token's secret again")
			return
		}
		for _, c := range [][3]any{{"url", old.URL, address}, {"viaServer", old.ViaServer, in.ViaServer}, {"fingerprint", old.Fingerprint, in.Fingerprint},
			{"allowChanges", old.AllowChanges, in.AllowChanges}, {"tokenId", old.TokenID, in.TokenID}} {
			if c[1] != c[2] {
				changes[c[0].(string)] = map[string]any{"old": c[1], "new": c[2]}
			}
		}
		if (moved || (in.AllowChanges && !old.AllowChanges)) && m.Recent != nil && !m.Recent(w, r) {
			return
		}
	} else if (in.AllowChanges || in.ViaServer != "") && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if id == "" {
		if in.TokenSecret == "" {
			platform.Error(w, 400, "Enter the token's secret")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO proxmox_pbs_servers(id,name,url,token_id,token_secret,fingerprint,allow_changes,cluster_id,via_server,cluster_store,cluster_ns) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, in.Name, address, in.TokenID, m.Vault.Seal(in.TokenSecret), in.Fingerprint, in.AllowChanges, cluster, in.ViaServer, in.ClusterStore, in.ClusterNS)
		changes = map[string]any{"url": address, "viaServer": in.ViaServer, "fingerprint": in.Fingerprint, "allowChanges": in.AllowChanges, "tokenId": in.TokenID}
	} else {
		secret := ""
		if in.TokenSecret != "" {
			secret = m.Vault.Seal(in.TokenSecret)
		}
		err = m.DB.QueryRow(r.Context(), `UPDATE proxmox_pbs_servers SET name=$3,url=$4,token_id=$5,token_secret=CASE WHEN $6='' THEN token_secret ELSE $6 END,fingerprint=$7,
 allow_changes=$8,cluster_id=$9,via_server=$10,cluster_store=$11,cluster_ns=$12,protection=NULL,version=version+1 WHERE id::text=$1 AND version=$2 RETURNING version`,
			id, in.Version, in.Name, address, in.TokenID, secret, in.Fingerprint, in.AllowChanges, cluster, in.ViaServer, in.ClusterStore, in.ClusterNS).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This backup server changed or was removed; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "proxmox_pbs_servers_name_key") {
			platform.Error(w, 409, "Another backup server already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the backup server")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "proxmox.pbs.save", id, "success", map[string]any{"changes": changes}))
	m.publish(r.Context())
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) removePBS(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var name string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM proxmox_pbs_servers WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Backup server not found")
		return
	}
	// Its events go with it; the audit trail keeps what happened.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM proxmox_pbs_events WHERE server_id::text=$1`, r.PathValue("id"))
	forgetTransport("pbs:" + r.PathValue("id"))
	platform.Audit(m.DB, r, "proxmox.pbs.delete", r.PathValue("id"), "success")
	m.publish(r.Context())
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// publish tells pages following the Proxmox area that something changed.
func (m *Module) publish(ctx context.Context) {
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/proxmox-pbs")
}

// pbsClient reads and changes a backup server through its REST API with
// its token. Every connection passes the outbound address guard (cloud
// metadata never), the certificate is pinned when a fingerprint is saved,
// and answers are bounded.
type pbsClient struct {
	id, name, base, auth string
	allowChanges         bool
	tokenID              string
	http                 *http.Client
	// relay sends the request through a Server's agent instead.
	relay func(ctx context.Context, method, target string, header http.Header, body []byte) (*http.Response, error)
}

// pbsError carries PBS's HTTP status, so callers can tell a missing
// privilege (403) or feature (404, 501) from a failure.
type pbsError struct {
	status int
	msg    string
	// ours marks WeManageIt's own refusal, answered with its status.
	ours bool
}

func (e *pbsError) Error() string { return e.msg }

func pbsDenied(err error) bool {
	var e *pbsError
	return errors.As(err, &e) && e.status == 403
}

func pbsAbsent(err error) bool {
	var e *pbsError
	return errors.As(err, &e) && (e.status == 404 || e.status == 501)
}

// errReadOnly refuses a change on a server whose Allow changes is off.
var errReadOnly = &pbsError{status: 403, msg: "This backup server only reads. Turn on Allow changes in its settings, and give the token a role that may make " +
	"this change (such as DatastoreAdmin on /datastore, or Admin on /)."}

// pbsConnect makes a client for a saved server.
func (m *Module) pbsConnect(ctx context.Context, id string) (*pbsClient, error) {
	var name, address, tokenID, sealed, fingerprint, via string
	var allow bool
	if err := m.DB.QueryRow(ctx, `SELECT name,url,token_id,token_secret,fingerprint,allow_changes,via_server FROM proxmox_pbs_servers WHERE id::text=$1`, id).
		Scan(&name, &address, &tokenID, &sealed, &fingerprint, &allow, &via); err != nil {
		return nil, errPBSNotFound
	}
	if sealed == "" {
		return nil, errors.New("This backup server has no token secret saved; enter it in its settings")
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, errors.New("Could not decrypt the token's secret; enter it again in the server's settings")
	}
	c := &pbsClient{id: id, name: name, base: address + "/api2/json", auth: "PBSAPIToken=" + tokenID + ":" + secret, allowChanges: allow, tokenID: tokenID}
	if via != "" {
		if m.Relay == nil {
			return nil, errors.New("Reaching a backup server through a Server's agent is not available here")
		}
		relay := m.Relay
		c.relay = func(ctx context.Context, method, target string, header http.Header, body []byte) (*http.Response, error) {
			return relay(ctx, via, method, target, header, body)
		}
		return c, nil
	}
	// An address an administrator typed may be private; metadata never
	// (the guarded dialer in transport.go).
	c.http = &http.Client{Timeout: 60 * time.Second, Transport: sharedTransport("pbs:"+id, address, fingerprint, "The backup server's certificate does not match the pinned fingerprint"),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c, nil
}

var errPBSNotFound = &pbsError{status: 404, msg: "Backup server not found"}

// pbsQuery encodes parameters for a read or a removal, leaving out empty
// values; lists repeat the key.
func pbsQuery(params map[string]any) string {
	q := url.Values{}
	for k, v := range params {
		switch x := v.(type) {
		case nil:
		case []string:
			for _, s := range x {
				q.Add(k, s)
			}
		case bool:
			if x {
				q.Set(k, "1")
			} else {
				q.Set(k, "0")
			}
		default:
			if s := fmt.Sprint(x); s != "" {
				q.Set(k, s)
			}
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// pbsBody leaves out empty values, as PBS refuses an empty string for most
// typed parameters.
func pbsBody(params map[string]any) []byte {
	out := map[string]any{}
	for k, v := range params {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		out[k] = v
	}
	b, _ := json.Marshal(out)
	return b
}

// maxPBSAnswer bounds a JSON answer; maxPBSFile a file handed over.
const (
	maxPBSAnswer = 16 << 20
	maxPBSFile   = 5 << 20
)

func (c *pbsClient) send(ctx context.Context, method, p string, params map[string]any) (*http.Response, error) {
	withBody := method == "POST" || method == "PUT"
	target := c.base + p
	var body []byte
	if withBody {
		body = pbsBody(params)
	} else {
		target += pbsQuery(params)
	}
	header := http.Header{}
	header.Set("Authorization", c.auth)
	header.Set("Accept", "application/json")
	if withBody {
		header.Set("Content-Type", "application/json")
	}
	var res *http.Response
	var err error
	if c.relay != nil {
		res, err = c.relay(ctx, method, target, header, body)
	} else {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err == nil {
			req.Header = header
			res, err = c.http.Do(req)
		}
	}
	if err != nil {
		return nil, &pbsError{status: 0, msg: "Cannot reach the backup server: " + truncate(err.Error(), 300) + ". Check the address and the certificate fingerprint."}
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	detail := pbsDetail(raw)
	switch {
	case res.StatusCode == 401:
		return nil, &pbsError{status: 401, msg: "The backup server refused the token; check its ID and secret, and that it is enabled"}
	case res.StatusCode == 403:
		verb := "change"
		if method == "GET" {
			verb = "read"
		}
		msg := "The token may not " + verb + " " + p
		if detail != "" {
			msg += " (" + detail + ")"
		}
		return nil, &pbsError{status: 403, msg: msg + ". Give it a role on that path under Configuration â†’ Access Control â†’ Permissions in Proxmox Backup Server."}
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, &pbsError{status: res.StatusCode, msg: "The backup server answered with a redirect; enter its address directly"}
	}
	msg := fmt.Sprintf("Proxmox Backup Server answered %d for %s %s", res.StatusCode, method, p)
	if detail != "" {
		msg += ": " + detail
	}
	return nil, &pbsError{status: res.StatusCode, msg: msg}
}

// pbsDetail reads PBS's error message, bounded and as plain text.
func pbsDetail(raw []byte) string {
	var j struct {
		Message string            `json:"message"`
		Errors  map[string]string `json:"errors"`
	}
	if json.Unmarshal(raw, &j) == nil && (j.Message != "" || len(j.Errors) > 0) {
		parts := []string{}
		if j.Message != "" {
			parts = append(parts, strings.TrimSpace(j.Message))
		}
		for k, v := range j.Errors {
			parts = append(parts, k+": "+strings.TrimSpace(v))
		}
		return truncate(strings.Join(parts, "; "), 400)
	}
	return truncate(strings.TrimSpace(string(raw)), 400)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "â€¦"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// call sends a request and reads the answer's data.
func (c *pbsClient) call(ctx context.Context, method, p string, params map[string]any) (any, error) {
	res, err := c.send(ctx, method, p, params)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxPBSAnswer+1))
	if err != nil {
		return nil, &pbsError{msg: "The backup server's answer could not be read"}
	}
	if len(raw) > maxPBSAnswer {
		return nil, &pbsError{msg: "The backup server's answer is larger than WeManageIt reads"}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var envelope struct {
		Data any `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&envelope) != nil {
		return nil, &pbsError{status: res.StatusCode, msg: "The backup server answered in a form WeManageIt does not read"}
	}
	return envelope.Data, nil
}

func (c *pbsClient) get(ctx context.Context, p string, params map[string]any) (any, error) {
	return c.call(ctx, "GET", p, params)
}

// list reads an array of objects, treating a missing one as empty.
func (c *pbsClient) list(ctx context.Context, p string, params map[string]any) ([]row, error) {
	v, err := c.get(ctx, p, params)
	if err != nil {
		return nil, err
	}
	return rowsOf(v), nil
}

// object reads one object.
func (c *pbsClient) object(ctx context.Context, p string, params map[string]any) (row, error) {
	v, err := c.get(ctx, p, params)
	if err != nil {
		return nil, err
	}
	o, _ := v.(map[string]any)
	return row(o), nil
}

// write changes something; it needs the server's Allow changes.
func (c *pbsClient) write(ctx context.Context, method, p string, params map[string]any) (any, error) {
	if !c.allowChanges {
		return nil, errReadOnly
	}
	return c.call(ctx, method, p, params)
}

// bytes downloads a file PBS serves as it is, up to maxPBSFile.
func (c *pbsClient) bytes(ctx context.Context, p string, params map[string]any) ([]byte, error) {
	res, err := c.send(ctx, "GET", p, params)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	tooLarge := errors.New("This file is larger than 5 MiB, the most WeManageIt hands over. Download it in Proxmox Backup Server, or with proxmox-backup-client restore.")
	if res.ContentLength > maxPBSFile {
		return nil, tooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxPBSFile+1))
	if err != nil {
		return nil, errors.New("The file could not be read")
	}
	if len(raw) > maxPBSFile {
		return nil, tooLarge
	}
	return raw, nil
}

// row is one object from PBS. Its values are untrusted: str bounds them.
type row map[string]any

func rowsOf(v any) []row {
	list, _ := v.([]any)
	out := make([]row, 0, len(list))
	for _, x := range list {
		if o, ok := x.(map[string]any); ok {
			out = append(out, row(o))
		}
	}
	return out
}

// maxText bounds one string from PBS.
const maxText = 4096

// str reads a value as text, bounded.
func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return truncate(x, maxText)
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	b, _ := json.Marshal(v)
	return truncate(string(b), maxText)
}

// num reads a number, or nil when there is none.
func num(v any) *float64 {
	var f float64
	switch x := v.(type) {
	case nil:
		return nil
	case json.Number:
		n, err := x.Float64()
		if err != nil {
			return nil
		}
		f = n
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return nil
		}
		f = n
	default:
		return nil
	}
	return &f
}

// numOr is num with a fallback.
func numOr(v any, fallback float64) float64 {
	if n := num(v); n != nil {
		return *n
	}
	return fallback
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	case json.Number:
		return x.String() == "1"
	case float64:
		return x == 1
	}
	return false
}

// iso turns PBS's epoch seconds into an RFC 3339 time; unknown stays nil.
func iso(v any) any {
	n := num(v)
	if n == nil || *n <= 0 {
		return nil
	}
	return time.Unix(int64(*n), 0).UTC().Format(time.RFC3339)
}

func strs(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		out = append(out, str(x))
	}
	return out
}

func (m *Module) testPBS(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	c, err := m.pbsConnect(ctx, r.PathValue("id"))
	if err != nil {
		pbsFail(w, err)
		return
	}
	res, err := pbsTest(ctx, c)
	msg := ""
	if err != nil {
		msg = truncate(err.Error(), 500)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_pbs_servers SET checked_at=now(),check_error=$2 WHERE id::text=$1`, c.id, msg)
	m.publish(ctx)
	if err != nil {
		pbsFail(w, err)
		return
	}
	platform.JSON(w, 200, res)
}

// pbsTest is the connection test: the version, and whether the token may
// read datastores, so a token without Audit is caught at setup.
func pbsTest(ctx context.Context, c *pbsClient) (map[string]any, error) {
	v, err := c.object(ctx, "/version", nil)
	if err != nil {
		return nil, err
	}
	stores, err := c.list(ctx, "/admin/datastore", nil)
	if pbsDenied(err) {
		return map[string]any{"message": "Connected to Proxmox Backup Server " + str(v["version"]) + ", but the token may not list datastores. Give it at least the Audit role on /."}, nil
	}
	if err != nil {
		return nil, err
	}
	mode := ", read-only."
	if c.allowChanges {
		mode = ", changes allowed."
	}
	plural := "s"
	if len(stores) == 1 {
		plural = ""
	}
	return map[string]any{"message": fmt.Sprintf("Connected to Proxmox Backup Server %s-%s: %d datastore%s%s", str(v["version"]), str(v["release"]), len(stores), plural, mode),
		"version": str(v["version"])}, nil
}

// pbsFail answers an error from a backup server call with a status that
// says whose fault it is.
func pbsFail(w http.ResponseWriter, err error) {
	var e *pbsError
	switch {
	case errors.As(err, &e) && (e == errPBSNotFound || e == errReadOnly || e.status == 409 || e.ours):
		// Ours: the server is missing, only reads, or the Change
		// Calendar refused.
		platform.Error(w, e.status, e.msg)
	case errors.As(err, &e):
		platform.Error(w, 502, e.msg)
	default:
		platform.Error(w, 400, err.Error())
	}
}
