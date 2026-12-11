package secanalytics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// ObserveLogs reads Observe's own log store as a LogReader. The scope's
// matchers keep a reader to the Servers they may read, as in Observe's
// Explore; lines with no Server are read only with the whole scope.
func ObserveLogs(store logql.Store) LogReader {
	return func(ctx context.Context, envs []string, all bool, from, to time.Time, limit int) ([]LogLine, bool, error) {
		if to.IsZero() {
			to = time.Now()
		}
		req := logql.Request{Matchers: promql.Scope{All: all, Environments: envs}.Matchers(), From: from.UnixNano(), To: to.UnixNano() - 1, Forward: true}
		var out []LogLine
		for len(out) < limit {
			req.Limit = min(5000, limit-len(out))
			page, err := store.Logs(ctx, req)
			if err != nil {
				return out, false, err
			}
			for _, l := range page.Lines {
				sum := sha256.Sum256([]byte(strconv.FormatInt(l.T, 10) + "\x00" + l.Labels.Key() + "\x00" + l.Body))
				out = append(out, LogLine{At: time.Unix(0, l.T).UTC(), Env: l.Labels.Get(model.Environment), Labels: l.Labels.Without(model.Environment, model.Tenant).Map(),
					Severity: l.Severity, Body: l.Body, Key: "l" + hex.EncodeToString(sum[:12])})
			}
			if page.Cursor == "" || len(page.Lines) == 0 {
				return out, false, nil
			}
			req.Cursor = page.Cursor
		}
		return out, true, nil
	}
}
