package ai

// Logs for AI, in one place (AI4 security review): Error Help, the helpers
// and the logs tool of the assistant and AI clients all read a container's
// logs through ReadContainerLogs. The server resolves what is read (the
// Server and the container's name, as the person sees them) and decides on
// that, by the same key the rules and the pages use (container/<name>,
// server/<id>), never on what a request says it is about. Lines and the
// window are clamped to the policy, every read counts against the person's
// hourly limit and is audited as ai.logs.read, without its content.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// LogRead asks for a container's logs.
type LogRead struct {
	Server, Container string
	// Lines and Since/Until are what the caller asks for; both are
	// clamped to the policy. Since may be RFC 3339 or a duration (15m).
	Lines        int
	Since, Until string
	// Q keeps only lines containing it.
	Q string
}

// LogResult is what was read.
type LogResult struct {
	Text string
	// Name is the container's name, as the rules and pages key it.
	Name     string
	Lines    int
	From, To time.Time
}

// statusError carries an HTTP status for the help preview.
type statusError struct {
	status int
	msg    string
}

func (e statusError) Error() string { return e.msg }

// StatusOf is an error's HTTP status (500 when it has none).
func StatusOf(err error) int {
	var se statusError
	if errors.As(err, &se) {
		return se.status
	}
	return 500
}

// decideLogs decides logs for AI on a resolved container and its Server,
// at the person's tier.
func (m *Module) decideLogs(ctx context.Context, userID, tier, server, name string) error {
	q := Question{UserID: userID, Node: "infrastructure/containers", Capability: "logs", ItemKind: "container", ItemID: name, Tier: tier}
	if d := m.Decide(ctx, q); !d.Allowed {
		return statusError{403, "Logs: " + d.Reason}
	}
	sq := Question{UserID: userID, Node: "infrastructure/servers", Capability: "logs", ItemKind: "server", ItemID: server, Tier: tier}
	if d := m.Decide(ctx, sq); !d.Allowed {
		return statusError{403, "Logs on this Server: " + d.Reason}
	}
	return nil
}

// ReadContainerLogs reads a container's logs for AI as the person.
func (m *Module) ReadContainerLogs(ctx context.Context, u platform.User, p platform.AIPrincipal, in LogRead) (LogResult, error) {
	if m.AssistantLogs == nil || m.ContainerName == nil {
		return LogResult{}, statusError{501, "Logs cannot be read for AI in this edition"}
	}
	if !logRef.MatchString(in.Server) || !logRef.MatchString(in.Container) {
		return LogResult{}, statusError{400, "Name the server and container by their ids"}
	}
	policy, err := m.policy(ctx, nil)
	if err != nil {
		return LogResult{}, statusError{500, "Could not read the AI policy"}
	}
	// What is read decides: the container as the person sees it.
	name, err := m.ContainerName(ctx, u.ID, p, in.Server, in.Container)
	if err != nil {
		return LogResult{}, statusError{502, "Could not read the container: " + clip(err.Error(), 200)}
	}
	if err := m.decideLogs(ctx, u.ID, p.Tier, in.Server, name); err != nil {
		return LogResult{}, err
	}
	lines := policy.LogLines
	if in.Lines > 0 && in.Lines < lines {
		lines = in.Lines
	}
	until := m.now().UTC()
	if in.Until != "" {
		t, err := time.Parse(time.RFC3339, in.Until)
		if err != nil {
			return LogResult{}, statusError{400, "Give the window's end as an RFC 3339 time"}
		}
		if t.Before(until) {
			until = t.UTC()
		}
	}
	since := until.Add(-time.Duration(policy.LogMinutes) * time.Minute)
	if in.Since != "" {
		var t time.Time
		if d, err := time.ParseDuration(in.Since); err == nil && d > 0 {
			t = until.Add(-d)
		} else if t, err = time.Parse(time.RFC3339, in.Since); err != nil {
			return LogResult{}, statusError{400, "Give the window's start as an RFC 3339 time or a duration such as 15m"}
		}
		if t.After(since) {
			since = t.UTC()
		}
	}
	if err := m.countLogRead(ctx, u.ID, policy.LogReadsPerHour); err != nil {
		return LogResult{}, err
	}
	text, n, err := m.AssistantLogs(ctx, u.ID, p, in.Server, in.Container, lines, since.Format(time.RFC3339), until.Format(time.RFC3339), in.Q)
	m.auditLogRead(ctx, u, "ai/logs/"+in.Server+"/"+name, err, map[string]any{"kind": "container", "server": in.Server, "container": name,
		"containerId": in.Container, "from": since.Format(time.RFC3339), "to": until.Format(time.RFC3339), "lines": n, "client": p.Client})
	if err != nil {
		return LogResult{}, statusError{502, "Could not read the logs: " + clip(err.Error(), 200)}
	}
	return LogResult{Text: text, Name: name, Lines: n, From: since, To: until}, nil
}

// countLogRead counts a read against the person's hourly limit, under a
// lock per person.
func (m *Module) countLogRead(ctx context.Context, userID string, perHour int) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return statusError{500, "Could not read the logs"}
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprint("ai_log_reads:", tid(ctx), ":", userID)); err != nil {
		return statusError{500, "Could not read the logs"}
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM ai_log_reads WHERE tenant_id=$1 AND user_id=$2 AND at > now() - interval '1 hour'`, tid(ctx), userID).Scan(&n); err != nil {
		return statusError{500, "Could not read the logs"}
	}
	if n >= perHour {
		return statusError{429, fmt.Sprintf("Logs were read for AI %d times in the last hour, the most the AI policy allows; try again later", n)}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ai_log_reads(tenant_id,user_id) VALUES($1,$2)`, tid(ctx), userID); err != nil {
		return statusError{500, "Could not read the logs"}
	}
	_, _ = tx.Exec(ctx, `DELETE FROM ai_log_reads WHERE tenant_id=$1 AND at < now() - interval '1 day'`, tid(ctx))
	if err := tx.Commit(ctx); err != nil {
		return statusError{500, "Could not read the logs"}
	}
	return nil
}

func (m *Module) auditLogRead(ctx context.Context, u platform.User, resource string, err error, details map[string]any) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "ai.logs.read",
		Resource: resource, Outcome: outcome, Details: details})
}

// cleanTitle keeps a part's title to one plain line.
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
	return clip(strings.Join(strings.Fields(s), " "), 160)
}

// StatusError is an error answered with an HTTP status.
func StatusError(status int, msg string) error { return statusError{status, msg} }
