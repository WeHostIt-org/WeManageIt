package secrets

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
)

// Sources of secrets, as the inventory names them.
const (
	SourceShared     = "shared"
	SourceCredential = "credential"
	SourceReference  = "reference"
)

// source is one table the inventory reads. The expressions select
// metadata only; sealed, where set, is a sealed value opened for its
// fingerprint and dropped again.
type source struct {
	ID, Label, Table                      string
	ref, name, workspace, backend, detail string
	created, changed, expires, used       string
	sealed, where                         string
	// tracked: the usage map knows what uses these, so "unused" can be
	// said of one without a last use of its own.
	tracked bool
}

const none = "NULL::timestamptz"

// sources lists everything Core keeps that is a secret or opens something.
var sources = []source{
	{ID: SourceCredential, Label: "Credential", Table: "connection_resources", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", detail: "t.type",
		used: "(SELECT c.last_used_at FROM credential_state c WHERE c.resource_id=t.id)", tracked: true},
	{ID: "backend", Label: "Backend Sign-In", Table: "secret_backends", ref: "t.id::text", name: "t.name", detail: "t.kind", changed: "t.updated_at", where: "t.secret<>''"},
	{ID: "api_key", Label: "API Key", Table: "auth_api_keys", ref: "t.id::text", name: "t.name", detail: "t.role||', '||COALESCE((SELECT u.username FROM users u WHERE u.id=t.user_id),'')", created: "t.created_at", expires: "t.expires_at", used: "t.last_used"},
	{ID: "ai_key", Label: "AI Access Key", Table: "ai_access_keys", ref: "t.id::text", name: "t.name", detail: "t.tier", created: "t.created_at", expires: "t.expires_at", used: "t.last_used_at"},
	{ID: "sign_in", Label: "Sign-In Provider", Table: "auth_providers", ref: "t.id::text", name: "t.name", detail: "t.kind", sealed: "t.secret", where: "t.secret<>''"},
	{ID: "registry", Label: "Registry Password", Table: "registries", ref: "t.id::text", name: "t.name", detail: "t.provider", changed: "t.updated_at", sealed: "t.secret", where: "t.secret<>''"},
	{ID: "git_account", Label: "Git Account", Table: "git_accounts", ref: "t.id::text", name: "t.name", detail: "t.username", sealed: "t.secret", where: "t.secret<>''"},
	{ID: "git_webhook", Label: "Git Webhook Secret", Table: "git_repositories", ref: "t.id::text", name: "t.name", where: "t.webhook_secret<>''"},
	{ID: "webhook", Label: "Webhook Secret", Table: "webhook_triggers", ref: "t.id::text", name: "t.name", where: "t.secret<>''"},
	{ID: "procedure_webhook", Label: "Procedure Webhook Secret", Table: "procedures", ref: "t.id::text", name: "t.name", where: "t.webhook_secret<>''"},
	{ID: "http_route", Label: "HTTP Route Secret", Table: "http_routes", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", detail: "t.auth", created: "t.created_at", where: "t.secret<>''"},
	{ID: "webhook_token", Label: "Webhook Token", Table: "webhook_tokens", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", detail: "t.created_by", created: "t.created_at", expires: "t.expires_at", used: "t.last_used"},
	{ID: "agent_key", Label: "Agent Enrolment Key", Table: "agent_keys", ref: "t.id::text", name: "t.name", expires: "t.expires_at", where: "NOT t.revoked AND t.expires_at>now()"},
	{ID: "ingest_token", Label: "Ingest Token", Table: "obs_ingest_tokens", ref: "t.id::text", name: "t.name", detail: "t.created_by", created: "t.created_at", expires: "t.expires_at", used: "t.last_used_at", where: "t.revoked_at IS NULL"},
	{ID: "cloud", Label: "Cloud Provider Token", Table: "cloud_providers", ref: "t.id::text", name: "t.name", detail: "t.provider"},
	{ID: "backup_repository", Label: "Backup Repository Password", Table: "backup_repositories", ref: "t.id::text", name: "t.name", created: "t.created_at", sealed: "t.password", where: "t.password_secret=''"},
	{ID: "crowdsec", Label: "CrowdSec Local API", Table: "crowdsec_lapis", ref: "t.id::text", name: "t.name", detail: "t.auth", created: "t.created_at"},
	{ID: "notify_source", Label: "Notification Source Secret", Table: "notify_sources", ref: "t.id::text", name: "t.name", detail: "t.kind", created: "t.created_at", where: "t.secret IS NOT NULL AND t.deleted_at IS NULL"},
	{ID: "iac_webhook", Label: "Infrastructure Webhook Secret", Table: "iac_projects", ref: "t.id::text", name: "t.name", created: "t.created_at", where: "t.webhook_secret<>''"},
	{ID: "plugin_secret", Label: "Plugin Secret", Table: "plugin_secrets", ref: "t.plugin||'/'||t.name", name: "t.name", detail: "t.plugin"},
	{ID: "plugin_connection", Label: "Plugin Connection", Table: "plugin_connections", ref: "t.id::text", name: "t.name", detail: "t.plugin", created: "t.created_at", where: "t.connection<>''"},
	{ID: "step_ca", Label: "Certificate Authority Key", Table: "stepca_state", ref: "'agents'", name: "'step-ca provisioner'", detail: "t.address", created: "t.initialized_at"},
}

// sourceLabel names a source on the page.
func sourceLabel(id string) string {
	switch id {
	case SourceShared:
		return "Shared Configuration"
	case SourceReference:
		return "Backend Reference"
	}
	for _, s := range sources {
		if s.ID == id {
			return s.Label
		}
	}
	return id
}

func trackedSource(id string) bool {
	return id == SourceShared || id == SourceReference || slices.ContainsFunc(sources, func(s source) bool { return s.ID == id && s.tracked })
}

// found is one secret a scan saw. The mark changes when the value does.
type found struct {
	source, ref, name, workspace, backend, detail string
	reference                                     bool
	created, changed, expires, used               *time.Time
	mark                                          string
	prints                                        []print
}

type print struct{ field, value, weak string }

// fingerprint is an HMAC of a value with a key derived from the master key, so the database alone does
// not let anyone test guesses against a fingerprint.
func (m *Module) fingerprint(value string) string {
	h := hmac.New(sha256.New, m.Vault.Derive("secrets.fingerprint"))
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))
}

// observe turns an opened value into its fingerprint and weakness.
func (m *Module) observe(field, value string) (print, bool) {
	if value == "" {
		return print{}, false
	}
	return print{field, m.fingerprint(value), weakness(value)}, true
}

// commonWords are what weak and default passwords are built from.
var commonWords = []string{"password", "passwort", "passw0rd", "changeme", "change-me", "change_me", "secret", "admin", "letmein", "qwerty", "welcome", "default", "example", "test1234", "123456", "abc123", "root"}

// weakness says why a value is a poor secret, or nothing. Keys,
// certificates, connection strings and references are not judged: their
// strength is not their length.
func weakness(value string) string {
	v := strings.TrimSpace(value)
	if v == "" || strings.Contains(v, "-----BEGIN") || strings.Contains(v, "://") || strings.ContainsAny(v, "\n") || secretref.Is(v) {
		return ""
	}
	low := strings.ToLower(v)
	for _, w := range commonWords {
		if strings.Contains(low, w) && len(v) < len(w)+12 {
			return "Built from a common word"
		}
	}
	if len(v) < 12 {
		return "Shorter than 12 characters"
	}
	counts := map[rune]int{}
	n := 0
	for _, c := range v {
		counts[c]++
		n++
	}
	entropy := 0.0
	for _, c := range counts {
		p := float64(c) / float64(n)
		entropy -= p * math.Log2(p)
	}
	if entropy < 2.5 {
		return "Repeats a few characters"
	}
	return ""
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// columns reports which tables exist and which carry tenant_id: an edition
// or an older database may lack some, and tenants' rows are never read.
func (m *Module) columns(ctx context.Context) (exists, tenanted map[string]bool, err error) {
	rows, err := m.DB.Query(ctx, `SELECT c.relname::text,EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='tenant_id' AND a.atttypid='bigint'::regtype AND NOT a.attisdropped)
 FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p')`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	exists, tenanted = map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var n string
		var t bool
		if err = rows.Scan(&n, &t); err != nil {
			return nil, nil, err
		}
		exists[n], tenanted[n] = true, t
	}
	return exists, tenanted, rows.Err()
}

func (m *Module) readSource(ctx context.Context, s source, tenanted bool) ([]found, error) {
	where := or(s.where, "true")
	if tenanted {
		where = "t.tenant_id=" + tenant.Platform.String() + " AND " + where
	}
	rows, err := m.DB.Query(ctx, fmt.Sprintf(`SELECT %s,%s,%s,%s,%s,%s,%s,%s,%s FROM %s t WHERE %s`,
		s.ref, s.name, or(s.workspace, "''"), or(s.detail, "''"), or(s.created, none), or(s.changed, none), or(s.expires, none), or(s.used, none), or(s.sealed, "''"),
		pgx.Identifier{s.Table}.Sanitize(), where))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []found{}
	for rows.Next() {
		f := found{source: s.ID, backend: "core"}
		var sealed string
		if err = rows.Scan(&f.ref, &f.name, &f.workspace, &f.detail, &f.created, &f.changed, &f.expires, &f.used, &sealed); err != nil {
			return nil, err
		}
		if sealed != "" {
			if plain, err := m.Vault.Open(sealed); err == nil {
				if p, ok := m.observe("value", plain); ok {
					f.prints, f.mark = append(f.prints, p), p.value
				}
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// readShared reads Shared Configuration's secrets: hidden values, and
// references into a backend. Visible variables are not secrets.
func (m *Module) readShared(ctx context.Context, tenanted bool) ([]found, error) {
	where := ""
	if tenanted {
		where = " AND tenant_id=" + tenant.Platform.String()
	}
	rows, err := m.DB.Query(ctx, `SELECT name,value,reference FROM stack_values WHERE secret`+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []found{}
	for rows.Next() {
		f := found{source: SourceShared, backend: "core"}
		var sealed string
		if err = rows.Scan(&f.ref, &sealed, &f.reference); err != nil {
			return nil, err
		}
		f.name = f.ref
		plain, err := m.Vault.Open(sealed)
		if err != nil {
			// One damaged value must not hide the rest of the inventory.
			f.detail = "Cannot be decrypted"
			out = append(out, f)
			continue
		}
		if f.reference {
			// The reference is an address, not the secret.
			f.backend, f.detail, f.mark = backendOf(plain), plain, m.fingerprint(plain)
		} else if p, ok := m.observe("value", plain); ok {
			f.prints, f.mark = append(f.prints, p), p.value
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// backendOf is the kind of backend a reference names.
func backendOf(reference string) string {
	if r, err := secretref.Parse(reference); err == nil && r.Kind != "" {
		return r.Kind
	}
	return "openbao"
}

// Scan rebuilds the inventory and the usage map. People's own entries
// (owner, purpose, sensitivity, expiry) stay; a secret that is gone keeps
// its row and history, marked gone.
func (m *Module) Scan(ctx context.Context) error {
	m.scanning.Lock()
	defer m.scanning.Unlock()
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), 5*time.Minute)
	defer cancel()
	start, key := m.now(), m.Vault.ID()
	// The consumers of executions that are over (consumers.go).
	if _, err := m.DB.Exec(ctx, `DELETE FROM secret_runs r WHERE r.created_at<$1 AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=r.job_id AND j.state IN ('pending','running'))`, start.Add(-24*time.Hour)); err != nil {
		return err
	}
	exists, tenanted, err := m.columns(ctx)
	if err != nil {
		return err
	}
	all, err := m.readShared(ctx, tenanted["stack_values"])
	if err != nil {
		return err
	}
	// A source that cannot be read keeps its rows as they were.
	failed := []string{}
	for _, s := range sources {
		if !exists[s.Table] {
			continue
		}
		list, err := m.readSource(ctx, s, tenanted[s.Table])
		if err != nil {
			slog.Warn("Secrets: a source could not be read", "source", s.ID, "error", err)
			failed = append(failed, s.ID)
			continue
		}
		all = append(all, list...)
	}
	if m.Credentials != nil {
		byID := map[string]int{}
		for i, f := range all {
			if f.source == SourceCredential {
				byID[f.ref] = i
			}
		}
		marks := map[string][]string{}
		err := m.Credentials(ctx, func(v CredentialValue) {
			i, ok := byID[v.ID]
			if !ok {
				return
			}
			if p, ok := m.observe(v.Field, v.Value); ok {
				all[i].prints = append(all[i].prints, p)
				marks[v.ID] = append(marks[v.ID], v.Field+"="+p.value)
			}
		})
		if err != nil {
			slog.Warn("Secrets: Credentials could not be fingerprinted", "error", err)
		}
		for id, list := range marks {
			slices.Sort(list)
			all[byID[id]].mark = m.fingerprint(strings.Join(list, "\n"))
		}
	}
	usages, refs, complete, broad, err := m.collectUsages(ctx, exists, tenanted, all)
	if err != nil {
		return err
	}
	for _, r := range refs {
		all = append(all, found{source: SourceReference, ref: r, name: r[strings.Index(r, "://")+3:], backend: backendOf(r), reference: true, detail: r})
	}
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secrets.scan'))`); err != nil {
			return err
		}
		if m.Vault.ID() != key {
			return errors.New("the master key changed during the scan")
		}
		ids := map[string]string{}
		for _, f := range all {
			id, err := m.store(ctx, tx, f, start)
			if err != nil {
				return err
			}
			ids[f.source+":"+f.ref] = id
			if _, err = tx.Exec(ctx, `UPDATE secret_inventory SET broad=$2 WHERE id=$1 AND broad<>$2`, id, append([]string{}, broad[f.source+":"+f.ref]...)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_inventory SET gone_at=$1,kept='' WHERE seen_at<$1 AND gone_at IS NULL AND source<>ALL($2)`, start, failed); err != nil {
			return err
		}
		// Whoever makes a secret of the same name later decides anew.
		if _, err := tx.Exec(ctx, `UPDATE secret_access_grants g SET state='revoked',ended_at=$1,ended_by='system' FROM secret_inventory s WHERE s.id=g.secret_id AND s.gone_at IS NOT NULL AND g.state IN ('waiting','active')`, start); err != nil {
			return err
		}
		for _, u := range usages {
			id, ok := ids[u.secret]
			if !ok {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO secret_usages(secret_id,kind,ref,name,server_id,detail,seen_at) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(secret_id,kind,ref) DO UPDATE SET name=EXCLUDED.name,server_id=EXCLUDED.server_id,detail=EXCLUDED.detail,seen_at=EXCLUDED.seen_at`,
				id, u.Kind, u.Ref, u.Name, u.ServerID, u.Detail, start); err != nil {
				return err
			}
		}
		// Containers on a Server that did not answer are kept: silence is
		// not proof that nothing uses the secret there.
		_, err := tx.Exec(ctx, `DELETE FROM secret_usages u WHERE seen_at<$1 AND (kind<>'container' OR server_id=ANY($2) OR NOT EXISTS(SELECT 1 FROM environments e WHERE e.id::text=u.server_id))`, start, complete)
		return err
	})
}

// store saves one secret's metadata and fingerprints.
func (m *Module) store(ctx context.Context, tx pgx.Tx, f found, at time.Time) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO secret_inventory AS s(id,source,ref,name,workspace_id,backend,detail,reference,created_at,changed_at,source_expires_at,last_used_at,change_mark,first_seen,seen_at,key_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14,$15)
 ON CONFLICT(source,ref) DO UPDATE SET name=EXCLUDED.name,workspace_id=EXCLUDED.workspace_id,backend=EXCLUDED.backend,detail=EXCLUDED.detail,reference=EXCLUDED.reference,
  created_at=COALESCE(EXCLUDED.created_at,s.created_at),source_expires_at=EXCLUDED.source_expires_at,last_used_at=GREATEST(s.last_used_at,EXCLUDED.last_used_at),
  changed_at=COALESCE(EXCLUDED.changed_at,CASE WHEN s.change_mark<>'' AND EXCLUDED.change_mark<>'' AND s.change_mark<>EXCLUDED.change_mark AND s.key_id IN (EXCLUDED.key_id,$16) THEN EXCLUDED.seen_at ELSE s.changed_at END),
  change_mark=EXCLUDED.change_mark,key_id=EXCLUDED.key_id,seen_at=EXCLUDED.seen_at,gone_at=NULL,
  kept=CASE WHEN EXCLUDED.reference AND split_part(s.kept,E'\n',1)=EXCLUDED.detail THEN s.kept ELSE '' END
 RETURNING id::text`, platform.ID(), f.source, f.ref, f.name, f.workspace, f.backend, f.detail, f.reference, f.created, f.changed, f.expires, f.used, f.mark, at, m.Vault.ID(), m.firstKeyMark()).Scan(&id)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM secret_fingerprints WHERE secret_id=$1`, id); err != nil {
		return "", err
	}
	for _, p := range f.prints {
		if _, err = tx.Exec(ctx, `INSERT INTO secret_fingerprints(secret_id,field,fingerprint,weak) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, p.field, p.value, p.weak); err != nil {
			return "", err
		}
	}
	return id, nil
}
