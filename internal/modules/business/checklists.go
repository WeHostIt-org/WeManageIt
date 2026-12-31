package business

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Joining and leaving are checklists: paperwork, equipment and access in
// one place. People tick steps. Two steps run by themselves: the account
// is switched on on the first day, and access ends on the last. Both need
// an administrator who said so, and who still may when the moment comes.

// StepInput is one step of a checklist.
type StepInput struct {
	Title string `json:"title"`
	// Phase is before, day or after: the first or the last day.
	Phase string `json:"phase"`
	// Who does it: manager, hr, self or a person's ID.
	Who string `json:"who"`
	// Auto runs by itself: accountOn or accountOff. Empty for a person.
	Auto string `json:"auto"`
}

// Step is a step with what became of it.
type Step struct {
	ID string `json:"id"`
	StepInput
	// Name is who it is for, in words.
	Name   string     `json:"name"`
	DoneBy string     `json:"doneBy"`
	DoneAt *time.Time `json:"doneAt"`
	// LetBy is the administrator who let an automatic step run, and Problem
	// is why it did not.
	LetBy   string `json:"letBy"`
	LetID   string `json:"letId"`
	Problem string `json:"problem"`
	// Mine says that the reader may do it.
	Mine bool `json:"mine"`
}

// Checklist is someone's joining or leaving.
type Checklist struct {
	ID       string `json:"id"`
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	Title    string `json:"title"`
	// Kind is joining or leaving, and Day the first or the last day.
	Kind string `json:"kind"`
	Day  string `json:"day"`
	// HeirID gets what their account owns when it ends.
	HeirID string `json:"heirId"`
	Heir   string `json:"heir"`
	Steps  []Step `json:"steps"`
	// Equipment is what they have to bring back.
	Equipment []Equipment `json:"equipment"`
	Account   bool        `json:"account"`
	Revision  int         `json:"revision"`
}

// Checklists are those that are open.
type Checklists struct {
	Checklists []Checklist `json:"checklists"`
	// Accounts says that the reader may let automatic steps run.
	Accounts bool `json:"accounts"`
	// JoinAt, LeaveAt and Zone say when they run.
	JoinAt  string `json:"joinAt"`
	LeaveAt string `json:"leaveAt"`
	Zone    string `json:"zone"`
}

// ChecklistStart begins a checklist, and sets the first or last day.
type ChecklistStart struct {
	PersonID string `json:"personId"`
	Kind     string `json:"kind"`
	Day      string `json:"day"`
	HeirID   string `json:"heirId"`
}

// ChecklistInput are the steps of a checklist. Steps keep what became of
// them by ID.
type ChecklistInput struct {
	Steps    []StepChange `json:"steps"`
	HeirID   string       `json:"heirId"`
	Revision int          `json:"revision"`
}

// StepChange is a step of a changed checklist; a new one has no ID.
type StepChange struct {
	ID string `json:"id"`
	StepInput
}

// StepAnswer ticks a step, unticks it, or lets an automatic one run.
type StepAnswer struct {
	Done bool `json:"done"`
	// Let lets an automatic step run by itself, and needs a recent sign-in.
	Let bool `json:"let"`
}

// Accounts switches accounts on and off as an administrator.
type Accounts struct {
	// May says whether someone may, now.
	May func(ctx context.Context, actor, account string) bool
	// Recent refuses, with an answer, someone who has not signed in lately.
	Recent func(w http.ResponseWriter, r *http.Request) bool
	On     func(ctx context.Context, actor, account string) error
	Off    func(ctx context.Context, actor, account, heir, reason string) error
}

var usualJoining = []StepInput{{"Contract signed", "before", "hr", ""}, {"Tax and bank forms received", "before", "hr", ""}, {"Equipment chosen and set aside", "before", "hr", ""}, {"Account switched on", "day", "hr", "accountOn"}, {"Equipment handed over", "day", "manager", ""}, {"Show them around", "day", "manager", ""}, {"First talk with their manager", "after", "manager", ""}}
var usualLeaving = []StepInput{{"Open work handed over", "before", "manager", ""}, {"Notes and passwords others need written down", "before", "self", ""}, {"Account, sessions and API keys ended", "day", "hr", "accountOff"}, {"Equipment returned", "day", "hr", ""}, {"Last pay and unused leave sent to payroll", "after", "hr", ""}}

func (s *StepInput) check() error {
	if err := tidyAll(tidy{"A step", &s.Title, 200}); err != nil {
		return err
	}
	if s.Title == "" {
		return bad("Give each step a name")
	}
	if !slices.Contains([]string{"before", "day", "after"}, s.Phase) {
		return bad("phase is before, day or after")
	}
	if !slices.Contains([]string{"manager", "hr", "self"}, s.Who) && !uuidText.MatchString(s.Who) {
		return bad("Say who does each step")
	}
	if !slices.Contains([]string{"", "accountOn", "accountOff"}, s.Auto) {
		return bad("auto is accountOn, accountOff or empty")
	}
	return nil
}

func (m *Module) checklists(ctx context.Context, q querier, where string, args ...any) ([]Checklist, error) {
	rows, err := q.Query(ctx, `SELECT c.id::text,p.id::text,p.name,p.title,c.kind,COALESCE((CASE WHEN c.kind='joining' THEN p.started_on ELSE p.left_on END)::text,''),c.heir,COALESCE(h.name,''),c.steps,p.user_id IS NOT NULL,c.revision
 FROM business_checklists c JOIN business_people p ON p.id=c.person_id LEFT JOIN business_people h ON h.id::text=c.heir WHERE c.tenant_id=$1 AND c.closed_at IS NULL `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Checklist, err error) {
		return c, row.Scan(&c.ID, &c.PersonID, &c.Person, &c.Title, &c.Kind, &c.Day, &c.HeirID, &c.Heir, &c.Steps, &c.Account, &c.Revision)
	})
	return append([]Checklist{}, list...), err
}

// listChecklists are all open ones for those who manage people, and else
// those with a step for the reader.
func (m *Module) listChecklists(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := Checklists{Checklists: []Checklist{}, JoinAt: s.JoinAt, LeaveAt: s.LeaveAt, Zone: s.Zone, Accounts: m.Accounts != nil && platform.CurrentUser(r).Role == "admin"}
	list, err := m.checklists(ctx, m.DB, `ORDER BY 6,lower(p.name)`)
	if err != nil {
		return nil, err
	}
	self, err := m.self(ctx, m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	all, err := m.people(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	names := map[string]Person{}
	for _, p := range all {
		names[p.ID] = p
	}
	manage := m.may(r, PeopleManage)
	for _, c := range list {
		mine := false
		for i := range c.Steps {
			x := &c.Steps[i]
			id := doer(*x, names[c.PersonID])
			switch {
			case id != "":
				x.Name = names[id].Name
			default:
				x.Name = "HR"
			}
			x.Mine = manage || self != nil && id == self.ID
			mine = mine || x.Mine
			x.LetID = ""
		}
		if !mine {
			continue
		}
		if c.Kind == "leaving" {
			if c.Equipment, err = m.equipment(ctx, m.DB, `AND e.person_id::text=$2 ORDER BY lower(e.name)`, c.PersonID); err != nil {
				return nil, err
			}
		}
		out.Checklists = append(out.Checklists, c)
	}
	return out, nil
}

// doer is the person a step is for, or "" for whoever manages people.
func doer(s Step, p Person) string {
	switch s.Who {
	case "hr":
		return ""
	case "self":
		return p.ID
	case "manager":
		return p.ManagerID
	}
	return s.Who
}

func (m *Module) startChecklist(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ChecklistStart](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.Kind != "joining" && in.Kind != "leaving" {
		return nil, bad("kind is joining or leaving")
	}
	if err := checkDay("The day", in.Day); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Checklist
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		p, err := m.personByID(ctx, tx, in.PersonID)
		if err != nil {
			return err
		}
		s, err := m.peopleSettings(ctx, tx)
		if err != nil {
			return err
		}
		if err = m.heir(ctx, tx, p, in.HeirID); err != nil {
			return err
		}
		now := p.PersonInput
		steps := s.Joining
		if in.Kind == "leaving" {
			steps = s.Leaving
			if in.Day != "" {
				now.LeftOn = in.Day
			}
			if now.LeftOn == "" {
				return bad("Choose the last day")
			}
		} else if in.Day != "" {
			now.StartedOn = in.Day
		}
		if in.Kind == "joining" && now.StartedOn == "" {
			return bad("Choose the first day")
		}
		if now.LeftOn != p.LeftOn || now.StartedOn != p.StartedOn {
			if err = now.check(); err != nil {
				return err
			}
			if p, err = m.putPerson(ctx, tx, who(r), &p, now); err != nil {
				return err
			}
		}
		list := []Step{}
		for _, x := range steps {
			list = append(list, Step{ID: platform.ID(), StepInput: x})
		}
		id := platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO business_checklists(tenant_id,id,person_id,kind,steps,heir,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, owner(ctx), id, p.ID, in.Kind, list, in.HeirID, who(r)); err != nil {
			if unique(err) {
				return conflict("%s has that checklist already", p.Name)
			}
			return err
		}
		got, err := m.checklists(ctx, tx, `AND c.id=$2`, id)
		if err != nil {
			return err
		}
		out = got[0]
		return audit(ctx, tx, r, "business.checklist.start", p.Name, nil, out)
	})
	if err == nil {
		m.tellDoers(ctx, out, platform.CurrentUser(r).ID)
	}
	return out, err
}

// tellDoers tells everyone with a step that a checklist began.
func (m *Module) tellDoers(ctx context.Context, c Checklist, but string) {
	p, err := m.personByID(ctx, m.DB, c.PersonID)
	if err != nil {
		return
	}
	told := []string{""}
	for _, s := range c.Steps {
		id := doer(s, p)
		if slices.Contains(told, id) {
			continue
		}
		told = append(told, id)
		if account, err := accountOf(ctx, m.DB, id); err != nil || account == but || account == "" {
			continue
		}
		word := " starts on "
		if c.Kind == "leaving" {
			word = " leaves on "
		}
		_ = m.tellPerson(ctx, m.DB, id, Note{"business.checklist", c.Person + word + c.Day, "The checklist has steps for you.", "/#Business%20joining%20and%20leaving"})
	}
}

// heir checks who gets what an account owns.
func (m *Module) heir(ctx context.Context, q querier, p Person, id string) error {
	if id == "" {
		return nil
	}
	h, err := m.personByID(ctx, q, id)
	if err != nil {
		return err
	}
	if h.ID == p.ID || h.UserID == "" || h.State != "working" {
		return bad("What they own goes to someone else who works here and has an account")
	}
	return nil
}

func (m *Module) lockChecklist(ctx context.Context, tx pgx.Tx, id string) (Checklist, error) {
	list, err := m.checklists(ctx, tx, `AND c.id::text=$2 FOR UPDATE OF c`, id)
	if err == nil && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return Checklist{}, err
	}
	return list[0], nil
}

func (m *Module) putChecklist(ctx context.Context, tx pgx.Tx, c Checklist) error {
	for i := range c.Steps {
		c.Steps[i].Name, c.Steps[i].Mine = "", false
	}
	_, err := tx.Exec(ctx, `UPDATE business_checklists SET steps=$3,heir=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID, c.Steps, c.HeirID)
	return err
}

func (m *Module) saveChecklist(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ChecklistInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if len(in.Steps) > 60 {
		return nil, bad("A checklist has at most 60 steps")
	}
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := m.lockChecklist(ctx, tx, r.PathValue("checklist"))
		if err != nil {
			return err
		}
		if c.Revision != in.Revision {
			return errChanged
		}
		p, err := m.personByID(ctx, tx, c.PersonID)
		if err != nil {
			return err
		}
		if err = m.heir(ctx, tx, p, in.HeirID); err != nil {
			return err
		}
		before, steps := c, []Step{}
		for _, x := range in.Steps {
			if err := x.check(); err != nil {
				return err
			}
			s := Step{ID: platform.ID()}
			if i := slices.IndexFunc(c.Steps, func(s Step) bool { return x.ID != "" && s.ID == x.ID }); i >= 0 {
				s = c.Steps[i]
				if s.Auto != x.Auto { // what was let is another thing now
					s.LetBy, s.LetID, s.Problem = "", "", ""
				}
			}
			s.StepInput = x.StepInput
			steps = append(steps, s)
		}
		if in.HeirID != c.HeirID { // whoever let it run saw another name
			for i := range steps {
				steps[i].LetBy, steps[i].LetID = "", ""
			}
		}
		c.Steps, c.HeirID = steps, in.HeirID
		if err = m.putChecklist(ctx, tx, c); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.checklist.update", c.Person, before, c)
	})
}

// closeChecklist ends a checklist, finished or not.
func (m *Module) closeChecklist(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := m.lockChecklist(ctx, tx, r.PathValue("checklist"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_checklists SET closed_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.checklist.close", c.Person, c, nil)
	})
}

func (m *Module) tickStep(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[StepAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if in.Let && (m.Accounts == nil || !m.Accounts.Recent(w, r)) {
		if m.Accounts == nil {
			return nil, conflict("Accounts cannot be switched here")
		}
		return answered{}, nil
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := m.lockChecklist(ctx, tx, r.PathValue("checklist"))
		if err != nil {
			return err
		}
		i := slices.IndexFunc(c.Steps, func(s Step) bool { return s.ID == r.PathValue("step") })
		if i < 0 {
			return pgx.ErrNoRows
		}
		s := &c.Steps[i]
		p, err := m.personByID(ctx, tx, c.PersonID)
		if err != nil {
			return err
		}
		self, err := m.self(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		if !m.may(r, PeopleManage) && (self == nil || doer(*s, p) != self.ID) {
			return pgx.ErrNoRows
		}
		action := "business.checklist.untick"
		if in.Let {
			if s.Auto == "" {
				return bad("That step is for a person")
			}
			if p.UserID == "" {
				return conflict("%s has no account in the directory. Link one first", p.Name)
			}
			if !m.Accounts.May(ctx, u.ID, p.UserID) {
				return &refusal{403, "Only an administrator who may change this account can let this run"}
			}
			if p.UserID == u.ID {
				return &refusal{403, "Someone else has to let this run for your own account"}
			}
			s.LetBy, s.LetID, s.Problem, action = u.Username, u.ID, "", "business.checklist.let"
		} else if in.Done {
			now := m.now()
			s.DoneBy, s.DoneAt, s.Problem, action = u.Username, &now, "", "business.checklist.tick"
		} else {
			s.DoneBy, s.DoneAt, s.LetBy, s.LetID = "", nil, "", ""
		}
		title := s.Title
		if err = m.putChecklist(ctx, tx, c); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, c.Person, nil, map[string]string{"step": title})
	})
}

// runsAt is when an automatic step runs: at an hour of a day in a zone.
func runsAt(day, at, zone string) (time.Time, bool) {
	z, err := time.LoadLocation(zone)
	if err != nil || day == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" "+at, z)
	return t, err == nil
}

// runSteps does the automatic steps whose moment has come, each once. One
// that fails says why and waits for a person: ending access is not tried
// again and again.
func (m *Module) runSteps(ctx context.Context) error {
	if m.Accounts == nil {
		return nil
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return err
	}
	list, err := m.checklists(ctx, m.DB, ``)
	if err != nil {
		return err
	}
	for _, c := range list {
		for _, x := range c.Steps {
			at := s.JoinAt
			if x.Auto == "accountOff" {
				at = s.LeaveAt
			}
			when, ok := runsAt(c.Day, at, s.Zone)
			if x.Auto == "" || x.DoneAt != nil || x.LetID == "" || x.Problem != "" || !ok || m.now().Before(when) {
				continue
			}
			if err := m.runStep(ctx, c.ID, x.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Module) runStep(ctx context.Context, checklist, step string) error {
	var c Checklist
	problem, title := "", ""
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		if c, err = m.lockChecklist(ctx, tx, checklist); err == pgx.ErrNoRows {
			return nil
		} else if err != nil {
			return err
		}
		i := slices.IndexFunc(c.Steps, func(s Step) bool { return s.ID == step })
		if i < 0 || c.Steps[i].DoneAt != nil || c.Steps[i].LetID == "" || c.Steps[i].Problem != "" {
			return nil
		}
		s := &c.Steps[i]
		title = s.Title
		account, err := accountOf(ctx, tx, c.PersonID)
		if err != nil {
			return err
		}
		heir := ""
		if c.HeirID != "" {
			if heir, err = accountOf(ctx, tx, c.HeirID); err != nil {
				heir = ""
			}
		}
		switch {
		case account == "":
			err = conflict("There is no account in the directory any more")
		case !m.Accounts.May(ctx, s.LetID, account):
			err = conflict("%s may no longer change this account", s.LetBy)
		case s.Auto == "accountOn":
			err = m.Accounts.On(ctx, s.LetID, account)
		default:
			err = m.Accounts.Off(ctx, s.LetID, account, heir, "Last day: "+c.Day)
		}
		if err != nil {
			problem = strings.TrimSuffix(err.Error(), ".")
			s.Problem = problem
		} else {
			now := m.now()
			s.DoneBy, s.DoneAt = HiddenBy, &now
		}
		return m.putChecklist(ctx, tx, c)
	})
	if err == nil && problem != "" {
		m.tellHolders(ctx, PeopleManage, "", Note{"business.checklist", title + " did not run for " + c.Person, problem + ".", "/#Business%20joining%20and%20leaving"})
	}
	return err
}
