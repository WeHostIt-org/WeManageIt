package incidents

import (
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// A contact method's fields are its destination: webhook and Apprise API
// addresses, Apprise URLs, tokens, and people's own email addresses and
// numbers. The audit trail's record of each request redacts all of them.
var _ = platform.AuditSecrets("POST /api/me/contact-methods", "fields.*")
var _ = platform.AuditSecrets("PUT /api/me/contact-methods/{id}", "fields.*")

// A paging provider sends through an alert destination, with the same
// write-only fields (audit 2026-11 M-3: SMS gateways' keys sit under
// destination.fields).
var _ = platform.AuditSecrets("POST /api/incident-providers", alerts.DestinationSecrets("destination.")...)
var _ = platform.AuditSecrets("PUT /api/incident-providers/{id}", alerts.DestinationSecrets("destination.")...)
var _ = platform.AuditSecrets("POST /api/incident-providers/{id}/test", alerts.DestinationSecrets("destination.")...)
