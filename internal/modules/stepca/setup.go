package stepca

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/addons"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/platform"
	ca "wemanageit/internal/stepca"
)

// The add-on's password and the provisioner keys never reach the audit
// trail; the recovery kit is only in the Initialise answer.
var _ = platform.AuditSecrets("POST /api/addons/step-ca/initialise", "recoveryKit.*")

// Status is the add-on page's state.
type Status struct {
	// State is not-installed, not-initialised, ready or unreachable.
	State         string               `json:"state"`
	Detail        string               `json:"detail,omitempty"`
	Installations []InstallationChoice `json:"installations"`
	Installation  string               `json:"installation,omitempty"`
	Environment   string               `json:"environment,omitempty"`
	Access        string               `json:"access,omitempty"`
	Address       string               `json:"address,omitempty"`
	Root          *Authority           `json:"root,omitempty"`
	Intermediate  *Authority           `json:"intermediate,omitempty"`
	// NewIntermediate is set when the container holds an intermediate Core
	// does not trust yet (after a rotation in step-ca).
	SSHUserCA         string            `json:"sshUserCa,omitempty"`
	SSHHostCA         string            `json:"sshHostCa,omitempty"`
	UseAgents         bool              `json:"useAgents"`
	UseSSH            bool              `json:"useSsh"`
	AgentLifetimeDays int               `json:"agentLifetimeDays"`
	CheckedAt         *time.Time        `json:"checkedAt,omitempty"`
	HealthyAt         *time.Time        `json:"healthyAt,omitempty"`
	Migration         *agents.Migration `json:"migration,omitempty"`
	// IssuerReady is false while some live Core has not loaded step-ca's
	// anchors, so Servers still get built-in certificates.
	IssuerReady   bool       `json:"issuerReady"`
	BuiltInActive bool       `json:"builtInActive"`
	SSHHosts      int        `json:"sshHosts"`
	SSHFailed     int        `json:"sshFailed"`
	Revocations   int        `json:"pendingRevocations"`
	InitializedBy string     `json:"initializedBy,omitempty"`
	InitializedAt *time.Time `json:"initializedAt,omitempty"`
	UpdatedBy     string     `json:"updatedBy,omitempty"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
}

// InstallationChoice is an installed step-ca Core can be initialised with.
type InstallationChoice struct {
	ID          string `json:"id"`
	Environment string `json:"environment"`
	Status      string `json:"status"`
	Address     string `json:"address"`
}

// Authority describes a CA certificate.
type Authority struct {
	Subject     string    `json:"subject"`
	Fingerprint string    `json:"fingerprint"`
	NotAfter    time.Time `json:"notAfter"`
}

func describe(data string) *Authority {
	certs, err := ca.ParseCertificates(data)
	if err != nil || len(certs) == 0 {
		return nil
	}
	return &Authority{Subject: certs[0].Subject.CommonName, Fingerprint: ca.Fingerprint(certs[0]), NotAfter: certs[0].NotAfter}
}

// Status reads the add-on's state and, when initialised, checks that
// step-ca answers.
func (m *Module) Status(ctx context.Context) (Status, error) {
	out := Status{Installations: []InstallationChoice{}}
	var list []addons.Deployment
	if m.Deployments != nil {
		var err error
		if list, err = m.Deployments(ctx, Addon); err != nil {
			return out, err
		}
	}
	for _, d := range list {
		out.Installations = append(out.Installations, InstallationChoice{ID: d.ID, Environment: d.Environment, Status: d.Status, Address: d.Values["ADDRESS"]})
	}
	s, err := m.load(ctx)
	if errors.Is(err, errNotInitialised) {
		out.State = "not-initialised"
		if len(list) == 0 {
			out.State = "not-installed"
		}
		out.BuiltInActive = m.Agents == nil || m.Agents.BuiltInActive()
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Installation, out.Access, out.Address = s.Installation, s.Access, s.Address
	for _, d := range list {
		if d.ID == s.Installation {
			out.Environment = d.Environment
			if out.Address == "" {
				out.Address = d.Values["ADDRESS"]
			}
		}
	}
	out.Root, out.Intermediate = describe(s.RootPEM), describe(s.IntermediatePEM)
	out.SSHUserCA, out.SSHHostCA = s.SSHUserCA, s.SSHHostCA
	out.UseAgents, out.UseSSH, out.AgentLifetimeDays = s.UseAgents, s.UseSSH, s.AgentLifetimeDays
	out.InitializedBy, out.InitializedAt, out.UpdatedBy, out.UpdatedAt = s.InitializedBy, &s.InitializedAt, s.UpdatedBy, &s.UpdatedAt
	out.State = "ready"
	if err = m.check(ctx, s); err != nil {
		out.State, out.Detail = "unreachable", err.Error()
	}
	if s, err = m.load(ctx); err == nil {
		out.CheckedAt, out.HealthyAt = s.CheckedAt, s.HealthyAt
	}
	if m.Agents != nil {
		if mig, err := m.Agents.MigrationStatus(ctx); err == nil {
			out.Migration = &mig
		}
		out.BuiltInActive = m.Agents.BuiltInActive()
		out.IssuerReady = m.Agents.AnchorsReady(ctx)
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='ready'),count(*) FILTER (WHERE state='failed') FROM ssh_hosts`).Scan(&out.SSHHosts, &out.SSHFailed)
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM stepca_revocations WHERE reported_at IS NULL`).Scan(&out.Revocations)
	return out, nil
}

// check asks step-ca for its health and records the answer.
func (m *Module) check(ctx context.Context, s state) error {
	c, err := m.clientOf(ctx, s)
	if err == nil {
		hc, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = c.Health(hc)
		cancel()
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	_, _ = m.DB.Exec(ctx, `UPDATE stepca_state SET checked_at=now(),healthy_at=CASE WHEN $1='' THEN now() ELSE healthy_at END,last_error=$1`, message)
	return err
}

func (m *Module) getStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Status(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load step-ca")
		return
	}
	platform.JSON(w, 200, s)
}

// RecoveryKit is shown once, when an installation is first initialised.
type RecoveryKit struct {
	// Password protects the authority's keys in the add-on's volume; with a
	// backup of the volume it restores the authority.
	Password        string `json:"password"`
	RootFingerprint string `json:"rootFingerprint"`
	SSHUserCA       string `json:"sshUserCa"`
	SSHHostCA       string `json:"sshHostCa"`
}

type initInput struct {
	Installation string `json:"installation"`
}

func (m *Module) initialise(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Initialising step-ca is unavailable")
		}
		return
	}
	var in initInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	kit, warning, err := m.Initialise(ctx, in.Installation, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Audit(m.DB, r, "addon.stepca.init", in.Installation, "failure")
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "addon.stepca.init", in.Installation, "success")
	st, _ := m.Status(r.Context())
	platform.JSON(w, 200, map[string]any{"status": st, "recoveryKit": kit, "warning": warning})
}

// Initialise configures an installation: Core reads the authority's
// certificates from its container, writes ca.json with Core's provisioners
// and restarts it. Done again for the same installation it keeps the
// provisioner keys and returns no recovery kit. A warning means step-ca is
// configured but Core could not reach it yet.
func (m *Module) Initialise(ctx context.Context, installation, actor string) (*RecoveryKit, string, error) {
	if m.Deployments == nil || m.Files == nil {
		return nil, "", errors.New("step-ca setup is unavailable")
	}
	list, err := m.Deployments(ctx, Addon)
	if err != nil {
		return nil, "", err
	}
	var d *addons.Deployment
	for i := range list {
		if installation == "" || list[i].ID == installation {
			d = &list[i]
			break
		}
	}
	if d == nil {
		return nil, "", errors.New("Install the step-ca add-on first")
	}
	if d.Values["PASSWORD"] == "" {
		return nil, "", errors.New("The installation's password could not be read")
	}
	container, err := m.Files.ServiceContainer(ctx, d.EnvironmentID, d.Project, service)
	if err != nil {
		return nil, "", errors.New("step-ca is not running yet: " + err.Error())
	}
	read := func(name string) (string, error) {
		b, err := m.Files.ReadFile(ctx, d.EnvironmentID, container, name)
		return strings.TrimSpace(string(b)), err
	}
	rootPEM, err := read(ca.RootPath)
	if err != nil {
		return nil, "", errors.New("step-ca has not finished its first start: " + err.Error())
	}
	intermediatePEM, err := read(ca.IntermediatePath)
	if err != nil {
		return nil, "", err
	}
	if err = checkChain(rootPEM, intermediatePEM); err != nil {
		return nil, "", err
	}
	userCA, err := read(ca.SSHUserCAPath)
	if err != nil {
		return nil, "", err
	}
	hostCA, err := read(ca.SSHHostCAPath)
	if err != nil {
		return nil, "", err
	}
	for _, k := range []string{userCA, hostCA} {
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k)); err != nil {
			return nil, "", errors.New("step-ca's SSH authority keys could not be read")
		}
	}
	// The same installation keeps its provisioners; another one (as after
	// losing the old) gets new ones.
	old, err := m.load(ctx)
	fresh := err != nil || old.Installation != d.ID
	var agentsP, sshP ca.Provisioner
	lifetime := 30
	if fresh {
		k1, e1 := ca.NewKey()
		k2, e2 := ca.NewKey()
		if e1 != nil || e2 != nil {
			return nil, "", errors.New("Could not create provisioner keys")
		}
		agentsP, sshP = ca.Provisioner{Name: ca.AgentsProvisioner, Key: k1}, ca.Provisioner{Name: ca.SSHProvisioner, Key: k2}
	} else {
		if agentsP, err = m.agentsProvisioner(old); err != nil {
			return nil, "", err
		}
		if sshP, err = m.sshProvisioner(old); err != nil {
			return nil, "", err
		}
		lifetime = old.AgentLifetimeDays
	}
	if err = m.writeConfig(ctx, d, container, agentsP, sshP, lifetime); err != nil {
		return nil, "", err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO stepca_state(installation,environment_id,project,agents_key,ssh_key,root_pem,intermediate_pem,ssh_user_ca,ssh_host_ca,agent_lifetime_days,initialized_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)
 ON CONFLICT (id) DO UPDATE SET installation=excluded.installation,environment_id=excluded.environment_id,project=excluded.project,agents_key=excluded.agents_key,ssh_key=excluded.ssh_key,
 root_pem=excluded.root_pem,intermediate_pem=excluded.intermediate_pem,ssh_user_ca=excluded.ssh_user_ca,ssh_host_ca=excluded.ssh_host_ca,agent_lifetime_days=excluded.agent_lifetime_days,
 initialized_by=CASE WHEN stepca_state.installation=excluded.installation THEN stepca_state.initialized_by ELSE excluded.initialized_by END,
 initialized_at=CASE WHEN stepca_state.installation=excluded.installation THEN stepca_state.initialized_at ELSE now() END,
 use_agents=CASE WHEN stepca_state.installation=excluded.installation THEN stepca_state.use_agents ELSE false END,
 use_ssh=CASE WHEN stepca_state.installation=excluded.installation THEN stepca_state.use_ssh ELSE false END,
 updated_by=excluded.updated_by,updated_at=now()`,
		d.ID, d.EnvironmentID, d.Project, m.Vault.SealFor(agentsKeyPurpose, stateRow, base64.StdEncoding.EncodeToString(agentsP.Key)),
		m.Vault.SealFor(sshKeyPurpose, stateRow, base64.StdEncoding.EncodeToString(sshP.Key)), rootPEM, intermediatePEM, userCA, hostCA, lifetime, actor)
	if err != nil {
		return nil, "", err
	}
	warning := m.awaitHealthy(ctx)
	var kit *RecoveryKit
	if fresh {
		root, _ := ca.ParseCertificates(rootPEM)
		kit = &RecoveryKit{Password: d.Values["PASSWORD"], RootFingerprint: ca.Fingerprint(root[0]), SSHUserCA: userCA, SSHHostCA: hostCA}
	}
	return kit, warning, nil
}

// checkChain checks that the root is a self-signed CA and the
// intermediate a CA it signed.
func checkChain(rootPEM, intermediatePEM string) error {
	roots, err := ca.ParseCertificates(rootPEM)
	if err != nil || len(roots) != 1 || !roots[0].IsCA || roots[0].CheckSignatureFrom(roots[0]) != nil {
		return errors.New("step-ca's root certificate is not a self-signed authority")
	}
	inter, err := ca.ParseCertificates(intermediatePEM)
	if err != nil || len(inter) == 0 || !inter[0].IsCA || inter[0].CheckSignatureFrom(roots[0]) != nil {
		return errors.New("step-ca's intermediate certificate is not signed by its root")
	}
	return nil
}

// writeConfig writes ca.json into the container and restarts it.
func (m *Module) writeConfig(ctx context.Context, d *addons.Deployment, container string, agentsP, sshP ca.Provisioner, lifetimeDays int) error {
	names := []string{ca.DNSName}
	if a := strings.TrimSpace(d.Values["ADDRESS"]); a != "" && a != ca.DNSName {
		names = append(names, a)
	}
	cfg, err := ca.Render(ca.Config{DNSNames: names, Agents: agentsP, SSH: sshP, AgentLifetime: time.Duration(lifetimeDays) * 24 * time.Hour})
	if err != nil {
		return err
	}
	if err = m.Files.WriteFile(ctx, d.EnvironmentID, container, ca.ConfigPath, cfg, stepUID, stepUID, 0o600); err != nil {
		return err
	}
	return m.Files.Restart(ctx, d.EnvironmentID, container)
}

// awaitHealthy waits up to a minute for step-ca to answer after a restart;
// the result is a warning, or "".
func (m *Module) awaitHealthy(ctx context.Context) string {
	s, err := m.load(ctx)
	if err != nil {
		return err.Error()
	}
	deadline := time.Now().Add(time.Minute)
	for {
		err = m.check(ctx, s)
		if err == nil {
			return ""
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return "step-ca is configured, but Core could not reach it yet: " + err.Error()
		}
		select {
		case <-ctx.Done():
		case <-time.After(m.Retry):
		}
	}
}

// Settings are the Use For switches and how Core reaches step-ca.
type Settings struct {
	UseAgents         bool   `json:"useAgents"`
	UseSSH            bool   `json:"useSsh"`
	AgentLifetimeDays int    `json:"agentLifetimeDays"`
	Access            string `json:"access"`
	Address           string `json:"address"`
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Changing step-ca is unavailable")
		}
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := m.Configure(ctx, in, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "addon.stepca.configure", "step-ca", "success")
	st, _ := m.Status(r.Context())
	platform.JSON(w, 200, st)
}

// Configure applies Settings. Turning Agent Certificates on first makes
// step-ca's root and intermediate trusted; Servers move to step-ca only
// once every live Core has loaded them.
func (m *Module) Configure(ctx context.Context, in Settings, actor string) error {
	s, err := m.load(ctx)
	if err != nil {
		return err
	}
	in.Address = strings.TrimSpace(in.Address)
	switch {
	case in.AgentLifetimeDays < 14 || in.AgentLifetimeDays > 30:
		return errors.New("Agent certificates last 14 to 30 days")
	case in.Access != "direct" && in.Access != "agent":
		return errors.New("Reach step-ca directly or through the Server's agent")
	case len(in.Address) > 253 || strings.ContainsAny(in.Address, "/ @"):
		return errors.New("Enter a host name or address, with an optional port")
	}
	if in.UseAgents && !s.UseAgents && m.Agents != nil {
		if err = m.Agents.AddAnchors(ctx, "step-ca", s.RootPEM, s.IntermediatePEM, actor); err != nil {
			return err
		}
	}
	if in.AgentLifetimeDays != s.AgentLifetimeDays {
		if err = m.reconfigure(ctx, s, in.AgentLifetimeDays); err != nil {
			return err
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE stepca_state SET use_agents=$1,use_ssh=$2,agent_lifetime_days=$3,access=$4,address=$5,updated_by=$6,updated_at=now()`,
		in.UseAgents, in.UseSSH, in.AgentLifetimeDays, in.Access, in.Address, actor)
	return err
}

// reconfigure writes ca.json again with another agent lifetime.
func (m *Module) reconfigure(ctx context.Context, s state, lifetimeDays int) error {
	if m.Files == nil || m.Deployments == nil {
		return errors.New("step-ca setup is unavailable")
	}
	list, err := m.Deployments(ctx, Addon)
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID != s.Installation {
			continue
		}
		container, err := m.Files.ServiceContainer(ctx, list[i].EnvironmentID, list[i].Project, service)
		if err != nil {
			return err
		}
		agentsP, err := m.agentsProvisioner(s)
		if err != nil {
			return err
		}
		sshP, err := m.sshProvisioner(s)
		if err != nil {
			return err
		}
		return m.writeConfig(ctx, &list[i], container, agentsP, sshP, lifetimeDays)
	}
	return errors.New("The step-ca installation Core was initialised with is no longer installed")
}

// trustIntermediate reads the container's intermediate again (after it was
// rotated in step-ca) and trusts it alongside the old one.
func (m *Module) trustIntermediate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Changing step-ca is unavailable")
		}
		return
	}
	s, err := m.load(r.Context())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	container, err := m.Files.ServiceContainer(r.Context(), s.EnvironmentID, s.Project, service)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	b, err := m.Files.ReadFile(r.Context(), s.EnvironmentID, container, ca.IntermediatePath)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	intermediate := strings.TrimSpace(string(b))
	if err = checkChain(s.RootPEM, intermediate); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Agents != nil {
		if err = m.Agents.AddAnchors(r.Context(), "step-ca", "", intermediate, platform.CurrentUser(r).Username); err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
	}
	if _, err = m.DB.Exec(r.Context(), `UPDATE stepca_state SET intermediate_pem=$1,updated_by=$2,updated_at=now()`, intermediate, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save step-ca")
		return
	}
	platform.Audit(m.DB, r, "agent.trust.anchor.add", "step-ca-intermediate", "success")
	st, _ := m.Status(r.Context())
	platform.JSON(w, 200, st)
}
