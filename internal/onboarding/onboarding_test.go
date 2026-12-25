package onboarding

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Links an administrator types end up on everyone's welcome page.
func TestValidURL(t *testing.T) {
	for _, s := range []string{"https://docs.example.com/start", "http://wiki.example.com:8080/a?b=c#d", "https://192.0.2.1/"} {
		if !ValidURL(s) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{"", "javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,x", "//example.com", "/local", "ftp://example.com",
		"https://", "https:example.com", "https://user:pass@example.com", "https://example.com/\"onclick=", "https://example.com/<b>", " https://example.com",
		"https://example.com/\njavascript:x", "https://example.com/\u202e", "https://example.com/" + strings.Repeat("a", 500)} {
		if ValidURL(s) {
			t.Errorf("%q allowed", s)
		}
	}
}

func TestSettingsNormalize(t *testing.T) {
	s := Defaults()
	s.Message, s.Links = "  Hello\r\nteam <b>x</b>  ", []Link{{Label: " Handbook ", URL: "https://docs.example.com"}}
	s.HiddenCards, s.HiddenItems = []string{"health", "health"}, []string{"git"}
	got, err := s.Normalize()
	if err != nil || got.Message != "Hello\nteam <b>x</b>" || got.Links[0].Label != "Handbook" || len(got.HiddenCards) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	for want, bad := range map[error]Settings{
		ErrMessage: {Message: strings.Repeat("a", 2001)},
		ErrLinks:   {Links: []Link{{Label: "", URL: "https://example.com"}}},
		ErrURL:     {Links: []Link{{Label: "x", URL: "javascript:alert(1)"}}},
		ErrCard:    {HiddenCards: []string{"nothing"}},
		ErrItem:    {HiddenItems: []string{"nothing"}},
	} {
		if _, err := bad.Normalize(); !errors.Is(err, want) || !Invalid(err) {
			t.Errorf("want %v, got %v", want, err)
		}
	}
}

// What's New is newest first, numbered without gaps, in plain words.
func TestNews(t *testing.T) {
	for i, e := range news {
		if e.Number != len(news)-i {
			t.Errorf("entry %d is numbered %d", i, e.Number)
		}
		if _, err := time.Parse(time.DateOnly, e.Date); err != nil || (i > 0 && e.Date > news[i-1].Date) {
			t.Errorf("%s: date %s", e.Title, e.Date)
		}
		if e.Title == "" || e.Text == "" || e.Area == "" || (e.Kind != "new" && e.Kind != "changed") || roles[e.Role] == 0 {
			t.Errorf("incomplete entry %+v", e)
		}
		if strings.ContainsAny(e.Title+e.Text, "—–<>") {
			t.Errorf("%s: no dashes or markup", e.Title)
		}
	}
	old := row{created: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}
	if got := unseen(old, "admin"); len(got) != len(news) || !got[0].New {
		t.Errorf("an older account sees %d of %d", len(got), len(news))
	}
	if got := unseen(row{created: time.Now().AddDate(10, 0, 0)}, "admin"); len(got) != 0 {
		t.Errorf("a new account is told of the past: %v", got)
	}
	n := latest()
	if got := unseen(row{news: &n}, "admin"); len(got) != 0 {
		t.Errorf("seen entries come back: %v", got)
	}
	if news[0].New {
		t.Error("the shared list was changed")
	}
}
