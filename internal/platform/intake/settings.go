package intake

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Settings are an endpoint's limits for the whole platform, which only its
// administrators may change. They are one row of the settings table, read
// again twice a minute.
type Settings[T any] struct {
	DB  *pgxpool.Pool
	Key string
	// Action names a change in the audit trail.
	Action string
	// Default is what applies until something is saved, and for what a saved
	// row leaves out.
	Default T
	// Check says what is wrong with new settings, or puts them in order.
	Check func(*T) string

	mu   sync.Mutex
	at   time.Time
	last *Saved[T]
}

// Saved is what is kept.
type Saved[T any] struct {
	Limits   T   `json:"limits"`
	Revision int `json:"revision"`
}

func (s *Settings[T]) load(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, lock string) (Saved[T], error) {
	out := Saved[T]{Limits: s.Default, Revision: 1}
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`+lock, s.Key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

// Get is the limits that apply now. While they cannot be read, those read
// last apply, or the defaults.
func (s *Settings[T]) Get(ctx context.Context) T {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && time.Since(s.at) < 30*time.Second {
		return s.last.Limits
	}
	// Whoever asks first reads them for everybody, so its own end must not
	// stop that.
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(context.WithoutCancel(ctx)), 5*time.Second)
	defer cancel()
	got, err := s.load(ctx, s.DB, "")
	s.at = time.Now()
	if err != nil {
		slog.WarnContext(ctx, "Limits could not be read", "key", s.Key, "error", err)
		if s.last == nil {
			s.last = &Saved[T]{Limits: s.Default}
		}
	} else {
		s.last = &got
	}
	return s.last.Limits
}

// allowed answers for people who are not administrators of the platform.
func allowed(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, http.StatusForbidden, "Only the platform's administrators may do this")
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

// Read answers the settings.
func (s *Settings[T]) Read(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	out, err := s.load(r.Context(), s.DB, "")
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, out)
}

// Save changes the settings. It needs the current revision.
func (s *Settings[T]) Save(w http.ResponseWriter, r *http.Request) {
	in := Saved[T]{Limits: s.Default}
	if !allowed(w, r) || !platform.Decode(w, r, &in) {
		return
	}
	if msg := s.Check(&in.Limits); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	stale := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || $1))`, ":settings:"+s.Key); err != nil {
			return err
		}
		before, err := s.load(ctx, tx, " FOR UPDATE")
		if err != nil {
			return err
		}
		if stale = before.Revision != in.Revision; stale {
			return nil
		}
		in.Revision++
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, s.Key, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, s.Action, s.Key, "success", before.Limits, in.Limits)
	})
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if stale {
		platform.Error(w, 409, "The settings changed since you opened them; reload them")
		return
	}
	s.mu.Lock()
	s.last, s.at = &in, time.Now()
	s.mu.Unlock()
	platform.JSON(w, 200, in)
}
