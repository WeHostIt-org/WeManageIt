package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"wemanageit/internal/modules/environments"
)

// resourceInfo is where the API serves a kind.
type resourceInfo struct {
	name       string
	namespaced bool
}

// discover finds the resource name of a kind through API discovery.
func (m *Module) discover(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, apiVersion, kind string, cache map[string]map[string]resourceInfo) (resourceInfo, string, error) {
	base := "/apis/" + apiVersion
	if apiVersion == "v1" {
		base = "/api/v1"
	}
	kinds, ok := cache[base]
	if !ok {
		var list struct {
			Resources []struct {
				Name       string `json:"name"`
				Kind       string `json:"kind"`
				Namespaced bool   `json:"namespaced"`
			} `json:"resources"`
		}
		if err := m.request(ctx, e, c, "GET", base, "", nil, &list); err != nil {
			if notFound(err) {
				return resourceInfo{}, "", fmt.Errorf("The cluster does not serve %s", apiVersion)
			}
			return resourceInfo{}, "", err
		}
		kinds = map[string]resourceInfo{}
		for _, r := range list.Resources {
			if !strings.Contains(r.Name, "/") {
				kinds[r.Kind] = resourceInfo{r.Name, r.Namespaced}
			}
		}
		cache[base] = kinds
	}
	info, ok := kinds[kind]
	if !ok {
		return resourceInfo{}, "", fmt.Errorf("The cluster does not serve %s in %s", kind, apiVersion)
	}
	return info, base, nil
}

// objectPath is the API path of one object.
func objectPath(base string, info resourceInfo, namespace, name string) string {
	p := base
	if info.namespaced {
		p += "/namespaces/" + url.PathEscape(namespace)
	}
	return p + "/" + info.name + "/" + url.PathEscape(name)
}

func identity(o map[string]any) (apiVersion, kind, namespace, name string) {
	apiVersion, _ = o["apiVersion"].(string)
	kind, _ = o["kind"].(string)
	meta, _ := o["metadata"].(map[string]any)
	namespace, _ = meta["namespace"].(string)
	name, _ = meta["name"].(string)
	return
}

// Apply creates or updates objects in a directly connected cluster with
// server-side apply, as field manager wemanageit. Namespaces are applied
// first. Clusters reached through an agent are read-only.
func (m *Module) Apply(ctx context.Context, environmentID string, objects []map[string]any, out io.Writer) error {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	if e.Kind != "kubernetes" {
		return fmt.Errorf("%s is not a Kubernetes cluster", e.Name)
	}
	ordered := make([]map[string]any, 0, len(objects))
	for _, first := range []bool{true, false} {
		for _, o := range objects {
			if kind, _ := o["kind"].(string); (kind == "Namespace") == first {
				ordered = append(ordered, o)
			}
		}
	}
	cache := map[string]map[string]resourceInfo{}
	for _, o := range ordered {
		apiVersion, kind, namespace, name := identity(o)
		info, base, err := m.discover(ctx, e, c, apiVersion, kind, cache)
		if err != nil {
			return err
		}
		if info.namespaced && namespace == "" {
			namespace = "default"
		}
		path := objectPath(base, info, namespace, name) + "?fieldManager=wemanageit&force=true"
		if err = m.request(ctx, e, c, "PATCH", path, "application/apply-patch+yaml", o, nil); err != nil {
			return fmt.Errorf("%s %s: %w", kind, name, err)
		}
		where := ""
		if info.namespaced {
			where = " in " + namespace
		}
		fmt.Fprintf(out, "Applied %s %s%s.\n", kind, name, where)
	}
	return nil
}

// Delete removes objects in reverse order, ignoring ones already gone.
// Namespaces are deleted last, which also removes anything left in them.
func (m *Module) Delete(ctx context.Context, environmentID string, objects []map[string]any, out io.Writer) error {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	ordered := make([]map[string]any, 0, len(objects))
	for _, last := range []bool{false, true} {
		for i := len(objects) - 1; i >= 0; i-- {
			if kind, _ := objects[i]["kind"].(string); (kind == "Namespace") == last {
				ordered = append(ordered, objects[i])
			}
		}
	}
	cache := map[string]map[string]resourceInfo{}
	for _, o := range ordered {
		apiVersion, kind, namespace, name := identity(o)
		info, base, err := m.discover(ctx, e, c, apiVersion, kind, cache)
		if err != nil {
			return err
		}
		if info.namespaced && namespace == "" {
			namespace = "default"
		}
		err = m.request(ctx, e, c, "DELETE", objectPath(base, info, namespace, name)+"?propagationPolicy=Background", "", nil, nil)
		if err != nil && !notFound(err) {
			return fmt.Errorf("%s %s: %w", kind, name, err)
		}
		fmt.Fprintf(out, "Deleted %s %s.\n", kind, name)
	}
	return nil
}
