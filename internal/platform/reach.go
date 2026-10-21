package platform

import (
	"context"
	"net/http"
)

// Reach reports whether the person making a request may reach one
// resource (kind is a permission kind such as server, stack or
// uptime-monitor).
type Reach func(kind, id string) bool

// Reacher builds the Reach of the person making r at a level (read,
// execute or write, optionally followed by ":" and a specific permission
// such as "execute:terminal"). In resource mode a non-administrator reaches
// only what their permissions allow; otherwise, and for administrators and
// requests a right covers, everything.
type Reacher func(r *http.Request, level string) Reach

type reacherKey struct{}

// WithReacher gives handlers below it the person's Reach; Auth sets it on
// every request it lets through.
func WithReacher(ctx context.Context, f Reacher) context.Context {
	return context.WithValue(ctx, reacherKey{}, f)
}

// Reaching is the Reach of the person making r at level. Aggregate
// endpoints (search, overviews, metrics) filter their items through it, so
// resource mode does not leak what a person may not open. Without a
// Reacher (a handler called directly) it reaches everything, as the role
// checks alone did.
func Reaching(r *http.Request, level string) Reach {
	if f, ok := r.Context().Value(reacherKey{}).(Reacher); ok && f != nil {
		return f(r, level)
	}
	return func(string, string) bool { return true }
}

// Everything reports whether a Reach is unrestricted, so a caller can skip
// work that only filters.
func Everything(reach Reach) bool { return reach("", "") }
