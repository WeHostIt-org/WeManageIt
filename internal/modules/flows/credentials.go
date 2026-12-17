package flows

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"wemanageit/internal/modules/credentials"
)

// Graph nodes reach APIs with a workspace's Credentials through
// Module.Credentials (Credentials v2, connresources): a node names a
// Credential by ID and hands its requests to NodeCall.HTTP, which adds the
// secret at egress. Secrets never reach the engine, items, expressions or
// logs.

// CredentialSlot is a credential a node type takes.
type CredentialSlot struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Types    []string `json:"types,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// errNoCredentials is what nodes get when Core has no Credentials service.
var errNoCredentials = errors.New("Credentials are not available")

// nodeCreds are the Credentials one node run used, for their audit
// entries when it ends.
type nodeCreds struct {
	mu   sync.Mutex
	uses []credentials.Use
}

func (u *nodeCreds) add(use credentials.Use) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !slices.Contains(u.uses, use) {
		u.uses = append(u.uses, use)
	}
}

// credentialRef is the Credential ID a node picked for a slot: in its
// credentials, or as a parameter of the slot's name.
func credentialRef(n *Node, slot string) string {
	if ref := n.Credentials[slot]; ref != "" {
		return ref
	}
	return paramString(n, slot)
}

// use is the node's use of its slot's Credential.
func (c *NodeCall) use(slot string) (credentials.Use, error) {
	ref := credentialRef(c.Node, slot)
	if ref == "" {
		return credentials.Use{}, fmt.Errorf("choose a Credential for %s", slot)
	}
	return credentials.Use{Workspace: c.r.p.WorkspaceID, UserID: c.r.actor.ID, Job: c.r.parent,
		Flow: c.r.p.Name, Node: c.Node.Name, Credential: ref}, nil
}

// HasCredential says whether the node picked a Credential for slot.
func (c *NodeCall) HasCredential(slot string) bool { return credentialRef(c.Node, slot) != "" }

// Credential describes the node's Credential for a slot, without its
// secrets, and checks it is one of the slot's types.
func (c *NodeCall) Credential(ctx context.Context, slot string) (credentials.Info, error) {
	if c.r.m.Credentials == nil {
		return credentials.Info{}, errNoCredentials
	}
	use, err := c.use(slot)
	if err != nil {
		return credentials.Info{}, err
	}
	info, err := c.r.m.Credentials.Describe(ctx, use)
	if err != nil {
		return info, err
	}
	for _, cs := range specOf(c.Node.Type).Credentials {
		if cs.Name == slot && len(cs.Types) > 0 && !slices.Contains(cs.Types, info.Type) {
			return info, fmt.Errorf("the Credential %s is a %s; %s takes %v", info.Name, info.Type, slot, cs.Types)
		}
	}
	return info, nil
}

// HTTP sends req with the node's Credential for slot added, through the
// Credentials service's guarded client. Each Credential used is audited
// once when the node run ends.
func (c *NodeCall) HTTP(ctx context.Context, slot string, req *http.Request) (*http.Response, error) {
	if c.r.m.Credentials == nil {
		return nil, errNoCredentials
	}
	use, err := c.use(slot)
	if err != nil {
		return nil, err
	}
	if c.creds != nil {
		c.creds.add(use)
	}
	return c.r.m.Credentials.Do(ctx, use, req.WithContext(ctx))
}

// modelHTTP is HTTP for an AI node's model client: the AI policy allowed
// the call (AIGate), so the AI provider Credential may be used.
func (c *NodeCall) modelHTTP(ctx context.Context, slot string, req *http.Request) (*http.Response, error) {
	if c.r.m.Credentials == nil {
		return nil, errNoCredentials
	}
	use, err := c.use(slot)
	if err != nil {
		return nil, err
	}
	use.Purpose = credentials.PurposeAIModel
	if c.creds != nil {
		c.creds.add(use)
	}
	return c.r.m.Credentials.Do(ctx, use, req.WithContext(ctx))
}

// credentialsDone writes the audit entries for a node run's Credentials.
func (r *graphRun) credentialsDone(ctx context.Context, u *nodeCreds, err error) {
	if u == nil || r.m.Credentials == nil {
		return
	}
	u.mu.Lock()
	uses := u.uses
	u.mu.Unlock()
	for _, use := range uses {
		r.m.Credentials.Done(context.WithoutCancel(ctx), use, err)
	}
}

// addSecret hides a value a node was given in the run's records and
// output.
func (r *graphRun) addSecret(values ...string) {
	var keep []string
	for _, v := range values {
		if len(v) >= 4 {
			keep = append(keep, v)
		}
	}
	if len(keep) == 0 {
		return
	}
	if r.m.Jobs != nil {
		r.m.Jobs.Mask(context.Background(), r.parent, keep...)
	}
	r.store.mu.Lock()
	r.store.secrets = append(r.store.secrets, keep...)
	r.store.mu.Unlock()
}
