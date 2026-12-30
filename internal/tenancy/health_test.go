package tenancy

import (
	"strings"
	"testing"
)

func TestHealthScore(t *testing.T) {
	hard := int64(100)
	if h := (healthFacts{Owners: 2, Members: 3}).score(); h.Score != 100 || len(h.Findings) != 0 {
		t.Fatalf("a healthy tenant has %+v", h)
	}
	h := healthFacts{Owners: 1, Members: 15, NoFactor: 2, NoBackup: []string{"nw-db-1"}, Meters: []Meter{{Label: "Storage", State: "near", Used: 91, Hard: &hard}}}.score()
	want := []string{"2 of 15 members have no second factor", "Only one member is an Owner", "nw-db-1 has no backup in the last 7 days", "Storage: at 91% of the limit"}
	if h.Score != 77 || len(h.Findings) != len(want) {
		t.Fatalf("%+v", h)
	}
	for i, w := range want {
		if h.Findings[i].Text != w {
			t.Errorf("finding %d is %q, not %q", i, h.Findings[i].Text, w)
		}
	}
	// No single cause empties the score, and all of them never pass zero.
	many := []string{"a", "b", "c", "d", "e"}
	if h = (healthFacts{Owners: 2, Members: 50, NoFactor: 50, Offline: many}).score(); h.Score != 60 || h.Findings[len(h.Findings)-1].Text != "and 3 more: is offline" {
		t.Errorf("many causes: %+v", h)
	}
	over := []Meter{{Label: "A", State: "over"}, {Label: "B", State: "at"}, {Label: "C", State: "at"}}
	if h = (healthFacts{Members: 9, NoFactor: 9, Offline: many, NoBackup: many, Meters: over, Runs: 10, Failed: 5, Down: 1, Incidents: 2, Domains: 1, Billing: "overdue"}).score(); h.Score != 0 {
		t.Errorf("everything wrong: %+v", h)
	}
	if h = (healthFacts{Owners: 2, Members: 2, Runs: 4, Failed: 4}).score(); h.Score != 100 {
		t.Errorf("few runs count: %+v", h)
	}
}

func TestComposeWithoutSecrets(t *testing.T) {
	clean, n := composeWithoutSecrets(`services:
  app:
    image: nginx
    environment:
      DB_PASSWORD: hunter2
      API_KEY: ${API_KEY}
      MODE: fast
  other:
    environment:
      - SECRET_TOKEN=hunter3
      - LEVEL=info
secrets:
  db: {file: ./db}
`)
	if n != 2 || strings.Contains(clean, "hunter") || !strings.Contains(clean, "${API_KEY}") || !strings.Contains(clean, "MODE: fast") || !strings.Contains(clean, "LEVEL=info") || !strings.Contains(clean, "./db") {
		t.Fatalf("%d taken out of\n%s", n, clean)
	}
	const plain = "services: {app: {image: nginx}}  # as written\n"
	if same, n := composeWithoutSecrets(plain); n != 0 || same != plain {
		t.Errorf("a file without secrets became %q", same)
	}
	if out, n := composeWithoutSecrets("a: [hunter2"); n != 1 || strings.Contains(out, "hunter2") {
		t.Errorf("a broken file came through: %q", out)
	}
}
