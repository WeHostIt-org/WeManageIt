package business

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Policies are what people have to read and accept. The text is a page in
// Docs or written here; each version keeps its own copy, so what someone
// accepted stays known, and people who may not open the page can read it.

// PolicyInput is a policy to read.
type PolicyInput struct {
	Title string `json:"title"`
	// PageID is a page in Docs whose text it takes; else Body is the text,
	// in Markdown.
	PageID string `json:"pageId"`
	Body   string `json:"body"`
	// Team and Location narrow whom it is for. Empty is everyone.
	Team     string `json:"team"`
	Location string `json:"location"`
	DueOn    string `json:"dueOn"`
	// Again makes a new version, which asks everyone again.
	Again bool `json:"again"`
}

// Policy is a policy and how far its people are.
type Policy struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	PageID   string    `json:"pageId"`
	Version  int       `json:"version"`
	Team     string    `json:"team"`
	Location string    `json:"location"`
	DueOn    string    `json:"dueOn"`
	AskedAt  time.Time `json:"askedAt"`
	// Body is only filled when one policy is read.
	Body string `json:"body"`
	// For and Accepted count people, and Missing names those left. Only
	// those who manage people see them.
	For      int      `json:"for"`
	Accepted int      `json:"accepted"`
	Missing  []string `json:"missing"`
	// AcceptedAt is when the reader accepted this version.
	AcceptedAt *time.Time `json:"acceptedAt"`

	missing []Person
}

// Policies are the policies for the reader, or all.
type Policies struct {
	Policies []Policy `json:"policies"`
}

// AcceptInput accepts a version.
type AcceptInput struct {
	Version int `json:"version"`
}

// NewsInput is news for people here.
type NewsInput struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Team     string `json:"team"`
	Location string `json:"location"`
	// UntilOn is the last day it shows, or empty.
	UntilOn string `json:"untilOn"`
	// Notify tells everyone it is for.
	Notify bool `json:"notify"`
}

// News is news that was posted.
type News struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Body     string    `json:"body"`
	Team     string    `json:"team"`
	Location string    `json:"location"`
	UntilOn  string    `json:"untilOn"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// NewsList is news, newest first.
type NewsList struct {
	News []News `json:"news"`
}

// meant says whether something for a team and a location is for someone.
func meant(p Person, team, location string) bool {
	return p.State != "left" && (team == "" || strings.EqualFold(team, p.Team)) && (location == "" || strings.EqualFold(location, p.Location))
}

func (m *Module) policies(ctx context.Context, q querier, id string) ([]Policy, error) {
	rows, err := q.Query(ctx, `SELECT id::text,title,page_id,version,team,location,COALESCE(due_on::text,''),asked_at FROM business_policies WHERE tenant_id=$1 AND archived_at IS NULL AND ($2='' OR id::text=$2) ORDER BY lower(title),id`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Policy, err error) {
		p.Missing = []string{}
		return p, row.Scan(&p.ID, &p.Title, &p.PageID, &p.Version, &p.Team, &p.Location, &p.DueOn, &p.AskedAt)
	})
	if err == nil && id != "" && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	return append([]Policy{}, list...), err
}

// count fills in who accepted the newest versions and who has not.
func (m *Module) count(ctx context.Context, q querier, list []Policy) error {
	rows, err := q.Query(ctx, `SELECT a.policy_id::text||a.person_id::text FROM business_policy_accepts a JOIN business_policies p ON p.id=a.policy_id AND p.version=a.version WHERE a.tenant_id=$1`, owner(ctx))
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, k := range keys {
		done[k] = true
	}
	all, err := m.people(ctx, q, "")
	if err != nil {
		return err
	}
	for i := range list {
		p := &list[i]
		for _, x := range all {
			if !meant(x, p.Team, p.Location) {
				continue
			}
			p.For++
			if done[p.ID+x.ID] {
				p.Accepted++
			} else {
				p.Missing = append(p.Missing, x.Name)
				p.missing = append(p.missing, x)
			}
		}
	}
	return nil
}

// ofPerson keeps the policies that are for someone, with when they
// accepted them.
func (m *Module) ofPerson(ctx context.Context, q querier, list []Policy, p Person) ([]Policy, error) {
	rows, err := q.Query(ctx, `SELECT a.policy_id::text,a.version,a.at FROM business_policy_accepts a WHERE a.tenant_id=$1 AND a.person_id=$2`, owner(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	var id string
	var version int
	var at time.Time
	if _, err = pgx.ForEachRow(rows, []any{&id, &version, &at}, func() error {
		for i := range list {
			if list[i].ID == id && list[i].Version == version {
				when := at
				list[i].AcceptedAt = &when
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(x Policy) bool { return !meant(p, x.Team, x.Location) }), nil
}

func (m *Module) toAccept(ctx context.Context, q querier, p Person) ([]Policy, error) {
	list, err := m.policies(ctx, q, "")
	if err == nil {
		list, err = m.ofPerson(ctx, q, list, p)
	}
	return slices.DeleteFunc(list, func(x Policy) bool { return x.AcceptedAt != nil }), err
}

func (m *Module) listPolicies(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.policies(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	if m.may(r, PeopleManage) {
		if err = m.count(ctx, m.DB, list); err != nil {
			return nil, err
		}
		return Policies{list}, nil
	}
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	list, err = m.ofPerson(ctx, m.DB, list, p)
	return Policies{list}, err
}

func (m *Module) readPolicy(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.policies(ctx, m.DB, r.PathValue("policy"))
	if err != nil {
		return nil, err
	}
	p, err := m.self(ctx, m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	out := list[0]
	if p != nil {
		if list, err = m.ofPerson(ctx, m.DB, list, *p); err != nil {
			return nil, err
		}
		if len(list) > 0 {
			out = list[0]
		}
	}
	if (p == nil || len(list) == 0) && !m.may(r, PeopleManage) {
		return nil, pgx.ErrNoRows
	}
	return out, m.DB.QueryRow(ctx, `SELECT body FROM business_policies WHERE id=$1`, out.ID).Scan(&out.Body)
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PolicyInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The title", &in.Title, 160}, tidy{"The team", &in.Team, 120}, tidy{"The location", &in.Location, 120}); err != nil {
		return nil, err
	}
	if err := checkDay("The last day", in.DueOn); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("policy")
	revision := 0
	if in.PageID != "" && (id == "" || in.Again) {
		var page struct {
			Title, Body string
			Revision    int
		}
		if m.API == nil {
			return nil, &refusal{404, "Docs is not part of this edition"}
		}
		// Read as the person: they can only ask others to read what they
		// may read themselves.
		if err := m.request(r, "Docs", "GET", "/api/docs/pages/"+url.PathEscape(in.PageID), nil, &page); err != nil {
			return nil, err
		}
		in.Body, revision = page.Body, page.Revision
		if in.Title == "" {
			in.Title = page.Title
		}
	}
	var err error
	if in.Body, err = block("The text", in.Body, 200000); err != nil {
		return nil, err
	}
	if in.Title == "" {
		return nil, bad("Give the policy a title")
	}
	if in.Body == "" && (id == "" || in.Again) {
		return nil, bad("The policy has no text yet")
	}
	asks := id == "" || in.Again
	var out Policy
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		if id == "" {
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_policies(tenant_id,id,title,page_id,page_revision,body,team,location,due_on,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::date,$10,$10)`, owner(ctx), id, in.Title, in.PageID, revision, in.Body, in.Team, in.Location, in.DueOn, who(r))
		} else {
			var old []Policy
			if old, err = m.policies(ctx, tx, id); err != nil {
				return err
			}
			if in.Again {
				_, err = tx.Exec(ctx, `UPDATE business_policies SET title=$3,page_id=$4,page_revision=$5,body=$6,team=$7,location=$8,due_on=NULLIF($9,'')::date,version=$10,asked_at=now(),updated_by=$11,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), id, in.Title, in.PageID, revision, in.Body, in.Team, in.Location, in.DueOn, old[0].Version+1, who(r))
			} else { // the text only changes with a version
				_, err = tx.Exec(ctx, `UPDATE business_policies SET title=$3,team=$4,location=$5,due_on=NULLIF($6,'')::date,updated_by=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), id, in.Title, in.Team, in.Location, in.DueOn, who(r))
			}
		}
		if err == nil && asks {
			_, err = tx.Exec(ctx, `INSERT INTO business_policy_texts(tenant_id,policy_id,version,body) SELECT tenant_id,id,version,body FROM business_policies WHERE id=$1`, id)
		}
		if err != nil {
			return err
		}
		list, err := m.policies(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = m.count(ctx, tx, list); err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.policy.save", out.Title, nil, map[string]any{"version": out.Version, "team": out.Team, "location": out.Location, "again": asks})
	})
	if err == nil && asks {
		m.askToRead(ctx, out)
	}
	return out, err
}

// askToRead tells everyone who has not accepted a policy. The caller counted
// it.
func (m *Module) askToRead(ctx context.Context, p Policy) {
	body := "Open your own page to read and accept it."
	if p.DueOn != "" {
		body = "Please read and accept it by " + p.DueOn + "."
	}
	for _, x := range p.missing {
		if x.UserID != "" && x.State != "starting" && m.Tell != nil {
			_ = m.Tell(context.WithoutCancel(ctx), x.UserID, Note{"business.policy", "Please read: " + p.Title, body, "/#Business%20my%20page"})
		}
	}
}

func (m *Module) remindPolicy(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.policies(ctx, m.DB, r.PathValue("policy"))
	if err != nil {
		return nil, err
	}
	if err = m.count(ctx, m.DB, list); err != nil {
		return nil, err
	}
	if len(list[0].missing) == 0 {
		return nil, conflict("Everyone has accepted it")
	}
	m.askToRead(ctx, list[0])
	return nil, nil
}

func (m *Module) archivePolicy(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		list, err := m.policies(ctx, tx, r.PathValue("policy"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_policies SET archived_at=now(),updated_by=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), list[0].ID, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.policy.archive", list[0].Title, nil, nil)
	})
}

func (m *Module) acceptPolicy(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AcceptInput](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		title, err := m.accept(ctx, tx, p, r.PathValue("policy"), in.Version, platform.ClientIP(r))
		if err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.policy.accept", p.Name, nil, map[string]any{"policy": title, "version": in.Version})
	})
}

// accept writes that someone accepted the version they read.
func (m *Module) accept(ctx context.Context, tx pgx.Tx, p Person, policy string, version int, address string) (string, error) {
	list, err := m.policies(ctx, tx, policy)
	if err != nil {
		return "", err
	}
	if !meant(p, list[0].Team, list[0].Location) {
		return "", pgx.ErrNoRows
	}
	if version != list[0].Version {
		return "", conflict("There is a newer version. Read it again, then accept it")
	}
	_, err = tx.Exec(ctx, `INSERT INTO business_policy_accepts(tenant_id,policy_id,version,person_id,address,at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, owner(ctx), list[0].ID, version, p.ID, address, m.now())
	return list[0].Title, err
}

func (m *Module) news(ctx context.Context, q querier, where string, args ...any) ([]News, error) {
	rows, err := q.Query(ctx, `SELECT id::text,title,body,team,location,COALESCE(until_on::text,''),created_by,created_at FROM business_news WHERE tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[News])
	return append([]News{}, list...), err
}

func (m *Module) newsFor(ctx context.Context, p Person) ([]News, error) {
	list, err := m.news(ctx, m.DB, `AND (until_on IS NULL OR until_on>=$2) AND created_at>now()-interval '1 year' ORDER BY created_at DESC LIMIT 100`, m.today())
	return slices.DeleteFunc(list, func(n News) bool { return !meant(p, n.Team, n.Location) }), err
}

func (m *Module) listNews(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if m.may(r, PeopleManage) {
		list, err := m.news(ctx, m.DB, `ORDER BY created_at DESC LIMIT 500`)
		return NewsList{list}, err
	}
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	list, err := m.newsFor(ctx, p)
	return NewsList{list}, err
}

func (m *Module) saveNews(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[NewsInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The title", &in.Title, 160}, tidy{"The team", &in.Team, 120}, tidy{"The location", &in.Location, 120}); err != nil {
		return nil, err
	}
	var err error
	if in.Body, err = block("The text", in.Body, 10000); err != nil {
		return nil, err
	}
	if in.Title == "" {
		return nil, bad("Give the news a title")
	}
	if err = checkDay("The last day", in.UntilOn); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("news")
	var out News
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			id = platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO business_news(tenant_id,id,title,body,team,location,until_on,created_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::date,$8)`, owner(ctx), id, in.Title, in.Body, in.Team, in.Location, in.UntilOn, who(r)); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE business_news SET title=$3,body=$4,team=$5,location=$6,until_on=NULLIF($7,'')::date,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id, in.Title, in.Body, in.Team, in.Location, in.UntilOn); err != nil {
			return err
		}
		list, err := m.news(ctx, tx, `AND id::text=$2`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return pgx.ErrNoRows
		}
		out = list[0]
		return audit(ctx, tx, r, "business.news.save", out.Title, nil, out)
	})
	if err != nil || !in.Notify || m.Tell == nil {
		return out, err
	}
	all, err := m.people(ctx, m.DB, "")
	for _, p := range all {
		if meant(p, in.Team, in.Location) && p.UserID != "" && p.State != "starting" && p.UserID != platform.CurrentUser(r).ID {
			_ = m.Tell(context.WithoutCancel(ctx), p.UserID, Note{"business.news", out.Title, "", "/#Business%20my%20page"})
		}
	}
	return out, err
}

func (m *Module) deleteNews(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var title string
		if err := tx.QueryRow(ctx, `DELETE FROM business_news WHERE tenant_id=$1 AND id::text=$2 RETURNING title`, owner(ctx), r.PathValue("news")).Scan(&title); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.news.delete", title, nil, nil)
	})
}
