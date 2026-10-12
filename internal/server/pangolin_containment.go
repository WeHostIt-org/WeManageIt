package server

import (
	"context"
	"encoding/json"
	"time"

	"wemanageit/internal/modules/pangolin"
)

// pangolinContainment lets vulnerability mitigations restrict Pangolin
// access while they last.
type pangolinContainment struct{ m *pangolin.Module }

func (p pangolinContainment) Validate(ctx context.Context, spec json.RawMessage) error {
	return p.m.ValidateContainment(ctx, spec)
}

func (p pangolinContainment) Apply(ctx context.Context, exceptionID string, spec json.RawMessage, until time.Time) error {
	return p.m.Contain(ctx, exceptionID, spec, until)
}

func (p pangolinContainment) Release(ctx context.Context, exceptionID, reason string) error {
	return p.m.Uncontain(ctx, exceptionID, reason)
}
