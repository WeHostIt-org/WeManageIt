package changes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// icalSchema keeps the iCal feed's subscription tokens: one live token a
// person, stored as a SHA-256 digest; revoked tokens are kept.
const icalSchema = `CREATE TABLE change_ical_tokens(id uuid PRIMARY KEY,user_id uuid NOT NULL,digest bytea NOT NULL UNIQUE,hint text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL,last_used_at timestamptz,
 revoked_at timestamptz,revoked_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX change_ical_tokens_live ON change_ical_tokens(user_id) WHERE revoked_at IS NULL;
INSERT INTO module_migrations VALUES('changes',3);`

// tokenPrefix marks feed tokens, so secret scanners recognise them.
const tokenPrefix = "wmical_"

// Feed limits: each token may read the feed feedBurst times in feedPeriod.
const (
	feedBurst  = 30
	feedPeriod = 15 * time.Minute
)

// ICalToken is a person's feed subscription, without its secret.
type ICalToken struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	Username   string     `json:"username"`
	Hint       string     `json:"hint"`
	CreatedAt  time.Time  `json:"createdAt"`
	CreatedBy  string     `json:"createdBy"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// ICalTokenStatus is whether you have a feed subscription.
type ICalTokenStatus struct {
	Active bool       `json:"active"`
	Token  *ICalToken `json:"token,omitempty"`
	// Kinds and Classes are what a feed can be limited to.
	Kinds   []string `json:"kinds"`
	Classes []string `json:"classes"`
}

// ICalTokenCreated is a new subscription: url and token are shown once.
type ICalTokenCreated struct {
	ICalToken
	Token string `json:"token"`
	URL   string `json:"url"`
}

// feedLimiter counts feed reads a token, in fixed periods.
type feedLimiter struct {
	mu    sync.Mutex
	spent map[string]*feedCount
}

type feedCount struct {
	start time.Time
	n     int
}

// allow spends one read of key at now; false with the wait when spent.
func (l *feedLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.spent == nil {
		l.spent = map[string]*feedCount{}
	}
	if len(l.spent) > 10000 {
		for k, c := range l.spent {
			if now.Sub(c.start) >= feedPeriod {
				delete(l.spent, k)
			}
		}
	}
	c := l.spent[key]
	if c == nil || now.Sub(c.start) >= feedPeriod {
		c = &feedCount{start: now}
		l.spent[key] = c
	}
	if c.n >= feedBurst {
		return false, c.start.Add(feedPeriod).Sub(now)
	}
	c.n++
	return true, 0
}

// RegisterFeed adds the feed itself, which calendar apps read without a
// session: the token in the address is the credential.
func (m *Module) RegisterFeed(public *http.ServeMux) {
	public.HandleFunc("GET /api/changes/calendar.ics", m.icsFeed)
}

const icalColumns = `t.id::text,t.user_id::text,COALESCE(u.username,''),t.hint,t.created_at,t.created_by,t.last_used_at`

func scanICalToken(row pgx.Row) (ICalToken, error) {
	var t ICalToken
	err := row.Scan(&t.ID, &t.UserID, &t.Username, &t.Hint, &t.CreatedAt, &t.CreatedBy, &t.LastUsedAt)
	return t, err
}

func (m *Module) myToken(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	out := ICalTokenStatus{Kinds: FeedKinds, Classes: Classes}
	t, err := scanICalToken(m.DB.QueryRow(r.Context(), `SELECT `+icalColumns+` FROM change_ical_tokens t LEFT JOIN users u ON u.id=t.user_id WHERE t.user_id::text=$1 AND t.revoked_at IS NULL`, u.ID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		platform.Error(w, 500, "Could not load your calendar subscription")
		return
	default:
		out.Active, out.Token = true, &t
	}
	platform.JSON(w, 200, out)
}

// createToken makes your feed token, revoking the one you had (regenerate).
func (m *Module) createToken(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	if u.ID == "" {
		platform.Error(w, 401, "Sign in first")
		return
	}
	t, token, err := m.makeToken(r.Context(), r, u)
	if err != nil {
		platform.Error(w, 500, "Could not make the calendar subscription")
		return
	}
	platform.JSON(w, 201, ICalTokenCreated{ICalToken: t, Token: token, URL: m.feedBase(r) + "/api/changes/calendar.ics?token=" + url.QueryEscape(token)})
}

func (m *Module) makeToken(ctx context.Context, r *http.Request, u platform.User) (ICalToken, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ICalToken{}, "", err
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	t := ICalToken{ID: platform.ID(), UserID: u.ID, Username: u.Username, Hint: token[len(token)-4:], CreatedAt: m.now(), CreatedBy: actorName(u)}
	err := m.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE change_ical_tokens SET revoked_at=now(),revoked_by=$2 WHERE user_id::text=$1 AND revoked_at IS NULL`, u.ID, actorName(u))
		if err != nil {
			return err
		}
		action := "change.ical_token.create"
		if tag.RowsAffected() > 0 {
			action = "change.ical_token.regenerate"
		}
		if _, err = tx.Exec(ctx, `INSERT INTO change_ical_tokens(id,user_id,digest,hint,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6)`, t.ID, u.ID, sum[:], t.Hint, t.CreatedAt, t.CreatedBy); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, t.ID, "success", nil, map[string]string{"user": u.Username, "hint": t.Hint})
	})
	return t, token, err
}

// MakeFeedToken makes the signed-in person's calendar feed token for
// another feed (Work's), replacing the one they had for every feed.
func (m *Module) MakeFeedToken(ctx context.Context, r *http.Request) (string, error) {
	u := platform.CurrentUser(r)
	if u.ID == "" {
		return "", errFeedToken
	}
	_, token, err := m.makeToken(ctx, r, u)
	return token, err
}

// FeedTokenActive says whether a person has a live calendar feed token.
func (m *Module) FeedTokenActive(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM change_ical_tokens WHERE user_id::text=$1 AND revoked_at IS NULL)`, userID).Scan(&ok)
	return ok, err
}

// feedBase is the public address of WeManageIt, or the one the request
// came to.
func (m *Module) feedBase(r *http.Request) string {
	if m.Base != nil {
		if b := strings.TrimRight(m.Base(r.Context()), "/"); b != "" {
			return b
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (m *Module) revokeMyToken(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	m.revokeWhere(w, r, `user_id::text=$1`, u.ID, "You have no calendar subscription")
}

func (m *Module) listTokens(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+icalColumns+` FROM change_ical_tokens t LEFT JOIN users u ON u.id=t.user_id WHERE t.revoked_at IS NULL ORDER BY lower(COALESCE(u.username,'')),t.created_at`)
	if err != nil {
		platform.Error(w, 500, "Could not load calendar subscriptions")
		return
	}
	defer rows.Close()
	out := []ICalToken{}
	for rows.Next() {
		t, err := scanICalToken(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load calendar subscriptions")
			return
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.revokeWhere(w, r, `id::text=$1`, r.PathValue("id"), "The calendar subscription is already revoked")
}

// revokeWhere revokes the live token matching where (with $1 as arg).
func (m *Module) revokeWhere(w http.ResponseWriter, r *http.Request, where, arg, gone string) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var id, owner string
	err := m.write(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE change_ical_tokens SET revoked_at=now(),revoked_by=$2 WHERE `+where+` AND revoked_at IS NULL RETURNING id::text,user_id::text`, arg, actorName(u)).Scan(&id, &owner); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "change.ical_token.revoke", id, "success", nil, map[string]string{"owner": owner})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, gone)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not revoke the calendar subscription")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// feedQuery is what a feed address asks for.
type feedQuery struct {
	kinds  []string
	filter filter
}

func parseFeedQuery(q url.Values) (feedQuery, error) {
	split := func(name string) []string {
		out := []string{}
		for _, v := range strings.Split(q.Get(name), ",") {
			if v = strings.ToLower(strings.TrimSpace(v)); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	fq := feedQuery{kinds: split("kinds"), filter: filter{servers: split("servers"), stacks: split("stacks"), classes: split("classes")}}
	for _, k := range fq.kinds {
		if !slices.Contains(FeedKinds, k) {
			return fq, errors.New("kinds are " + strings.Join(FeedKinds, ", "))
		}
	}
	for _, c := range fq.filter.classes {
		if !slices.Contains(Classes, c) {
			return fq, errors.New("classes are " + strings.Join(Classes, ", "))
		}
	}
	return fq, nil
}

// scoped reports whether something with classes and scope passes the
// feed's filter. Server tags and environments cannot be matched to the
// filter's Servers and Stacks here, so they pass.
func (f filter) scoped(classes []string, s Scope) bool {
	if len(f.classes) > 0 && len(classes) > 0 && !overlap(f.classes, classes) {
		return false
	}
	if len(f.servers)+len(f.stacks) == 0 || s.Everything || len(s.Tags)+len(s.Environments) > 0 {
		return true
	}
	return overlap(f.servers, s.Servers) || overlap(f.stacks, s.Stacks)
}

// icsFeed serves the change calendar as iCalendar to the holder of a feed
// token, built as the token's owner with what they may read now.
func (m *Module) icsFeed(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	token := r.URL.Query().Get("token")
	if !strings.HasPrefix(token, tokenPrefix) || len(token) > 100 {
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	sum := sha256.Sum256([]byte(token))
	var id, userID string
	var used *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT id::text,user_id::text,last_used_at FROM change_ical_tokens WHERE digest=$1 AND revoked_at IS NULL`, sum[:]).Scan(&id, &userID, &used); err != nil {
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	now := m.now()
	if ok, wait := m.feedLimits.allow(id, now); !ok {
		h.Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		platform.Error(w, 429, "This calendar address was read too often; try again later")
		return
	}
	if m.FeedUser == nil {
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	u, ok := m.FeedUser(ctx, userID)
	if !ok {
		// The owner is inactive, expired or may no longer read the calendar.
		platform.Error(w, 401, "This calendar address is not valid or was revoked")
		return
	}
	fq, err := parseFeedQuery(r.URL.Query())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	fd := feed{Base: m.feedBase(r), Kinds: fq.kinds, From: now.Add(-feedBack), To: now.Add(feedAhead), Now: now}
	want := func(s string) bool {
		switch s {
		case "planned":
			return fd.has(KindPlanned)
		case "bands":
			return fd.has(KindWindows)
		}
		return false
	}
	cal, freezes, err := m.build(ctx, u, fd.From, fd.To, fq.filter, want)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	freezes = slices.DeleteFunc(freezes, func(fr Freeze) bool { return !fq.filter.scoped(fr.Classes, fr.Scope) })
	cal.Requests = slices.DeleteFunc(cal.Requests, func(c ChangeRequest) bool { return !fq.filter.keeps(c.Class, c.Servers, c.Stacks) })
	cal.Overrides = slices.DeleteFunc(cal.Overrides, func(o Override) bool { return !fq.filter.scoped(o.Classes, o.Scope) })
	body := fd.render(cal, freezes)
	digest := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(digest[:16]) + `"`
	if used == nil || now.Sub(*used) > time.Minute {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE change_ical_tokens SET last_used_at=$2 WHERE id::text=$1`, id, now)
	}
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="change-calendar.ics"`)
	_, _ = w.Write(body)
}

// ErrFeedLimited says a feed token was read too often; Wait is how long
// until it may be read again.
type ErrFeedLimited struct{ Wait time.Duration }

// RetryAfter is how long until the token may be read again.
func (e ErrFeedLimited) RetryAfter() time.Duration { return e.Wait }

func (e ErrFeedLimited) Error() string {
	return "This calendar address was read too often; try again later"
}

// errFeedToken is a token that is not valid, revoked, or whose owner may
// no longer read.
var errFeedToken = errors.New("This calendar address is not valid or was revoked")

// FeedOwner names the person a calendar feed token belongs to, spending
// one of the token's reads, as the Change Calendar feed does. Other
// calendar feeds (Work's) take the same tokens, so a person keeps one
// subscription secret. It fails with ErrFeedLimited when the token was
// read too often, and with a plain error for any token that is not live.
func (m *Module) FeedOwner(ctx context.Context, token string) (string, error) {
	if !strings.HasPrefix(token, tokenPrefix) || len(token) > 100 {
		return "", errFeedToken
	}
	sum := sha256.Sum256([]byte(token))
	var id, userID string
	var used *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT id::text,user_id::text,last_used_at FROM change_ical_tokens WHERE digest=$1 AND revoked_at IS NULL`, sum[:]).Scan(&id, &userID, &used); err != nil {
		return "", errFeedToken
	}
	now := m.now()
	if ok, wait := m.feedLimits.allow(id, now); !ok {
		return "", ErrFeedLimited{Wait: wait}
	}
	if used == nil || now.Sub(*used) > time.Minute {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE change_ical_tokens SET last_used_at=$2 WHERE id::text=$1`, id, now)
	}
	return userID, nil
}

// ICalText escapes an iCalendar TEXT value; ICalLine ends and folds a
// content line. Other calendar feeds write with them.
func ICalText(s string) string { return text(s) }

// ICalLine ends a content line with CRLF, folded at 75 octets.
func ICalLine(s string) string { return fold(s) }
