package business

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// This file holds what the parts of People share: who the caller is here,
// who is on whose team, and the area's settings.

const staffSchema = `
CREATE TABLE IF NOT EXISTS business_people_settings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), data jsonb NOT NULL DEFAULT '{}', since date NOT NULL DEFAULT CURRENT_DATE, revision integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_jobs(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, kind text NOT NULL DEFAULT 'change' CHECK(kind IN ('change','back','second')),
 from_on date NOT NULL, until_on date, title text NOT NULL DEFAULT '', team text NOT NULL DEFAULT '', manager_id uuid REFERENCES business_people(id) ON DELETE SET NULL, location text NOT NULL DEFAULT '',
 probation_on date, note text NOT NULL DEFAULT '', pay text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_private(
 id uuid PRIMARY KEY, person_id uuid NOT NULL UNIQUE REFERENCES business_people(id) ON DELETE CASCADE, details text NOT NULL DEFAULT '', bank text NOT NULL DEFAULT '', bank_by text NOT NULL DEFAULT '', bank_at timestamptz,
 revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_views(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, by_account text NOT NULL, by_name text NOT NULL, reason text NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_documents(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, name text NOT NULL, file_name text NOT NULL DEFAULT '', file_type text NOT NULL DEFAULT '', size integer NOT NULL DEFAULT 0, body bytea NOT NULL,
 digest text NOT NULL DEFAULT '', ends_on date, reminded integer, visible boolean NOT NULL DEFAULT false, signing boolean NOT NULL DEFAULT false, signed_at timestamptz, signed_name text NOT NULL DEFAULT '', signed_from text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_leave(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, kind text NOT NULL, from_on date NOT NULL, until_on date NOT NULL, half boolean NOT NULL DEFAULT false, days jsonb NOT NULL, note text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('asked','approved','declined','cancelled')), decided_by text NOT NULL DEFAULT '', decided_for text NOT NULL DEFAULT '', decided_at timestamptz, answer text NOT NULL DEFAULT '', absence_id text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), CHECK(until_on>=from_on));
CREATE TABLE IF NOT EXISTS business_leave_changes(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, kind text NOT NULL, year integer NOT NULL, days numeric(6,2) NOT NULL, note text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_standins(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), person_id uuid NOT NULL UNIQUE REFERENCES business_people(id) ON DELETE CASCADE, standin_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, from_on date NOT NULL, until_on date NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now(), CHECK(standin_id<>person_id AND until_on>=from_on));
CREATE TABLE IF NOT EXISTS business_equipment(
 id uuid PRIMARY KEY, tag text NOT NULL DEFAULT '', kind text NOT NULL DEFAULT '', name text NOT NULL, serial text NOT NULL DEFAULT '', warranty_on date, notes text NOT NULL DEFAULT '', asset_id uuid, retired_on date,
 person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, handed_at timestamptz, due_on date, confirming boolean NOT NULL DEFAULT false, confirmed_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_equipment_log(
 id uuid PRIMARY KEY, equipment_id uuid NOT NULL REFERENCES business_equipment(id) ON DELETE CASCADE, person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, what text NOT NULL CHECK(what IN ('handed','confirmed','returned')), note text NOT NULL DEFAULT '',
 by_name text NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_checklists(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('joining','leaving')), steps jsonb NOT NULL DEFAULT '[]', heir text NOT NULL DEFAULT '', closed_at timestamptz,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_hours(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, day date NOT NULL, minutes integer NOT NULL CHECK(minutes BETWEEN 1 AND 1440), about text NOT NULL DEFAULT '', company_id uuid REFERENCES business_companies(id) ON DELETE SET NULL,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_sheets(
 id uuid PRIMARY KEY, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, week date NOT NULL, state text NOT NULL CHECK(state IN ('sent','approved','returned')), days jsonb NOT NULL DEFAULT '{}', note text NOT NULL DEFAULT '',
 decided_by text NOT NULL DEFAULT '', decided_for text NOT NULL DEFAULT '', decided_at timestamptz, updated_at timestamptz NOT NULL DEFAULT now(), UNIQUE(person_id,week));
CREATE TABLE IF NOT EXISTS business_policies(
 id uuid PRIMARY KEY, title text NOT NULL, page_id text NOT NULL DEFAULT '', page_revision integer NOT NULL DEFAULT 0, version integer NOT NULL DEFAULT 1, body text NOT NULL, team text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', due_on date, asked_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_policy_texts(
 policy_id uuid NOT NULL REFERENCES business_policies(id) ON DELETE CASCADE, version integer NOT NULL, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(policy_id,version));
CREATE TABLE IF NOT EXISTS business_policy_accepts(
 policy_id uuid NOT NULL REFERENCES business_policies(id) ON DELETE CASCADE, version integer NOT NULL, person_id uuid NOT NULL REFERENCES business_people(id) ON DELETE CASCADE, address text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(policy_id,person_id,version));
CREATE TABLE IF NOT EXISTS business_news(
 id uuid PRIMARY KEY, title text NOT NULL, body text NOT NULL DEFAULT '', team text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', until_on date, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_letters(
 id uuid PRIMARY KEY, name text NOT NULL, body text NOT NULL, used integer NOT NULL DEFAULT 0, updated_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_data_requests(
 id uuid PRIMARY KEY, person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, name text NOT NULL, kind text NOT NULL CHECK(kind IN ('copy','delete')), asked_on date NOT NULL, note text NOT NULL DEFAULT '', done_at timestamptz, done_by text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_holds(
 person_id uuid PRIMARY KEY REFERENCES business_people(id) ON DELETE CASCADE, reason text NOT NULL, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_guests(
 person_id uuid PRIMARY KEY REFERENCES business_people(id) ON DELETE CASCADE, digest text NOT NULL UNIQUE, until_on date NOT NULL, seen_at timestamptz, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
`

const staffIndexes = `
CREATE UNIQUE INDEX IF NOT EXISTS business_people_settings_one ON business_people_settings(tenant_id);
CREATE INDEX IF NOT EXISTS business_jobs_person ON business_jobs(person_id,from_on DESC);
CREATE INDEX IF NOT EXISTS business_views_person ON business_views(person_id,at DESC);
CREATE INDEX IF NOT EXISTS business_documents_person ON business_documents(person_id);
CREATE INDEX IF NOT EXISTS business_documents_ends ON business_documents(tenant_id,ends_on) WHERE ends_on IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_leave_person ON business_leave(person_id,from_on);
CREATE INDEX IF NOT EXISTS business_leave_days ON business_leave(tenant_id,from_on,until_on);
CREATE INDEX IF NOT EXISTS business_leave_changes_person ON business_leave_changes(person_id,year);
CREATE UNIQUE INDEX IF NOT EXISTS business_equipment_tag ON business_equipment(tenant_id,lower(tag)) WHERE tag<>'';
CREATE UNIQUE INDEX IF NOT EXISTS business_equipment_asset ON business_equipment(tenant_id,asset_id) WHERE asset_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_equipment_person ON business_equipment(person_id);
CREATE INDEX IF NOT EXISTS business_equipment_log_item ON business_equipment_log(equipment_id,at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS business_checklists_open ON business_checklists(person_id,kind) WHERE closed_at IS NULL;
CREATE INDEX IF NOT EXISTS business_hours_person ON business_hours(person_id,day);
CREATE INDEX IF NOT EXISTS business_policy_accepts_person ON business_policy_accepts(person_id);
CREATE INDEX IF NOT EXISTS business_news_at ON business_news(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_data_requests_at ON business_data_requests(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_sheets_week ON business_sheets(tenant_id,week);
`

// HRRecords opens pay, private details and documents. It is a separated
// right: with separation of duties on, administrators need it given too.
const HRRecords = "business.hr"

// LeaveKind is a kind of leave.
type LeaveKind struct {
	// ID stays when the name changes; empty for a new one.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Days are the days a year, and Carry how many unused ones move to the
	// next year.
	Days  float64 `json:"days"`
	Carry float64 `json:"carry"`
	// Limited kinds cannot go below zero.
	Limited bool `json:"limited"`
	// Asks says that someone has to approve it.
	Asks bool `json:"asks"`
	// Quiet kinds, such as sick leave, show as away to everyone but the
	// person and those who manage people.
	Quiet bool `json:"quiet"`
}

// LeavePlace is what differs for people at one location.
type LeavePlace struct {
	// Location is as in the directory. The first place has none, and is for
	// everyone else.
	Location string `json:"location"`
	// Holidays is a calendar of public holidays, or empty.
	Holidays string `json:"holidays"`
	// Extra are days off of your own, as 2027-01-31.
	Extra []string `json:"extra"`
	// Weekdays are the working days: 1 is Monday and 7 is Sunday.
	Weekdays []int `json:"weekdays"`
	// Days are the days a year by kind, where they differ.
	Days map[string]float64 `json:"days"`
}

// ManagerSees says what managers see about the people below them.
type ManagerSees struct {
	LeaveKind bool `json:"leaveKind"`
	Documents bool `json:"documents"`
	Pay       bool `json:"pay"`
}

// PeopleSettings are the settings of the People area.
type PeopleSettings struct {
	Kinds  []LeaveKind  `json:"kinds"`
	Places []LeavePlace `json:"places"`
	// Remind are the days before a document ends.
	Remind   []int       `json:"remind"`
	Managers ManagerSees `json:"managers"`
	// Joining and Leaving are the steps of a new checklist.
	Joining []StepInput `json:"joining"`
	Leaving []StepInput `json:"leaving"`
	// Zone is the time zone in which accounts are switched on at JoinAt on
	// the first day, and ended at LeaveAt on the last, such as 17:00.
	Zone    string `json:"zone"`
	JoinAt  string `json:"joinAt"`
	LeaveAt string `json:"leaveAt"`
	// Hours are those of a working day, for time sheets.
	Hours float64 `json:"hours"`
	// Company is the name that letters use.
	Company string `json:"company"`
	// Keep says for how many years records stay after someone left.
	Keep Keep `json:"keep"`
	// Calendars are the calendars of public holidays there are, by ID. They
	// are only read.
	Calendars []Ref `json:"calendars"`
	Revision  int   `json:"revision"`

	since string
}

func usualPeople() PeopleSettings {
	return PeopleSettings{
		Kinds:  []LeaveKind{{ID: "vacation", Name: "Vacation", Days: 15, Carry: 5, Limited: true, Asks: true}, {ID: "sick", Name: "Sick", Days: 10, Quiet: true}, {ID: "personal", Name: "Personal Day", Days: 2, Limited: true, Asks: true}},
		Places: []LeavePlace{{Weekdays: []int{1, 2, 3, 4, 5}, Extra: []string{}, Days: map[string]float64{}}}, Remind: []int{60, 30, 7}, Managers: ManagerSees{LeaveKind: true, Documents: true}, Calendars: calendars,
		Joining: usualJoining, Leaving: usualLeaving, Zone: "UTC", JoinAt: "09:00", LeaveAt: "17:00", Hours: 8,
	}
}

func (m *Module) peopleSettings(ctx context.Context, q querier) (PeopleSettings, error) {
	s := usualPeople()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT data,revision,since::text FROM business_people_settings WHERE tenant_id=$1`, owner(ctx)).Scan(&raw, &s.Revision, &s.since)
	if err == pgx.ErrNoRows {
		s.since = m.today()
		return s, nil
	}
	if err != nil {
		return s, err
	}
	saved := PeopleSettings{Revision: s.Revision, since: s.since}
	err = json.Unmarshal(raw, &saved)
	saved.Calendars, saved.Revision = calendars, s.Revision
	return saved, err
}

func (m *Module) readPeopleSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.peopleSettings(r.Context(), m.DB)
}

func (s *PeopleSettings) check(before PeopleSettings) error {
	if len(s.Kinds) == 0 || len(s.Kinds) > 20 {
		return bad("Keep between 1 and 20 kinds of leave")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for i := range s.Kinds {
		k := &s.Kinds[i]
		if err := tidyAll(tidy{"The name of a kind", &k.Name, 60}); err != nil {
			return err
		}
		if k.Name == "" || names[strings.ToLower(k.Name)] {
			return bad("Give each kind of leave a name of its own")
		}
		names[strings.ToLower(k.Name)] = true
		if !halves(k.Days, 366) || !halves(k.Carry, 366) {
			return bad("Days are whole or half, up to 366")
		}
		if !slices.ContainsFunc(before.Kinds, func(b LeaveKind) bool { return b.ID == k.ID }) || ids[k.ID] {
			k.ID = platform.ID()
		}
		ids[k.ID] = true
	}
	if len(s.Places) == 0 || len(s.Places) > 50 || s.Places[0].Location != "" {
		return bad("The first place is for everyone, and has no location")
	}
	seen := map[string]bool{}
	for i := range s.Places {
		p := &s.Places[i]
		if err := tidyAll(tidy{"The location", &p.Location, 120}); err != nil {
			return err
		}
		if seen[strings.ToLower(p.Location)] || i > 0 && p.Location == "" {
			return bad("Name each location once")
		}
		seen[strings.ToLower(p.Location)] = true
		if p.Holidays != "" && !slices.ContainsFunc(calendars, func(c Ref) bool { return c.ID == p.Holidays }) {
			return bad("That calendar of public holidays was not found")
		}
		slices.Sort(p.Weekdays)
		p.Weekdays = slices.Compact(p.Weekdays)
		if len(p.Weekdays) == 0 || p.Weekdays[0] < 1 || p.Weekdays[len(p.Weekdays)-1] > 7 {
			return bad("Choose at least one working day")
		}
		if len(p.Extra) > 100 {
			return bad("Keep at most 100 days off of your own")
		}
		for _, d := range p.Extra {
			if err := checkDay("A day off", d); err != nil || d == "" {
				return bad("Write days off as 2027-01-31")
			}
		}
		slices.Sort(p.Extra)
		p.Extra = slices.Compact(append([]string{}, p.Extra...))
		days := map[string]float64{}
		for id, n := range p.Days {
			if !halves(n, 366) {
				return bad("Days are whole or half, up to 366")
			}
			if ids[id] {
				days[id] = n
			}
		}
		p.Days = days
	}
	for _, list := range [][]StepInput{s.Joining, s.Leaving} {
		if len(list) > 60 {
			return bad("A checklist has at most 60 steps")
		}
		for i := range list {
			if err := list[i].check(); err != nil {
				return err
			}
		}
	}
	if _, err := time.LoadLocation(s.Zone); err != nil || s.Zone == "" || s.Zone == "Local" {
		return bad("Choose a time zone such as America/Toronto")
	}
	for _, at := range []string{s.JoinAt, s.LeaveAt} {
		if _, err := time.Parse("15:04", at); err != nil || len(at) != 5 {
			return bad("Write times as 09:00")
		}
	}
	if s.Hours <= 0 || s.Hours > 24 {
		return bad("A working day has up to 24 hours")
	}
	if err := tidyAll(tidy{"The company", &s.Company, 160}); err != nil {
		return err
	}
	for _, n := range []int{s.Keep.Hours, s.Keep.Leave, s.Keep.Documents, s.Keep.Private} {
		if n < 0 || n > 100 {
			return bad("Records stay for up to 100 years, or 0 for always")
		}
	}
	slices.Sort(s.Remind)
	s.Remind = slices.Compact(append([]int{}, s.Remind...))
	slices.Reverse(s.Remind)
	if len(s.Remind) > 5 || len(s.Remind) > 0 && (s.Remind[0] > 365 || s.Remind[len(s.Remind)-1] < 0) {
		return bad("Reminders come at up to 5 times, at most 365 days before")
	}
	return nil
}

// halves says whether n is a number of whole or half days up to most.
func halves(n, most float64) bool { return n >= 0 && n <= most && n*2 == float64(int(n*2)) }

func (m *Module) savePeopleSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PeopleSettings](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	return in, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		before, err := m.peopleSettings(ctx, tx)
		if err != nil {
			return err
		}
		if before.Revision != in.Revision {
			return errChanged
		}
		if err = in.check(before); err != nil {
			return err
		}
		// Who sees pay is a matter for those who may see it.
		if in.Managers.Pay != before.Managers.Pay && !m.holds(r, HRRecords) {
			return &refusal{403, "Letting managers see pay needs the " + labels[HRRecords] + " right"}
		}
		for _, k := range before.Kinds {
			if slices.ContainsFunc(in.Kinds, func(x LeaveKind) bool { return x.ID == k.ID }) {
				continue
			}
			var used bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_leave WHERE tenant_id=$1 AND kind=$2) OR EXISTS(SELECT 1 FROM business_leave_changes WHERE tenant_id=$1 AND kind=$2)`, owner(ctx), k.ID).Scan(&used); err != nil {
				return err
			}
			if used {
				return conflict("%s is used, so it cannot be removed. Rename it, or give it no days", k.Name)
			}
		}
		in.Calendars = nil
		in.Revision++
		if _, err = tx.Exec(ctx, `INSERT INTO business_people_settings(tenant_id,data,since,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(tenant_id) DO UPDATE SET data=excluded.data,revision=$5,updated_by=excluded.updated_by,updated_at=now()`, owner(ctx), in, m.today(), who(r), in.Revision); err != nil {
			return err
		}
		if err = audit(ctx, tx, r, "business.people.settings", "People", before, in); err != nil {
			return err
		}
		in.Calendars = calendars
		return nil
	})
}

// self is the caller's person in the directory, or nil.
func (m *Module) self(ctx context.Context, q querier, account string) (*Person, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT id::text FROM business_people WHERE tenant_id=$1 AND user_id=$2`, owner(ctx), account).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := m.personByID(ctx, q, id)
	return &p, err
}

// myself is the caller's person, who has to be in the directory.
func (m *Module) myself(ctx context.Context, q querier, r *http.Request) (Person, error) {
	p, err := m.self(ctx, q, platform.CurrentUser(r).ID)
	if err != nil {
		return Person{}, err
	}
	if p == nil {
		return Person{}, &refusal{404, "Your account is not in the directory yet. Someone who manages people can add it"}
	}
	return *p, nil
}

// below are the IDs of everyone who reports to someone, however far down.
func below(ctx context.Context, q querier, id string) ([]string, error) {
	rows, err := q.Query(ctx, `WITH RECURSIVE down(id) AS (SELECT id FROM business_people WHERE tenant_id=$1 AND manager_id::text=$2 UNION SELECT p.id FROM business_people p JOIN down ON p.manager_id=down.id WHERE p.tenant_id=$1) SELECT id::text FROM down WHERE id::text<>$2`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// tellPerson sends someone in the directory a note, when they have an
// account.
func (m *Module) tellPerson(ctx context.Context, q querier, person string, n Note) error {
	if m.Tell == nil {
		return nil
	}
	account, err := accountOf(ctx, q, person)
	if err != nil || account == "" {
		return err
	}
	return m.Tell(ctx, account, n)
}

// holders are the accounts of people here who hold a right.
func (m *Module) holders(ctx context.Context, right string) ([]string, error) {
	staff, err := m.staff(ctx)
	if err != nil || m.Can == nil {
		return nil, err
	}
	out := []string{}
	for _, a := range staff {
		if m.Can(ctx, a.ID, right) {
			out = append(out, a.ID)
		}
	}
	return out, nil
}
