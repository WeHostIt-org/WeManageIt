package git

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/supplytest"
)

// TestCommitTexts reads what each commit adds from a real Git server: only
// the new commits, with the lines' numbers, whatever the repository's
// attributes say.
func TestCommitTexts(t *testing.T) {
	g := supplytest.NewGit(t, map[string]string{"a.txt": "one\ntwo\n", ".gitattributes": "*.env binary\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	r := Repo{URL: g.URL, Provider: "gitlab", Branch: "main"}
	c := Credential{Username: supplytest.Username, Token: supplytest.Token, CA: g.CA}
	read := func(since string, limit int) (CommitRead, []string) {
		t.Helper()
		got := []string{}
		out, err := commitTexts(ctx, r, c, since, limit, func(x CommitText) {
			got = append(got, fmt.Sprintf("%s %s %v %v %q", x.Commit[:7], x.Path, x.Whole, x.Lines, x.Body))
			if x.At.IsZero() || !strings.HasSuffix(x.URL, "/-/commit/"+x.Commit) {
				t.Errorf("%+v", x)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return out, got
	}
	first := g.Head("main")
	out, got := read("", 200)
	if out.Head != first || out.Partial || len(got) != 2 || got[1] != first[:7]+` a.txt false [1 2] "one\ntwo\n"` {
		t.Fatalf("%+v %q", out, got)
	}
	if out, got = read(first, 200); out.Commits != 0 || len(got) != 0 || out.Head != first {
		t.Fatalf("nothing new: %+v %q", out, got)
	}
	// A line that looks like a header, a file called binary, and one that
	// is gone again two commits later.
	second := g.Commit("main", map[string]string{"a.txt": "one\n++ b/other.txt\ntwo\nthree\n", "prod.env": "KEY=1\n"})
	third := g.Commit("main", map[string]string{"prod.env": "KEY=2\n"})
	want := []string{
		second[:7] + ` a.txt false [2 4] "++ b/other.txt\nthree\n"`,
		second[:7] + ` prod.env false [1] "KEY=1\n"`,
		third[:7] + ` prod.env false [1] "KEY=2\n"`,
	}
	if out, got = read(first, 200); strings.Join(got, "|") != strings.Join(want, "|") || out.Commits != 2 || out.Head != third {
		t.Fatalf("%+v\n%q\n%q", out, got, want)
	}
	// Fewer commits than there are: the oldest is read whole, and says so.
	if out, got = read(strings.Repeat("b", 40), 1); !out.Partial || out.Commits != 1 || len(got) != 3 || !strings.Contains(got[1], "a.txt true [1 2 3 4]") {
		t.Fatalf("%+v %q", out, got)
	}
	r.Commit = second
	if out, got = read("", 1); out.Head != second || len(got) != 3 {
		t.Fatalf("pinned: %+v %q", out, got)
	}
}
