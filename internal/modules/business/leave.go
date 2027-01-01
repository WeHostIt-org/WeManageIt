package business

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Leave is asked for by a person and approved by whoever they report to,
// or by that manager's stand-in. Balances are counted from the rules, the
// leave taken and corrections, never stored, so a changed rule is right at
// once. Approved leave of someone with an account is an absence in Work.

// LeaveInput asks for leave.
type LeaveInput struct {
	// PersonID is empty for your own.
	PersonID string `json:"personId"`
	Kind     string `json:"kind"`
	From     string `json:"from"`
	Until    string `json:"until"`
	// Half is half of one day.
	Half bool   `json:"half"`
	Note string `json:"note"`
}

// Leave is leave someone asked for, has or had.
type Leave struct {
	ID       string `json:"id"`
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	// Kind is empty where the reader may not see it.
	Kind  string  `json:"kind"`
	From  string  `json:"from"`
	Until string  `json:"until"`
	Half  bool    `json:"half"`
	Days  float64 `json:"days"`
	Note  string  `json:"note"`
	// State is asked, approved, declined or cancelled.
	State string `json:"state"`
	// DecidedBy answered, in place of DecidedFor when standing in.
	DecidedBy  string     `json:"decidedBy"`
	DecidedFor string     `json:"decidedFor"`
	DecidedAt  *time.Time `json:"decidedAt"`
	Answer     string     `json:"answer"`
	AskedBy    string     `json:"askedBy"`
	AskedAt    time.Time  `json:"askedAt"`

	days map[string]float64
	away string
}

// Balance is how many days of a kind someone has in a year.
type Balance struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Days come from the rules, Carried from the year before, and Changed
	// from corrections.
	Days    float64 `json:"days"`
	Carried float64 `json:"carried"`
	Changed float64 `json:"changed"`
	Taken   float64 `json:"taken"`
	Booked  float64 `json:"booked"`
	Asked   float64 `json:"asked"`
	// Left does not count what is only asked for.
	Left    float64 `json:"left"`
	Limited bool    `json:"limited"`
}

// LeaveCheck is what leave would come to.
type LeaveCheck struct {
	Days float64 `json:"days"`
	// Skipped are days off in between, at weekends or on holidays.
	Skipped int `json:"skipped"`
	// Left is what is left of the kind in each year it touches, after it.
	Left []YearLeft `json:"left"`
	// Away are others of the team who are away then.
	Away []string `json:"away"`
	// To is who answers, or empty when nobody has to.
	To string `json:"to"`
	// Problem says why it cannot be asked for, or is empty.
	Problem string `json:"problem"`
}

// YearLeft is what is left in a year.
type YearLeft struct {
	Year int     `json:"year"`
	Left float64 `json:"left"`
}

// PersonLeave is someone's leave in a year.
type PersonLeave struct {
	Person   Ref          `json:"person"`
	Year     int          `json:"year"`
	Balances []Balance    `json:"balances"`
	Leave    []Leave      `json:"leave"`
	Changes  []LeaveEntry `json:"changes"`
	Kinds    []LeaveKind  `json:"kinds"`
	// Holidays are the days off where they work, in the year.
	Holidays []string `json:"holidays"`
	// Weekdays are the working days: 1 is Monday.
	Weekdays []int `json:"weekdays"`
	// Manage says that the reader may record and correct leave.
	Manage bool `json:"manage"`
}

// LeaveChange corrects a balance.
type LeaveChange struct {
	PersonID string  `json:"personId"`
	Kind     string  `json:"kind"`
	Year     int     `json:"year"`
	Days     float64 `json:"days"`
	Note     string  `json:"note"`
}

// LeaveEntry is a correction that was made.
type LeaveEntry struct {
	ID   string    `json:"id"`
	Kind string    `json:"kind"`
	Days float64   `json:"days"`
	Note string    `json:"note"`
	By   string    `json:"by"`
	At   time.Time `json:"at"`
}

// LeaveAnswer approves or declines leave.
type LeaveAnswer struct {
	Approve bool   `json:"approve"`
	Answer  string `json:"answer"`
}

// LeaveCalendar is who is away between two days.
type LeaveCalendar struct {
	From   string  `json:"from"`
	Until  string  `json:"until"`
	People []Ref   `json:"people"`
	Leave  []Leave `json:"leave"`
	// Holidays are the days off for everyone else, as in the first place.
	Holidays []string `json:"holidays"`
}

// Waiting is the leave that waits for the reader's answer.
type Waiting struct {
	Leave []WaitingLeave `json:"leave"`
}

// WaitingLeave is a request with what helps to answer it.
type WaitingLeave struct {
	Leave
	// Left is what is left of the kind after it, in its first year.
	Left    float64  `json:"left"`
	Limited bool     `json:"limited"`
	Away    []string `json:"away"`
	// For is the manager the reader stands in for, or empty.
	For string `json:"for"`
}

// StandIn answers for someone while they are away.
type StandIn struct {
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	From     string `json:"from"`
	Until    string `json:"until"`
}

const leaveColumns = `l.id::text,l.person_id::text,p.name,l.kind,l.from_on::text,l.until_on::text,l.half,l.days,l.note,l.state,l.decided_by,l.decided_for,l.decided_at,l.answer,l.created_by,l.created_at,l.absence_id FROM business_leave l JOIN business_people p ON p.id=l.person_id`

func (m *Module) leave(ctx context.Context, q querier, where string, args ...any) ([]Leave, error) {
	rows, err := q.Query(ctx, `SELECT `+leaveColumns+` WHERE l.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Leave, error) {
		var l Leave
		err := row.Scan(&l.ID, &l.PersonID, &l.Person, &l.Kind, &l.From, &l.Until, &l.Half, &l.days, &l.Note, &l.State, &l.DecidedBy, &l.DecidedFor, &l.DecidedAt, &l.Answer, &l.AskedBy, &l.AskedAt, &l.away)
		for _, n := range l.days {
			l.Days += n
		}
		return l, err
	})
	return append([]Leave{}, list...), err
}

// place are the rules where someone works.
func (s *PeopleSettings) place(location string) LeavePlace {
	for _, p := range s.Places[1:] {
		if strings.EqualFold(p.Location, location) {
			return p
		}
	}
	return s.Places[0]
}

func (s *PeopleSettings) kind(id string) *LeaveKind {
	for i := range s.Kinds {
		if s.Kinds[i].ID == id {
			return &s.Kinds[i]
		}
	}
	return nil
}

// off are the days off of a place in the years of two days.
func (p LeavePlace) off(from, until string) map[string]bool {
	out := map[string]bool{}
	for _, d := range p.Extra {
		out[d] = true
	}
	a, _ := strconv.Atoi(from[:4])
	b, _ := strconv.Atoi(until[:4])
	for y := a; y <= b; y++ {
		for _, d := range holidays(p.Holidays, y) {
			out[d] = true
		}
	}
	return out
}

// works says whether a day is a working day, holidays aside.
func (p LeavePlace) works(t time.Time) bool {
	n := int(t.Weekday())
	if n == 0 {
		n = 7
	}
	return slices.Contains(p.Weekdays, n)
}

// workdays are the working days between two days, and how many days off
// there are in between.
func (p LeavePlace) workdays(from, until string) (days []string, skipped int) {
	off := p.off(from, until)
	t, _ := time.Parse(time.DateOnly, from)
	for d := from; d <= until; {
		if p.works(t) && !off[d] {
			days = append(days, d)
		} else {
			skipped++
		}
		t = t.AddDate(0, 0, 1)
		d = t.Format(time.DateOnly)
	}
	return
}

func halfUp(n float64) float64 { return math.Round(n*2) / 2 }

// entitled is what the rules give someone in a year: a part of it in the
// years they start and leave.
func entitled(s *PeopleSettings, p Person, k LeaveKind, year int) float64 {
	n := k.Days
	if own, ok := s.place(p.Location).Days[k.ID]; ok {
		n = own
	}
	first, last := day(year, 1, 1), day(year, 12, 31)
	all := last.Sub(first).Hours()/24 + 1
	if t, err := time.Parse(time.DateOnly, p.StartedOn); err == nil && t.After(first) {
		first = t
	}
	if t, err := time.Parse(time.DateOnly, p.LeftOn); err == nil && t.Before(last) {
		last = t
	}
	if last.Before(first) {
		return 0
	}
	return halfUp(n * (last.Sub(first).Hours()/24 + 1) / all)
}

// balances are someone's in a year. Nothing moves over from before the
// workspace kept leave, or from before they started.
func (m *Module) balances(ctx context.Context, q querier, s *PeopleSettings, p Person, year int) ([]Balance, error) {
	list, err := m.leave(ctx, q, `AND l.person_id=$2 AND l.state IN ('asked','approved')`, p.ID)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT kind,year,sum(days)::float8 FROM business_leave_changes WHERE tenant_id=$1 AND person_id=$2 GROUP BY 1,2`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	type of struct {
		kind string
		year int
	}
	changed := map[of]float64{}
	var k of
	var n float64
	if _, err = pgx.ForEachRow(rows, []any{&k.kind, &k.year, &n}, func() error { changed[k] = n; return nil }); err != nil {
		return nil, err
	}
	first, _ := strconv.Atoi(s.since[:4])
	if len(p.StartedOn) > 4 {
		if y, _ := strconv.Atoi(p.StartedOn[:4]); y > first {
			first = y
		}
	}
	first = min(max(first, year-20), year)
	out := []Balance{}
	today := m.today()
	for _, kind := range s.Kinds {
		var b Balance
		for y := first; y <= year; y++ {
			carried := 0.0
			if y > first {
				carried = min(kind.Carry, b.Left)
			}
			b = Balance{Kind: kind.ID, Name: kind.Name, Limited: kind.Limited, Days: entitled(s, p, kind, y), Carried: carried, Changed: changed[of{kind.ID, y}]}
			prefix := strconv.Itoa(y) + "-"
			for _, l := range list {
				if l.Kind != kind.ID {
					continue
				}
				for d, n := range l.days {
					switch {
					case !strings.HasPrefix(d, prefix):
					case l.State == "asked":
						b.Asked += n
					case d <= today:
						b.Taken += n
					default:
						b.Booked += n
					}
				}
			}
			b.Left = b.Days + b.Carried + b.Changed - b.Taken - b.Booked
		}
		out = append(out, b)
	}
	return out, nil
}

// overs are the managers above someone, nearest first.
func overs(ctx context.Context, q querier, person string) ([]string, error) {
	rows, err := q.Query(ctx, `WITH RECURSIVE up(id,n) AS (SELECT manager_id,1 FROM business_people WHERE tenant_id=$1 AND id=$2 AND manager_id IS NOT NULL UNION ALL SELECT p.manager_id,n+1 FROM business_people p JOIN up ON p.id=up.id WHERE p.tenant_id=$1 AND p.manager_id IS NOT NULL AND n<100) SELECT id::text FROM up ORDER BY n`, owner(ctx), person)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// standIn is who answers for someone today, or "".
func (m *Module) standIn(ctx context.Context, q querier, person string) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT standin_id::text FROM business_standins WHERE tenant_id=$1 AND person_id=$2 AND $3::date BETWEEN from_on AND until_on`, owner(ctx), person, m.today()).Scan(&id)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return id, err
}

// answers says whether someone may answer for a person, and in whose place.
// Nobody answers for themselves.
func (m *Module) answers(ctx context.Context, q querier, r *http.Request, person string) (ok bool, place string, err error) {
	return m.answersFor(ctx, q, r, person, PeopleManage)
}

// answersFor is answers where another right lets someone answer for all.
func (m *Module) answersFor(ctx context.Context, q querier, r *http.Request, person, right string) (ok bool, place string, err error) {
	self, err := m.self(ctx, q, platform.CurrentUser(r).ID)
	if err != nil || self != nil && self.ID == person {
		return false, "", err
	}
	if self != nil {
		up, err := overs(ctx, q, person)
		if err != nil || slices.Contains(up, self.ID) {
			return err == nil, "", err
		}
		for _, id := range up {
			in, err := m.standIn(ctx, q, id)
			if err != nil {
				return false, "", err
			}
			if in == self.ID {
				boss, err := m.personByID(ctx, q, id)
				return err == nil, boss.Name, err
			}
		}
	}
	return m.may(r, right), "", nil
}

// asks are the accounts that a request goes to, and their name: the
// nearest manager who works here and has an account, or their stand-in, and
// else everyone who manages people. Without anyone it needs no answer.
func (m *Module) asks(ctx context.Context, q querier, p Person) (accounts []string, name string, err error) {
	return m.asksFor(ctx, q, p, PeopleManage)
}

// asksFor is asks where everyone who holds another right is the last to
// ask.
func (m *Module) asksFor(ctx context.Context, q querier, p Person, right string) (accounts []string, name string, err error) {
	up, err := overs(ctx, q, p.ID)
	if err != nil {
		return nil, "", err
	}
	for _, id := range up {
		in, err := m.standIn(ctx, q, id)
		if err != nil {
			return nil, "", err
		}
		for _, x := range []string{in, id} {
			if x == "" || x == p.ID {
				continue
			}
			b, err := m.personByID(ctx, q, x)
			if err != nil {
				return nil, "", err
			}
			if b.UserID != "" && (b.State == "working" || b.State == "leaving") {
				return []string{b.UserID}, b.Name, nil
			}
		}
	}
	if accounts, err = m.holders(ctx, right); err != nil {
		return nil, "", err
	}
	accounts = slices.DeleteFunc(accounts, func(a string) bool { return a == p.UserID })
	if len(accounts) == 0 {
		return nil, "", nil
	}
	return accounts, wholeTeam[right], nil
}

// team are the IDs of those who share a manager with someone.
const team = `(SELECT b.id FROM business_people a JOIN business_people b ON b.manager_id=a.manager_id AND b.id<>a.id WHERE a.id=$2 UNION SELECT manager_id FROM business_people WHERE id=$2)`

// awayWith names who of the team is away in the same days.
func (m *Module) awayWith(ctx context.Context, q querier, person, from, until string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT p.name FROM business_leave l JOIN business_people p ON p.id=l.person_id WHERE l.tenant_id=$1 AND l.state='approved' AND l.from_on<=$4 AND l.until_on>=$3 AND l.person_id IN `+team+` ORDER BY p.name LIMIT 20`, owner(ctx), person, from, until)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return append([]string{}, list...), err
}

func (in *LeaveInput) check() error {
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return err
	}
	if in.Until == "" || in.Half {
		in.Until = in.From
	}
	for _, d := range []string{in.From, in.Until} {
		if err := checkDay("A day", d); err != nil || d == "" {
			return bad("Choose the first and the last day")
		}
	}
	if in.Until < in.From {
		return bad("The last day is before the first")
	}
	a, _ := time.Parse(time.DateOnly, in.From)
	b, _ := time.Parse(time.DateOnly, in.Until)
	if b.Sub(a).Hours()/24 > 366 {
		return bad("Leave is at most a year long")
	}
	return nil
}

func leaveLock(ctx context.Context, tx pgx.Tx, person string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(current_schema() || ':wmi.business.leave:' || $1,0))`, person)
	return err
}

// checkLeave says what leave would come to, and saves nothing.
func (m *Module) checkLeave(w http.ResponseWriter, r *http.Request) (any, error) {
	return m.takeLeave(w, r, true)
}

func (m *Module) askLeave(w http.ResponseWriter, r *http.Request) (any, error) {
	return m.takeLeave(w, r, false)
}

func (m *Module) takeLeave(w http.ResponseWriter, r *http.Request, only bool) (any, error) {
	in, ok := input[LeaveInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.leaveOf(r, in.PersonID)
	if err != nil {
		return nil, err
	}
	mine := p.UserID != "" && p.UserID == platform.CurrentUser(r).ID
	if !mine && !m.may(r, PeopleManage) {
		return nil, &refusal{403, "Recording someone else's leave needs the " + labels[PeopleManage] + " right"}
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	k := s.kind(in.Kind)
	if k == nil {
		return nil, bad("Choose a kind of leave")
	}
	if p.StartedOn != "" && in.From < p.StartedOn || p.LeftOn != "" && in.Until > p.LeftOn {
		return nil, bad("%s does not work here on all of these days", p.Name)
	}
	days, skipped := s.place(p.Location).workdays(in.From, in.Until)
	l := map[string]float64{}
	sum := 0.0
	for _, d := range days {
		l[d] = 1
		if in.Half {
			l[d] = .5
		}
		sum += l[d]
	}
	check := LeaveCheck{Days: sum, Skipped: skipped, Left: []YearLeft{}, Away: []string{}}
	var accounts []string
	if mine && k.Asks {
		if accounts, check.To, err = m.asks(ctx, m.DB, p); err != nil {
			return nil, err
		}
	}
	if check.Away, err = m.awayWith(ctx, m.DB, p.ID, in.From, in.Until); err != nil {
		return nil, err
	}
	id := platform.ID()
	problem := func(q querier) error {
		if len(days) == 0 {
			return bad("There is no working day in between")
		}
		list, err := m.leave(ctx, q, `AND l.person_id=$2 AND l.state IN ('asked','approved') AND l.from_on<=$4 AND l.until_on>=$3`, p.ID, in.From, in.Until)
		if err != nil {
			return err
		}
		for _, d := range days {
			n := l[d]
			for _, x := range list {
				if n += x.days[d]; n > 1 {
					return conflict("%s is leave already", d)
				}
			}
		}
		check.Left = check.Left[:0]
		first, _ := strconv.Atoi(in.From[:4])
		last, _ := strconv.Atoi(in.Until[:4])
		for y := first; y <= last; y++ {
			all, err := m.balances(ctx, q, &s, p, y)
			if err != nil {
				return err
			}
			b := all[slices.IndexFunc(all, func(b Balance) bool { return b.Kind == k.ID })]
			left := b.Left - b.Asked
			for d, n := range l {
				if strings.HasPrefix(d, strconv.Itoa(y)+"-") {
					left -= n
				}
			}
			check.Left = append(check.Left, YearLeft{y, left})
		}
		if k.Limited && mine {
			for _, y := range check.Left {
				if y.Left < 0 {
					return conflict("That is %s more than you have in %d", dayCount(-y.Left), y.Year)
				}
			}
		}
		return nil
	}
	if only {
		err := problem(m.DB)
		if no, is := err.(*refusal); is {
			check.Problem, err = no.message, nil
		}
		return check, err
	}
	var out Leave
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := leaveLock(ctx, tx, p.ID); err != nil {
			return err
		}
		if err := problem(tx); err != nil {
			return err
		}
		state, by := "approved", who(r)
		if len(accounts) > 0 {
			state, by = "asked", ""
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_leave(tenant_id,id,person_id,kind,from_on,until_on,half,days,note,state,decided_by,decided_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,CASE WHEN $10='approved' THEN $12::timestamptz END,$13)`,
			owner(ctx), id, p.ID, k.ID, in.From, in.Until, in.Half, l, in.Note, state, by, m.now(), who(r)); err != nil {
			return err
		}
		if state == "approved" {
			if err := m.goAway(ctx, tx, id, p, in.From, in.Until, who(r)); err != nil {
				return err
			}
		}
		list, err := m.leave(ctx, tx, `AND l.id=$2`, id)
		if err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.leave.ask", p.Name, nil, quiet(out, *k))
	})
	if err != nil {
		return nil, err
	}
	span := spanText(out)
	for _, a := range accounts {
		if m.Tell != nil {
			_ = m.Tell(context.WithoutCancel(ctx), a, Note{"business.leave", p.Name + " asks for leave: " + span, k.Name + ", " + dayCount(out.Days) + ".", "/#Business%20leave"})
		}
	}
	if !mine {
		_ = m.tellPerson(ctx, m.DB, p.ID, Note{"business.leave", "Leave was recorded for you: " + span, k.Name + ", " + dayCount(out.Days) + ".", "/#Business%20leave"})
	}
	return out, nil
}

// quiet leaves the kind and the note of quiet leave out of the audit trail.
func quiet(l Leave, k LeaveKind) Leave {
	if k.Quiet {
		l.Kind, l.Note = "", ""
	} else {
		l.Kind = k.Name
	}
	return l
}

func spanText(l Leave) string {
	if l.From == l.Until {
		return l.From
	}
	return l.From + " to " + l.Until
}

// goAway makes approved leave an absence in Work.
func (m *Module) goAway(ctx context.Context, tx pgx.Tx, id string, p Person, from, until, by string) error {
	if m.Away == nil || p.UserID == "" {
		return nil
	}
	away, err := m.Away(ctx, tx, p.UserID, p.Name, from, until, by)
	if err == nil && away != "" {
		_, err = tx.Exec(ctx, `UPDATE business_leave SET absence_id=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), id, away)
	}
	return err
}

func (m *Module) decideLeave(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LeaveAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The answer", &in.Answer, 300}); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Leave
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.leave(ctx, tx, `AND l.id::text=$2 FOR UPDATE OF l`, r.PathValue("leave"))
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return pgx.ErrNoRows
		}
		ok, place, err := m.answers(ctx, tx, r, list[0].PersonID)
		if err != nil {
			return err
		}
		if !ok {
			return pgx.ErrNoRows
		}
		if list[0].State != "asked" {
			return conflict("This leave was %s meanwhile", list[0].State)
		}
		state := "declined"
		if in.Approve {
			state = "approved"
		}
		if _, err = tx.Exec(ctx, `UPDATE business_leave SET state=$3,decided_by=$4,decided_for=$5,decided_at=$6,answer=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), list[0].ID, state, who(r), place, m.now(), in.Answer); err != nil {
			return err
		}
		if in.Approve {
			p, err := m.personByID(ctx, tx, list[0].PersonID)
			if err != nil {
				return err
			}
			if err = m.goAway(ctx, tx, list[0].ID, p, list[0].From, list[0].Until, who(r)); err != nil {
				return err
			}
		}
		if list, err = m.leave(ctx, tx, `AND l.id=$2`, list[0].ID); err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.leave."+state, out.Person, nil, map[string]any{"from": out.From, "until": out.Until, "for": place})
	})
	if err != nil {
		return nil, err
	}
	body := in.Answer
	if body == "" {
		body = "Answered by " + who(r) + "."
	}
	_ = m.tellPerson(ctx, m.DB, out.PersonID, Note{"business.leave", "Your leave was " + out.State + ": " + spanText(out), body, "/#Business%20leave"})
	return out, nil
}

// cancelLeave takes leave back: the person what they asked for or what has
// not begun, and those who manage people anything.
func (m *Module) cancelLeave(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var l Leave
	mine := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.leave(ctx, tx, `AND l.id::text=$2 FOR UPDATE OF l`, r.PathValue("leave"))
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return pgx.ErrNoRows
		}
		l = list[0]
		account, err := accountOf(ctx, tx, l.PersonID)
		if err != nil {
			return err
		}
		mine = account != "" && account == platform.CurrentUser(r).ID
		if !mine && !m.may(r, PeopleManage) {
			return pgx.ErrNoRows
		}
		if l.State != "asked" && l.State != "approved" {
			return conflict("This leave was %s already", l.State)
		}
		if l.State == "approved" && l.From <= m.today() && !m.may(r, PeopleManage) {
			return conflict("It has begun. Ask someone who manages people to change it")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_leave SET state='cancelled',updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), l.ID); err != nil {
			return err
		}
		if l.away != "" && m.Back != nil {
			if err = m.Back(ctx, tx, l.away); err != nil {
				return err
			}
		}
		return audit(ctx, tx, r, "business.leave.cancel", l.Person, nil, map[string]string{"from": l.From, "until": l.Until})
	})
	if err != nil {
		return nil, err
	}
	if !mine {
		_ = m.tellPerson(ctx, m.DB, l.PersonID, Note{"business.leave", "Your leave was cancelled: " + spanText(l), "Cancelled by " + who(r) + ".", "/#Business%20leave"})
	} else if p, err := m.personByID(ctx, m.DB, l.PersonID); err == nil && l.State == "approved" && m.Tell != nil {
		if accounts, _, err := m.asks(ctx, m.DB, p); err == nil {
			for _, a := range accounts {
				_ = m.Tell(context.WithoutCancel(ctx), a, Note{"business.leave", l.Person + " cancelled their leave: " + spanText(l), "", "/#Business%20leave"})
			}
		}
	}
	return nil, nil
}

// leaveOf is whose leave a request is about: empty is the reader. Others
// need to manage people, or to be above them.
func (m *Module) leaveOf(r *http.Request, person string) (Person, error) {
	ctx := r.Context()
	if person == "" {
		return m.myself(ctx, m.DB, r)
	}
	p, err := m.personByID(ctx, m.DB, person)
	if err != nil || p.UserID != "" && p.UserID == platform.CurrentUser(r).ID || m.may(r, PeopleManage) {
		return p, err
	}
	ok, _, err := m.answers(ctx, m.DB, r, p.ID)
	if err == nil && !ok {
		err = &refusal{404, "Person not found"}
	}
	return p, err
}

func (m *Module) readLeave(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	now := m.now().UTC().Year()
	year, err := number(r, "year", now, now-20, now+2)
	if err != nil {
		return nil, err
	}
	p, err := m.leaveOf(r, r.URL.Query().Get("person"))
	if err != nil {
		return nil, err
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	place := s.place(p.Location)
	out := PersonLeave{Person: Ref{p.ID, p.Name}, Year: year, Kinds: s.Kinds, Weekdays: place.Weekdays, Holidays: []string{}, Manage: m.may(r, PeopleManage)}
	first, last := strconv.Itoa(year)+"-01-01", strconv.Itoa(year)+"-12-31"
	for d := range place.off(first, last) {
		if d >= first && d <= last {
			out.Holidays = append(out.Holidays, d)
		}
	}
	slices.Sort(out.Holidays)
	if out.Balances, err = m.balances(ctx, m.DB, &s, p, year); err != nil {
		return nil, err
	}
	if out.Leave, err = m.leave(ctx, m.DB, `AND l.person_id=$2 AND l.from_on<=$4::date AND l.until_on>=$3::date ORDER BY l.from_on DESC`, p.ID, first, last); err != nil {
		return nil, err
	}
	if mine := p.UserID != "" && p.UserID == platform.CurrentUser(r).ID; !mine && !out.Manage {
		m.hide(&s, out.Leave, true)
		if !s.Managers.LeaveKind {
			out.Balances = []Balance{}
		} else {
			out.Balances = slices.DeleteFunc(out.Balances, func(b Balance) bool { k := s.kind(b.Kind); return k == nil || k.Quiet })
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,days::float8,note,created_by,created_at FROM business_leave_changes WHERE tenant_id=$1 AND person_id=$2 AND year=$3 ORDER BY created_at DESC`, owner(ctx), p.ID, year)
	if err != nil {
		return nil, err
	}
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[LeaveEntry])
	out.Changes = []LeaveEntry{}
	if len(out.Balances) == len(s.Kinds) {
		out.Changes = append(out.Changes, changes...)
	}
	return out, err
}

// hide takes the kind and note away where others may not see them: quiet
// kinds always, and the rest unless a manager reads and may.
func (m *Module) hide(s *PeopleSettings, list []Leave, manager bool) {
	for i := range list {
		if k := s.kind(list[i].Kind); k == nil || k.Quiet || !manager || !s.Managers.LeaveKind {
			list[i].Kind, list[i].Note = "", ""
		}
	}
}

func (m *Module) leaveCalendar(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, v := r.Context(), r.URL.Query()
	out := LeaveCalendar{From: v.Get("from"), Until: v.Get("until"), People: []Ref{}, Leave: []Leave{}}
	if checkDay("from", out.From) != nil || checkDay("until", out.Until) != nil || out.From == "" || out.Until < out.From {
		return nil, bad("from and until are days such as 2027-01-31")
	}
	a, _ := time.Parse(time.DateOnly, out.From)
	b, _ := time.Parse(time.DateOnly, out.Until)
	if b.Sub(a).Hours()/24 > 92 {
		return nil, bad("A calendar is at most 92 days long")
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	for d := range s.Places[0].off(out.From, out.Until) {
		if d >= out.From && d <= out.Until {
			out.Holidays = append(out.Holidays, d)
		}
	}
	slices.Sort(out.Holidays)
	out.Holidays = append([]string{}, out.Holidays...)
	self, err := m.self(ctx, m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	who, under := []string{}, []string{}
	if self != nil {
		if under, err = below(ctx, m.DB, self.ID); err != nil {
			return nil, err
		}
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM `+team+` t WHERE id IS NOT NULL AND $1::bigint>0`, owner(ctx), self.ID)
		if err != nil {
			return nil, err
		}
		if who, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, err
		}
		who = append(append(who, self.ID), under...)
	}
	everyone := m.may(r, PeopleRead) && v.Get("team") != "true"
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM business_people WHERE tenant_id=$1 AND ($2 OR id::text=ANY($3)) AND (left_on IS NULL OR left_on>=$4) AND (started_on IS NULL OR started_on<=$5) ORDER BY lower(name),id`, owner(ctx), everyone, who, out.From, out.Until)
	if err != nil {
		return nil, err
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	if err != nil {
		return nil, err
	}
	out.People = append(out.People, people...)
	list, err := m.leave(ctx, m.DB, `AND l.state IN ('asked','approved') AND l.from_on<=$3 AND l.until_on>=$2 AND ($4 OR l.person_id::text=ANY($5)) ORDER BY l.from_on`, out.From, out.Until, everyone, who)
	if err != nil {
		return nil, err
	}
	manage := m.may(r, PeopleManage)
	for _, l := range list {
		boss := slices.Contains(under, l.PersonID)
		if mine := self != nil && self.ID == l.PersonID; !mine && !manage {
			if l.State == "asked" && !boss {
				continue
			}
			one := []Leave{l}
			m.hide(&s, one, boss)
			l = one[0]
			if !boss {
				l.Answer, l.DecidedBy, l.DecidedFor, l.DecidedAt = "", "", "", nil
			}
		}
		out.Leave = append(out.Leave, l)
	}
	return out, nil
}

func (m *Module) waitingLeave(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	list, err := m.leave(ctx, m.DB, `AND l.state='asked' ORDER BY l.from_on,l.created_at LIMIT 500`)
	if err != nil {
		return nil, err
	}
	out := Waiting{[]WaitingLeave{}}
	manage := m.may(r, PeopleManage)
	for _, l := range list {
		ok, place, err := m.answers(ctx, m.DB, r, l.PersonID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		x := WaitingLeave{Leave: l, For: place}
		if x.Away, err = m.awayWith(ctx, m.DB, l.PersonID, l.From, l.Until); err != nil {
			return nil, err
		}
		p, err := m.personByID(ctx, m.DB, l.PersonID)
		if err != nil {
			return nil, err
		}
		year, _ := strconv.Atoi(l.From[:4])
		all, err := m.balances(ctx, m.DB, &s, p, year)
		if err != nil {
			return nil, err
		}
		for _, b := range all {
			if b.Kind == l.Kind {
				x.Limited, x.Left = b.Limited, b.Left
				for d, n := range l.days {
					if strings.HasPrefix(d, l.From[:5]) {
						x.Left -= n
					}
				}
			}
		}
		if !manage {
			one := []Leave{x.Leave}
			m.hide(&s, one, true)
			if x.Leave = one[0]; x.Kind == "" {
				x.Limited, x.Left = false, 0
			}
		}
		out.Leave = append(out.Leave, x)
	}
	return out, nil
}

func (m *Module) changeLeave(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LeaveChange](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	now := m.now().UTC().Year()
	if in.Days == 0 || !halves(math.Abs(in.Days), 366) || in.Year < now-20 || in.Year > now+2 {
		return nil, bad("Give a number of whole or half days, more or less, and a year")
	}
	if in.Note == "" {
		return nil, bad("Say why. The person sees it")
	}
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		p, err := m.personByID(ctx, tx, in.PersonID)
		if err != nil {
			return err
		}
		if p.UserID != "" && p.UserID == platform.CurrentUser(r).ID && platform.CurrentUser(r).Role != "admin" {
			return &refusal{403, "Someone else has to correct your balance"}
		}
		s, err := m.peopleSettings(ctx, tx)
		if err != nil {
			return err
		}
		k := s.kind(in.Kind)
		if k == nil {
			return bad("Choose a kind of leave")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_leave_changes(tenant_id,id,person_id,kind,year,days,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, owner(ctx), platform.ID(), p.ID, k.ID, in.Year, in.Days, in.Note, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.leave.correct", p.Name, nil, map[string]any{"kind": k.Name, "year": in.Year, "days": in.Days, "note": in.Note})
	})
}

func (m *Module) readStandIn(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	return m.standInOf(ctx, m.DB, p.ID)
}

func (m *Module) standInOf(ctx context.Context, q querier, person string) (StandIn, error) {
	var s StandIn
	err := q.QueryRow(ctx, `SELECT s.standin_id::text,p.name,s.from_on::text,s.until_on::text FROM business_standins s JOIN business_people p ON p.id=s.standin_id WHERE s.tenant_id=$1 AND s.person_id=$2 AND s.until_on>=$3`, owner(ctx), person, m.today()).Scan(&s.PersonID, &s.Person, &s.From, &s.Until)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return s, err
}

// saveStandIn sets who answers for the reader, or nobody.
func (m *Module) saveStandIn(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[StandIn](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	var out StandIn
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM business_standins WHERE tenant_id=$1 AND person_id=$2`, owner(ctx), p.ID); err != nil {
			return err
		}
		if in.PersonID != "" {
			if checkDay("from", in.From) != nil || checkDay("until", in.Until) != nil || in.From == "" || in.Until < in.From || in.Until < m.today() {
				return bad("Choose the first and the last day")
			}
			s, err := m.personByID(ctx, tx, in.PersonID)
			if err != nil {
				return err
			}
			if s.ID == p.ID || s.UserID == "" || s.State == "left" || s.State == "starting" {
				return bad("Choose someone else who works here and has an account")
			}
			if _, err = tx.Exec(ctx, `INSERT INTO business_standins(tenant_id,person_id,standin_id,from_on,until_on) VALUES($1,$2,$3,$4,$5)`, owner(ctx), p.ID, s.ID, in.From, in.Until); err != nil {
				return err
			}
		}
		if out, err = m.standInOf(ctx, tx, p.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.standin", p.Name, nil, out)
	})
	if err == nil && out.PersonID != "" {
		_ = m.tellPerson(ctx, m.DB, out.PersonID, Note{"business.leave", "You stand in for " + p.Name, "From " + out.From + " to " + out.Until + ", requests of their team come to you.", "/#Business%20leave"})
	}
	return out, err
}

// leaveFeed is someone's approved leave for their calendar app. The token
// of their private calendar address is the key.
func (m *Module) leaveFeed(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	account, ok := m.feedOwner(w, r, "/api/business/me")
	if !ok {
		return
	}
	list, err := m.leave(ctx, m.DB, `AND l.state='approved' AND p.user_id=$2 AND l.until_on>$3::date-400 ORDER BY l.from_on LIMIT 1000`, account, m.today())
	s, err2 := m.peopleSettings(ctx, m.DB)
	if err != nil || err2 != nil {
		platform.Error(w, 500, "Could not build the calendar")
		return
	}
	var b strings.Builder
	for _, x := range []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//WeManageIt//Leave//EN", "X-WR-CALNAME:Leave"} {
		b.WriteString(m.Calendar.Line(x))
	}
	for _, l := range list {
		title := "Leave"
		if k := s.kind(l.Kind); k != nil && !k.Quiet {
			title = k.Name
		}
		if l.Half {
			title += " (half a day)"
		}
		end, _ := time.Parse(time.DateOnly, l.Until)
		for _, x := range []string{"BEGIN:VEVENT", "UID:" + l.ID + "@wemanageit-leave", "DTSTAMP:" + l.AskedAt.UTC().Format("20060102T150405Z"), "DTSTART;VALUE=DATE:" + strings.ReplaceAll(l.From, "-", ""), "DTEND;VALUE=DATE:" + end.AddDate(0, 0, 1).Format("20060102"),
			"SUMMARY:" + m.Calendar.Text(title), "URL:" + m.address(r, "/#Business%20leave"), "END:VEVENT"} {
			b.WriteString(m.Calendar.Line(x))
		}
	}
	b.WriteString(m.Calendar.Line("END:VCALENDAR"))
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="leave.ics"`)
	_, _ = w.Write([]byte(b.String()))
}

func feedAddress(token, name string) string {
	return "/api/business/" + name + "?token=" + url.QueryEscape(token)
}
