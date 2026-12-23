package containers

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/tenancy/workload"
)

// Text is an environment entry or a small mounted file of a container.
type Text struct {
	File                    bool
	Container, Detail, Body string
	// Bound: the variable gets its value from Shared Configuration.
	Bound bool
}

const mountedFiles = 20

// Texts visits what a secret can be read from on a Server: every
// container's environment, which docker inspect shows, and the small files
// mounted into running ones. Tenants' containers are left out.
func (m *Module) Texts(ctx context.Context, environmentID string, visit func(Text)) error {
	rows, err := m.List(ctx, environmentID)
	if err != nil {
		return err
	}
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	for _, row := range rows {
		in, err := inspectContainer(ctx, e, stringValue(row["Id"]))
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue // It went away meanwhile.
		}
		name, labels := strings.TrimPrefix(in.Name, "/"), labelsOf(in)
		if workload.LabelsUntrusted(labels, in.Name) {
			continue
		}
		bound := map[string]string{}
		_ = json.Unmarshal([]byte(labels[bindingsLabel]), &bound)
		env, _ := in.Config["Env"].([]any)
		for _, x := range env {
			key, value, _ := strings.Cut(stringValue(x), "=")
			_, ok := bound[key]
			visit(Text{Container: name, Detail: key, Body: value, Bound: ok})
		}
		if !in.State.Running {
			continue
		}
		n := 0
		for _, mount := range in.Mounts {
			// Only a mount that looks like one file: reading a folder
			// would read the application's data.
			if mount.Type != "bind" || n >= mountedFiles || !strings.Contains(path.Base(mount.Destination), ".") && !strings.HasPrefix(mount.Destination, "/run/secrets/") {
				continue
			}
			n++
			b, err := m.ReadFile(ctx, environmentID, in.ID, mount.Destination)
			if err != nil || len(b) > 256<<10 || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
				continue
			}
			visit(Text{File: true, Container: name, Detail: mount.Destination, Body: string(b)})
		}
	}
	return nil
}
