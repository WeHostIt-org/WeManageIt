// Package stepca manages the step-ca Core add-on: it initialises the
// installed authority with Core's own provisioners, issues agent
// certificates through it (agents.Issuer), keeps Servers' SSH host
// certificates and signs the short-lived user certificates of Terminals ›
// SSH Login. See docs/design/step-ca.md.
package stepca

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/addons"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/platform"
	ca "wemanageit/internal/stepca"
)

const schema = `
CREATE TABLE IF NOT EXISTS stepca_state(id boolean PRIMARY KEY DEFAULT true CHECK(id),
 installation text NOT NULL, environment_id text NOT NULL, project text NOT NULL,
 access text NOT NULL DEFAULT 'direct' CHECK(access IN ('direct','agent')), address text NOT NULL DEFAULT '',
 agents_key text NOT NULL, ssh_key text NOT NULL,
 root_pem text NOT NULL, intermediate_pem text NOT NULL, ssh_user_ca text NOT NULL DEFAULT '', ssh_host_ca text NOT NULL DEFAULT '',
 agent_lifetime_days integer NOT NULL DEFAULT 30 CHECK(agent_lifetime_days BETWEEN 14 AND 30),
 use_agents boolean NOT NULL DEFAULT false, use_ssh boolean NOT NULL DEFAULT false,
 initialized_by text NOT NULL, initialized_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 checked_at timestamptz, healthy_at timestamptz, last_error text NOT NULL DEFAULT '');
-- Revocations to report to step-ca (Servers revoked or removed).
CREATE TABLE IF NOT EXISTS stepca_revocations(serial text PRIMARY KEY, queued_at timestamptz NOT NULL DEFAULT now(),
 reported_at timestamptz, attempts integer NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '');
-- Servers set up for SSH certificates.
CREATE TABLE IF NOT EXISTS ssh_hosts(environment_id text PRIMARY KEY, state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','ready','failed','removed')),
 host_key text NOT NULL DEFAULT '', port integer NOT NULL DEFAULT 22, principals text[] NOT NULL DEFAULT '{}',
 cert_serial text NOT NULL DEFAULT '', cert_expires timestamptz, logins text[] NOT NULL DEFAULT '{}',
 require_ssh boolean NOT NULL DEFAULT false, last_error text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
-- Who may log in as which Unix user (Settings › Terminals › SSH Logins).
CREATE TABLE IF NOT EXISTS ssh_login_rules(id uuid PRIMARY KEY, subject_kind text NOT NULL CHECK(subject_kind IN ('user','group','role')),
 subject text NOT NULL, subject_name text NOT NULL DEFAULT '', logins text[] NOT NULL, server_tags text[] NOT NULL DEFAULT '{}',
 step_up boolean NOT NULL DEFAULT false, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
`

// Purposes the provisioner keys are sealed for.
const (
	agentsKeyPurpose = "stepca.agents-provisioner"
	sshKeyPurpose    = "stepca.ssh-provisioner"
	stateRow         = "stepca_state"
	// Addon is the catalog ID; service is its Compose service.
	Addon   = "step-ca"
	service = "step-ca"
	// uid and gid of the step user in the image.
	stepUID = 1000
)

// Files reads and writes files in the add-on's container through the
// Docker API (containers.Module), which reaches the Server through its
// agent.
type Files interface {
	ServiceContainer(ctx context.Context, environmentID, project, service string) (string, error)
	ReadFile(ctx context.Context, environmentID, container, name string) ([]byte, error)
	WriteFile(ctx context.Context, environmentID, container, name string, data []byte, uid, gid int, mode int64) error
	Restart(ctx context.Context, environmentID, container string) error
}

// Module is the step-ca add-on's manager.
type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Agents *agents.Module
	// Deployments lists the add-on's installations (addons.Module).
	Deployments func(ctx context.Context, addon string) ([]addons.Deployment, error)
	Files       Files
	// Tunnel reaches a loopback port on a Server through its agent.
	Tunnel func(ctx context.Context, agentID string, port int) (net.Conn, error)
	// StepUp asks for a recent sign-in before trust changes.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Raise and Resolve open and close Core alerts (instance health).
	Raise   func(ctx context.Context, key, level, title, message string) error
	Resolve func(ctx context.Context, key, message string) error
	// Instance names this WeManageIt in certificate URIs.
	Instance string
	// Retry is the pause between attempts at a failing step-ca request;
	// tests shorten it.
	Retry time.Duration

	mu     sync.Mutex
	client *ca.Client
	// clientFor is the state the cached client was made for.
	clientFor string
	kick      chan struct{}
	// down is when step-ca started failing for this Core.
	down time.Time
}

// New creates the add-on's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.stepca.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Retry: 3 * time.Second, kick: make(chan struct{}, 1)}, nil
}

// Register adds the add-on's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/addons/step-ca/status", m.getStatus)
	mux.HandleFunc("POST /api/addons/step-ca/initialise", m.initialise)
	mux.HandleFunc("PUT /api/addons/step-ca/settings", m.putSettings)
	mux.HandleFunc("POST /api/addons/step-ca/intermediate", m.trustIntermediate)
	mux.HandleFunc("GET /api/servers/{id}/ssh", m.getHost)
	mux.HandleFunc("POST /api/servers/{id}/ssh", m.setUpHost)
	mux.HandleFunc("PUT /api/servers/{id}/ssh", m.putHost)
	mux.HandleFunc("DELETE /api/servers/{id}/ssh", m.removeHost)
	mux.HandleFunc("GET /api/ssh-logins", m.listRules)
	mux.HandleFunc("POST /api/ssh-logins", m.saveRule)
	mux.HandleFunc("PUT /api/ssh-logins/{id}", m.saveRule)
	mux.HandleFunc("DELETE /api/ssh-logins/{id}", m.deleteRule)
	mux.HandleFunc("GET /api/ssh-logins/mine", m.myLogins)
}

// state is the stored add-on state.
type state struct {
	Installation, EnvironmentID, Project, Access, Address string
	agentsKey, sshKey                                     string
	RootPEM, IntermediatePEM, SSHUserCA, SSHHostCA        string
	AgentLifetimeDays                                     int
	UseAgents, UseSSH                                     bool
	InitializedBy                                         string
	InitializedAt                                         time.Time
	UpdatedBy                                             string
	UpdatedAt                                             time.Time
	CheckedAt, HealthyAt                                  *time.Time
	LastError                                             string
}

var errNotInitialised = errors.New("step-ca is not initialised: open Core Add-ons › step-ca and choose Initialise")

func (m *Module) load(ctx context.Context) (state, error) {
	var s state
	err := m.DB.QueryRow(ctx, `SELECT installation,environment_id,project,access,address,agents_key,ssh_key,root_pem,intermediate_pem,ssh_user_ca,ssh_host_ca,
 agent_lifetime_days,use_agents,use_ssh,initialized_by,initialized_at,updated_by,updated_at,checked_at,healthy_at,last_error FROM stepca_state WHERE id`).Scan(
		&s.Installation, &s.EnvironmentID, &s.Project, &s.Access, &s.Address, &s.agentsKey, &s.sshKey, &s.RootPEM, &s.IntermediatePEM, &s.SSHUserCA, &s.SSHHostCA,
		&s.AgentLifetimeDays, &s.UseAgents, &s.UseSSH, &s.InitializedBy, &s.InitializedAt, &s.UpdatedBy, &s.UpdatedAt, &s.CheckedAt, &s.HealthyAt, &s.LastError)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errNotInitialised
	}
	return s, err
}

func (m *Module) provisioner(name, purpose, sealed string) (ca.Provisioner, error) {
	raw, _, err := m.Vault.OpenFor(purpose, stateRow, sealed)
	if err != nil {
		return ca.Provisioner{}, err
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return ca.Provisioner{}, errors.New("invalid step-ca provisioner key")
	}
	return ca.Provisioner{Name: name, Key: ed25519.PrivateKey(key)}, nil
}

func (m *Module) agentsProvisioner(s state) (ca.Provisioner, error) {
	return m.provisioner(ca.AgentsProvisioner, agentsKeyPurpose, s.agentsKey)
}

func (m *Module) sshProvisioner(s state) (ca.Provisioner, error) {
	return m.provisioner(ca.SSHProvisioner, sshKeyPurpose, s.sshKey)
}

// target is where Core reaches step-ca for s: its address (host:port),
// the agent to tunnel through (access "agent"), and the port there.
func (m *Module) target(ctx context.Context, s state) (address, agent string, port int, err error) {
	var d *addons.Deployment
	if m.Deployments != nil {
		list, e := m.Deployments(ctx, Addon)
		if e != nil {
			return "", "", 0, e
		}
		for i := range list {
			if list[i].ID == s.Installation {
				d = &list[i]
			}
		}
	}
	if d == nil {
		return "", "", 0, errors.New("The step-ca installation Core was initialised with is no longer installed")
	}
	port, _ = strconv.Atoi(d.Values["PORT"])
	if port == 0 {
		port = 9000
	}
	if s.Access == "agent" {
		id, ok := strings.CutPrefix(d.Endpoint, "agent://")
		if !ok {
			return "", "", 0, errors.New("Reaching step-ca through the Server's agent needs an agent-managed Server")
		}
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), id, port, nil
	}
	host := s.Address
	if host == "" {
		host = d.Values["ADDRESS"]
	}
	if host == "" {
		return "", "", 0, errors.New("step-ca has no address")
	}
	if _, _, e := net.SplitHostPort(host); e != nil {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return host, "", port, nil
}

// clientFor returns a client for the current state, made once per state.
func (m *Module) clientOf(ctx context.Context, s state) (*ca.Client, error) {
	address, agent, port, err := m.target(ctx, s)
	if err != nil {
		return nil, err
	}
	key := s.Installation + "|" + s.Access + "|" + address + "|" + agent + "|" + s.RootPEM
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client != nil && m.clientFor == key {
		return m.client, nil
	}
	var dial func(ctx context.Context, network, address string) (net.Conn, error)
	if agent != "" {
		if m.Tunnel == nil {
			return nil, errors.New("Tunnels through agents are unavailable")
		}
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) { return m.Tunnel(ctx, agent, port) }
	}
	u := url.URL{Scheme: "https", Host: address}
	c, err := ca.New(u.String(), ca.DNSName, s.RootPEM, dial)
	if err != nil {
		return nil, err
	}
	m.client, m.clientFor = c, key
	return c, nil
}

// client is the client for the stored state.
func (m *Module) current(ctx context.Context) (state, *ca.Client, error) {
	s, err := m.load(ctx)
	if err != nil {
		return s, nil, err
	}
	c, err := m.clientOf(ctx, s)
	return s, c, err
}

// retry runs f up to three times while step-ca is unreachable or failing,
// as when it restarts; a refusal is returned at once.
func (m *Module) retry(ctx context.Context, f func(context.Context) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = f(c)
		cancel()
		if err == nil || !ca.Unavailable(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(m.Retry * time.Duration(attempt+1)):
		}
	}
	return err
}

func (m *Module) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}
