package checkouts

import "wemanageit/internal/platform"

// A checkout's environment values and commands may hold passwords, so the
// audit trail keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/checkouts", "env.*", "command", "onClone", "onPull")
	_ = platform.AuditSecrets("PUT /api/checkouts/{id}", "env.*", "command", "onClone", "onPull")
	_ = platform.AuditSecrets("POST /api/checkouts/{id}/{action}", "command")
)
