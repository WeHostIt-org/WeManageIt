package containers

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
	"wemanageit/internal/tenancy/workload"
)

const bindingsLabel = "io.wemanageit.shared-bindings"

// Only reference names are stored on the container. Values are never labels.
func (m *Module) resolveInput(ctx context.Context, in CreateInput) (CreateInput, error) {
	if len(in.Bindings) == 0 {
		return in, nil
	}
	if m.Jobs == nil {
		return in, errors.New("Shared value storage unavailable")
	}
	values, err := sharedvalues.Resolve(ctx, m.DB, m.Jobs.Vault, in.Bindings)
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

// pinBindings writes an empty bindings label on a container somebody other
// than an administrator makes, where it binds nothing. An image can carry
// the label too, and a later update would otherwise bind what the image
// asks for.
func pinBindings(ctx context.Context, in CreateInput, config map[string]any) {
	if len(in.Bindings) > 0 || workspaces.Caller(ctx).Role == "admin" && !platform.RaisedWithoutGrant(ctx) {
		return
	}
	switch labels := config["Labels"].(type) {
	case map[string]string:
		labels[bindingsLabel] = ""
	case map[string]any:
		labels[bindingsLabel] = ""
	}
}

// Bound is a container and the Shared Configuration values and references
// its bindings label names, by variable.
type Bound struct {
	Name     string
	Bindings map[string]string
}

// SharedBindings lists the containers of a Server that carry bindings, as
// the engine last reported them, for Secrets Management's usage map. A
// tenant's labels are input nobody checked, so they are left out.
func (m *Module) SharedBindings(ctx context.Context, environmentID string) ([]Bound, error) {
	rows, err := m.List(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	out := []Bound{}
	for _, row := range rows {
		labels := map[string]string{}
		for k, v := range object(row["Labels"]) {
			labels[k] = stringValue(v)
		}
		names, _ := row["Names"].([]any)
		if labels[bindingsLabel] == "" || len(names) == 0 {
			continue
		}
		b := Bound{Name: strings.TrimPrefix(stringValue(names[0]), "/")}
		if workload.LabelsUntrusted(labels, b.Name) || json.Unmarshal([]byte(labels[bindingsLabel]), &b.Bindings) != nil || sharedvalues.Validate(b.Bindings) != nil {
			continue
		}
		out = append(out, b)
	}
	return out, nil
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

func readBindings(in *inspection, out *CreateInput) error {
	if untrustedLabels(in) {
		delete(out.Labels, bindingsLabel)
		return nil
	}
	raw := stringValue(object(in.Config["Labels"])[bindingsLabel])
	if raw == "" {
		return nil
	}
	if len(raw) > 32768 || json.Unmarshal([]byte(raw), &out.Bindings) != nil || sharedvalues.Validate(out.Bindings) != nil {
		return errors.New("Invalid shared value binding metadata")
	}
	delete(out.Labels, bindingsLabel)
	env := []string{}
	for _, entry := range out.Env {
		key, _, _ := strings.Cut(entry, "=")
		if _, bound := out.Bindings[key]; !bound {
			env = append(env, entry)
		}
	}
	out.Env = env
	return nil
}
