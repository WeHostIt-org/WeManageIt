package sharedvalues

import (
	"context"
	"sync/atomic"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Place is where a value would be used or bound. Empty fields are unknown,
// and nothing granted for such a place applies.
type Place struct {
	Workspace, Server string
	// Stack is a Stack's name on Server; StackID is set once it is saved.
	Stack, StackID string
	// Container is a container's name on Server.
	Container string
	// List is the workspace whose list of values changes, by name.
	List string
	// Content is a print of what gets the values there (Print). An
	// approval is for one content.
	Content string
	// Changed says that what gets the values there is not what it was, so
	// the names it had count as new.
	Changed bool
	// For is the consumer they are saved for, whose print then takes the
	// place of Content: an approval is kept for it, and holds until the
	// print changes.
	For *Consumer
}

// DB is what reading grants needs: a pool or a transaction.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Rights over a value that do not show it: Use names it as a run's input,
// Bind names it in something that is saved.
const (
	Use  = "use"
	Bind = "bind"
)

type grantCheck = func(ctx context.Context, db DB, userID, right string, names []string, at Place) []string

var grants atomic.Pointer[grantCheck]

// SetGrants sets what decides who was granted a value (Secrets
// Management).
func SetGrants(f grantCheck) { grants.Store(&f) }

// NotGranted returns those of names the user has no grant for at a place.
// Without anything that keeps grants, that is all of them.
func NotGranted(ctx context.Context, db DB, userID, right string, names []string, at Place) []string {
	if f := grants.Load(); f != nil && len(names) > 0 && userID != "" {
		return (*f)(ctx, db, userID, right, names, at)
	}
	return names
}

type disclosedCheck = func(ctx context.Context, u platform.User, names []string, at Place) error

var disclosures atomic.Pointer[disclosedCheck]

// SetDisclosed sets what decides whether secrets need a second
// administrator before they are put at a place (Secrets Management).
func SetDisclosed(f disclosedCheck) { disclosures.Store(&f) }

// Disclosed checks secrets that a person newly names at a place, whoever
// they are: an administrator who may bind any secret still needs the second
// one where a reveal would.
func Disclosed(ctx context.Context, u platform.User, names []string, at Place) error {
	if f := disclosures.Load(); f != nil && len(names) > 0 {
		return (*f)(ctx, u, names, at)
	}
	return nil
}
