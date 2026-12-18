package stepca

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	ca "wemanageit/internal/stepca"
)

// loginPattern is a Unix login a rule may name.
var loginPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// Host is a Server's SSH certificate state.
type Host struct {
	EnvironmentID string     `json:"environmentId"`
	State         string     `json:"state"`
	Port          int        `json:"port"`
	Principals    []string   `json:"principals"`
	HostKey       string     `json:"hostKey,omitempty"`
	CertExpires   *time.Time `json:"certExpires,omitempty"`
	Logins        []string   `json:"logins"`
	RequireSSH    bool       `json:"requireSsh"`
	LastError     string     `json:"lastError,omitempty"`
	UpdatedBy     string     `json:"updatedBy,omitempty"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
	// Enabled reports step-ca is initialised and used for SSH.
	Enabled bool `json:"enabled"`
}

func (m *Module) host(ctx context.Context, id string) (Host, error) {
	h := Host{EnvironmentID: id, State: "none", Port: 22, Principals: []string{}, Logins: []string{}}
	var updated time.Time
	err := m.DB.QueryRow(ctx, `SELECT state,port,principals,host_key,cert_expires,logins,require_ssh,last_error,updated_by,updated_at FROM ssh_hosts WHERE environment_id=$1`, id).Scan(
		&h.State, &h.Port, &h.Principals, &h.HostKey, &h.CertExpires, &h.Logins, &h.RequireSSH, &h.LastError, &h.UpdatedBy, &updated)
	if err == nil {
		h.UpdatedAt = &updated
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return h, err
	}
	if s, err := m.load(ctx); err == nil {
		h.Enabled = s.UseSSH
	}
	return h, nil
}

// RequireSSH reports whether a Server allows only SSH Login terminals.
func (m *Module) RequireSSH(ctx context.Context, envID string) bool {
	var on bool
	_ = m.DB.QueryRow(ctx, `SELECT require_ssh FROM ssh_hosts WHERE environment_id=$1 AND state<>'removed'`, envID).Scan(&on)
	return on
}

func (m *Module) getHost(w http.ResponseWriter, r *http.Request) {
	h, err := m.host(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load SSH certificates")
		return
	}
	platform.JSON(w, 200, h)
}

func (m *Module) stepUp(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if m.StepUp == nil {
		platform.Error(w, 403, "Changing SSH certificates is unavailable")
		return false
	}
	return m.StepUp(w, r)
}

func (m *Module) setUpHost(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r) {
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	err := m.SetUpHost(ctx, id, platform.CurrentUser(r).Username)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "ssh.host.setup", id, outcome)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	h, _ := m.host(r.Context(), id)
	platform.JSON(w, 200, h)
}

// SetUpHost gives a Server a host certificate and the login rules that
// apply to it. The Server must have run install.sh --ssh-certificates.
func (m *Module) SetUpHost(ctx context.Context, id, actor string) error {
	s, c, err := m.current(ctx)
	if err != nil {
		return err
	}
	if !s.UseSSH {
		return errors.New("Turn on step-ca for SSH Logins first (Core Add-ons › step-ca)")
	}
	if m.Agents == nil {
		return errors.New("Agents are unavailable")
	}
	var name string
	if err = m.DB.QueryRow(ctx, `SELECT e.name FROM environments e JOIN agents a ON a.id=e.id WHERE e.id::text=$1 AND NOT a.revoked`, id).Scan(&name); err != nil {
		return errors.New("SSH Logins need an agent-managed Server")
	}
	st, err := m.Agents.SSHHost(ctx, id, "inspect", nil)
	if err != nil {
		return err
	}
	if !st.SetUp {
		msg := "Run install.sh --ssh-certificates on the Server first"
		if st.Message != "" {
			msg += ": " + st.Message
		}
		return errors.New(msg)
	}
	err = m.install(ctx, s, c, id, name, st, actor)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `INSERT INTO ssh_hosts(environment_id,state,last_error,updated_by) VALUES($1,'failed',$2,$3)
 ON CONFLICT (environment_id) DO UPDATE SET state=CASE WHEN ssh_hosts.state='ready' THEN 'ready' ELSE 'failed' END,last_error=$2,updated_by=$3,updated_at=now()`, id, err.Error(), actor)
	}
	return err
}

// install signs a host certificate for the inspected host key and writes
// it with the user authority and the logins.
func (m *Module) install(ctx context.Context, s state, c *ca.Client, id, name string, st agentprotocol.SSHHostState, actor string) error {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(st.HostKey))
	if err != nil {
		return errors.New("The Server's SSH host key could not be read")
	}
	// Pin the key Core saw first: a different key later is refused.
	var pinned string
	_ = m.DB.QueryRow(ctx, `SELECT host_key FROM ssh_hosts WHERE environment_id=$1 AND state<>'removed'`, id).Scan(&pinned)
	if pinned != "" && pinned != authorized(key) {
		return errors.New("The Server's SSH host key changed since it was set up; remove SSH certificates and set them up again if that was expected")
	}
	principals := hostPrincipals(name, st.Hostname)
	p, err := m.sshProvisioner(s)
	if err != nil {
		return err
	}
	var cert *ssh.Certificate
	if err = m.retry(ctx, func(ctx context.Context) error {
		var err error
		cert, err = c.SignSSH(ctx, p, key, ca.HostCert, principals[0], principals, ca.HostCertLifetime)
		return err
	}); err != nil {
		return err
	}
	logins, err := m.hostLogins(ctx, id)
	if err != nil {
		return err
	}
	if _, err = m.Agents.SSHHost(ctx, id, "install", &agentprotocol.SSHHost{Certificate: authorized(cert), UserCAs: []string{s.SSHUserCA}, Logins: logins, ServerID: id}); err != nil {
		return err
	}
	port := st.Port
	if port == 0 {
		port = 22
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO ssh_hosts(environment_id,state,host_key,port,principals,cert_serial,cert_expires,logins,last_error,updated_by)
 VALUES($1,'ready',$2,$3,$4,$5,$6,$7,'',$8)
 ON CONFLICT (environment_id) DO UPDATE SET state='ready',host_key=$2,port=$3,principals=$4,cert_serial=$5,cert_expires=$6,logins=$7,last_error='',updated_by=$8,updated_at=now()`,
		id, authorized(key), port, principals, fmt.Sprint(cert.Serial), time.Unix(int64(cert.ValidBefore), 0), logins, actor)
	return err
}

func authorized(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// hostPrincipals are the names a host certificate carries: the Server's
// name in WeManageIt first (what Core checks), then its host name.
func hostPrincipals(name, hostname string) []string {
	out := []string{name}
	if hostname != "" && hostname != name {
		out = append(out, hostname)
	}
	return out
}

// hostLogins are the logins any rule allows on a Server.
func (m *Module) hostLogins(ctx context.Context, id string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT unnest(r.logins) FROM ssh_login_rules r, environments e
 WHERE e.id::text=$1 AND (cardinality(r.server_tags)=0 OR r.server_tags && e.tags)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil && loginPattern.MatchString(l) {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out, rows.Err()
}

// renewHosts renews host certificates with a third or less left, and
// rewrites the logins of hosts whose rules changed.
func (m *Module) renewHosts(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT h.environment_id,h.logins FROM ssh_hosts h WHERE h.state='ready'`)
	if err != nil {
		return
	}
	type host struct {
		id     string
		logins []string
	}
	var due []string
	var hosts []host
	for rows.Next() {
		var h host
		if rows.Scan(&h.id, &h.logins) == nil {
			hosts = append(hosts, h)
		}
	}
	rows.Close()
	for _, h := range hosts {
		var renew bool
		_ = m.DB.QueryRow(ctx, `SELECT cert_expires IS NULL OR cert_expires<now()+$2::interval FROM ssh_hosts WHERE environment_id=$1`, h.id, fmt.Sprintf("%d seconds", int(ca.HostCertLifetime.Seconds()/3))).Scan(&renew)
		logins, err := m.hostLogins(ctx, h.id)
		if err != nil {
			continue
		}
		if renew || !slices.Equal(logins, h.logins) {
			due = append(due, h.id)
		}
	}
	failed := 0
	for _, id := range due {
		if err := m.SetUpHost(ctx, id, "Core"); err != nil {
			failed++
			slog.ErrorContext(ctx, "step-ca: renewing an SSH host certificate failed", "server_id", id, "error", err)
		}
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM ssh_hosts WHERE state='ready' AND cert_expires<now()+interval '3 days'`).Scan(&n)
	if n > 0 {
		m.raise(ctx, alertSSHHosts, "warning", fmt.Sprintf("%d Servers' SSH host certificates expire within 3 days", n),
			"Core could not renew them. SSH Logins fall back to the pinned host key until they are renewed.")
	} else if failed == 0 {
		m.resolve(ctx, alertSSHHosts, "SSH host certificates are current")
	}
}

type hostInput struct {
	RequireSSH bool `json:"requireSsh"`
}

func (m *Module) putHost(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r) {
		return
	}
	var in hostInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `UPDATE ssh_hosts SET require_ssh=$2,updated_by=$3,updated_at=now() WHERE environment_id=$1 AND state='ready'`, id, in.RequireSSH, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save SSH certificates")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 400, "Set up SSH certificates on this Server first")
		return
	}
	platform.Audit(m.DB, r, "ssh.host.configure", id, "success")
	h, _ := m.host(r.Context(), id)
	platform.JSON(w, 200, h)
}

func (m *Module) removeHost(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r) {
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	var err error
	if m.Agents == nil {
		err = errors.New("Agents are unavailable")
	} else {
		_, err = m.Agents.SSHHost(ctx, id, "remove", &agentprotocol.SSHHost{})
	}
	if err != nil {
		platform.Audit(m.DB, r, "ssh.host.remove", id, "failure")
		platform.Error(w, 502, err.Error())
		return
	}
	// The row stays, marked removed, as a record of the setup.
	_, _ = m.DB.Exec(r.Context(), `UPDATE ssh_hosts SET state='removed',host_key='',require_ssh=false,logins='{}',last_error='',updated_by=$2,updated_at=now() WHERE environment_id=$1`, id, platform.CurrentUser(r).Username)
	platform.Audit(m.DB, r, "ssh.host.remove", id, "success")
	h, _ := m.host(r.Context(), id)
	platform.JSON(w, 200, h)
}

// Rule maps users, a group or a role to Unix logins on Servers.
type Rule struct {
	ID          string    `json:"id"`
	SubjectKind string    `json:"subjectKind"`
	Subject     string    `json:"subject"`
	SubjectName string    `json:"subjectName"`
	Logins      []string  `json:"logins"`
	ServerTags  []string  `json:"serverTags"`
	StepUp      bool      `json:"stepUp"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (m *Module) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,subject_kind,subject,subject_name,logins,server_tags,step_up,created_by,created_at,updated_at FROM ssh_login_rules ORDER BY subject_kind,lower(subject_name),created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var x Rule
		if err := rows.Scan(&x.ID, &x.SubjectKind, &x.Subject, &x.SubjectName, &x.Logins, &x.ServerTags, &x.StepUp, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.Rules(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load SSH Logins")
		return
	}
	platform.JSON(w, 200, out)
}

// validRule checks and normalises a rule, naming its subject.
func (m *Module) validRule(ctx context.Context, in *Rule) error {
	in.Subject = strings.TrimSpace(in.Subject)
	var logins []string
	for _, l := range in.Logins {
		l = strings.TrimSpace(l)
		if !loginPattern.MatchString(l) {
			return fmt.Errorf("%q is not a Unix login name", l)
		}
		if !slices.Contains(logins, l) {
			logins = append(logins, l)
		}
	}
	if len(logins) == 0 || len(logins) > 32 {
		return errors.New("Choose 1 to 32 logins")
	}
	in.Logins = logins
	var tags []string
	for _, t := range in.ServerTags {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	if tags == nil {
		tags = []string{}
	}
	in.ServerTags = tags
	var err error
	switch in.SubjectKind {
	case "user":
		err = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, in.Subject).Scan(&in.SubjectName)
	case "group":
		err = m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`, in.Subject).Scan(&in.SubjectName)
	case "role":
		if !slices.Contains([]string{"admin", "operator", "viewer"}, in.Subject) {
			err = errors.New("role")
		}
		in.SubjectName = in.Subject
	default:
		return errors.New("A rule applies to a user, a group or a role")
	}
	if err != nil {
		return fmt.Errorf("Choose an existing %s", in.SubjectKind)
	}
	return nil
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r) {
		return
	}
	var in Rule
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.validRule(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	action := "ssh.login.rule.update"
	var err error
	if id == "" {
		id, action = uuid.NewString(), "ssh.login.rule.create"
		_, err = m.DB.Exec(r.Context(), `INSERT INTO ssh_login_rules(id,subject_kind,subject,subject_name,logins,server_tags,step_up,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.SubjectKind, in.Subject, in.SubjectName, in.Logins, in.ServerTags, in.StepUp, platform.CurrentUser(r).Username)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE ssh_login_rules SET subject_kind=$2,subject=$3,subject_name=$4,logins=$5,server_tags=$6,step_up=$7,updated_at=now() WHERE id::text=$1`,
			id, in.SubjectKind, in.Subject, in.SubjectName, in.Logins, in.ServerTags, in.StepUp)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 404, "SSH Login rule not found")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the SSH Login rule")
		return
	}
	platform.Audit(m.DB, r, action, id, "success")
	m.wake()
	in.ID = id
	platform.JSON(w, 200, in)
}

func (m *Module) deleteRule(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r) {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM ssh_login_rules WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not remove the SSH Login rule")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "SSH Login rule not found")
		return
	}
	platform.Audit(m.DB, r, "ssh.login.rule.delete", id, "success")
	m.wake()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Allowed is a login a user may use on a Server.
type Allowed struct {
	Login  string `json:"login"`
	StepUp bool   `json:"stepUp"`
}

// LoginsFor are the logins user may use on a Server: rules for them, a
// group they are in or their role, on a Server with one of the rule's tags.
func (m *Module) LoginsFor(ctx context.Context, user platform.User, envID string) ([]Allowed, error) {
	rows, err := m.DB.Query(ctx, `SELECT l, bool_or(r.step_up) FROM ssh_login_rules r CROSS JOIN LATERAL unnest(r.logins) l, environments e
 WHERE e.id::text=$1 AND (cardinality(r.server_tags)=0 OR r.server_tags && e.tags) AND (
  (r.subject_kind='user' AND r.subject=$2) OR (r.subject_kind='role' AND r.subject=$3) OR
  (r.subject_kind='group' AND EXISTS (SELECT 1 FROM iam_groups g LEFT JOIN iam_group_members gm ON gm.group_id=g.id AND gm.user_id::text=$2
    WHERE g.id::text=r.subject AND (g.everyone OR gm.user_id IS NOT NULL))))
 GROUP BY l ORDER BY l`, envID, user.ID, user.Role)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Allowed{}
	for rows.Next() {
		var a Allowed
		if rows.Scan(&a.Login, &a.StepUp) == nil {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

func (m *Module) myLogins(w http.ResponseWriter, r *http.Request) {
	envID := r.URL.Query().Get("server")
	out := map[string]any{"enabled": false, "ready": false, "logins": []Allowed{}}
	h, err := m.host(r.Context(), envID)
	if err == nil {
		out["enabled"], out["ready"], out["requireSsh"] = h.Enabled, h.State == "ready", h.RequireSSH
	}
	if envID != "" {
		logins, err := m.LoginsFor(r.Context(), platform.CurrentUser(r), envID)
		if err != nil {
			platform.Error(w, 500, "Could not load SSH Logins")
			return
		}
		out["logins"] = logins
	}
	platform.JSON(w, 200, out)
}

// Grant is what an SSH Login needs to connect: a signer holding a
// 5-minute certificate, the check of the Server's host key and its port.
type Grant struct {
	Login   string
	Port    int
	Signer  ssh.Signer
	HostKey ssh.HostKeyCallback
	// Principal is the name the host certificate must carry.
	Principal string
	Serial    uint64
	KeyID     string
}

// ErrStepUp is a login whose rule asks for a recent sign-in.
var ErrStepUp = errors.New("This SSH Login needs you to sign in again")

// Login signs a short-lived user certificate for an SSH Login of user as
// login on a Server. recent reports a recent sign-in (step-up).
func (m *Module) Login(ctx context.Context, user platform.User, envID, login, session string, recent bool) (*Grant, error) {
	s, c, err := m.current(ctx)
	if err != nil {
		return nil, err
	}
	if !s.UseSSH {
		return nil, errors.New("SSH Logins are turned off (Core Add-ons › step-ca)")
	}
	h, err := m.host(ctx, envID)
	if err != nil {
		return nil, err
	}
	if h.State != "ready" || len(h.Principals) == 0 {
		return nil, errors.New("Set up SSH certificates on this Server first")
	}
	allowed, err := m.LoginsFor(ctx, user, envID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(allowed, func(a Allowed) bool { return a.Login == login })
	if i < 0 {
		return nil, fmt.Errorf("You may not log in as %s on this Server", login)
	}
	if allowed[i].StepUp && !recent {
		return nil, ErrStepUp
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	p, err := m.sshProvisioner(s)
	if err != nil {
		return nil, err
	}
	keyID := "wmi:" + user.Username + ":" + session
	var cert *ssh.Certificate
	if err = m.retry(ctx, func(ctx context.Context) error {
		var err error
		cert, err = c.SignSSH(ctx, p, key, ca.UserCert, keyID, []string{login}, ca.UserCertLifetime)
		return err
	}); err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	certSigner, err := ssh.NewCertSigner(cert, signer)
	if err != nil {
		return nil, err
	}
	check, err := hostKeyCheck(s.SSHHostCA, h.HostKey, h.Principals[0])
	if err != nil {
		return nil, err
	}
	return &Grant{Login: login, Port: h.Port, Signer: certSigner, HostKey: check, Principal: h.Principals[0], Serial: cert.Serial, KeyID: keyID}, nil
}

// hostKeyCheck accepts a host certificate from the host authority naming
// principal, or else exactly the key pinned at setup (as when the
// certificate expired while step-ca was down).
func hostKeyCheck(hostCA, pinned, principal string) (ssh.HostKeyCallback, error) {
	authority, _, _, _, err := ssh.ParseAuthorizedKey([]byte(hostCA))
	if err != nil {
		return nil, errors.New("step-ca's SSH host authority could not be read")
	}
	pin, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pinned))
	if err != nil {
		return nil, errors.New("The Server's pinned SSH host key could not be read")
	}
	checker := &ssh.CertChecker{IsHostAuthority: func(k ssh.PublicKey, _ string) bool {
		return bytes.Equal(k.Marshal(), authority.Marshal())
	}}
	return func(_ string, remote net.Addr, key ssh.PublicKey) error {
		if cert, ok := key.(*ssh.Certificate); ok {
			if err := checker.CheckHostKey(net.JoinHostPort(principal, "22"), remote, cert); err == nil {
				return nil
			}
			key = cert.Key
		}
		if bytes.Equal(key.Marshal(), pin.Marshal()) {
			return nil
		}
		return errors.New("The Server's SSH host key is not the one Core trusts")
	}, nil
}
