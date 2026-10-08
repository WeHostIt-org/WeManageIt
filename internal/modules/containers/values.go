package containers

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"wemanageit/internal/sharedvalues"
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
func readBindings(in *inspection, out *CreateInput) error {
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
