package recovery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Drill isolation from production at the network level, and
// production-only credentials (WMI-1484).

// ReachEndpoint is an address and port a drill must not reach.
type ReachEndpoint struct {
	Address string
	Port    int
}

func (e ReachEndpoint) String() string {
	return netip.AddrPortFrom(netip.MustParseAddr(e.Address), uint16(e.Port)).String()
}

// Limits of a target's isolation settings.
const (
	maxEndpoints    = 32
	maxReachPorts   = 16
	maxReachTargets = 64
)

// defaultReachPorts are the ports a drill tries on the plan's Servers.
var defaultReachPorts = []int{22, 80, 443, 3306, 5432, 6379, 27017}

// Drill reach states on a run: not checked yet, shown, or not checked
// because an administrator turned the check off for the target.
const (
	reachShown = "ok"
	reachOff   = "off"
)

// checkReachSettings validates a target's isolation settings.
func checkReachSettings(in *DrillTargetInput) string {
	if in.ProductionPorts == nil {
		in.ProductionPorts = slices.Clone(defaultReachPorts)
	}
	if in.ProductionEndpoints == nil {
		in.ProductionEndpoints = []string{}
	}
	if len(in.ProductionEndpoints) > maxEndpoints {
		return fmt.Sprintf("Name at most %d production endpoints", maxEndpoints)
	}
	for i, e := range in.ProductionEndpoints {
		ap, err := netip.ParseAddrPort(strings.TrimSpace(e))
		if err != nil || ap.Port() == 0 {
			return "Production endpoints are IP addresses with a port, such as 10.0.0.20:5432: " + clip(e, 60) + " is not one"
		}
		in.ProductionEndpoints[i] = ap.String()
	}
	slices.Sort(in.ProductionEndpoints)
	in.ProductionEndpoints = slices.Compact(in.ProductionEndpoints)
	if len(in.ProductionPorts) > maxReachPorts {
		return fmt.Sprintf("Check at most %d ports on the plan's Servers", maxReachPorts)
	}
	for _, p := range in.ProductionPorts {
		if p < 1 || p > 65535 {
			return "Ports are 1 to 65535"
		}
	}
	slices.Sort(in.ProductionPorts)
	in.ProductionPorts = slices.Compact(in.ProductionPorts)
	return ""
}

// planServers are the Servers a definition names or runs its services on:
// production, which a drill must not reach.
func (m *Module) planServers(ctx context.Context, t int64, d Definition) []string {
	out := targets(d)
	f, err := m.facts(ctx, t)
	if err != nil {
		return out
	}
	for _, p := range d.steps() {
		for _, sf := range f.Services {
			if p.Step.Service != "" && sf.Key == p.Step.Service && sf.ServerID != "" && !slices.Contains(out, sf.ServerID) {
				out = append(out, sf.ServerID)
			}
		}
	}
	return out
}

// reachEndpoints are what a drill on the target must not reach: the plan's
// Servers on the target's ports, at the addresses their agents connect
// from, and the endpoints the administrator listed. The drill's own Server
// is left out.
func (m *Module) reachEndpoints(ctx context.Context, t int64, tg drillTargetRow, d Definition, drillServer string) []ReachEndpoint {
	out := []ReachEndpoint{}
	seen := map[ReachEndpoint]bool{}
	add := func(e ReachEndpoint) {
		if !seen[e] && len(out) < maxReachTargets {
			seen[e] = true
			out = append(out, e)
		}
	}
	own := ""
	servers := slices.DeleteFunc(m.planServers(ctx, t, d), func(s string) bool { return s == drillServer })
	if m.PeerAddresses != nil {
		addrs := m.PeerAddresses(ctx, append(slices.Clone(servers), drillServer))
		own = addrs[drillServer]
		for _, s := range servers {
			a, err := netip.ParseAddr(addrs[s])
			if err != nil || addrs[s] == own {
				continue
			}
			for _, p := range tg.ProductionPorts {
				add(ReachEndpoint{Address: a.Unmap().String(), Port: p})
			}
		}
	}
	for _, e := range tg.ProductionEndpoints {
		if ap, err := netip.ParseAddrPort(e); err == nil && ap.Addr().String() != own {
			add(ReachEndpoint{Address: ap.Addr().Unmap().String(), Port: int(ap.Port())})
		}
	}
	return out
}

// checkReach shows, once before a drill's first step, that its Server
// cannot open a connection to production. It answers why the drill must
// stop, or "".
func (m *Module) checkReach(ctx context.Context, t int64, run *runRow) string {
	if run.DrillReach != "" {
		return ""
	}
	tg, err := m.loadDrillTarget(ctx, m.DB, t, run.DrillTarget)
	if err != nil {
		return "the drill target is not found"
	}
	record := func(state, msg string) {
		_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_reach=$3 WHERE tenant_id=$1 AND id::text=$2 AND drill_reach=''`, t, run.ID, state)
		run.DrillReach = state
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "drill.isolation", "", msg)
	}
	if !tg.ReachCheck {
		record(reachOff, "Network isolation was not checked: an administrator turned the check off for this drill target")
		return ""
	}
	if m.Reach == nil {
		return "network isolation cannot be shown: this edition cannot check what the drill's Server reaches"
	}
	list := m.reachEndpoints(ctx, t, tg, run.def, run.DrillServer)
	if len(list) == 0 {
		return "network isolation cannot be shown: no production endpoint is known to check (the plan's Servers' agents reach Core through a proxy, or the plan names none); list them on the drill target"
	}
	reachable, checked, err := m.Reach(ctx, run.DrillServer, list)
	if err != nil {
		return "network isolation cannot be shown: " + lowerFirst(err.Error())
	}
	if len(reachable) > 0 {
		names := make([]string, 0, len(reachable))
		for _, e := range reachable {
			names = append(names, e.String())
		}
		return "the drill's Server can reach production at " + strings.Join(names, ", ")
	}
	if checked == 0 {
		return "network isolation cannot be shown: the drill's Server tried none of the production endpoints"
	}
	record(reachShown, fmt.Sprintf("Network isolation shown: none of %d production endpoints answered from the drill's Server", checked))
	return ""
}

// ProductionLists are what serves production only, by ID: credentials,
// backup repositories, Proxmox integrations and Cloud connections. Drills
// never use them.
type ProductionLists struct {
	Credentials      []string `json:"credentials"`
	Repositories     []string `json:"repositories"`
	Integrations     []string `json:"integrations"`
	CloudConnections []string `json:"cloudConnections"`
}

// ProductionOptionLists are what an administrator may mark production-only.
type ProductionOptionLists struct {
	Credentials      []CatalogEntry `json:"credentials"`
	Repositories     []CatalogEntry `json:"repositories"`
	Integrations     []CatalogEntry `json:"integrations"`
	CloudConnections []CatalogEntry `json:"cloudConnections"`
}

func (l *ProductionLists) fill() {
	for _, p := range []*[]string{&l.Credentials, &l.Repositories, &l.Integrations, &l.CloudConnections} {
		if *p == nil {
			*p = []string{}
		}
	}
}

func (o *ProductionOptionLists) fill() {
	for _, p := range []*[]CatalogEntry{&o.Credentials, &o.Repositories, &o.Integrations, &o.CloudConnections} {
		if *p == nil {
			*p = []CatalogEntry{}
		}
	}
}

// ProductionCredentials are the production-only lists, with what can be
// chosen.
type ProductionCredentials struct {
	ProductionLists
	Options   ProductionOptionLists `json:"options"`
	CanManage bool                  `json:"canManage"`
	Version   int                   `json:"version"`
}

// ProductionCredentialsInput replaces the lists.
type ProductionCredentialsInput struct {
	ProductionLists
	Version int `json:"version"`
}

func (m *Module) productionLists(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64) (l ProductionLists, version int, err error) {
	err = q.QueryRow(ctx, `SELECT credentials,repositories,integrations,cloud_connections,version FROM recovery_production_credentials WHERE tenant_id=$1`, t).Scan(
		&l.Credentials, &l.Repositories, &l.Integrations, &l.CloudConnections, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	l.fill()
	return l, version, err
}

// productionProblems lists the steps a drill may not run because they
// would use a production-only credential or Proxmox integration, or hand
// the drill target the credentials of a production-only backup
// repository, and a drill target on a production-only Cloud connection.
func (m *Module) productionProblems(ctx context.Context, t int64, d Definition, tg drillTargetRow) []string {
	l, _, err := m.productionLists(ctx, m.DB, t)
	if err != nil {
		return []string{"The production-only credentials could not be read, so a drill cannot be shown to stay away from them"}
	}
	out := []string{}
	if tg.Kind == TargetCloud && slices.Contains(l.CloudConnections, tg.CloudConnection) {
		out = append(out, "The drill target's Cloud connection is production-only, so drills cannot make servers on it")
	}
	for _, p := range d.steps() {
		s := p.Step
		if s.Credential != "" && slices.Contains(l.Credentials, s.Credential) {
			out = append(out, s.Title+": its credential is production-only, so it cannot be used in a drill")
		}
		if s.Type == StepVerify && s.Probe == ProbeProxmox && slices.Contains(l.Integrations, s.Cluster) {
			out = append(out, s.Title+": its Proxmox integration is production-only, so a drill does not restore to it")
		}
		if s.RestoresBackup() && len(l.Repositories) > 0 && m.PolicyRepositories != nil {
			for _, r := range m.PolicyRepositories(ctx, s.Backup) {
				if slices.Contains(l.Repositories, r) {
					out = append(out, s.Title+": its backup policy uses a production-only repository, whose credentials a drill would hand to the drill target")
					break
				}
			}
		}
	}
	return out
}

// snapshotProblem refuses, as a drill step starts, a restore from a backup
// whose own repository is production-only (the policy may have changed
// repositories since the backup was made).
func (m *Module) snapshotProblem(ctx context.Context, t int64, run runRow, s Step) string {
	if !s.RestoresBackup() || m.SnapshotRepository == nil {
		return ""
	}
	var snap string
	if m.DB.QueryRow(ctx, `SELECT snapshot FROM recovery_run_steps WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`, t, run.ID, s.ID).Scan(&snap) != nil || snap == "" {
		return ""
	}
	l, _, err := m.productionLists(ctx, m.DB, t)
	if err != nil {
		return "the production-only credentials could not be read"
	}
	if repo := m.SnapshotRepository(ctx, snap); repo != "" && slices.Contains(l.Repositories, repo) {
		return "the backup it restores is in a production-only repository, whose credentials a drill would hand to the drill target"
	}
	return ""
}

func (m *Module) productionOptions(ctx context.Context) ProductionOptionLists {
	var o ProductionOptionLists
	if m.ProductionOptions != nil {
		o = m.ProductionOptions(ctx)
	}
	o.fill()
	return o
}

func (m *Module) getProductionCredentials(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		platform.Error(w, 403, "Production-only credentials need an administrator")
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	var out ProductionCredentials
	var err error
	out.ProductionLists, out.Version, err = m.productionLists(ctx, m.DB, t)
	if err != nil {
		platform.Error(w, 500, "Could not load the production-only credentials")
		return
	}
	out.Options = m.productionOptions(ctx)
	out.CanManage = true
	platform.JSON(w, 200, out)
}

// putProductionCredentials replaces the lists. Only an administrator does,
// after a recent sign-in: taking one off lets drills use it.
func (m *Module) putProductionCredentials(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		platform.Error(w, 403, "Production-only credentials need an administrator")
		return
	}
	var in ProductionCredentialsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	opts := m.productionOptions(ctx)
	clean := func(ids []string, opts []CatalogEntry, what string) ([]string, string) {
		out := []string{}
		if len(ids) > 500 {
			return nil, "Too many " + what
		}
		for _, id := range ids {
			if !slices.ContainsFunc(opts, func(e CatalogEntry) bool { return e.ID == id }) {
				return nil, "Unknown " + strings.TrimSuffix(what, "s") + ": " + clip(id, 60)
			}
			out = append(out, id)
		}
		slices.Sort(out)
		return slices.Compact(out), ""
	}
	var why string
	var l ProductionLists
	for _, x := range []struct {
		in   []string
		opts []CatalogEntry
		out  *[]string
		what string
	}{{in.Credentials, opts.Credentials, &l.Credentials, "credentials"}, {in.Repositories, opts.Repositories, &l.Repositories, "repositories"},
		{in.Integrations, opts.Integrations, &l.Integrations, "Proxmox integrations"}, {in.CloudConnections, opts.CloudConnections, &l.CloudConnections, "Cloud connections"}} {
		if why == "" {
			*x.out, why = clean(x.in, x.opts, x.what)
		}
	}
	if why != "" {
		platform.Error(w, 400, why)
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	defer tx.Rollback(ctx)
	old, version, err := m.productionLists(ctx, tx, t)
	if err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	if version != in.Version {
		platform.Error(w, 409, "Someone else changed the production-only credentials; reload and try again")
		return
	}
	tag, err := tx.Exec(ctx, `INSERT INTO recovery_production_credentials(tenant_id,credentials,repositories,integrations,cloud_connections,version,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,1,$6,$7)
 ON CONFLICT (tenant_id) DO UPDATE SET credentials=EXCLUDED.credentials,repositories=EXCLUDED.repositories,integrations=EXCLUDED.integrations,cloud_connections=EXCLUDED.cloud_connections,
 version=recovery_production_credentials.version+1,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at WHERE recovery_production_credentials.version=$8`,
		t, l.Credentials, l.Repositories, l.Integrations, l.CloudConnections, u.Username, m.now(), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the production-only credentials; reload and try again")
		return
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.production-credentials.update", "recovery", "success", old, l); err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	m.publishDrills(ctx)
	m.getProductionCredentials(w, r)
}
