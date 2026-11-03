package git

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

func TestUsagesSummary(t *testing.T) {
	u := Usages{Items: []Usage{{Kind: "checkout"}, {Kind: "stack"}, {Kind: "stack"}}, Hidden: 1}
	if got := u.Summary(); got != "2 Stacks, 1 Checkout and 1 item you can't view" {
		t.Fatal(got)
	}
	if got := (Usages{Hidden: 3}).Summary(); got != "3 items you can't view" {
		t.Fatal(got)
	}
	if (Usages{}).Blocked() || !(Usages{Hidden: 1}).Blocked() {
		t.Fatal("blocked")
	}
}

// TestRepositoryUsages lists the Stacks using a repository, refuses its
// delete with that list, counts the Stacks a viewer may not open without
// naming them, and lets the delete through once nothing uses it.
func TestRepositoryUsages(t *testing.T) {
	m, mux, user := fixture(t)
	ctx := context.Background()
	a := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "private-token"}, 200))
	id := idFrom(request(t, mux, user, "POST", "/api/git/repositories", repository(a), 200))
	env := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'edge','unix:///var/run/docker.sock')`, env); err != nil {
		t.Fatal(err)
	}
	stacks := []string{platform.ID(), platform.ID()}
	for i, name := range []string{"blog", "api"} {
		if _, err := m.DB.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,repository_id) VALUES($1,$2,$3,'',$4)`, stacks[i], env, name, id); err != nil {
			t.Fatal(err)
		}
	}
	var u Usages
	json.Unmarshal(request(t, mux, user, "GET", "/api/git/repositories/"+id+"/usages", nil, 200), &u)
	if len(u.Items) != 2 || u.Hidden != 0 || u.Items[0].Name != "api" || u.Items[0].Kind != "stack" || u.Items[0].Detail != "edge" || u.Items[0].Route != "#stack/"+stacks[1]+"/overview" {
		t.Fatalf("usages %+v", u)
	}
	request(t, mux, user, "GET", "/api/git/repositories/"+platform.ID()+"/usages", nil, 404)
	request(t, mux, user, "GET", "/api/git/repositories/not-an-id/usages", nil, 404)
	viewer := user
	viewer.Role = "operator"
	request(t, mux, viewer, "GET", "/api/git/repositories/"+id+"/usages", nil, 403)

	var blocked struct {
		Error  string
		Usages Usages
	}
	json.Unmarshal(request(t, mux, user, "DELETE", "/api/git/repositories/"+id, nil, 409), &blocked)
	if blocked.Error != "Repository is used by 2 Stacks. Remove or reassign them first." || len(blocked.Usages.Items) != 2 {
		t.Fatalf("blocked %+v", blocked)
	}
	if err := m.DeleteRepository(ctx, id, user); err == nil || !strings.Contains(err.Error(), "2 Stacks") {
		t.Fatal("resource sync delete", err)
	}
	var account struct {
		Error  string
		Usages Usages
	}
	json.Unmarshal(request(t, mux, user, "DELETE", "/api/git/accounts/"+a, nil, 409), &account)
	if account.Error != "Account is used by 1 Repository. Remove or reassign them first." || len(account.Usages.Items) != 1 || account.Usages.Items[0].ID != id || account.Usages.Items[0].Route != "#Git%20repositories" {
		t.Fatalf("account %+v", account)
	}

	// A viewer who reaches only one Stack sees it and a count of the other.
	req := httptest.NewRequest("GET", "/api/git/repositories/"+id+"/usages", nil)
	only := func(_ *http.Request, _ string) platform.Reach {
		return func(kind, item string) bool { return kind == "stack" && item == stacks[0] }
	}
	req = req.WithContext(platform.WithReacher(platform.WithUser(req.Context(), user), only))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	u = Usages{}
	json.Unmarshal(w.Body.Bytes(), &u)
	if w.Code != 200 || len(u.Items) != 1 || u.Items[0].ID != stacks[0] || u.Hidden != 1 || strings.Contains(w.Body.String(), "\"api\"") {
		t.Fatalf("filtered %d %s", w.Code, w.Body.String())
	}

	if _, err := m.DB.Exec(ctx, `DELETE FROM stacks WHERE repository_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(request(t, mux, user, "GET", "/api/git/repositories/"+id+"/usages", nil, 200), &u)
	if u.Blocked() {
		t.Fatalf("still used %+v", u)
	}
	request(t, mux, user, "DELETE", "/api/git/repositories/"+id, nil, 200)
	request(t, mux, user, "DELETE", "/api/git/accounts/"+a, nil, 200)
}
