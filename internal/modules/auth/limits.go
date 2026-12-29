package auth

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/tenant"
)

// Sign-in limits. Two layers protect credentials:
//
//   - an in-memory limiter per client address (or IPv6 /64), read through
//     trusted proxies (platform.ClientIP), against floods from one place;
//   - a failure counter per account and factor in Postgres, shared by every
//     replica and every address, that locks the factor for a growing time
//     after repeated failures and raises an identity alert.
//
// Password failures are counted per username as typed (lowercased), so an
// unknown name behaves exactly like a real one.
const limitsSchema = `
CREATE TABLE IF NOT EXISTS auth_failures(subject text NOT NULL,factor text NOT NULL,failures integer NOT NULL DEFAULT 0,
 last_failure timestamptz NOT NULL DEFAULT now(),locked_until timestamptz,PRIMARY KEY(subject,factor));
CREATE INDEX IF NOT EXISTS auth_failures_last ON auth_failures(last_failure);
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS host_cookie boolean NOT NULL DEFAULT false;
ALTER TABLE auth_settings ADD COLUMN IF NOT EXISTS trusted_proxies text[] NOT NULL DEFAULT '{}';
`

// limiterCapacity bounds the keys the address limiter tracks; past it the
// least recently used key is forgotten, never everyone refused.
const limiterCapacity = 20000

// limiter counts attempts per key, each key in its own window.
type limiter struct {
	mu    sync.Mutex
	order *list.List // most recently used first
	keys  map[string]*list.Element
	// capacity overrides limiterCapacity, for tests.
	capacity int
}

type bucket struct {
	key    string
	window time.Duration
	hits   []time.Time
}

// hit records an attempt on key and reports whether it is over max in
// window; refused attempts are not recorded.
func (l *limiter) hit(key string, max int, window time.Duration, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys, l.order = map[string]*list.Element{}, list.New()
	}
	// Forget expired keys from the cold end.
	for e := l.order.Back(); e != nil; {
		b := e.Value.(*bucket)
		if len(b.hits) > 0 && now.Sub(b.hits[len(b.hits)-1]) < b.window {
			break
		}
		prev := e.Prev()
		l.order.Remove(e)
		delete(l.keys, b.key)
		e = prev
	}
	e, ok := l.keys[key]
	if !ok {
		capacity := l.capacity
		if capacity <= 0 {
			capacity = limiterCapacity
		}
		for l.order.Len() >= capacity {
			old := l.order.Back()
			l.order.Remove(old)
			delete(l.keys, old.Value.(*bucket).key)
		}
		e = l.order.PushFront(&bucket{key: key, window: window})
		l.keys[key] = e
	}
	l.order.MoveToFront(e)
	b := e.Value.(*bucket)
	if window > b.window {
		b.window = window
	}
	kept := b.hits[:0]
	for _, t := range b.hits {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	b.hits = kept
	if len(kept) >= max {
		return true
	}
	b.hits = append(b.hits, now)
	return false
}

func (l *limiter) reset() {
	l.mu.Lock()
	l.keys, l.order = nil, nil
	l.mu.Unlock()
}

// limited allows ten attempts a minute per key.
func (m *Module) limited(key string) bool {
	return m.limitedFor(key, 10, time.Minute)
}

// limitedFor allows max attempts per key within window. With the Valkey
// add-on in use, attempts are also counted once for every Core; this
// Core's own count still applies, so an unreachable Valkey only means
// limits are counted per Core again, as without it.
func (m *Module) limitedFor(key string, max int, window time.Duration) bool {
	if m.limits.hit(key, max, window, time.Now()) {
		return true
	}
	over, _ := shared.Limit("auth:"+key, max, window)
	return over
}

// clientIP is the request's client address behind trusted proxies, with
// the settings' trusted proxies refreshed now and then (another replica
// may have changed them).
func (m *Module) clientIP(r *http.Request) string {
	m.refreshProxies(r.Context(), false)
	if warning := platform.ProxyWarning(r); warning != "" {
		m.warnProxy(r.Context(), warning)
	}
	return platform.ClientIP(r)
}

// limitKey is the address bucket rate limits count a request under.
func (m *Module) limitKey(r *http.Request) string {
	return platform.AddressBucket(m.clientIP(r))
}

// refreshProxies loads the trusted proxies from settings, at most once a
// minute unless forced.
func (m *Module) refreshProxies(ctx context.Context, force bool) {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.proxyMu.Lock()
	defer m.proxyMu.Unlock()
	if !force && time.Since(m.proxyAt) < time.Minute {
		return
	}
	m.proxyAt = time.Now()
	var list []string
	if err := m.DB.QueryRow(ctx, `SELECT trusted_proxies FROM auth_settings`).Scan(&list); err != nil {
		return
	}
	nets, err := platform.ParseTrustedProxies(list)
	if err != nil {
		return
	}
	platform.SetTrustedProxies(nets)
}

// warnProxy raises one identity alert per process when sign-ins arrive
// through a reverse proxy Core does not trust.
func (m *Module) warnProxy(ctx context.Context, warning string) {
	if m.Notify == nil || !m.proxyWarned.CompareAndSwap(false, true) {
		return
	}
	_ = m.Notify(context.WithoutCancel(ctx), "identity:trusted-proxies", "warning", "Sign-in limits see the reverse proxy, not clients", warning,
		map[string]string{"setting": "Identity & access → Settings → Trusted proxies"})
}

// Per-account failure throttling.
const (
	// lockAfter failures in a row lock the factor, first for lockBase,
	// doubling with each further failure up to lockMax.
	lockAfter = 5
	lockBase  = 30 * time.Second
	lockMax   = 15 * time.Minute
	// lockAccountAfter failures for one name, from any number of
	// networks, lock password sign-in for that name everywhere. Below it,
	// password failures lock only the name from the network they came
	// from (audit 2026-11 L-1): one stray guesser cannot keep an
	// administrator out, and guessing from many networks still locks.
	lockAccountAfter = 50
)

// Factors counted per account.
const (
	factorPassword = "password"
	factorSecond   = "second-factor"
	factorStepUp   = "step-up"
)

func passwordSubject(username string) string {
	return "name:" + strings.ToLower(strings.TrimSpace(username))
}

// networkSubject is a name as typed from one address bucket.
func networkSubject(username, bucket string) string {
	return passwordSubject(username) + "@" + bucket
}

func userSubject(id string) string { return "user:" + id }

// accountLocked is how long a subject's factor stays locked, or zero.
func (m *Module) accountLocked(ctx context.Context, subject, factor string) time.Duration {
	var left float64
	if err := m.DB.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM locked_until-now())::float8 FROM auth_failures WHERE subject=$1 AND factor=$2 AND locked_until>now()`, subject, factor).Scan(&left); err != nil {
		return 0
	}
	return time.Duration(left * float64(time.Second))
}

// accountFailed counts a failure; at lockAfter failures in a row (within
// an hour of each other) it locks the factor and alerts.
func (m *Module) accountFailed(ctx context.Context, subject, factor, userID, label string) {
	m.accountFailedAt(ctx, subject, factor, userID, label, lockAfter)
}

// accountFailedAt is accountFailed locking at after failures in a row.
func (m *Module) accountFailedAt(ctx context.Context, subject, factor, userID, label string, after int) {
	ctx = context.WithoutCancel(ctx)
	var failures int
	if err := m.DB.QueryRow(ctx, `INSERT INTO auth_failures(subject,factor,failures,last_failure) VALUES($1,$2,1,now())
 ON CONFLICT(subject,factor) DO UPDATE SET failures=CASE WHEN auth_failures.last_failure<now()-interval '1 hour' THEN 1 ELSE auth_failures.failures+1 END,last_failure=now()
 RETURNING failures`, subject, factor).Scan(&failures); err != nil {
		return
	}
	if failures < after {
		return
	}
	lock := lockDuration(failures - after + lockAfter)
	_, _ = m.DB.Exec(ctx, `UPDATE auth_failures SET locked_until=now()+make_interval(secs=>$3) WHERE subject=$1 AND factor=$2`, subject, factor, lock.Seconds())
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_failures WHERE last_failure<now()-interval '1 day'`)
	if failures == after && m.Notify != nil {
		title := fmt.Sprintf("%s locked after %d failed attempts", label, failures)
		_ = m.Notify(ctx, "identity:lock:"+subject+":"+factor, "warning", title,
			fmt.Sprintf("Further attempts are refused for %s, then for longer after each new failure. Repeated failures from many addresses suggest someone is guessing.", lock),
			map[string]string{"userId": userID, "factor": factor})
	}
}

func lockDuration(failures int) time.Duration {
	shift := failures - lockAfter
	if shift > 10 {
		shift = 10
	}
	d := lockBase << shift
	if d > lockMax {
		d = lockMax
	}
	return d
}

// accountSucceeded forgets a subject's failures for a factor.
func (m *Module) accountSucceeded(ctx context.Context, subject, factor string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM auth_failures WHERE subject=$1 AND factor=$2`, subject, factor)
}

// lockedError answers 429 for a locked factor.
func lockedError(w http.ResponseWriter, left time.Duration) {
	minutes := int(left.Minutes()) + 1
	w.Header().Set("Retry-After", fmt.Sprint(int(left.Seconds())+1))
	platform.Error(w, 429, fmt.Sprintf("Too many failed attempts for this account. Try again in %d minute%s.", minutes, map[bool]string{true: "", false: "s"}[minutes == 1]))
}

// Cookies. With Secure cookies, Core's cookies are named __Host-…: the
// browser then keeps them to this exact origin, so a sibling subdomain
// cannot plant one. A session cookie under the old name is accepted once,
// for sessions issued before the change, and moved to the new name.

// hostCookies mirrors the module's SecureCookie for cookieValue.
var hostCookies atomic.Bool

func (m *Module) cookieName(name string) string {
	if m.SecureCookie {
		return platform.HostCookiePrefix + name
	}
	return name
}

// setCookie sets one of Core's cookies under its current name; with
// __Host- names it also clears the plain name.
func (m *Module) setCookie(w http.ResponseWriter, name, value string, age int, mode http.SameSite) {
	http.SetCookie(w, &http.Cookie{Name: m.cookieName(name), Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: m.SecureCookie, SameSite: mode})
	if m.SecureCookie && age <= 0 {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: mode})
	}
}

// setSession sets the session cookie.
func (m *Module) setSession(w http.ResponseWriter, token string, age int) {
	m.setCookie(w, platform.SessionCookie, token, age, http.SameSiteStrictMode)
}

// cookieValue reads one of Core's cookies. The plain name counts only
// without Secure cookies, or for the session cookie, which Protect checks
// is an older session's (accepted once).
func cookieValue(r *http.Request, name string) string {
	v, legacy := platform.CookieValue(r, name)
	if legacy && hostCookies.Load() && name != platform.SessionCookie {
		return ""
	}
	return v
}

// factorCurrent counts wrong current passwords given to change a
// password or email.
const factorCurrent = "current-password"

// checkCurrentPassword checks the signed-in person's current password for
// a change, counting failures per account like sign-in does (audit
// 2026-11 L-3): a fresh session cannot be used to guess the password.
// It answers the request and returns false when the password is wrong or
// the account is locked.
func (m *Module) checkCurrentPassword(w http.ResponseWriter, r *http.Request, userID, current string) bool {
	subject := userSubject(userID)
	if left := m.accountLocked(r.Context(), subject, factorCurrent); left > 0 {
		lockedError(w, left)
		return false
	}
	var hash string
	if err := m.DB.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE id=$1", userID).Scan(&hash); err != nil || (hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil) {
		m.accountFailed(r.Context(), subject, factorCurrent, userID, "Current-password check")
		platform.Error(w, 403, "Current password is incorrect")
		return false
	}
	m.accountSucceeded(r.Context(), subject, factorCurrent)
	return true
}

// LocalPassword says an account signs in with a password kept here; when
// that cannot be read it says yes, the stricter answer.
func (m *Module) LocalPassword(ctx context.Context, userID string) bool {
	var local bool
	if err := m.DB.QueryRow(ctx, `SELECT password_hash<>'' FROM users WHERE id::text=$1`, userID).Scan(&local); err != nil {
		return true
	}
	return local
}

// CheckPassword checks the signed-in person's password, however recently
// they signed in, answering the request when it is wrong or locked. An
// account without one never passes.
func (m *Module) CheckPassword(w http.ResponseWriter, r *http.Request, userID, password string) bool {
	if password == "" || !m.LocalPassword(r.Context(), userID) {
		platform.Error(w, 403, "Enter your password")
		return false
	}
	return m.checkCurrentPassword(w, r, userID, password)
}

// hashSlots bounds how many passwords requests that need no sign-in
// (registration, invitations, reset links) hash at once, so bursts from
// many addresses cannot use all of Core's CPU (audit 2026-11 L-4).
var hashSlots = make(chan struct{}, max(2, runtime.NumCPU()/2))

var errHashBusy = errors.New("Core is busy; try again in a moment")

// hashPublic hashes a password for a request that needs no sign-in,
// waiting at most a few seconds for a slot.
func hashPublic(ctx context.Context, password string) ([]byte, error) {
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case hashSlots <- struct{}{}:
	case <-t.C:
		return nil, errHashBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-hashSlots }()
	return bcrypt.GenerateFromPassword([]byte(password), PasswordCost)
}
