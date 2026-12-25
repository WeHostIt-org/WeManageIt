package stacks

import (
	"context"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/sharedvalues"
)

// TestReferences: a Stack's env file and commands name secrets as its
// bindings do, and are checked like them.
func TestReferences(t *testing.T) {
	const ref = "bao://default/kv/app#token"
	c := Configuration{EnvFile: "A=1\nTOKEN=\"" + ref + "\"\n", Commands: map[string]StackCommand{"migrate": {Env: map[string]string{"T": ref, "PLAIN": "x"}}}}
	c.Bindings = map[string]string{"DB": "DB_PASSWORD"}
	got := c.References()
	if len(got) != 3 || got["DB"] != "DB_PASSWORD" || got["env TOKEN"] != ref || got["command migrate T"] != ref {
		t.Fatal(got)
	}
	n := 0
	sharedvalues.SetHandover(func(context.Context, sharedvalues.Consumer, []string) error { n++; return errors.New("not agreed") })
	t.Cleanup(func() { sharedvalues.SetHandover(nil) })
	ctx := sharedvalues.WithConsumer(context.Background(), sharedvalues.Consumer{Kind: "gitops"})
	c.Bindings = nil
	if _, err := (&Module{}).resolve(ctx, c); err == nil || err.Error() != "not agreed" {
		t.Fatal(err)
	}
	if _, err := (&Module{}).resolveCommandEnv(ctx, c.Commands["migrate"]); err == nil || err.Error() != "not agreed" || n != 2 {
		t.Fatal(err, n)
	}
}

// TestStackConsumer: what decides where a Stack's values go is its print,
// so an agreement ends with any change of it, however it was made.
func TestStackConsumer(t *testing.T) {
	ctx := context.Background()
	url, branch := "https://git.example.com/shop.git", "main"
	m := &Module{GitPlace: func(_ context.Context, g GitSource) (string, string, error) {
		if g.RepositoryID == "gone" {
			return "", "", errors.New("the repository was deleted")
		}
		return url + g.RepositoryID, branch, nil
	}}
	of := func(s Stack) sharedvalues.Consumer {
		t.Helper()
		c, err := m.Consumer(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	base := func() Stack {
		return Stack{ID: "1", EnvironmentID: "s1", Name: "shop", Definition: "services: {}", SavedBy: "dana", Configuration: Configuration{Bindings: map[string]string{"T": "LIVE_TOKEN"}}}
	}
	first := of(base())
	if first.Kind != "stack" || first.ID != "1" || first.Name != "shop" || first.Note != "" || len(first.Editors) != 1 {
		t.Fatalf("%+v", first)
	}
	old := base()
	if old.SavedBy = ""; !strings.Contains(of(old).Note, "does not know who last changed it") || of(old).Print != first.Print {
		t.Error("nobody is told that the editor is not known")
	}
	for what, change := range map[string]func(*Stack){
		"another definition": func(s *Stack) { s.Definition = "services: {a: {}}" },
		"another server":     func(s *Stack) { s.EnvironmentID = "s2" },
		"another binding":    func(s *Stack) { s.Configuration.Bindings["U"] = "LIVE_TOKEN" },
		"an env file":        func(s *Stack) { s.Configuration.EnvFile = "A=1" },
		"a command": func(s *Stack) {
			s.Configuration.Commands = map[string]StackCommand{"deploy": {Mode: "script", Command: "./deploy.sh"}}
		},
		"a repository": func(s *Stack) { s.Configuration.Source, s.Configuration.Git = "git", &GitSource{RepositoryID: "r1"} },
	} {
		s := base()
		if change(&s); of(s).Print == first.Print {
			t.Errorf("%s: the agreement goes on", what)
		}
	}
	for what, change := range map[string]func(*Stack){
		"another editor":  func(s *Stack) { s.SavedBy = "kim" },
		"a link":          func(s *Stack) { s.Configuration.IgnoredServices = []string{"web"} },
		"an empty choice": func(s *Stack) { s.Configuration.Arguments = map[string][]string{} },
	} {
		s := base()
		if change(&s); of(s).Print != first.Print {
			t.Errorf("%s: asks again", what)
		}
	}

	// A Git Stack: the repository and the branch, not what was deployed last.
	git := func() Stack {
		s := base()
		s.Configuration.Source, s.Configuration.Git = "git", &GitSource{RepositoryID: "r1"}
		return s
	}
	first = of(git())
	if !strings.Contains(first.Note, "whoever may write to the branch main") {
		t.Fatal(first.Note)
	}
	s := git()
	if s.Definition = "services: {b: {}}"; of(s).Print != first.Print {
		t.Error("a new commit of the branch asks again")
	}
	// Nor what was deployed last, nor the same pinned commit again. Another
	// pin does: it can be a commit no branch has.
	if s.GitCommit, s.GitLatest, s.Version = "c1", "c2", 9; of(s).Print != first.Print {
		t.Error("a deployment asks again")
	}
	pin := func(commit, deployed string) string {
		s := git()
		s.Configuration.Git.Commit, s.GitCommit = commit, deployed
		return of(s).Print
	}
	if pin("c1", "c1") != pin("c1", "c0") || pin("c1", "") == pin("c2", "") {
		t.Error("a pinned commit")
	}
	if s.Configuration.Git.RepositoryID = "r2"; of(s).Print == first.Print {
		t.Error("another repository does not ask")
	}
	if branch = "next"; of(git()).Print == first.Print {
		t.Error("another branch does not ask")
	}
	if s.Configuration.Git.RepositoryID = "gone"; s.Configuration.Git != nil {
		if _, err := m.Consumer(ctx, s); err == nil {
			t.Error("an unknown repository counts")
		}
	}
}

// TestWithheld: stopping needs no agreement, and gets no value.
func TestWithheld(t *testing.T) {
	c := Configuration{EnvFile: "A=1\nTOKEN=bao://default/kv/app#token\n", Bindings: map[string]string{"DB": "DB_PASSWORD"}}
	if got := withheld(c); got["DB"] != "withheld" || got["TOKEN"] != "withheld" || got["A"] != "" {
		t.Fatal(got)
	}
	if !harmless("stop", c) || !harmless("down", c) || harmless("deploy", c) || harmless("create", c) || harmless("pull", c) {
		t.Error("actions")
	}
	c.Commands = map[string]StackCommand{"down": {Mode: "script", Command: "./down.sh"}}
	if harmless("down", c) || !harmless("stop", c) {
		t.Error("a script gets the values")
	}
}
