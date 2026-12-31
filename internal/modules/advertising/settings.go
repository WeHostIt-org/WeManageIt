package advertising

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
)

// Settings are the workspace's rules for everyone.
type Settings struct {
	Revision int `json:"revision"`
	// StorageMB is what the library's pictures and videos may take.
	StorageMB int     `json:"storageMb"`
	Limits    []Limit `json:"limits"`
	// StopAtLimit pauses what runs once a limit is reached. Nothing is
	// ever published or raised past one.
	StopAtLimit bool     `json:"stopAtLimit"`
	Approval    Approval `json:"approval"`
	// CheckPages refuses to publish while the landing page does not answer.
	CheckPages bool `json:"checkPages"`
	Pace       Pace `json:"pace"`
	// Tracking is added to every link; an account's own wins.
	Tracking        string            `json:"tracking"`
	AccountTracking map[string]string `json:"accountTracking"`
	Patterns        PatternLimits     `json:"patterns"`
	Wear            WearRules         `json:"wear"`
	Import          ImportRules       `json:"import"`
}

// Limit is the most that may be spent in a month, by the accounts it
// covers: all of one currency, a network's, or one account.
type Limit struct {
	Network   string `json:"network"`
	AccountID string `json:"accountId"`
	Currency  string `json:"currency"`
	// Amount is in millionths.
	Amount int64 `json:"amount"`
}

// Approval says when someone else must agree. Pausing and lowering never
// need it.
type Approval struct {
	// Start and Raise are always, above or never.
	Start string `json:"start"`
	// StartAbove is a day's budget in millionths of the account's currency.
	StartAbove int64  `json:"startAbove"`
	Raise      string `json:"raise"`
	// RaisePercent is how much more than now a day.
	RaisePercent int `json:"raisePercent"`
}

// Pace keeps the queue within what the networks allow.
type Pace struct {
	// GapSeconds is the time between two changes at one network.
	GapSeconds int `json:"gapSeconds"`
	PerMinute  int `json:"perMinute"`
	PerDay     int `json:"perDay"`
	Retries    int `json:"retries"`
	// PausePercent stops for a while when a network says that this much of
	// its allowance is used.
	PausePercent int `json:"pausePercent"`
}

// ImportRules say how often accounts are read.
type ImportRules struct {
	Minutes int `json:"minutes"`
	// Days are read again each time, FullDays once a day.
	Days     int `json:"days"`
	FullDays int `json:"fullDays"`
}

// PatternLimits are how much an ad needs before Insights counts it.
type PatternLimits struct {
	Clicks int `json:"clicks"`
	// Ads is how many ads must have a trait.
	Ads int `json:"ads"`
	// Group is how many ads an ad set needs, and GroupResults how many
	// results they need between them.
	Group        int `json:"group"`
	GroupResults int `json:"groupResults"`
	// Winners is the share of an ad set's ads that win, in percent.
	Winners int `json:"winners"`
	// Chance is how many of the patterns called strong may be luck, in
	// percent.
	Chance int `json:"chance"`
	// Settled is how many days wait until their results are in.
	Settled int `json:"settled"`
}

// WearRules say when an ad is wearing out.
type WearRules struct {
	// Frequency is how often each person saw it in 7 days.
	Frequency float64 `json:"frequency"`
	// Drop is how much the click rate fell, in percent.
	Drop int `json:"drop"`
}

// usualTracking are the codes Ad Studio adds, as Meta fills them in.
const usualTracking = "ad_id={{ad.id}}&adset_id={{adset.id}}&campaign_id={{campaign.id}}&ad_name={{ad.name}}&adset_name={{adset.name}}&campaign_name={{campaign.name}}&source={{site_source_name}}&placement={{placement}}"

func usualSettings() Settings {
	return Settings{StorageMB: 5120, Limits: []Limit{}, Approval: Approval{Start: "always", Raise: "above", RaisePercent: 25, StartAbove: 50_000_000}, CheckPages: true,
		Pace:     Pace{GapSeconds: 2, PerMinute: 120, PerDay: 20000, Retries: 3, PausePercent: 80},
		Tracking: usualTracking, AccountTracking: map[string]string{}, Patterns: PatternLimits{Clicks: 50, Ads: 3, Group: 4, GroupResults: 10, Winners: 25, Chance: 10, Settled: 2}, Wear: WearRules{Frequency: 3.5, Drop: 30}, Import: ImportRules{Minutes: 60, Days: 3, FullDays: 30}}
}

func between(n, low, high int) bool { return n >= low && n <= high }

func (s *Settings) check() error {
	if s.Limits == nil {
		s.Limits = []Limit{}
	}
	seen := map[string]bool{}
	for i := range s.Limits {
		l := &s.Limits[i]
		l.Currency = currencyOf(l.Currency)
		key := l.Network + "|" + l.AccountID + "|" + l.Currency
		switch {
		case l.Network != "" && !slices.Contains(networkOrder, l.Network), l.AccountID != "" && !uuidText.MatchString(l.AccountID):
			return bad("A limit covers every network, one network or one account")
		case l.Currency == "":
			return bad("Say which currency each limit is in")
		case l.Amount <= 0 || l.Amount > 1e15:
			return bad("A limit is more than zero")
		case seen[key]:
			return bad("There are two limits for the same thing. Keep one")
		}
		seen[key] = true
	}
	for _, c := range []struct {
		ok  bool
		say string
	}{
		{between(s.StorageMB, 10, 1_000_000), "The library may take 10 to 1,000,000 MB"},
		{len(s.Limits) <= 200, "Keep at most 200 limits"},
		{slices.Contains([]string{"always", "above", "never"}, s.Approval.Start) && slices.Contains([]string{"always", "above", "never"}, s.Approval.Raise), "An approval is needed always, above an amount, or never"},
		{s.Approval.StartAbove >= 0 && between(s.Approval.RaisePercent, 0, 1000), "Give the amount or the percentage above which someone must approve"},
		{between(s.Pace.GapSeconds, 0, 3600), "Wait 0 to 3,600 seconds between changes"},
		{between(s.Pace.PerMinute, 1, 10_000), "Allow 1 to 10,000 requests a minute"},
		{between(s.Pace.PerDay, 1, 1_000_000), "Allow 1 to 1,000,000 requests a day"},
		{between(s.Pace.Retries, 0, 10), "Try again 0 to 10 times"},
		{between(s.Pace.PausePercent, 10, 95), "Pause at 10 to 95 percent of a network's allowance"},
		{between(s.Patterns.Clicks, 1, 1_000_000) && between(s.Patterns.Ads, 2, 1000), "Count ads from 1 click, and patterns from 2 ads"},
		{between(s.Patterns.Group, 2, 1000) && between(s.Patterns.GroupResults, 0, 100_000) && between(s.Patterns.Winners, 5, 50) && between(s.Patterns.Chance, 1, 50) && between(s.Patterns.Settled, 0, 28), "Compare ad sets of 2 ads or more, call 5 to 50 percent winners, allow 1 to 50 percent luck, and wait at most 28 days"},
		{s.Wear.Frequency >= 1 && s.Wear.Frequency <= 50 && between(s.Wear.Drop, 5, 95), "An ad wears out at 1 to 50 times a person, or when its click rate falls 5 to 95 percent"},
		{between(s.Import.Minutes, 15, 1440), "Read accounts every 15 to 1,440 minutes"},
		{between(s.Import.Days, 1, 30) && between(s.Import.FullDays, s.Import.Days, 90), "Read the last 1 to 30 days each time, and up to 90 once a day"},
	} {
		if !c.ok {
			return bad("%s", c.say)
		}
	}
	var err error
	if s.Tracking, err = checkTracking(s.Tracking); err != nil {
		return err
	}
	if s.AccountTracking == nil {
		s.AccountTracking = map[string]string{}
	}
	for id, v := range s.AccountTracking {
		if !uuidText.MatchString(id) {
			return bad("Name the account a tracking code is for")
		}
		if v, err = checkTracking(v); err != nil {
			return err
		}
		if s.AccountTracking[id] = v; v == "" {
			delete(s.AccountTracking, id)
		}
	}
	return nil
}

// checkTracking tidies the codes added after a link's question mark.
func checkTracking(s string) (string, error) {
	s = strings.TrimLeft(strings.TrimSpace(s), "?&")
	if len(s) > 2000 || strings.ContainsAny(s, " \r\n\t#") {
		return s, bad("Tracking codes are written as name=value&name=value, without spaces")
	}
	for _, p := range strings.Split(s, "&") {
		if s != "" && (!strings.Contains(p, "=") || strings.HasPrefix(p, "=")) {
			return s, bad("%s is not a tracking code. Write name=value", clip(p, 60))
		}
	}
	return s, nil
}

func (s Settings) trackingFor(account string) string {
	return firstOf(s.AccountTracking[account], s.Tracking)
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	s := usualSettings()
	var data []byte
	var revision int
	err := m.DB.QueryRow(ctx, `SELECT data,revision FROM advertising_settings WHERE tenant_id=$1`, owner(ctx)).Scan(&data, &revision)
	if missing(err) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	s.Revision = revision
	return s, err
}

func (m *Module) readSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.settings(r.Context())
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	if !m.mustManage(w, r) {
		return raw{}, nil
	}
	ctx := r.Context()
	before, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	// What a caller leaves out stays as it is. Maps are not merged, so a
	// tracking code can be taken away.
	s := before
	s.AccountTracking = nil
	if !platform.Decode(w, r, &s) {
		return raw{}, nil
	}
	if s.AccountTracking == nil {
		s.AccountTracking = before.AccountTracking
	}
	if s.Revision != before.Revision {
		return nil, changedMeanwhile
	}
	if err = s.check(); err != nil {
		return nil, err
	}
	s.Revision++
	tag, err := m.DB.Exec(ctx, `INSERT INTO advertising_settings(id,data,revision,tenant_id) VALUES($1,$2,1,$3)
 ON CONFLICT(tenant_id) DO UPDATE SET data=$2,revision=advertising_settings.revision+1 WHERE advertising_settings.revision=$4`, platform.ID(), asJSON(s), owner(ctx), before.Revision)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, changedMeanwhile
	}
	m.audited(r, "advertising.settings.save", "settings", before, s)
	return s, nil
}

// Brakes are what stops the workspace from changing anything.
type Brakes struct {
	// QueuePaused holds the publishing queue. Pausing ads still goes on.
	QueuePaused bool       `json:"queuePaused"`
	QueueBy     string     `json:"queueBy"`
	Stopped     bool       `json:"stopped"`
	StoppedBy   string     `json:"stoppedBy"`
	StoppedAt   *time.Time `json:"stoppedAt"`
	Why         string     `json:"why"`
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type executor interface {
	rowQuerier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (m *Module) brakes(ctx context.Context, q rowQuerier) (Brakes, error) {
	var b Brakes
	var data []byte
	err := q.QueryRow(ctx, `SELECT data FROM advertising_brakes WHERE tenant_id=$1`, owner(ctx)).Scan(&data)
	if missing(err) {
		return b, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &b)
	}
	return b, err
}

func (m *Module) setBrakes(ctx context.Context, q executor, b Brakes) error {
	_, err := q.Exec(ctx, `INSERT INTO advertising_brakes(id,data,tenant_id) VALUES($1,$2,$3) ON CONFLICT(tenant_id) DO UPDATE SET data=$2`, platform.ID(), asJSON(b), owner(ctx))
	return err
}
