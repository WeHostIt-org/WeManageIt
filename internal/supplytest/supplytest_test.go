package supplytest

import "testing"

// TestGitMerges checks the simulated provider itself.
func TestGitMerges(t *testing.T) {
	g := NewGit(t, map[string]string{"compose.yaml": "a\n"})
	head := g.Commit("update", map[string]string{"compose.yaml": "b\n"})
	g.Requests = append(g.Requests, &MergeRequest{Number: 1, Branch: "update", Base: "main", Title: "Update", State: "opened"})
	if err := g.merge(g.Requests[0], head); err != nil {
		out, _ := g.try(g.bare(), "merge-tree", "--write-tree", "refs/heads/main", head)
		t.Fatal(err, out)
	}
	if got := g.File("main", "compose.yaml"); got != "b" {
		t.Fatalf("main holds %q", got)
	}
}
