package platform

import "context"

// AIPrincipal is an AI client acting for a person (docs/MCP.md): an AI key
// or an OAuth grant. It reaches only the MCP endpoint, acts as the person
// with their own rights, and is narrowed further by its tier and scopes;
// it can never approve its own acts.
type AIPrincipal struct {
	// Kind is key or oauth.
	Kind string
	// ID is the key's or the grant's ID.
	ID     string
	UserID string
	// Client is the name the client was given or registered with.
	Client string
	// Tier is read, propose or act.
	Tier string
	// Workspaces and Domains narrow the client; empty is every one the
	// person may use.
	Workspaces []string
	Domains    []string
	// OtherAreas lets a client limited to workspaces still use the tools
	// that cannot be limited to a workspace (alerts, servers, logs and the
	// like). Off by default: such a client gets only workspace tools.
	OtherAreas bool
	// Local says the model reading what tools return runs on the private
	// network: only the assistant on a local provider. AI clients are never
	// local, because WeManageIt cannot see their model.
	Local bool
}

type aiPrincipalKey struct{}

// WithAIPrincipal records the AI client a request authenticated as.
func WithAIPrincipal(ctx context.Context, p AIPrincipal) context.Context {
	return context.WithValue(ctx, aiPrincipalKey{}, p)
}

// AIPrincipalFrom is the request's AI client, when it came from one.
func AIPrincipalFrom(ctx context.Context) (AIPrincipal, bool) {
	p, ok := ctx.Value(aiPrincipalKey{}).(AIPrincipal)
	return p, ok
}
