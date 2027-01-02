package work

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func TestWordsAlike(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Basket is emptied when a customer signs in", "Basket emptied when customers sign in", true},
		{"Upgrade node 3 to the new kernel", "Upgrade node 4 to the new kernel", false},
		{"Update the footer links", "Load test the payment step", false},
		{"Überweisung schlägt fehl bei Umlauten", "Überweisung schlägt bei Umlauten fehl", true},
	} {
		a, b := wordsOf(c.a), wordsOf(c.b)
		n, shared := alike(a, b)
		if got := n >= 0.6 && shared >= 3 && numbersOf(a) == numbersOf(b); got != c.want {
			t.Errorf("%q and %q: %v (%.2f, %d)", c.a, c.b, got, n, shared)
		}
	}
}

// TestDuplicates: a second import of the same source is found and cleaned
// up, and what a clean-up did can be undone.
func TestDuplicates(t *testing.T) {
	h := newHarness(t)
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	admin := h.person("ada", "admin", "")
	bob := h.person("bob", "operator", "")
	for _, k := range []string{"SHOP", "PAY"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: k, Name: k, Template: "software"}, 201)
	}
	was := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/PAY/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/PAY/rules", RulesInput{Fingerprint: was.Fingerprint, Rules: []Rule{}}, 200)
	was = decode[Rules](t, h.call(admin, "GET", "/api/work/projects/SHOP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/SHOP/rules", RulesInput{Fingerprint: was.Fingerprint, Rules: []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse", "create"}}}}, 200)
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	ty := map[string]string{}
	for _, x := range types {
		ty[x.Name] = x.ID
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	item := func(n, title, status string) ImportIssue {
		return ImportIssue{Ref: "shop/web#" + n, URL: "https://git.example.com/shop/web/-/issues/" + n, Type: "Task", Status: status, Closed: status == "closed", Summary: title, Created: at, Updated: at,
			Comments: []ImportComment{{Author: ImportUser{Ref: "mia", Name: "Mia"}, Body: "Seen on " + n, Created: at}}}
	}
	source := ImportData{Issues: []ImportIssue{item("1", "Discount applied twice", "opened"), item("2", "Postcode check rejects valid codes", "closed")}}
	mp := ImportMapping{Types: map[string]string{"Task": ty["Task"]}}
	first := h.ranImport(admin, h.readyImport(admin, "SHOP", "gitlab", source), mp)
	if first.Report.Created != 2 || first.Report.Existing != 0 {
		t.Fatalf("%+v", first.Report)
	}

	// The same source again: what is here is skipped, and a new item may
	// have an old one as its parent without changing it.
	more := source
	child := item("3", "New one", "opened")
	more.Issues = append(slices.Clone(source.Issues), child)
	job := h.readyImport(admin, "SHOP", "gitlab", more)
	checked := decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", mp, 200))
	if r := checked.Report; r.Existing != 2 || !slices.Equal(r.ExistingIn, []string{"SHOP"}) || len(r.Sample) != 1 || r.Sample[0].Key != "SHOP-3" {
		t.Fatalf("%+v", r)
	}
	if got := h.ranImport(admin, job, mp); got.Report.Created != 1 || got.Report.Skipped != 2 || got.Done != 3 || got.State != "done" {
		t.Fatalf("%+v", got)
	}
	// Asked to, it makes second copies.
	again := mp
	again.Again = true
	if got := h.ranImport(admin, h.readyImport(admin, "SHOP", "gitlab", source), again); got.Report.Created != 2 || got.Report.Skipped != 0 {
		t.Fatalf("%+v", got.Report)
	}

	find := func(p person, query string) Duplicates {
		t.Helper()
		return decode[Duplicates](t, h.call(p, "GET", "/api/work/duplicates"+query, nil, 200))
	}
	keys := func(g DuplicateGroup) string {
		var out []string
		for _, x := range g.Issues {
			out = append(out, x.Key)
		}
		return g.Kind + " " + strings.Join(out, " ")
	}
	add := func(project, typ, summary, parent string) Issue {
		t.Helper()
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: project, TypeID: ty[typ], Summary: summary, ParentID: parent}, 201))
	}
	footer := add("SHOP", "Task", "Update the footer links", "")
	footer2 := add("SHOP", "Task", "update the  Footer links", "")
	add("PAY", "Task", "Update the footer links", "")
	add("SHOP", "Task", "Basket is emptied when a customer signs in", "")
	add("SHOP", "Task", "Basket emptied when customers sign in", "")
	// Sub-tasks of different parents often have the same name.
	add("SHOP", "Sub-task", "Write tests", footer.Key)
	add("SHOP", "Sub-task", "Write tests", footer2.Key)

	got := find(admin, "")
	want := []string{"source SHOP-1 SHOP-4", "source SHOP-2 SHOP-5", "title SHOP-6 SHOP-7 PAY-1", "text SHOP-8 SHOP-9"}
	var have []string
	for _, g := range got.Groups {
		k := strings.Fields(keys(g))
		slices.SortFunc(k[1:], func(a, b string) int { return -strings.Compare(a[:3], b[:3]) })
		have = append(have, strings.Join(k, " "))
	}
	if !slices.Equal(have, want) {
		t.Fatalf("got %q, want %q", have, want)
	}
	if g := got.Groups[0]; g.Source != "shop/web#1" || g.KeepID != g.Issues[0].ID || g.Issues[0].Comments != 1 {
		t.Fatalf("%+v", g)
	}
	// Someone who may not browse PAY does not learn of its copy.
	for _, g := range find(bob, "").Groups {
		if strings.Contains(keys(g), "PAY") {
			t.Fatalf("PAY shows: %s", keys(g))
		}
	}
	if n := len(find(admin, "?project=PAY").Groups); n != 1 {
		t.Fatalf("%d groups touch PAY", n)
	}

	// Clean up: what only the extra copy has comes over, its child issue
	// moves, and it goes to the trash.
	keep, extra := got.Groups[0].Issues[0], got.Groups[0].Issues[1]
	sub := add("SHOP", "Sub-task", "Check the totals", extra.ID)
	other := add("SHOP", "Task", "Something else", "")
	links := decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))
	h.call(admin, "POST", "/api/work/issues/"+extra.ID+"/links", LinkInput{TypeID: links[0].ID, IssueID: other.Key}, 201)
	h.call(admin, "POST", "/api/work/issues/"+extra.ID+"/comments", CommentInput{Body: "Only here", Visibility: "public"}, 201)
	h.call(bob, "POST", "/api/work/issues/"+extra.ID+"/watchers", nil, 200)
	clean := func(p person, in CleanDuplicatesInput) CleanedDuplicates {
		t.Helper()
		return decode[CleanedDuplicates](t, h.call(p, "POST", "/api/work/duplicates/clean", in, 200))
	}
	if r := clean(bob, CleanDuplicatesInput{KeepID: keep.ID, ExtraIDs: []string{extra.ID}, How: "trash", Copy: true}); len(r.Failed) != 1 || len(r.Cleaned) != 0 {
		t.Fatalf("someone without Delete Issues cleaned up: %+v", r)
	}
	state := func() (comments, lnk, watch int, parent string, trashed bool) {
		t.Helper()
		if err := h.m.DB.QueryRow(h.ctx, `SELECT (SELECT count(*) FROM work_comments WHERE issue_id=$1 AND deleted_at IS NULL),(SELECT count(*) FROM work_links WHERE source_id=$1 OR target_id=$1),
 (SELECT count(*) FROM work_watchers WHERE issue_id=$1),(SELECT parent_id::text FROM work_issues WHERE id=$3),(SELECT deleted_at IS NOT NULL FROM work_issues WHERE id=$2)`, keep.ID, extra.ID, sub.ID).Scan(&comments, &lnk, &watch, &parent, &trashed); err != nil {
			t.Fatal(err)
		}
		return
	}
	_, _, watched, _, _ := state()
	r := clean(admin, CleanDuplicatesInput{KeepID: keep.ID, ExtraIDs: []string{extra.ID}, How: "trash", Copy: true})
	if len(r.IDs) != 1 || len(r.Failed) != 0 {
		t.Fatalf("%+v", r)
	}
	if c, l, w, p, gone := state(); c != 2 || l != 1 || w != watched+1 || p != keep.ID || !gone {
		t.Fatalf("after: %d comments, %d links, %d watchers, parent %s, trashed %v", c, l, w, p, gone)
	}
	var public int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_comments WHERE issue_id=$1 AND visibility='public' AND deleted_at IS NULL`, keep.ID).Scan(&public); err != nil || public != 0 {
		t.Fatalf("%d comments came over as public, %v", public, err)
	}
	if n := len(find(admin, "").Groups); n != 3 {
		t.Fatalf("%d groups left", n)
	}
	// Only the person who cleaned up undoes it, and once.
	undo := func(p person, id string) UndoneCleanup {
		t.Helper()
		return decode[UndoneCleanup](t, h.call(p, "POST", "/api/work/duplicates/undo", UndoCleanupInput{IDs: []string{id}}, 200))
	}
	if u := undo(bob, r.IDs[0]); len(u.Restored) != 0 || len(u.Problems) != 1 {
		t.Fatalf("%+v", u)
	}
	if u := undo(admin, r.IDs[0]); len(u.Restored) != 1 || len(u.Problems) != 0 {
		t.Fatalf("%+v", u)
	}
	if c, l, w, p, gone := state(); c != 1 || l != 0 || w != watched || p != extra.ID || gone {
		t.Fatalf("undone: %d comments, %d links, %d watchers, parent %s, trashed %v", c, l, w, p, gone)
	}
	if u := undo(admin, r.IDs[0]); len(u.Problems) != 1 {
		t.Fatalf("undone twice: %+v", u)
	}

	// Closed as a duplicate: done, resolved, linked and out of the list; an
	// issue that was done only gets the resolution.
	status := func(id string) (category, resolution string, linked int) {
		t.Helper()
		if err := h.m.DB.QueryRow(h.ctx, `SELECT s.category,i.resolution,(SELECT count(*) FROM work_links l JOIN work_link_types y ON y.id=l.type_id WHERE l.source_id=i.id AND y.name='Duplicates') FROM work_issues i JOIN work_statuses s ON s.id=i.status_id WHERE i.id=$1`, id).Scan(&category, &resolution, &linked); err != nil {
			t.Fatal(err)
		}
		return
	}
	for i := range 2 {
		g := got.Groups[i]
		c0, r0, _ := status(g.Issues[1].ID)
		r = clean(admin, CleanDuplicatesInput{KeepID: g.Issues[0].ID, ExtraIDs: []string{g.Issues[1].ID}, How: "close"})
		if c, res, n := status(g.Issues[1].ID); len(r.IDs) != 1 || c != "done" || res != "duplicate" || n != 1 {
			t.Fatalf("closed %d: %s %s %d %+v", i, c, res, n, r)
		}
		if u := undo(admin, r.IDs[0]); len(u.Problems) != 0 {
			t.Fatalf("%+v", u)
		}
		if c, res, n := status(g.Issues[1].ID); c != c0 || res != r0 || n != 0 {
			t.Fatalf("undone %d: %s %s %d, was %s %s", i, c, res, n, c0, r0)
		}
	}

	// A step that is refused takes back those before it.
	up := add("SHOP", "Story", "Parent copy", "")
	down := add("SHOP", "Sub-task", "The one to keep", up.Key)
	h.call(admin, "POST", "/api/work/issues/"+up.ID+"/comments", CommentInput{Body: "Not to be copied"}, 201)
	if r := clean(admin, CleanDuplicatesInput{KeepID: down.ID, ExtraIDs: []string{up.ID, down.ID, platform.ID()}, How: "trash", Copy: true}); len(r.Failed) != 3 || len(r.Cleaned) != 0 {
		t.Fatalf("%+v", r)
	}
	if list := decode[[]Comment](t, h.call(admin, "GET", "/api/work/issues/"+down.ID+"/comments", nil, 200)); len(list) != 0 {
		t.Fatalf("a refused clean-up left %d comments", len(list))
	}

	// What people say is different stays apart, until they take it back.
	pair := []string{got.Groups[3].Issues[0].ID, got.Groups[3].Issues[1].ID}
	h.call(bob, "POST", "/api/work/duplicates/not", NotDuplicatesInput{IssueIDs: pair}, 403)
	h.call(admin, "POST", "/api/work/duplicates/not", NotDuplicatesInput{IssueIDs: pair}, 204)
	if n := len(find(admin, "").Groups); n != 3 {
		t.Fatalf("%d groups after one was set apart", n)
	}
	h.call(admin, "POST", "/api/work/duplicates/not", NotDuplicatesInput{IssueIDs: pair, Undo: true}, 204)
	if n := len(find(admin, "").Groups); n != 4 {
		t.Fatalf("%d groups after it was taken back", n)
	}
	h.call(admin, "POST", "/api/work/duplicates/clean", CleanDuplicatesInput{KeepID: keep.ID, ExtraIDs: pair, How: "erase"}, 400)
}
