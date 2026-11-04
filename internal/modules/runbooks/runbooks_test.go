package runbooks

import (
	"strings"
	"testing"
)

const item = "6f9619ff-8b86-4d01-b42d-00cf4fc964ff"

func TestValidate(t *testing.T) {
	ok := Definition{Steps: []Step{
		{ID: "read", Kind: Instruction, Title: "Read the graph"},
		{ID: "ask", Kind: InputStep, Title: "Ticket", Fields: []Field{{Name: "ticket", Label: "Ticket", Type: "text"}}},
		{ID: "run", Kind: ActionStep, Title: "Restart", Item: item, Arguments: map[string]any{"t": "{{inputs.ticket}}", "s": "{{subject.id}}"}},
		{ID: "sign", Kind: Approval, Title: "Sign off"},
	}}
	if err := ok.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if ok.Steps[3].Hours != defaultHours {
		t.Fatalf("approval hours %d", ok.Steps[3].Hours)
	}
	bad := map[string]Step{
		"kind":        {ID: "a", Kind: "shell", Title: "x"},
		"id":          {ID: "A B", Kind: Instruction, Title: "x"},
		"title":       {ID: "a", Kind: Instruction},
		"answers":     {ID: "a", Kind: Instruction, Title: "x", Answers: []Answer{{Label: "y", Pass: true}}},
		"no pass":     {ID: "a", Kind: Check, Title: "x", Answers: []Answer{{Label: "y"}, {Label: "z"}}},
		"item":        {ID: "a", Kind: Procedure, Title: "x", Item: "deploy"},
		"proc args":   {ID: "a", Kind: Procedure, Title: "x", Item: item, Arguments: map[string]any{"a": 1}},
		"input later": {ID: "a", Kind: FlowStep, Title: "x", Item: item, Arguments: map[string]any{"a": "{{inputs.later}}"}},
		"unknown":     {ID: "a", Kind: FlowStep, Title: "x", Item: item, Arguments: map[string]any{"a": "{{secrets.db}}"}},
		"field type":  {ID: "a", Kind: InputStep, Title: "x", Fields: []Field{{Name: "a", Label: "A", Type: "password"}}},
		"role":        {ID: "a", Kind: Approval, Title: "x", Roles: []string{"viewer"}},
		"run item":    {ID: "a", Kind: Instruction, Title: "x", Item: item},
	}
	for name, s := range bad {
		d := Definition{Steps: []Step{s}}
		if err := d.Validate(nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	dup := Definition{Steps: []Step{{ID: "a", Kind: Instruction, Title: "x"}, {ID: "a", Kind: Instruction, Title: "y"}}}
	if dup.Validate(nil) == nil {
		t.Error("duplicate step IDs accepted")
	}
	if (&Definition{}).Validate(nil) == nil {
		t.Error("empty Runbook accepted")
	}
}

func TestMakesChange(t *testing.T) {
	no := false
	if !(Step{Kind: ActionStep}).MakesChange() || (Step{Kind: Check}).MakesChange() || (Step{Kind: ActionStep, Changes: &no}).MakesChange() {
		t.Fatal("changes")
	}
}

func TestResolve(t *testing.T) {
	vars := map[string]any{"inputs.count": 3.0, "subject.name": "web", "incident.number": int64(42)}
	out, err := Resolve(map[string]any{"n": "{{inputs.count}}", "s": "Stack {{ subject.name }} for INC-{{incident.number}}", "l": []any{"{{subject.name}}"}, "x": true}, vars)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["n"] != 3.0 || m["s"] != "Stack web for INC-42" || m["l"].([]any)[0] != "web" || m["x"] != true {
		t.Fatalf("resolved %+v", m)
	}
	if _, err = Resolve(map[string]any{"a": "{{subject.id}}"}, vars); err == nil || !strings.Contains(err.Error(), "subject.id") {
		t.Fatalf("missing value: %v", err)
	}
}

func TestInputValues(t *testing.T) {
	s := Step{Kind: InputStep, Fields: []Field{{Name: "n", Label: "N", Type: "number", Required: true}, {Name: "c", Label: "C", Type: "choice", Choices: []string{"a", "b"}}, {Name: "k", Label: "Key", Type: "secret"}}}
	if _, err := inputValues(s, map[string]any{"c": "a"}); err == nil {
		t.Error("required field missing")
	}
	if _, err := inputValues(s, map[string]any{"n": "x"}); err == nil {
		t.Error("not a number")
	}
	if _, err := inputValues(s, map[string]any{"n": 1.0, "k": "sk-live abc"}); err == nil {
		t.Error("a secret value accepted for a shared value name")
	}
	if _, err := inputValues(s, map[string]any{"n": 1.0, "extra": "x"}); err == nil {
		t.Error("unknown field accepted")
	}
	got, err := inputValues(s, map[string]any{"n": "2", "c": "b", "k": "db.password"})
	if err != nil || got["n"] != 2.0 || got["c"] != "b" || got["k"] != "db.password" {
		t.Fatalf("values %+v %v", got, err)
	}
}

func TestRank(t *testing.T) {
	i := IncidentRef{AlertTypes: []string{"uptime.down"}, Resources: [][2]string{{"stack", "s1"}}, EnvironmentIDs: []string{"e1"}}
	m := incidentMatches(i, map[string][]string{"e1": {"prod"}})
	kinds := []string{}
	for _, x := range m {
		kinds = append(kinds, x.kind+"="+x.ref)
	}
	if strings.Join(kinds, ",") != "alert-type=uptime.down,stack=s1,environment=e1,tag=prod" {
		t.Fatalf("matches %v", kinds)
	}
	out := rank([]Suggestion{{RunbookID: "b", Name: "B", Score: 1}, {RunbookID: "a", Name: "A", Score: 1}, {RunbookID: "b", Name: "B", Score: 3, Reason: "type"}})
	if len(out) != 2 || out[0].RunbookID != "b" || out[0].Reason != "type" || out[1].RunbookID != "a" {
		t.Fatalf("ranked %+v", out)
	}
}

func TestProgress(t *testing.T) {
	d := &Definition{Steps: []Step{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C"}}}
	p := progress(d, []RunStep{{StepID: "a", State: "done"}, {StepID: "b", State: "failed"}, {StepID: "c", State: "skipped"}})
	if p.Done != 2 || p.Total != 3 || p.Current != "B" {
		t.Fatalf("progress %+v", p)
	}
}
