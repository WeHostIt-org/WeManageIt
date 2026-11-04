package observability

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// limiter bounds concurrent queries per user and per instance.
type limiter struct {
	mu      sync.Mutex
	perUser int
	global  int
	users   map[string]int
	total   int
}

func newLimiter() *limiter { return &limiter{perUser: 4, global: 32, users: map[string]int{}} }

func (l *limiter) set(perUser, global int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if perUser > 0 {
		l.perUser = perUser
	}
	if global > 0 {
		l.global = global
	}
}

var errBusy = errors.New("too many queries are running; try again in a moment")

func (l *limiter) acquire(userID string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.users[userID] >= l.perUser || l.total >= l.global {
		return nil, errBusy
	}
	l.users[userID]++
	l.total++
	return func() {
		l.mu.Lock()
		l.users[userID]--
		if l.users[userID] <= 0 {
			delete(l.users, userID)
		}
		l.total--
		l.mu.Unlock()
	}, nil
}

// Ingest tokens: "wmi_ingest_" + 43 random characters; stored as a SHA-256
// digest. The audit log masks values starting with "wmi_".
const tokenPrefix = "wmi_ingest_"

func newToken() (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	d := sha256.Sum256([]byte(tok))
	return tok, d[:]
}

func digest(tok string) []byte {
	d := sha256.Sum256([]byte(tok))
	return d[:]
}

// IngestToken is a token's stored description.
type IngestToken struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Prefix        string            `json:"prefix"`
	Signals       []string          `json:"signals"`
	EnvironmentID string            `json:"environmentId"`
	WorkspaceID   string            `json:"workspaceId"`
	FixedLabels   map[string]string `json:"fixedLabels"`
	SeriesLimit   int               `json:"seriesLimit"`
	BytesPerS     int               `json:"bytesPerSecond"`
	CreatedBy     string            `json:"createdBy"`
	CreatedAt     time.Time         `json:"createdAt"`
	LastUsedAt    *time.Time        `json:"lastUsedAt"`
	ExpiresAt     *time.Time        `json:"expiresAt"`
	RevokedAt     *time.Time        `json:"revokedAt"`
	// ManagedBy names what WeManageIt issued the token for, such as
	// "addon:<deployment>"; empty for tokens people create.
	ManagedBy string `json:"managedBy,omitempty"`
}

// tokenCache remembers token lookups for 5 s, so revocation takes effect
// within that time on every Core.
type tokenCache struct {
	mu   sync.Mutex
	at   map[string]time.Time
	tok  map[string]*IngestToken
	rate map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newTokenCache() *tokenCache {
	return &tokenCache{at: map[string]time.Time{}, tok: map[string]*IngestToken{}, rate: map[string]*bucket{}}
}

func (m *Module) lookupToken(ctx context.Context, raw string) (*IngestToken, error) {
	if !strings.HasPrefix(raw, tokenPrefix) {
		return nil, errNotFound
	}
	d := string(digest(raw))
	c := m.tokens
	c.mu.Lock()
	if t, ok := c.tok[d]; ok && time.Since(c.at[d]) < 5*time.Second {
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()
	var t IngestToken
	var labels []byte
	var env, ws *string
	err := m.DB.QueryRow(ctx, `SELECT id::text, name, prefix, signals, environment_id::text, workspace_id::text, fixed_labels, series_limit, bytes_per_s, expires_at, managed_by
		FROM obs_ingest_tokens WHERE digest=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, []byte(d)).
		Scan(&t.ID, &t.Name, &t.Prefix, &t.Signals, &env, &ws, &labels, &t.SeriesLimit, &t.BytesPerS, &t.ExpiresAt, &t.ManagedBy)
	if err != nil {
		return nil, err
	}
	if env != nil {
		t.EnvironmentID = *env
	}
	if ws != nil {
		t.WorkspaceID = *ws
	}
	_ = json.Unmarshal(labels, &t.FixedLabels)
	c.mu.Lock()
	c.tok[d], c.at[d] = &t, time.Now()
	c.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ct, err := m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET last_used_at=now() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, t.ID)
		if err == nil && ct.RowsAffected() > 0 {
			m.publishSoon("/observe/ingest-tokens")
		}
	}()
	return &t, nil
}

// allow spends n bytes from the token's rate (0 = unlimited).
func (c *tokenCache) allow(t *IngestToken, n int) bool {
	if t.BytesPerS <= 0 {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.rate[t.ID]
	now := time.Now()
	if b == nil {
		b = &bucket{tokens: float64(t.BytesPerS) * 2, last: now}
		c.rate[t.ID] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * float64(t.BytesPerS)
	if max := float64(t.BytesPerS) * 2; b.tokens > max {
		b.tokens = max
	}
	b.last = now
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}

func (c *tokenCache) forget() {
	c.mu.Lock()
	c.tok, c.at = map[string]*IngestToken{}, map[string]time.Time{}
	c.mu.Unlock()
}

// stepUp requires a fresh step-up sign-in; it writes the error itself.
func (m *Module) stepUp(w http.ResponseWriter, r *http.Request) bool {
	if m.Recent == nil {
		return true
	}
	return m.Recent(w, r)
}

// audit records an observability event; details never hold secret values.
func (m *Module) audit(r *http.Request, action, resource, outcome string, details map[string]any) {
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, resource, outcome, details))
}
