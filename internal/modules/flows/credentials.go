package flows

import (
	"context"

	"wemanageit/internal/platform"
)

// Credentials resolves the credentials graph nodes name, for a run;
// Credentials v2 (MR 7) provides it.
type Credentials interface {
	// Resolve returns the credential ref names in a workspace, for the
	// actor, when it is one of types (any type when types is empty).
	Resolve(ctx context.Context, workspaceID string, actor platform.User, ref string, types []string) (Credential, error)
}

// Credential is a resolved credential. Fields are secret: the engine
// masks every value in the run's records and output and never stores
// them.
type Credential struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	Fields map[string]string `json:"-"`
}

// CredentialSlot is a credential a node type takes.
type CredentialSlot struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Types    []string `json:"types,omitempty"`
	Required bool     `json:"required,omitempty"`
}
