package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// Refusal is an AI call the policy refused. Policy names the rule that
// decided, in words people see.
type Refusal struct {
	Policy  string
	Message string
}

func (r *Refusal) Error() string { return r.Message }

// ErrRefused matches every Refusal with errors.Is.
var ErrRefused = errors.New("refused by the AI policy")

func (r *Refusal) Is(target error) bool { return target == ErrRefused }

func refuse(policy, format string, args ...any) error {
	return &Refusal{Policy: policy, Message: fmt.Sprintf("Refused by the AI policy (%s): ", policy) + fmt.Sprintf(format, args...)}
}

// Call is one AI call to decide.
type Call struct {
	UserID   string
	Provider string
	// Endpoint is the address the call goes to; empty is the provider
	// policy's.
	Endpoint string
	Model    string
	// Feature is flows, test (a connection test or model list) or, in
	// later phases, the assistant and helpers.
	Feature string
	// WorkspaceCredential says a Flow calls with a workspace Credential.
	WorkspaceCredential bool
}

// Authorize decides one AI call: the kill switch, Flows' own mode, the
// Use AI right, the provider's key mode, whether it is local or cloud and
// whom cloud use is enabled for, and the model allow-list. It fails
// closed: a policy that cannot be read refuses.
func (m *Module) Authorize(ctx context.Context, c Call) error {
	_, err := m.authorize(ctx, c)
	return err
}

// authorize is Authorize, also saying whether the call was allowed as a
// local one: then the caller must dial private addresses only, so a name
// that resolves elsewhere at dial time cannot reach a cloud address the
// policy did not allow.
//
// Work inside a tenant other than the platform follows the platform's
// policy until the AI area opens inside tenants: the platform's kill
// switch, and only providers the platform allows in tenants (Allow In
// Tenants, off by default). Usage stays counted per tenant.
func (m *Module) authorize(ctx context.Context, c Call) (bool, error) {
	inTenant := tenant.Of(ctx) != tenant.Platform
	pctx := ctx
	if inTenant {
		pctx = tenant.AsPlatform(ctx)
	}
	unavailable := refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
	p, err := m.policy(pctx, nil)
	if err != nil {
		return false, unavailable
	}
	if p.KillSwitch {
		return false, refuse("kill switch", "every AI call is stopped by the kill switch in Artificial Intelligence → Policy")
	}
	prov, ok := llm.ProviderOf(c.Provider)
	if !ok {
		return false, refuse("unknown provider", "%s is not an AI provider", c.Provider)
	}
	pp, err := m.providerPolicy(pctx, c.Provider)
	if err != nil {
		return false, unavailable
	}
	// Disabled wins over everything, Flows' kept Credentials included.
	if pp.KeyMode == KeyDisabled {
		return false, refuse(prov.Title+" disabled", "%s is disabled in Artificial Intelligence → Policy", prov.Title)
	}
	if inTenant {
		if !pp.AllowTenants {
			return false, refuse("not allowed in tenants", "%s is not allowed for tenants' work; a platform administrator can turn on Allow In Tenants for it in Artificial Intelligence → Providers", prov.Title)
		}
	} else if m.HasRight == nil || c.UserID == "" || !m.HasRight(ctx, c.UserID, RightUse) {
		return false, refuse("Use AI right", "this needs the Use AI right (ai.use); ask an administrator to grant it")
	}
	local := isLocal(pp)
	if c.Endpoint != "" {
		// A Flow's Credential names its own address: it is local only when
		// it is on the private network.
		local = LocalCapable(c.Provider) && m.privateEndpoint(ctx, c.Endpoint)
	}
	if c.Feature == "flows" && c.WorkspaceCredential && p.FlowsMode == "credentials" {
		// An administrator kept Flows' own Credentials working: cloud use and
		// the model allow-list do not apply to them.
		return false, nil
	}
	if !local {
		switch pp.CloudMode {
		case "all":
		case "groups":
			if inTenant {
				// Tenants' people are not in the platform's groups.
				return false, refuse("cloud use for "+prov.Title, "%s is enabled only for chosen groups of the platform, not for tenants' work", prov.Title)
			}
			in, err := m.inAnyGroup(ctx, c.UserID, pp.Groups)
			if err != nil {
				return false, unavailable
			}
			if !in {
				return false, refuse("cloud use for "+prov.Title, "%s is a cloud provider enabled only for chosen groups, and you are in none of them; an administrator can change this in Artificial Intelligence → Policy", prov.Title)
			}
		default:
			return false, refuse("local only", "%s is a cloud provider, and cloud providers are off until an administrator enables them in Artificial Intelligence → Policy", prov.Title)
		}
	}
	if c.Model != "" && len(pp.Models) > 0 && !slices.Contains(pp.Models, c.Model) {
		return false, refuse("allowed models for "+prov.Title, "%s is not one of the models allowed for %s", c.Model, prov.Title)
	}
	// A call classed as local dials private addresses only.
	return local, nil
}

// privateEndpoint says an address is on the private network: an address
// literal that is private, or a name that resolves only to private
// addresses. Metadata addresses never are.
func (m *Module) privateEndpoint(ctx context.Context, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return localAddr(ip)
	}
	found, err := m.lookup(ctx, host)
	if err != nil || len(found) == 0 {
		return false
	}
	for _, f := range found {
		ip, err := netip.ParseAddr(f)
		if err != nil || !localAddr(ip) {
			return false
		}
	}
	return true
}

// localAddr says an address may serve a local provider: private or
// loopback, never link-local (which holds cloud metadata services and
// auto-configured neighbours) and never a metadata address.
func localAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return probe.IsPrivate(ip) && !probe.IsMetadata(ip) && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast()
}

// inAnyGroup says whether a person is a member of one of the groups.
func (m *Module) inAnyGroup(ctx context.Context, userID string, groups []string) (bool, error) {
	if len(groups) == 0 {
		return false, nil
	}
	var in bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_group_members WHERE user_id::text=$1 AND group_id::text=ANY($2) AND tenant_id=$3)`,
		userID, groups, tid(ctx)).Scan(&in)
	return in, err
}

// groupsOf lists a person's groups in the tenant.
func (m *Module) groupsOf(ctx context.Context, userID string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1 AND tenant_id=$2`, userID, tid(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var g string
		if rows.Scan(&g) == nil {
			out = append(out, g)
		}
	}
	return out, rows.Err()
}

// Stopped says whether the kill switch is on, for AI MCP access; it fails
// closed.
func (m *Module) Stopped(ctx context.Context) error {
	p, err := m.policy(ctx, nil)
	if err != nil {
		return refuse("policy unavailable", "the AI policy could not be read, so AI access is refused")
	}
	if p.KillSwitch {
		return refuse("kill switch", "AI access is stopped by the kill switch in Artificial Intelligence → Policy")
	}
	return nil
}

// hostOf is a URL's host, for messages.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	h, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		return strings.ToLower(u.Host)
	}
	return strings.ToLower(h)
}

// FlowGate is the policy as Flows ask it (flows.AIGate): calls through a
// workspace's Credentials, counted against the person they are made for.
type FlowGate struct{ M *Module }

// Allow decides a Flow's call; privateOnly says the call was classed as
// local, so it must dial private addresses only.
func (g FlowGate) Allow(ctx context.Context, userID, provider, endpoint, model string) (privateOnly bool, err error) {
	return g.M.authorize(ctx, Call{UserID: userID, Provider: provider, Endpoint: endpoint, Model: model, Feature: "flows", WorkspaceCredential: true})
}

// Charge refuses a call once the person used up a limit; release ends the
// call's hold on the person's limits once its use is recorded.
func (g FlowGate) Charge(ctx context.Context, userID, provider string, priced bool) (release func(), err error) {
	return g.M.Charge(ctx, userID, provider, priced)
}

// Record counts a Flow's call against the person.
func (g FlowGate) Record(ctx context.Context, userID, provider, model string, u llm.Usage, micros int64, priced bool) {
	g.M.Record(ctx, userID, provider, model, "flows", u, micros, priced)
}
