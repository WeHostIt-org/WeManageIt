package swarm

import (
	"context"
	"fmt"
)

// ServiceTasks reports a service's running and desired tasks, for uptime
// monitors of Swarm services.
func (m *Module) ServiceTasks(ctx context.Context, swarmID, name string) (running, desired int, err error) {
	c, err := m.Connect(ctx, swarmID)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	raw, err := m.services(ctx, c)
	if err != nil {
		return 0, 0, err
	}
	for _, s := range raw {
		if str(s.Spec["Name"]) == name || s.ID == name {
			if s.ServiceStatus == nil {
				return 0, 0, fmt.Errorf("the Swarm did not report the service's tasks")
			}
			return s.ServiceStatus.RunningTasks, s.ServiceStatus.DesiredTasks, nil
		}
	}
	return 0, 0, fmt.Errorf("service %s not found", name)
}
