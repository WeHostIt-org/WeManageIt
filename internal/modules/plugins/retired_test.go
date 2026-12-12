package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

func TestRetirement(t *testing.T) {
	entry := func(id, retired, note string) pluginkit.Entry {
		return pluginkit.Entry{Manifest: pluginkit.Manifest{ID: id}, Retired: retired, RetiredNote: note}
	}
	list := []pluginkit.Entry{entry("a", "", ""), entry("b", "  ", "ignored"), entry("c", "Built into Core", "Use the built-in page.")}
	for id, want := range map[string][2]string{"a": {}, "b": {}, "c": {"Built into Core", "Use the built-in page."}, "d": {}} {
		if r, n := retirement(list, id); r != want[0] || n != want[1] {
			t.Errorf("%s: got %q %q, want %q", id, r, n, want)
		}
	}
	long := strings.Repeat("x", 500)
	if r, n := retirement([]pluginkit.Entry{entry("c", long, long)}, "c"); len([]rune(r)) != maxRetired || len([]rune(n)) != maxRetiredNote || !strings.HasSuffix(r, "…") {
		t.Errorf("a catalog's text is capped: %d %d", len([]rune(r)), len([]rune(n)))
	}

	// A retired plugin is listed only while it is installed.
	offers := []Offer{{Manifest: pluginkit.Manifest{ID: "a"}}, {Manifest: pluginkit.Manifest{ID: "c"}, Retired: "Built into Core"}}
	if got := listedOffers(offers, nil); len(got) != 1 || got[0].Manifest.ID != "a" {
		t.Errorf("not installed: %+v", got)
	}
	if got := listedOffers(offers, []Installed{{ID: "c"}}); len(got) != 2 {
		t.Errorf("installed: %+v", got)
	}
}

// A catalog can retire a plugin: it is not offered for new installs (410)
// nor listed on the Marketplace, but an installation keeps it listed, with
// the reason, and can still update it.
func TestRetiredPlugin(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	b := helloBundle(t, "1.0.0", "export const ping = () => ({});")
	packed, _ := b.Pack()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	index, _ := json.Marshal(pluginkit.Index{Name: "Example", Channel: "v3", Serial: 1, Expires: later, Plugins: []pluginkit.Entry{{
		Manifest: *b.Manifest, Bundle: "hello.wmip", SHA256: pluginkit.SHA256(packed), Size: len(packed),
		Retired: "Built into Core", RetiredNote: "Use the built-in page, then uninstall this plugin.",
	}}})
	sig, _ := pluginkit.Sign(index, priv)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Write(index)
		case "/index.json.sig":
			io.WriteString(w, sig)
		case "/hello.wmip":
			w.Write(packed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: "Example", URL: srv.URL + "/index.json", PublicKey: pub}, nil)
	if w.Code != 200 {
		t.Fatalf("add catalog: %d %s", w.Code, w.Body)
	}
	offers, _, _, err := m.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].Retired != "Built into Core" || !strings.Contains(offers[0].RetiredNote, "uninstall") {
		t.Fatalf("offers: %+v %v", offers, err)
	}
	offer := offers[0]
	market := func() Market {
		w := serve(t, m.marketplace, "GET", "/", nil, nil)
		var out Market
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("marketplace: %d %s", w.Code, w.Body)
		}
		return out
	}
	// The official catalog may be listed too; only this plugin matters.
	hello := func(x Market) []Offer {
		var out []Offer
		for _, o := range x.Offers {
			if o.Manifest.ID == offer.Manifest.ID {
				out = append(out, o)
			}
		}
		return out
	}
	if got := hello(market()); len(got) != 0 {
		t.Fatalf("a retired plugin that is not installed is not listed: %+v", got)
	}
	in := InstallInput{Source: offer.Source, ID: offer.Manifest.ID, Version: "1.0.0", Digest: offer.Digest}
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 410 || !strings.Contains(w.Body.String(), "retired") {
		t.Fatalf("installing a retired plugin anew: %d %s", w.Code, w.Body)
	}

	// An installation made before it was retired keeps working.
	raw, _ := json.Marshal(installPayload{InstallInput: in, Tier: offer.Tier, SourceName: offer.SourceName, Bundle: srv.URL + "/hello.wmip", SHA256: offer.entry.SHA256, Actor: "admin"})
	var out bytes.Buffer
	if err := m.runInstall(ctx, raw, &out); err != nil {
		t.Fatalf("install: %v\n%s", err, out.String())
	}
	got := hello(market())
	if len(got) != 1 || got[0].Retired != "Built into Core" || got[0].RetiredNote == "" {
		t.Fatalf("an installed retired plugin is listed with its reason: %+v", got)
	}
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 202 {
		t.Fatalf("an installed retired plugin can still be updated: %d %s", w.Code, w.Body)
	}
}
