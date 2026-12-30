package search

import "wemanageit/internal/redact"

// RedactText masks what looks like a credential in free text, keeping the
// rest readable.
func RedactText(s string) string { return redact.Text(s) }
