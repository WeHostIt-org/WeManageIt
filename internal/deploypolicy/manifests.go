package deploypolicy

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// What a file holds, for a check before a deployment.
const (
	TypeCompose    = "compose"
	TypeSwarm      = "swarm"
	TypeKubernetes = "kubernetes"
)

// maxObjects bounds the objects one check reads, like applying a manifest.
const maxObjects = 200

var namespaceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// Workload is a Kubernetes object and what it runs.
type Workload struct {
	Kind, Namespace, Name string
	// Items are empty for an object that runs nothing.
	Items []Item
}

// Subject is what exceptions and decisions call a workload.
func (w Workload) Subject() string { return "workload " + w.Namespace + "/" + w.Name }

// ReadWorkload reads a decoded object. Without a namespace it is in
// "default".
func ReadWorkload(o map[string]any) Workload {
	meta := anyMap(o["metadata"])
	w := Workload{Kind: text(o["kind"]), Namespace: text(meta["namespace"]), Name: text(meta["name"])}
	if w.Name == "" {
		w.Name = text(meta["generateName"])
	}
	if w.Namespace == "" {
		w.Namespace = "default"
	}
	w.Items = FromWorkload(w.Kind+" "+w.Namespace+"/"+w.Name, o)
	return w
}

// FromManifests reads the workloads in Kubernetes manifests: YAML or JSON
// documents, lists included. Objects that name no namespace are in
// namespace. Objects that run nothing are left out.
func FromManifests(files []string, namespace string) ([]Workload, error) {
	if namespace == "" {
		namespace = "default"
	}
	if !namespaceName.MatchString(namespace) {
		return nil, errors.New("The namespace takes lowercase letters, digits and hyphens")
	}
	out, objects := []Workload{}, 0
	var add func(where string, o map[string]any, depth int) error
	add = func(where string, o map[string]any, depth int) error {
		kind := text(o["kind"])
		if text(o["apiVersion"]) == "" || kind == "" {
			return fmt.Errorf("%s is not a Kubernetes object: it has no apiVersion and kind", where)
		}
		if items, ok := o["items"].([]any); ok && strings.HasSuffix(kind, "List") && depth < 4 {
			for _, it := range items {
				if err := add(where, anyMap(it), depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		if objects++; objects > maxObjects {
			return fmt.Errorf("At most %d objects at a time", maxObjects)
		}
		meta := anyMap(o["metadata"])
		if text(meta["name"]) == "" && text(meta["generateName"]) == "" {
			return fmt.Errorf("%s: the %s has no metadata.name", where, clip(kind))
		}
		if text(meta["namespace"]) == "" {
			meta["namespace"] = namespace
		}
		if w := ReadWorkload(o); len(w.Items) > 0 {
			out = append(out, w)
		}
		return nil
	}
	for i, f := range files {
		dec := yaml.NewDecoder(strings.NewReader(f))
		for n := 1; ; n++ {
			where := fmt.Sprintf("Document %d", n)
			if len(files) > 1 {
				where = fmt.Sprintf("File %d, document %d", i+1, n)
			}
			var doc any
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s cannot be read: %v", where, err)
			}
			if doc == nil {
				continue
			}
			if err = add(where, Plain(textKeys(doc)), 0); err != nil {
				return nil, err
			}
		}
	}
	if objects == 0 {
		return nil, errors.New("The manifest has no objects")
	}
	return out, nil
}

// textKeys makes every key text, as JSON has them.
func textKeys(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = textKeys(x)
		}
	case map[any]any:
		m := map[string]any{}
		for k, x := range t {
			m[fmt.Sprint(k)] = textKeys(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = textKeys(x)
		}
	}
	return v
}
