package alerts

import "wemanageit/internal/platform"

// DestinationSecrets are a destination's write-only fields under prefix,
// redacted in the audit trail's record of each request whatever they are
// called. Registered kinds keep theirs under fields, so all of those are.
// Incident providers send through the same destinations (audit 2026-11
// M-3).
func DestinationSecrets(prefix string) []string {
	out := []string{}
	for _, f := range []string{"url", "targets", "secret", "headers", "token", "password", "fields.*"} {
		out = append(out, prefix+f)
	}
	return out
}

var _ = platform.AuditSecrets("POST /api/alerters", DestinationSecrets("destination.")...)
var _ = platform.AuditSecrets("PUT /api/alerters/{id}", DestinationSecrets("destination.")...)
