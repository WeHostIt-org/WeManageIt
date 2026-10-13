// Package mailcow manages mailcow-dockerized servers through mailcow's API:
// every API object (domains, mailboxes, aliases, sync jobs, quarantine, the
// mail queue, logs, Rspamd and server settings), tools mailcow's own
// interface lacks (CSV import, bulk changes, DNS checks), and mailbox links,
// which share one mailbox's folders with a master mailbox through Dovecot
// ACLs and let the master send as it.
//
// The package is the Mailcow plugin's backend (see plugins/mailcow): it uses
// only the database, the vault, Jobs and the Exec hook, which runs fixed
// doveadm commands in the server's Dovecot container.
package mailcow

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const schema = `CREATE TABLE IF NOT EXISTS mailcow_servers(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,api_key text NOT NULL,
 connect_address text NOT NULL DEFAULT '',environment_id text NOT NULL DEFAULT '',dovecot_service text NOT NULL DEFAULT 'dovecot-mailcow',
 reconcile_hours integer NOT NULL DEFAULT 24,owner_id uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),checked_at timestamptz,mailcow_version text NOT NULL DEFAULT '',last_error text NOT NULL DEFAULT '',
 reconciled_at timestamptz);
CREATE TABLE IF NOT EXISTS mailcow_links(id uuid PRIMARY KEY,server_id uuid NOT NULL REFERENCES mailcow_servers(id) ON DELETE CASCADE,
 master text NOT NULL,linked text NOT NULL,rights text NOT NULL DEFAULT 'full',send_as boolean NOT NULL DEFAULT true,
 status text NOT NULL DEFAULT 'pending',created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 reconciled_at timestamptz,folders integer NOT NULL DEFAULT 0,last_error text NOT NULL DEFAULT '',UNIQUE(server_id,master,linked));`

// Module is the Mailcow integration.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Exec runs a command without a shell in a Compose service's running
	// container (or a container by name) on an environment, returning its
	// output; a non-zero exit status is an error. Link operations use it
	// for doveadm in mailcow's Dovecot container.
	Exec func(ctx context.Context, environmentID, service string, cmd []string) (string, error)
	// Resolver answers DNS checks; nil uses the system resolver.
	Resolver Resolver
	// Now, Poll and RootCAs (trusted certificates; nil trusts the system's)
	// are replaced in tests.
	Now     func() time.Time
	Poll    time.Duration
	RootCAs *x509.CertPool
}

// Server is a mailcow installation. The API key is write-only.
type Server struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	URL            string     `json:"url"`
	ConnectAddress string     `json:"connectAddress"`
	EnvironmentID  string     `json:"environmentId"`
	DovecotService string     `json:"dovecotService"`
	ReconcileHours int        `json:"reconcileHours"`
	Version        int        `json:"version"`
	CheckedAt      *time.Time `json:"checkedAt"`
	MailcowVersion string     `json:"mailcowVersion"`
	Error          string     `json:"error"`
	ReconciledAt   *time.Time `json:"reconciledAt"`
	Links          int        `json:"links"`
}

// ServerInput adds or changes a server. An empty APIKey keeps the saved one.
type ServerInput struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	APIKey         string `json:"apiKey"`
	ConnectAddress string `json:"connectAddress"`
	EnvironmentID  string `json:"environmentId"`
	DovecotService string `json:"dovecotService"`
	ReconcileHours int    `json:"reconcileHours"`
	Version        int    `json:"version"`
}

var (
	apiKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9-]{6,128}$`)
	servicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	idPattern      = regexp.MustCompile(`^[0-9a-f-]{36}$`)
)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.mailcow.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Now: time.Now, Poll: 5 * time.Minute}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mailcow", m.list)
	mux.HandleFunc("POST /api/mailcow", m.save)
	mux.HandleFunc("GET /api/mailcow/kinds", m.kinds)
	mux.HandleFunc("PUT /api/mailcow/{id}", m.save)
	mux.HandleFunc("DELETE /api/mailcow/{id}", m.remove)
	mux.HandleFunc("POST /api/mailcow/{id}/test", m.test)
	mux.HandleFunc("GET /api/mailcow/{id}/overview", m.overview)
	mux.HandleFunc("GET /api/mailcow/{id}/resources/{kind}", m.listResource)
	mux.HandleFunc("POST /api/mailcow/{id}/resources/{kind}", m.addResource)
	mux.HandleFunc("POST /api/mailcow/{id}/resources/{kind}/edit", m.editResource)
	mux.HandleFunc("POST /api/mailcow/{id}/resources/{kind}/delete", m.deleteResource)
	mux.HandleFunc("GET /api/mailcow/{id}/logs/{log}", m.logs)
	mux.HandleFunc("POST /api/mailcow/{id}/call", m.call)
	mux.HandleFunc("GET /api/mailcow/{id}/dns/{domain}", m.dns)
	mux.HandleFunc("POST /api/mailcow/{id}/import/mailboxes", m.importMailboxes)
	mux.HandleFunc("POST /api/mailcow/{id}/mailboxes/passwords", m.resetPasswords)
	mux.HandleFunc("GET /api/mailcow/{id}/links", m.listLinks)
	mux.HandleFunc("POST /api/mailcow/{id}/links", m.link)
	mux.HandleFunc("DELETE /api/mailcow/{id}/links/{link}", m.unlink)
	mux.HandleFunc("POST /api/mailcow/{id}/links/reconcile", m.reconcile)
	mux.HandleFunc("GET /api/mailcow/{id}/links/{link}/folders", m.linkFolders)
	if m.Jobs != nil {
		m.Jobs.Handle("mailcow.links", m.runLinks)
	}
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT s.id::text,s.name,s.url,s.connect_address,s.environment_id,s.dovecot_service,s.reconcile_hours,s.version,
 s.checked_at,s.mailcow_version,s.last_error,s.reconciled_at,(SELECT count(*) FROM mailcow_links l WHERE l.server_id=s.id) FROM mailcow_servers s ORDER BY s.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load mailcow servers")
		return
	}
	defer rows.Close()
	out := []Server{}
	for rows.Next() {
		var s Server
		if err := rows.Scan(&s.ID, &s.Name, &s.URL, &s.ConnectAddress, &s.EnvironmentID, &s.DovecotService, &s.ReconcileHours, &s.Version,
			&s.CheckedAt, &s.MailcowVersion, &s.Error, &s.ReconciledAt, &s.Links); err != nil {
			platform.Error(w, 500, "Could not load mailcow servers")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

// validConnectAddress accepts a host or host:port that WeManageIt dials
// instead of the address's own host, keeping its name for TLS.
func validConnectAddress(s string) bool {
	if s == "" {
		return true
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = s, ""
	}
	if port != "" && (len(port) > 5 || strings.Trim(port, "0123456789") != "") {
		return false
	}
	return host != "" && len(host) <= 253 && strings.Trim(strings.ToLower(host), "abcdefghijklmnopqrstuvwxyz0123456789.-:[]") == ""
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.APIKey = strings.TrimSpace(in.Name), strings.TrimSpace(in.APIKey)
	in.ConnectAddress, in.EnvironmentID = strings.TrimSpace(in.ConnectAddress), strings.TrimSpace(in.EnvironmentID)
	in.DovecotService = strings.TrimSpace(in.DovecotService)
	if in.DovecotService == "" {
		in.DovecotService = "dovecot-mailcow"
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(in.URL), "/"))
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		platform.Error(w, 400, "Enter mailcow's address, such as https://mail.example.org")
		return
	case in.APIKey != "" && !apiKeyPattern.MatchString(in.APIKey):
		platform.Error(w, 400, "Enter the API key as mailcow shows it (System → Configuration → Access → API)")
		return
	case !validConnectAddress(in.ConnectAddress):
		platform.Error(w, 400, "Enter the connect address as a host or IP address, with an optional port, such as 100.111.68.183")
		return
	case in.EnvironmentID != "" && !idPattern.MatchString(in.EnvironmentID):
		platform.Error(w, 400, "Choose the server that runs mailcow")
		return
	case !servicePattern.MatchString(in.DovecotService):
		platform.Error(w, 400, "Enter Dovecot's Compose service or container name, such as dovecot-mailcow")
		return
	case in.ReconcileHours < 0 || in.ReconcileHours > 168:
		platform.Error(w, 400, "Reconcile links every 1 to 168 hours, or 0 for never")
		return
	}
	if in.EnvironmentID != "" {
		var exists bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.EnvironmentID).Scan(&exists); !exists {
			platform.Error(w, 400, "That server no longer exists")
			return
		}
	}
	address := u.Scheme + "://" + u.Host
	owner := platform.CurrentUser(r).ID
	id := r.PathValue("id")
	version := 1
	if id == "" {
		if in.APIKey == "" {
			platform.Error(w, 400, "Enter a read-write API key")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO mailcow_servers(id,name,url,api_key,connect_address,environment_id,dovecot_service,reconcile_hours,owner_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid)`, id, in.Name, address, m.Vault.Seal(in.APIKey), in.ConnectAddress, in.EnvironmentID, in.DovecotService, in.ReconcileHours, owner)
	} else {
		key := ""
		if in.APIKey != "" {
			key = m.Vault.Seal(in.APIKey)
		}
		err = m.DB.QueryRow(r.Context(), `UPDATE mailcow_servers SET name=$3,url=$4,api_key=CASE WHEN $5='' THEN api_key ELSE $5 END,connect_address=$6,
 environment_id=$7,dovecot_service=$8,reconcile_hours=$9,owner_id=NULLIF($10,'')::uuid,version=version+1,
 checked_at=CASE WHEN $5='' AND url=$4 AND connect_address=$6 THEN checked_at END WHERE id::text=$1 AND version=$2 RETURNING version`,
			id, in.Version, in.Name, address, key, in.ConnectAddress, in.EnvironmentID, in.DovecotService, in.ReconcileHours, owner).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This server changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "mailcow_servers_name_key") {
			platform.Error(w, 409, "Another mailcow server already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the mailcow server")
		return
	}
	platform.Audit(m.DB, r, "mailcow.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM mailcow_servers WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Mailcow server not found")
		return
	}
	platform.Audit(m.DB, r, "mailcow.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// TestResult is what a connection test found.
type TestResult struct {
	OK             bool   `json:"ok"`
	MailcowVersion string `json:"mailcowVersion"`
	Error          string `json:"error"`
	// Dovecot is empty when no server is chosen for link operations, else
	// "ok" or why doveadm could not run.
	Dovecot string `json:"dovecot"`
}

// test reads mailcow's version with the saved key and, when a server is
// chosen for link operations, runs doveadm in its Dovecot container.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, s, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var res TestResult
	var v struct {
		Version string `json:"version"`
	}
	if err = c.Get(r.Context(), "get/status/version", &v); err != nil {
		res.Error = err.Error()
	} else {
		res.OK, res.MailcowVersion = true, v.Version
		// A read-only key reads but cannot change anything; probe with a
		// harmless edit that names no items.
		if _, err = c.Post(r.Context(), "edit/mailbox", map[string]any{"items": []string{}, "attr": map[string]any{}}); err != nil && isAccessDenied(err) {
			res.OK, res.Error = false, "The API key is read-only; create a read-write key"
		}
	}
	if res.OK && s.EnvironmentID != "" {
		res.Dovecot = "ok"
		var boxes []map[string]any
		if c.Get(r.Context(), "get/mailbox/reduced", &boxes) == nil && len(boxes) > 0 {
			if user, _ := boxes[0]["username"].(string); user != "" {
				if _, err := m.doveadm(r.Context(), s, "mailbox", "list", "-u", user); err != nil {
					res.Dovecot = err.Error()
				}
			}
		} else if m.Exec == nil {
			res.Dovecot = "Container commands are unavailable"
		}
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE mailcow_servers SET checked_at=CASE WHEN $2 THEN now() END,mailcow_version=$3,last_error=$4 WHERE id::text=$1`,
		s.ID, res.OK, res.MailcowVersion, res.Error)
	platform.Audit(m.DB, r, "mailcow.test", s.ID, map[bool]string{true: "success", false: "failure"}[res.OK])
	platform.JSON(w, 200, res)
}

// server reads a saved server's settings.
func (m *Module) server(ctx context.Context, id string) (Server, string, error) {
	var s Server
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT id::text,name,url,api_key,connect_address,environment_id,dovecot_service,reconcile_hours,version FROM mailcow_servers WHERE id::text=$1`, id).
		Scan(&s.ID, &s.Name, &s.URL, &sealed, &s.ConnectAddress, &s.EnvironmentID, &s.DovecotService, &s.ReconcileHours, &s.Version)
	if err != nil {
		return s, "", errors.New("Mailcow server not found")
	}
	key, err := m.Vault.Open(sealed)
	if err != nil {
		return s, "", errors.New("Could not decrypt the API key")
	}
	return s, key, nil
}

// Connect makes an API client for a saved server.
func (m *Module) Connect(ctx context.Context, id string) (*Client, Server, error) {
	s, key, err := m.server(ctx, id)
	if err != nil {
		return nil, s, err
	}
	c := NewClient(s.URL, key, s.ConnectAddress)
	if m.RootCAs != nil {
		c.http.Transport.(*http.Transport).TLSClientConfig.RootCAs = m.RootCAs
	}
	return c, s, nil
}

// connected answers a request for a server's API client, writing the error.
func (m *Module) connected(w http.ResponseWriter, r *http.Request) (*Client, Server, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return nil, Server{}, false
	}
	c, s, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return nil, s, false
	}
	return c, s, true
}
