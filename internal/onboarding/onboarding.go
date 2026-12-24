// Package onboarding holds how far each person is with getting started: the
// welcome page, the setup checklist, the tours and What's New
// (docs/ONBOARDING.md). State is per person and per tenant, goes with the
// account, and is never sent anywhere.
//
// Nothing here grants access or hides anything for good: checklist items a
// person's role cannot do are left out of their list, and the web app leaves
// out what Sections hide.
package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/plaintext"
	"wemanageit/internal/platform/tenant"
)

// Schema adds each person's state and each tenant's settings (the
// platform's are the instance's). since is when onboarding arrived: people
// whose accounts are older are not shown the welcome page on their own, so
// an upgrade does not greet everyone as if they were new.
const Schema = `
CREATE TABLE IF NOT EXISTS onboarding_state(tenant_id bigint NOT NULL DEFAULT 1,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 welcome_seen_at timestamptz,goals text[] NOT NULL DEFAULT '{}',checklist_dismissed boolean NOT NULL DEFAULT false,
 hints boolean NOT NULL DEFAULT true,items jsonb NOT NULL DEFAULT '{}',tours jsonb NOT NULL DEFAULT '{}',news_seen integer,
 updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(tenant_id,user_id));
CREATE TABLE IF NOT EXISTS onboarding_settings(tenant_id bigint PRIMARY KEY DEFAULT 1,value jsonb NOT NULL DEFAULT '{}',
 since timestamptz NOT NULL DEFAULT now(),version text NOT NULL DEFAULT '',version_at timestamptz NOT NULL DEFAULT now(),
 revision integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO onboarding_settings(tenant_id,since) SELECT 1,CASE WHEN EXISTS(SELECT 1 FROM users) THEN now() ELSE 'epoch'::timestamptz END ON CONFLICT DO NOTHING;
`

// Querier is a pool, a connection or a transaction.
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Goals are the answers to "What do you want to do first?". They order the
// checklist and the quick start cards; they hide nothing.
var Goals = []string{"monitor", "containers", "backup", "automate", "secure", "explore"}

// Cards are the parts of the welcome page an administrator can hide.
var Cards = []string{"health", "goals", "quick-start", "preferences", "sample-data", "find-again"}

// Problems a caller answers with 400.
var (
	ErrGoal    = errors.New("goals may name " + strings.Join(Goals, ", "))
	ErrCard    = errors.New("hiddenCards may name " + strings.Join(Cards, ", "))
	ErrItem    = errors.New("There is no such checklist item")
	ErrState   = errors.New("Set an item to done, skipped or auto")
	ErrTour    = errors.New("Name a tour in lowercase letters, digits, dots, colons and hyphens, with a version from 1 to 100000")
	ErrOutcome = errors.New("A tour's outcome is completed, skipped or dismissed")
	ErrTours   = errors.New("Too many tours are remembered for your account")
	ErrMessage = errors.New("The welcome message may have up to 2000 characters")
	ErrLinks   = errors.New("Add up to 10 links, each with a label of up to 80 characters")
	ErrURL     = errors.New("Links must start with http:// or https://, name a host and hold no user name or password")
)

// ErrChanged is a save over settings someone else saved since they were
// read; a caller answers it with 409.
var ErrChanged = errors.New("The settings changed since you opened them; reload and try again")

// Invalid says whether err is one of the problems above.
func Invalid(err error) bool {
	for _, e := range []error{ErrGoal, ErrCard, ErrItem, ErrState, ErrTour, ErrOutcome, ErrTours, ErrMessage, ErrLinks, ErrURL} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Link is one of the administrator's links on the welcome page.
type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Settings are what an administrator decides for the instance, or a Tenant
// Admin for their tenant.
type Settings struct {
	// Enabled shows the welcome page, the checklist and tours on their own.
	// Off, they still open from Help.
	Enabled bool `json:"enabled"`
	// Message is the administrator's note, plain text.
	Message string `json:"message"`
	Links   []Link `json:"links"`
	// HiddenCards are parts of the welcome page left out for everyone.
	HiddenCards []string `json:"hiddenCards"`
	// HiddenItems are checklist items that do not apply here.
	HiddenItems []string `json:"hiddenItems"`
	// WhatsNew opens What's New by itself once after an upgrade.
	WhatsNew bool `json:"whatsNew"`
	// PageTours offers a page's tour in a banner on the page.
	PageTours bool `json:"pageTours"`
	// RequireTour starts the main tour at each sign-in until it is finished.
	// It can still be closed.
	RequireTour bool `json:"requireTour"`
	// Version is the one read; a save must name it.
	Version int `json:"version"`
}

// Defaults are the settings nobody changed.
func Defaults() Settings {
	return Settings{Enabled: true, Links: []Link{}, HiddenCards: []string{}, HiddenItems: []string{}, WhatsNew: true, PageTours: true, Version: 1}
}

// ValidURL says whether a link may be shown: http or https only, to a named
// host, without credentials.
func ValidURL(s string) bool {
	if len(s) > 500 || plaintext.Control(s, false) || strings.ContainsAny(s, " \\\"'<>`") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}

func names(list, known []string, bad error) ([]string, error) {
	out := []string{}
	for _, s := range list {
		if !slices.Contains(known, s) {
			return nil, bad
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out, nil
}

// Normalize checks settings an administrator sends. The message and labels
// are plain text: they are stored as written and only ever shown as text.
func (s Settings) Normalize() (Settings, error) {
	s.Message = strings.TrimSpace(strings.ReplaceAll(s.Message, "\r\n", "\n"))
	if !utf8.ValidString(s.Message) || utf8.RuneCountInString(s.Message) > 2000 || plaintext.Control(s.Message, true) {
		return s, ErrMessage
	}
	if len(s.Links) > 10 {
		return s, ErrLinks
	}
	links := []Link{}
	for _, l := range s.Links {
		l.Label, l.URL = strings.TrimSpace(l.Label), strings.TrimSpace(l.URL)
		if l.Label == "" || !utf8.ValidString(l.Label) || utf8.RuneCountInString(l.Label) > 80 || plaintext.Control(l.Label, false) {
			return s, ErrLinks
		}
		if !ValidURL(l.URL) {
			return s, ErrURL
		}
		links = append(links, l)
	}
	s.Links = links
	var err error
	if s.HiddenCards, err = names(s.HiddenCards, Cards, ErrCard); err != nil {
		return s, err
	}
	s.HiddenItems, err = names(s.HiddenItems, ItemKeys(), ErrItem)
	return s, err
}

// stored is the settings with when onboarding arrived.
type stored struct {
	Settings
	since time.Time
}

func loadSettings(ctx context.Context, q Querier, t tenant.ID) (stored, error) {
	s := stored{Settings: Defaults()}
	var raw []byte
	var revision int
	// A tenant that never changed its settings started when onboarding
	// arrived on the instance.
	err := q.QueryRow(ctx, `SELECT COALESCE((SELECT value FROM onboarding_settings WHERE tenant_id=$1),'{}'),
 COALESCE((SELECT since FROM onboarding_settings WHERE tenant_id=1),now()),COALESCE((SELECT revision FROM onboarding_settings WHERE tenant_id=$1),1)`, int64(t)).Scan(&raw, &s.since, &revision)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(raw, &s.Settings); err != nil {
		return s, err
	}
	s.Version = revision
	// Stored links are checked again: a row restored or edited by hand must
	// not put another kind of link on the page.
	s.Links = slices.DeleteFunc(append([]Link{}, s.Links...), func(l Link) bool { return !ValidURL(l.URL) })
	if s.HiddenCards == nil {
		s.HiddenCards = []string{}
	}
	if s.HiddenItems == nil {
		s.HiddenItems = []string{}
	}
	return s, nil
}

// LoadSettings reads a tenant's settings, or the instance's.
func LoadSettings(ctx context.Context, q Querier, t tenant.ID) (Settings, error) {
	s, err := loadSettings(ctx, q, t)
	return s.Settings, err
}

// SaveSettings stores normalized settings over the version they were read
// as, and returns those before and after. ErrChanged says someone else
// saved in between.
func SaveSettings(ctx context.Context, q Querier, t tenant.ID, s Settings) (before, after Settings, err error) {
	if before, err = LoadSettings(ctx, q, t); err != nil {
		return before, s, err
	}
	if s.Version != before.Version {
		return before, s, ErrChanged
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return before, s, err
	}
	// The version is compared again as the row is written, so of two saves
	// at the same moment one is refused.
	tag, err := q.Exec(ctx, `INSERT INTO onboarding_settings(tenant_id,value,revision) VALUES($1,$2,2)
 ON CONFLICT(tenant_id) DO UPDATE SET value=EXCLUDED.value,revision=onboarding_settings.revision+1,updated_at=now() WHERE onboarding_settings.revision=$3`, int64(t), raw, s.Version)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrChanged
	}
	s.Version++
	return before, s, err
}

// NoteVersion records when this instance first ran a version, the date
// What's New shows.
func NoteVersion(ctx context.Context, q Querier, version string) error {
	_, err := q.Exec(ctx, `UPDATE onboarding_settings SET version=$1,version_at=now() WHERE tenant_id=1 AND version<>$1`, version)
	return err
}

// Tour is what a person did with a tour.
type Tour struct {
	Version int       `json:"version"`
	Outcome string    `json:"outcome"`
	At      time.Time `json:"at"`
}

// Person is whose state is read.
type Person struct {
	ID     string
	Role   string
	Tenant tenant.ID
	// Quiet is someone whose visit is not theirs to be welcomed on, such as
	// platform staff with support access to a tenant.
	Quiet bool
}

// State is one person's onboarding.
type State struct {
	// Enabled is false when an administrator turned onboarding off: nothing
	// opens by itself.
	Enabled bool `json:"enabled"`
	// ShowWelcome says the welcome page should open by itself now.
	ShowWelcome bool `json:"showWelcome"`
	// Setup is true for administrators, whose welcome page helps set the
	// install up; everyone else's says what their role can do.
	Setup bool     `json:"setup"`
	Goals []string `json:"goals"`
	// Hints shows tour banners on pages.
	Hints     bool            `json:"hints"`
	Checklist Checklist       `json:"checklist"`
	Tours     map[string]Tour `json:"tours"`
	// News says What's New has something this person has not seen.
	News bool `json:"news"`
	// ShowNews says What's New should open by itself now.
	ShowNews    bool     `json:"showNews"`
	RequireTour bool     `json:"requireTour"`
	Message     string   `json:"message"`
	Links       []Link   `json:"links"`
	HiddenCards []string `json:"hiddenCards"`
}

type row struct {
	seen               *time.Time
	goals              []string
	dismissed, hints   bool
	items              map[string]string
	tours              map[string]Tour
	news               *int
	created            time.Time
	itemsRaw, toursRaw []byte
}

func load(ctx context.Context, q Querier, p Person) (row, error) {
	r := row{hints: true, items: map[string]string{}, tours: map[string]Tour{}}
	err := q.QueryRow(ctx, `SELECT s.welcome_seen_at,COALESCE(s.goals,'{}'),COALESCE(s.checklist_dismissed,false),COALESCE(s.hints,true),
 COALESCE(s.items,'{}'),COALESCE(s.tours,'{}'),s.news_seen,
 COALESCE((SELECT added_at FROM tenant_members m WHERE m.tenant_id=$2 AND m.user_id=u.id AND $2<>1),u.created_at)
 FROM users u LEFT JOIN onboarding_state s ON s.user_id=u.id AND s.tenant_id=$2 WHERE u.id::text=$1`, p.ID, int64(p.Tenant)).
		Scan(&r.seen, &r.goals, &r.dismissed, &r.hints, &r.itemsRaw, &r.toursRaw, &r.news, &r.created)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(r.itemsRaw, &r.items); err == nil {
		err = json.Unmarshal(r.toursRaw, &r.tours)
	}
	return r, err
}

// Load reads a person's onboarding. The checklist and What's New are the
// platform's: a tenant has its own getting started list, and is not told
// the platform's version.
func Load(ctx context.Context, q Querier, p Person) (State, error) {
	set, err := loadSettings(ctx, q, p.Tenant)
	if err != nil {
		return State{}, err
	}
	r, err := load(ctx, q, p)
	if err != nil {
		return State{}, err
	}
	out := State{Enabled: set.Enabled && !p.Quiet, Setup: p.Role == "admin" && p.Tenant == tenant.Platform, Goals: r.goals,
		Hints: r.hints && set.PageTours && set.Enabled && !p.Quiet, Tours: r.tours, RequireTour: set.RequireTour && set.Enabled && !p.Quiet,
		Message: set.Message, Links: set.Links, HiddenCards: set.HiddenCards, Checklist: Checklist{Items: []Item{}, Dismissed: r.dismissed}}
	if out.Goals == nil {
		out.Goals = []string{}
	}
	out.ShowWelcome = out.Enabled && r.seen == nil && !r.created.Before(set.since)
	if p.Tenant != tenant.Platform {
		return out, nil
	}
	if out.Checklist.Items, err = checklist(ctx, q, p, r.items, set.HiddenItems); err != nil {
		return State{}, err
	}
	for _, i := range out.Checklist.Items {
		if i.State != Open {
			out.Checklist.Finished++
		}
	}
	out.Checklist.Total = len(out.Checklist.Items)
	out.News = len(unseen(r, p.Role)) > 0
	out.ShowNews = out.News && out.Enabled && set.WhatsNew && !out.ShowWelcome
	return out, nil
}

// Change is what a person may change about their own state; a field left out
// stays as it is.
type Change struct {
	// WelcomeSeen says the welcome page was opened, skipped or finished.
	WelcomeSeen        *bool     `json:"welcomeSeen,omitempty"`
	Goals              *[]string `json:"goals,omitempty"`
	ChecklistDismissed *bool     `json:"checklistDismissed,omitempty"`
	Hints              *bool     `json:"hints,omitempty"`
	// NewsSeen true says everything in What's New so far was seen.
	NewsSeen *bool `json:"newsSeen,omitempty"`
}

func ensure(ctx context.Context, q Querier, p Person) error {
	_, err := q.Exec(ctx, `INSERT INTO onboarding_state(tenant_id,user_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, int64(p.Tenant), p.ID)
	return err
}

// Apply saves a change to the person's own state.
func Apply(ctx context.Context, q Querier, p Person, c Change) error {
	var goals []string
	if c.Goals != nil {
		var err error
		if goals, err = names(*c.Goals, Goals, ErrGoal); err != nil {
			return err
		}
	}
	if err := ensure(ctx, q, p); err != nil {
		return err
	}
	var news *int
	if c.NewsSeen != nil && *c.NewsSeen {
		n := latest()
		news = &n
	}
	_, err := q.Exec(ctx, `UPDATE onboarding_state SET
 welcome_seen_at=CASE WHEN $3::boolean IS NULL THEN welcome_seen_at WHEN $3 THEN COALESCE(welcome_seen_at,now()) END,
 goals=COALESCE($4::text[],goals),checklist_dismissed=COALESCE($5,checklist_dismissed),hints=COALESCE($6,hints),
 news_seen=COALESCE($7,news_seen),updated_at=now() WHERE tenant_id=$1 AND user_id=$2`,
		int64(p.Tenant), p.ID, c.WelcomeSeen, goals, c.ChecklistDismissed, c.Hints, news)
	return err
}

// TourInput is what a person did with a tour.
type TourInput struct {
	Version int `json:"version"`
	// Outcome is completed, skipped or dismissed (its banner was put away).
	Outcome string `json:"outcome"`
}

// ResetInput starts onboarding again for one person or everyone.
type ResetInput struct {
	// Scope is user or everyone.
	Scope string `json:"scope"`
	// UserID names the person for scope user.
	UserID string `json:"userId,omitempty"`
}

// ResetResult says how many people were reset.
type ResetResult struct {
	People int64 `json:"people"`
}

var tourPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]{0,79}$`)

// maxTours bounds what one account can store.
const maxTours = 200

// SaveTour remembers what a person did with a version of a tour. Finishing
// a tour is kept: replaying it and closing it early does not undo it.
func SaveTour(ctx context.Context, q Querier, p Person, id string, version int, outcome string) error {
	if !tourPattern.MatchString(id) || version < 1 || version > 100000 {
		return ErrTour
	}
	if outcome != "completed" && outcome != "skipped" && outcome != "dismissed" {
		return ErrOutcome
	}
	if err := ensure(ctx, q, p); err != nil {
		return err
	}
	raw, _ := json.Marshal(Tour{Version: version, Outcome: outcome, At: time.Now().UTC()})
	tag, err := q.Exec(ctx, `UPDATE onboarding_state SET tours=CASE WHEN tours->$3::text->>'outcome'='completed' AND (tours->$3::text->>'version')::int>=$5::int AND $6::text<>'completed' THEN tours
 ELSE jsonb_set(tours,ARRAY[$3::text],$4::jsonb) END,updated_at=now()
 WHERE tenant_id=$1 AND user_id=$2 AND (tours ? $3::text OR (SELECT count(*) FROM jsonb_object_keys(tours))<$7::int)`,
		int64(p.Tenant), p.ID, id, raw, version, outcome, maxTours)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrTours
	}
	return err
}

// SetItem marks a checklist item done or skipped for the person, or (auto)
// goes back to what the instance says.
func SetItem(ctx context.Context, q Querier, p Person, key, state string) error {
	if !slices.Contains(ItemKeys(), key) {
		return ErrItem
	}
	if state != Done && state != Skipped && state != "auto" {
		return ErrState
	}
	if err := ensure(ctx, q, p); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `UPDATE onboarding_state SET items=CASE WHEN $4::text='auto' THEN items-$3::text ELSE jsonb_set(items,ARRAY[$3::text],to_jsonb($4::text)) END,updated_at=now()
 WHERE tenant_id=$1 AND user_id=$2`, int64(p.Tenant), p.ID, key, state)
	return err
}

// Reset starts one person's onboarding again: the welcome page opens by
// itself, and tours, goals, marks and banners are as on the first day.
// What's New stays seen, so the past is not announced again.
func Reset(ctx context.Context, q Querier, p Person) error {
	_, err := q.Exec(ctx, `INSERT INTO onboarding_state(tenant_id,user_id,news_seen) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET welcome_seen_at=NULL,goals='{}',checklist_dismissed=false,hints=true,items='{}',tours='{}',news_seen=$3,updated_at=now()`,
		int64(p.Tenant), p.ID, latest())
	return err
}

// Forget deletes one person's state in a tenant, when they leave it.
func Forget(ctx context.Context, q Querier, p Person) error {
	_, err := q.Exec(ctx, `DELETE FROM onboarding_state WHERE tenant_id=$1 AND user_id::text=$2`, int64(p.Tenant), p.ID)
	return err
}

// ResetEveryone does what Reset does for everyone who has state in the
// tenant, and says how many people that is.
func ResetEveryone(ctx context.Context, q Querier, t tenant.ID) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE onboarding_state SET welcome_seen_at=NULL,goals='{}',checklist_dismissed=false,hints=true,items='{}',tours='{}',updated_at=now() WHERE tenant_id=$1`, int64(t))
	return tag.RowsAffected(), err
}
