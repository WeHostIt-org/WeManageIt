package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// schemaSocket stores Docker hosts reached through a read-only socket
// proxy. tls is the sealed JSON of the client certificate, key and CA;
// public is whether the address was public when last saved or tested.
const schemaSocket = `CREATE TABLE uptime_docker_hosts(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,tls text NOT NULL DEFAULT '',
 public boolean NOT NULL DEFAULT false,checked_at timestamptz,check_result jsonb,version integer NOT NULL DEFAULT 1,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());`

// DockerHost is a Docker host outside WeManageIt, read through a socket
// proxy. The certificate, key and CA are write-only: they are never
// returned, an empty value on save keeps the stored one and Clear removes
// the named ones.
type DockerHost struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// URL is tcp://host:port or https://host:port.
	URL            string   `json:"url"`
	Certificate    string   `json:"certificate,omitempty"`
	Key            string   `json:"key,omitempty"`
	CA             string   `json:"ca,omitempty"`
	Clear          []string `json:"clear,omitempty"`
	HasCertificate bool     `json:"hasCertificate"`
	HasKey         bool     `json:"hasKey"`
	HasCA          bool     `json:"hasCa"`
	// Public is true when the address is not private (checked on save and
	// on each test); Plain is true for tcp:// to a public address.
	Public    bool         `json:"public"`
	Plain     bool         `json:"plain"`
	CheckedAt *time.Time   `json:"checkedAt"`
	Check     *DockerCheck `json:"check"`
	// Monitors counts the container monitors reading this host.
	Monitors  int       `json:"monitors"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
}

type dockerTLS struct {
	Certificate string `json:"certificate,omitempty"`
	Key         string `json:"key,omitempty"`
	CA          string `json:"ca,omitempty"`
}

func (m *Module) registerDockerHosts(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/uptime/docker-hosts", m.dockerHosts)
	mux.HandleFunc("POST /api/uptime/docker-hosts", m.saveDockerHost)
	mux.HandleFunc("PUT /api/uptime/docker-hosts/{id}", m.saveDockerHost)
	mux.HandleFunc("DELETE /api/uptime/docker-hosts/{id}", m.removeDockerHost)
	mux.HandleFunc("POST /api/uptime/docker-hosts/{id}/test", m.testDockerHostNow)
	mux.HandleFunc("GET /api/uptime/docker-hosts/{id}/containers", m.dockerHostContainers)
}

const dockerHostColumns = `h.id::text,h.name,h.url,h.tls,h.public,h.checked_at,h.check_result,h.version,h.created_at,
 (SELECT count(*) FROM uptime_monitors WHERE type='docker' AND resource->>'dockerHostId'=h.id::text)`

func (m *Module) scanDockerHost(row pgx.Row) (DockerHost, dockerTLS, error) {
	var h DockerHost
	var sealed string
	var check []byte
	if err := row.Scan(&h.ID, &h.Name, &h.URL, &sealed, &h.Public, &h.CheckedAt, &check, &h.Version, &h.CreatedAt, &h.Monitors); err != nil {
		return h, dockerTLS{}, err
	}
	var t dockerTLS
	if sealed != "" {
		opened, err := m.Vault.Open(sealed)
		if err != nil {
			return h, t, err
		}
		if err := json.Unmarshal([]byte(opened), &t); err != nil {
			return h, t, err
		}
	}
	h.HasCertificate, h.HasKey, h.HasCA = t.Certificate != "", t.Key != "", t.CA != ""
	h.Plain = h.Public && strings.HasPrefix(h.URL, "tcp://")
	if len(check) > 0 {
		var c DockerCheck
		if json.Unmarshal(check, &c) == nil {
			h.Check = &c
		}
	}
	return h, t, nil
}

func (m *Module) oneDockerHost(ctx context.Context, id string) (DockerHost, dockerTLS, error) {
	if !uuidPattern.MatchString(id) {
		return DockerHost{}, dockerTLS{}, pgx.ErrNoRows
	}
	return m.scanDockerHost(m.DB.QueryRow(ctx, `SELECT `+dockerHostColumns+` FROM uptime_docker_hosts h WHERE h.id=$1`, id))
}

func (m *Module) dockerHosts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+dockerHostColumns+` FROM uptime_docker_hosts h ORDER BY h.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load Docker hosts")
		return
	}
	defer rows.Close()
	out := []DockerHost{}
	for rows.Next() {
		h, _, err := m.scanDockerHost(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load Docker hosts")
			return
		}
		out = append(out, h)
	}
	platform.JSON(w, 200, out)
}

// public says whether a socket-proxy address is public.
func (m *Module) dockerPublic(ctx context.Context, raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	return !privateHost(ctx, u.Hostname(), nil)
}

func (m *Module) saveDockerHost(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DockerHost
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.URL = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		platform.Error(w, 400, "Name the host in up to 80 characters")
		return
	}
	if _, err := parseDockerURL(in.URL); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.URL = strings.TrimSuffix(in.URL, "/")
	if len(in.Certificate) > 64<<10 || len(in.Key) > 64<<10 || len(in.CA) > 256<<10 {
		platform.Error(w, 400, "The certificates are too long")
		return
	}
	for _, c := range in.Clear {
		if c != "certificate" && c != "key" && c != "ca" {
			platform.Error(w, 400, "clear names certificate, key or ca")
			return
		}
	}
	ctx := r.Context()
	id := r.PathValue("id")
	creating := id == ""
	var stored dockerTLS
	var before *DockerHost
	if !creating {
		h, t, err := m.oneDockerHost(ctx, id)
		if err != nil {
			platform.Error(w, 404, "Docker host not found")
			return
		}
		before, stored = &h, t
	}
	keep := func(given, old, name string) string {
		if strings.TrimSpace(given) != "" {
			return strings.TrimSpace(given) + "\n"
		}
		for _, c := range in.Clear {
			if c == name {
				return ""
			}
		}
		return old
	}
	t := dockerTLS{Certificate: keep(in.Certificate, stored.Certificate, "certificate"), Key: keep(in.Key, stored.Key, "key"), CA: keep(in.CA, stored.CA, "ca")}
	if (t.Certificate == "") != (t.Key == "") {
		platform.Error(w, 400, "Give the client certificate and its key together")
		return
	}
	// Building a client checks the address with the certificates.
	if _, err := newDockerClient(dockerConn{URL: in.URL, Certificate: t.Certificate, Key: t.Key, CA: t.CA}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sealed := ""
	if t != (dockerTLS{}) {
		b, _ := json.Marshal(t)
		sealed = m.Vault.Seal(string(b))
	}
	public := m.dockerPublic(ctx, in.URL)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Docker host")
		return
	}
	defer tx.Rollback(ctx)
	if creating {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO uptime_docker_hosts(id,name,url,tls,public,created_by) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid)`,
			id, in.Name, in.URL, sealed, public, platform.CurrentUser(r).ID)
	} else {
		var tag interface{ RowsAffected() int64 }
		// A new address makes the last test meaningless.
		tag, err = tx.Exec(ctx, `UPDATE uptime_docker_hosts SET name=$2,url=$3,tls=$4,public=$5,version=version+1,updated_at=now(),
 checked_at=CASE WHEN url=$3 THEN checked_at END,check_result=CASE WHEN url=$3 THEN check_result END WHERE id=$1 AND version=$6`,
			id, in.Name, in.URL, sealed, public, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This Docker host changed or was deleted since you opened it; reload and try again")
			return
		}
	}
	after := DockerHost{ID: id, Name: in.Name, URL: in.URL, Public: public, HasCertificate: t.Certificate != "", HasKey: t.Key != "", HasCA: t.CA != "",
		Plain: public && strings.HasPrefix(in.URL, "tcp://")}
	var auditBefore any
	if before != nil {
		b := *before
		b.Check = nil
		auditBefore = b
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.docker-host.save", "uptime-docker-host:"+id, "success", auditBefore, after)
	}
	if err != nil {
		if strings.Contains(err.Error(), "uptime_docker_hosts_name_key") {
			platform.Error(w, 409, "A Docker host with that name exists")
			return
		}
		platform.Error(w, 500, "Could not save the Docker host")
		return
	}
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the Docker host")
		return
	}
	for _, mid := range m.dockerHostMonitors(ctx, id) {
		m.sched.reload(mid)
	}
	h, _, err := m.oneDockerHost(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Docker host")
		return
	}
	platform.JSON(w, 200, h)
}

func (m *Module) dockerHostMonitors(ctx context.Context, id string) []string {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM uptime_monitors WHERE type='docker' AND resource->>'dockerHostId'=$1`, id)
	if err != nil {
		return nil
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	return ids
}

func (m *Module) removeDockerHost(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	h, _, err := m.oneDockerHost(ctx, id)
	if err != nil {
		platform.Error(w, 404, "Docker host not found")
		return
	}
	if h.Monitors > 0 {
		platform.Error(w, 409, "Monitors still read this host; delete them or move them to another host first")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not delete the Docker host")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM uptime_docker_hosts WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM uptime_monitors WHERE type='docker' AND resource->>'dockerHostId'=$1::text)`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Monitors still read this host; delete them or move them to another host first")
		return
	}
	h.Check = nil
	if platform.AuditTx(ctx, tx, r, "uptime.docker-host.delete", "uptime-docker-host:"+id, "success", h, nil) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not delete the Docker host")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// testDockerHostNow runs Test connection and stores the result.
func (m *Module) testDockerHostNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	h, t, err := m.oneDockerHost(ctx, id)
	if err != nil {
		platform.Error(w, 404, "Docker host not found")
		return
	}
	public := m.dockerPublic(ctx, h.URL)
	check := testDockerHost(ctx, dockerConn{URL: h.URL, Certificate: t.Certificate, Key: t.Key, CA: t.CA}, public)
	b, _ := json.Marshal(check)
	now := m.now()
	if _, err := m.DB.Exec(ctx, `UPDATE uptime_docker_hosts SET checked_at=$2,check_result=$3,public=$4 WHERE id=$1`, id, now, b, public); err != nil {
		platform.Error(w, 500, "Could not store the result")
		return
	}
	outcome := "success"
	if !check.OK {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "uptime.docker-host.test", "uptime-docker-host:"+id, outcome)
	platform.JSON(w, 200, check)
}

// dockerHostContainers lists a host's containers for the monitor picker.
func (m *Module) dockerHostContainers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	c, err := m.dockerClientFor(ctx, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Docker host not found")
		return
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	list, err := c.containers(ctx)
	if err != nil {
		platform.Error(w, 502, "Could not list containers: "+err.Error())
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) dockerClientFor(ctx context.Context, id string) (*dockerClient, error) {
	h, t, err := m.oneDockerHost(ctx, id)
	if err != nil {
		return nil, err
	}
	return newDockerClient(dockerConn{URL: h.URL, Certificate: t.Certificate, Key: t.Key, CA: t.CA})
}

// dockerHostContainer is a container monitor's engine on a socket-proxy
// host: the allowlisted inspect.
func (m *Module) dockerHostContainer(ctx context.Context, hostID, name string) (probe.ContainerState, error) {
	c, err := m.dockerClientFor(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return probe.ContainerState{}, errors.New("the Docker host no longer exists")
	}
	if err != nil {
		return probe.ContainerState{}, err
	}
	return c.inspect(ctx, name)
}

// DockerHostPath is how Core reaches one socket-proxy host, for the
// encryption report.
type DockerHostPath struct {
	Name string
	// Scheme is tcp or https.
	Scheme            string
	Public            bool
	ClientCertificate bool
}

// DockerHostPaths lists every socket-proxy host's transport.
func (m *Module) DockerHostPaths(ctx context.Context) ([]DockerHostPath, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+dockerHostColumns+` FROM uptime_docker_hosts h ORDER BY h.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DockerHostPath
	for rows.Next() {
		h, t, err := m.scanDockerHost(rows)
		if err != nil {
			return nil, err
		}
		scheme, _, _ := strings.Cut(h.URL, "://")
		out = append(out, DockerHostPath{Name: h.Name, Scheme: scheme, Public: h.Public, ClientCertificate: t.Certificate != ""})
	}
	return out, rows.Err()
}
