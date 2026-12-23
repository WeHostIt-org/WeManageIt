package uptime

import "wemanageit/internal/platform"

// Write-only fields, redacted in the audit trail's record of each request
// whatever they are called: a monitor's sealed spec settings, proxy and
// Docker host credentials, the dead man's switch address, and the whole
// Uptime Kuma backup an import uploads.
var _ = func() bool {
	spec := make([]string, 0, len(secretPaths))
	for _, p := range secretPaths {
		spec = append(spec, "spec."+p)
	}
	platform.AuditSecrets("POST /api/uptime/monitors", spec...)
	platform.AuditSecrets("PUT /api/uptime/monitors/{id}", spec...)
	platform.AuditSecrets("POST /api/uptime/journeys/test", spec...)
	platform.AuditSecrets("POST /api/uptime/monitors/review", spec...)
	return true
}()

var _ = platform.AuditSecrets("POST /api/uptime/proxies", "password")
var _ = platform.AuditSecrets("PUT /api/uptime/proxies/{id}", "password")
var _ = platform.AuditSecrets("POST /api/uptime/docker-hosts", "certificate", "key")
var _ = platform.AuditSecrets("PUT /api/uptime/docker-hosts/{id}", "certificate", "key")
var _ = platform.AuditSecrets("PUT /api/uptime/settings", "deadmanUrl")
var _ = platform.AuditSecrets("POST /api/uptime/imports", "file", "password", "token")
