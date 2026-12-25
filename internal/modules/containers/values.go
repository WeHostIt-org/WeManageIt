package containers

import (
	"context"
	"errors"
	"sort"
	"strings"
	"wemanageit/internal/sharedvalues"
	"wemanageit/internal/tenancy/workload"
)

const bindingsLabel = "io.wemanageit.shared-bindings"

// Only reference names are stored on the container, for people to read:
// what Core acts on is its own record (record.go). Values are never labels.
func (m *Module) resolveInput(ctx context.Context, in CreateInput) (CreateInput, error) {
	if len(in.Bindings) == 0 {
		return in, nil
	}
	if m.Jobs == nil {
		return in, errors.New("Shared value storage unavailable")
	}
	// They come from a request, where whoever named them was asked
	// (workspaces.NewBindings), or from Core's record of one. A label is never
	// read for this.
	values, err := sharedvalues.Resolve(sharedvalues.Settled(ctx), m.DB, m.Jobs.Vault, in.Bindings)
	if err != nil {
		return in, err
	}
	env := []string{}
	for _, entry := range in.Env {
		key, _, _ := strings.Cut(entry, "=")
		if _, bound := values[key]; !bound {
			env = append(env, entry)
		}
	}
	keys := []string{}
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	in.Env = env
	return in, nil
}

// pinBindings writes an empty bindings label on a container that binds
// nothing. An image can carry the label too, and a later update would
// otherwise bind what the image asks for.
func pinBindings(in CreateInput, config map[string]any) {
	if len(in.Bindings) > 0 {
		return
	}
	switch labels := config["Labels"].(type) {
	case map[string]string:
		labels[bindingsLabel] = ""
	case map[string]any:
		labels[bindingsLabel] = ""
	}
}

func boundValues(in CreateInput, env []string) []string {
	out := []string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if _, ok := in.Bindings[key]; ok {
			out = append(out, value)
		}
	}
	return out
}

// untrustedLabels reports a container whose WeManageIt labels are tenant
// input (workload.LabelsUntrusted): its shared bindings, run options and
// build link are ignored, and the labels are dropped on recreate, so a
// tenant's image cannot make Core resolve a shared value into it.
func untrustedLabels(in *inspection) bool {
	labels := map[string]string{}
	for k, v := range object(in.Config["Labels"]) {
		labels[k] = stringValue(v)
	}
	return workload.LabelsUntrusted(labels, in.Name)
}
