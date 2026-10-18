package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// globalpingPoll is how often a running measurement is polled.
var globalpingPoll = 500 * time.Millisecond

func init() {
	Register("globalping", checkGlobalping)
	RegisterValidator("globalping", func(s *Spec) error {
		g := s.Globalping
		if g == nil {
			return errors.New("globalping settings are required")
		}
		if err := need("measurement", g.Measurement); err != nil {
			return err
		}
		if err := oneOf("measurement", g.Measurement, "ping", "http", "dns"); err != nil {
			return err
		}
		if g.Limit < 0 || g.Limit > 50 {
			return errors.New("probe limit must be at most 50")
		}
		if g.Measurement == "http" {
			if err := need("url", s.URL); err != nil {
				return err
			}
			u, err := url.Parse(s.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
				return errors.New("url must be an http:// or https:// address")
			}
			return ValidAccepted(s.AcceptedStatusCodes)
		}
		return need("hostname", s.Hostname)
	})
}

// checkGlobalping runs a ping, HTTP or DNS measurement from Globalping's
// probes around the world and is up when every probe succeeded.
func checkGlobalping(ctx context.Context, s *Spec, env *Env) Result {
	g := s.Globalping
	if g == nil {
		return fail("globalping settings are missing")
	}
	base := strings.TrimSuffix(env.Globalping, "/")
	if base == "" {
		base = "https://api.globalping.io"
	}
	body, err := globalpingRequest(s)
	if err != nil {
		return fail("%s", err)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := globalpingDo(ctx, http.MethodPost, base+"/v1/measurements", g.Token, body, &created); err != nil {
		return fail("%s", err)
	}
	if created.ID == "" {
		return fail("Globalping returned no measurement")
	}
	var m globalpingMeasurement
	for {
		m = globalpingMeasurement{}
		if err := globalpingDo(ctx, http.MethodGet, base+"/v1/measurements/"+url.PathEscape(created.ID), g.Token, nil, &m); err != nil {
			return fail("%s", err)
		}
		if m.Status != "in-progress" {
			break
		}
		t := time.NewTimer(globalpingPoll)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return fail("measurement did not finish in time")
		}
	}
	return globalpingJudge(s, m)
}

// globalpingRequest is the measurement request body.
func globalpingRequest(s *Spec) ([]byte, error) {
	g := s.Globalping
	limit := g.Limit
	if limit <= 0 {
		limit = 3
	}
	req := map[string]any{"type": g.Measurement, "limit": limit}
	if len(g.Locations) > 0 {
		locs := make([]map[string]any, 0, len(g.Locations))
		for _, l := range g.Locations {
			if l = strings.TrimSpace(l); l != "" {
				locs = append(locs, map[string]any{"magic": l})
			}
		}
		req["locations"] = locs
	}
	opts := map[string]any{}
	switch g.Measurement {
	case "ping":
		req["target"] = strings.Trim(s.Hostname, "[]")
		if s.PingCount > 0 {
			opts["packets"] = min(s.PingCount, 16)
		}
		switch s.IPFamily {
		case "4":
			opts["ipVersion"] = 4
		case "6":
			opts["ipVersion"] = 6
		}
	case "dns":
		req["target"] = s.Hostname
		t := s.DNSResolveType
		if t == "" {
			t = "A"
		}
		opts["query"] = map[string]any{"type": t}
		if s.DNSResolveServer != "" {
			opts["resolver"] = s.DNSResolveServer
		}
		if s.Port > 0 {
			opts["port"] = s.Port
		}
	case "http":
		u, err := url.Parse(s.URL)
		if err != nil {
			return nil, errors.New("url is not valid")
		}
		req["target"] = u.Hostname()
		method := strings.ToUpper(s.Method)
		if method != "HEAD" && method != "OPTIONS" {
			method = "GET"
		}
		path := u.EscapedPath()
		if path == "" {
			path = "/"
		}
		r := map[string]any{"method": method, "path": path}
		if u.RawQuery != "" {
			r["query"] = u.RawQuery
		}
		opts["request"] = r
		opts["protocol"] = strings.ToUpper(u.Scheme)
		if p := u.Port(); p != "" {
			n, _ := strconv.Atoi(p)
			opts["port"] = n
		}
	default:
		return nil, fmt.Errorf("measurement %q is not supported", g.Measurement)
	}
	req["measurementOptions"] = opts
	return json.Marshal(req)
}

// globalpingDo sends one API request and decodes the JSON answer.
func globalpingDo(ctx context.Context, method, u, token string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("Globalping: %s", browserErrText(err))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("Globalping: %s", netErrText(err))
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(b, &e)
		if e.Error.Message != "" {
			return fmt.Errorf("Globalping: %s (%s)", e.Error.Message, httpStatusText(resp))
		}
		return fmt.Errorf("Globalping answered %s", httpStatusText(resp))
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("Globalping answered with something other than JSON")
	}
	return nil
}

type globalpingMeasurement struct {
	Status  string `json:"status"`
	Results []struct {
		Probe struct {
			City    string `json:"city"`
			Country string `json:"country"`
		} `json:"probe"`
		Result struct {
			Status    string `json:"status"`
			RawOutput string `json:"rawOutput"`
			// ping
			Stats *struct {
				Avg  *float64 `json:"avg"`
				Loss float64  `json:"loss"`
			} `json:"stats"`
			// http
			StatusCode     int    `json:"statusCode"`
			StatusCodeName string `json:"statusCodeName"`
			// http, dns
			Timings json.RawMessage `json:"timings"`
			// dns
			Answers []json.RawMessage `json:"answers"`
		} `json:"result"`
	} `json:"results"`
}

// globalpingJudge passes when every probe succeeded and summarises the
// probes: "3 probes: London 12 ms, Frankfurt 18 ms, New York 81 ms".
func globalpingJudge(s *Spec, m globalpingMeasurement) Result {
	if len(m.Results) == 0 {
		return fail("no Globalping probe matched the locations")
	}
	var parts []string
	failed := 0
	var total time.Duration
	timed := 0
	for _, pr := range m.Results {
		where := pr.Probe.City
		if where == "" {
			where = pr.Probe.Country
		}
		res := pr.Result
		bad := ""
		var took time.Duration
		var hasTime bool
		switch {
		case res.Status != "finished":
			bad = res.Status
			if l := gamedigLastLine(res.RawOutput); l != "" && res.Status == "failed" {
				bad = l
			}
		case s.Globalping.Measurement == "ping":
			if res.Stats == nil || res.Stats.Loss >= 100 {
				bad = "100% packet loss"
			} else if res.Stats.Avg != nil {
				took, hasTime = time.Duration(*res.Stats.Avg*float64(time.Millisecond)), true
			}
		case s.Globalping.Measurement == "http":
			if !AcceptedStatus(res.StatusCode, s.AcceptedStatusCodes) {
				bad = fmt.Sprintf("HTTP %d", res.StatusCode)
				if res.StatusCodeName != "" {
					bad += " " + res.StatusCodeName
				}
			}
			took, hasTime = globalpingTotal(res.Timings)
		case s.Globalping.Measurement == "dns":
			if len(res.Answers) == 0 {
				bad = "no answers"
			}
			took, hasTime = globalpingTotal(res.Timings)
		}
		switch {
		case bad != "":
			failed++
			parts = append(parts, where+" "+bad)
		case hasTime:
			total += took
			timed++
			parts = append(parts, fmt.Sprintf("%s %d ms", where, took.Round(time.Millisecond).Milliseconds()))
		default:
			parts = append(parts, where+" ok")
		}
	}
	n := len(m.Results)
	head := fmt.Sprintf("%d probes", n)
	if n == 1 {
		head = "1 probe"
	}
	var r Result
	if failed > 0 {
		r = fail("%d of %s failed: %s", failed, head, strings.Join(parts, ", "))
	} else {
		r = ok("%s: %s", head, strings.Join(parts, ", "))
	}
	if timed > 0 {
		r.Latency = total / time.Duration(timed)
	}
	return r
}

// globalpingTotal reads timings.total (milliseconds), present on HTTP and
// DNS results.
func globalpingTotal(raw json.RawMessage) (time.Duration, bool) {
	var t struct {
		Total *float64 `json:"total"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &t) != nil || t.Total == nil {
		return 0, false
	}
	return time.Duration(*t.Total * float64(time.Millisecond)), true
}
