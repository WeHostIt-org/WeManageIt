package sharedvalues

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync/atomic"

	"wemanageit/internal/platform"
)

// Consumer is something people write that is given secrets and decides
// where they go: an Action, a Flow, an infrastructure project, a plugin's
// connection. Whoever may change it could have it hand the value on, so a
// secret that needs a second administrator needs one for each consumer.
type Consumer struct {
	// Kind and ID say which consumer it is; Name is what people call it.
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Print stands for everything that decides where a value goes: code,
	// settings, the Server it runs on. An agreement is for one print.
	Print string `json:"print"`
	// User is who it acts for, and who asks when an agreement is missing.
	User platform.User `json:"user"`
	// Editors are the user names of who wrote what runs. Their agreement
	// does not count.
	Editors []string `json:"editors,omitempty"`
	// Note is what whoever agrees should know, such as who else decides
	// where the values go.
	Note string `json:"note,omitempty"`
	// Job is the execution the values are for, also when it asks through
	// the API or from a worker.
	Job string `json:"job,omitempty"`
}

type consumerKey struct{}

// WithConsumer says that secrets read with ctx are given to c.
func WithConsumer(ctx context.Context, c Consumer) context.Context {
	return context.WithValue(ctx, consumerKey{}, &c)
}

// Own forgets the consumer: what is called next is not the caller's code,
// and says itself what it reads secrets for.
func Own(ctx context.Context) context.Context {
	return context.WithValue(ctx, consumerKey{}, (*Consumer)(nil))
}

// checking is the kind of a consumer that throws the values away.
const checking = "check"

// Checking says that what is read with ctx only shows whether somebody may
// use it: the caller drops the values at once, so nobody has to agree.
func Checking(ctx context.Context) context.Context {
	return WithConsumer(ctx, Consumer{Kind: checking})
}

// settled is the kind of a place whose secrets were agreed to when it was
// saved (Disclosed).
const settled = "settled"

// Settled says that what is read with ctx goes to a place that was checked
// with Disclosed when it was saved, such as a Stack. A consumer that is
// known already stays, and is asked about as always.
func Settled(ctx context.Context) context.Context {
	if _, ok := ConsumerOf(ctx); ok {
		return ctx
	}
	return WithConsumer(ctx, Consumer{Kind: settled})
}

// Waiting says whether err means that another administrator has to agree
// first.
func Waiting(err error) bool {
	var w interface{ Waiting() bool }
	return errors.As(err, &w) && w.Waiting()
}

// ConsumerOf is what secrets read with ctx are given to.
func ConsumerOf(ctx context.Context) (Consumer, bool) {
	if c, _ := ctx.Value(consumerKey{}).(*Consumer); c != nil {
		return *c, true
	}
	return Consumer{}, false
}

// Narrow adds something that decides where a value goes too, such as the
// address in the Credential that holds it, and who wrote that.
func Narrow(ctx context.Context, editor string, more ...any) context.Context {
	c, ok := ConsumerOf(ctx)
	if !ok {
		return ctx
	}
	c.Print = Print(append([]any{c.Print}, more...)...)
	if editor != "" {
		c.Editors = append(append([]string{}, c.Editors...), editor)
	}
	return WithConsumer(ctx, c)
}

// Print is a fingerprint of what decides where a value goes.
func Print(parts ...any) string {
	h := sha256.New()
	e := json.NewEncoder(h)
	for _, p := range parts {
		if e.Encode(p) != nil {
			// Something that cannot be written down matches nothing.
			return platform.ID()
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// CredentialName names a Credential in Handover, as $var: and bao:// names
// do the others.
func CredentialName(id string) string { return "credential:" + id }

type handover = func(ctx context.Context, c Consumer, names []string) error

var handovers atomic.Pointer[handover]

// SetHandover sets what decides whether a consumer may have secrets now
// (Secrets Management).
func SetHandover(f handover) { handovers.Store(&f) }

// Handover checks that the consumer of ctx may be given these secrets:
// Shared Configuration names, bao:// references and Credentials
// (CredentialName). Without a consumer nobody could agree, so what needs a
// second administrator is refused: every caller says what it reads for
// (WithConsumer), that it was agreed to before (Settled), or that it only
// looks (Checking).
func Handover(ctx context.Context, names ...string) error {
	c, _ := ConsumerOf(ctx)
	if f := handovers.Load(); c.Kind != checking && c.Kind != settled && f != nil && *f != nil && len(names) > 0 {
		return (*f)(ctx, c, names)
	}
	return nil
}

type runs struct {
	begin func(ctx context.Context, job string, c Consumer) error
	of    func(ctx context.Context, job string) (Consumer, bool)
	// guarded says an execution was given a secret that needs a second
	// administrator.
	guarded func(ctx context.Context, job string) bool
}

var running atomic.Pointer[runs]

// SetRuns sets where the consumer of a running execution is kept, for
// what reads secrets for it from outside: its child executions and its
// calls to the API.
func SetRuns(begin func(ctx context.Context, job string, c Consumer) error, of func(ctx context.Context, job string) (Consumer, bool), guarded func(ctx context.Context, job string) bool) {
	running.Store(&runs{begin, of, guarded})
}

// Begin makes c the consumer of an execution.
func Begin(ctx context.Context, job string, c Consumer) (context.Context, error) {
	c.Job = job
	if r := running.Load(); r != nil && job != "" {
		if err := r.begin(ctx, job, c); err != nil {
			return ctx, err
		}
	}
	return WithConsumer(ctx, c), nil
}

// Guarded says whether an execution was given a secret that needs a second
// administrator, so that what it leaves for people to read is masked.
func Guarded(ctx context.Context, job string) bool {
	r := running.Load()
	return r != nil && job != "" && r.guarded(ctx, job)
}

// RunConsumer is the consumer an execution began as.
func RunConsumer(ctx context.Context, job string) (Consumer, bool) {
	if r := running.Load(); r != nil && job != "" {
		return r.of(ctx, job)
	}
	return Consumer{}, false
}
