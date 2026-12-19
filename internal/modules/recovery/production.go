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

// ProductionCredentials are the credentials and backup repositories that
// serve production only: drills never use them.
type ProductionCredentials struct {
	Credentials  []string `json:"credentials"`
	Repositories []string `json:"repositories"`
	Options      struct {
		Credentials  []CatalogEntry `json:"credentials"`
		Repositories []CatalogEntry `json:"repositories"`
	} `json:"options"`
	CanManage bool `json:"canManage"`
	Version   int  `json:"version"`
}

// ProductionCredentialsInput replaces both lists.
type ProductionCredentialsInput struct {
	Credentials  []string `json:"credentials"`
	Repositories []string `json:"repositories"`
	Version      int      `json:"version"`
}

func (m *Module) productionLists(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64) (creds, repos []string, version int, err error) {
	err = q.QueryRow(ctx, `SELECT credentials,repositories,version FROM recovery_production_credentials WHERE tenant_id=$1`, t).Scan(&creds, &repos, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, []string{}, 0, nil
	}
	return creds, repos, version, err
}

// productionProblems lists the steps a drill may not run because they
// would use a production-only credential, or hand the drill target the
// credentials of a production-only backup repository.
func (m *Module) productionProblems(ctx context.Context, t int64, d Definition) []string {
	creds, repos, _, err := m.productionLists(ctx, m.DB, t)
	if err != nil {
		return []string{"The production-only credentials could not be read, so a drill cannot be shown to stay away from them"}
	}
	out := []string{}
	for _, p := range d.steps() {
		s := p.Step
		if s.Credential != "" && slices.Contains(creds, s.Credential) {
			out = append(out, s.Title+": its credential is production-only, so it cannot be used in a drill")
		}
		if s.RestoresBackup() && len(repos) > 0 && m.PolicyRepositories != nil {
			for _, r := range m.PolicyRepositories(ctx, s.Backup) {
				if slices.Contains(repos, r) {
					out = append(out, s.Title+": its backup policy uses a production-only repository, whose credentials a drill would hand to the drill target")
					break
				}
			}
		}
	}
	return out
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
	out.Credentials, out.Repositories, out.Version, err = m.productionLists(ctx, m.DB, t)
	if err != nil {
		platform.Error(w, 500, "Could not load the production-only credentials")
		return
	}
	out.Options.Credentials, out.Options.Repositories = []CatalogEntry{}, []CatalogEntry{}
	if m.ProductionOptions != nil {
		out.Options.Credentials, out.Options.Repositories = m.ProductionOptions(ctx)
	}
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
	var credOpts, repoOpts []CatalogEntry
	if m.ProductionOptions != nil {
		credOpts, repoOpts = m.ProductionOptions(ctx)
	}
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
	creds, why := clean(in.Credentials, credOpts, "credentials")
	if why == "" {
		in.Repositories, why = clean(in.Repositories, repoOpts, "repositories")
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
	oldCreds, oldRepos, version, err := m.productionLists(ctx, tx, t)
	if err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	if version != in.Version {
		platform.Error(w, 409, "Someone else changed the production-only credentials; reload and try again")
		return
	}
	tag, err := tx.Exec(ctx, `INSERT INTO recovery_production_credentials(tenant_id,credentials,repositories,version,updated_by,updated_at) VALUES($1,$2,$3,1,$4,$5)
 ON CONFLICT (tenant_id) DO UPDATE SET credentials=EXCLUDED.credentials,repositories=EXCLUDED.repositories,version=recovery_production_credentials.version+1,
 updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at WHERE recovery_production_credentials.version=$6`, t, creds, in.Repositories, u.Username, m.now(), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the production-only credentials")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the production-only credentials; reload and try again")
		return
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.production-credentials.update", "recovery", "success",
		map[string]any{"credentials": oldCreds, "repositories": oldRepos}, map[string]any{"credentials": creds, "repositories": in.Repositories}); err != nil {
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
