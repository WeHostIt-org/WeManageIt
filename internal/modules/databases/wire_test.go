package databases

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// nullLists lists the paths where JSON has null for a list field of t
// (the OpenAPI schema's array): the page reads those lists' length.
func nullLists(t reflect.Type, v any, path string) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var out []string
	switch t.Kind() {
	case reflect.Slice:
		list, _ := v.([]any)
		for i, x := range list {
			out = append(out, nullLists(t.Elem(), x, path+"["+strconv.Itoa(i)+"]")...)
		}
	case reflect.Struct:
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" || name == "" {
				continue
			}
			x, present := obj[name]
			if !present {
				continue
			}
			if x == nil && f.Type.Kind() == reflect.Slice {
				out = append(out, path+"."+name)
				continue
			}
			out = append(out, nullLists(f.Type, x, path+"."+name)...)
		}
	}
	return out
}

// noNullLists marshals a response and fails on any list sent as null.
func noNullLists(t *testing.T, name string, v any) {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if bad := nullLists(reflect.TypeOf(v), decoded, name); len(bad) > 0 {
		t.Errorf("%s sends null for lists %v: %s", name, bad, body)
	}
}

// TestResponsesNeverSendNullLists covers every engine's detail, sample
// and live answers when the database is empty, unreachable, not sampled
// yet, or read from an older Core or agent that left lists out: every
// list is [] (the Core Valkey page crashed on setup.commands: null).
func TestResponsesNeverSendNullLists(t *testing.T) {
	m := &Module{}
	ctx := context.Background()
	now := time.Now()
	for _, engine := range []string{"postgres", "valkey", "redis"} {
		// Instance detail: Core's own (Postgres's needs a database, so its
		// shape is built here) and one added by address.
		for _, source := range []string{"core", "manual"} {
			i := Instance{ID: CoreValkeyID, Engine: engine, Source: source}
			if engine == "postgres" && source == "core" {
				i.Setup = &Setup{Note: "core"}
			} else {
				i.Setup = m.setup(ctx, i)
				if i.Setup.Commands == nil {
					t.Errorf("%s %s setup has nil commands", engine, source)
				}
			}
			fillLists(&i)
			noNullLists(t, engine+" "+source+" instance", i)
		}
		list := []Instance{{Engine: engine}}
		fillLists(&list)
		noNullLists(t, engine+" list", list)

		empty := Sample{At: now, OK: true, Engine: engine, Interval: 5}
		if engine == "postgres" {
			empty.Postgres = &PostgresDetail{Sessions: []Session{{}}, Statements: &Statements{}}
		} else {
			empty.Valkey = &ValkeyDetail{SlowLog: SlowLog{Entries: []SlowEntry{{}}}}
		}
		unreachable := Sample{At: now, Engine: engine, Error: "connection refused", Interval: 5}
		var older Sample
		if err := json.Unmarshal([]byte(`{"ok":true,"engine":"`+engine+`","postgres":{"statements":{"installed":true}},"valkey":{"slowLog":{},"pubsub":{}}}`), &older); err != nil {
			t.Fatal(err)
		}
		for name, s := range map[string]Sample{"empty": empty, "unreachable": unreachable, "older": older} {
			s := s
			// What publish does before the sample is shared.
			fillLists(&s)
			for _, raw := range []bool{true, false} {
				noNullLists(t, engine+" "+name+" sample view", sampleView(&s, raw, now))
				view := s.forViewer(raw, raw)
				fillLists(&view)
				noNullLists(t, engine+" "+name+" live sample", view)
			}
			open := liveOpen{History: []Sample{s.summary(), s}}
			fillLists(&open)
			noNullLists(t, engine+" "+name+" live open", open)
		}
	}
	// No sample yet: the sample answer is stale and empty, the live stream
	// opens with an empty history.
	noNullLists(t, "no sample view", sampleView(nil, true, now))
	open := liveOpen{}
	fillLists(&open)
	noNullLists(t, "no sample live open", open)
	if open.History == nil {
		t.Error("live open history is nil")
	}
}
