// Package pbs connects Proxmox Backup Servers read-only: datastores and
// their capacity, namespaces, backup groups with verification and
// protection, garbage collection, and the verify, prune and sync jobs PBS
// runs. WeManageIt never changes a PBS server; PBS's own retention,
// verification and garbage collection stay authoritative and are not
// translated into restic options.
package pbs

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

const schema = `CREATE TABLE IF NOT EXISTS pbs_servers(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,token_id text NOT NULL,
 token_secret text NOT NULL,fingerprint text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),
 discovered_at timestamptz,inventory jsonb,last_error text NOT NULL DEFAULT '');`

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
}

// Server is a PBS server WeManageIt reads with an API token; the secret is
// write-only.
type Server struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	URL          string     `json:"url"`
	TokenID      string     `json:"tokenId"`
	Fingerprint  string     `json:"fingerprint"`
	Version      int        `json:"version"`
	DiscoveredAt *time.Time `json:"discoveredAt"`
	Error        string     `json:"error"`
	Datastores   int        `json:"datastores"`
}

// Input adds or changes a server. TokenID is user@realm!name; an empty
// TokenSecret keeps the saved one. Fingerprint pins a self-signed
// certificate (SHA-256).
type Input struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	TokenID     string `json:"tokenId"`
	TokenSecret string `json:"tokenSecret"`
	Fingerprint string `json:"fingerprint"`
	Version     int    `json:"version"`
}

// Inventory is what discovery read.
type Inventory struct {
	Version      string      `json:"version"`
	Datastores   []Datastore `json:"datastores"`
	Jobs         []Job       `json:"jobs"`
	Missing      []string    `json:"missing"`
	DiscoveredAt time.Time   `json:"discoveredAt"`
}

// Datastore is a datastore's capacity, garbage collection and contents.
// PendingBytes is space garbage collection would reclaim; it is reported by
// PBS, not estimated.
type Datastore struct {
	Name         string      `json:"name"`
	Comment      string      `json:"comment,omitempty"`
	Maintenance  string      `json:"maintenance,omitempty"`
	Total        int64       `json:"total"`
	Used         int64       `json:"used"`
	Available    int64       `json:"available"`
	PendingBytes int64       `json:"pendingBytes"`
	RemovedBytes int64       `json:"removedBytes"`
	Namespaces   []Namespace `json:"namespaces"`
}

type Namespace struct {
	Name   string  `json:"name"`
	Groups []Group `json:"groups"`
}

// Group is a backup group (a VM, container or host) and the state of its
// snapshots: how many are verified OK, failed or never verified, and how
// many are protected from pruning.
type Group struct {
	Type       string     `json:"type"`
	ID         string     `json:"id"`
	Owner      string     `json:"owner,omitempty"`
	Count      int        `json:"count"`
	LastBackup *time.Time `json:"lastBackup,omitempty"`
	Verified   int        `json:"verified"`
	Failed     int        `json:"failed"`
	Unverified int        `json:"unverified"`
	Protected  int        `json:"protected"`
	Size       int64      `json:"size"`
}

// Job is a verify, prune or sync job as PBS configures it.
type Job struct {
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	Store     string     `json:"store"`
	Schedule  string     `json:"schedule,omitempty"`
	Remote    string     `json:"remote,omitempty"`
	LastState string     `json:"lastState,omitempty"`
	LastRun   *time.Time `json:"lastRun,omitempty"`
	NextRun   *time.Time `json:"nextRun,omitempty"`
}

var (
	tokenPattern       = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+![A-Za-z0-9._-]+$`)
	fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	storePattern       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	if _, err := db.Exec(ctx, schema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pbs", m.list)
	mux.HandleFunc("POST /api/pbs", m.save)
	mux.HandleFunc("PUT /api/pbs/{id}", m.save)
	mux.HandleFunc("DELETE /api/pbs/{id}", m.remove)
	mux.HandleFunc("POST /api/pbs/{id}/discover", m.discover)
	mux.HandleFunc("GET /api/pbs/{id}/inventory", m.inventory)
}

func normalizeFingerprint(f string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(f), ":", ""))
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,url,token_id,fingerprint,version,discovered_at,last_error,
 COALESCE(jsonb_array_length(inventory->'datastores'),0) FROM pbs_servers ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load backup servers")
		return
	}
	defer rows.Close()
	out := []Server{}
	for rows.Next() {
		var s Server
		if err := rows.Scan(&s.ID, &s.Name, &s.URL, &s.TokenID, &s.Fingerprint, &s.Version, &s.DiscoveredAt, &s.Error, &s.Datastores); err != nil {
			platform.Error(w, 500, "Could not load backup servers")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.TokenID = strings.TrimSpace(in.Name), strings.TrimSpace(in.TokenID)
	in.Fingerprint = normalizeFingerprint(in.Fingerprint)
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(in.URL), "/"))
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		platform.Error(w, 400, "Enter the server's address, such as https://pbs.example.org:8007")
		return
	case !tokenPattern.MatchString(in.TokenID):
		platform.Error(w, 400, "Enter the API token ID as user@realm!name, such as wemanageit@pbs!audit")
		return
	case in.Fingerprint != "" && !fingerprintPattern.MatchString(in.Fingerprint):
		platform.Error(w, 400, "Enter the certificate's SHA-256 fingerprint, 64 hexadecimal digits (colons allowed)")
		return
	case len(in.TokenSecret) > 512 || strings.ContainsAny(in.TokenSecret, "\x00\r\n"):
		platform.Error(w, 400, "Enter the token's secret as PBS shows it")
		return
	}
	address := u.Scheme + "://" + u.Host
	id := r.PathValue("id")
	version := 1
	if id == "" {
		if in.TokenSecret == "" {
			platform.Error(w, 400, "Enter the token's secret")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO pbs_servers(id,name,url,token_id,token_secret,fingerprint) VALUES($1,$2,$3,$4,$5,$6)`,
			id, in.Name, address, in.TokenID, m.Vault.Seal(in.TokenSecret), in.Fingerprint)
	} else {
		secret := ""
		if in.TokenSecret != "" {
			secret = m.Vault.Seal(in.TokenSecret)
		}
		err = m.DB.QueryRow(r.Context(), `UPDATE pbs_servers SET name=$3,url=$4,token_id=$5,token_secret=CASE WHEN $6='' THEN token_secret ELSE $6 END,fingerprint=$7,
 version=version+1 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, address, in.TokenID, secret, in.Fingerprint).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This server changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "pbs_servers_name_key") {
			platform.Error(w, 409, "Another backup server already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the backup server")
		return
	}
	platform.Audit(m.DB, r, "pbs.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pbs_servers WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Backup server not found")
		return
	}
	platform.Audit(m.DB, r, "pbs.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// client reads a PBS server's API with its token, trusting a self-signed
// certificate only by its pinned fingerprint.
type client struct {
	base, token string
	http        *http.Client
}

func (m *Module) connect(ctx context.Context, id string) (*client, error) {
	var address, tokenID, sealed, fingerprint string
	if m.DB.QueryRow(ctx, `SELECT url,token_id,token_secret,fingerprint FROM pbs_servers WHERE id::text=$1`, id).
		Scan(&address, &tokenID, &sealed, &fingerprint) != nil {
		return nil, errors.New("Backup server not found")
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, errors.New("Could not decrypt the token's secret")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if fingerprint != "" {
		cfg.InsecureSkipVerify = true
		cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			sum := sha256.Sum256(raw[0])
			if hex.EncodeToString(sum[:]) != fingerprint {
				return errors.New("The server's certificate does not match the pinned fingerprint")
			}
			return nil
		}
	}
	// PBS separates the token ID and secret with a colon.
	return &client{base: address, token: "PBSAPIToken=" + tokenID + ":" + secret,
		http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}}}, nil
}

// errDenied marks a path the token may not read.
var errDenied = errors.New("denied")

func (c *client) get(ctx context.Context, p string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/api2/json"+p, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot reach the backup server: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	switch {
	case res.StatusCode == 401:
		return errors.New("The backup server refused the token; check its ID and secret")
	case res.StatusCode == 403:
		return errDenied
	case res.StatusCode != 200:
		return fmt.Errorf("The backup server answered %s for %s", res.Status, p)
	}
	var envelope struct{ Data json.RawMessage }
	if json.Unmarshal(raw, &envelope) != nil {
		return errors.New("The backup server answered in a form WeManageIt does not read")
	}
	return json.Unmarshal(envelope.Data, out)
}

// num reads a PBS number that may arrive as an integer, a fraction or a
// string, rounding to a whole number.
type num int64

func (n *num) UnmarshalJSON(b []byte) error {
	t := strings.Trim(string(b), "\"")
	if t == "" || t == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(t, 64)
	*n = num(math.Round(f))
	return err
}

func epoch(n num) *time.Time {
	if n <= 0 {
		return nil
	}
	t := time.Unix(int64(n), 0).UTC()
	return &t
}

// discover reads a server's inventory. Paths the token may not read are
// listed in Missing rather than failing discovery, so a narrowly scoped
// token shows what it can.
func (c *client) discover(ctx context.Context) (Inventory, error) {
	inv := Inventory{Datastores: []Datastore{}, Jobs: []Job{}, Missing: []string{}, DiscoveredAt: time.Now().UTC()}
	var version struct{ Version, Release string }
	if err := c.get(ctx, "/version", &version); err != nil {
		if errors.Is(err, errDenied) {
			return inv, errors.New("The token may not read the server's version; give it the Audit role")
		}
		return inv, err
	}
	inv.Version = version.Version + "-" + version.Release
	denied := func(p string, err error) error {
		if errors.Is(err, errDenied) {
			inv.Missing = append(inv.Missing, p)
			return nil
		}
		return err
	}
	var stores []struct {
		Store       string `json:"store"`
		Comment     string `json:"comment"`
		Maintenance string `json:"maintenance"`
	}
	if err := c.get(ctx, "/admin/datastore", &stores); err != nil {
		return inv, denied("/admin/datastore", err)
	}
	var usage []struct {
		Store string `json:"store"`
		Total num    `json:"total"`
		Used  num    `json:"used"`
		Avail num    `json:"avail"`
	}
	if err := c.get(ctx, "/status/datastore-usage", &usage); denied("/status/datastore-usage", err) != nil {
		return inv, err
	}
	for _, s := range stores {
		if !storePattern.MatchString(s.Store) {
			continue
		}
		d := Datastore{Name: s.Store, Comment: s.Comment, Maintenance: s.Maintenance, Namespaces: []Namespace{}}
		for _, u := range usage {
			if u.Store == s.Store {
				d.Total, d.Used, d.Available = int64(u.Total), int64(u.Used), int64(u.Avail)
			}
		}
		base := "/admin/datastore/" + url.PathEscape(s.Store)
		var gc struct {
			PendingBytes num `json:"pending-bytes"`
			RemovedBytes num `json:"removed-bytes"`
		}
		if err := c.get(ctx, base+"/gc", &gc); denied(base+"/gc", err) != nil {
			return inv, err
		}
		d.PendingBytes, d.RemovedBytes = int64(gc.PendingBytes), int64(gc.RemovedBytes)
		namespaces := []string{""}
		var ns []struct {
			NS string `json:"ns"`
		}
		if err := c.get(ctx, base+"/namespace", &ns); err == nil {
			namespaces = namespaces[:0]
			for _, n := range ns {
				namespaces = append(namespaces, n.NS)
			}
			if len(namespaces) > 50 {
				namespaces = namespaces[:50]
			}
		} else if denied(base+"/namespace", err) != nil {
			return inv, err
		}
		for _, n := range namespaces {
			space, err := c.namespace(ctx, base, n)
			if err != nil {
				if denied(base+"/snapshots", err) != nil {
					return inv, err
				}
				continue
			}
			d.Namespaces = append(d.Namespaces, space)
		}
		inv.Datastores = append(inv.Datastores, d)
	}
	for _, kind := range []string{"verify", "prune", "sync"} {
		var jobs []struct {
			ID        string `json:"id"`
			Store     string `json:"store"`
			Schedule  string `json:"schedule"`
			Remote    string `json:"remote"`
			LastState string `json:"last-run-state"`
			LastRun   num    `json:"last-run-endtime"`
			NextRun   num    `json:"next-run"`
		}
		if err := c.get(ctx, "/admin/"+kind, &jobs); err != nil {
			if denied("/admin/"+kind, err) != nil {
				return inv, err
			}
			continue
		}
		for _, j := range jobs {
			inv.Jobs = append(inv.Jobs, Job{Kind: kind, ID: j.ID, Store: j.Store, Schedule: j.Schedule, Remote: j.Remote, LastState: j.LastState, LastRun: epoch(j.LastRun), NextRun: epoch(j.NextRun)})
		}
	}
	return inv, nil
}

// namespace summarizes a namespace's groups from its snapshot list.
func (c *client) namespace(ctx context.Context, base, ns string) (Namespace, error) {
	out := Namespace{Name: ns, Groups: []Group{}}
	q := ""
	if ns != "" {
		q = "?ns=" + url.QueryEscape(ns)
	}
	var snaps []struct {
		Type         string `json:"backup-type"`
		ID           string `json:"backup-id"`
		Time         num    `json:"backup-time"`
		Owner        string `json:"owner"`
		Size         num    `json:"size"`
		Protected    bool   `json:"protected"`
		Verification *struct {
			State string `json:"state"`
		} `json:"verification"`
	}
	if err := c.get(ctx, base+"/snapshots"+q, &snaps); err != nil {
		return out, err
	}
	groups := map[string]*Group{}
	for _, s := range snaps {
		key := s.Type + "/" + s.ID
		g := groups[key]
		if g == nil {
			g = &Group{Type: s.Type, ID: s.ID, Owner: s.Owner}
			groups[key] = g
		}
		g.Count++
		g.Size += int64(s.Size)
		if t := epoch(s.Time); t != nil && (g.LastBackup == nil || t.After(*g.LastBackup)) {
			g.LastBackup = t
		}
		switch {
		case s.Verification == nil:
			g.Unverified++
		case s.Verification.State == "ok":
			g.Verified++
		default:
			g.Failed++
		}
		if s.Protected {
			g.Protected++
		}
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		if out.Groups[i].Type != out.Groups[j].Type {
			return out.Groups[i].Type < out.Groups[j].Type
		}
		return out.Groups[i].ID < out.Groups[j].ID
	})
	return out, nil
}

func (m *Module) discover(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	inv, err := c.discover(ctx)
	if err != nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE pbs_servers SET last_error=$2 WHERE id::text=$1`, r.PathValue("id"), err.Error())
		platform.Error(w, 502, err.Error())
		return
	}
	raw, _ := json.Marshal(inv)
	if _, err := m.DB.Exec(r.Context(), `UPDATE pbs_servers SET inventory=$2,discovered_at=now(),last_error='' WHERE id::text=$1`, r.PathValue("id"), raw); err != nil {
		platform.Error(w, 500, "Could not save the inventory")
		return
	}
	platform.JSON(w, 200, inv)
}

func (m *Module) inventory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var raw []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT inventory FROM pbs_servers WHERE id::text=$1`, r.PathValue("id")).Scan(&raw); err != nil {
		platform.Error(w, 404, "Backup server not found")
		return
	}
	if raw == nil {
		platform.Error(w, 404, "Not discovered yet")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}
