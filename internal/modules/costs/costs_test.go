package costs

import (
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestMicros(t *testing.T) {
	for in, want := range map[string]string{"12.34": "12.34", "-0.5": "-0.50", "7": "7.00", "1.2345675": "1.234568", ".5": "0.50", "0": "0.00"} {
		n, err := parseMicros(in)
		if err != nil || decimal(n) != want {
			t.Errorf("%s: %s %v, want %s", in, decimal(n), err, want)
		}
	}
	for _, bad := range []string{"", "x", "1,5", "1e3", "1234567890123456"} {
		if _, err := parseMicros(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestDivideAddsUp(t *testing.T) {
	parts := divide(1_000_000, map[string]float64{"a": 1.0 / 3, "b": 1.0 / 3, "c": 1.0 / 3})
	if parts["a"]+parts["b"]+parts["c"] != 1_000_000 {
		t.Fatalf("parts %v", parts)
	}
	if got := fraction(10_000_000, 0.25); got != 2_500_000 {
		t.Fatalf("fraction %d", got)
	}
}

const ecbXML = `<gesmes:Envelope><Cube>
<Cube time='2026-10-30'><Cube currency='USD' rate='1.1000'/><Cube currency='GBP' rate='0.8500'/></Cube>
<Cube time='2026-10-29'><Cube currency='USD' rate='1.0800'/><Cube currency='GBP' rate='0.8400'/></Cube>
</Cube></gesmes:Envelope>`

func TestParseECB(t *testing.T) {
	days, err := parseECB(ecbXML)
	if err != nil || len(days) != 2 || days[0].Day != "2026-10-30" || days[1].Rates["GBP"] != "0.8400" {
		t.Fatalf("%+v %v", days, err)
	}
	if _, err := parseECB("<html>no</html>"); err == nil {
		t.Fatal("parsed nonsense")
	}
}

func ratesOf(t *testing.T, xml string) (map[string]map[string]string, []string) {
	days, err := parseECB(xml)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	var list []string
	for _, d := range days {
		out[d.Day] = d.Rates
		list = append(list, d.Day)
	}
	return out, list
}

func TestResolveRates(t *testing.T) {
	raw, days := ratesOf(t, ecbXML)
	ecb := map[string]map[string]*bigRat{}
	for d, rs := range raw {
		ecb[d] = map[string]*bigRat{}
		for c, r := range rs {
			ecb[d][c] = rat(r)
		}
	}
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	// The current month takes the latest rates.
	cur := resolveRates(ecb, days, nil, oct, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), true)
	if v, ok := cur.convert(110_000_000, "USD", "EUR"); !ok || v != 100_000_000 {
		t.Fatalf("110 USD = %s EUR", decimal(v))
	}
	if !strings.Contains(cur.Note, "2026-10-30") {
		t.Fatalf("note %q", cur.Note)
	}
	// Cross rates go through the euro.
	if v, _ := cur.convert(85_000_000, "GBP", "USD"); v != 110_000_000 {
		t.Fatalf("85 GBP = %s USD", decimal(v))
	}
	// An override replaces ECB from its date.
	ov := resolveRates(ecb, days, []Override{{Currency: "USD", PerEUR: "2", From: "2026-10-30"}}, oct, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), true)
	if v, _ := ov.convert(2_000_000, "USD", "EUR"); v != 1_000_000 {
		t.Fatalf("override: %s", decimal(v))
	}
	// A closed month averages its days: 29 Oct 1.08 and 30–31 Oct 1.10;
	// days before the first stored day take the first.
	closed := resolveRates(ecb, days, nil, time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), false)
	f, _ := closed.PerEUR["USD"].Float64()
	if math.Abs(f-(1.08+1.10+1.10)/3) > 1e-9 {
		t.Fatalf("average %v", f)
	}
	if _, ok := closed.convert(1, "XYZ", "EUR"); ok {
		t.Fatal("converted a currency without a rate")
	}
}

func contributedJSON(t *testing.T, s string) contributedLine {
	var c contributedLine
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestValidLine(t *testing.T) {
	good := `{"ref":{"provider":"ovh","connection":"c1","scope":"service:ns1","kind":"ovh:dedicated","id":"ns1.ip-1-2-3.eu"},"scope":"service:ns1","month":"2026-10",
"amount":{"amount":"49.99","currency":"eur"},"kind":"estimate","source":"usage","service":"server","description":"Rise-1","labels":{"env":"prod"}}`
	l, err := validLine(contributedJSON(t, good), "2026-10", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if l.Amount != 49_990_000 || l.Currency != "EUR" || l.RefKind != "ovh:dedicated" || l.Provider != "ovh" || !strings.HasPrefix(l.Key, "h:") {
		t.Fatalf("%+v", l)
	}
	again, _ := validLine(contributedJSON(t, good), "2026-10", "c1")
	if again.Key != l.Key {
		t.Fatal("line keys are not stable")
	}
	for name, change := range map[string][2]string{
		"connection": {`"connection":"c1"`, `"connection":"c2"`},
		"currency":   {`"currency":"eur"`, `"currency":"euro"`},
		"kind":       {`"kind":"estimate"`, `"kind":"guess"`},
		"month":      {`"month":"2026-10"`, `"month":"2026-09"`},
		"amount":     {`"49.99"`, `"lots"`},
		"namespace":  {`"kind":"ovh:dedicated"`, `"kind":"aws:ec2"`},
	} {
		if _, err := validLine(contributedJSON(t, strings.Replace(good, change[0], change[1], 1)), "2026-10", "c1"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A plugin's own line ID wins over the hash; an account line has no ref.
	acct, err := validLine(contributedJSON(t, `{"id":"inv-1/3","ref":null,"month":"2026-10","amount":{"amount":12,"currency":"EUR"},"kind":"actual","source":"invoice","service":"support"}`), "2026-10", "c1")
	if err != nil || acct.Key != "id:inv-1/3" || acct.RefKind != "" || acct.Amount != 12_000_000 {
		t.Fatalf("%+v %v", acct, err)
	}
}

func TestSplitMonth(t *testing.T) {
	days := map[string]day{
		"2026-10-01": {Stacks: map[string]use{"web": {CPU: 3, Mem: 1}, "db": {CPU: 1, Mem: 3}}},
		"2026-10-02": {Stacks: map[string]use{"web": {CPU: 3, Mem: 1}, "db": {CPU: 1, Mem: 3}}},
	}
	all := []string{"2026-10-01", "2026-10-02"}
	cpu := splitMonth(days, all, "cpu", false)
	if math.Abs(cpu.Shares["web"]-0.75) > 1e-9 || cpu.Estimated != 0 {
		t.Fatalf("cpu %+v", cpu)
	}
	both := splitMonth(days, all, "cpu-memory", false)
	if math.Abs(both.Shares["web"]-0.5) > 1e-9 {
		t.Fatalf("cpu-memory %+v", both)
	}
	// A day without data splits evenly and is counted as estimated.
	gap := splitMonth(days, append(all, "2026-10-03", "2026-10-04"), "cpu", false)
	if gap.Estimated != 2 || math.Abs(gap.Shares["web"]-(0.75+0.75+0.5+0.5)/4) > 1e-9 {
		t.Fatalf("gap %+v", gap)
	}
	// Showing idle capacity: shares are of capacity, the rest is Idle.
	d := days["2026-10-01"]
	d.Capacity = use{CPU: 8, Mem: 8}
	idle := splitMonth(map[string]day{"2026-10-01": d}, all[:1], "cpu", true)
	if math.Abs(idle.Shares["web"]-3.0/8) > 1e-9 || math.Abs(idle.Shares[idleStack]-0.5) > 1e-9 {
		t.Fatalf("idle %+v", idle)
	}
	if none := splitMonth(nil, all, "cpu", false); len(none.Shares) != 0 {
		t.Fatalf("no usage %+v", none)
	}
}

func TestManualMonthly(t *testing.T) {
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	ends := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	c := manualCost{Amount: 120_000_000, Cadence: "yearly", Starts: time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC), Ends: &ends}
	if c.monthly(oct) != 10_000_000 || c.monthly(ends.AddDate(0, 1, 0)) != 0 || c.monthly(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) != 0 {
		t.Fatal("yearly")
	}
	once := manualCost{Amount: 5_000_000, Cadence: "once", Starts: oct}
	if once.monthly(oct) != 5_000_000 || once.monthly(ends) != 0 {
		t.Fatal("once")
	}
}

func TestBudgetLevelAndAlert(t *testing.T) {
	b := Budget{Name: "Production", WarnAt: 80, AlertAt: 100, OnForecast: true}
	p := func(n int) *int { return &n }
	for _, c := range []struct {
		pct, fpct *int
		want      string
	}{{p(50), p(90), "ok"}, {p(50), p(120), "warning"}, {p(85), p(90), "warning"}, {p(101), p(150), "exceeded"}, {nil, nil, "ok"}} {
		if got := level(b, c.pct, c.fpct); got != c.want {
			t.Errorf("%v/%v: %s, want %s", c.pct, c.fpct, got, c.want)
		}
	}
	st := BudgetState{ScopeLabel: "Everything", Month: "2026-10", Percent: p(92), ForecastPercent: p(108), Level: "warning",
		Spent: Money{"920.00", "EUR"}, Limit: Money{"1000.00", "EUR"}}
	e := budgetAlert("k", b, st, false)
	if e.Level != "warning" || strings.Contains(e.Message, "920") || e.Details["spent"] != "" || !strings.Contains(e.Message, "92 %") {
		t.Fatalf("without amounts: %+v", e)
	}
	if e := budgetAlert("k", b, st, true); !strings.Contains(e.Message, "920.00 EUR") {
		t.Fatalf("with amounts: %+v", e)
	}
	st.Level = "exceeded"
	if e := budgetAlert("k", b, st, false); e.Level != "critical" {
		t.Fatalf("exceeded: %+v", e)
	}
}

func TestEnvironmentAndProgress(t *testing.T) {
	if environmentOf([]string{"web", "env:production"}, "env") != "production" || environmentOf([]string{"env=staging"}, "env") != "staging" || environmentOf([]string{"web"}, "env") != "" {
		t.Fatal("environment")
	}
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if p := progress(oct, oct.AddDate(0, 0, 31)); p != 1 {
		t.Fatalf("past month %v", p)
	}
	if p := progress(oct, time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)); math.Abs(p-0.5) > 1e-9 {
		t.Fatalf("half way %v", p)
	}
}

func TestSettingsValidate(t *testing.T) {
	s := defaultSettings()
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Settings){
		func(s *Settings) { s.Currency = "euro" },
		func(s *Settings) { s.Allocation = "disk" },
		func(s *Settings) { s.Idle = "hide" },
		func(s *Settings) { s.Overrides = []Override{{Currency: "USD", PerEUR: "-1", From: "2026-10-01"}} },
		func(s *Settings) { s.Overrides = []Override{{Currency: "USD", PerEUR: "1.1", From: "October"}} },
	}
	for i, f := range bad {
		s := defaultSettings()
		f(&s)
		if s.validate() == nil {
			t.Errorf("bad settings %d accepted", i)
		}
	}
}

type bigRat = big.Rat

func rat(s string) *big.Rat {
	r, _ := new(big.Rat).SetString(s)
	return r
}
