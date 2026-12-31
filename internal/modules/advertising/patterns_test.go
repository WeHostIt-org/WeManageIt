package advertising

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// These are Ad Studio's own checks of its method, ported with it.

func observed() []adUnit {
	out := []adUnit{}
	for group := range 3 {
		for i := range 12 {
			u := adUnit{cohort: fmt.Sprint(group), currency: "USD", network: Google, asset: fmt.Sprintf("%d-%02d", group, i), f: Figures{Impressions: 2000, Clicks: 60, Spend: 100_290_000},
				traits: []Trait{{"background", "outdoors"}, {"lighting", "soft"}, {"madeBy", "ada"}}}
			if i < 3 {
				u.f.Clicks, u.f.Results = 200, 10
				u.traits = []Trait{{"background", "studio"}, {"lighting", "hard"}, {"madeBy", "ada"}}
			}
			out = append(out, u)
		}
	}
	return out
}

func patterns(t *testing.T, units []adUnit, metric string) Patterns {
	t.Helper()
	out, err := findPatterns(units, metric, usualSettings().Patterns)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPatternsFindWhatWinnersShare(t *testing.T) {
	p := patterns(t, observed(), "costPerResult")
	if p.Eligible != 36 || p.Winners != 9 || p.Groups != 3 {
		t.Fatalf("%+v", p)
	}
	i := slices.IndexFunc(p.Patterns, func(x Pattern) bool { return reflect.DeepEqual(x.Traits, []Trait{{"lighting", "hard"}}) })
	if i < 0 {
		t.Fatalf("%+v", p.Patterns)
	}
	hard := p.Patterns[i]
	if hard.Ads != 9 || hard.Wins != 9 || !hard.Strong || !hard.Better || hard.Q > 0.1 || hard.Value != int64(10_029_000) || hard.Others != nil {
		t.Fatalf("%+v", hard)
	}
	pair, worse := false, false
	for _, x := range p.Patterns {
		pair = pair || len(x.Traits) == 2 && x.Strong
		worse = worse || !x.Better && x.Strong && x.Traits[0].Value == "outdoors"
		for _, tr := range x.Traits {
			if tr.Field == "madeBy" {
				t.Fatalf("a trait every ad has is no signal: %+v", x)
			}
		}
	}
	if !pair || !worse {
		t.Fatalf("pair %v, worse %v: %+v", pair, worse, p.Patterns)
	}
	if !reflect.DeepEqual(p, patterns(t, observed(), "costPerResult")) {
		t.Fatal("the same numbers gave another answer")
	}
}

func TestPatternsAreNotFooled(t *testing.T) {
	first := patterns(t, observed(), "costPerResult")
	tie := observed()
	for i := range tie {
		tie[i].f.Results = 10
	}
	if p := patterns(t, tie, "costPerResult"); p.Winners != 0 || len(p.Patterns) != 0 {
		t.Fatalf("a tie was ranked: %+v", p)
	}
	same := observed()
	for i := range same {
		same[i].traits = []Trait{{"background", same[i].cohort}}
	}
	if p := patterns(t, same, "costPerResult"); len(p.Patterns) != 0 {
		t.Fatalf("a trait of a whole ad set is a signal: %+v", p)
	}
	again := observed()
	for _, u := range observed() {
		u.cohort = "z" + u.cohort
		again = append(again, u)
	}
	if p := patterns(t, again, "costPerResult"); p.Eligible != first.Eligible || p.Repeated != 36 || !reflect.DeepEqual(p.Patterns, first.Patterns) {
		t.Fatalf("copies counted as proof: %+v", p)
	}
	few := observed()
	for i := range few {
		few[i].f.Clicks = 49
	}
	if p := patterns(t, few, "costPerResult"); p.Eligible != 0 {
		t.Fatalf("ads with too few clicks count: %+v", p)
	}
	if p := patterns(t, observed(), "hookRate"); p.Eligible != 0 {
		t.Fatalf("unknown is not zero: %+v", p)
	}
}
