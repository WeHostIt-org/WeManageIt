package incidents

import "wemanageit/internal/platform"

// A contact method's fields are its destination: webhook and Apprise API
// addresses, Apprise URLs, tokens, and people's own email addresses and
// numbers. The audit trail's record of each request redacts all of them.
var _ = platform.AuditSecrets("POST /api/me/contact-methods", "fields.*")
var _ = platform.AuditSecrets("PUT /api/me/contact-methods/{id}", "fields.*")
