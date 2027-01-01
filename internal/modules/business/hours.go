package business

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Time sheets are a week of someone's hours. They come from the work logs
// of Work, so most people only check them; hours that were not on a task
// are added by hand. A manager approves a week, which keeps its totals:
// a work log that changes later shows as a difference.

// Logged are the minutes someone logged on a day.
type Logged struct {
	Account string
	Day     string
	// Company and About say what it was for.
	Company string
	About   string
	Minutes int
}

// HoursInput adds hours that are not in a work log.
type HoursInput struct {
	Day     string `json:"day"`
	Minutes int    `json:"minutes"`
	About   string `json:"about"`
	// CompanyID is the customer it was for, or empty.
	CompanyID string `json:"companyId"`
}

// HoursLine is what someone worked on in a week.
type HoursLine struct {
	// ID is that of hours added by hand, empty for work logs.
	ID    string `json:"id"`
	About string `json:"about"`
	// Company is the customer, or empty for work of your own.
	Company string `json:"company"`
	// Minutes are for the seven days from Monday.
	Minutes [7]int `json:"minutes"`
	Total   int    `json:"total"`
}

// Sheet is someone's week.
type Sheet struct {
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	// Week is its Monday.
	Week  string      `json:"week"`
	Lines []HoursLine `json:"lines"`
	Total int         `json:"total"`
	// Leave are the days of leave, and Expected the minutes of the working
	// days without leave and holidays.
	Leave    float64 `json:"leave"`
	Expected int     `json:"expected"`
	// State is empty (open), sent, approved or returned.
	State      string `json:"state"`
	Note       string `json:"note"`
	DecidedBy  string `json:"decidedBy"`
	DecidedFor string `json:"decidedFor"`
	// Approved are the minutes that were approved: Total differs when a
	// work log changed since.
	Approved int `json:"approved"`

	days map[string]int
}

// Sheets are the weeks of a team.
type Sheets struct {
	Week   string  `json:"week"`
	Sheets []Sheet `json:"sheets"`
}

// SheetAnswer approves someone's week, or gives it back with a note.
type SheetAnswer struct {
	PersonID string `json:"personId"`
	Approve  bool   `json:"approve"`
	Note     string `json:"note"`
}

// monday checks that a day is a Monday and gives the seven days from it.
func monday(s string) ([]string, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Weekday() != time.Monday {
		return nil, bad("A week is named by its Monday, such as 2027-01-04")
	}
	out := make([]string, 7)
	for i := range out {
		out[i] = t.AddDate(0, 0, i).Format(time.DateOnly)
	}
	return out, nil
}

// thisWeek is the Monday of the week that a request names, or of today.
func (m *Module) thisWeek(r *http.Request) string {
	if s := r.URL.Query().Get("week"); s != "" {
		return s
	}
	t := m.now().UTC()
	return t.AddDate(0, 0, -(int(t.Weekday())+6)%7).Format(time.DateOnly)
}

// sheets are the weeks of these people.
func (m *Module) sheets(ctx context.Context, q querier, people []Person, week string) ([]Sheet, error) {
	days, err := monday(week)
	if err != nil {
		return nil, err
	}
	s, err := m.peopleSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	at, accounts, ids := map[string]int{}, []string{}, []string{}
	out := make([]Sheet, 0, len(people))
	for i, p := range people {
		if p.UserID != "" {
			at[p.UserID] = i
			accounts = append(accounts, p.UserID)
		}
		at[p.ID] = i
		ids = append(ids, p.ID)
		x := Sheet{PersonID: p.ID, Person: p.Name, Week: week, Lines: []HoursLine{}, days: map[string]int{}}
		place := s.place(p.Location)
		work, _ := place.workdays(days[0], days[6])
		for _, d := range work {
			if (p.StartedOn == "" || d >= p.StartedOn) && (p.LeftOn == "" || d <= p.LeftOn) {
				x.Expected += int(s.Hours * 60)
			}
		}
		out = append(out, x)
	}
	add := func(who, id, day, company, about string, minutes int) {
		x := &out[at[who]]
		i := slices.IndexFunc(x.Lines, func(l HoursLine) bool {
			return id == "" && l.ID == "" && l.Company == company && l.About == about
		})
		if i < 0 {
			x.Lines = append(x.Lines, HoursLine{ID: id, Company: company, About: about})
			i = len(x.Lines) - 1
		}
		if n := slices.Index(days, day); n >= 0 {
			x.Lines[i].Minutes[n] += minutes
			x.Lines[i].Total += minutes
			x.Total += minutes
			x.days[day] += minutes
		}
	}
	if m.Hours != nil && len(accounts) > 0 {
		list, err := m.Hours(ctx, accounts, days[0], days[6])
		if err != nil {
			return nil, err
		}
		for _, l := range list {
			add(l.Account, "", l.Day, l.Company, l.About, l.Minutes)
		}
	}
	rows, err := q.Query(ctx, `SELECT h.person_id::text,h.id::text,h.day::text,COALESCE(c.name,''),h.about,h.minutes FROM business_hours h LEFT JOIN business_companies c ON c.id=h.company_id WHERE h.tenant_id=$1 AND h.person_id::text=ANY($2) AND h.day BETWEEN $3 AND $4 ORDER BY h.day,h.created_at`, owner(ctx), ids, days[0], days[6])
	if err != nil {
		return nil, err
	}
	var who, id, d, company, about string
	var n int
	if _, err = pgx.ForEachRow(rows, []any{&who, &id, &d, &company, &about, &n}, func() error { add(who, id, d, company, about, n); return nil }); err != nil {
		return nil, err
	}
	leave, err := m.leave(ctx, q, `AND l.state='approved' AND l.person_id::text=ANY($2) AND l.from_on<=$4 AND l.until_on>=$3`, ids, days[0], days[6])
	if err != nil {
		return nil, err
	}
	for _, l := range leave {
		x := &out[at[l.PersonID]]
		for _, d := range days {
			x.Leave += l.days[d]
			x.Expected -= int(l.days[d] * s.Hours * 60)
		}
	}
	rows, err = q.Query(ctx, `SELECT person_id::text,state,days,note,decided_by,decided_for FROM business_sheets WHERE tenant_id=$1 AND person_id::text=ANY($2) AND week=$3`, owner(ctx), ids, week)
	if err != nil {
		return nil, err
	}
	var state, note, by, place string
	var kept map[string]int
	_, err = pgx.ForEachRow(rows, []any{&who, &state, &kept, &note, &by, &place}, func() error {
		x := &out[at[who]]
		x.State, x.Note, x.DecidedBy, x.DecidedFor = state, note, by, place
		if state == "approved" {
			for _, n := range kept {
				x.Approved += n
			}
		}
		kept = nil
		return nil
	})
	return out, err
}

func (m *Module) readTime(_ http.ResponseWriter, r *http.Request) (any, error) {
	p, err := m.leaveOf(r, r.URL.Query().Get("person"))
	if err != nil {
		return nil, err
	}
	list, err := m.sheets(r.Context(), m.DB, []Person{p}, m.thisWeek(r))
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// teamTime are the weeks of everyone below the reader, of those they stand
// in for, or of all for those who manage people.
func (m *Module) teamTime(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, week := r.Context(), m.thisWeek(r)
	days, err := monday(week)
	if err != nil {
		return nil, err
	}
	all, err := m.people(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	manage := m.may(r, PeopleManage)
	self, err := m.self(ctx, m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	if self != nil && !manage {
		tops := []string{self.ID}
		rows, err := m.DB.Query(ctx, `SELECT person_id::text FROM business_standins WHERE tenant_id=$1 AND standin_id=$2 AND $3::date BETWEEN from_on AND until_on`, owner(ctx), self.ID, m.today())
		if err != nil {
			return nil, err
		}
		more, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, id := range append(tops, more...) {
			under, err := below(ctx, m.DB, id)
			if err != nil {
				return nil, err
			}
			for _, x := range under {
				seen[x] = true
			}
		}
	}
	people := []Person{}
	for _, p := range all {
		if (manage || seen[p.ID]) && (self == nil || p.ID != self.ID) && (p.StartedOn == "" || p.StartedOn <= days[6]) && (p.LeftOn == "" || p.LeftOn >= days[0]) {
			people = append(people, p)
		}
	}
	list, err := m.sheets(ctx, m.DB, people, week)
	return Sheets{week, list}, err
}

func (m *Module) addHours(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[HoursInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"What you did", &in.About, 200}); err != nil {
		return nil, err
	}
	if in.About == "" || in.Minutes < 1 || in.Minutes > 1440 || in.Day == "" || checkDay("day", in.Day) != nil {
		return nil, bad("Say what you did, on which day, and for how long")
	}
	if in.CompanyID != "" && !uuidText.MatchString(in.CompanyID) {
		return nil, bad("That customer was not found")
	}
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := m.openWeek(ctx, tx, p.ID, in.Day); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(minutes),0)::int FROM business_hours WHERE tenant_id=$1 AND person_id=$2 AND day=$3`, owner(ctx), p.ID, in.Day).Scan(&n); err != nil {
			return err
		}
		if n+in.Minutes > 1440 {
			return conflict("A day has 24 hours")
		}
		if in.CompanyID != "" {
			if err := tx.QueryRow(ctx, `SELECT 1 FROM business_companies WHERE tenant_id=$1 AND id=$2`, owner(ctx), in.CompanyID).Scan(&n); err != nil {
				return bad("That customer was not found")
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO business_hours(tenant_id,id,person_id,day,minutes,about,company_id,created_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8)`, owner(ctx), platform.ID(), p.ID, in.Day, in.Minutes, in.About, in.CompanyID, who(r))
		return err
	})
}

// openWeek refuses a change in a week that is approved.
func (m *Module) openWeek(ctx context.Context, tx pgx.Tx, person, day string) error {
	if err := leaveLock(ctx, tx, person); err != nil {
		return err
	}
	var done bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_sheets WHERE tenant_id=$1 AND person_id=$2 AND state='approved' AND $3::date BETWEEN week AND week+6)`, owner(ctx), person, day).Scan(&done)
	if err == nil && done {
		err = conflict("That week is approved. Ask whoever approved it to give it back")
	}
	return err
}

func (m *Module) deleteHours(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var day string
		if err := tx.QueryRow(ctx, `SELECT day::text FROM business_hours WHERE tenant_id=$1 AND id::text=$2 AND person_id=$3`, owner(ctx), r.PathValue("hours"), p.ID).Scan(&day); err != nil {
			return err
		}
		if err := m.openWeek(ctx, tx, p.ID, day); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM business_hours WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), r.PathValue("hours"))
		return err
	})
}

func (m *Module) putSheet(ctx context.Context, tx pgx.Tx, s Sheet, state, note, by, place string) error {
	_, err := tx.Exec(ctx, `INSERT INTO business_sheets(tenant_id,id,person_id,week,state,days,note,decided_by,decided_for,decided_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,CASE WHEN $8='' THEN NULL ELSE $10::timestamptz END)
 ON CONFLICT(person_id,week) DO UPDATE SET state=excluded.state,days=excluded.days,note=excluded.note,decided_by=excluded.decided_by,decided_for=excluded.decided_for,decided_at=excluded.decided_at,updated_at=now()`,
		owner(ctx), platform.ID(), s.PersonID, s.Week, state, s.days, note, by, place, m.now())
	return err
}

// sendSheet says that the reader checked their week.
func (m *Module) sendSheet(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, week := r.Context(), r.PathValue("week")
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := m.openWeek(ctx, tx, p.ID, week); err != nil {
			return err
		}
		list, err := m.sheets(ctx, tx, []Person{p}, week)
		if err != nil {
			return err
		}
		if err = m.putSheet(ctx, tx, list[0], "sent", "", "", ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.time.send", p.Name, nil, map[string]any{"week": week, "minutes": list[0].Total})
	})
	if err != nil {
		return nil, err
	}
	accounts, _, err := m.asks(ctx, m.DB, p)
	if err == nil && m.Tell != nil {
		for _, a := range accounts {
			_ = m.Tell(context.WithoutCancel(ctx), a, Note{"business.time", p.Name + " sent their hours for the week of " + week, "", "/#Business%20time%20sheets?week=" + week})
		}
	}
	return nil, nil
}

func (m *Module) answerSheet(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[SheetAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 300}); err != nil {
		return nil, err
	}
	if !in.Approve && in.Note == "" {
		return nil, bad("Say what should change")
	}
	ctx, week := r.Context(), r.PathValue("week")
	var p Person
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		if p, err = m.personByID(ctx, tx, in.PersonID); err != nil {
			return err
		}
		ok, place, err := m.answers(ctx, tx, r, p.ID)
		if err != nil {
			return err
		}
		if !ok {
			return &refusal{404, "Person not found"}
		}
		if err = leaveLock(ctx, tx, p.ID); err != nil {
			return err
		}
		list, err := m.sheets(ctx, tx, []Person{p}, week)
		if err != nil {
			return err
		}
		state := "returned"
		if in.Approve {
			state = "approved"
		}
		if err = m.putSheet(ctx, tx, list[0], state, in.Note, who(r), place); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.time."+state, p.Name, nil, map[string]any{"week": week, "minutes": list[0].Total, "for": place})
	})
	if err == nil && !in.Approve {
		_ = m.tellPerson(ctx, m.DB, p.ID, Note{"business.time", "Please look at your hours for the week of " + week + " again", in.Note, "/#Business%20time%20sheets?week=" + week})
	}
	return nil, err
}

// payroll is a file for a payroll system: approved hours and leave of
// everyone between two days. WeManageIt does not work out pay or tax.
func (m *Module) payroll(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, v := r.Context(), r.URL.Query()
	from, until := v.Get("from"), v.Get("until")
	if from == "" || until < from || checkDay("from", from) != nil || checkDay("until", until) != nil {
		return nil, bad("from and until are days such as 2027-01-31")
	}
	a, _ := time.Parse(time.DateOnly, from)
	b, _ := time.Parse(time.DateOnly, until)
	if b.Sub(a).Hours()/24 > 100 {
		return nil, bad("A payroll file is for at most 100 days")
	}
	all, err := m.people(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	people := slices.DeleteFunc(all, func(p Person) bool {
		return p.StartedOn != "" && p.StartedOn > until || p.LeftOn != "" && p.LeftOn < from
	})
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	approved, waiting := make([]int, len(people)), make([]int, len(people))
	at := map[string]int{}
	for i, p := range people {
		at[p.ID] = i
	}
	for t := a.AddDate(0, 0, -(int(a.Weekday())+6)%7); !t.After(b); t = t.AddDate(0, 0, 7) {
		list, err := m.sheets(ctx, m.DB, people, t.Format(time.DateOnly))
		if err != nil {
			return nil, err
		}
		kept, err := m.approvedDays(ctx, t.Format(time.DateOnly))
		if err != nil {
			return nil, err
		}
		for i, x := range list {
			days := x.days
			if x.State == "approved" {
				days = kept[x.PersonID]
			}
			for d, n := range days {
				switch {
				case d < from || d > until:
				case x.State == "approved":
					approved[i] += n
				default:
					waiting[i] += n
				}
			}
		}
	}
	leave, err := m.leave(ctx, m.DB, `AND l.state='approved' AND l.from_on<=$3 AND l.until_on>=$2`, from, until)
	if err != nil {
		return nil, err
	}
	off := make([]map[string]float64, len(people))
	for _, l := range leave {
		i, ok := at[l.PersonID]
		if !ok {
			continue
		}
		if off[i] == nil {
			off[i] = map[string]float64{}
		}
		for d, n := range l.days {
			if d >= from && d <= until {
				off[i][l.Kind] += n
			}
		}
	}
	head := []string{"Name", "Email", "Team", "From", "Until", "Hours Approved", "Hours Not Approved"}
	for _, k := range s.Kinds {
		head = append(head, k.Name+" (Days)")
	}
	table := [][]string{head}
	hours := func(n int) string { return strconv.FormatFloat(float64(n)/60, 'f', 2, 64) }
	for i, p := range people {
		row := []string{p.Name, p.Email, p.Team, from, until, hours(approved[i]), hours(waiting[i])}
		for _, k := range s.Kinds {
			row = append(row, strconv.FormatFloat(off[i][k.ID], 'f', -1, 64))
		}
		table = append(table, row)
	}
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return audit(ctx, tx, r, "business.time.payroll", fmt.Sprintf("%s to %s", from, until), nil, nil)
	}); err != nil {
		return nil, err
	}
	return sendFile(w, "payroll-"+from+"-to-"+until+".csv", "text/csv; charset=utf-8", csvFile(table))
}

// approvedDays are the minutes of approved weeks as they were approved.
func (m *Module) approvedDays(ctx context.Context, week string) (map[string]map[string]int, error) {
	rows, err := m.DB.Query(ctx, `SELECT person_id::text,days FROM business_sheets WHERE tenant_id=$1 AND week=$2 AND state='approved'`, owner(ctx), week)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]int{}
	defer rows.Close()
	for rows.Next() {
		var id string
		var days map[string]int
		if err = rows.Scan(&id, &days); err != nil {
			return nil, err
		}
		out[id] = days
	}
	return out, rows.Err()
}
