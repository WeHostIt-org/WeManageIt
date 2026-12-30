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

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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
ALTER TABLE proxmox_bootstrap_tokens ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'manual',ADD COLUMN IF NOT EXISTS provision_id uuid,
 ADD COLUMN IF NOT EXISTS snapshot jsonb,ADD COLUMN IF NOT EXISTS steps jsonb NOT NULL DEFAULT '[]';
ALTER TABLE proxmox_bootstrap_tokens ADD COLUMN IF NOT EXISTS fetch_error text NOT NULL DEFAULT '';
ALTER TABLE proxmox_breakglass ADD COLUMN IF NOT EXISTS pending text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS pending_token uuid,
 ADD COLUMN IF NOT EXISTS account text NOT NULL DEFAULT 'root';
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
		public.HandleFunc("POST /hooks/proxmox-bootstrap/report", m.bootstrapReport)
	}
}

// bootstrapOptions are what a rendered script needs besides the profile.
type bootstrapOptions struct {
	CoreURL     string
	CoreAddress string
	Token       string
	ChecksOnly  bool
	Only        []int
	// Adopt: the script is not for a guest WeManageIt is creating, so no
	// step may restart it.
	Adopt bool
}

// script renders a resolved profile into its bootstrap script. With mask,
// secrets show as ********.
func (m *Module) script(res Resolved, o bootstrapOptions, mask bool) (string, []DryRunStep, []string) {
	var b strings.Builder
	report := strings.TrimRight(o.CoreURL, "/") + "/hooks/proxmox-bootstrap/report"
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
	// The token goes in a header read from a file only root can read, never
	// on a command line other users could see.
	fmt.Fprintf(&b, "WMI_HEADER=$(umask 077; mktemp)\ntrap 'rm -f \"$WMI_HEADER\"' EXIT\nprintf 'X-WMI-Bootstrap: %%s\\n' %s > \"$WMI_HEADER\"\n", shellQuote(o.Token))
	// Each check and apply runs in a shell of its own, outside a condition:
	// a step's exit ends only that step, and its set -e works.
	b.WriteString(`wmi_report() {
  command -v curl >/dev/null 2>&1 || return 0
  curl -fsS --retry 5 --retry-delay 3 -m 30` + resolve + ` -o /dev/null -H "@$WMI_HEADER" \
    --data-urlencode "step=$1" --data-urlencode "status=$3" --data-urlencode "output@$4" "$WMI_REPORT" || echo "  (could not report to WeManageIt)"
}
wmi_step() {
  n=$1; name=$2; out=$(mktemp)
  if [ "$3" = yes ] && ( "step_${n}_check" ) >"$out" 2>&1; then
    echo "[$n] $name: already in place"; wmi_report "$n" "$name" pass "$out"
  elif [ "${WMI_CHECKS_ONLY:-0}" = 1 ]; then
    if [ "$3" = yes ]; then echo "[$n] $name: missing"; wmi_report "$n" "$name" missing "$out"
    else echo "[$n] $name: no check"; wmi_report "$n" "$name" unknown "$out"; fi
  else
    ( "step_${n}_apply" ) >"$out" 2>&1
    if [ $? -ne 0 ]; then
      echo "[$n] $name: failed"; sed 's/^/    /' "$out" | tail -n 20; WMI_FAILED=1; wmi_report "$n" "$name" failed "$out"
    elif [ "$3" = yes ] && ! ( "step_${n}_check" ) >>"$out" 2>&1; then
      echo "[$n] $name: applied, but its check still fails"; WMI_FAILED=1; wmi_report "$n" "$name" failed "$out"
    else
      echo "[$n] $name: applied"; wmi_report "$n" "$name" applied "$out"
    fi
  fi
  rm -f "$out"
}
`)
	if o.ChecksOnly {
		b.WriteString("WMI_CHECKS_ONLY=1\n")
	}
	if o.Adopt {
		b.WriteString("WMI_ADOPT=1\n")
	}
	steps := []DryRunStep{}
	missingAll := []string{}
	restarts := false
	for _, rs := range res.Steps {
		d := DryRunStep{Index: rs.Index, Name: rs.Step.Name, Kind: rs.Step.Kind, RunsOn: rs.Step.RunsOn, Skip: rs.Skip}
		if len(o.Only) > 0 && !containsInt(o.Only, rs.Index) {
			d.Skip = "Not selected"
		}
		if rs.Step.RunsOn == "core" && d.Skip == "" {
			d.Skip = "Runs in Core when the script is made"
		}
		if d.Skip == "" && rs.Step.Kind != "cloudinit" {
			apply, miss1 := rs.render(rs.Step.Apply, res, mask)
			check, miss2 := rs.render(rs.Step.Check, res, mask)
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
				restarts = restarts || strings.Contains(apply, restartFlag)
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
	b.WriteString("\nWMI_END=$(mktemp); wmi_report 0 finished \"$( [ \"$WMI_FAILED\" = 1 ] && echo failed || echo pass )\" \"$WMI_END\"; rm -f \"$WMI_END\"\n")
	if restarts {
		// A minute lets this script and what runs it, such as cloud-init, end.
		fmt.Fprintf(&b, "if [ -f %s ]; then rm -f %s; echo 'Restarting in a minute to finish the updates.'; shutdown -r +1 || echo 'The guest could not be restarted: restart it by hand.'; fi\n", restartFlag, restartFlag)
	}
	b.WriteString("if [ \"$WMI_FAILED\" = 1 ]; then echo 'Some steps failed.'; exit 1; fi\necho 'All steps done.'\n")
	return b.String(), steps, missingAll
}

// cloudInit merges the profile's cloud-init steps' user-data, the
// wizard's extra cloud-init and base (hostname, keys) into one document
// whose runcmd also runs the bootstrap. Lists (runcmd, packages,
// write_files, ...) are joined in order and maps merged; a later scalar
// wins. A cloud-init step may not use a secret: the snippet stays on the
// node's disk, so secrets go only through the fetched script.
func (m *Module) cloudInit(res Resolved, fetch string, extra string, base map[string]any) (string, []string, error) {
	doc := map[string]any{}
	for k, v := range base {
		doc[k] = v
	}
	missing := []string{}
	add := func(body, what string) error {
		var part map[string]any
		if err := yaml.Unmarshal([]byte(body), &part); err != nil {
			return fmt.Errorf("%s is not valid cloud-config YAML: %v", what, err)
		}
		mergeYAML(doc, part)
		return nil
	}
	for _, rs := range res.Steps {
		if rs.Step.Kind != "cloudinit" || rs.Skip != "" {
			continue
		}
		if name := secretPlaceholder(rs.Step.Apply, rs.Values, res.Secrets, stepKey(rs.Index)); name != "" {
			return "", nil, fmt.Errorf("Cloud-init step %s uses the secret %s; secrets go only through the bootstrap script", rs.Step.Name, name)
		}
		body, miss := rs.render(rs.Step.Apply, res, false)
		missing = append(missing, miss...)
		if err := add(body, "Step "+rs.Step.Name); err != nil {
			return "", nil, err
		}
	}
	if strings.TrimSpace(extra) != "" {
		if err := add(extra, "The extra cloud-init"); err != nil {
			return "", nil, err
		}
	}
	if fetch != "" {
		run, _ := doc["runcmd"].([]any)
		doc["runcmd"] = append(run, []any{"sh", "-c", fetch})
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return "", nil, err
	}
	return "#cloud-config\n" + string(out), missing, nil
}

// mergeYAML merges src into dst: lists are joined, maps merged, and other
// values replaced.
func mergeYAML(dst, src map[string]any) {
	for k, v := range src {
		switch sv := v.(type) {
		case []any:
			if dv, ok := dst[k].([]any); ok {
				dst[k] = append(dv, sv...)
				continue
			}
		case map[string]any:
			if dv, ok := dst[k].(map[string]any); ok {
				mergeYAML(dv, sv)
				continue
			}
		}
		dst[k] = v
	}
}

// secretPlaceholder names the first placeholder of text that would render
// a secret, or "".
func secretPlaceholder(text string, own map[string]string, secrets map[string]bool, step string) string {
	for _, sub := range placeholder.FindAllStringSubmatch(text, -1) {
		name := sub[1]
		if _, ok := own[name]; ok {
			if secrets[step+"."+name] {
				return name
			}
			continue
		}
		if secrets[name] {
			return name
		}
	}
	return ""
}

// cloudInitSecrets refuses a cloud-init step that uses one of its own
// secret parameters.
func (m *Module) cloudInitSecrets(s Step) error {
	if s.Kind != "cloudinit" {
		return nil
	}
	for _, sub := range placeholder.FindAllStringSubmatch(s.Apply, -1) {
		for _, p := range s.Params {
			if p.Name == sub[1] && p.Type == "secret" {
				return fmt.Errorf("A cloud-init step cannot use the secret %s: the snippet stays on the node's disk. Use a script step for secrets", p.Name)
			}
		}
	}
	return nil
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
	// Set by Core, never by a request: where the token comes from (manual,
	// create or adopt), the provisioning request it serves, whether the
	// overrides are already sealed, and the snapshot to render from.
	source    string
	provision string
	sealed    bool
	snapshot  *ProfileSnapshot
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
	snap := in.snapshot
	if snap == nil {
		s, err := m.snapshotProfile(ctx, in.Profile)
		if err != nil {
			return Bootstrap{}, err
		}
		snap = &s
	}
	p, ok := snap.Profiles[snap.Root]
	if !ok {
		return Bootstrap{}, &provisionError{404, "Profile not found"}
	}
	if !hostnamePattern.MatchString(in.Guest.Name) {
		return Bootstrap{}, &provisionError{400, "Name the guest as a host name"}
	}
	if in.Guest.IP != "" && !validIP(in.Guest.IP) {
		return Bootstrap{}, &provisionError{400, "The guest's address is not an IP address"}
	}
	// Overrides are checked, and their secrets sealed, like a profile's;
	// a provisioning request's were sealed when it was made.
	overrides := in.Overrides
	if !in.sealed {
		if overrides, err = m.sealVars(in.Overrides, nil, "Overrides"); err != nil {
			return Bootstrap{}, &provisionError{400, err.Error()}
		}
	}
	if overrides == nil {
		overrides = []Variable{}
	}
	source := firstNonEmpty(in.source, "manual")
	var provision any
	if in.provision != "" {
		provision = in.provision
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
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_bootstrap_tokens(id,digest,profile_id,profile_version,integration_id,guest,overrides,only_steps,checks_only,created_by,created_at,expires_at,source,provision_id,snapshot)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, id, tokenDigest(token), p.ID, p.Version, integration, in.Guest, overrides, in.Only, in.ChecksOnly, u.Username, m.now(), expires, source, provision, snap); err != nil {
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
	return Bootstrap{ID: id, URL: address, Command: fetchCommand(address, resolve), ExpiresAt: expires}, nil
}

// fetchCommand is the one line that fetches a guest's script and runs it.
// It waits up to about five minutes for a network or a Core that is not up
// yet, installs curl where it is missing, and runs only a whole script of
// WeManageIt's: a proxy's page or a broken download is never given to the
// shell. When it gives up it says why on the output, in the system log and
// on the console, and fails, so whatever ran it knows.
func fetchCommand(address, resolve string) string {
	return "( umask 077; u=" + shellQuote(address) + `; s=$(mktemp) || exit 1; n=0; c=000; echo "Fetching the WeManageIt bootstrap script"; ` +
		`command -v curl >/dev/null 2>&1 || { apt-get update -q; DEBIAN_FRONTEND=noninteractive apt-get install -y -q curl ca-certificates; } >/dev/null 2>&1; ` +
		`while [ $n -lt 60 ]; do n=$((n+1)); c=$(curl -sSL -m 30` + resolve + ` -o "$s" -w '%{http_code}' "$u" 2>"$s.err") || c=000; ` +
		`case $c in 200|409|410) break;; 404) if grep -q 'bootstrap address is unknown' "$s"; then break; fi;; esac; sleep 5; done; ` +
		`if [ "$c" = 200 ] && head -n 2 "$s" | grep -q '^# WeManageIt bootstrap: ' && [ "$(tail -n 1 "$s")" = "echo 'All steps done.'" ]; then sh "$s"; r=$?; rm -f "$s" "$s.err"; exit $r; fi; ` +
		`case $c in 200) m="the answer was not its script; check the WeManageIt Address";; 404) m="its address is unknown or expired; make a new one";; 409) m="WeManageIt could not make the script; the Onboarding tab says why";; ` +
		`410) m="its script was already fetched; make a new one";; *) m="WeManageIt did not answer: $(tail -n 1 "$s.err")";; esac; ` +
		`m="The WeManageIt bootstrap did not run: $m"; echo "$m" >&2; logger -t wemanageit "$m" 2>/dev/null; { echo "$m" >/dev/console; } 2>/dev/null; rm -f "$s" "$s.err"; exit 1 )`
}

func (m *Module) makeBootstrap(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BootstrapInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// A token runs steps as root on a guest: a person signed in just now,
	// never an API key or an assistant.
	if m.Recent == nil || !m.Recent(w, r) {
		if m.Recent == nil {
			platform.Error(w, 403, "A recent sign-in is needed")
		}
		return
	}
	// The guest must be one the cluster has; its node and kind come from
	// the cluster, not the request.
	inv, err := m.Inventory(r.Context(), in.Integration)
	if in.Integration == "" || err != nil {
		platform.Error(w, 400, "Choose a cluster WeManageIt has read")
		return
	}
	found := false
	for _, g := range inv.Guests {
		if g.VMID == in.Guest.VMID && in.Guest.VMID > 0 && !g.Template {
			in.Guest.Node, in.Guest.Role, in.Guest.Cluster = g.Node, g.Type, in.Integration
			found = true
		}
	}
	if !found {
		platform.Error(w, 400, "Choose a guest of that cluster by its ID")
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
	Finished                 *time.Time
	Source, Provision        string
	Snapshot                 *ProfileSnapshot
	Steps                    []tokenStep
	Tenant                   int64
}

// tokenStep is a rendered step, recorded when the script is fetched, so a
// report names the step Core rendered, not what the guest says.
type tokenStep struct {
	Index      int    `json:"index"`
	Name       string `json:"name"`
	BreakGlass bool   `json:"breakGlass,omitempty"`
}

func (m *Module) tokenByDigest(ctx context.Context, token string) (bootToken, error) {
	var t bootToken
	// A guest has no session: the token's own tenant is read first, and the
	// caller works in it.
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT id::text,profile_id::text,COALESCE(integration_id::text,''),profile_version,guest,overrides,only_steps,checks_only,created_by,expires_at,fetched_at,
 finished_at,source,COALESCE(provision_id::text,''),snapshot,steps,tenant_id
 FROM proxmox_bootstrap_tokens WHERE digest=$1`, tokenDigest(token)).Scan(&t.ID, &t.Profile, &t.Integration, &t.Version, &t.Guest, &t.Overrides, &t.Only, &t.ChecksOnly, &t.CreatedBy, &t.Expires, &t.Fetched,
		&t.Finished, &t.Source, &t.Provision, &t.Snapshot, &t.Steps, &t.Tenant)
	return t, err
}

// bootstrapScript serves a guest's script once. The answer holds the
// guest's secrets, so a second fetch is refused: make a new script. A
// script that could not be made was not served: the reason is kept for the
// guest's page, and the same address works again once it is fixed.
func (m *Module) bootstrapScript(w http.ResponseWriter, r *http.Request) {
	ctx, token := r.Context(), r.PathValue("token")
	t, err := m.tokenByDigest(ctx, token)
	ctx = tenant.With(ctx, tenant.ID(t.Tenant))
	if err != nil || m.now().After(t.Expires) || t.Finished != nil {
		http.Error(w, "echo 'This bootstrap address is unknown or expired; make a new one in WeManageIt.' >&2; exit 1\n", 404)
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE proxmox_bootstrap_tokens SET fetched_at=$2,fetch_error='' WHERE id::text=$1 AND fetched_at IS NULL`, t.ID, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		http.Error(w, "echo 'This bootstrap script was already fetched; make a new one in WeManageIt.' >&2; exit 1\n", 410)
		return
	}
	script, err := m.scriptFor(ctx, t, token)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_bootstrap_tokens SET fetched_at=NULL,fetch_error=$2 WHERE id::text=$1`, t.ID, truncate(err.Error(), 1000))
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: t.CreatedBy, Action: "proxmox.provisioning.bootstrap.fetch", Resource: t.ID, Outcome: "failure: " + err.Error()})
		m.publishProvisioning(ctx)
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
	var res Resolved
	if t.Snapshot != nil {
		res, err = m.resolveSnapshot(ctx, *t.Snapshot, t.Guest, t.Overrides)
	} else {
		res, err = m.resolve(ctx, t.Profile, t.Guest, t.Overrides)
	}
	if err != nil {
		return "", err
	}
	if err := m.runHooks(ctx, t, &res); err != nil {
		return "", err
	}
	script, steps, missing := m.script(res, bootstrapOptions{CoreURL: settings.CoreURL, CoreAddress: settings.CoreAddress, Token: token, ChecksOnly: t.ChecksOnly, Only: t.Only, Adopt: t.Source != "create"}, false)
	// A hand-made token skips Core-side steps, so steps needing their
	// values are skipped too rather than failing the script.
	if len(missing) > 0 && !t.ChecksOnly && t.Source != "manual" {
		return "", errors.New("no value for " + strings.Join(missing, ", "))
	}
	rendered := []tokenStep{}
	for _, d := range steps {
		ts := tokenStep{Index: d.Index, Name: d.Name}
		for _, rs := range res.Steps {
			if rs.Index == d.Index && d.Skip == "" && strings.Contains(rs.Step.Apply, "breakglass.password") {
				ts.BreakGlass = true
			}
		}
		rendered = append(rendered, ts)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE proxmox_bootstrap_tokens SET steps=$2 WHERE id::text=$1`, t.ID, rendered); err != nil {
		return "", err
	}
	return script, nil
}

// runHooks runs the profile's Core-side steps for the guest; their
// answers become variables for the steps after them.
func (m *Module) runHooks(ctx context.Context, t bootToken, res *Resolved) error {
	if t.ChecksOnly {
		return nil
	}
	// A hand-made token never runs Core-side steps (a break-glass password,
	// an agent enrolment) unless WeManageIt is provisioning that guest now.
	if t.Source == "manual" {
		var running bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_provisions WHERE integration_id::text=$1 AND vmid=$2 AND status='running')`, t.Integration, t.Guest.VMID).Scan(&running)
		if !running {
			for i := range res.Steps {
				if res.Steps[i].Step.RunsOn == "core" && res.Steps[i].Skip == "" {
					res.Steps[i].Skip = "Runs in Core only while WeManageIt provisions the guest"
				}
			}
			return nil
		}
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
		values, err := h.Run(context.WithValue(ctx, tokenKey{}, t.ID), actor, g)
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
	t, err := m.tokenByDigest(ctx, strings.TrimSpace(r.Header.Get("X-WMI-Bootstrap")))
	switch {
	case err == nil && t.Finished != nil:
		platform.Error(w, 409, "This bootstrap already finished")
		return
	case err != nil || m.now().After(t.Expires) || t.Fetched == nil:
		platform.Error(w, 404, "Unknown bootstrap")
		return
	}
	ctx = tenant.With(ctx, tenant.ID(t.Tenant))
	step, err := strconv.Atoi(r.PostForm.Get("step"))
	status := r.PostForm.Get("status")
	if err != nil || step < 0 || step > 1000 || !containsString([]string{"pass", "applied", "failed", "missing", "unknown"}, status) {
		platform.Error(w, 400, "Invalid report")
		return
	}
	if step == 0 {
		// The script's last report: the token is spent.
		tag, err := m.DB.Exec(ctx, `UPDATE proxmox_bootstrap_tokens SET finished_at=$2,expires_at=$2 WHERE id::text=$1 AND finished_at IS NULL`, t.ID, m.now())
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This bootstrap already finished")
			return
		}
		if t.Provision != "" {
			go m.cleanupSnippet(context.WithoutCancel(ctx), t.Provision)
		}
		m.publishProvisioning(ctx)
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	name, known, breakGlass := "", false, false
	for _, s := range t.Steps {
		if s.Index == step {
			name, known, breakGlass = s.Name, true, s.BreakGlass
		}
	}
	if !known {
		platform.Error(w, 400, "No such step")
		return
	}
	output := truncate(r.PostForm.Get("output"), 8000)
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM proxmox_bootstrap_reports WHERE token_id::text=$1`, t.ID).Scan(&n)
	if n >= 500 {
		platform.Error(w, 429, "Too many reports")
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_bootstrap_reports(token_id,step,name,status,output,at) VALUES($1,$2,$3,$4,$5,$6)`, t.ID, step, truncate(name, 120), status, output, m.now()); err != nil {
		platform.Error(w, 500, "Could not record the report")
		return
	}
	// A new break-glass password replaces the old one only once the guest
	// says it applied it.
	if breakGlass && status == "applied" && t.Integration != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_breakglass SET secret=pending,account='root',pending='',pending_token=NULL,created_at=$3 WHERE integration_id::text=$1 AND pending_token::text=$2 AND pending<>''`, t.Integration, t.ID, m.now())
	}
	if t.Integration != "" && t.Guest.VMID > 0 {
		checks, _ := m.tokenChecks(ctx, t.ID)
		tag, _ := m.DB.Exec(ctx, `UPDATE proxmox_guest_profiles SET checks=$3,checked_at=$4 WHERE integration_id::text=$1 AND vmid=$2 AND token_id::text=$5`, t.Integration, t.Guest.VMID, checks, m.now(), t.ID)
		if tag.RowsAffected() > 0 {
			m.driftAlert(context.WithoutCancel(ctx), t.Integration, t.Guest.VMID, t.Guest.Name, checks)
		}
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
	Managed        bool        `json:"managed"`
	Profile        string      `json:"profile"`
	ProfileID      string      `json:"profileId"`
	ProfileVersion int         `json:"profileVersion"`
	Adopted        bool        `json:"adopted"`
	Checks         []Check     `json:"checks"`
	CheckedAt      *time.Time  `json:"checkedAt"`
	Server         *ServerLink `json:"server"`
	// ServerNote says why a Server with the guest's name is not linked to it.
	ServerNote string         `json:"serverNote"`
	Terminal   bool           `json:"terminal"`
	BreakGlass bool           `json:"breakGlass"`
	Exposure   map[string]any `json:"exposure"`
	// Bootstrap is how far the guest's last script got, when one was made.
	Bootstrap *BootstrapProgress `json:"bootstrap,omitempty"`
}

// BootstrapProgress is how far a guest's bootstrap script got. State is
// waiting (not fetched yet), notFetched (nothing asked for it within
// fetchGrace of the guest starting), failed (WeManageIt could not make it;
// Error says why), running, unfinished (fetched, but no last report within
// finishGrace) or finished.
type BootstrapProgress struct {
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	FetchedAt  *time.Time `json:"fetchedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

const (
	// fetchGrace is longer than a guest's first boot and its script's own
	// five minutes of trying.
	fetchGrace  = 15 * time.Minute
	finishGrace = 2 * time.Hour
)

// bootstrapProgress reads a token's progress; since is when the guest could
// first ask for its script (zero: not yet).
func bootstrapProgress(now, since time.Time, fetchError string, fetched, finished *time.Time) *BootstrapProgress {
	p := &BootstrapProgress{State: "waiting", Error: fetchError, FetchedAt: fetched, FinishedAt: finished}
	switch {
	case finished != nil:
		p.State = "finished"
	case fetched != nil && now.Sub(*fetched) > finishGrace:
		p.State = "unfinished"
	case fetched != nil:
		p.State = "running"
	case fetchError != "":
		p.State = "failed"
	case !since.IsZero() && now.Sub(since) > fetchGrace:
		p.State = "notFetched"
	}
	return p
}

func (m *Module) onboardingFor(ctx context.Context, cluster string, vmid int) Onboarding {
	o := Onboarding{Checks: []Check{}, Exposure: map[string]any{"mode": m.exposureMode(ctx, cluster, vmid)}}
	var token *string
	err := m.DB.QueryRow(ctx, `SELECT g.profile_id::text,COALESCE(p.name,''),g.profile_version,g.adopted,g.checks,g.checked_at,g.token_id::text
 FROM proxmox_guest_profiles g LEFT JOIN proxmox_profiles p ON p.id=g.profile_id WHERE g.integration_id::text=$1 AND g.vmid=$2`, cluster, vmid).
		Scan(&o.ProfileID, &o.Profile, &o.ProfileVersion, &o.Adopted, &o.Checks, &o.CheckedAt, &token)
	o.Managed = err == nil
	if token != nil {
		if checks, err := m.tokenChecks(ctx, *token); err == nil && len(checks) > 0 {
			o.Checks = checks
		}
		var made time.Time
		var fetched, finished, provisioned *time.Time
		var provision, fetchError string
		if m.DB.QueryRow(ctx, `SELECT t.created_at,t.fetched_at,t.finished_at,t.fetch_error,COALESCE(t.provision_id::text,''),p.finished_at
 FROM proxmox_bootstrap_tokens t LEFT JOIN proxmox_provisions p ON p.id=t.provision_id WHERE t.id::text=$1`, *token).
			Scan(&made, &fetched, &finished, &fetchError, &provision, &provisioned) == nil {
			if provision != "" {
				// A guest being made cannot ask before its creation ends.
				made = time.Time{}
				if provisioned != nil {
					made = *provisioned
				}
			}
			o.Bootstrap = bootstrapProgress(m.now(), made, fetchError, fetched, finished)
		}
	}
	if l, ok := m.servers(ctx, cluster)[strconv.Itoa(vmid)]; ok {
		o.Server = &l
		if m.HostAgent != nil {
			o.Terminal = m.HostAgent(ctx, l.ID)
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT true FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2 AND secret<>''`, cluster, vmid).Scan(&o.BreakGlass)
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
	o := m.onboardingFor(r.Context(), r.PathValue("id"), g.VMID)
	if o.Server == nil {
		o.ServerNote = m.serverNote(r.Context(), g.Name)
	}
	platform.JSON(w, 200, o)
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

// serverNote says what keeps the Server named like an unlinked guest from
// being linked to it, or "" when there is none.
func (m *Module) serverNote(ctx context.Context, guest string) string {
	if guest == "" {
		return ""
	}
	var name string
	var approved, revoked, host bool
	if m.DB.QueryRow(ctx, `SELECT e.name,a.approved,a.revoked,COALESCE(h.enabled,false) FROM environments e JOIN agents a ON a.id=e.id
 LEFT JOIN host_management h ON h.environment_id=e.id WHERE lower(e.name)=lower($1) ORDER BY e.id LIMIT 1`, guest).Scan(&name, &approved, &revoked, &host) != nil {
		return ""
	}
	switch {
	case revoked:
		return "The agent of Server " + name + " is revoked, so the Server is not linked to this guest."
	case !approved:
		return "Server " + name + " has enrolled and waits for approval: approve it on the Servers page to link it to this guest."
	case !host:
		return "Server " + name + " has Host Management off, so it cannot be matched to this guest: turn it on from the Server's Host tab."
	}
	return "Server " + name + " has this guest's name but is not linked to it. A new link can take a few minutes; Inventory, Matches shows the pairs that need a decision."
}

// guestRunner is how a profile's script reaches a guest: its own Server's
// agent, or, while it has none, Proxmox itself: the QEMU guest agent of a
// virtual machine, or pct exec on a container's node. So the profile that
// installs the agent can run on a guest without one. The error says what is
// missing.
func (m *Module) guestRunner(ctx context.Context, cluster string, g Guest) (func(ctx context.Context, command string, timeout int) (int, string, error), error) {
	if link, ok := m.servers(ctx, cluster)[strconv.Itoa(g.VMID)]; ok && m.HostRun != nil {
		return func(ctx context.Context, command string, timeout int) (int, string, error) {
			return m.HostRun(ctx, link.ID, command, timeout)
		}, nil
	}
	refuse := func(why string) error {
		msg := guestName(g) + " has no linked Server with an agent, and " + why
		if note := m.serverNote(ctx, g.Name); note != "" {
			msg += ". " + strings.TrimSuffix(note, ".")
		}
		return errors.New(msg)
	}
	if g.Type == "lxc" {
		set, err := m.provisionSettings(ctx)
		if err != nil {
			return nil, err
		}
		server := m.nodeServer(set, cluster, g.Node)
		if server == "" || m.HostRun == nil {
			return nil, refuse("no Server agent is mapped to node " + g.Node + " to reach the container through: map one under Provisioning, Settings, Node Agents")
		}
		return func(ctx context.Context, command string, timeout int) (int, string, error) {
			return m.nodeRun(ctx, server, fmt.Sprintf("pct exec %d -- sh -c %s", g.VMID, shellQuote(command)), timeout)
		}, nil
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return nil, refuse("the cluster could not be reached: " + err.Error())
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.Post(pctx, guestPath(g)+"/agent/ping", url.Values{}, nil); err != nil {
		return nil, refuse("its QEMU guest agent did not answer (" + err.Error() + "): start the guest, install qemu-guest-agent in it and turn on QEMU Guest Agent in its Proxmox options")
	}
	poll := m.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	return func(ctx context.Context, command string, timeout int) (int, string, error) {
		return c.guestExec(ctx, g.Node, g.VMID, []string{"sh", "-c", command}, time.Duration(timeout)*time.Second, poll)
	}, nil
}

// adopt runs a profile's checks, or chosen steps, on a guest (guestRunner
// says through what).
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
		script, _, _ := m.script(res, bootstrapOptions{CoreURL: "https://core.example.org", Token: "DRY-RUN", ChecksOnly: !in.Apply, Only: in.Only, Adopt: true}, true)
		platform.JSON(w, 200, AdoptResult{Script: script, Checks: []Check{}})
		return
	}
	if in.Apply && !confirmed(w, g, in.Confirm) {
		return
	}
	run, err := m.guestRunner(ctx, cluster, g)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// Even the checks run a script as root on the guest.
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if in.Apply && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.provisioning.adopt", "Apply "+p.Name+" to "+guestName(g)); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	// One operation at a time per guest: the adoption is recorded as one,
	// and refused while another is queued or running.
	op := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,status,requested_by,created_at)
 SELECT $1::uuid,$2::uuid,$3::text,$4::int,$5::text,$6::text,$7::text,$8::text,'running',$9::text,$10::timestamptz
 WHERE NOT EXISTS (SELECT 1 FROM proxmox_operations WHERE integration_id=$2::uuid AND vmid=$4::int AND status IN ('queued','running','approval'))
 AND NOT EXISTS (SELECT 1 FROM job_leases WHERE resource=$11::text)`,
		op, cluster, g.Node, g.VMID, g.Type, g.Name, map[bool]string{true: "adopt", false: "adopt-check"}[in.Apply], p.Name, platform.CurrentUser(r).Username, m.now(), fmt.Sprintf("proxmox:%s:%d", cluster, g.VMID))
	if err != nil {
		platform.Error(w, 500, "Could not record the adoption")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Another operation on "+guestName(g)+" is waiting or running")
		return
	}
	opStatus := "failed"
	defer func() {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_operations SET status=$2,finished_at=$3 WHERE id=$1`, op, opStatus, m.now())
	}()
	b, err := m.newBootstrap(ctx, platform.CurrentUser(r), BootstrapInput{Profile: p.ID, Integration: cluster, Guest: vars, ChecksOnly: !in.Apply, Only: in.Only, source: "adopt"})
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not make the script")
		}
		return
	}
	// An apply may update every package: as long as a creation's bootstrap.
	limit := 900
	if in.Apply {
		limit = 1800
	}
	exit, output, err := run(ctx, b.Command, limit)
	outcome := "success"
	if err != nil {
		outcome = "failure: " + err.Error()
	}
	action := map[bool]string{true: "proxmox.provisioning.adopt.apply", false: "proxmox.provisioning.adopt.check"}[in.Apply]
	platform.Audit(m.DB, r, action, fmt.Sprintf("%s/%d", cluster, g.VMID), outcome)
	if err != nil {
		platform.Error(w, 502, "The script could not be run on the guest: "+err.Error())
		return
	}
	checks, _ := m.tokenChecks(ctx, b.ID)
	opStatus = "succeeded"
	// Checks alone change nothing: the guest is not marked managed or
	// bound to the profile. An apply that finished binds it.
	if in.Apply && exit == 0 {
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_guest_profiles(id,integration_id,vmid,guest,profile_id,profile_version,token_id,adopted,checks,checked_at,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,true,$8,$9,$9)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET profile_id=EXCLUDED.profile_id,profile_version=EXCLUDED.profile_version,token_id=EXCLUDED.token_id,guest=EXCLUDED.guest,checks=EXCLUDED.checks,checked_at=EXCLUDED.checked_at`,
			platform.ID(), cluster, g.VMID, guestName(g), p.ID, p.Version, b.ID, checks, m.now())
		m.driftAlert(context.WithoutCancel(ctx), cluster, g.VMID, guestName(g), checks)
	} else if exit != 0 {
		opStatus = "failed"
	}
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

// BreakGlass is a revealed password and the account it is for; Account is
// empty for the image's own user.
type BreakGlass struct {
	Account  string `json:"account"`
	Password string `json:"password"`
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
	w.Header().Set("Cache-Control", "no-store")
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil {
		platform.Error(w, 404, "Guest not found")
		return
	}
	// At most 5 reveals an hour per person.
	var recent int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='proxmox.guest.breakglass.reveal' AND actor=$1 AND outcome='success' AND created_at > now()-interval '1 hour'`, platform.CurrentUser(r).Username).Scan(&recent)
	if recent >= 5 {
		platform.Error(w, 429, "You revealed 5 break-glass passwords in the last hour; wait before revealing another")
		return
	}
	var sealed, account string
	if err := m.DB.QueryRow(ctx, `SELECT secret,account FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2 AND secret<>''`, cluster, vmid).Scan(&sealed, &account); err != nil {
		platform.Error(w, 404, "No break-glass password is stored for this guest")
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "The password cannot be read")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.breakglass.reveal", fmt.Sprintf("%s/%d", cluster, vmid), "success", map[string]string{"reason": truncate(in.Reason, 500)}))
	platform.JSON(w, 200, BreakGlass{Account: account, Password: secret})
}

// BreakGlassHook makes a random local password for a guest and stores it
// sealed, for the profile's break-glass step ({{breakglass.password}}).
func (m *Module) BreakGlassHook() StepHook {
	return StepHook{Label: "Break-glass password", Module: "proxmox", Provides: []string{"breakglass.password"},
		Run: func(ctx context.Context, actor platform.User, g GuestVars) (map[string]string, error) {
			pw, err := randomPassword()
			if err != nil {
				return nil, err
			}
			if g.Cluster != "" && g.VMID > 0 {
				// The new password waits as pending: it replaces the stored one
				// only when the guest reports the step applied it.
				var token any
				if id, ok := ctx.Value(tokenKey{}).(string); ok {
					token = id
				}
				if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_breakglass(id,integration_id,vmid,guest,secret,pending,pending_token,created_at) VALUES($1,$2,$3,$4,'',$5,$6,$7)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET pending=EXCLUDED.pending,pending_token=EXCLUDED.pending_token,guest=EXCLUDED.guest`, platform.ID(), g.Cluster, g.VMID, g.Name, m.Vault.Seal(pw), token, m.now()); err != nil {
					return nil, errors.New("could not store the password")
				}
			}
			return map[string]string{"breakglass.password": pw}, nil
		}}
}

// forgetGuests removes what WeManageIt keeps for a guest that is gone (or,
// with vmid 0, every guest of a removed cluster): its break-glass password,
// its profile binding, and any bootstrap token still usable.
func (m *Module) forgetGuests(ctx context.Context, cluster string, vmid int) {
	ctx = context.WithoutCancel(ctx)
	for _, q := range []string{
		`DELETE FROM proxmox_breakglass WHERE integration_id::text=$1 AND ($2=0 OR vmid=$2)`,
		`DELETE FROM proxmox_guest_profiles WHERE integration_id::text=$1 AND ($2=0 OR vmid=$2)`,
		`UPDATE proxmox_bootstrap_tokens SET expires_at=now() WHERE integration_id::text=$1 AND ($2=0 OR (guest->>'vmid')::int=$2) AND expires_at>now()`,
	} {
		_, _ = m.DB.Exec(ctx, q, cluster, vmid)
	}
}

// tokenKey carries the bootstrap token a Core-side step runs for.
type tokenKey struct{}

// cleanupSnippet removes a guest's cloud-init snippet once its bootstrap
// finished: the file goes from the node and cicustom from the guest.
func (m *Module) cleanupSnippet(ctx context.Context, provision string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var cluster, node, snippet, server string
	var vmid int
	if m.DB.QueryRow(ctx, `SELECT integration_id::text,node,vmid,snippet,snippet_server FROM proxmox_provisions WHERE id::text=$1`, provision).
		Scan(&cluster, &node, &vmid, &snippet, &server) != nil || snippet == "" {
		return
	}
	if server != "" && m.HostRun != nil {
		_, _, _ = m.nodeRun(ctx, server, "rm -f -- "+shellQuote(snippet), 60)
	}
	if c, _, err := m.Connect(ctx, cluster); err == nil {
		_ = c.change(ctx, "PUT", fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid), url.Values{"delete": {"cicustom"}}, nil)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_provisions SET snippet='' WHERE id::text=$1`, provision)
}

// constantEqual compares secrets in constant time.
func constantEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
