package cloudwatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

const (
	logsTarget      = "Logs_20140328."
	logsContentType = "application/x-amz-json-1.1"
	// logsTimeLayout is how Logs Insights renders @timestamp (UTC).
	logsTimeLayout = "2006-01-02 15:04:05.000"
	maxLogsLimit   = 10000
)

// pollInterval is how often a running Logs Insights query is polled.
var pollInterval = time.Second

type startQueryRequest struct {
	LogGroupNames []string `json:"logGroupNames"`
	StartTime     int64    `json:"startTime"`
	EndTime       int64    `json:"endTime"`
	QueryString   string   `json:"queryString"`
	Limit         int      `json:"limit,omitempty"`
}

type resultField struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

type getQueryResultsResponse struct {
	Status     string          `json:"status"`
	Results    [][]resultField `json:"results"`
	Statistics struct {
		RecordsMatched float64 `json:"recordsMatched"`
		RecordsScanned float64 `json:"recordsScanned"`
		BytesScanned   float64 `json:"bytesScanned"`
	} `json:"statistics"`
}

// logs runs one Logs Insights target: StartQuery, then GetQueryResults
// until the query ends, stopping it when it outlasts the timeout.
func (s *Source) logs(ctx context.Context, req sources.Request, q sources.Query, t Target) ([]model.Frame, error) {
	refID := sourceutil.RefID(q)
	query := strings.TrimSpace(t.Expression)
	if query == "" {
		return nil, nil
	}
	var groups []string
	for _, g := range t.LogGroupNames {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return nil, errors.New("choose at least one log group")
	}
	limit := t.Limit
	if limit > maxLogsLimit {
		limit = maxLogsLimit
	}
	var started struct {
		QueryID string `json:"queryId"`
	}
	in := startQueryRequest{LogGroupNames: groups, StartTime: req.From.Unix(), EndTime: req.To.Unix(), QueryString: query, Limit: limit}
	if err := s.call(ctx, "logs", logsTarget+"StartQuery", logsContentType, in, &started); err != nil {
		return nil, err
	}
	if started.QueryID == "" {
		return nil, errors.New("CloudWatch Logs did not start the query")
	}
	deadline := time.Now().Add(s.timeout)
	var res getQueryResultsResponse
	for {
		res = getQueryResultsResponse{}
		if err := s.call(ctx, "logs", logsTarget+"GetQueryResults", logsContentType, map[string]string{"queryId": started.QueryID}, &res); err != nil {
			s.stopQuery(ctx, started.QueryID)
			return nil, err
		}
		switch res.Status {
		case "Complete":
			return logsFrames(refID, query, res), nil
		case "Failed", "Cancelled", "Timeout":
			return nil, fmt.Errorf("the Logs Insights query ended with status %s", res.Status)
		}
		if !time.Now().Add(pollInterval).Before(deadline) {
			s.stopQuery(ctx, started.QueryID)
			return nil, fmt.Errorf("the Logs Insights query did not finish within %s and was stopped", s.timeout)
		}
		select {
		case <-ctx.Done():
			s.stopQuery(ctx, started.QueryID)
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// stopQuery stops a running query, best effort, even when ctx is done.
func (s *Source) stopQuery(ctx context.Context, id string) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.call(sctx, "logs", logsTarget+"StopQuery", logsContentType, map[string]string{"queryId": id}, nil)
}

// logsFrames converts Logs Insights rows: a logs frame when there are
// @timestamp and @message fields, else a table. @ptr is dropped.
func logsFrames(refID, query string, res getQueryResultsResponse) []model.Frame {
	var cols []string
	seen := map[string]bool{}
	rows := make([]map[string]string, len(res.Results))
	for i, r := range res.Results {
		rows[i] = map[string]string{}
		for _, f := range r {
			if f.Field == "@ptr" {
				continue
			}
			rows[i][f.Field] = f.Value
			if !seen[f.Field] {
				seen[f.Field] = true
				cols = append(cols, f.Field)
			}
		}
	}
	stats := []model.Stat{
		{DisplayName: "Records matched", Value: res.Statistics.RecordsMatched},
		{DisplayName: "Records scanned", Value: res.Statistics.RecordsScanned},
		{DisplayName: "Bytes scanned", Value: res.Statistics.BytesScanned, Unit: "decbytes"},
	}
	var f model.Frame
	if seen["@timestamp"] && seen["@message"] {
		lines := make([]model.LogLine, 0, len(rows))
		for _, r := range rows {
			l := model.LogLine{Body: r["@message"], Attrs: map[string]string{}}
			if ts, err := time.ParseInLocation(logsTimeLayout, r["@timestamp"], time.UTC); err == nil {
				l.T = ts.UnixNano()
			}
			labels := map[string]string{}
			for k, v := range r {
				switch k {
				case "@timestamp", "@message":
				case "@log", "@logStream":
					labels[k] = v
				default:
					l.Attrs[k] = v
				}
			}
			l.Labels = model.FromMap(labels)
			if lv := r["level"]; lv != "" {
				l.Severity = strings.ToLower(lv)
			}
			lines = append(lines, l)
		}
		f = model.LogsFrame(refID, lines)
	} else {
		types := make([]model.FieldType, len(cols))
		for i, c := range cols {
			types[i] = model.FieldString
			if c == "@timestamp" {
				types[i] = model.FieldTime
			}
		}
		table := make([][]any, len(rows))
		for i, r := range rows {
			table[i] = make([]any, len(cols))
			for j, c := range cols {
				v, ok := r[c]
				switch {
				case !ok:
					table[i][j] = nil
				case c == "@timestamp":
					if ts, err := time.ParseInLocation(logsTimeLayout, v, time.UTC); err == nil {
						table[i][j] = ts.UnixMilli()
					} else {
						table[i][j] = nil
					}
				default:
					table[i][j] = v
				}
			}
		}
		f = model.TableFrame(refID, cols, types, table)
	}
	f.Meta.ExecutedQuery = query
	f.Meta.Stats = stats
	return []model.Frame{f}
}
