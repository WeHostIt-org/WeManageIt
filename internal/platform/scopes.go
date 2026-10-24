package platform

import (
	"context"
	"slices"
	"strings"
)

// API key scopes narrow what a key may call (incidents-oncall.md §9.1).
// Every catalog route has one scope, <group>:<verb>: the verb is read for
// GET and write otherwise, or a finer verb a route declares. A key with no
// scopes may call everything its role allows.

type scopesKey struct{}

// WithScopes marks a request made with a scoped key.
func WithScopes(ctx context.Context, scopes []string) context.Context {
	return context.WithValue(ctx, scopesKey{}, scopes)
}

// ScopesFrom are the request's key scopes; nil means unscoped.
func ScopesFrom(ctx context.Context) []string {
	s, _ := ctx.Value(scopesKey{}).([]string)
	return s
}

// ScopeAllows reports whether a key's scopes allow a route's scope. An
// entry is an exact scope, group:* (every verb of a group) or *:verb.
// group:write also allows the group's finer verbs, except explicit ones,
// which only their exact scope allows.
func ScopeAllows(have []string, need string, explicit []string) bool {
	group, verb, ok := strings.Cut(need, ":")
	if !ok {
		return false
	}
	strict := slices.Contains(explicit, need)
	for _, h := range have {
		switch {
		case h == need:
			return true
		case strict:
			continue
		case h == group+":*", h == "*:"+verb, h == "*:*":
			return true
		case h == group+":write" && verb != "read":
			return true
		}
	}
	return false
}
