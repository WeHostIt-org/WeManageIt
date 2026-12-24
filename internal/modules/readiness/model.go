package readiness

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Settings are what a score is made of.
type Settings struct {
	// Weights is how much each built-in check counts, 0 to 100; 0 turns it
	// off. A check that is not listed keeps its own weight.
	Weights map[string]int `json:"weights"`
	// Levels, lowest first.
	Levels []Level `json:"levels"`
	// BackupHours, RestoreTestDays and TLSDays are how recent a backup and
	// a restore test must be, and how long a certificate must still last.
	BackupHours     int `json:"backupHours"`
	RestoreTestDays int `json:"restoreTestDays"`
	TLSDays         int `json:"tlsDays"`
	// IntervalMinutes is how often facts are collected; HistoryDays how
	// long daily scores are kept.
	IntervalMinutes int `json:"intervalMinutes"`
	HistoryDays     int `json:"historyDays"`
	// AlertSlipped raises an alert when a service loses a level within a
	// week.
	AlertSlipped bool      `json:"alertSlipped"`
	Version      int       `json:"version"`
	UpdatedBy    string    `json:"updatedBy"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Level is a step of the scorecard: a name the operator chooses, the
// score it takes and the checks that must be met whatever the score.
type Level struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Score    int      `json:"score"`
	Required []string `json:"required"`
}

func defaultSettings() Settings {
	return Settings{Weights: map[string]int{}, Levels: []Level{
		{ID: "level-1", Name: "Bronze", Score: 40, Required: []string{"owner"}},
		{ID: "level-2", Name: "Silver", Score: 70, Required: []string{"owner", "monitoring", "backup"}},
		{ID: "level-3", Name: "Gold", Score: 90, Required: []string{"owner", "monitoring", "alerts", "backup", "restore-test", "vulnerabilities"}},
	}, BackupHours: 48, RestoreTestDays: 90, TLSDays: 14, IntervalMinutes: 60, HistoryDays: 400}
}

func (s Settings) weight(key string) int {
	if w, ok := s.Weights[key]; ok {
		return w
	}
	if b := builtin(key); b != nil {
		return b.Weight
	}
	return 0
}

// rank is a level's place, 1 for the lowest; 0 when there is none.
func (s Settings) rank(id string) int {
	return slices.IndexFunc(s.Levels, func(l Level) bool { return l.ID == id }) + 1
}

var levelID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func text(what, s string, least, most int) (string, error) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < least && least == 1 {
		return s, errors.New(what + " is required")
	}
	if n > most || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return s, fmt.Errorf("%s is at most %d characters", what, most)
	}
	return s, nil
}

// valid checks settings as saved. known are the keys of the custom checks.
func (s *Settings) valid(known []string) error {
	if s.Weights == nil {
		s.Weights = map[string]int{}
	}
	for k, w := range s.Weights {
		if builtin(k) == nil {
			return errors.New("Unknown check: " + clip(k, 60))
		}
		if w < 0 || w > 100 {
			return errors.New("A weight is 0 to 100")
		}
	}
	if len(s.Levels) < 1 || len(s.Levels) > 10 {
		return errors.New("Keep 1 to 10 levels")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for i := range s.Levels {
		l := &s.Levels[i]
		var err error
		if l.Name, err = text("A level's name", l.Name, 1, 40); err != nil {
			return err
		}
		if !levelID.MatchString(l.ID) {
			return errors.New("A level's ID is lower-case letters, digits and dashes")
		}
		if low := strings.ToLower(l.Name); names[low] || ids[l.ID] {
			return errors.New("Levels need different names")
		} else {
			names[low], ids[l.ID] = true, true
		}
		if l.Score < 0 || l.Score > 100 {
			return errors.New("A level's score is 0 to 100")
		}
		if i > 0 && l.Score < s.Levels[i-1].Score {
			return errors.New("Levels go from the lowest score to the highest")
		}
		if l.Required == nil {
			l.Required = []string{}
		}
		slices.Sort(l.Required)
		l.Required = slices.Compact(l.Required)
		for _, k := range l.Required {
			if builtin(k) == nil && !slices.Contains(known, k) {
				return errors.New("Unknown check: " + clip(k, 60))
			}
		}
	}
	for _, x := range []struct {
		what     string
		v, a, b  int
		quantity string
	}{{"A backup is recent for", s.BackupHours, 1, 8760, "hours"}, {"A restore test is recent for", s.RestoreTestDays, 1, 3650, "days"},
		{"A certificate must last for", s.TLSDays, 0, 365, "more days"}, {"The interval is", s.IntervalMinutes, 15, 1440, "minutes"},
		{"Daily scores are kept for", s.HistoryDays, 30, 3650, "days"}} {
		if x.v < x.a || x.v > x.b {
			return fmt.Errorf("%s %d to %d %s", x.what, x.a, x.b, x.quantity)
		}
	}
	return nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Exemption takes a service out of one check until a day, for a reason.
type Exemption struct {
	ID        string     `json:"id"`
	ServiceID string     `json:"serviceId"`
	Service   string     `json:"service,omitempty"`
	Check     string     `json:"check"`
	CheckName string     `json:"checkName,omitempty"`
	Reason    string     `json:"reason"`
	ExpiresAt time.Time  `json:"expiresAt"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	EndedAt   *time.Time `json:"endedAt"`
	EndedBy   string     `json:"endedBy"`
	// State is active, expired or ended, at the time it was read.
	State string `json:"state"`
}

// Active reports whether the exemption applies at now.
func (e Exemption) Active(now time.Time) bool { return e.EndedAt == nil && now.Before(e.ExpiresAt) }

func (e *Exemption) stamp(now time.Time) {
	switch {
	case e.EndedAt != nil:
		e.State = "ended"
	case now.Before(e.ExpiresAt):
		e.State = "active"
	default:
		e.State = "expired"
	}
}

// Rule says the services of some tiers must reach a level. Alert opens an
// alert for each that does not, which Work can turn into a task; Block
// refuses deployments of what such a service is made of. Neither is on
// until the operator chooses it.
type Rule struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Tiers     []int     `json:"tiers"`
	LevelID   string    `json:"levelId"`
	Alert     bool      `json:"alert"`
	Block     bool      `json:"block"`
	Enabled   bool      `json:"enabled"`
	Version   int       `json:"version"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (r *Rule) valid(s Settings) error {
	var err error
	if r.Name, err = text("The name", r.Name, 1, 120); err != nil {
		return err
	}
	slices.Sort(r.Tiers)
	r.Tiers = slices.Compact(r.Tiers)
	if len(r.Tiers) == 0 {
		return errors.New("Choose at least one tier")
	}
	for _, t := range r.Tiers {
		if t < 1 || t > 4 {
			return errors.New("A tier is 1 to 4")
		}
	}
	if s.rank(r.LevelID) == 0 {
		return errors.New("Choose one of the levels")
	}
	return nil
}

// Answer is what a check said about one service.
type Answer struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// Custom check kinds.
const (
	KindInventory = "inventory"
	KindFlow      = "flow"
)

// Check is a custom check.
type Check struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Fix         string `json:"fix"`
	Link        string `json:"link"`
	Kind        string `json:"kind"`
	Weight      int    `json:"weight"`
	Enabled     bool   `json:"enabled"`
	// Query is the question an inventory check asks.
	Query *Query `json:"query,omitempty"`
	// FlowID is the Flow a Flow check runs, once every EveryHours, with the
	// rights of the administrator who saved the check last.
	FlowID     string    `json:"flowId,omitempty"`
	FlowName   string    `json:"flowName,omitempty"`
	EveryHours int       `json:"everyHours,omitempty"`
	Version    int       `json:"version"`
	UpdatedBy  string    `json:"updatedBy"`
	UpdatedAt  time.Time `json:"updatedAt"`
	// AnsweredAt is when it last answered, Error why it last did not.
	AnsweredAt *time.Time `json:"answeredAt"`
	Error      string     `json:"error"`

	runAs, runID string
	runAt        *time.Time
	answers      map[string]Answer
}

// Key names the check among the built-in ones.
func (c Check) Key() string { return "custom:" + c.ID }

func (c Check) answer(service string) Answer {
	if a, ok := c.answers[service]; ok {
		return a
	}
	if c.AnsweredAt == nil {
		return Answer{Unknown, "The check has not answered yet"}
	}
	return Answer{Unknown, "The check gave no answer for it"}
}

func (c *Check) valid() error {
	var err error
	if c.Name, err = text("The name", c.Name, 1, 80); err != nil {
		return err
	}
	if c.Description, err = text("The description", c.Description, 0, 500); err != nil {
		return err
	}
	if c.Fix, err = text("How to fix it", c.Fix, 0, 300); err != nil {
		return err
	}
	if c.Link, err = safeLink(c.Link); err != nil {
		return err
	}
	if c.Weight < 0 || c.Weight > 100 {
		return errors.New("A weight is 0 to 100")
	}
	switch c.Kind {
	case KindInventory:
		c.FlowID, c.EveryHours = "", 0
		if c.Query == nil {
			return errors.New("Say what the check asks of the inventory")
		}
		return c.Query.valid()
	case KindFlow:
		c.Query = nil
		if !uuidPattern.MatchString(c.FlowID) {
			return errors.New("Choose a Flow")
		}
		if c.EveryHours == 0 {
			c.EveryHours = 24
		}
		if c.EveryHours < 1 || c.EveryHours > 720 {
			return errors.New("A Flow check runs every 1 to 720 hours")
		}
		return nil
	}
	return errors.New("A check asks the inventory or runs a Flow")
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// safeLink takes a page of WeManageIt (#…) or an https address, nothing
// that a click would run.
func safeLink(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if len(s) > 500 || strings.ContainsAny(s, "\x00\r\n\t<>\"") {
		return "", errors.New("The link is not valid")
	}
	if strings.HasPrefix(s, "#") {
		return s, nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("A link starts with https:// or #")
	}
	return s, nil
}

func linkFor(link, id string) string { return strings.ReplaceAll(link, "{id}", id) }
