package addons

import "context"

// Deployment is an installed add-on as a Core feature that configures it
// sees it (step-ca's manager): its deployment, Server, Compose project,
// status and parameters, secrets included. It never leaves Core.
type Deployment struct {
	ID            string
	EnvironmentID string
	Environment   string
	Project       string
	Status        string
	Detail        string
	// Endpoint is the Server's endpoint (agent://<id> for agents).
	Endpoint string
	Values   map[string]string
}

// Overall is the state that most needs attention among an add-on's
// deployments, not-installed when there are none.
func Overall(list []Deployment) string {
	out := "not-installed"
	for _, d := range list {
		if rank[d.Status] > rank[out] {
			out = d.Status
		}
	}
	return out
}

// Deployments lists the installations of one add-on.
func (m *Module) Deployments(ctx context.Context, addon string) ([]Deployment, error) {
	installs, err := m.installations(ctx, addon)
	if err != nil {
		return nil, err
	}
	out := []Deployment{}
	for _, i := range installs[addon] {
		values, endpoint := m.deploymentValues(ctx, i.ID, i.EnvironmentID)
		out = append(out, Deployment{ID: i.ID, EnvironmentID: i.EnvironmentID, Environment: i.Environment, Project: i.Name, Status: i.Status, Detail: i.Detail, Endpoint: endpoint, Values: values})
	}
	return out, nil
}
