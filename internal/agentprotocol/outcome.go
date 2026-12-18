package agentprotocol

import "errors"

// ErrOutcomeUnknown is what an operation fails with when Core lost track
// of it while its server's agent may have been running it: the server went
// offline or was revoked during it, or its agent stopped reporting on it.
// Callers that try such work again once the server is back, as backups
// with recovery do, test for it with errors.Is; the error's own text says
// what happened.
var ErrOutcomeUnknown = errors.New("the operation's outcome is unknown")

// OutcomeUnknown returns an error with the text message that is
// ErrOutcomeUnknown to errors.Is.
func OutcomeUnknown(message string) error { return outcomeUnknown(message) }

type outcomeUnknown string

func (e outcomeUnknown) Error() string        { return string(e) }
func (e outcomeUnknown) Is(target error) bool { return target == ErrOutcomeUnknown }
