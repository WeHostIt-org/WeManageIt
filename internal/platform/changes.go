package platform

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Change origins say who started a change, for freeze windows that apply
// to automatic changes only.
const (
	OriginManual      = "manual"
	OriginSchedule    = "schedule"
	OriginAutomation  = "automation"
	OriginRemediation = "remediation"
	OriginRunbook     = "runbook"
)

type changeOriginKey struct{}
type changeCheckedKey struct{}
type changeHolderKey struct{}

// WithChangeOrigin marks changes started under ctx as coming from origin
// (a Schedule, GitOps automation, a remediation window …).
func WithChangeOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, changeOriginKey{}, origin)
}

// ChangeOrigin is the origin of changes started under ctx: manual unless
// marked.
func ChangeOrigin(ctx context.Context) string {
	if o, ok := ctx.Value(changeOriginKey{}).(string); ok && o != "" {
		return o
	}
	return OriginManual
}

// WithChangeChecked marks executions queued under ctx as already allowed
// by the change calendar (child executions of a coordinator, Runbook steps
// gated on their own), so they are not checked again.
func WithChangeChecked(ctx context.Context) context.Context {
	return context.WithValue(ctx, changeCheckedKey{}, true)
}

// ChangeChecked reports whether ctx was marked by WithChangeChecked.
func ChangeChecked(ctx context.Context) bool {
	v, _ := ctx.Value(changeCheckedKey{}).(bool)
	return v
}

// ChangeRefusal is a change the change calendar refused during a request:
// the response becomes Status (423 blocked, 409 approval required) with
// Body, whatever error the handler wrote.
type ChangeRefusal struct {
	Status int
	Body   any
}

// changeHolder keeps the refusal of the request it belongs to.
type changeHolder struct {
	mu      sync.Mutex
	refusal *ChangeRefusal
}

// WithChangeHolder lets a request carry a change refusal to its response.
func WithChangeHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, changeHolderKey{}, &changeHolder{})
}

// RefuseChange records a refusal for the request ctx belongs to; it is a
// no-op outside a request.
func RefuseChange(ctx context.Context, r ChangeRefusal) {
	if h, ok := ctx.Value(changeHolderKey{}).(*changeHolder); ok {
		h.mu.Lock()
		h.refusal = &r
		h.mu.Unlock()
	}
}

// ChangeRefused is the refusal recorded for the request ctx belongs to.
func ChangeRefused(ctx context.Context) *ChangeRefusal {
	if h, ok := ctx.Value(changeHolderKey{}).(*changeHolder); ok {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.refusal
	}
	return nil
}

// frozenChange is a change refused by a freeze window (changes.FrozenError).
type frozenChange interface {
	Frozen() bool
	Deferral() string
	FrozenUntil() *time.Time
}

// FrozenChange reports whether err refused a change during a freeze:
// deferral is wait or skip for automatic changes ("" for people), and
// until when the freeze ends (nil when it has no end).
func FrozenChange(err error) (deferral string, until *time.Time, ok bool) {
	var f frozenChange
	if errors.As(err, &f) && f.Frozen() {
		return f.Deferral(), f.FrozenUntil(), true
	}
	return "", nil, false
}
