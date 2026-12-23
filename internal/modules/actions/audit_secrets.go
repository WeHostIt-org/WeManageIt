package actions

import "wemanageit/internal/platform"

// An Action's environment values and command may hold passwords, so the audit
// trail keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/actions", "settings.env.*", "settings.command")
	_ = platform.AuditSecrets("PUT /api/actions/{id}", "settings.env.*", "settings.command")
	_ = platform.AuditSecrets("PUT /api/actions/{id}/draft", "settings.env.*", "settings.command")
	_ = platform.AuditSecrets("POST /api/action-dependencies", "settings.env.*", "settings.command")
)
