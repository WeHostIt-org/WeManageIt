package iac

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"wemanageit/internal/platform"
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

// TestConsumer: a run is given a referenced secret only when that was
// agreed for this commit, image, runner and these variables.
func TestConsumer(t *testing.T) {
	list := asked(t)
	base := func() loaded {
		return loaded{Run: Run{Commit: "c1"}, Tool: "tofu", Image: "tofu@sha256:1", ImageApproved: true,
			Project:     Project{ID: "p", Name: "network", WorkspaceID: "w", RepositoryID: "r", Path: "net", Variables: []Variable{{ID: "v", Name: "token", Kind: "terraform", Source: "reference", Reference: "bao://default/kv/app#token"}}},
			Environment: Environment{ID: "e", Name: "live", RunnerKind: "server", RunnerID: "s1", Network: "none"}}
	}
	prints := map[string]string{}
	for name, change := range map[string]func(*loaded){
		"same": func(*loaded) {}, "again": func(*loaded) {},
		"commit":  func(l *loaded) { l.Run.Commit = "c2" },
		"image":   func(l *loaded) { l.Image = "tofu@sha256:2" },
		"runner":  func(l *loaded) { l.Environment.RunnerID = "s2" },
		"network": func(l *loaded) { l.Environment.Network = "open" },
		"variable": func(l *loaded) {
			l.Project.Variables = append(l.Project.Variables, Variable{ID: "u", Name: "url", Kind: "terraform", Source: "value", Value: "https://b.example.com"})
		},
	} {
		l := base()
		change(&l)
		*list = nil
		_, _, _, err := (&Module{}).values(context.Background(), l, platform.User{ID: "u", Role: "admin"}, "", io.Discard)
		if err == nil || !strings.Contains(err.Error(), "not agreed") || len(*list) != 1 {
			t.Fatalf("%s: %v, asked %d times", name, err, len(*list))
		}
		c := (*list)[0]
		if c.Kind != "infrastructure" || c.ID != "e" || c.User.ID != "u" {
			t.Fatalf("%+v", c)
		}
		prints[name] = c.Print
	}
	for name, p := range prints {
		if (p == prints["same"]) != (name == "same" || name == "again") {
			t.Errorf("%s: the print is not what decides", name)
		}
	}
	// An untrusted plan gets nothing and asks for nothing.
	l := base()
	l.Run.Untrusted = true
	*list = nil
	if env, _, _, err := (&Module{}).values(context.Background(), l, platform.User{ID: "u", Role: "admin"}, "", io.Discard); err != nil || env["TF_VAR_token"] != "" || len(*list) != 0 {
		t.Fatal(err, len(*list))
	}
}
