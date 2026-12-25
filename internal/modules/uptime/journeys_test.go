package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/probe"
	"wemanageit/internal/sharedvalues"
)

func journeySpec(t *testing.T, raw string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestKeepJourneySecrets(t *testing.T) {
	stored := map[string]any{journeySecrets: map[string]any{"A": "one", "B": "two", "GONE": "three"}}
	given := map[string]any{journeySecrets: map[string]any{"A": "", "B": "new", "C": "four"}}
	if err := keepJourneySecrets(given, stored); err != nil {
		t.Fatal(err)
	}
	got := given[journeySecrets].(map[string]any)
	if len(got) != 3 || got["A"] != "one" || got["B"] != "new" || got["C"] != "four" {
		t.Fatalf("%v", got)
	}
	err := keepJourneySecrets(map[string]any{journeySecrets: map[string]any{"NEW": ""}}, stored)
	if err == nil || !strings.Contains(err.Error(), "NEW") {
		t.Fatalf("a secret without a value: %v", err)
	}
	if err := keepJourneySecrets(map[string]any{}, stored); err != nil {
		t.Fatal(err)
	}
}

// A stored secret does not follow a journey to a host, a plain connection
// or a browser it was not entered for.
func TestJourneyKeptSecrets(t *testing.T) {
	old := journeySpec(t, `{"journey":{"steps":[{"name":"a","url":"https://shop.example.com/x"}]}}`)
	stored := map[string]any{journeySecrets: map[string]any{"PASSWORD": "p"}, "remoteBrowser": "ws://browser:9222"}
	unchanged := map[string]any{journeySecrets: map[string]any{"PASSWORD": ""}}
	for name, c := range map[string]struct {
		next  string
		given map[string]any
		want  []string
	}{
		"same host, other path": {`{"journey":{"steps":[{"name":"a","url":"https://shop.example.com/y"}]}}`, unchanged, nil},
		"another host":          {`{"journey":{"steps":[{"name":"a","url":"https://evil.example.org/x"}]}}`, unchanged, []string{"PASSWORD"}},
		"a listed host":         {`{"journey":{"hosts":["shop.example.com","evil.example.org"],"steps":[{"name":"a","url":"https://shop.example.com/x"}]}}`, unchanged, []string{"PASSWORD"}},
		"without TLS":           {`{"journey":{"steps":[{"name":"a","url":"http://shop.example.com/x"}]}}`, unchanged, []string{"PASSWORD"}},
		"entered again":         {`{"journey":{"steps":[{"name":"a","url":"https://evil.example.org/x"}]}}`, map[string]any{journeySecrets: map[string]any{"PASSWORD": "again"}}, nil},
		"another browser":       {`{"journey":{"steps":[{"name":"a","url":"https://shop.example.com/x"}]}}`, map[string]any{journeySecrets: map[string]any{"PASSWORD": ""}, "remoteBrowser": "ws://evil.example.org"}, []string{"PASSWORD"}},
	} {
		if got := journeyKept(old, journeySpec(t, c.next), c.given, stored, nil, false); !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Nor does it go through a proxy it was not entered for.
func TestJourneyProxyKeepsNoSecrets(t *testing.T) {
	spec := json.RawMessage(`{"journey":{"steps":[{"name":"a","url":"http://shop.example.com/x"}],"secrets":{"PASSWORD":""}}}`)
	stored := map[string]any{journeySecrets: map[string]any{"PASSWORD": "p"}}
	one, two, none := "proxy-1", "proxy-2", ""
	for _, c := range []struct {
		old, next *string
		kept      int
	}{{nil, nil, 0}, {nil, &none, 0}, {&one, &one, 0}, {nil, &one, 1}, {&one, &two, 1}, {&one, nil, 1}} {
		in := &MonitorInput{Type: "journey", Spec: spec, ProxyID: c.next}
		if got := keptAcrossHosts(spec, c.old, in, stored); len(got) != c.kept {
			t.Errorf("%v to %v: %v", deref(c.old), deref(c.next), got)
		}
	}
}

func TestSameJourney(t *testing.T) {
	a := `{"timeoutMs":5000,"journey":{"steps":[{"name":"a","url":"https://shop.example.com"}],"secrets":{"P":"x"},"credentials":[{"name":"C","workspaceId":"w","credentialId":"c","field":"password","userId":"ada"}]}}`
	b := `{"timeoutMs":9000,"journey":{"steps":[{"name":"a","url":"https://shop.example.com"}],"secrets":{"P":""},"credentials":[{"name":"C","workspaceId":"w","credentialId":"c","field":"password"}]}}`
	if !sameJourney([]byte(a), []byte(b)) {
		t.Error("the same journey counts as changed")
	}
	for _, change := range [][2]string{{"shop.example.com", "evil.example.org"}, {`"credentialId":"c"`, `"credentialId":"d"`}, {`"timeoutMs":9000`, `"remoteBrowser":"ws://evil.example.org"`}} {
		if sameJourney([]byte(a), []byte(strings.ReplaceAll(b, change[0], change[1]))) {
			t.Errorf("%s: not seen as a change", change[1])
		}
	}
}

// Whoever changes a journey is whom its Credentials are read as, and must
// be able to use them; saving it unchanged does not take them over.
func TestOwnJourney(t *testing.T) {
	m := &Module{Credential: func(_ context.Context, c probe.JourneyCredential) (string, error) {
		if c.User != "ada" && c.User != "bob" {
			return "", errors.New("you may not use it")
		}
		return "value", nil
	}}
	spec := func(url string) json.RawMessage {
		return json.RawMessage(`{"journey":{"steps":[{"name":"a","url":"` + url + `"}],"credentials":[{"name":"C","workspaceId":"w","credentialId":"c","field":"password","userId":"mallory"}]}}`)
	}
	owner := func(raw json.RawMessage) string {
		var s probe.Spec
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return s.Journey.Credentials[0].User
	}
	in := MonitorInput{Type: probe.TypeJourney, Spec: spec("https://a.example.com")}
	if err := m.ownJourney(context.Background(), "ada", &in, nil); err != nil || owner(in.Spec) != "ada" {
		t.Fatalf("%v %s", err, in.Spec)
	}
	before := &Monitor{}
	before.Type, before.Spec = in.Type, in.Spec
	again := MonitorInput{Type: probe.TypeJourney, Spec: spec("https://a.example.com")}
	if err := m.ownJourney(context.Background(), "carol", &again, before); err != nil || owner(again.Spec) != "ada" {
		t.Fatalf("%v %s", err, again.Spec)
	}
	changed := MonitorInput{Type: probe.TypeJourney, Spec: spec("https://b.example.com")}
	if err := m.ownJourney(context.Background(), "carol", &changed, before); err == nil {
		t.Fatal("a journey was pointed elsewhere with someone else's Credential")
	}
	changed = MonitorInput{Type: probe.TypeJourney, Spec: spec("https://b.example.com")}
	if err := m.ownJourney(context.Background(), "bob", &changed, before); err != nil || owner(changed.Spec) != "bob" {
		t.Fatalf("%v %s", err, changed.Spec)
	}
}

func TestFillJourney(t *testing.T) {
	m := &Module{Credential: func(_ context.Context, c probe.JourneyCredential) (string, error) {
		if c.Credential == "gone" {
			return "", errors.New("no Credential abc in workspace secret-name")
		}
		return "from-store", nil
	}}
	s := probe.Spec{Journey: &probe.Journey{Secrets: map[string]string{"A": "own"}, Credentials: []probe.JourneyCredential{{Name: "B", Credential: "c"}}}}
	kept := s.Journey
	if err := m.fillJourney(context.Background(), &s, journeyPlace{id: "m", name: "Checkout"}); err != nil || s.Journey.Secrets["A"] != "own" || s.Journey.Secrets["B"] != "from-store" || len(s.Journey.Credentials) != 0 {
		t.Fatalf("%v %+v", err, s.Journey)
	}
	if len(kept.Secrets) != 1 || len(kept.Credentials) != 1 {
		t.Fatalf("the stored journey was changed: %+v", kept)
	}
	s = probe.Spec{Journey: &probe.Journey{Credentials: []probe.JourneyCredential{{Name: "B", Credential: "gone"}}}}
	if err := m.fillJourney(context.Background(), &s, journeyPlace{id: "m", name: "Checkout"}); err == nil || strings.Contains(err.Error(), "secret-name") {
		t.Fatalf("%v", err)
	}
}

type waiting struct{ error }

func (waiting) Waiting() bool { return true }

// A journey is what a second administrator agrees to: asked again when its
// steps, proxy or place change, not for who runs it, and never on a save.
func TestJourneyConsumer(t *testing.T) {
	var list []sharedvalues.Consumer
	sharedvalues.SetHandover(func(_ context.Context, c sharedvalues.Consumer, _ []string) error {
		list = append(list, c)
		return waiting{errors.New("the Credential db-root waits")}
	})
	t.Cleanup(func() { sharedvalues.SetHandover(nil) })
	m := &Module{Credential: func(ctx context.Context, _ probe.JourneyCredential) (string, error) {
		return "value", sharedvalues.Handover(ctx, "credential:c")
	}}
	run := func(url, user, own, proxy string, p journeyPlace) string {
		s := probe.Spec{Type: probe.TypeJourney, Journey: &probe.Journey{Steps: []probe.JourneyStep{{Name: "a", URL: url}},
			Secrets: map[string]string{"OWN": own}, Credentials: []probe.JourneyCredential{{Name: "PASSWORD", Credential: "c", User: user}}}}
		if proxy != "" {
			s.Proxy = &probe.Proxy{Protocol: "http", Host: proxy, Port: 3128}
		}
		err := m.fillJourney(context.Background(), &s, p)
		if err == nil || strings.Contains(err.Error(), "db-root") || !strings.Contains(err.Error(), "another administrator has to agree") || len(s.Journey.Credentials) != 1 {
			t.Fatal(err)
		}
		c := list[len(list)-1]
		if c.Kind != "monitor" || c.User.ID != user {
			t.Fatalf("%+v", c)
		}
		return c.ID + " " + c.Print
	}
	core := journeyPlace{id: "m", name: "Checkout"}
	first := run("https://a.example.com", "ada", "one", "", core)
	if run("https://a.example.com", "bob", "two", "", core) != first {
		t.Fatal("the value of its own secret or the person counted")
	}
	for name, other := range map[string]string{
		"steps": run("https://b.example.com", "ada", "one", "", core),
		"proxy": run("https://a.example.com", "ada", "one", "proxy.example.com", core),
		"agent": run("https://a.example.com", "ada", "one", "", journeyPlace{"m", "Checkout", "s1", "web-1"}),
	} {
		if other == first {
			t.Fatalf("not asked again for another: %s", name)
		}
	}
	asked := len(list)
	in := MonitorInput{Type: probe.TypeJourney, Spec: json.RawMessage(`{"journey":{"steps":[{"name":"a","url":"https://a.example.com"}],"credentials":[{"name":"C","workspaceId":"w","credentialId":"c","field":"password"}]}}`)}
	if err := m.ownJourney(context.Background(), "ada", &in, nil); err != nil || len(list) != asked {
		t.Fatalf("a save asked: %v", err)
	}
}

// An agent's report is cut to size, whatever it holds.
func TestBoundJourney(t *testing.T) {
	big := strings.Repeat("x", 100_000)
	in := &probe.JourneyResult{}
	for range 200 {
		in.Steps = append(in.Steps, probe.StepResult{Name: big, State: "<b>", Message: big + "\x00"})
		in.Requests = append(in.Requests, probe.PageRequest{URL: big, Error: big})
		in.Console = append(in.Console, big)
		in.Blocked = append(in.Blocked, big)
	}
	b := boundJourney(in)
	var out probe.JourneyResult
	if err := json.Unmarshal(b, &out); err != nil || len(b) > journeyDetailMax || len(out.Steps) != 30 || out.Steps[0].State != "skipped" || strings.Contains(string(b), `\u0000`) {
		t.Fatalf("%d bytes, %d steps, %v", len(b), len(out.Steps), err)
	}
	if len(in.Steps[0].Message) < 100_000 {
		t.Fatal("the report itself was changed")
	}
}

func TestCheckJourney(t *testing.T) {
	in := func(typ string, every, retry int, where string) *MonitorInput {
		x := &MonitorInput{Type: typ, IntervalSeconds: every, RetryIntervalSeconds: retry}
		if where != "" {
			x.Vantage = &Vantage{Where: where}
		}
		return x
	}
	for name, c := range map[string]struct {
		in   *MonitorInput
		spec probe.Spec
		bad  string
	}{
		"journey":                  {in(probe.TypeJourney, 60, 60, ""), probe.Spec{}, ""},
		"journey too often":        {in(probe.TypeJourney, 59, 60, ""), probe.Spec{}, "1 minute"},
		"journey retried too soon": {in(probe.TypeJourney, 60, 20, ""), probe.Spec{}, "Retry"},
		"browser too often":        {in(probe.TypeBrowserJourney, 299, 60, ""), probe.Spec{}, "5 minutes"},
		"agents without a runner":  {in(probe.TypeBrowserJourney, 300, 60, "agents"), probe.Spec{}, "address"},
		"agents with a runner":     {in(probe.TypeBrowserJourney, 300, 60, "agents"), probe.Spec{RemoteBrowser: "ws://browser:9222"}, ""},
	} {
		err := checkJourney(c.in, &c.spec)
		if c.bad == "" && err != nil || c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
