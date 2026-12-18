package platform

import (
	"context"
	"slices"
)

type runCapsKey struct{}

// WithRunCaps marks ctx as acting for a run whose credentials are capped by
// people (the authors of the code it runs): every request made under it,
// the in-process ones Docs, MCP, Flow nodes and the assistant make
// included, is authorized only when each of them could make it too. Caps
// only ever add: a later call cannot drop the ones already there.
func WithRunCaps(ctx context.Context, caps []string) context.Context {
	if len(caps) == 0 {
		return ctx
	}
	have := RunCapsFrom(ctx)
	out := slices.Clone(have)
	for _, c := range caps {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return context.WithValue(ctx, runCapsKey{}, out)
}

// WithoutRunCaps drops the caps, for checking what one of the capping
// people could do themselves (auth.Module.UserCan): never for a call made
// on the run's behalf.
func WithoutRunCaps(ctx context.Context) context.Context {
	return context.WithValue(ctx, runCapsKey{}, []string(nil))
}

// RunCapsFrom is the people whose access caps the run behind ctx.
func RunCapsFrom(ctx context.Context) []string {
	caps, _ := ctx.Value(runCapsKey{}).([]string)
	return caps
}
