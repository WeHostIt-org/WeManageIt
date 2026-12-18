package ai

import (
	"context"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// LogGrant is what one Observe log query for AI may read: the policy's
// lines and a window inside its minutes. Done audits it as ai.logs.read.
type LogGrant struct {
	Lines    int
	From, To time.Time
	Done     func(err error)
	// Check decides every Server the answer's streams name; any denied
	// one withholds the whole answer.
	Check func(answer string) error
}

// GrantObserveLogs bounds an AI client's or the assistant's Observe log
// query (wmi_observe_query on a logs source) like every other log read for
// AI: the policy's switch, lines and window, and the hourly limit. The
// rules were decided at the Logs Browser by the caller. from and to may be
// RFC 3339 or now-<duration>; the window is cut to the policy's minutes,
// ending at to.
func (m *Module) GrantObserveLogs(ctx context.Context, u platform.User, p platform.AIPrincipal, datasource, query, from, to string) (LogGrant, error) {
	policy, err := m.policy(ctx, nil)
	if err != nil {
		return LogGrant{}, statusError{500, "Could not read the AI policy"}
	}
	if !policy.ContainerLogs {
		return LogGrant{}, statusError{403, "Logs for AI are off in the AI policy"}
	}
	now := m.now().UTC()
	until, err := relTime(to, now, now)
	if err != nil {
		return LogGrant{}, statusError{400, "Give the end as now, now-<duration> or an RFC 3339 time"}
	}
	if until.After(now) {
		until = now
	}
	floor := until.Add(-time.Duration(policy.LogMinutes) * time.Minute)
	since, err := relTime(from, floor, now)
	if err != nil {
		return LogGrant{}, statusError{400, "Give the start as now-<duration> or an RFC 3339 time"}
	}
	if since.Before(floor) {
		since = floor
	}
	// The query is decided on the Servers it is tied to; one that is not
	// tied is refused while any Server's logs are denied.
	tier := p.Tier
	if tier == "" {
		tier = "read"
	}
	if err := m.decideObserveServers(ctx, u.ID, tier, query); err != nil {
		return LogGrant{}, err
	}
	if err := m.countLogRead(ctx, u.ID, policy.LogReadsPerHour); err != nil {
		return LogGrant{}, err
	}
	check := func(answer string) error { return m.checkReturnedServers(ctx, u.ID, tier, answer) }
	done := func(err error) {
		m.auditLogRead(ctx, u, "ai/logs/observe/"+datasource, err, map[string]any{"kind": "observe", "datasource": datasource,
			"from": since.Format(time.RFC3339), "to": until.Format(time.RFC3339), "client": p.Client})
	}
	return LogGrant{Lines: policy.LogLines, From: since.UTC(), To: until.UTC(), Done: done, Check: check}, nil
}

// relTime reads now, now-<duration> or an RFC 3339 time; empty is def.
func relTime(s string, def, now time.Time) (time.Time, error) {
	switch {
	case s == "":
		return def, nil
	case s == "now":
		return now, nil
	case strings.HasPrefix(s, "now-"):
		d, err := time.ParseDuration(strings.TrimPrefix(s, "now-"))
		if err != nil || d < 0 {
			return time.Time{}, errBadTime
		}
		return now.Add(-d), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	return t.UTC(), err
}

type badTime struct{}

func (badTime) Error() string { return "bad time" }

var errBadTime = badTime{}
