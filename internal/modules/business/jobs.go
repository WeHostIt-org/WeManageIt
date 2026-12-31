package business

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Jobs keep what someone did here and when, and what is planned. The
// directory's role, team, manager and location are those of the newest main
// job that has begun: a change in the directory is written as a job, and a
// planned job changes the directory on its day.

// Pay is what a job pays: an exact amount in a currency.
type Pay struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	// Per is year, month or hour.
	Per string `json:"per"`
}

// JobInput is one change of someone's work here.
type JobInput struct {
	// Kind is change (role, team, manager or location), back (they return
	// after leaving) or second (another job beside the main one).
	Kind string `json:"kind"`
	From string `json:"from"`
	// Until is the last day of a second job, or empty.
	Until     string `json:"until"`
	Title     string `json:"title"`
	Team      string `json:"team"`
	ManagerID string `json:"managerId"`
	Location  string `json:"location"`
	// Probation is the last day of a probation, or empty.
	Probation string `json:"probation"`
	Note      string `json:"note"`
	// Pay needs the HR records right. Left out, it stays.
	Pay *Pay `json:"pay"`
}

// Job is a job someone has, had or will have.
type Job struct {
	ID string `json:"id"`
	JobInput
	Manager string `json:"manager"`
	// State is before, now or planned.
	State string `json:"state"`
	// HasPay says that pay is kept with it. The answer never holds it.
	HasPay bool   `json:"hasPay"`
	By     string `json:"by"`
}

// Jobs are someone's jobs, newest first.
type Jobs struct {
	Jobs []Job `json:"jobs"`
}

const payPurpose = "business.pay"

// jobs reads someone's jobs. Someone whose work never changed has the one
// the directory shows.
func (m *Module) jobs(ctx context.Context, q querier, p Person) ([]Job, error) {
	rows, err := q.Query(ctx, `SELECT j.id::text,j.kind,j.from_on::text,COALESCE(j.until_on::text,''),j.title,j.team,COALESCE(j.manager_id::text,''),COALESCE(b.name,''),j.location,COALESCE(j.probation_on::text,''),j.note,j.pay<>'',j.created_by
 FROM business_jobs j LEFT JOIN business_people b ON b.id=j.manager_id WHERE j.tenant_id=$1 AND j.person_id=$2 ORDER BY j.from_on DESC,j.created_at DESC`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Job, error) {
		var j Job
		return j, row.Scan(&j.ID, &j.Kind, &j.From, &j.Until, &j.Title, &j.Team, &j.ManagerID, &j.Manager, &j.Location, &j.Probation, &j.Note, &j.HasPay, &j.By)
	})
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(list, func(j Job) bool { return j.Kind != "second" }) {
		list = append(list, Job{JobInput: JobInput{Kind: "change", From: p.StartedOn, Title: p.Title, Team: p.Team, ManagerID: p.ManagerID, Location: p.Location}, Manager: p.Manager})
	}
	today, found := m.today(), false
	for i := range list {
		j := &list[i]
		switch {
		case j.From > today:
			j.State = "planned"
		case j.Kind == "second":
			j.State = "now"
			if j.Until != "" && j.Until < today || p.State == "left" {
				j.State = "before"
			}
		case found || p.State == "left":
			j.State = "before"
		default:
			j.State, found = "now", true
		}
	}
	return list, nil
}

// begin writes the job someone had before their first change.
func (m *Module) begin(ctx context.Context, tx pgx.Tx, p Person, by string) error {
	_, err := tx.Exec(ctx, `INSERT INTO business_jobs(tenant_id,id,person_id,from_on,title,team,manager_id,location,created_by)
 SELECT $1,$2,p.id,COALESCE(p.started_on,(p.created_at AT TIME ZONE 'UTC')::date),$4,$5,(SELECT id FROM business_people WHERE id::text=$6),$7,$8 FROM business_people p WHERE p.tenant_id=$1 AND p.id=$3 AND NOT EXISTS(SELECT 1 FROM business_jobs j WHERE j.person_id=p.id AND j.kind<>'second')`,
		owner(ctx), platform.ID(), p.ID, p.Title, p.Team, p.ManagerID, p.Location, by)
	return err
}

// recorded writes a change made in the directory as a job from today. Two
// changes on one day are one.
func (m *Module) recorded(ctx context.Context, tx pgx.Tx, before Person, in PersonInput, by string) error {
	if before.StartedOn != in.StartedOn && in.StartedOn != "" {
		if _, err := tx.Exec(ctx, `UPDATE business_jobs j SET from_on=$3 WHERE j.tenant_id=$1 AND j.person_id=$2 AND j.kind='change' AND j.from_on=(SELECT min(x.from_on) FROM business_jobs x WHERE x.person_id=j.person_id AND x.kind<>'second')
 AND NOT EXISTS(SELECT 1 FROM business_jobs x WHERE x.person_id=j.person_id AND x.kind<>'second' AND x.id<>j.id AND x.from_on<=$3)`, owner(ctx), before.ID, in.StartedOn); err != nil {
			return err
		}
	}
	if before.Title == in.Title && before.Team == in.Team && before.ManagerID == in.ManagerID && before.Location == in.Location {
		return nil
	}
	if err := m.begin(ctx, tx, before, by); err != nil {
		return err
	}
	// The change belongs to the newest job, when that begins today or has
	// not begun because they have not either.
	tag, err := tx.Exec(ctx, `UPDATE business_jobs SET title=$4,team=$5,manager_id=NULLIF($6,'')::uuid,location=$7,updated_at=now() WHERE id=(SELECT id FROM business_jobs WHERE tenant_id=$1 AND person_id=$2 AND kind<>'second'
 AND (from_on=$3 OR from_on>$3 AND from_on=(SELECT min(from_on) FROM business_jobs WHERE person_id=$2 AND kind<>'second')) ORDER BY from_on,created_at DESC LIMIT 1)`, owner(ctx), before.ID, m.today(), in.Title, in.Team, in.ManagerID, in.Location)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO business_jobs(tenant_id,id,person_id,from_on,title,team,manager_id,location,created_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9)`, owner(ctx), platform.ID(), before.ID, m.today(), in.Title, in.Team, in.ManagerID, in.Location, by)
	return err
}

// dueJobs are the newest main jobs that have begun and differ from what the
// directory says.
const dueJobs = `SELECT p.id::text,j.id::text,j.kind,j.from_on::text,j.title,j.team,COALESCE(j.manager_id::text,''),j.location FROM business_people p JOIN LATERAL (SELECT * FROM business_jobs x WHERE x.person_id=p.id AND x.kind<>'second' AND x.from_on<=$2 ORDER BY x.from_on DESC,x.created_at DESC LIMIT 1) j ON true
 WHERE p.tenant_id=$1 AND ($3='' OR p.id::text=$3) AND ((p.title,p.team,p.location) IS DISTINCT FROM (j.title,j.team,j.location) OR p.manager_id IS DISTINCT FROM j.manager_id OR j.kind='back' AND p.left_on<j.from_on)`

// settle brings the directory up to date with the jobs of one person, or of
// everyone. With loose, a manager who no longer fits stays as they are.
func (m *Module) settle(ctx context.Context, tx pgx.Tx, person, by string, loose bool) (int, error) {
	type due struct{ person, id, kind, from, title, team, manager, location string }
	rows, err := tx.Query(ctx, dueJobs, owner(ctx), m.today(), person)
	if err != nil {
		return 0, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (d due, err error) {
		return d, row.Scan(&d.person, &d.id, &d.kind, &d.from, &d.title, &d.team, &d.manager, &d.location)
	})
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		if d.manager != "" {
			err = managerFits(ctx, tx, d.person, d.manager)
			var no *refusal
			if loose && errors.As(err, &no) {
				err = tx.QueryRow(ctx, `UPDATE business_jobs j SET manager_id=p.manager_id FROM business_people p WHERE j.id=$1 AND p.id=j.person_id RETURNING COALESCE(p.manager_id::text,'')`, d.id).Scan(&d.manager)
			}
			if err != nil {
				return 0, err
			}
		}
		back := d.kind == "back"
		if back {
			if _, err = tx.Exec(ctx, `UPDATE business_jobs j SET until_on=p.left_on FROM business_people p WHERE p.id=$1 AND j.person_id=p.id AND j.kind<>'second' AND j.until_on IS NULL AND p.left_on<$2::date AND j.from_on<=p.left_on`, d.person, d.from); err != nil {
				return 0, err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_people SET title=$3,team=$4,manager_id=NULLIF($5,'')::uuid,location=$6,started_on=CASE WHEN $7 AND left_on<$8::date THEN $8::date ELSE started_on END,left_on=CASE WHEN $7 AND left_on<$8::date THEN NULL ELSE left_on END,
 updated_by=$9,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), d.person, d.title, d.team, d.manager, d.location, back, d.from, by); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// startJobs makes the changes whose day has come.
func (m *Module) startJobs(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		_, err := m.settle(ctx, tx, "", HiddenBy, true)
		return err
	})
}

func (p *Pay) check() error {
	if p == nil || p.Amount == "" {
		return nil
	}
	if !amountText.MatchString(p.Amount) {
		return bad("Write the pay as a number, such as 62000 or 31.50")
	}
	if !slices.Contains([]string{"year", "month", "hour"}, p.Per) {
		return bad("Pay is per year, month or hour")
	}
	if len(p.Currency) != 3 {
		return bad("Choose a currency")
	}
	return nil
}

func (j *JobInput) check() error {
	if !slices.Contains([]string{"change", "back", "second"}, j.Kind) {
		return bad("kind is change, back or second")
	}
	if err := tidyAll(tidy{"The role", &j.Title, 120}, tidy{"The team", &j.Team, 120}, tidy{"The location", &j.Location, 120}, tidy{"The note", &j.Note, 500}); err != nil {
		return err
	}
	if j.From == "" {
		return bad("Choose the first day of the change")
	}
	for label, d := range map[string]string{"The first day": j.From, "The last day": j.Until, "The end of the probation": j.Probation} {
		if err := checkDay(label, d); err != nil {
			return err
		}
	}
	if j.Kind != "second" {
		j.Until = ""
	} else if j.Title == "" {
		return bad("Give the second job a role")
	}
	if j.Until != "" && j.Until < j.From || j.Probation != "" && j.Probation < j.From {
		return bad("The last day is before the first")
	}
	return j.Pay.check()
}

func (m *Module) listJobs(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	list, err := m.jobs(ctx, m.DB, p)
	return Jobs{list}, err
}

// saveJob adds a job to a person, or changes one.
func (m *Module) saveJob(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[JobInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	if in.Pay != nil && !m.holds(r, HRRecords) {
		return nil, &refusal{403, "Pay needs the " + labels[HRRecords] + " right"}
	}
	ctx, job := r.Context(), r.PathValue("job")
	var out Jobs
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		person := r.PathValue("id")
		if job != "" {
			if err := tx.QueryRow(ctx, `SELECT person_id::text FROM business_jobs WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), job).Scan(&person); err != nil {
				return err
			}
		}
		p, err := m.personByID(ctx, tx, person)
		if err != nil {
			return err
		}
		if in.Kind == "back" && job == "" && (p.LeftOn == "" || in.From <= p.LeftOn) {
			return conflict("Someone comes back after their last day. %s has none before that day", p.Name)
		}
		if in.ManagerID != "" {
			if err = managerFits(ctx, tx, p.ID, in.ManagerID); err != nil {
				return err
			}
		}
		if err = m.begin(ctx, tx, p, who(r)); err != nil {
			return err
		}
		id := job
		if job == "" {
			var n int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_jobs WHERE tenant_id=$1 AND person_id=$2`, owner(ctx), p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 200 {
				return conflict("A person has at most 200 jobs")
			}
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_jobs(tenant_id,id,person_id,kind,from_on,until_on,title,team,manager_id,location,probation_on,note,created_by) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::date,$7,$8,NULLIF($9,'')::uuid,$10,NULLIF($11,'')::date,$12,$13)`,
				owner(ctx), id, p.ID, in.Kind, in.From, in.Until, in.Title, in.Team, in.ManagerID, in.Location, in.Probation, in.Note, who(r))
		} else {
			_, err = tx.Exec(ctx, `UPDATE business_jobs SET from_on=$3,until_on=CASE WHEN kind='second' THEN NULLIF($4,'')::date ELSE until_on END,title=$5,team=$6,manager_id=NULLIF($7,'')::uuid,location=$8,probation_on=NULLIF($9,'')::date,note=$10,updated_at=now() WHERE tenant_id=$1 AND id=$2`,
				owner(ctx), id, in.From, in.Until, in.Title, in.Team, in.ManagerID, in.Location, in.Probation, in.Note)
		}
		if err != nil {
			return err
		}
		if in.Pay != nil {
			sealed := ""
			if in.Pay.Amount != "" {
				if sealed, err = m.seal(payPurpose, id, in.Pay); err != nil {
					return err
				}
			}
			if _, err = tx.Exec(ctx, `UPDATE business_jobs SET pay=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), id, sealed); err != nil {
				return err
			}
		}
		if _, err = m.settle(ctx, tx, p.ID, who(r), false); err != nil {
			return err
		}
		changedPay := in.Pay != nil
		in.Pay = nil // the audit trail says that pay changed, not to what
		if err = audit(ctx, tx, r, "business.job.save", p.Name, nil, map[string]any{"job": in, "pay": changedPay}); err != nil {
			return err
		}
		if p, err = m.personByID(ctx, tx, p.ID); err != nil {
			return err
		}
		out.Jobs, err = m.jobs(ctx, tx, p)
		return err
	})
	return out, err
}

func (m *Module) deleteJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		var person, name, kind, from, title string
		var others int
		if err := tx.QueryRow(ctx, `SELECT j.person_id::text,p.name,j.kind,j.from_on::text,j.title,(SELECT count(*) FROM business_jobs x WHERE x.person_id=j.person_id AND x.kind<>'second' AND x.id<>j.id AND x.from_on<=j.from_on)::int FROM business_jobs j JOIN business_people p ON p.id=j.person_id WHERE j.tenant_id=$1 AND j.id::text=$2`, owner(ctx), r.PathValue("job")).Scan(&person, &name, &kind, &from, &title, &others); err != nil {
			return err
		}
		if kind != "second" && others == 0 {
			return conflict("The first job stays. Change it instead")
		}
		if kind == "back" && from <= m.today() {
			return conflict("They are back already. Set a last day in the directory instead")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM business_jobs WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), r.PathValue("job")); err != nil {
			return err
		}
		if _, err := m.settle(ctx, tx, person, who(r), false); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.job.delete", name, map[string]string{"from": from, "title": title}, nil)
	})
}

// seal writes a value for one row, so that only this row opens it.
func (m *Module) seal(purpose, id string, v any) (string, error) {
	if m.Vault == nil {
		return "", errors.New("business: no vault")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return m.Vault.SealBytesFor(purpose, id, b), nil
}

func (m *Module) unseal(purpose, id, sealed string, into any) error {
	if sealed == "" {
		return nil
	}
	if m.Vault == nil {
		return errors.New("business: no vault")
	}
	b, err := m.Vault.OpenBytesFor(purpose, id, sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}
