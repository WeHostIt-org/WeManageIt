package plugins

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"wemanageit/internal/platform"
)

// Connection values are named by each plugin's manifest, so every one is
// redacted in the audit trail's record of each request.
var _ = platform.AuditSecrets("PUT /api/plugins/{id}/connection", "values.*")
var _ = platform.AuditSecrets("POST /api/plugins/{id}/connection/test", "values.*")
var _ = platform.AuditSecrets("POST /api/plugins/{id}/connections", "values.*")
var _ = platform.AuditSecrets("PUT /api/plugins/{id}/connections/{conn}", "values.*")

// A handler call's secret fields are named by the manifest's dialogs,
// forms and Flow steps, so they are redacted whatever their names
// (security N15).
var _ = platform.AuditPaths("POST /api/plugins/{id}/call/{handler}", callSecretPaths)

// auditModule is the module callSecretPaths reads manifests with.
var auditModule atomic.Pointer[Module]

func callSecretPaths(r *http.Request) []string {
	m := auditModule.Load()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if m == nil || len(parts) != 5 || parts[0] != "api" || parts[1] != "plugins" || parts[3] != "call" {
		return nil
	}
	id, _ := url.PathUnescape(parts[2])
	handler, _ := url.PathUnescape(parts[4])
	p, _, err := m.Plugin(r.Context(), id)
	if err != nil {
		return nil
	}
	out := []string{}
	fields := handlerFields(&p.Manifest, handler)
	if p.Manifest.Contributes != nil {
		for _, s := range p.Manifest.Contributes.FlowSteps {
			if s.Handler == handler {
				fields = append(fields, s.Inputs...)
			}
		}
	}
	for _, f := range fields {
		switch f.Type {
		case "secret":
			out = append(out, "args."+f.ID)
		case "list":
			for _, x := range f.Fields {
				if x.Type == "secret" {
					out = append(out, "args."+f.ID+".*."+x.ID)
				}
			}
		}
	}
	return out
}
