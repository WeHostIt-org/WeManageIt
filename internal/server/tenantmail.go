package server

import (
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/tenancy"
)

// tenantMailPrivate lets a tenant's mail server be on a private address, in
// tests only.
var tenantMailPrivate = false

// senderOf is a tenant's sender as the alerts module takes it.
func senderOf(s tenancy.Sender) alerts.Sender {
	return alerts.Sender{Slug: s.Slug, Name: s.Name, Key: s.Key, FromName: s.FromName, ReplyTo: s.ReplyTo,
		Subject: s.Subject, Opening: s.Opening, Footer: s.Footer, Accent: s.Accent, Logo: s.Logo}
}
