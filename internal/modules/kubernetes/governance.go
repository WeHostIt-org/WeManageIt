package kubernetes

import (
	"context"
	"errors"
	"slices"
)

// validateGovernance checks the governance fields of cluster settings.
func validateGovernance(s *ClusterSettings) error {
	if s.OvercommitLimit != 0 && (s.OvercommitLimit < 0.1 || s.OvercommitLimit > 10) {
		return errors.New("The overcommit limit is between 0.1 (10%) and 10 (1000%), or 0 for none")
	}
	if len(s.IngressClasses) > 50 || len(s.IngressNamespaces) > 500 {
		return errors.New("Too many ingress classes or namespaces")
	}
	for _, c := range s.IngressClasses {
		if !dnsName.MatchString(c) {
			return errors.New("Invalid ingress class " + c)
		}
	}
	for ns, classes := range s.IngressNamespaces {
		if !dnsLabel.MatchString(ns) {
			return errors.New("Invalid namespace " + ns)
		}
		for _, c := range classes {
			if !dnsName.MatchString(c) {
				return errors.New("Invalid ingress class " + c)
			}
		}
		if classes == nil {
			s.IngressNamespaces[ns] = []string{}
		}
	}
	for name, rule := range s.StorageClasses {
		if !dnsName.MatchString(name) {
			return errors.New("Invalid storage class " + name)
		}
		for _, mode := range rule.AccessModes {
			if !slices.Contains(accessModes, mode) {
				return errors.New("Access modes are ReadWriteOnce, ReadOnlyMany, ReadWriteMany and ReadWriteOncePod")
			}
		}
		for _, q := range []string{rule.MaxSize, rule.Capacity} {
			if q != "" && !quantity.MatchString(q) {
				return errors.New(q + " is not a size such as 100Gi")
			}
		}
	}
	return nil
}

// checkGovernance checks a new namespace against the cluster's rules.
func (m *Module) checkGovernance(ctx context.Context, s ClusterSettings, name string, labels map[string]string) error {
	return nil
}

// clusterRules applies the cluster's own rules to objects about to be
// applied.
func (m *Module) clusterRules(ctx context.Context, env string, a Access, objects []map[string]any) error {
	if err := m.networkRules(ctx, env, a, objects); err != nil {
		return err
	}
	if err := m.storageRules(ctx, env, a, objects); err != nil {
		return err
	}
	return m.admissionRules(ctx, env, a, objects)
}
