package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
)

// Target is one scrape target.
type Target struct {
	URL      string
	Job      string
	Instance string            // default: the URL's host:port
	Labels   map[string]string // further target labels
	Timeout  time.Duration     // default 10 s
	Headers  map[string]string

	BasicAuthUser     string
	BasicAuthPassword string
	BearerToken       string

	// HonorLabels keeps scraped labels that clash with target labels;
	// otherwise the scraped ones are renamed exported_<name>.
	HonorLabels   bool
	MetricRelabel []RelabelConfig
	// SampleLimit fails the scrape when more samples than this remain
	// after metric relabelling (0: no limit).
	SampleLimit int
}

// Report describes one scrape.
type Report struct {
	Up                 bool
	Start              time.Time
	Duration           time.Duration
	ContentType        string
	SamplesScraped     int
	SamplesPostRelabel int
}

// Scraper fetches and parses targets. The zero value is ready to use.
type Scraper struct {
	// MaxBodyBytes caps a response body (default 32 MiB).
	MaxBodyBytes int64
	UserAgent    string
	Now          func() time.Time
}

// DefaultMaxScrapeBytes is the default response size limit.
const DefaultMaxScrapeBytes = 32 << 20

// ErrSampleLimit fails a scrape with too many samples.
var ErrSampleLimit = errors.New("ingest: sample limit exceeded")

const scrapeAccept = "application/openmetrics-text;version=1.0.0;q=0.75," +
	"text/plain;version=0.0.4;q=0.5,*/*;q=0.1"

// Scrape fetches one target. The batch always carries the up,
// scrape_duration_seconds, scrape_samples_scraped and
// scrape_samples_post_metric_relabeling series; when the scrape fails it
// carries only those, and the error says why. client should be a guarded
// client (guard.Client) built by the caller.
func (s *Scraper) Scrape(ctx context.Context, client *http.Client, t Target) (Batch, Report, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	start := now()
	rep := Report{Start: start}
	startMs := start.UnixMilli()
	tl := targetLabels(t)

	b, err := s.fetch(ctx, client, t, startMs, &rep)
	if err == nil {
		rep.SamplesScraped = b.samples()
		b = applyTarget(b, tl, t.HonorLabels, t.MetricRelabel)
		rep.SamplesPostRelabel = b.samples()
		if t.SampleLimit > 0 && rep.SamplesPostRelabel > t.SampleLimit {
			err = fmt.Errorf("%w: %d samples, limit %d", ErrSampleLimit, rep.SamplesPostRelabel, t.SampleLimit)
		}
	}
	rep.Duration = now().Sub(start)
	if err != nil {
		b = Batch{}
	} else {
		rep.Up = true
	}
	sb := newSeriesBuilder()
	sb.b = b
	for i, s := range b.Series {
		sb.idx[s.Labels.Key()] = i
	}
	up := 0.0
	if rep.Up {
		up = 1
	}
	for _, r := range []struct {
		name string
		v    float64
	}{
		{"up", up},
		{"scrape_duration_seconds", rep.Duration.Seconds()},
		{"scrape_samples_scraped", float64(rep.SamplesScraped)},
		{"scrape_samples_post_metric_relabeling", float64(rep.SamplesPostRelabel)},
	} {
		sb.add(withName(tl, r.name), model.Sample{T: startMs, V: r.v})
	}
	return sb.b, rep, err
}

func targetLabels(t Target) map[string]string {
	m := map[string]string{}
	for k, v := range t.Labels {
		if !model.Reserved(k) && validLabelName(k) {
			m[k] = v
		}
	}
	if t.Job != "" {
		m["job"] = t.Job
	}
	inst := t.Instance
	if inst == "" {
		if u, err := url.Parse(t.URL); err == nil {
			inst = u.Host
		}
	}
	if inst != "" {
		m["instance"] = inst
	}
	return m
}

func (s *Scraper) fetch(ctx context.Context, client *http.Client, t Target, startMs int64, rep *Report) (Batch, error) {
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: scrape: %s", guard.Scrub(err.Error()))
	}
	for k, v := range t.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", scrapeAccept)
	ua := s.UserAgent
	if ua == "" {
		ua = "WeManageIt-Scraper/1"
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("X-Prometheus-Scrape-Timeout-Seconds", strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64))
	switch {
	case t.BearerToken != "":
		req.Header.Set("Authorization", "Bearer "+t.BearerToken)
	case t.BasicAuthUser != "" || t.BasicAuthPassword != "":
		req.SetBasicAuth(t.BasicAuthUser, t.BasicAuthPassword)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: scrape: %s", guard.Scrub(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Batch{}, fmt.Errorf("ingest: scrape: server returned HTTP status %s", resp.Status)
	}
	max := s.MaxBodyBytes
	if max <= 0 {
		max = DefaultMaxScrapeBytes
	}
	body, err := guard.ReadLimited(resp.Body, max)
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: scrape: %w", err)
	}
	rep.ContentType = resp.Header.Get("Content-Type")
	return ParseExposition(rep.ContentType, body, startMs)
}

// applyTarget merges target labels into every series (honouring or
// renaming clashes like Prometheus) and applies metric relabelling.
func applyTarget(b Batch, tl map[string]string, honor bool, rules []RelabelConfig) Batch {
	sb := newSeriesBuilder()
	sb.b.Metadata = b.Metadata
	for i, s := range b.Series {
		ls := s.Labels
		for name, v := range tl {
			if ls.Has(name) {
				if honor {
					continue
				}
				exported := "exported_" + name
				for ls.Has(exported) {
					exported = "exported_" + exported
				}
				ls = ls.With(exported, ls.Get(name))
			}
			ls = ls.With(name, v)
		}
		ls, keep := Relabel(ls, rules)
		if !keep || len(ls) == 0 || len(s.Samples) == 0 {
			continue
		}
		var idx int
		for _, smp := range s.Samples {
			idx = sb.add(ls, smp)
		}
		for _, e := range b.Exemplars[i] {
			sb.exemplar(idx, e)
		}
	}
	return sb.finish()
}
