package server

import (
	"context"
	"encoding/json"
	"time"

	"wemanageit/internal/modules/plugins"
)

// pluginContainment lets vulnerability mitigations restrict access through
// a plugin that contributes containment, such as Pangolin, while they last.
type pluginContainment struct{ m *plugins.Module }

func (p pluginContainment) Validate(ctx context.Context, spec json.RawMessage) error {
	return p.m.ValidateContainment(ctx, spec)
}

func (p pluginContainment) Apply(ctx context.Context, exceptionID string, spec json.RawMessage, until time.Time) error {
	return p.m.ApplyContainment(ctx, exceptionID, spec, until)
}

func (p pluginContainment) Release(ctx context.Context, exceptionID, reason string) error {
	return p.m.ReleaseContainment(ctx, exceptionID, reason)
}
