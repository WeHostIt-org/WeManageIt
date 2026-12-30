package tenancy

import (
	"regexp"
	"strings"
)

// Slug rules (docs/TENANCY.md, "Tenant slugs"). A slug names a tenant in
// its sign-in address (/t/<slug>) and in the X-WMI-Tenant header, so it is
// short, lower-case ASCII, starts with a letter (an all-digit slug would
// read as a tenant ID), has no "--" (punycode's xn-- and look-alikes) and
// is none of the reserved names below. Slugs are compared lower-case and
// never change once a tenant exists; a tenant is archived, never deleted,
// so its slug is never given to another tenant, and links naming it can
// never reach someone else.
const (
	SlugMin = 3
	SlugMax = 40
)

var slugShape = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$`)

// reservedSlugs are names a tenant may not take: the instance's own routes
// and top-level paths, names that read as the platform or its staff, and
// common infrastructure host names. TestSlugsReserveRoutes checks every
// top-level path Core serves is here.
var reservedSlugs = map[string]bool{}

func init() {
	for _, s := range strings.Fields(`
admin administrator agent agent-library ai-sessions analytics api app apps app-api app-files approve assets auth chat cdn dav default desktop docs
files files-api files-tunnel fonts form health healthz help hooks icons images info ingest invite
latest list livez login logout loki mail manifest mcp metrics null oauth otlp panel-frame platform portal-api private pub public
readyz redirect register render root run-links schemas scim settings setup signin signout signup site-sign-in smtp start-links static
status support sw system tenant tenants token undefined users webmail wemanageit wmi worker-api ws www
__wmi localhost operator owner security staff superuser sysadmin`) {
		reservedSlugs[s] = true
	}
}

// NormalizeSlug is the slug as stored: trimmed and lower-case.
func NormalizeSlug(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// SlugProblem says what is wrong with a slug (already normalized), or ""
// when it may name a new tenant. Uniqueness is the database's to decide.
func SlugProblem(s string) string {
	switch {
	case len(s) < SlugMin || len(s) > SlugMax:
		return "Use a slug of 3 to 40 characters"
	case !slugShape.MatchString(s):
		return "Use lower-case letters, digits and hyphens, starting with a letter and not ending with a hyphen"
	case strings.Contains(s, "--"):
		return "A slug may not contain two hyphens in a row"
	case reservedSlugs[s]:
		return "That slug is reserved; choose another"
	}
	return ""
}

// slugLike reports whether s could be a slug at all, so lookups of
// anything else never reach the database.
func slugLike(s string) bool {
	return len(s) >= SlugMin && len(s) <= SlugMax && slugShape.MatchString(s)
}
