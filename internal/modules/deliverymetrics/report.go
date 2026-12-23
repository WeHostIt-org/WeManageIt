package deliverymetrics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// span writes seconds the way people say them.
func span(s *float64) string {
	if s == nil {
		return "no data"
	}
	switch v := *s; {
	case v < 60:
		return fmt.Sprintf("%.0f seconds", v)
	case v < hour:
		return fmt.Sprintf("%.0f minutes", v/60)
	case v < 2*day:
		return fmt.Sprintf("%.1f hours", v/hour)
	default:
		return fmt.Sprintf("%.1f days", v/day)
	}
}

func share(v *float64) string {
	if v == nil {
		return "no data"
	}
	return fmt.Sprintf("%.0f%%", math.Round(*v*100))
}

// plain keeps a name from being read as markup by a channel.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune("*_`[]<>|\\~#@", r) {
			return ' '
		}
		return r
	}, s)
}

// text is the weekly report: services only, never people.
func (o Overview) text() (title, message string) {
	s := o.Summary
	title = fmt.Sprintf("Delivery Metrics: %d deployments, %s failed", s.Deployments, share(s.Failure.Value))
	var b strings.Builder
	fmt.Fprintf(&b, "%s to %s\n\n", o.From.Format("2 Jan 2006"), o.To.Format("2 Jan 2006"))
	fmt.Fprintf(&b, "Deployments: %d\n", s.Deployments)
	fmt.Fprintf(&b, "Lead time (median): %s, before %s\n", span(s.Lead.Value), span(s.Lead.Previous))
	fmt.Fprintf(&b, "Failed changes: %d of %d (%s), before %s\n", s.Failed, s.Failure.Count, share(s.Failure.Value), share(s.Failure.Previous))
	fmt.Fprintf(&b, "Time to restore (median): %s over %d incidents, before %s\n", span(s.Restore.Value), s.Incidents, span(s.Restore.Previous))
	if len(o.Services) > 0 {
		b.WriteString("\nMost deployed:\n")
		for _, x := range o.Services[:min(len(o.Services), 10)] {
			fmt.Fprintf(&b, "- %s: %d deployments, %d failed\n", plain(x.Name), x.Summary.Deployments, x.Summary.Failed)
		}
	}
	return title, b.String()
}

func (m *Module) report(ctx context.Context, s Settings) error {
	if m.Notify == nil {
		return errors.New("Alerters are not available here")
	}
	now := m.now().UTC()
	f := Filter{From: now.AddDate(0, 0, -7), To: now}
	all, err := m.load(ctx, s.Definitions, f.before().From)
	if err != nil {
		return err
	}
	title, message := overviewOf(s.Definitions, m.limited(systemRequest(ctx), all), f).text()
	return m.Notify(ctx, "delivery_report:"+now.Format(time.RFC3339), title, message)
}

// due says whether the weekly report should be sent now.
func due(s Settings, now time.Time) bool {
	if !s.Report.Weekly {
		return false
	}
	local := now.In(s.Definitions.location())
	if int(local.Weekday()) != s.Report.Day || local.Hour() < s.Report.Hour {
		return false
	}
	return s.reportedAt == nil || now.Sub(*s.reportedAt) > 6*24*time.Hour
}

// reportDue sends the weekly report. The time is kept first: a report that
// fails is skipped rather than sent every minute.
func (m *Module) reportDue(ctx context.Context, s Settings) error {
	now := m.now()
	if m.Notify == nil || !due(s, now) {
		return nil
	}
	if _, err := m.DB.Exec(ctx, `UPDATE delivery_metric_settings SET reported_at=$1`, now); err != nil {
		return err
	}
	return m.report(ctx, s)
}

func (m *Module) sendReport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not send the report")
		return
	}
	// One a minute, so a double click does not flood channels.
	if !m.allowReport() {
		platform.Error(w, 429, "A report was sent less than a minute ago; wait a moment")
		return
	}
	outcome := "success"
	if err = m.report(ctx, s); err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "deliverymetrics.report.send", "delivery-metrics", outcome)
	if err != nil {
		platform.Error(w, 502, "Could not send the report to the Alerters")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) allowReport() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if last := m.posts["report"]; len(last) > 0 && now.Sub(last[0]) < time.Minute {
		return false
	}
	m.posts["report"] = []time.Time{now}
	return true
}
