package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sharedvalues"
)

// asked refuses every handover and notes what it was asked.
func asked(t *testing.T) *[]sharedvalues.Consumer {
	list := &[]sharedvalues.Consumer{}
	sharedvalues.SetHandover(func(_ context.Context, c sharedvalues.Consumer, _ []string) error {
		*list = append(*list, c)
		return errors.New("not agreed")
	})
	t.Cleanup(func() { sharedvalues.SetHandover(nil) })
	return list
}

// TestConsumer: a plugin's connection is given a shared value only when that
// was agreed for this version and these settings.
func TestConsumer(t *testing.T) {
	list := asked(t)
	m := &Module{}
	m.Host.SharedValue = func(ctx context.Context, name string) (string, error) { return "", sharedvalues.Handover(ctx, name) }
	manifest := pluginkit.Manifest{ID: "dev.example.panel", Name: "Panel", Version: "1.0.0"}
	manifest.Connection.Fields = []pluginkit.Field{{ID: "url", Label: "Address", Type: "url"}, {ID: "own", Label: "Own", Type: "secret"}, {ID: "token", Label: "Token", Type: "sharedValue"}}
	run := func(version, url, own string) string {
		t.Helper()
		*list = nil
		manifest.Version = version
		values := map[string]string{"url": url, "own": own, "token": "PANEL_TOKEN"}
		if _, _, err := m.connectionInput(context.Background(), &manifest, values, t.TempDir()); err == nil || !strings.Contains(err.Error(), "not agreed") {
			t.Fatal("a handler", err)
		}
		if _, err := m.resolved(context.Background(), &egressFor{Plugin: &Installed{Manifest: manifest}, Values: values}); err == nil || !strings.Contains(err.Error(), "not agreed") {
			t.Fatal("a request Core signs", err)
		}
		if len(*list) != 2 || (*list)[0].Kind != "plugin" || (*list)[0].Print != (*list)[1].Print {
			t.Fatalf("%+v", *list)
		}
		return (*list)[0].Print
	}
	first := run("1.0.0", "https://a.example.com", "x")
	if run("1.0.0", "https://a.example.com", "y") != first {
		t.Error("another own secret asks again")
	}
	if run("1.0.1", "https://a.example.com", "x") == first || run("1.0.0", "https://b.example.com", "x") == first {
		t.Error("another version or address does not ask again")
	}
	manifest.From("other code")
	if run("1.0.0", "https://a.example.com", "x") == first {
		t.Error("other code of the same version does not ask again")
	}
}

// TestBusy: a plugin that is at work for a rotation is neither updated nor
// removed.
func TestBusy(t *testing.T) {
	m, _ := testModule(t)
	p := installBundle(t, m, helloBundle(t, "1.0.0", "export const ping = async () => 1;"))
	busy := true
	m.Busy = func(_ context.Context, _ pgx.Tx, plugin string) error {
		if busy && plugin == p.ID {
			return errors.New("The plugin is rotating the secret API_TOKEN")
		}
		return nil
	}
	packed, err := helloBundle(t, "1.1.0", "export const ping = async () => 2;").Pack()
	if err != nil {
		t.Fatal(err)
	}
	w := serve(t, m.upload, "POST", "/", packed, nil)
	var up Upload
	if err = json.Unmarshal(w.Body.Bytes(), &up); err != nil || w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	raw, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
	if err = m.runInstall(context.Background(), raw, io.Discard); err == nil || !strings.Contains(err.Error(), "API_TOKEN") {
		t.Fatal("updated", err)
	}
	if w = serve(t, m.uninstall, "DELETE", "/", nil, map[string]string{"id": p.ID}); w.Code != http.StatusConflict {
		t.Fatalf("uninstall: %d %s", w.Code, w.Body)
	}
	if now, _, err := m.Plugin(context.Background(), p.ID); err != nil || now.Version != "1.0.0" {
		t.Fatal(now.Version, err)
	}
	busy = false
	if err = m.runInstall(context.Background(), raw, io.Discard); err != nil {
		t.Fatal(err)
	}
	if now, _, err := m.Plugin(context.Background(), p.ID); err != nil || now.Version != "1.1.0" {
		t.Fatal(now.Version, err)
	}
}
