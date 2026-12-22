package settings

import "testing"

// TestHealthLimits accepts unset health check limits as their defaults and
// refuses ones outside their ranges or that contradict each other.
func TestHealthLimits(t *testing.T) {
	for _, c := range []struct {
		timeout, retry, longest int
		ok                      bool
	}{
		{0, 0, 0, true},
		{2, 10, 30, true},
		{30, 600, 3600, true},
		{1, 0, 0, false},
		{31, 0, 0, false},
		{0, 9, 0, false},
		{0, 601, 3600, false},
		{0, 0, 29, false},
		{0, 0, 3601, false},
		{-5, 0, 0, false},
		// Longer than the longest wait, set or by default.
		{0, 60, 30, false},
		{0, 600, 0, false},
	} {
		g := General{HealthTimeoutSeconds: c.timeout, HealthRetrySeconds: c.retry, HealthRetryMaxSeconds: c.longest}
		if problem := g.healthProblem(); (problem == "") != c.ok {
			t.Errorf("%+v: %q", c, problem)
		}
	}
}
