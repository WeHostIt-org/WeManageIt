package stacks

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// Restart restarts the containers a Stack has, all of them or those of
// chosen services. Compose finds them by the project's name, so a restart
// reads no Compose file, fetches no commit, resolves no Shared Value and
// changes nothing on the Server besides the restart: a saved change that is
// not deployed yet stays that way. It takes the way every other action
// takes (run, prepareStack, the compose:<endpoint>:<project> queue).

// restartDefinition fills an execution's required definition. Compose never
// reads it for a restart.
const restartDefinition = "services: {}\n"

func (m *Module) prepareRestart(ctx context.Context, s Stack, e environments.Environment, tls *environments.TLSCredentials, services []string) (jobs.Prepared, error) {
	if err := m.ownServices(ctx, s, services); err != nil {
		return jobs.Prepared{}, err
	}
	return jobs.Prepare("compose.restart", "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, execution{
		Action: "restart", Name: s.Name, Definition: restartDefinition, Environment: e, TLS: tls,
		Options: &ExecutionOptions{Services: services}, StackID: s.ID,
	})
}

// ownServices refuses a service the Stack does not have: one neither its
// saved files declare nor its containers run. The Server is asked only when
// the saved files do not answer (host files, a Git Stack's other files).
func (m *Module) ownServices(ctx context.Context, s Stack, services []string) error {
	known := map[string]bool{}
	files := []string{s.Definition}
	for _, f := range s.Configuration.Files {
		files = append(files, f.Content)
	}
	for _, f := range files {
		for _, d := range DeclaredServices(f) {
			known[d.Name] = true
		}
	}
	missing := func() string {
		for _, name := range services {
			if !known[name] {
				return name
			}
		}
		return ""
	}
	if missing() == "" {
		return nil
	}
	rows, err := m.inventory(ctx, s.EnvironmentID, s.Name)
	if err != nil {
		return errors.New("Could not check the Stack's services on its Server")
	}
	for _, c := range rows {
		known[c.Labels["com.docker.compose.service"]] = true
	}
	if name := missing(); name != "" {
		return fmt.Errorf("This Stack has no service %s", name)
	}
	return nil
}
