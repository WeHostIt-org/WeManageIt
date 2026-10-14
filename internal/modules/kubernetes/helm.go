package kubernetes

import "context"

// HelmSource is where WeManageIt installed a release from.
type HelmSource struct{}

// helmSource finds how WeManageIt installed a release, if it did.
func (m *Module) helmSource(ctx context.Context, env, ns, name string) *HelmSource {
	return nil
}
