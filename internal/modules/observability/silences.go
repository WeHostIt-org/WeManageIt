package observability

// Silences (§3.4): label matchers with a start and an end. A matching
// instance updates its state and history (marked silenced) but raises no
// alert. They are evaluated here, before alerts.Raise.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
)

// Matcher is one label matcher of a silence.
type Matcher struct {
	Name  string `json:"name"`
	Op    string `json:"op"` // =, !=, =~, !~
	Value string `json:"value"`
}

// Silence is a silence as the API shows it.
type Silence struct {
	ID        string     `json:"id"`
	Matchers  []Matcher  `json:"matchers"`
	StartsAt  time.Time  `json:"startsAt"`
	EndsAt    time.Time  `json:"endsAt"`
	Comment   string     `json:"comment"`
	FolderID  string     `json:"folderId"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiredAt *time.Time `json:"expiredAt,omitempty"`
	State     string     `json:"state"` // active, pending, expired
}

// SilenceInput creates or changes a silence.
type SilenceInput struct {
	Matchers []Matcher `json:"matchers"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	Comment  string    `json:"comment"`
	FolderID string    `json:"folderId"`
}

// silenceMatcher is a compiled silence.
type silenceMatcher struct {
	id       string
	folderID string
	ms       []compiledMatcher
}

type compiledMatcher struct {
	Matcher
	re *regexp.Regexp
}

func compileMatchers(ms []Matcher) ([]compiledMatcher, error) {
	out := make([]compiledMatcher, 0, len(ms))
	for _, m := range ms {
		c := compiledMatcher{Matcher: m}
		switch m.Op {
		case "=", "!=":
		case "=~", "!~":
			re, err := regexp.Compile("^(?:" + m.Value + ")$")
			if err != nil {
				return nil, fmt.Errorf("matcher %s: %v", m.Name, err)
			}
			c.re = re
		default:
			return nil, fmt.Errorf("matcher %s: operator must be =, !=, =~ or !~", m.Name)
		}
		out = append(out, c)
	}
	return out, nil
}

func (c compiledMatcher) matches(labels map[string]string) bool {
	v := labels[c.Name]
	switch c.Op {
	case "=":
		return v == c.Value
	case "!=":
		return v != c.Value
	case "=~":
		return c.re.MatchString(v)
	case "!~":
		return !c.re.MatchString(v)
	}
	return false
}

// matches reports whether every matcher matches the labels.
func (s silenceMatcher) matches(labels map[string]string, folderID string) bool {
	if s.folderID != "" && s.folderID != folderID {
		return false
	}
	if len(s.ms) == 0 {
		return false
	}
	for _, m := range s.ms {
		if !m.matches(labels) {
			return false
		}
	}
	return true
}

func silencedBy(sils []silenceMatcher, labels map[string]string, folderID string) bool {
	for _, s := range sils {
		if s.matches(labels, folderID) {
			return true
		}
	}
	return false
}

func silenceState(s Silence, now time.Time) string {
	switch {
	case s.ExpiredAt != nil || !now.Before(s.EndsAt):
		return "expired"
	case now.Before(s.StartsAt):
		return "pending"
	}
	return "active"
}

// checkSilence validates a silence; like Alertmanager it refuses one
// whose matchers would all match an empty label set.
func checkSilence(in *SilenceInput, now time.Time) error {
	if len(in.Matchers) == 0 || len(in.Matchers) > 32 {
		return errors.New("Add 1 to 32 matchers")
	}
	for i := range in.Matchers {
		in.Matchers[i].Name = strings.TrimSpace(in.Matchers[i].Name)
		if !labelNameRe.MatchString(in.Matchers[i].Name) {
			return fmt.Errorf("matcher %d: %q is not a label name", i+1, in.Matchers[i].Name)
		}
	}
	cs, err := compileMatchers(in.Matchers)
	if err != nil {
		return err
	}
	allEmpty := true
	for _, c := range cs {
		if !c.matches(map[string]string{}) {
			allEmpty = false
		}
	}
	if allEmpty {
		return errors.New("At least one matcher must not match an empty value")
	}
	if in.StartsAt.IsZero() {
		in.StartsAt = now
	}
	if !in.EndsAt.After(in.StartsAt) {
		return errors.New("The silence must end after it starts")
	}
	if !in.EndsAt.After(now) {
		return errors.New("The silence must end in the future")
	}
	if in.EndsAt.Sub(in.StartsAt) > 366*24*time.Hour {
		return errors.New("A silence may last at most a year")
	}
	if len(in.Comment) > 2000 {
		return errors.New("comment: at most 2000 characters")
	}
	if in.FolderID != "" {
		if _, err := uuid.Parse(in.FolderID); err != nil {
			return errors.New("folderId is not a folder ID")
		}
	}
	return nil
}

// activeSilences are the silences in effect at now.
func (m *Module) activeSilences(ctx context.Context, now time.Time) ([]silenceMatcher, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, matchers, coalesce(folder_id::text,'') FROM obs_silences
		WHERE expired_at IS NULL AND starts_at <= $1 AND ends_at > $1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []silenceMatcher
	for rows.Next() {
		var s silenceMatcher
		var raw []byte
		if err := rows.Scan(&s.id, &raw, &s.folderID); err != nil {
			return nil, err
		}
		var ms []Matcher
		_ = json.Unmarshal(raw, &ms)
		if s.ms, err = compileMatchers(ms); err == nil {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

func (m *Module) loadSilences(ctx context.Context, where string, args ...any) ([]Silence, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, matchers, starts_at, ends_at, comment, coalesce(folder_id::text,''), created_by, created_at, expired_at
		FROM obs_silences `+where+` ORDER BY ends_at DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	out := []Silence{}
	for rows.Next() {
		var s Silence
		var raw []byte
		if err := rows.Scan(&s.ID, &raw, &s.StartsAt, &s.EndsAt, &s.Comment, &s.FolderID, &s.CreatedBy, &s.CreatedAt, &s.ExpiredAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &s.Matchers)
		if s.Matchers == nil {
			s.Matchers = []Matcher{}
		}
		s.State = silenceState(s, now)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSilences(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	list, err := m.loadSilences(r.Context(), `WHERE ($1 OR (expired_at IS NULL AND ends_at > now()) OR coalesce(expired_at, ends_at) > now() - interval '7 days')`,
		r.URL.Query().Get("all") == "true")
	if err != nil {
		platform.Error(w, 500, "Silences could not be read")
		return
	}
	if st := r.URL.Query().Get("state"); st != "" {
		kept := []Silence{}
		for _, s := range list {
			if s.State == st {
				kept = append(kept, s)
			}
		}
		list = kept
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createSilence(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in SilenceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSilence(&in, time.Now()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := uuid.NewString()
	ms, _ := json.Marshal(in.Matchers)
	by := user(r).Username
	if by == "" {
		by = user(r).ID
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_silences(id, matchers, starts_at, ends_at, comment, folder_id, created_by) VALUES($1,$2,$3,$4,$5,$6::uuid,$7)`,
		id, ms, in.StartsAt, in.EndsAt, in.Comment, nullable(in.FolderID), by); err != nil {
		platform.Error(w, 500, "The silence could not be saved")
		return
	}
	m.audit(r, "observability.silence.create", "silence:"+id, "success", map[string]any{"matchers": in.Matchers, "startsAt": in.StartsAt, "endsAt": in.EndsAt})
	list, _ := m.loadSilences(r.Context(), `WHERE id::text=$1`, id)
	if len(list) == 0 {
		platform.Error(w, 500, "The silence could not be read back")
		return
	}
	platform.JSON(w, 201, list[0])
}

func (m *Module) updateSilence(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in SilenceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSilence(&in, time.Now()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	ms, _ := json.Marshal(in.Matchers)
	ct, err := m.DB.Exec(r.Context(), `UPDATE obs_silences SET matchers=$2, starts_at=$3, ends_at=$4, comment=$5, folder_id=$6::uuid
		WHERE id::text=$1 AND expired_at IS NULL`, id, ms, in.StartsAt, in.EndsAt, in.Comment, nullable(in.FolderID))
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Silence not found or already expired")
		return
	}
	m.audit(r, "observability.silence.update", "silence:"+id, "success", map[string]any{"matchers": in.Matchers, "startsAt": in.StartsAt, "endsAt": in.EndsAt})
	list, _ := m.loadSilences(r.Context(), `WHERE id::text=$1`, id)
	if len(list) == 0 {
		platform.Error(w, 404, "Silence not found")
		return
	}
	platform.JSON(w, 200, list[0])
}

// expireSilence ends a silence now (it is kept for the record).
func (m *Module) expireSilence(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	id := r.PathValue("id")
	ct, err := m.DB.Exec(r.Context(), `UPDATE obs_silences SET expired_at=now() WHERE id::text=$1 AND expired_at IS NULL`, id)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Silence not found or already expired")
		return
	}
	m.audit(r, "observability.silence.expire", "silence:"+id, "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
