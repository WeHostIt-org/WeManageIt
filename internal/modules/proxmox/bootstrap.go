package proxmox

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Layer 1: one idempotent bootstrap script per guest, rendered from a
// profile with a one-time token. It runs each step in order, skips a step
// whose check already passes, prints a result per step and reports each
// to Core. It also works for servers outside Proxmox.
const bootstrapSchema = `
CREATE TABLE IF NOT EXISTS proxmox_bootstrap_tokens (
 id uuid PRIMARY KEY,
 digest text NOT NULL UNIQUE,
 profile_id uuid NOT NULL,
 profile_version integer NOT NULL,
 integration_id uuid,
 guest jsonb NOT NULL DEFAULT '{}',
 overrides jsonb NOT NULL DEFAULT '[]',
 only_steps jsonb NOT NULL DEFAULT '[]',
 checks_only boolean NOT NULL DEFAULT false,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 fetched_at timestamptz,
 finished_at timestamptz
);
CREATE TABLE IF NOT EXISTS proxmox_bootstrap_reports (
 id bigserial PRIMARY KEY,
 token_id uuid NOT NULL,
 step integer NOT NULL,
 name text NOT NULL DEFAULT '',
 status text NOT NULL,
 output text NOT NULL DEFAULT '',
 at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS proxmox_bootstrap_reports_token ON proxmox_bootstrap_reports(token_id, id);
CREATE TABLE IF NOT EXISTS proxmox_guest_profiles (
 id uuid PRIMARY KEY,
 integration_id uuid NOT NULL,
 vmid integer NOT NULL,
 guest text NOT NULL DEFAULT '',
 profile_id uuid NOT NULL,
 profile_version integer NOT NULL,
 token_id uuid,
 exposure jsonb NOT NULL DEFAULT '{"mode":"internal"}',
 adopted boolean NOT NULL DEFAULT false,
 checks jsonb NOT NULL DEFAULT '[]',
 checked_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(integration_id, vmid)
);
CREATE TABLE IF NOT EXISTS proxmox_breakglass (
 id uuid PRIMARY KEY,
 integration_id uuid NOT NULL,
 vmid integer NOT NULL,
 guest text NOT NULL DEFAULT '',
 secret text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(integration_id, vmid)
);
`

// tokenLife is how long a bootstrap token can be fetched and report.
const tokenLife = 24 * time.Hour

func (m *Module) registerBootstrap(mux *http.ServeMux, public *http.ServeMux) {
	mux.HandleFunc("POST /api/proxmox-provisioning/bootstrap", m.makeBootstrap)
	mux.HandleFunc("GET /api/proxmox-provisioning/bootstrap/{token}", m.bootstrapState)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/onboarding", m.onboarding)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/adopt", m.adopt)
	mux.HandleFunc("GET /api/proxmox/{id}/unmanaged", m.unmanaged)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/break-glass", m.revealBreakGlass)
	if public != nil {
		public.HandleFunc("GET /hooks/proxmox-bootstrap/{token}", m.bootstrapScript)
		public.HandleFunc("POST /hooks/proxmox-bootstrap/{token}/report", m.bootstrapReport)
	}
}

// bootstrapOptions are what a rendered script needs besides the profile.
type bootstrapOptions struct {
	CoreURL     string
	CoreAddress string
	Token       string
	ChecksOnly  bool
	Only        []int
}

// script renders a resolved profile into its bootstrap script. With mask,
// secrets show as ********.
func (m *Module) script(res Resolved, o bootstrapOptions, mask bool) (string, []DryRunStep, []string) {
	var b strings.Builder
	report := strings.TrimRight(o.CoreURL, "/") + "/hooks/proxmox-bootstrap/" + url.PathEscape(o.Token) + "/report"
	resolve := ""
	if o.CoreAddress != "" {
		if u, err := url.Parse(o.CoreURL); err == nil {
			port := u.Port()
			if port == "" {
				port = "443"
			}
			// Guests whose resolver does not work yet still reach Core.
			resolve = " --resolve " + shellQuote(u.Hostname()+":"+port+":"+o.CoreAddress)
		}
	}
	fmt.Fprintf(&b, "#!/bin/sh\n# WeManageIt bootstrap: profile %s, version %d, for %s.\n", oneLine(res.Profile.Name), res.Profile.Version, oneLine(res.Values["guest.name"]))
	b.WriteString("# Idempotent: a step whose check passes is skipped. Run it again at any time.\nset -u\n")
	fmt.Fprintf(&b, "WMI_REPORT=%s\nWMI_FAILED=0\n", shellQuote(report))
	b.WriteString(`wmi_report() {
  command -v curl >/dev/null 2>&1 || return 0
  curl -fsS --retry 5 --retry-delay 3 -m 30` + resolve + ` -o /dev/null \
    --data-urlencode "step=$1" --data-urlencode "name=$2" --data-urlencode "status=$3" --data-urlencode "output@$4" "$WMI_REPORT" || echo "  (could not report to WeManageIt)"
}
wmi_step() {
  n=$1; name=$2; out=$(mktemp)
  if [ "$3" = yes ] && "step_${n}_check" >"$out" 2>&1; then
    echo "[$n] $name: already in place"; wmi_report "$n" "$name" pass "$out"
  elif [ "${WMI_CHECKS_ONLY:-0}" = 1 ]; then
    if [ "$3" = yes ]; then echo "[$n] $name: missing"; wmi_report "$n" "$name" missing "$out"
    else echo "[$n] $name: no check"; wmi_report "$n" "$name" unknown "$out"; fi
  elif "step_${n}_apply" >"$out" 2>&1; then
    if [ "$3" = yes ] && ! "step_${n}_check" >>"$out" 2>&1; then
      echo "[$n] $name: applied, but its check still fails"; WMI_FAILED=1; wmi_report "$n" "$name" failed "$out"
    else
      echo "[$n] $name: applied"; wmi_report "$n" "$name" applied "$out"
    fi
  else
    echo "[$n] $name: failed"; sed 's/^/    /' "$out" | tail -n 20; WMI_FAILED=1; wmi_report "$n" "$name" failed "$out"
  fi
  rm -f "$out"
}
`)
	if o.ChecksOnly {
		b.WriteString("WMI_CHECKS_ONLY=1\n")
	}
	steps := []DryRunStep{}
	missingAll := []string{}
	for _, rs := range res.Steps {
		d := DryRunStep{Index: rs.Index, Name: rs.Step.Name, Kind: rs.Step.Kind, RunsOn: rs.Step.RunsOn, Skip: rs.Skip}
		if len(o.Only) > 0 && !containsInt(o.Only, rs.Index) {
			d.Skip = "Not selected"
		}
		if rs.Step.RunsOn == "core" && d.Skip == "" {
			d.Skip = "Runs in Core when the script is made"
		}
		if d.Skip == "" && rs.Step.Kind != "cloudinit" {
			apply, miss1 := render(rs.Step.Apply, rs.Values, res.Values, res.Secrets, rs.Step.Name, mask)
			check, miss2 := render(rs.Step.Check, rs.Values, res.Values, res.Secrets, rs.Step.Name, mask)
			d.Missing = append(miss1, miss2...)
			if len(d.Missing) > 0 {
				d.Skip = "No value for " + strings.Join(d.Missing, ", ")
				missingAll = append(missingAll, d.Missing...)
			} else {
				fmt.Fprintf(&b, "\n# %d. %s\nstep_%d_apply() {\n%s\n}\n", rs.Index, oneLine(rs.Step.Name), rs.Index, strings.TrimRight(apply, "\n"))
				hasCheck := "no"
				if strings.TrimSpace(check) != "" {
					fmt.Fprintf(&b, "step_%d_check() {\n%s\n}\n", rs.Index, strings.TrimRight(check, "\n"))
					hasCheck = "yes"
				}
				fmt.Fprintf(&b, "wmi_step %d %s %s\n", rs.Index, shellQuote(rs.Step.Name), hasCheck)
			}
		}
		if rs.Step.Kind == "cloudinit" && d.Skip == "" {
			d.Skip = "Cloud-init: merged into the guest's user-data"
		}
		if d.Skip != "" {
			fmt.Fprintf(&b, "\n# %d. %s: skipped (%s)\necho %s\n", rs.Index, oneLine(rs.Step.Name), oneLine(d.Skip), shellQuote(fmt.Sprintf("[%d] %s: skipped, %s", rs.Index, rs.Step.Name, d.Skip)))
		}
		steps = append(steps, d)
	}
	b.WriteString("\nif [ \"$WMI_FAILED\" = 1 ]; then echo 'Some steps failed.'; exit 1; fi\necho 'All steps done.'\n")
	return b.String(), steps, missingAll
}

// cloudInit merges the profile's cloud-init steps' user-data into one
// document that also runs the bootstrap.
func (m *Module) cloudInit(res Resolved, fetch string, extra string) (string, []string) {
	var b strings.Builder
	b.WriteString("#cloud-config\n")
	missing := []string{}
	for _, rs := range res.Steps {
		if rs.Step.Kind != "cloudinit" || rs.Skip != "" {
			continue
		}
		body, miss := render(rs.Step.Apply, rs.Values, res.Values, res.Secrets, rs.Step.Name, false)
		missing = append(missing, miss...)
		b.WriteString(strings.TrimPrefix(strings.TrimSpace(body), "#cloud-config") + "\n")
	}
	if strings.TrimSpace(extra) != "" {
		b.WriteString(strings.TrimPrefix(strings.TrimSpace(extra), "#cloud-config") + "\n")
	}
	if fetch != "" {
		b.WriteString("runcmd:\n  - [ sh, -c, " + yamlQuote(fetch) + " ]\n")
	}
	return b.String(), missing
}

func yamlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func oneLine(s string) string {
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(s)
}

func containsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func validIP(s string) bool { return net.ParseIP(s) != nil }

func tokenDigest(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// BootstrapInput asks for a guest's bootstrap script.
type BootstrapInput struct {
	Profile     string     `json:"profile"`
	Integration string     `json:"integration"`
	Guest       GuestVars  `json:"guest"`
	Overrides   []Variable `json:"overrides"`
	ChecksOnly  bool       `json:"checksOnly"`
	Only        []int      `json:"only"`
}

// Bootstrap is a new token's script address and the command that runs
// it, shown once.
type Bootstrap struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// newBootstrap makes a one-time token for a guest's script.
func (m *Module) newBootstrap(ctx context.Context, u platform.User, in BootstrapInput) (Bootstrap, error) {
	settings, err := m.provisionSettings(ctx)
	if err != nil {
		return Bootstrap{}, err
	}
	if settings.CoreURL == "" {
		return Bootstrap{}, &provisionError{400, "Set the address guests reach Core at in the provisioning settings"}
	}
	p, err := m.profile(ctx, in.Profile)
	if err != nil {
		return Bootstrap{}, &provisionError{404, "Profile not found"}
	}
	if !hostnamePattern.MatchString(in.Guest.Name) {
		return Bootstrap{}, &provisionError{400, "Name the guest as a host name"}
	}
	if in.Guest.IP != "" && !validIP(in.Guest.IP) {
		return Bootstrap{}, &provisionError{400, "The guest's address is not an IP address"}
	}
	// Overrides are checked, and their secrets sealed, like a profile's.
	overrides, err := m.sealVars(in.Overrides, nil, "Overrides")
	if err != nil {
		return Bootstrap{}, &provisionError{400, err.Error()}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Bootstrap{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	id, expires := platform.ID(), m.now().Add(tokenLife)
	var integration any
	if in.Integration != "" {
		integration = in.Integration
	}
	if in.Only == nil {
		in.Only = []int{}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_bootstrap_tokens(id,digest,profile_id,profile_version,integration_id,guest,overrides,only_steps,checks_only,created_by,created_at,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, tokenDigest(token), p.ID, p.Version, integration, in.Guest, overrides, in.Only, in.ChecksOnly, u.Username, m.now(), expires); err != nil {
		return Bootstrap{}, err
	}
	address := settings.CoreURL + "/hooks/proxmox-bootstrap/" + token
	resolve := ""
	if settings.CoreAddress != "" {
		if pu, err := url.Parse(settings.CoreURL); err == nil {
			port := pu.Port()
			if port == "" {
				port = "443"
			}
			resolve = " --resolve " + shellQuote(pu.Hostname()+":"+port+":"+settings.CoreAddress)
		}
	}
	command := "curl -fsSL --retry 10 --retry-delay 5" + resolve + " " + shellQuote(address) + " | sh"
	return Bootstrap{ID: id, URL: address, Command: command, ExpiresAt: expires}, nil
}

func (m *Module) makeBootstrap(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BootstrapInput
	if !platform.Decode(w, r, &in) {
		return
	}
	b, err := m.newBootstrap(r.Context(), platform.CurrentUser(r), in)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not make the bootstrap script")
		}
		return
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.bootstrap", b.ID, "success")
	platform.JSON(w, 200, b)
}

// bootToken is a bootstrap token as stored.
type bootToken struct {
	ID, Profile, Integration string
	Version                  int
	Guest                    GuestVars
	Overrides                []Variable
	Only                     []int
	ChecksOnly               bool
	CreatedBy                string
	Expires                  time.Time
	Fetched                  *time.Time
}

func (m *Module) tokenByDigest(ctx context.Context, token string) (bootToken, error) {
	var t bootToken
	err := m.DB.QueryRow(ctx, `SELECT id::text,profile_id::text,COALESCE(integration_id::text,''),profile_version,guest,overrides,only_steps,checks_only,created_by,expires_at,fetched_at
 FROM proxmox_bootstrap_tokens WHERE digest=$1`, tokenDigest(token)).Scan(&t.ID, &t.Profile, &t.Integration, &t.Version, &t.Guest, &t.Overrides, &t.Only, &t.ChecksOnly, &t.CreatedBy, &t.Expires, &t.Fetched)
	return t, err
}

// bootstrapScript serves a guest's script once. The answer holds the
// guest's secrets, so a second fetch is refused: make a new script.
func (m *Module) bootstrapScript(w http.ResponseWriter, r *http.Request) {
	ctx, token := r.Context(), r.PathValue("token")
	t, err := m.tokenByDigest(ctx, token)
	if err != nil || m.now().After(t.Expires) {
		http.Error(w, "echo 'This bootstrap address is unknown or expired; make a new one in WeManageIt.' >&2; exit 1\n", 404)
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE proxmox_bootstrap_tokens SET fetched_at=$2 WHERE id::text=$1 AND fetched_at IS NULL`, t.ID, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		http.Error(w, "echo 'This bootstrap script was already fetched; make a new one in WeManageIt.' >&2; exit 1\n", 410)
		return
	}
	script, err := m.scriptFor(ctx, t, token)
	if err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: t.CreatedBy, Action: "proxmox.provisioning.bootstrap.fetch", Resource: t.ID, Outcome: "failure: " + err.Error()})
		http.Error(w, "echo "+shellQuote("WeManageIt could not make the script: "+err.Error())+" >&2; exit 1\n", 409)
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: t.CreatedBy, Action: "proxmox.provisioning.bootstrap.fetch", Resource: t.ID, Outcome: "success"})
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(script))
}

// scriptFor renders a token's script with its secrets and runs its
// Core-side hooks.
func (m *Module) scriptFor(ctx context.Context, t bootToken, token string) (string, error) {
	settings, err := m.provisionSettings(ctx)
	if err != nil {
		return "", err
	}
	res, err := m.resolve(ctx, t.Profile, t.Guest, t.Overrides)
	if err != nil {
		return "", err
	}
	if err := m.runHooks(ctx, t, &res); err != nil {
		return "", err
	}
	script, _, missing := m.script(res, bootstrapOptions{CoreURL: settings.CoreURL, CoreAddress: settings.CoreAddress, Token: token, ChecksOnly: t.ChecksOnly, Only: t.Only}, false)
	if len(missing) > 0 && !t.ChecksOnly {
		return "", errors.New("no value for " + strings.Join(missing, ", "))
	}
	return script, nil
}

// runHooks runs the profile's Core-side steps for the guest; their
// answers become variables for the steps after them.
func (m *Module) runHooks(ctx context.Context, t bootToken, res *Resolved) error {
	if t.ChecksOnly {
		return nil
	}
	actor := platform.User{Username: t.CreatedBy, Role: "admin"}
	for _, rs := range res.Steps {
		if rs.Step.RunsOn != "core" || rs.Skip != "" || (len(t.Only) > 0 && !containsInt(t.Only, rs.Index)) {
			continue
		}
		h, ok := m.Hooks[rs.Step.Hook]
		if !ok || h.Run == nil {
			continue
		}
		g := t.Guest
		values, err := h.Run(ctx, actor, g)
		if err != nil {
			return fmt.Errorf("%s: %v", rs.Step.Name, err)
		}
		for k, v := range values {
			res.Values[k] = v
			res.Secrets[k] = true
		}
	}
	return nil
}

// bootstrapReport records a step's result from a running script.
func (m *Module) bootstrapReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		platform.Error(w, 400, "Invalid report")
		return
	}
	t, err := m.tokenByDigest(ctx, r.PathValue("token"))
	if err != nil || m.now().After(t.Expires) || t.Fetched == nil {
		platform.Error(w, 404, "Unknown bootstrap")
		return
	}
	step, err := strconv.Atoi(r.PostForm.Get("step"))
	status := r.PostForm.Get("status")
	if err != nil || step < 1 || step > 1000 || !containsString([]string{"pass", "applied", "failed", "missing", "unknown"}, status) {
		platform.Error(w, 400, "Invalid report")
		return
	}
	output := truncate(r.PostForm.Get("output"), 8000)
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM proxmox_bootstrap_reports WHERE token_id::text=$1`, t.ID).Scan(&n)
	if n >= 500 {
		platform.Error(w, 429, "Too many reports")
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_bootstrap_reports(token_id,step,name,status,output,at) VALUES($1,$2,$3,$4,$5,$6)`, t.ID, step, truncate(r.PostForm.Get("name"), 120), status, output, m.now()); err != nil {
		platform.Error(w, 500, "Could not record the report")
		return
	}
	if t.Integration != "" && t.Guest.VMID > 0 {
		checks, _ := m.tokenChecks(ctx, t.ID)
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_guest_profiles SET checks=$3,checked_at=$4 WHERE integration_id::text=$1 AND vmid=$2`, t.Integration, t.Guest.VMID, checks, m.now())
		m.driftAlert(context.WithoutCancel(ctx), t.Integration, t.Guest.VMID, t.Guest.Name, checks)
	}
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Check is a step's latest result for a guest.
type Check struct {
	Step   int       `json:"step"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	Output string    `json:"output"`
	At     time.Time `json:"at"`
}

// tokenChecks is each step's latest result for a token.
func (m *Module) tokenChecks(ctx context.Context, tokenID string) ([]Check, error) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (step) step,name,status,output,at FROM proxmox_bootstrap_reports WHERE token_id::text=$1 ORDER BY step, id DESC`, tokenID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Check{}
	for rows.Next() {
		var c Check
		if rows.Scan(&c.Step, &c.Name, &c.Status, &c.Output, &c.At) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// BootstrapState is a token's progress, for the page that made it.
type BootstrapState struct {
	ID        string     `json:"id"`
	Guest     GuestVars  `json:"guest"`
	FetchedAt *time.Time `json:"fetchedAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	Checks    []Check    `json:"checks"`
}

func (m *Module) bootstrapState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var s BootstrapState
	if err := m.DB.QueryRow(r.Context(), `SELECT id::text,guest,fetched_at,expires_at FROM proxmox_bootstrap_tokens WHERE id::text=$1`, r.PathValue("token")).Scan(&s.ID, &s.Guest, &s.FetchedAt, &s.ExpiresAt); err != nil {
		platform.Error(w, 404, "Bootstrap not found")
		return
	}
	s.Checks, _ = m.tokenChecks(r.Context(), s.ID)
	platform.JSON(w, 200, s)
}

// --- onboarding, adopt and break-glass ---------------------------------------

// Onboarding is a guest's checklist: the profile it was built from or
// adopted into, each step's latest result, and how people reach it.
type Onboarding struct {
	Managed        bool           `json:"managed"`
	Profile        string         `json:"profile"`
	ProfileID      string         `json:"profileId"`
	ProfileVersion int            `json:"profileVersion"`
	Adopted        bool           `json:"adopted"`
	Checks         []Check        `json:"checks"`
	CheckedAt      *time.Time     `json:"checkedAt"`
	Server         *ServerLink    `json:"server"`
	Terminal       bool           `json:"terminal"`
	BreakGlass     bool           `json:"breakGlass"`
	Exposure       map[string]any `json:"exposure"`
}

func (m *Module) onboardingFor(ctx context.Context, cluster string, vmid int) Onboarding {
	o := Onboarding{Checks: []Check{}, Exposure: map[string]any{"mode": "internal"}}
	var token *string
	err := m.DB.QueryRow(ctx, `SELECT g.profile_id::text,COALESCE(p.name,''),g.profile_version,g.adopted,g.checks,g.checked_at,g.token_id::text,g.exposure
 FROM proxmox_guest_profiles g LEFT JOIN proxmox_profiles p ON p.id=g.profile_id WHERE g.integration_id::text=$1 AND g.vmid=$2`, cluster, vmid).
		Scan(&o.ProfileID, &o.Profile, &o.ProfileVersion, &o.Adopted, &o.Checks, &o.CheckedAt, &token, &o.Exposure)
	o.Managed = err == nil
	if token != nil {
		if checks, err := m.tokenChecks(ctx, *token); err == nil && len(checks) > 0 {
			o.Checks = checks
		}
	}
	if l, ok := m.servers(ctx, cluster)[strconv.Itoa(vmid)]; ok {
		o.Server = &l
		if m.HostAgent != nil {
			o.Terminal = m.HostAgent(ctx, l.ID)
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT true FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2`, cluster, vmid).Scan(&o.BreakGlass)
	return o
}

func (m *Module) onboarding(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.onboardingFor(r.Context(), r.PathValue("id"), g.VMID))
}

// AdoptInput brings a guest made by hand under a profile. Without Apply
// only the checks run (read-only); with Apply the steps named in Only run
// (all when empty). DryRun renders the script without running it.
type AdoptInput struct {
	Profile string `json:"profile"`
	Apply   bool   `json:"apply"`
	Only    []int  `json:"only"`
	DryRun  bool   `json:"dryRun"`
	Confirm string `json:"confirm"`
}

// AdoptResult is what an adoption found or did.
type AdoptResult struct {
	Script string  `json:"script,omitempty"`
	Output string  `json:"output,omitempty"`
	Exit   int     `json:"exit"`
	Checks []Check `json:"checks"`
}

// adopt runs a profile's checks, or chosen steps, on a guest through its
// Server's agent (Host Scripts).
func (m *Module) adopt(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AdoptInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	p, err := m.profile(ctx, in.Profile)
	if err != nil {
		platform.Error(w, 404, "Profile not found")
		return
	}
	vars := GuestVars{Name: g.Name, VMID: g.VMID, Node: g.Node, Role: g.Type, Cluster: cluster}
	if in.DryRun {
		res, err := m.resolve(ctx, p.ID, vars, nil)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		script, _, _ := m.script(res, bootstrapOptions{CoreURL: "https://core.example.org", Token: "DRY-RUN", ChecksOnly: !in.Apply, Only: in.Only}, true)
		platform.JSON(w, 200, AdoptResult{Script: script, Checks: []Check{}})
		return
	}
	if in.Apply && !confirmed(w, g, in.Confirm) {
		return
	}
	link, ok := m.servers(ctx, cluster)[strconv.Itoa(g.VMID)]
	if !ok || m.HostRun == nil {
		platform.Error(w, 409, guestName(g)+" has no WeManageIt Server with an agent yet; enrol its agent first, or run the bootstrap by hand")
		return
	}
	if in.Apply && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if in.Apply && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.provisioning.adopt", "Apply "+p.Name+" to "+guestName(g)); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	b, err := m.newBootstrap(ctx, platform.CurrentUser(r), BootstrapInput{Profile: p.ID, Integration: cluster, Guest: vars, ChecksOnly: !in.Apply, Only: in.Only})
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not make the script")
		}
		return
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_guest_profiles(id,integration_id,vmid,guest,profile_id,profile_version,token_id,adopted,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,true,$8)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET profile_id=EXCLUDED.profile_id,profile_version=EXCLUDED.profile_version,token_id=EXCLUDED.token_id,guest=EXCLUDED.guest`,
		platform.ID(), cluster, g.VMID, guestName(g), p.ID, p.Version, b.ID, m.now())
	exit, output, err := m.HostRun(ctx, link.ID, b.Command, 900)
	outcome := "success"
	if err != nil {
		outcome = "failure: " + err.Error()
	}
	action := map[bool]string{true: "proxmox.provisioning.adopt.apply", false: "proxmox.provisioning.adopt.check"}[in.Apply]
	platform.Audit(m.DB, r, action, fmt.Sprintf("%s/%d", cluster, g.VMID), outcome)
	if err != nil {
		platform.Error(w, 502, "The agent could not run the script: "+err.Error())
		return
	}
	checks, _ := m.tokenChecks(ctx, b.ID)
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_guest_profiles SET checks=$3,checked_at=$4 WHERE integration_id::text=$1 AND vmid=$2`, cluster, g.VMID, checks, m.now())
	m.driftAlert(context.WithoutCancel(ctx), cluster, g.VMID, guestName(g), checks)
	m.publishProvisioning(ctx)
	platform.JSON(w, 200, AdoptResult{Output: tail(output), Exit: exit, Checks: checks})
}

// UnmanagedGuest is a guest no profile built or adopted.
type UnmanagedGuest struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
	Type string `json:"type"`
	Node string `json:"node"`
}

func (m *Module) unmanaged(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.unmanagedGuests(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "The cluster has not been read yet")
		return
	}
	platform.JSON(w, 200, out)
}

// unmanagedGuests are a cluster's guests (not templates) without a
// profile.
func (m *Module) unmanagedGuests(ctx context.Context, cluster string) ([]UnmanagedGuest, error) {
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return nil, err
	}
	managed := map[int]bool{}
	rows, err := m.DB.Query(ctx, `SELECT vmid FROM proxmox_guest_profiles WHERE integration_id::text=$1`, cluster)
	if err == nil {
		for rows.Next() {
			var v int
			if rows.Scan(&v) == nil {
				managed[v] = true
			}
		}
		rows.Close()
	}
	out := []UnmanagedGuest{}
	for _, g := range inv.Guests {
		if !g.Template && !managed[g.VMID] {
			out = append(out, UnmanagedGuest{VMID: g.VMID, Name: g.Name, Type: g.Type, Node: g.Node})
		}
	}
	return out, nil
}

// driftAlert raises a guest's drift alert when a check failed and drift
// alerts are on, and resolves it otherwise. Its key is outside the
// cluster's health prefix, which the poll resolves.
func (m *Module) driftAlert(ctx context.Context, cluster string, vmid int, name string, checks []Check) {
	if m.Alert == nil {
		return
	}
	s, _ := m.provisionSettings(ctx)
	failed := []string{}
	for _, c := range checks {
		if c.Status == "failed" || c.Status == "missing" {
			failed = append(failed, c.Name)
		}
	}
	key := fmt.Sprintf("proxmox-drift:%s:%d", cluster, vmid)
	if !s.DriftAlerts || len(failed) == 0 {
		_ = m.Alert(ctx, key, cluster, name, "", "", "", false)
		return
	}
	_ = m.Alert(ctx, key, cluster, name, "warning", "Proxmox guest "+name+" drifted from its profile",
		fmt.Sprintf("%d %s not in place: %s.", len(failed), map[bool]string{true: "step is", false: "steps are"}[len(failed) == 1], strings.Join(failed, ", ")), true)
}

// unmanagedAlert raises one alert per cluster while it has guests without a
// profile and unmanaged alerts are on; the poll calls it.
func (m *Module) unmanagedAlert(ctx context.Context, cluster, name string) {
	if m.Alert == nil {
		return
	}
	s, _ := m.provisionSettings(ctx)
	key := "proxmox-unmanaged:" + cluster
	list, err := m.unmanagedGuests(ctx, cluster)
	if err != nil {
		return
	}
	if !s.UnmanagedAlerts || len(list) == 0 {
		_ = m.Alert(ctx, key, cluster, name, "", "", "", false)
		return
	}
	names := []string{}
	for i, g := range list {
		if i == 10 {
			names = append(names, fmt.Sprintf("and %d more", len(list)-10))
			break
		}
		names = append(names, fmt.Sprintf("%d %s", g.VMID, g.Name))
	}
	_ = m.Alert(ctx, key, cluster, name, "info", fmt.Sprintf("Proxmox cluster %s has %d unmanaged guests", name, len(list)),
		"No provisioning profile: "+strings.Join(names, ", ")+".", true)
}

// BreakGlassInput reveals a guest's break-glass password: administrators
// only, with a recent sign-in and a written reason, recorded in Activity.
type BreakGlassInput struct {
	Reason string `json:"reason"`
}

func (m *Module) revealBreakGlass(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BreakGlassInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(strings.TrimSpace(in.Reason)) < 10 {
		platform.Error(w, 400, "Write why you need the password (at least 10 characters)")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil {
		platform.Error(w, 404, "Guest not found")
		return
	}
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT secret FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2`, cluster, vmid).Scan(&sealed); err != nil {
		platform.Error(w, 404, "No break-glass password is stored for this guest")
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "The password cannot be read")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.breakglass.reveal", fmt.Sprintf("%s/%d", cluster, vmid), "success", map[string]string{"reason": truncate(in.Reason, 500)}))
	platform.JSON(w, 200, map[string]string{"password": secret})
}

// BreakGlassHook makes a random local password for a guest and stores it
// sealed, for the profile's break-glass step ({{breakglass.password}}).
func (m *Module) BreakGlassHook() StepHook {
	return StepHook{Label: "Break-glass password", Module: "proxmox",
		Run: func(ctx context.Context, actor platform.User, g GuestVars) (map[string]string, error) {
			raw := make([]byte, 18)
			if _, err := rand.Read(raw); err != nil {
				return nil, err
			}
			pw := base64.RawURLEncoding.EncodeToString(raw)
			if g.Cluster != "" && g.VMID > 0 {
				if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,created_at) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET secret=EXCLUDED.secret,guest=EXCLUDED.guest,created_at=EXCLUDED.created_at`, platform.ID(), g.Cluster, g.VMID, g.Name, m.Vault.Seal(pw), m.now()); err != nil {
					return nil, errors.New("could not store the password")
				}
			}
			return map[string]string{"breakglass.password": pw}, nil
		}}
}

// constantEqual compares secrets in constant time.
func constantEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
