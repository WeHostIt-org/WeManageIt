package advertising

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func TestVideos(t *testing.T) {
	b := newBench(t)
	in := b.brief()
	sent := ""
	b.m.AI = &fakeAI{answer: func(_ ai.HelperCall, p string) (string, error) {
		sent = p
		return `{"name":"Morning","button":"Shop Now","scenes":[{"shows":"A cup","words":"Wake up","say":"A cheap start.","seconds":99},{"shows":"","words":"","say":""},{"shows":"A box","words":"Decaf","say":"Try it.","seconds":3}]}`, nil
	}}
	s := read[Script](b, b.as("ada", "POST", "/api/advertising/create/script", ScriptInput{Brief: in, Seconds: 20, Scenes: 5}), 200)
	if len(s.Scenes) != 2 || s.Scenes[0].Seconds != 20 || len(s.Banned) != 1 || !strings.Contains(sent, "20 seconds with 5 scenes") || !strings.Contains(sent, "Decaf Box") {
		t.Fatalf("%+v %s", s, sent)
	}
	read[any](b, b.as("ada", "POST", "/api/advertising/create/script", ScriptInput{Brief: in, Seconds: 500}), 400)
	if l := read[[]ai.Speaker](b, b.as("ada", "GET", "/api/advertising/create/speakers", nil), 200); len(l) != 1 {
		t.Fatalf("%v", l)
	}
	sound := read[Asset](b, b.as("ada", "POST", "/api/advertising/create/speech", SpeakInput{Voice: Voice{Provider: "ai_gemini", Model: "tts", Name: "Kore"}, Text: "Try it."}), 200)
	if sound.Kind != "audio" || sound.Source != "made" || sound.Body != "Try it." {
		t.Fatalf("%+v", sound)
	}
	s.Scenes[0].Sound = sound.ID
	v := read[Video](b, b.as("ada", "POST", "/api/advertising/videos", Video{Name: s.Name, BrandID: in.BrandID, Sizes: []string{"story", "square", "story"}, Scenes: s.Scenes}), 200)
	if len(v.Sizes) != 2 || len(v.Scenes) != 2 {
		t.Fatalf("%+v", v)
	}
	if w := b.as("ada", "DELETE", "/api/advertising/library/"+sound.ID, nil); w.Code != 409 {
		t.Errorf("a sound in use was removed: %d", w.Code)
	}
	for _, change := range []func(*Video){
		func(v *Video) { v.Sizes = []string{"poster"} }, func(v *Video) { v.Scenes[0].Move = "spin" }, func(v *Video) { v.Scenes[0].AssetID = "x" },
		func(v *Video) { v.Scenes[0].Seconds = 90 }, func(v *Video) { v.MusicVolume = 101 }, func(v *Video) { v.Scenes = make([]Scene, 21) },
	} {
		x := v
		x.Scenes = append([]Scene{}, v.Scenes...)
		change(&x)
		read[any](b, b.as("ada", "PUT", "/api/advertising/videos/"+v.ID, x), 400)
	}
}

func TestReviews(t *testing.T) {
	b := newBench(t)
	a := b.upload("ada", "cup.png", testPNG(40, 40))
	path := "/api/advertising/library/" + a.ID
	x, y := 0.5, 0.25
	v := read[Review](b, b.as("ada", "PUT", path+"/review", ReviewInput{State: "asked", Note: "Before Friday"}), 200)
	if v.State != "asked" || v.By != "ada" || v.Note != "Before Friday" {
		t.Fatalf("%+v", v)
	}
	v = read[Review](b, b.as("ada", "POST", path+"/comments", Comment{X: &x, Y: &y, Text: "Bigger cup"}), 200)
	if len(v.Comments) != 1 || *v.Comments[0].X != 0.5 || !v.Comments[0].Mine {
		t.Fatalf("%+v", v)
	}
	one := path + "/comments/" + v.Comments[0].ID
	read[any](b, b.as("ada", "PATCH", one, map[string]any{"task": "nonsense"}), 400)
	v = read[Review](b, b.as("ada", "PATCH", one, map[string]any{"task": "ads-12", "done": true}), 200)
	if v.Comments[0].Task != "ADS-12" || v.Comments[0].DoneBy != "ada" {
		t.Fatalf("%+v", v)
	}
	big := 2.0
	read[any](b, b.as("ada", "POST", path+"/comments", Comment{X: &big, Y: &y, Text: "out"}), 400)
	read[any](b, b.as("ada", "POST", path+"/comments", Comment{X: &x, Text: "half"}), 400)
	read[any](b, b.as("ada", "PUT", path+"/review", ReviewInput{State: "fine"}), 400)
	// Someone else's comment can only be removed by a manager.
	b.sqlRun(`UPDATE advertising_comments SET who_id='someone'`)
	if v = read[Review](b, b.as("ada", "DELETE", one, nil), 200); len(v.Comments) != 0 {
		t.Fatalf("%+v", v)
	}
	read[any](b, b.as("ada", "DELETE", one, nil), 404)
}

func (b *bench) sqlRun(q string, args ...any) {
	b.t.Helper()
	if _, err := b.m.DB.Exec(context.Background(), q, args...); err != nil {
		b.t.Fatal(err)
	}
}

// inTenant asks as a member of a tenant.
func (b *bench) inTenant(id int64, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r = r.WithContext(tenant.With(platform.WithUser(r.Context(), platform.User{ID: benID, Username: "ben", Role: "viewer"}), tenant.ID(id)))
	mux := http.NewServeMux()
	b.m.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestClientView(t *testing.T) {
	d := newDesk(t)
	id := d.ids[Meta]
	path := "/api/advertising/accounts/" + id
	read[any](d.bench, d.as("ada", "PUT", path+"/client", ClientInput{TenantID: 7}), 400)
	d.m.ClientOf = func(_ context.Context, id int64) (string, bool) {
		return "Client " + string(rune('0'+id)), id == 7 || id == 8
	}
	d.m.Clients = func(context.Context) ([]Client, error) { return []Client{{7, "Client 7"}}, nil }
	if l := read[[]Client](d.bench, d.as("ada", "GET", "/api/advertising/clients", nil), 200); len(l) != 1 {
		t.Fatalf("%v", l)
	}
	d.clear()
	pic := d.upload("ada", "cup.png", testPNG(700, 700))
	d.ran(id, "a1", "Cup", 2, Figures{Spend: 5_000_000, Impressions: 100, Clicks: 10, Results: 2})
	d.ran(id, "a2", "Box", 40, Figures{Spend: 9_000_000, Impressions: 10, Clicks: 1})
	d.sql(`UPDATE advertising_ads SET asset_id=$1 WHERE external_id='a1'`, pic.ID)
	read[any](d.bench, d.as("ada", "PUT", path+"/client", ClientInput{TenantID: 1}), 404)
	a := read[Account](d.bench, d.as("ada", "PUT", path+"/client", ClientInput{TenantID: 7}), 200)
	if a.ClientID != 7 || a.Client != "Client 7" {
		t.Fatalf("%+v", a)
	}
	see := func(id int64) []ClientReport {
		w := d.inTenant(id, "/api/advertising/client")
		var out struct{ Accounts []ClientReport }
		if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || err != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out.Accounts
	}
	l := see(7)
	if len(l) != 1 || len(l[0].Periods) != 3 {
		t.Fatalf("%+v", l)
	}
	week, quarter := l[0].Periods[0], l[0].Periods[2]
	if len(week.Series) != 7 || len(week.Ads) != 1 || week.Ads[0].Name != "Cup" || week.Ads[0].Picture == "" || *week.Ads[0].CostPerResult != 2_500_000 || len(quarter.Ads) != 2 || len(quarter.Series) != 90 {
		t.Fatalf("%+v", l[0].Periods)
	}
	if len(see(8)) != 0 || len(see(1)) != 0 {
		t.Error("another tenant sees the account")
	}
	picture := func(id int64) int {
		return d.inTenant(id, "/api/advertising/client/pictures/"+week.Ads[0].Picture).Code
	}
	if picture(7) != 200 || picture(8) != 404 {
		t.Error("the preview is not the client's alone")
	}
	// Moved to another client, the first sees nothing any more.
	read[Account](d.bench, d.as("ada", "PUT", path+"/client", ClientInput{TenantID: 8}), 200)
	if len(see(7)) != 0 || picture(7) != 404 || len(see(8)) != 1 {
		t.Error("the account stayed with its old client")
	}
	read[Account](d.bench, d.as("ada", "PUT", path+"/client", ClientInput{}), 200)
	if len(see(8)) != 0 {
		t.Error("the account stayed with a client")
	}
}
