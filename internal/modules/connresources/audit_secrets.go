package connresources

import "wemanageit/internal/platform"

// resourceSecrets names a connection resource body's write-only fields:
// the password-format fields of the built-in or plugin type it names.
// A custom type's schema is in the database, and a body may name no type
// (or one no longer registered), so then every value field is redacted
// (audit 2026-11 M-3: Azure account keys, GCS service account keys and
// custom types' password fields were stored as sent).
func resourceSecrets(body any) []string {
	b, _ := body.(map[string]any)
	if b == nil {
		return nil
	}
	if name, _ := b["type"].(string); name != "" {
		if t, ok := builtin(name); ok && t.Schema != nil {
			out := []string{}
			for _, f := range SecretFields(t.Schema) {
				out = append(out, "value."+f)
			}
			return out
		}
	}
	return []string{"value.*"}
}

var _ = platform.AuditBodyPaths("POST /api/connection-resources", resourceSecrets)
var _ = platform.AuditBodyPaths("PUT /api/connection-resources/{id}", resourceSecrets)
var _ = platform.AuditBodyPaths("POST /api/connection-resources/{id}/test", resourceSecrets)
