package query

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/patterns"
	"wemanageit/internal/telemetry/promql"
)

// PatternSample is how many of the newest matching lines patterns read.
const PatternSample = 5000

// maxPatternRows caps the patterns returned.
const maxPatternRows = 200

// LogPatterns groups the newest lines of a log query (at most
// PatternSample) into patterns and returns a table: pattern, count, share
// of the lines read, level, newest time and a sample line.
func (e *Engine) LogPatterns(ctx context.Context, refID string, scope promql.Scope, text string, start, end time.Time) (model.Frame, error) {
	q, err := logql.Parse(text)
	if err != nil {
		return model.Frame{}, err
	}
	if q.IsMetric() {
		return model.Frame{}, errors.New("patterns need a log query, not a metric query")
	}
	logql.Restrict(q, scope.Matchers())
	if err := checkLogLabels(q.Log); err != nil {
		return model.Frame{}, err
	}
	page, err := e.SelectLogs(ctx, promql.Scope{All: true}, q.Log, LogQuery{From: start, To: end, Limit: PatternSample})
	if err != nil {
		return model.Frame{}, err
	}
	m := patterns.New()
	for _, l := range page.Lines {
		lvl := l.Severity
		if lvl == "" {
			lvl = l.Labels.Get("level")
		}
		m.Add(l.Body, lvl, l.T)
	}
	ps := m.Patterns()
	if len(ps) > maxPatternRows {
		ps = ps[:maxPatternRows]
	}
	rows := make([][]any, 0, len(ps))
	for _, p := range ps {
		share := 0.0
		if m.Total > 0 {
			share = float64(p.Count) / float64(m.Total)
		}
		rows = append(rows, []any{p.Text, float64(p.Count), share, p.Level(), p.Last / 1e6, p.Sample})
	}
	f := model.TableFrame(refID, []string{"pattern", "count", "share", "level", "lastSeen", "sample"},
		[]model.FieldType{model.FieldString, model.FieldNumber, model.FieldNumber, model.FieldString, model.FieldTime, model.FieldString}, rows)
	f.Name = "patterns"
	f.Meta.Custom = map[string]string{"linesRead": fmt.Sprint(m.Total), "patterns": fmt.Sprint(len(m.Patterns()))}
	f.Meta.ExecutedQuery = text
	if len(page.Lines) == PatternSample {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "info", Text: fmt.Sprintf("Patterns come from the newest %d lines in the range.", PatternSample)})
	}
	if m.Dropped > 0 {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "info", Text: fmt.Sprintf("%d lines did not fit the first %d patterns.", m.Dropped, patterns.MaxPatterns)})
	}
	return f, nil
}
