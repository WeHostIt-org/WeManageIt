package environments

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/url"
	"strings"
	"wemanageit/internal/platform"
)

type Environment struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"`
	Tags     []string `json:"tags"`
	HasTLS   bool     `json:"hasTLS"`
}
type TLSCredentials struct {
	CA          string `json:"ca"`
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}
type Input struct {
	Name     string          `json:"name"`
	Endpoint string          `json:"endpoint"`
	Tags     []string        `json:"tags"`
	TLS      *TLSCredentials `json:"tls,omitempty"`
}
type Module struct {
	DB             *pgxpool.Pool
	Vault          *platform.Vault
	AgentTransport http.RoundTripper
	AgentCompose   func(context.Context, string, string, string, string, io.Writer) error
	AgentComposeV2 func(context.Context, string, string, string, string, []byte, io.Writer) error
	AgentHost      func(ctx context.Context, id, action, path string) (*http.Response, error)
	AgentStats     func(ctx context.Context, id string) (*http.Response, error)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments", m.list)
	mux.HandleFunc("POST /api/environments", m.save)
	mux.HandleFunc("PUT /api/environments/{id}", m.save)
	mux.HandleFunc("DELETE /api/environments/{id}", m.remove)
}
func Validate(in Input) error {
	if len(strings.TrimSpace(in.Name)) < 1 || len(in.Name) > 80 {
		return errors.New("Name must contain 1–80 characters")
	}
	u, err := url.Parse(in.Endpoint)
	if err != nil {
		return errors.New("Invalid endpoint")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("Endpoint must not include credentials, a query, or a fragment")
	}
	switch u.Scheme {
	case "unix":
		if u.Host != "" || u.Path != "/var/run/docker.sock" {
			return errors.New("Local socket must be unix:///var/run/docker.sock")
		}
	case "https":
		if u.Hostname() == "" || (u.Path != "" && u.Path != "/") {
			return errors.New("Use an HTTPS hostname and port, without a path")
		}
	default:
		return errors.New("Use unix:///var/run/docker.sock or an HTTPS Docker endpoint")
	}
	if len(in.Tags) > 20 {
		return errors.New("Maximum 20 tags")
	}
	for _, t := range in.Tags {
		if len(t) > 40 {
			return errors.New("Tags must be 40 characters or fewer")
		}
	}
	if in.TLS != nil {
		_, err = TLSConfig(*in.TLS)
		return err
	}
	return nil
}
func TLSConfig(c TLSCredentials) (*tls.Config, error) {
	pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
	if err != nil {
		return nil, errors.New("Invalid client certificate or private key")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(c.CA)) {
		return nil, errors.New("Invalid CA certificate")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{pair}}, nil
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), "SELECT id,name,endpoint,tags,tls_secret<>'' FROM environments ORDER BY name")
	if err != nil {
		platform.Error(w, 500, "Could not load environments")
		return
	}
	defer rows.Close()
	out := []Environment{}
	for rows.Next() {
		var e Environment
		if err = rows.Scan(&e.ID, &e.Name, &e.Endpoint, &e.Tags, &e.HasTLS); err != nil {
			platform.Error(w, 500, "Could not read environment")
			return
		}
		out = append(out, e)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load environments")
		return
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
	if id := r.PathValue("id"); id != "" {
		var endpoint string
		if err := m.DB.QueryRow(r.Context(), "SELECT endpoint FROM environments WHERE id=$1", id).Scan(&endpoint); err != nil {
			platform.Error(w, 404, "Environment not found")
			return
		}
		if strings.HasPrefix(endpoint, "agent://") {
			platform.Error(w, 400, "Manage this environment from Servers")
			return
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := Validate(in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	id := r.PathValue("id")
	secret := ""
	if id != "" {
		if err := m.DB.QueryRow(r.Context(), "SELECT tls_secret FROM environments WHERE id=$1", id).Scan(&secret); err != nil {
			platform.Error(w, 404, "Environment not found")
			return
		}
	} else {
		id = platform.ID()
	}
	if in.TLS != nil {
		b, _ := json.Marshal(in.TLS)
		secret = m.Vault.Seal(string(b))
	}
	if strings.HasPrefix(in.Endpoint, "https:") && secret == "" {
		platform.Error(w, 400, "Remote Docker connections require a CA, client certificate and private key")
		return
	}
	if strings.HasPrefix(in.Endpoint, "unix:") {
		secret = ""
	}
	_, err := m.DB.Exec(r.Context(), "INSERT INTO environments(id,name,endpoint,tags,tls_secret) VALUES($1,$2,$3,$4,$5) ON CONFLICT(id) DO UPDATE SET name=$2,endpoint=$3,tags=$4,tls_secret=$5", id, in.Name, in.Endpoint, in.Tags, secret)
	if err != nil {
		platform.Error(w, 409, "Could not save environment. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "environment.save", id, "success")
	platform.JSON(w, 200, Environment{id, in.Name, in.Endpoint, in.Tags, secret != ""})
}
func (m *Module) Get(ctx context.Context, id string) (Environment, *TLSCredentials, error) {
	var e Environment
	var secret string
	err := m.DB.QueryRow(ctx, "SELECT id,name,endpoint,tags,tls_secret FROM environments WHERE id=$1", id).Scan(&e.ID, &e.Name, &e.Endpoint, &e.Tags, &secret)
	if err != nil {
		return e, nil, err
	}
	if secret == "" {
		return e, nil, nil
	}
	s, err := m.Vault.Open(secret)
	if err != nil {
		return e, nil, err
	}
	var c TLSCredentials
	err = json.Unmarshal([]byte(s), &c)
	return e, &c, err
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), "DELETE FROM environments WHERE id=$1", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 409, "Remove saved stacks and Git deployment targets before removing this environment")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Environment not found")
		return
	}
	platform.Audit(m.DB, r, "environment.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
