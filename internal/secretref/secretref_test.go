package secretref_test

import (
	"context"
	"strings"
	"testing"

	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/baotest"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"bao://secret/web/db#password": "bao://secret/web/db#password",
		" bao://secret/web/db ":        "bao://secret/web/db#value",
		"bao://kv/a/b/c/#user.name":    "bao://kv/a/b/c#user.name",
	} {
		r, err := secretref.Parse(in)
		if err != nil || r.String() != want {
			t.Errorf("%q: %v %v", in, r, err)
		}
	}
	for _, bad := range []string{"secret/web", "bao://", "bao://secret", "bao://secret/", "bao://se cret/x", "bao://secret/../x", "bao://secret/a#b c", "bao://secret/a b"} {
		if _, err := secretref.Parse(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if !secretref.Is("bao://x") || secretref.Is("$secret:x/y") {
		t.Error("Is")
	}
	if got := secretref.Collect("a", "bao://s/p#k", " bao://s/p#k", "bao://s/q"); len(got) != 2 {
		t.Errorf("collect %v", got)
	}
}

func TestClient(t *testing.T) {
	ctx := context.Background()
	bao := baotest.NewReady("root")
	defer bao.Close()
	bao.Put("secret/web/db", map[string]any{"password": "pw-123", "port": 5432})
	c, err := secretref.NewClient(secretref.Backend{ID: "b1", Name: "openbao", Address: bao.URL, Credential: "root"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, meta, err := c.Read(ctx, "secret", "web/db")
	if err != nil || meta.Version != 1 {
		t.Fatal(data, meta, err)
	}
	if v, ok := secretref.Value(data, "password"); !ok || v != "pw-123" {
		t.Fatal(v)
	}
	if v, _ := secretref.Value(data, "port"); v != "5432" {
		t.Fatal(v)
	}
	if keys := secretref.Keys(data); strings.Join(keys, ",") != "password,port" {
		t.Fatal(keys)
	}
	if _, _, err := c.Read(ctx, "secret", "web/none"); err == nil || !strings.Contains(err.Error(), "there is no secret secret/web/none") {
		t.Fatal(err)
	}
	names, err := c.List(ctx, "secret", "")
	if err != nil || strings.Join(names, ",") != "web/" {
		t.Fatal(names, err)
	}
	if names, _ = c.List(ctx, "secret", "nothing"); len(names) != 0 {
		t.Fatal(names)
	}
	if _, err := c.Create(ctx, "secret", "web/api", map[string]string{"value": "tok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(ctx, "secret", "web/api", map[string]string{"value": "other"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrote: %v", err)
	}
	// A bad token is refused, and the error never carries a value.
	bad, _ := secretref.NewClient(secretref.Backend{Name: "openbao", Address: bao.URL, Credential: "wrong"}, nil)
	if _, _, err := bad.Read(ctx, "secret", "web/db"); err == nil || !strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "pw-123") {
		t.Fatal(err)
	}
	// Sealed answers name the backend and where to unseal it.
	bao.Seal()
	_, _, err = c.Read(ctx, "secret", "web/db")
	if !secretref.Sealed(err) || !strings.Contains(err.Error(), "OpenBao (openbao) is sealed") {
		t.Fatal(err)
	}
	managed, _ := secretref.NewClient(secretref.Backend{Name: "openbao", Address: bao.URL, Credential: "root", Managed: "env/wmi-openbao"}, nil)
	if _, _, err = managed.Read(ctx, "secret", "web/db"); !strings.Contains(err.Error(), "Core add-ons › OpenBao") {
		t.Fatal(err)
	}
	// An unreachable server is a temporary failure.
	down, _ := secretref.NewClient(secretref.Backend{Name: "openbao", Address: "http://127.0.0.1:1", Credential: "root"}, nil)
	_, _, err = down.Read(ctx, "secret", "web/db")
	if err == nil || !strings.Contains(err.Error(), "could not reach") {
		t.Fatal(err)
	}
}

func TestPinned(t *testing.T) {
	if _, err := secretref.Pinned("not pem"); err == nil {
		t.Fatal("accepted a CA that is not PEM")
	}
	if c, err := secretref.Pinned(""); err != nil || c.CheckRedirect == nil {
		t.Fatal(err)
	}
}
