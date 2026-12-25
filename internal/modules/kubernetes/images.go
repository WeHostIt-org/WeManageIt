package kubernetes

import (
	"context"
	"slices"
	"strings"
)

// podLists are the fields of a pod's specification that list containers,
// wherever a kind keeps its pod template.
var podLists = []string{"containers", "initContainers", "ephemeralContainers"}

// images lists the images an object, or a patch of one, runs, once each.
func images(v any) []string {
	out := []string{}
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	container := func(v any) {
		if c, ok := v.(map[string]any); ok {
			add(c["image"])
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, field := range podLists {
				if l, ok := x[field].([]any); ok {
					for _, c := range l {
						container(c)
					}
				}
			}
			// A JSON patch names the field it changes in its path.
			if path, ok := x["path"].(string); ok && x["op"] != nil {
				parts := strings.Split(path, "/")
				last := parts[len(parts)-1]
				switch {
				case last == "image":
					add(x["value"])
				case slices.Contains(podLists, last):
					walk(map[string]any{last: x["value"]})
				case len(parts) > 1 && slices.Contains(podLists, parts[len(parts)-2]):
					container(x["value"])
				}
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				walk(x[k])
			}
		}
	}
	walk(v)
	return out
}

// admitImages asks the supply chain rules about the images objects would run,
// right before they are written.
func (m *Module) admitImages(ctx context.Context, env string, objects []map[string]any) error {
	if m.AdmitImages == nil {
		return nil
	}
	for _, o := range objects {
		refs := images(o)
		if len(refs) == 0 {
			continue
		}
		_, kind, ns, name := identity(o)
		subject := strings.TrimSpace(strings.TrimPrefix(ns+"/", "/") + strings.ToLower(kind) + "/" + name)
		if err := m.AdmitImages(ctx, env, subject, refs); err != nil {
			return &refused{err}
		}
	}
	return nil
}
