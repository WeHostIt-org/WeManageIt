package platform

import (
	"context"
	"regexp"
)

// RequestIDHeader carries a request's ID, in requests (from a client or
// reverse proxy, or from a standby Core forwarding to the active one) and
// in every response.
const RequestIDHeader = "X-Request-ID"

// requestIDPattern is the inbound IDs Core accepts: 8 to 64 letters,
// digits, dashes and underscores. Anything else is replaced, so an ID can
// never carry text into a log line or a response.
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidRequestID reports whether id may be used as a request's ID.
func ValidRequestID(id string) bool { return requestIDPattern.MatchString(id) }

type requestIDKey struct{}

// WithRequestID puts a request ID in ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID is the ID WithRequestID put in ctx, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
