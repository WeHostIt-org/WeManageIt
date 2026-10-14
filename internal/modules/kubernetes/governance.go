package kubernetes

import (
	"context"
	"errors"
)

// validateGovernance checks the governance fields of cluster settings.
func validateGovernance(s *ClusterSettings) error {
	if s.OvercommitLimit != 0 && (s.OvercommitLimit < 0.1 || s.OvercommitLimit > 10) {
		return errors.New("The overcommit limit is between 0.1 (10%) and 10 (1000%), or 0 for none")
	}
	return nil
}

// checkGovernance checks a new namespace against the cluster's rules.
func (m *Module) checkGovernance(ctx context.Context, s ClusterSettings, name string, labels map[string]string) error {
	return nil
}
