package backuppolicies

import "wemanageit/internal/platform"

// Write-only fields, redacted in the audit trail's record of each request
// whatever they are called: every repository and policy variable (cloud
// keys such as B2_ACCOUNT_KEY, rclone secret options), repository
// passwords and the health check ping address.
var _ = platform.AuditSecrets("POST /api/backup-repositories", "password", "env.*")
var _ = platform.AuditSecrets("PUT /api/backup-repositories/{id}", "password", "env.*")
var _ = platform.AuditSecrets("POST /api/backup-repositories/test", "password", "env.*", "repository.password", "repository.env.*")
var _ = platform.AuditSecrets("POST /api/backup-repositories/{id}/keys/rotate", "newPassword")
var _ = platform.AuditSecrets("POST /api/backup-policies", "env.*")
var _ = platform.AuditSecrets("PUT /api/backup-policies/{id}", "env.*")
var _ = platform.AuditSecrets("POST /api/backup-policies/review", "env.*")
var _ = platform.AuditSecrets("PUT /api/backup-policies/{id}/healthcheck", "url")

// Commands and hooks belong with their variables, but may carry a password
// all the same.
var (
	_ = platform.AuditSecrets("POST /api/backup-policies", "hooks.*.command", "hooks.*.args.*", "sources.*.command", "sources.*.args.*", "sources.*.preExec.*", "sources.*.postExec.*")
	_ = platform.AuditSecrets("PUT /api/backup-policies/{id}", "hooks.*.command", "hooks.*.args.*", "sources.*.command", "sources.*.args.*", "sources.*.preExec.*", "sources.*.postExec.*")
	_ = platform.AuditSecrets("POST /api/backup-policies/review", "hooks.*.command", "hooks.*.args.*", "sources.*.command", "sources.*.args.*", "sources.*.preExec.*", "sources.*.postExec.*")
	_ = platform.AuditSecrets("POST /api/backup-policies/preview", "sources.*.command", "sources.*.args.*", "sources.*.preExec.*", "sources.*.postExec.*")
)
