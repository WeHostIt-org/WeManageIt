package business

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Personal data: people can have a copy of what is kept about them, and it
// goes when it is no longer needed. How long that is, is a setting for
// each kind of record, counted from the last day; nothing goes by itself
// until someone sets it. A hold keeps everything of one person.

// Keep is for how many years records stay after someone left. 0 is always.
type Keep struct {
	Hours     int `json:"hours"`
	Leave     int `json:"leave"`
	Documents int `json:"documents"`
	// Private are private details, pay and who opened them.
	Private int `json:"private"`
}

// DataRequest is someone asking for a copy or for deletion.
type DataRequest struct {
	ID       string `json:"id"`
	PersonID string `json:"personId"`
	Name     string `json:"name"`
	// Kind is copy or delete.
	Kind    string `json:"kind"`
	AskedOn string `json:"askedOn"`
	// DueOn is 30 days later.
	DueOn  string     `json:"dueOn"`
	Note   string     `json:"note"`
	DoneAt *time.Time `json:"doneAt"`
	DoneBy string     `json:"doneBy"`
}

// DataRequestInput adds a request.
type DataRequestInput struct {
	PersonID string `json:"personId"`
	Kind     string `json:"kind"`
	AskedOn  string `json:"askedOn"`
	Note     string `json:"note"`
}

// DataAnswer finishes a request.
type DataAnswer struct {
	// Name is typed to delete, as it is in the directory.
	Name string `json:"name"`
}

// Erased says what a deletion removed and what has to stay, until when.
type Erased struct {
	Removed []string `json:"removed"`
	Kept    []Kept   `json:"kept"`
}

// Kept is a kind of record that stays, and the day it goes; empty while a
// hold keeps it.
type Kept struct {
	What  string `json:"what"`
	Until string `json:"until"`
}

// Hold keeps everything of one person.
type Hold struct {
	PersonID string    `json:"personId"`
	Person   string    `json:"person"`
	Reason   string    `json:"reason"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// HoldInput starts a hold, or ends it with an empty reason.
type HoldInput struct {
	Reason string `json:"reason"`
}

// PersonalData is what there is to do about personal data.
type PersonalData struct {
	Requests []DataRequest `json:"requests"`
	Holds    []Hold        `json:"holds"`
	// Ending are documents that end within 90 days.
	Ending []Document `json:"ending"`
}

// records are the kinds of record that go, with what deletes them.
var records = []struct {
	name  string
	years func(Keep) int
	sql   []string
}{
	{"hours", func(k Keep) int { return k.Hours }, []string{`DELETE FROM business_hours WHERE tenant_id=$1 AND person_id=$2`, `DELETE FROM business_sheets WHERE tenant_id=$1 AND person_id=$2`}},
	{"leave", func(k Keep) int { return k.Leave }, []string{`DELETE FROM business_leave WHERE tenant_id=$1 AND person_id=$2`, `DELETE FROM business_leave_changes WHERE tenant_id=$1 AND person_id=$2`}},
	{"documents", func(k Keep) int { return k.Documents }, []string{`DELETE FROM business_documents WHERE tenant_id=$1 AND person_id=$2`}},
	{"private details", func(k Keep) int { return k.Private }, []string{`DELETE FROM business_private WHERE tenant_id=$1 AND person_id=$2`, `UPDATE business_jobs SET pay='',note='' WHERE tenant_id=$1 AND person_id=$2`, `DELETE FROM business_views WHERE tenant_id=$1 AND person_id=$2`, `DELETE FROM business_guests WHERE tenant_id=$1 AND person_id=$2`}},
}

func (m *Module) requests(ctx context.Context, q querier, id string) ([]DataRequest, error) {
	rows, err := q.Query(ctx, `SELECT id::text,COALESCE(person_id::text,''),name,kind,asked_on::text,(asked_on+30)::text,note,done_at,done_by FROM business_data_requests WHERE tenant_id=$1 AND ($2='' OR id::text=$2) ORDER BY done_at DESC NULLS FIRST,asked_on LIMIT 500`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[DataRequest])
	if err == nil && id != "" && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	return append([]DataRequest{}, list...), err
}

func (m *Module) readPersonalData(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var out PersonalData
	var err error
	if out.Requests, err = m.requests(ctx, m.DB, ""); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.name,h.reason,h.created_by,h.created_at FROM business_holds h JOIN business_people p ON p.id=h.person_id WHERE h.tenant_id=$1 ORDER BY lower(p.name)`, owner(ctx))
	if err != nil {
		return nil, err
	}
	holds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Hold])
	if err != nil {
		return nil, err
	}
	out.Holds = append([]Hold{}, holds...)
	out.Ending, err = m.documents(ctx, m.DB, `AND d.ends_on<=$2::date+90 AND (p.left_on IS NULL OR p.left_on>=$2::date) ORDER BY d.ends_on,lower(p.name) LIMIT 200`, m.today())
	return out, err
}

func (m *Module) addDataRequest(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[DataRequestInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The note", &in.Note, 500}); err != nil {
		return nil, err
	}
	if in.Kind != "copy" && in.Kind != "delete" {
		return nil, bad("kind is copy or delete")
	}
	if in.AskedOn == "" {
		in.AskedOn = m.today()
	}
	if err := checkDay("The day", in.AskedOn); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, in.PersonID)
	if err != nil {
		return nil, err
	}
	var out DataRequest
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		id := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO business_data_requests(tenant_id,id,person_id,name,kind,asked_on,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, owner(ctx), id, p.ID, p.Name, in.Kind, in.AskedOn, in.Note, who(r)); err != nil {
			return err
		}
		list, err := m.requests(ctx, tx, id)
		if err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.data.request", p.Name, nil, out)
	})
}

// finishDataRequest closes a request. A deletion removes what no longer
// has to stay, which cannot be undone.
func (m *Module) finishDataRequest(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[DataAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	out := Erased{Removed: []string{}, Kept: []Kept{}}
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.requests(ctx, tx, r.PathValue("request"))
		if err != nil {
			return err
		}
		q := list[0]
		if q.DoneAt != nil {
			return conflict("This request is finished")
		}
		if q.Kind == "delete" && q.PersonID != "" {
			p, err := m.personByID(ctx, tx, q.PersonID)
			if err != nil {
				return err
			}
			if in.Name != p.Name {
				return bad("Type their name as it is in the directory to delete")
			}
			if p.State != "left" {
				return conflict("%s still works here. Set their last day first", p.Name)
			}
			if out, err = m.erase(ctx, tx, p, true); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_data_requests SET done_at=$3,done_by=$4 WHERE tenant_id=$1 AND id=$2`, owner(ctx), q.ID, m.now(), who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.data."+q.Kind, q.Name, nil, out)
	})
}

// erase removes the records of someone who left whose time is over. Asked
// says that they asked: then records without a set time go too.
func (m *Module) erase(ctx context.Context, tx pgx.Tx, p Person, asked bool) (Erased, error) {
	out := Erased{Removed: []string{}, Kept: []Kept{}}
	s, err := m.peopleSettings(ctx, tx)
	if err != nil {
		return out, err
	}
	var held bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_holds WHERE tenant_id=$1 AND person_id=$2)`, owner(ctx), p.ID).Scan(&held); err != nil {
		return out, err
	}
	left, err := time.Parse(time.DateOnly, p.LeftOn)
	if err != nil {
		return out, err
	}
	for _, x := range records {
		years := x.years(s.Keep)
		end := left.AddDate(years, 0, 0).Format(time.DateOnly)
		switch {
		case held:
			out.Kept = append(out.Kept, Kept{x.name, ""})
			continue
		case years == 0 && !asked:
			continue
		case years > 0 && end >= m.today():
			out.Kept = append(out.Kept, Kept{x.name, end})
			continue
		}
		var n int64
		for _, sql := range x.sql {
			tag, err := tx.Exec(ctx, sql, owner(ctx), p.ID)
			if err != nil {
				return out, err
			}
			n += tag.RowsAffected()
		}
		if n > 0 {
			out.Removed = append(out.Removed, x.name)
		}
	}
	return out, nil
}

// prune removes records whose time is over.
func (m *Module) prune(ctx context.Context) error {
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil || s.Keep == (Keep{}) {
		return err
	}
	all, err := m.people(ctx, m.DB, "")
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.State != "left" {
			continue
		}
		if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			// Someone without records has nothing that could go.
			var some bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_hours WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_sheets WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_leave WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_leave_changes WHERE person_id=$1)
 OR EXISTS(SELECT 1 FROM business_documents WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_private WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_views WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_guests WHERE person_id=$1) OR EXISTS(SELECT 1 FROM business_jobs WHERE person_id=$1 AND (pay<>'' OR note<>''))`, p.ID).Scan(&some); err != nil || !some {
				return err
			}
			out, err := m.erase(ctx, tx, p, false)
			if err != nil || len(out.Removed) == 0 {
				return err
			}
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: HiddenBy, Action: "business.data.expire", Resource: p.Name, Outcome: "success", Details: map[string]any{"removed": out.Removed}})
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) saveHold(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[HoldInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The reason", &in.Reason, 300}); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		sql, args, action := `DELETE FROM business_holds WHERE tenant_id=$1 AND person_id=$2`, []any{owner(ctx), p.ID}, "business.hold.end"
		if in.Reason != "" {
			sql, args, action = `INSERT INTO business_holds(tenant_id,person_id,reason,created_by) VALUES($1,$2,$3,$4) ON CONFLICT(person_id) DO UPDATE SET reason=excluded.reason`, append(args, in.Reason, who(r)), "business.hold.start"
		}
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, p.Name, nil, in)
	})
}

// PersonCopy is everything Business keeps about someone.
type PersonCopy struct {
	MadeAt    time.Time    `json:"madeAt"`
	Person    Person       `json:"person"`
	Jobs      []Job        `json:"jobs"`
	Private   Private      `json:"private"`
	Views     []View       `json:"views"`
	Documents []Document   `json:"documents"`
	Leave     []Leave      `json:"leave"`
	Changes   []LeaveEntry `json:"leaveChanges"`
	Hours     []HoursLine  `json:"hours"`
	Equipment []Equipment  `json:"equipment"`
	Policies  []Policy     `json:"policies"`
	Expenses  []Expense    `json:"expenses"`
	Purchases []Order      `json:"purchases"`
}

// copyPerson is that as a ZIP: a JSON file and the documents.
func (m *Module) copyPerson(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	c := PersonCopy{MadeAt: m.now().UTC(), Person: p, Hours: []HoursLine{}}
	if c.Jobs, err = m.jobs(ctx, m.DB, p); err == nil {
		c.Private, err = m.readPrivate(ctx, m.DB, p.ID)
	}
	if err == nil {
		var v Views
		v, err = m.views(ctx, p.ID)
		c.Views = v.Views
	}
	if err == nil {
		c.Documents, err = m.documents(ctx, m.DB, `AND d.person_id=$2 ORDER BY d.created_at`, p.ID)
	}
	if err == nil {
		c.Leave, err = m.leave(ctx, m.DB, `AND l.person_id=$2 ORDER BY l.from_on`, p.ID)
	}
	if err == nil {
		c.Equipment, err = m.equipment(ctx, m.DB, `AND e.person_id=$2`, p.ID)
	}
	if err == nil {
		c.Policies, err = m.policies(ctx, m.DB, "")
	}
	if err == nil {
		c.Policies, err = m.ofPerson(ctx, m.DB, c.Policies, p)
	}
	if err != nil {
		return nil, err
	}
	if c.Expenses, err = m.expenses(ctx, m.DB, `AND e.person_id=$2 ORDER BY e.spent_on,e.id`, p.ID); err != nil {
		return nil, err
	}
	if c.Purchases, err = m.orders(ctx, m.DB, `AND o.person_id=$2 ORDER BY o.created_at,o.id`, p.ID); err != nil {
		return nil, err
	}
	c.Policies = slices.DeleteFunc(c.Policies, func(x Policy) bool { return x.AcceptedAt == nil })
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,days::float8,note,created_by,created_at FROM business_leave_changes WHERE tenant_id=$1 AND person_id=$2 ORDER BY created_at`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	if c.Changes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[LeaveEntry]); err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,day::text||': '||about,minutes FROM business_hours WHERE tenant_id=$1 AND person_id=$2 ORDER BY day`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	var h HoursLine
	if _, err = pgx.ForEachRow(rows, []any{&h.ID, &h.About, &h.Total}, func() error { c.Hours = append(c.Hours, h); return nil }); err != nil {
		return nil, err
	}
	total := 0
	for _, d := range c.Documents {
		total += d.Size
	}
	if total > 500<<20 {
		return nil, conflict("The documents are more than 500 MB together. Download them one by one")
	}
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error { return m.viewed(ctx, tx, r, p, "A copy of their data") }); err != nil {
		return nil, err
	}
	var file bytes.Buffer
	z := zip.NewWriter(&file)
	raw, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return nil, err
	}
	put := func(name string, b []byte) error {
		f, err := z.Create(name)
		if err == nil {
			_, err = f.Write(b)
		}
		return err
	}
	if err = put("person.json", raw); err != nil {
		return nil, err
	}
	for i, d := range c.Documents {
		b, err := m.documentFile(ctx, m.DB, d.ID)
		if err != nil {
			return nil, err
		}
		if err = put("documents/"+strconv.Itoa(i+1)+"-"+strings.ReplaceAll(path.Base(d.FileName), `\`, "_"), b); err != nil {
			return nil, err
		}
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	return sendFile(w, fmt.Sprintf("personal-data-%s.zip", m.today()), "application/zip", file.Bytes())
}

// viewed writes who looked into someone's private records and why, where
// the person sees it, and in the audit trail.
func (m *Module) viewed(ctx context.Context, tx pgx.Tx, r *http.Request, p Person, reason string) error {
	u := platform.CurrentUser(r)
	if p.UserID != u.ID {
		if _, err := tx.Exec(ctx, `INSERT INTO business_views(tenant_id,id,person_id,by_account,by_name,reason) VALUES($1,$2,$3,$4,$5,$6)`, owner(ctx), platform.ID(), p.ID, u.ID, u.Username, reason); err != nil {
			return err
		}
	}
	return audit(ctx, tx, r, "business.private.open", p.Name, nil, map[string]string{"reason": reason})
}
