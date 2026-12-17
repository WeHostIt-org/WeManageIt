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
	p, err := m.policy(ctx, nil)
	if err != nil {
		return refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
	}
	if p.KillSwitch {
		return refuse("kill switch", "every AI call is stopped by the kill switch in Artificial Intelligence → Policy")
	}
	if c.Feature == "flows" && c.WorkspaceCredential && p.FlowsMode == "credentials" {
		// An administrator kept Flows' own Credentials working.
		return nil
	}
	prov, ok := llm.ProviderOf(c.Provider)
	if !ok {
		return refuse("unknown provider", "%s is not an AI provider", c.Provider)
	}
	if m.HasRight == nil || c.UserID == "" || !m.HasRight(ctx, c.UserID, RightUse) {
		return refuse("Use AI right", "this needs the Use AI right (ai.use); ask an administrator to grant it")
	}
	pp, err := m.providerPolicy(ctx, c.Provider)
	if err != nil {
		return refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
	}
	if pp.KeyMode == KeyDisabled {
		return refuse(prov.Title+" disabled", "%s is disabled in Artificial Intelligence → Policy", prov.Title)
	}
	local := isLocal(pp)
	if c.Endpoint != "" {
		// A Flow's Credential names its own address: it is local only when
		// it is on the private network.
		local = LocalCapable(c.Provider) && m.privateEndpoint(ctx, c.Endpoint)
	}
	if !local {
		switch pp.CloudMode {
		case "all":
		case "groups":
			in, err := m.inAnyGroup(ctx, c.UserID, pp.Groups)
			if err != nil {
				return refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
			}
			if !in {
				return refuse("cloud use for "+prov.Title, "%s is a cloud provider enabled only for chosen groups, and you are in none of them; an administrator can change this in Artificial Intelligence → Policy", prov.Title)
			}
		default:
			return refuse("local only", "%s is a cloud provider, and cloud providers are off until an administrator enables them in Artificial Intelligence → Policy", prov.Title)
		}
	}
	if c.Model != "" && len(pp.Models) > 0 && !slices.Contains(pp.Models, c.Model) {
		return refuse("allowed models for "+prov.Title, "%s is not one of the models allowed for %s", c.Model, prov.Title)
	}
	return nil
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
		return probe.IsPrivate(ip) && !probe.IsMetadata(ip)
	}
	found, err := m.lookup(ctx, host)
	if err != nil || len(found) == 0 {
		return false
	}
	for _, f := range found {
		ip, err := netip.ParseAddr(f)
		if err != nil || !probe.IsPrivate(ip) || probe.IsMetadata(ip) {
			return false
		}
	}
	return true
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

// Allow decides a Flow's call.
func (g FlowGate) Allow(ctx context.Context, userID, provider, endpoint, model string) error {
	return g.M.Authorize(ctx, Call{UserID: userID, Provider: provider, Endpoint: endpoint, Model: model, Feature: "flows", WorkspaceCredential: true})
}

// Charge refuses a call once the person used up a limit.
func (g FlowGate) Charge(ctx context.Context, userID, provider string) error {
	return g.M.Charge(ctx, userID, provider)
}

// Record counts a Flow's call against the person.
func (g FlowGate) Record(ctx context.Context, userID, provider, model string, u llm.Usage, micros int64, priced bool) {
	g.M.Record(ctx, userID, provider, model, "flows", u, micros, priced)
}
