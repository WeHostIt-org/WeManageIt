package secretref

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// Creating a secret in a backend when something gets in between: somebody
// else who does the same, or an answer that never came.

// Race is returned when somebody else wrote the same secret at the same
// moment and Core's value was readable in it. It counts as ErrTaken. Text
// says what is there now.
type Race struct{ Text string }

func (e *Race) Error() string {
	return e.Text + " Treat Core's value as seen by whoever reads that secret: rotate it where it is in use, or choose another."
}

func (e *Race) Is(target error) bool { return target == ErrTaken }

// Lock holds the creation of a secret in a backend, by the backend's ID, to
// one request at a time over all Cores. The services cannot all be asked to
// create only. It waits for its turn; call what it returns when the secret
// is there and referred to, or is gone again.
//
// Each lock has a database connection of its own. So requests for one place
// wait here first, and only the one whose turn it is on this Core connects;
// and who, the person who asks, has at most maxCreates at a time.
func Lock(ctx context.Context, db *pgxpool.Pool, backend string, r Ref, who string) (func(), error) {
	path := r.Location()
	if r.Kind != "" {
		path = r.Path
	}
	if r.Kind == Azure {
		path = strings.ToLower(path)
	}
	// The connection is named after its lock, so the path is not in it.
	sum := sha256.Sum256([]byte(backend + "\n" + path))
	key := hex.EncodeToString(sum[:12])
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	leave, err := creating.enter(wait, key, who)
	if err != nil {
		return nil, err
	}
	conn, err := platform.LockConn(wait, db, ":wmi.secrets.create:"+key, true)
	if err != nil {
		leave()
		return nil, errBusy
	}
	return func() {
		_ = conn.Close(context.WithoutCancel(ctx))
		leave()
	}, nil
}

// maxCreates is how many secrets one person creates in backends at a time,
// with those that wait.
const maxCreates = 4

var (
	errBusy    = errors.New("Could not make sure that nobody else creates this secret now. Try again.")
	errTooMany = errors.New("You are creating several secrets in a backend already. Wait until they are done, then try again.")
	creating   = queue{turns: map[string]*turn{}, people: map[string]int{}}
)

// queue lets one request at a time through for each key.
type queue struct {
	mu     sync.Mutex
	turns  map[string]*turn
	people map[string]int
}

type turn struct {
	free chan struct{} // Holds one item while somebody has the turn.
	used int
}

func (q *queue) enter(ctx context.Context, key, who string) (func(), error) {
	q.mu.Lock()
	if q.people[who] >= maxCreates {
		q.mu.Unlock()
		return nil, errTooMany
	}
	q.people[who]++
	t := q.turns[key]
	if t == nil {
		t = &turn{free: make(chan struct{}, 1)}
		q.turns[key] = t
	}
	t.used++
	q.mu.Unlock()
	forget := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.people[who]--; q.people[who] == 0 {
			delete(q.people, who)
		}
		if t.used--; t.used == 0 {
			delete(q.turns, key)
		}
	}
	select {
	case t.free <- struct{}{}:
		return sync.OnceFunc(func() { <-t.free; forget() }), nil
	case <-ctx.Done():
		forget()
		return nil, errBusy
	}
}

// unsettled is the failure of a write that may have landed all the same.
type unsettled struct{ error }

func (e *unsettled) Unwrap() error { return e.error }

// sent marks a write's error as unsettled, unless the service said no.
func sent(err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	if e.Temporary || e.Reason == cancelled || e.Reason == notJSON {
		return &unsettled{err}
	}
	return err
}

// settle finds out what became of a new secret whose creation failed without
// a clear answer, and takes it back if it is there: nothing refers to it. If
// it cannot, the error says that a copy may be left.
func settle(ctx context.Context, s Store, r Ref, value string, create bool, err error) error {
	var open *unsettled
	if !errors.As(err, &open) {
		return err
	}
	if err = open.error; !create {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	left := &Left{Err: err, Ref: r}
	type found struct {
		value string
		meta  Meta
	}
	now, got := retry(ctx, "", func() (found, error) { v, m, err := s.Get(ctx, r); return found{v, m}, err })
	var e *Error
	switch {
	case missing(got), errors.As(got, &e) && strings.Contains(e.Reason, " has no "):
		return err // It did not land.
	case got != nil:
		return left
	case now.value != value:
		// There was nothing before, so somebody else wrote at that moment.
		return &Race{"Somebody else created " + r.String() + " at the same moment, and the backend did not say what became of Core's value. Theirs is the current one, but Core's may be in an earlier version there: look, and turn it off."}
	}
	var race *Race
	switch undo := s.Undo(ctx, r, now.meta); {
	case undo == nil:
		return err
	case errors.As(undo, &race):
		return race
	}
	return left
}

// Left is returned when a secret could not be created, and a copy that
// nothing refers to may be in the backend.
type Left struct {
	Err error
	Ref Ref
}

func (e *Left) Error() string {
	return strings.TrimRight(e.Err.Error(), ". ") + ". The value may be at " + e.Ref.String() + " all the same, and Core keeps no reference to it. Look there, and delete it."
}

func (e *Left) Unwrap() error { return e.Err }
