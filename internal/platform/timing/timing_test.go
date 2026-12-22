package timing

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func dur(t *testing.T, header, name string) float64 {
	t.Helper()
	m := regexp.MustCompile(name + `;desc="[A-Za-z]+";dur=([0-9.]+)`).FindStringSubmatch(header)
	if m == nil {
		t.Fatalf("no %s in %q", name, header)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestClock counts overlapping work of one part once, leaves out parts the
// request did not use, and measures work still running.
func TestClock(t *testing.T) {
	ctx, c := With(context.Background())
	c.ShowDetail()
	a, b := Begin(ctx, Database), Begin(ctx, Database)
	time.Sleep(30 * time.Millisecond)
	a.End(Database)
	b.End(Database)
	Begin(ctx, Agent)
	time.Sleep(20 * time.Millisecond)
	h := c.String()
	total, db, agent := dur(t, h, "total"), dur(t, h, "db"), dur(t, h, "agent")
	if db < 25 || agent < 15 || db+agent > total+1 {
		t.Errorf("%q: overlapping work counted twice, or running work left out", h)
	}
	if strings.Contains(h, "cache") {
		t.Errorf("%q names a part the request did not use", h)
	}
}

// TestClockDetail sends only the total, in whole milliseconds, until the
// request's person is known.
func TestClockDetail(t *testing.T) {
	ctx, c := With(context.Background())
	Begin(ctx, Database).End(Database)
	if h := c.String(); !regexp.MustCompile(`^total;desc="Total";dur=\d+$`).MatchString(h) {
		t.Errorf("without a person: %q", h)
	}
	c.ShowDetail()
	if h := c.String(); !strings.Contains(h, "db;") {
		t.Errorf("with a person: %q", h)
	}
}

// TestNoClock does nothing for work outside a request.
func TestNoClock(t *testing.T) {
	Begin(context.Background(), Cache).End(Cache)
	Of(nil).ShowDetail()
	if Of(context.Background()).String() != "" {
		t.Error("a nil Clock has times")
	}
}
