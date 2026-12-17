package connresources

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"wemanageit/internal/modules/credentials"
)

// Flow nodes that talk to a service with Core's own drivers (Database,
// Object Storage, Send Email, and the protocol nodes such as Redis) take a Connection Resource in their
// credential slot instead of a Credential: Core opens it for the run as
// the run's user, who needs use access, and hides its secrets in the
// run's output. Each node run's use is audited once, as credential.use,
// by Done.

// Module opens Connection Resources for those nodes.
var _ credentials.Resources = (*Module)(nil)

// NodeResourceTypes are the Connection Resource types node credential
// slots may name.
var NodeResourceTypes = []string{"postgresql", "mysql", "mssql", "s3", "smtp", "redis", "mongodb", "oracledb", "kafka", "amqp", "mqtt"}

// IsNodeResourceType reports whether a type is one of NodeResourceTypes.
func IsNodeResourceType(name string) bool { return slices.Contains(NodeResourceTypes, name) }

// Resource opens a node's Connection Resource (credentials.Resources).
func (m *Module) Resource(ctx context.Context, use credentials.Use, kinds ...string) (credentials.Resource, error) {
	u, err := m.user(ctx, use.UserID)
	if err != nil {
		return credentials.Resource{}, m.refuse(ctx, use, u, "", err)
	}
	var name, kind string
	if m.DB.QueryRow(ctx, `SELECT name,type FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`, use.Credential, use.Workspace).Scan(&name, &kind) != nil {
		return credentials.Resource{}, m.refuse(ctx, use, u, "", errors.New("No such connection resource in this workspace"))
	}
	if len(kinds) > 0 && !slices.Contains(kinds, kind) {
		return credentials.Resource{}, m.refuse(ctx, use, u, "", fmt.Errorf("Resource %s is a %s resource; this node takes %v", name, kind, kinds))
	}
	if credentials.IsAIType(kind) {
		return credentials.Resource{}, m.refuse(ctx, use, u, "", credentials.AIRefusal(name))
	}
	// resolve checks use access, follows references and masks the secrets.
	v, _, err := m.resolve(ctx, use.Workspace, u, use.Job, name, nil)
	if err != nil {
		return credentials.Resource{}, m.refuse(ctx, use, u, "", err)
	}
	m.count(use, text(v, "host"), false)
	var adminSaved bool
	_ = m.DB.QueryRow(ctx, `SELECT admin_saved FROM credential_state WHERE resource_id::text=$1`, use.Credential).Scan(&adminSaved)
	return credentials.Resource{ID: use.Credential, Name: name, Type: kind, Values: v, AdminSaved: adminSaved}, nil
}

// MayUse reports whether a person may use a resource (use access)
// without reading it, for checks of live sessions that use it.
func (m *Module) MayUse(ctx context.Context, userID, workspace, id string) error {
	u, err := m.user(ctx, userID)
	if err != nil {
		return errors.New("The account is no longer active")
	}
	var one int
	if m.DB.QueryRow(ctx, `SELECT 1 FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`, id, workspace).Scan(&one) != nil {
		return errors.New("The Credential is gone")
	}
	if m.level(ctx, u, id) < 2 {
		return errors.New("You may no longer use the connection's Credential")
	}
	return nil
}

// Connect opens a database resource (credentials.Resources).
func (m *Module) Connect(ctx context.Context, use credentials.Use, r credentials.Resource) (string, string, error) {
	if _, ok := dialects[r.Type]; !ok {
		return "", "", fmt.Errorf("Resource %s is a %s resource, not a database", r.Name, r.Type)
	}
	c, err := m.connect(ctx, r.Type, r.Values)
	if err != nil {
		m.count(use, "", true)
		return "", "", errors.New(scrub(err.Error(), r.Values))
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, use.Job, c.DSN, c.Token)
	}
	return c.DSN, c.Token, nil
}
