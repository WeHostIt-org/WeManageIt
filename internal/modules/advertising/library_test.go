package advertising

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// fakeAI stands in for the AI area.
type fakeAI struct {
	mu    sync.Mutex
	asked []ai.HelperCall
	drawn []ai.DrawCall
	// answer gives a helper's text.
	answer func(c ai.HelperCall, prompt string) (string, error)
	// draw gives pictures; without it a plain square one is made.
	draw func(c ai.DrawCall) ([]llm.Image, error)
}

func (f *fakeAI) Help(_ context.Context, c ai.HelperCall) (ai.HelperResult, error) {
	f.mu.Lock()
	f.asked = append(f.asked, c)
	f.mu.Unlock()
	s, err := f.answer(c, c.Prompt(false))
	return ai.HelperResult{Text: s, Provider: "Test", Model: "test-1"}, err
}

func (f *fakeAI) Draw(_ context.Context, c ai.DrawCall) ([]llm.Image, error) {
	f.mu.Lock()
	f.drawn = append(f.drawn, c)
	f.mu.Unlock()
	if f.draw != nil {
		return f.draw(c)
	}
	return []llm.Image{{Data: testPNG(1024, 1024), MIME: "image/png"}}, nil
}

func (f *fakeAI) Speak(_ context.Context, c ai.SpeakCall) (llm.Image, error) {
	return llm.Image{Data: []byte("RIFF\x24\x00\x00\x00WAVEfmt " + c.Request.Text), MIME: "audio/wav"}, nil
}

func (f *fakeAI) Speakers(context.Context, platform.User) []ai.Speaker {
	return []ai.Speaker{{Provider: "ai_gemini", Title: "Gemini", Usable: true, Models: []string{"tts"}, Voices: []string{"Kore"}}}
}

func (f *fakeAI) ImageMakers(context.Context, platform.User) []ai.ImageMaker {
	cost := int64(40_000)
	return []ai.ImageMaker{{Provider: "ai_gemini", Title: "Gemini", Usable: true, Starts: true, Models: []ai.ImageModel{{Model: "gemini-image", Micros: &cost}}}}
}

func testPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func (b *bench) upload(who, name string, data []byte) Asset {
	b.t.Helper()
	return read[Asset](b, b.as(who, "POST", "/api/advertising/library/uploads?name="+name, data), 200)
}

// creator lets ben make ads: on an account he was given.
func (b *bench) level(level string) string {
	b.t.Helper()
	b.appFor(Meta)
	id := b.useAccounts(b.connect(Meta), "Shop EU")[0]
	read[Access](b, b.as("ada", "PUT", "/api/advertising/accounts/"+id+"/access", AccessInput{[]Grant{{Kind: "user", ID: benID, Level: level}}}), 200)
	return id
}

func TestBrands(t *testing.T) {
	b := newBench(t)
	if w := b.as("ben", "GET", "/api/advertising/brands", nil); w.Code != 403 {
		t.Fatalf("someone without access reads brands: %d", w.Code)
	}
	b.level("creator")
	brand := read[Brand](b, b.as("ben", "POST", "/api/advertising/brands", map[string]any{"name": " Tidewell  Coffee ", "main": "#12506B", "never": []string{"best ever", "Best Ever", ""}}), 200)
	if brand.Name != "Tidewell Coffee" || brand.Main != "#12506b" || brand.Accent == "" || len(brand.Never) != 1 || brand.Revision != 1 || brand.CreatedBy != "ben" {
		t.Fatalf("brand %+v", brand)
	}
	if got := brand.neverIn("The BEST EVER coffee"); len(got) != 1 {
		t.Error("a banned word was missed")
	}
	if got := brand.neverIn("The best everyday coffee"); len(got) != 0 {
		t.Error("part of a word was taken for a banned one")
	}
	if w := b.as("ben", "POST", "/api/advertising/brands", map[string]any{"name": "X", "main": "blue"}); w.Code != 400 {
		t.Fatalf("a color that is none: %d", w.Code)
	}
	logo := b.upload("ben", "logo.png", testPNG(20, 20))
	brand.Logo, brand.Voice = logo.ID, "Plain and warm"
	saved := read[Brand](b, b.as("ben", "PUT", "/api/advertising/brands/"+brand.ID, brand), 200)
	if saved.Revision != 2 || saved.Logo != logo.ID {
		t.Fatalf("saved %+v", saved)
	}
	if w := b.as("ben", "PUT", "/api/advertising/brands/"+brand.ID, brand); w.Code != 409 {
		t.Fatalf("a save over someone else's: %d", w.Code)
	}
	product := read[Product](b, b.as("ben", "POST", "/api/advertising/products", map[string]any{"name": "Decaf Box", "brandId": brand.ID, "link": "https://tidewell.example/decaf", "pictures": []string{logo.ID}}), 200)
	for _, x := range []map[string]any{{"name": "No brand"}, {"name": "Link", "brandId": brand.ID, "link": "javascript:alert(1)"}, {"name": "Picture", "brandId": brand.ID, "pictures": []string{platform.ID()}}} {
		if w := b.as("ben", "POST", "/api/advertising/products", x); w.Code != 400 {
			t.Errorf("%v: %d", x, w.Code)
		}
	}
	other := read[Brand](b, b.as("ben", "POST", "/api/advertising/brands", map[string]any{"name": "Harbor Teas"}), 200)
	read[Profile](b, b.as("ben", "POST", "/api/advertising/profiles", map[string]any{"name": "Early Risers", "who": "30 to 55", "brands": []string{brand.ID, other.ID}}), 200)
	read[Profile](b, b.as("ben", "POST", "/api/advertising/profiles", map[string]any{"name": "Gift Buyers", "brands": []string{brand.ID}}), 200)

	// A picture in use stays; a brand takes its products and profiles.
	read[map[string]bool](b, b.as("ben", "POST", "/api/advertising/library/archive", AssetChoice{[]string{logo.ID}, true}), 200)
	if w := b.as("ben", "DELETE", "/api/advertising/library/"+logo.ID, nil); w.Code != 409 {
		t.Fatalf("a picture in use was deleted: %d", w.Code)
	}
	read[map[string]bool](b, b.as("ben", "DELETE", "/api/advertising/brands/"+brand.ID, nil), 200)
	if list := read[[]Product](b, b.as("ben", "GET", "/api/advertising/products", nil), 200); len(list) != 0 {
		t.Errorf("product %s outlived its brand", product.ID)
	}
	left := read[[]Profile](b, b.as("ben", "GET", "/api/advertising/profiles", nil), 200)
	if len(left) != 1 || len(left[0].Brands) != 1 || left[0].Brands[0] != other.ID {
		t.Errorf("profiles left: %+v", left)
	}
	read[map[string]bool](b, b.as("ben", "DELETE", "/api/advertising/library/"+logo.ID, nil), 200)
	var files int
	if b.db.QueryRow(context.Background(), `SELECT count(*) FROM advertising_file_parts`).Scan(&files); files != 0 {
		t.Errorf("%d parts of a deleted file stay", files)
	}
}

func TestLibrary(t *testing.T) {
	b := newBench(t)
	b.level("creator")
	big := testPNG(1500, 900)
	a := b.upload("ben", "summer.png", big)
	if a.Name != "summer" || a.Kind != "image" || a.Width != 1500 || a.Height != 900 || a.MadeBy != "ben" || a.Details.Talent != "unknown" {
		t.Fatalf("asset %+v", a)
	}
	get := func(query string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/advertising/library/"+a.ID+"/file"+query, nil)
		if len(header) > 0 {
			r.Header.Set("Range", header[0])
		}
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: benID, Username: "ben"}))
		mux := http.NewServeMux()
		b.m.Register(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := get(""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), big) || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("file: %d %v", w.Code, w.Header())
	}
	// By its edges, not its bytes: how small a PNG gets differs between Go versions.
	w := get("?size=small")
	if c, kind, err := image.DecodeConfig(w.Body); err != nil || kind != "jpeg" || c.Width != smallEdge || c.Height >= 900 {
		t.Errorf("small copy: %+v %s %v %v", c, kind, err, w.Header())
	}
	video := append([]byte("\x00\x00\x00\x18ftypmp42"), bytes.Repeat([]byte("0123456789"), 250_000)...)
	v := b.upload("ben", "clip.mp4", video)
	a = v
	if w := get("", "bytes=1048570-1048589"); w.Code != 206 || !bytes.Equal(w.Body.Bytes(), video[1048570:1048590]) {
		t.Errorf("a range across two parts: %d %q", w.Code, w.Body)
	}
	for name, data := range map[string][]byte{"page.png": []byte("<html><script>1</script></html>"), "empty.png": {}, "broken.png": []byte("\x89PNG\r\n\x1a\nnothing more")} {
		if w := b.as("ben", "POST", "/api/advertising/library/uploads?name="+name, data); w.Code != 415 && w.Code != 400 {
			t.Errorf("%s was accepted: %d", name, w.Code)
		}
	}

	// Changes keep a history, need the current revision, and are the
	// maker's or an admin's.
	hers := b.upload("ada", "hers.png", testPNG(40, 40))
	if w := b.as("ben", "PATCH", "/api/advertising/library/"+hers.ID, map[string]any{"revision": 1, "name": "Mine"}); w.Code != 403 {
		t.Errorf("a creator changed another's picture: %d", w.Code)
	}
	c := read[Asset](b, b.as("ada", "PATCH", "/api/advertising/library/"+v.ID, map[string]any{"revision": 1, "name": "Launch", "winner": true, "category": "Video", "tags": map[string]string{"Hook": "question"}}), 200)
	if c.Revision != 2 || !c.Winner || c.Tags["hook"] != "question" {
		t.Fatalf("changed %+v", c)
	}
	if w := b.as("ada", "PATCH", "/api/advertising/library/"+v.ID, map[string]any{"revision": 1, "name": "Again"}); w.Code != 409 {
		t.Errorf("an old revision: %d", w.Code)
	}
	many := map[string]string{}
	for i := range 33 {
		many["tag"+string(rune('a'+i%26))+string(rune('a'+i/26))] = "x"
	}
	if w := b.as("ada", "PATCH", "/api/advertising/library/"+v.ID, map[string]any{"revision": 2, "tags": many}); w.Code != 400 {
		t.Errorf("33 tags: %d", w.Code)
	}
	h := read[[]AssetEvent](b, b.as("ben", "GET", "/api/advertising/library/"+v.ID+"/history", nil), 200)
	if len(h) != 2 || h[0].Who != "ada" || h[0].Change["name"] != "Launch" {
		t.Errorf("history %+v", h)
	}

	find := func(query string) Library {
		return read[Library](b, b.as("ben", "GET", "/api/advertising/library?"+query, nil), 200)
	}
	for query, want := range map[string]int{"": 3, "kind=video": 1, "winner=true": 1, "maker=ada": 1, "tag=hook:question": 1, "tag=hook:claim": 0, "tag=hook": 1, "q=LAUNCH": 1, "source=made": 0, "archived=true": 0, "limit=1": 3} {
		if got := find(query); got.Total != want {
			t.Errorf("%q found %d, want %d", query, got.Total, want)
		}
	}
	if got := find("ids=" + v.ID + "," + hers.ID); got.Total != 2 {
		t.Errorf("two chosen files found %d", got.Total)
	}
	l := find("maker=ada")
	if l.Bundles[0].Assets[0].MayEdit || len(l.Makers) != 2 || l.Tags[0] != "hook:question" || l.UsedBytes == 0 {
		t.Errorf("library %+v", l)
	}

	// CSV never starts a cell with a formula.
	read[Asset](b, b.as("ada", "PATCH", "/api/advertising/library/"+hers.ID, map[string]any{"revision": 1, "headline": "=HYPERLINK(1)"}), 200)
	if w := b.as("ben", "GET", "/api/advertising/library/export?ids="+hers.ID, nil); !strings.Contains(w.Body.String(), "'=HYPERLINK") || !strings.Contains(w.Body.String(), "https://wmi.example.com/api/advertising/library/") {
		t.Errorf("csv: %s", w.Body)
	}
	read[Settings](b, b.as("ada", "PUT", "/api/advertising/settings", map[string]any{"revision": 0, "storageMb": 10}), 200)
	if w := b.as("ada", "POST", "/api/advertising/library/uploads?name=x.mp4", append(video, make([]byte, 9<<20)...)); w.Code != 413 {
		t.Errorf("past the library's limit: %d %s", w.Code, w.Body)
	}
	if w := b.as("ben", "PUT", "/api/advertising/settings", map[string]any{"revision": 1, "storageMb": 100}); w.Code != 403 {
		t.Errorf("ben changed the settings: %d", w.Code)
	}
}

func TestAnalyze(t *testing.T) {
	b := newBench(t)
	f := &fakeAI{answer: func(c ai.HelperCall, _ string) (string, error) {
		return "Sure:\n```json\n{\"talent\":\"alien\",\"background\":\"\",\"lighting\":\"soft\",\"angle\":\"freshness\",\"gender\":\"female\"}\n```", nil
	}}
	b.m.AI = f
	a := b.upload("ada", "one.png", testPNG(2000, 500))
	a = read[Asset](b, b.as("ada", "POST", "/api/advertising/library/"+a.ID+"/analyze", nil), 200)
	if a.Analysis != "ready" || a.Details.Talent != "unknown" || a.Details.Background != "unknown" || a.Details.Lighting != "soft" || a.Details.Gender != "" || a.AnalysisModel != "test-1" {
		t.Fatalf("details %+v", a)
	}
	if x := f.asked[0]; len(x.Files) != 1 || x.Files[0].MIME != "image/jpeg" || x.Feature != "advertising.details" {
		t.Errorf("asked %+v", x.Feature)
	}
	f.answer = func(ai.HelperCall, string) (string, error) { return "I cannot", nil }
	if w := b.as("ada", "POST", "/api/advertising/library/"+a.ID+"/analyze", nil); w.Code != 502 {
		t.Fatalf("an answer that is no JSON: %d", w.Code)
	}
	a = read[Asset](b, b.as("ada", "GET", "/api/advertising/library/"+a.ID, nil), 200)
	if a.Analysis != "failed" || a.AnalysisError == "" || a.Details.Lighting != "soft" {
		t.Errorf("a failure loses nothing: %+v", a)
	}
	b.m.AI = nil
	if w := b.as("ada", "POST", "/api/advertising/library/"+a.ID+"/analyze", nil); w.Code != 503 {
		t.Errorf("without AI: %d", w.Code)
	}
}
