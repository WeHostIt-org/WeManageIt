package advertising

import (
	"archive/zip"
	"bytes"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/flows/llm"
)

func (b *bench) brief() Brief {
	b.t.Helper()
	brand := read[Brand](b, b.as("ada", "POST", "/api/advertising/brands", map[string]any{"name": "Tidewell", "voice": "Plain", "never": []string{"cheap"}, "smallPrint": "Postage $4.50"}), 200)
	shot := b.upload("ada", "box.png", testPNG(300, 300))
	product := read[Product](b, b.as("ada", "POST", "/api/advertising/products", map[string]any{"name": "Decaf Box", "brandId": brand.ID, "pictures": []string{shot.ID}}), 200)
	profile := read[Profile](b, b.as("ada", "POST", "/api/advertising/profiles", map[string]any{"name": "Early Risers", "who": "Up before 7"}), 200)
	return Brief{BrandID: brand.ID, ProductID: product.ID, ProfileID: profile.ID, StyleID: "texture-shot", Offer: "First bag free", Message: "Fresh", Camera: "From above"}
}

func TestReadyStylesAndPrompts(t *testing.T) {
	if len(readyStyles) != 14 {
		t.Fatalf("%d styles", len(readyStyles))
	}
	for _, s := range readyStyles {
		if s.ID == "" || s.Name == "" || s.Prompt == "" || s.Category == "" || s.Why == "" {
			t.Errorf("style %+v", s)
		}
	}
	b := &brief{}
	for _, p := range readyPrompts() {
		text := fill(p.Text, b.words())
		for _, v := range variablesIn(text) {
			if v != "variation_count" && v != "blueprint_json" && v != "field_name" && v != "field_instruction" && v != "current_value" && v != "seconds" && v != "scenes" {
				t.Errorf("%s: nothing fills {%s}", p.Name, v)
			}
		}
	}
	// A value cannot bring in another variable.
	if got := fill("{offer}", map[string]string{"offer": "{brand_voice}", "brand_voice": "x"}); got != "{brand_voice}" {
		t.Errorf("filled twice: %s", got)
	}
}

func TestCopy(t *testing.T) {
	b := newBench(t)
	in := b.brief()
	var sent string
	f := &fakeAI{answer: func(c ai.HelperCall, p string) (string, error) {
		sent = p
		return `{"variations":[{"headline":"Decaf that tastes","body":"One\nTwo","cta":"Shop Now"},{"headline":"Not cheap","body":"x","cta":"Go"},{"headline":"","body":"no headline","cta":""}]}`, nil
	}}
	b.m.AI = f
	l := read[CopyList](b, b.as("ada", "POST", "/api/advertising/create/copy", CopyInput{Brief: in, Count: 3}), 200)
	if len(l.Copies) != 2 || l.Copies[0].Button != "Shop Now" || !strings.Contains(l.Copies[0].Body, "\n") || len(l.Copies[1].Banned) != 1 {
		t.Fatalf("copies %+v", l.Copies)
	}
	for _, want := range []string{"Write 3 ", "Decaf Box", "Up before 7", "First bag free", "Postage $4.50", "cheap"} {
		if !strings.Contains(sent, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	own := read[Prompt](b, b.as("ada", "POST", "/api/advertising/prompts", map[string]any{"name": "Short", "use": "copy", "text": "Sell {product_name}. {nothing}"}), 200)
	if len(own.Variables) != 2 {
		t.Errorf("variables %v", own.Variables)
	}
	in.PromptID = own.ID
	read[CopyList](b, b.as("ada", "POST", "/api/advertising/create/copy", CopyInput{Brief: in, Count: 1}), 200)
	if sent != "Sell Decaf Box. {nothing}" {
		t.Errorf("own prompt: %q", sent)
	}
	f.answer = func(_ ai.HelperCall, p string) (string, error) { return "\"Wake up to decaf\"", nil }
	x := read[FieldText](b, b.as("ada", "POST", "/api/advertising/create/field", FieldInput{Brief: in, Field: "headline", Value: "Old"}), 200)
	if x.Value != "Wake up to decaf" {
		t.Errorf("field %q", x.Value)
	}
	f.answer = func(ai.HelperCall, string) (string, error) {
		return `{"styles":[{"name":"Paper Cut","prompt":"paper","category":"Disruption","bestFor":["Food"]},{"name":"No prompt"}]}`, nil
	}
	if s := read[[]Style](b, b.as("ada", "POST", "/api/advertising/create/styles", StyleIdea{Idea: "paper"}), 200); len(s) != 1 || s[0].Name != "Paper Cut" {
		t.Errorf("styles %+v", s)
	}
	c := read[Catalog](b, b.as("ada", "GET", "/api/advertising/create/catalog", nil), 200)
	if len(c.Styles) != 14 || len(c.Prompts) != 5 || len(c.Makers) != 1 {
		t.Errorf("catalog %d %d %d", len(c.Styles), len(c.Prompts), len(c.Makers))
	}
}

func TestDraw(t *testing.T) {
	b := newBench(t)
	in := b.brief()
	f := &fakeAI{answer: func(ai.HelperCall, string) (string, error) {
		return `{"variations":[{"headline":"One","body":"a","cta":"Go"},{"headline":"Two","body":"b","cta":"Go"}]}`, nil
	}}
	b.m.AI = f
	ask := DrawInput{Brief: in, Count: 2, Shapes: []string{"square", "feed"}, Provider: "ai_gemini", Model: "gemini-image", UsePictures: true}
	d := read[Drawing](b, b.as("ada", "POST", "/api/advertising/create/runs", ask), 200)
	if d.State != "running" || d.Total != 4 || len(d.Bundles) != 2 {
		t.Fatalf("started %+v", d)
	}
	b.m.going.Wait()
	d = read[Drawing](b, b.as("ada", "GET", "/api/advertising/create/runs/"+d.ID, nil), 200)
	if d.State != "done" || d.Made != 4 || len(d.Bundles[0].Assets) != 2 || d.Bundles[1].Assets[0].Headline != "Two" {
		t.Fatalf("done %+v", d)
	}
	feed := d.Bundles[0].Assets[1]
	if feed.SizeName != "feed" || feed.Width != 819 || feed.Height != 1024 || feed.Source != "made" {
		t.Errorf("a square answer was not cut to 4:5: %dx%d", feed.Width, feed.Height)
	}
	call := f.drawn[1]
	if call.Request.Aspect != "4:5" || len(call.Request.Pictures) != 1 || !strings.Contains(call.Request.Prompt, "From above") || !strings.Contains(call.Request.Prompt, "macro") || !strings.Contains(call.Request.Prompt, "#3b82f6") {
		t.Errorf("asked for %+v", call.Request)
	}
	if l := read[Library](b, b.as("ada", "GET", "/api/advertising/library?source=made", nil), 200); l.Total != 2 || len(l.Bundles[0].Assets) != 2 {
		t.Errorf("sizes are not joined: %+v", l.Total)
	}

	// What was made stays when a later one fails, and a refusal by policy
	// ends the run instead of paying for more tries.
	n := 0
	f.draw = func(ai.DrawCall) ([]llm.Image, error) {
		if n++; n == 2 {
			return nil, errors.New("blocked by the provider")
		}
		return []llm.Image{{Data: testPNG(64, 64), MIME: "image/png"}}, nil
	}
	ask.Copies, ask.Shapes, ask.Count = []Copy{{Headline: "Mine"}}, []string{"square"}, 3
	d = read[Drawing](b, b.as("ada", "POST", "/api/advertising/create/runs", ask), 200)
	b.m.going.Wait()
	d = read[Drawing](b, b.as("ada", "GET", "/api/advertising/create/runs/"+d.ID, nil), 200)
	if d.State != "done" || d.Made != 2 || d.Failed != 1 || !strings.Contains(d.Message, "blocked") {
		t.Errorf("part failed: %+v", d)
	}
	n = 0
	f.draw = func(ai.DrawCall) ([]llm.Image, error) { n++; return nil, denied("the monthly limit is used") }
	d = read[Drawing](b, b.as("ada", "POST", "/api/advertising/create/runs", ask), 200)
	b.m.going.Wait()
	d = read[Drawing](b, b.as("ada", "GET", "/api/advertising/create/runs/"+d.ID, nil), 200)
	if d.State != "failed" || n != 1 {
		t.Errorf("a refusal was tried %d times: %+v", n, d)
	}

	// A stop is heard before the next picture.
	hold, go_ := make(chan bool), make(chan bool)
	f.draw = func(ai.DrawCall) ([]llm.Image, error) {
		hold <- true
		<-go_
		return []llm.Image{{Data: testPNG(64, 64), MIME: "image/png"}}, nil
	}
	d = read[Drawing](b, b.as("ada", "POST", "/api/advertising/create/runs", ask), 200)
	<-hold
	d = read[Drawing](b, b.as("ada", "POST", "/api/advertising/create/runs/"+d.ID+"/stop", nil), 200)
	go_ <- true
	b.m.going.Wait()
	d = read[Drawing](b, b.as("ada", "GET", "/api/advertising/create/runs/"+d.ID, nil), 200)
	if d.State != "stopped" || d.Made != 1 {
		t.Errorf("stopped %+v", d)
	}
	// A run whose Core went away reads as failed.
	b.sqlRun(`UPDATE advertising_drawings SET state='running',beat_at=$2 WHERE id=$1`, d.ID, b.m.now().Add(-drawAfter-time.Minute))
	if d = read[Drawing](b, b.as("ada", "GET", "/api/advertising/create/runs/"+d.ID, nil), 200); d.State != "failed" || d.Message == "" {
		t.Errorf("lost %+v", d)
	}
	for name, change := range map[string]func(*DrawInput){"11 versions": func(x *DrawInput) { x.Count = 11; x.Copies = nil }, "a size": func(x *DrawInput) { x.Shapes = []string{"round"} },
		"no model": func(x *DrawInput) { x.Model = "" }, "no brand": func(x *DrawInput) { x.BrandID = "" }} {
		x := ask
		if change(&x); b.as("ada", "POST", "/api/advertising/create/runs", x).Code != 400 {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestRemixAndZip(t *testing.T) {
	b := newBench(t)
	in := b.brief()
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	for name, data := range map[string][]byte{"ads/one.png": testPNG(50, 50), "../../two.png": testPNG(60, 60), "readme.txt": []byte("hello"), "__MACOSX/x.png": testPNG(5, 5)} {
		w, _ := zw.Create(name)
		_, _ = w.Write(data)
	}
	zw.Close()
	got := read[ZipResult](b, b.as("ada", "POST", "/api/advertising/library/uploads/zip?category=Coffee", z.Bytes()), 200)
	if len(got.Assets) != 2 || len(got.Skipped) != 1 || !got.Assets[0].Winner || got.Assets[0].Category != "Coffee" || strings.Contains(got.Assets[0].Name, "/") {
		t.Fatalf("zip %+v", got)
	}
	if w := b.as("ada", "POST", "/api/advertising/library/uploads/zip", []byte("no zip")); w.Code != 415 {
		t.Errorf("not a zip: %d", w.Code)
	}
	var sent string
	b.m.AI = &fakeAI{answer: func(c ai.HelperCall, p string) (string, error) {
		sent = p
		if len(c.Files) == 1 {
			return `{"layout_framework":"Two halves","narrative_arc":"a, b","text_hierarchy":"big top","psychological_triggers":["Contrast"],"visual_style_guide":"plain"}`, nil
		}
		return `{"headline_remix":"Decaf, not dull","visual_description":"Split","body_copy":"Washed with water","cta_button":"Shop Now","image_generation_prompt":"Split picture"}`, nil
	}}
	in.WinnerID = got.Assets[0].ID
	if w := b.as("ada", "POST", "/api/advertising/create/remix", RemixInput{Brief: in}); w.Code != 400 {
		t.Errorf("rebuilt before it was read: %d", w.Code)
	}
	x := read[Blueprint](b, b.as("ada", "POST", "/api/advertising/library/"+in.WinnerID+"/structure", nil), 200)
	if x.Layout != "Two halves" || x.Triggers[0] != "Contrast" {
		t.Fatalf("structure %+v", x)
	}
	x.Layout = "Two halves, ours left"
	c := read[Concept](b, b.as("ada", "POST", "/api/advertising/create/remix", RemixInput{Brief: in, Blueprint: &x}), 200)
	if c.Headline != "Decaf, not dull" || c.Prompt != "Split picture" || !strings.Contains(sent, "ours left") {
		t.Errorf("concept %+v", c)
	}
}

func TestShaped(t *testing.T) {
	for _, x := range [][4]int{{100, 100, 100, 100}, {150, 100, 100, 100}, {100, 178, 1080, 1920}} {
		b, _ := shaped(testPNG(x[0], x[1]), "image/png", x[2], x[3])
		c, _, _ := image.DecodeConfig(bytes.NewReader(b))
		if r := c.Width * x[3] * 100 / (c.Height * x[2]); r < 97 || r > 103 {
			t.Errorf("%v became %dx%d", x, c.Width, c.Height)
		}
	}
}
