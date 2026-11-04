package ingest

import (
	"net/url"
	"strings"

	"wemanageit/internal/telemetry/model"
)

// Target relabelling follows Prometheus: a discovered target is a label set
// with __address__, __scheme__, __metrics_path__, job and any __meta_*
// labels discovery added; relabel_configs rewrite it before the scrape.
// What remains decides where the scrape goes and which labels its series
// carry: labels starting with "__" are dropped (except __param_*, which
// become query parameters), and instance defaults to the address.
const (
	AddressLabel     = "__address__"
	SchemeLabel      = "__scheme__"
	MetricsPathLabel = "__metrics_path__"
	paramPrefix      = "__param_"
)

// ResolvedTarget is a target after relabelling.
type ResolvedTarget struct {
	Address string // host:port
	Scheme  string
	Path    string
	Params  url.Values
	// Labels are the target labels the scrape adds to every series,
	// including job and instance.
	Labels map[string]string
}

// URL is where the scrape goes.
func (t ResolvedTarget) URL() string {
	u := url.URL{Scheme: t.Scheme, Host: t.Address, Path: t.Path}
	if len(t.Params) > 0 {
		u.RawQuery = t.Params.Encode()
	}
	return u.String()
}

// RelabelTarget applies target relabel rules to a discovered target. keep
// is false when a rule dropped it or it is left without a usable address.
func RelabelTarget(in map[string]string, rules []RelabelConfig) (ResolvedTarget, bool) {
	ls, keep := Relabel(model.FromMap(in), rules)
	if !keep {
		return ResolvedTarget{}, false
	}
	m := ls.Map()
	t := ResolvedTarget{Address: m[AddressLabel], Scheme: m[SchemeLabel], Path: m[MetricsPathLabel], Labels: map[string]string{}}
	if t.Scheme == "" {
		t.Scheme = "http"
	}
	if t.Path == "" {
		t.Path = "/metrics"
	}
	if t.Address == "" || strings.ContainsAny(t.Address, "/?#@ ") || (t.Scheme != "http" && t.Scheme != "https") || !strings.HasPrefix(t.Path, "/") {
		return ResolvedTarget{}, false
	}
	for k, v := range m {
		if name, ok := strings.CutPrefix(k, paramPrefix); ok && name != "" {
			if t.Params == nil {
				t.Params = url.Values{}
			}
			t.Params.Set(name, v)
			continue
		}
		if strings.HasPrefix(k, "__") || model.Reserved(k) || !validLabelName(k) {
			continue
		}
		t.Labels[k] = v
	}
	if t.Labels["instance"] == "" {
		t.Labels["instance"] = t.Address
	}
	return t, true
}

// DiscoveredTarget is a target before relabelling.
func DiscoveredTarget(address, scheme, path, job string, meta map[string]string) map[string]string {
	m := map[string]string{AddressLabel: address, SchemeLabel: scheme, MetricsPathLabel: path, "job": job}
	for k, v := range meta {
		m[k] = v
	}
	return m
}

// ApplyTarget merges target labels into scraped series (honouring or
// renaming clashes like Prometheus) and applies metric relabelling, for
// exposition text scraped elsewhere (agent-side scrapes).
func ApplyTarget(b Batch, labels map[string]string, honor bool, rules []RelabelConfig) Batch {
	tl := map[string]string{}
	for k, v := range labels {
		if !model.Reserved(k) && validLabelName(k) {
			tl[k] = v
		}
	}
	return applyTarget(b, tl, honor, rules)
}
