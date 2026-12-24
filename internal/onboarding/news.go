package onboarding

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"

	"wemanageit/internal/platform/tenant"
)

// What's New is written by hand with the change it describes, in
// whatsnew.json, newest first (docs/ONBOARDING.md, "How To Add To What's
// New"). It is part of Core: nothing is fetched.
//
//go:embed whatsnew.json
var newsJSON []byte

// Entry is one change people should know about.
type Entry struct {
	// Number grows by one with each entry; a person has seen those up to
	// the one they last saw.
	Number int    `json:"number"`
	Date   string `json:"date"`
	// Kind is new or changed.
	Kind  string `json:"kind"`
	Area  string `json:"area"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Page is the page it is about, as the web app names it (pageAreas);
	// the web app leaves the entry out for anyone who cannot open the page.
	Page string `json:"page"`
	// Role is the lowest role it concerns.
	Role string `json:"role"`
	// New says this person has not seen it.
	New bool `json:"new"`
}

var news = func() (out []Entry) {
	if err := json.Unmarshal(newsJSON, &out); err != nil {
		panic("onboarding: whatsnew.json: " + err.Error())
	}
	return out
}()

// recent is how many entries What's New lists when nothing is new.
const recent = 10

func latest() int {
	if len(news) == 0 {
		return 0
	}
	return news[0].Number
}

// unseen lists what the person has not seen. Someone who never opened
// What's New is told what came after their account did.
func unseen(r row, role string) []Entry {
	out := []Entry{}
	for _, e := range news {
		if roles[role] < roles[e.Role] {
			continue
		}
		if r.news != nil {
			if e.Number <= *r.news {
				continue
			}
		} else if at, err := time.Parse(time.DateOnly, e.Date); err != nil || !at.After(r.created) {
			continue
		}
		e.New = true
		out = append(out, e)
	}
	return out
}

// News is What's New for one person.
type News struct {
	// Version is no secret: everyone signed in has it from /api/me.
	Version string `json:"version"`
	// Updated is when this instance first ran the version, for
	// administrators only.
	Updated *time.Time `json:"updated,omitempty"`
	Entries []Entry    `json:"entries"`
}

// LoadNews reads the changes the person has not seen, or the latest ones
// when they have seen them all.
func LoadNews(ctx context.Context, q Querier, p Person, version string) (News, error) {
	out := News{Version: version}
	r, err := load(ctx, q, p)
	if err != nil {
		return out, err
	}
	if p.Role == "admin" {
		if err = q.QueryRow(ctx, `SELECT version_at FROM onboarding_settings WHERE tenant_id=$1`, int64(tenant.Platform)).Scan(&out.Updated); err != nil {
			return out, err
		}
	}
	if out.Entries = unseen(r, p.Role); len(out.Entries) == 0 {
		for _, e := range news {
			if roles[p.Role] >= roles[e.Role] && len(out.Entries) < recent {
				out.Entries = append(out.Entries, e)
			}
		}
	}
	return out, nil
}
