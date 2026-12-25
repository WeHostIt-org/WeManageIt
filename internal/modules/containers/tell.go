package containers

import (
	"context"
	"errors"
	"net/url"

	"wemanageit/internal/tenancy/workload"
)

// Tell sends a signal to a running container of the platform, or restarts
// it, after its configuration files changed.
func (m *Module) Tell(ctx context.Context, environmentID, container, signal string) error {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	in, err := inspectContainer(ctx, e, container)
	if err != nil {
		return errors.New("it is not on this Server")
	}
	if workload.LabelsUntrusted(labelsOf(in), in.Name) {
		return errors.New("it belongs to a tenant")
	}
	path := "/containers/" + url.PathEscape(in.ID)
	if signal == "restart" {
		path += "/restart"
	} else if !in.State.Running {
		return errors.New("it is not running")
	} else {
		path += "/kill?signal=" + url.QueryEscape(signal)
	}
	_, err = e.Call(ctx, "POST", path, nil)
	return err
}
