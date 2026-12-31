package business

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChecklists(t *testing.T) {
	b, ada, ben, told := staffBench(t)
	done, may, fail := []string{}, true, false
	b.m.Accounts = &Accounts{
		May:    func(_ context.Context, actor, _ string) bool { return may && actor == adaID },
		Recent: func(http.ResponseWriter, *http.Request) bool { return true },
		On:     func(_ context.Context, _, account string) error { done = append(done, "on "+account); return nil },
		Off: func(_ context.Context, _, account, heir, _ string) error {
			if fail {
				return errors.New("owns automation: choose who takes it over")
			}
			done = append(done, "off "+account+" to "+heir)
			return nil
		},
	}
	b.ada("POST", "/checklists", ChecklistStart{PersonID: ben.ID, Kind: "leaving"}, 400, nil)
	b.ada("POST", "/checklists", ChecklistStart{PersonID: ben.ID, Kind: "leaving", Day: "2027-01-15", HeirID: ben.ID}, 400, nil)
	var c Checklist
	b.ada("POST", "/checklists", ChecklistStart{PersonID: ben.ID, Kind: "leaving", Day: "2027-01-15", HeirID: ada.ID}, 200, &c)
	b.ada("POST", "/checklists", ChecklistStart{PersonID: ben.ID, Kind: "leaving", Day: "2027-01-15"}, 409, nil)
	if p := b.read(ben.ID); p.LeftOn != "2027-01-15" || len(c.Steps) != len(usualLeaving) || !slices.Contains(*told, "ben: Ben Ode leaves on 2027-01-15") {
		t.Fatalf("started %+v %+v %v", p, c, *told)
	}
	off := c.Steps[slices.IndexFunc(c.Steps, func(s Step) bool { return s.Auto == "accountOff" })]
	own := c.Steps[slices.IndexFunc(c.Steps, func(s Step) bool { return s.Who == "self" })]
	step := func(id string) string { return "/checklists/" + c.ID + "/steps/" + id }
	b.as("ben", "POST", step(off.ID), StepAnswer{Let: true}, 404, nil)
	b.as("ben", "POST", step(own.ID), StepAnswer{Done: true}, 200, nil)
	b.as("ben", "POST", step(own.ID), StepAnswer{Let: true}, 400, nil)
	var l Checklists
	b.as("ben", "GET", "/checklists", nil, 200, &l)
	if len(l.Checklists) != 1 || l.Accounts || l.Checklists[0].Steps[1].DoneBy != "ben" || l.Checklists[0].Steps[0].Name != "Ada Park" {
		t.Fatalf("what Ben sees %+v", l)
	}
	run := func(at string) {
		t.Helper()
		when, _ := time.Parse("2006-01-02 15:04", at)
		b.m.now = func() time.Time { return when }
		if err := b.m.runSteps(platformContext()); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing runs without an administrator, nor before its hour.
	run("2027-01-15 18:00")
	if len(done) != 0 {
		t.Fatalf("ran by itself: %v", done)
	}
	b.ada("POST", step(off.ID), StepAnswer{Let: true}, 200, nil)
	run("2027-01-15 16:59")
	if len(done) != 0 {
		t.Fatalf("too early: %v", done)
	}
	// Who gets things changed, so it has to be let again.
	in := ChecklistInput{Revision: 4}
	for _, s := range c.Steps {
		in.Steps = append(in.Steps, StepChange{s.ID, s.StepInput})
	}
	var now Checklists
	b.ada("GET", "/checklists", nil, 200, &now)
	in.Revision = now.Checklists[0].Revision
	b.ada("PUT", "/checklists/"+c.ID, in, 200, nil)
	run("2027-01-15 17:00")
	if len(done) != 0 {
		t.Fatalf("ran after a change: %v", done)
	}
	fail = true
	b.ada("POST", step(off.ID), StepAnswer{Let: true}, 200, nil)
	*told = nil
	run("2027-01-15 17:00")
	run("2027-01-15 17:01")
	if len(*told) != 1 || !strings.Contains((*told)[0], "did not run for Ben Ode") {
		t.Fatalf("told of a failure: %v", *told)
	}
	fail, may = false, false
	b.ada("POST", step(off.ID), StepAnswer{Let: true}, 403, nil)
	may = true
	b.ada("POST", step(off.ID), StepAnswer{Let: true}, 200, nil)
	may = false // no longer an administrator when the moment comes
	run("2027-01-15 17:02")
	if len(done) != 0 {
		t.Fatalf("ran for someone who may not: %v", done)
	}
	may = true
	b.ada("POST", step(off.ID), StepAnswer{Let: true}, 200, nil)
	run("2027-01-15 17:03")
	run("2027-01-15 17:04")
	if len(done) != 1 || done[0] != "off "+benID+" to " {
		t.Fatalf("ran %v", done)
	}
	b.ada("DELETE", "/checklists/"+c.ID, nil, 200, nil)
	b.ada("POST", "/checklists", ChecklistStart{PersonID: ben.ID, Kind: "leaving"}, 200, nil)
}

func TestEquipment(t *testing.T) {
	b, _, ben, told := staffBench(t)
	var e, other Equipment
	b.ada("POST", "/equipment", EquipmentInput{Name: "ThinkPad T14", Tag: "CL-1024", Kind: "Laptop", WarrantyOn: "2028-03-01"}, 200, &e)
	b.ada("POST", "/equipment", EquipmentInput{Name: "Another", Tag: "cl-1024"}, 409, nil)
	b.ada("POST", "/equipment", EquipmentInput{Name: "Pixel 9"}, 200, &other)
	b.as("ben", "POST", "/equipment/"+e.ID+"/hand", HandInput{PersonID: ben.ID}, 403, nil)
	b.ada("POST", "/equipment/"+e.ID+"/hand", HandInput{PersonID: ben.ID, Confirm: true, DueOn: "2028-01-01"}, 200, &e)
	b.ada("POST", "/equipment/"+e.ID+"/hand", HandInput{PersonID: ben.ID}, 409, nil)
	if e.Person != "Ben Ode" || !e.Confirming || !slices.Contains(*told, "ben: Did you receive ThinkPad T14?") {
		t.Fatalf("handed out %+v %v", e, *told)
	}
	var l EquipmentList
	b.as("ben", "GET", "/equipment", nil, 200, &l)
	if len(l.Items) != 1 {
		t.Fatalf("what Ben has %+v", l)
	}
	b.as("ben", "POST", "/equipment/"+other.ID+"/confirm", nil, 404, nil)
	b.as("ben", "POST", "/equipment/"+e.ID+"/confirm", nil, 200, nil)
	b.as("ben", "POST", "/equipment/"+e.ID+"/confirm", nil, 409, nil)
	b.ada("DELETE", "/equipment/"+e.ID, nil, 409, nil)
	b.ada("POST", "/equipment/"+e.ID+"/return", ReturnInput{"Scratched"}, 200, nil)
	var page EquipmentPage
	b.ada("GET", "/equipment/"+e.ID, nil, 200, &page)
	if len(page.Log) != 3 || page.PersonID != "" || page.ConfirmedAt != nil {
		t.Fatalf("its log %+v", page)
	}
	b.ada("DELETE", "/equipment/"+e.ID, nil, 200, nil)
}

func TestTime(t *testing.T) {
	b, _, ben, _ := staffBench(t)
	b.on("2027-01-08")
	b.m.Hours = func(_ context.Context, accounts []string, from, _ string) ([]Logged, error) {
		if from != "2027-01-04" || !slices.Contains(accounts, benID) {
			return nil, nil
		}
		return []Logged{{benID, "2027-01-04", "Tallpine", "Support", 300}, {benID, "2027-01-05", "Tallpine", "Support", 60}}, nil
	}
	b.as("ben", "POST", "/time/hours", HoursInput{Day: "2027-01-06", Minutes: 90, About: "Training"}, 200, nil)
	b.as("ben", "POST", "/time/hours", HoursInput{Day: "2027-01-06", Minutes: 1400, About: "More"}, 409, nil)
	b.exec(`INSERT INTO business_leave(id,person_id,kind,from_on,until_on,days,state) VALUES('00000000-0000-4000-8000-000000000001',$1,'sick','2027-01-07','2027-01-07','{"2027-01-07":0.5}','approved')`, ben.ID)
	var s Sheet
	b.as("ben", "GET", "/time", nil, 200, &s)
	if s.Week != "2027-01-04" || s.Total != 450 || len(s.Lines) != 2 || s.Lines[0].Total != 360 || s.Leave != .5 || s.Expected != 2400-240 {
		t.Fatalf("Ben's week %+v", s)
	}
	b.as("ben", "GET", "/time?week=2027-01-05", nil, 400, nil)
	b.as("ben", "POST", "/time/2027-01-04/send", nil, 200, nil)
	b.as("ben", "POST", "/time/2027-01-04/answer", SheetAnswer{PersonID: ben.ID, Approve: true}, 404, nil)
	b.ada("POST", "/time/2027-01-04/answer", SheetAnswer{PersonID: ben.ID}, 400, nil)
	b.ada("POST", "/time/2027-01-04/answer", SheetAnswer{PersonID: ben.ID, Approve: true}, 200, nil)
	b.as("ben", "POST", "/time/hours", HoursInput{Day: "2027-01-06", Minutes: 10, About: "Late"}, 409, nil)
	b.as("ben", "DELETE", "/time/hours/"+s.Lines[1].ID, nil, 409, nil)
	var team Sheets
	b.ada("GET", "/time/team", nil, 200, &team)
	if len(team.Sheets) != 1 || team.Sheets[0].State != "approved" || team.Sheets[0].Approved != 450 {
		t.Fatalf("the team %+v", team)
	}
	b.as("ben", "GET", "/time/payroll.csv?from=2027-01-01&until=2027-01-31", nil, 403, nil)
	csv := b.ada("GET", "/time/payroll.csv?from=2027-01-05&until=2027-01-31", nil, 200, nil)
	if !strings.Contains(csv, "Ben Ode,,,2027-01-05,2027-01-31,2.50,0.00,0,0.5,0") {
		t.Fatalf("payroll %s", csv)
	}
	b.ada("POST", "/time/2027-01-04/answer", SheetAnswer{PersonID: ben.ID, Note: "Friday?"}, 200, nil)
	b.as("ben", "DELETE", "/time/hours/"+s.Lines[1].ID, nil, 200, nil)
}
