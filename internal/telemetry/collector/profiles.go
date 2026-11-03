package collector

import (
	"net/url"
	"strings"
)

// Profiles. Collectors never hold a list of what to profile: they read it
// from Core (discovery.http at TargetsPath, with their own token), so a new
// Profile Target or container needs no new configuration. Core answers an
// empty list while no profile store is installed.

// TargetsPath is where collectors read their profiling targets.
const TargetsPath = "/ingest/v1/profile-targets"

// PprofPath is the prefix of Core's own pprof endpoints, for the Gateway.
const PprofPath = "/ingest/v1/pprof"

// Kinds of target lists at TargetsPath.
const (
	TargetsCore       = "core"       // Core itself (Gateway)
	TargetsHTTP       = "http"       // Profile Targets over http (Gateway)
	TargetsHTTPS      = "https"      // Profile Targets over https (Gateway)
	TargetsContainers = "containers" // a Server's containers, for eBPF (Profiler)
	TargetsScrape     = "scrape"     // a Server's containers that ask to be scraped (Profiler)
)

func (p Plan) coreScheme() string {
	if u, err := url.Parse(p.Core); err == nil {
		return u.Scheme
	}
	return "https"
}

// discovery writes a discovery.http reading one kind of target list.
func (w *alloyWriter) discovery(p Plan, label, kind string) {
	w.line("")
	w.line(`discovery.http %s {`, q(label))
	w.line("url              = %s", q(p.base()+TargetsPath+"?kind="+kind))
	w.line(`refresh_interval = "30s"`)
	w.line(`bearer_token     = sys.env("WMI_INGEST_TOKEN")`)
	w.tlsConfig(p)
	w.line("}")
}

func (w *alloyWriter) tlsConfig(p Plan) {
	if p.CA {
		w.line("tls_config {")
		w.line(`ca_pem = sys.env("WMI_CORE_CA")`)
		w.line("}")
	}
}

// scrape writes a pyroscope.scrape over a discovery's targets.
func (w *alloyWriter) scrape(label, from, scheme string, auth bool, p Plan, goOnly bool) {
	w.line("")
	w.line(`pyroscope.scrape %s {`, q(label))
	w.line("targets    = discovery.http.%s.targets", from)
	w.line("forward_to = [pyroscope.write.core.receiver]")
	w.line("scheme     = %s", q(scheme))
	if auth {
		w.line(`bearer_token = sys.env("WMI_INGEST_TOKEN")`)
		w.tlsConfig(p)
	}
	if goOnly {
		// Core doesn't record mutex or block profiles (that costs time on
		// every lock), so it serves none.
		w.line("profiling_config {")
		w.line("profile.mutex {")
		w.line("enabled = false")
		w.line("}")
		w.line("profile.block {")
		w.line("enabled = false")
		w.line("}")
		w.line("}")
	}
	w.line("}")
}

// write sends profiles to Core with the collector's own token.
func (w *alloyWriter) write(p Plan) {
	w.line("")
	w.line(`pyroscope.write "core" {`)
	w.line("endpoint {")
	w.line("url          = %s", q(p.base()))
	w.line(`bearer_token = sys.env("WMI_INGEST_TOKEN")`)
	w.tlsConfig(p)
	w.line("}")
	w.line("}")
}

// gatewayProfiles is the Gateway's part: Core's own profiles and the
// Profile Targets, over http and https.
func (w *alloyWriter) gatewayProfiles(p Plan) {
	w.line("")
	w.line("// Profiles: Core lists what to scrape.")
	w.discovery(p, "profile_core", TargetsCore)
	w.scrape("core", "profile_core", p.coreScheme(), true, p, true)
	for _, scheme := range []string{TargetsHTTP, TargetsHTTPS} {
		w.discovery(p, "profile_"+scheme, scheme)
		w.scrape("targets_"+scheme, "profile_"+scheme, scheme, false, p, false)
	}
	w.write(p)
}

// Profiler renders the configuration of the Alloy Profiler on one Server:
// eBPF CPU profiles of every process (containers labelled from inventory,
// host processes by executable) and pprof scrapes of the containers that
// ask for it. The Server comes from its token, never from the config.
func Profiler(p Plan) (string, error) {
	p.Signals, p.Syslog, p.SelfMetrics, p.Profiles = nil, "", false, true
	if err := p.Check(); err != nil {
		return "", err
	}
	w := &alloyWriter{}
	name := p.Name
	if name == "" {
		name = "a profiler"
	}
	w.line("// Rendered by WeManageIt for %s. WeManageIt replaces this file when it updates the profiler.", name)
	w.line("logging {")
	w.line(`level  = "info"`)
	w.line(`format = "logfmt"`)
	w.line("}")
	w.line("")
	w.line("// Containers, with their Stack and name, come from Core: no Docker socket.")
	w.discovery(p, "containers", TargetsContainers)
	w.line("")
	w.line(`discovery.process "host" { }`)
	w.line("")
	w.line("// Processes outside containers, named after their executable.")
	w.line(`discovery.relabel "host" {`)
	w.line("targets = discovery.process.host.targets")
	w.line("rule {")
	w.line(`source_labels = ["__container_id__"]`)
	w.line(`regex         = ".+"`)
	w.line(`action        = "drop"`)
	w.line("}")
	w.line("rule {")
	w.line(`source_labels = ["__meta_process_exe"]`)
	w.line(`regex         = ".*/([^/]+)"`)
	w.line(`target_label  = "service_name"`)
	w.line(`replacement   = "host/$1"`)
	w.line("}")
	w.line("}")
	w.line("")
	w.line(`pyroscope.ebpf "host" {`)
	w.line("targets    = array.concat(discovery.http.containers.targets, discovery.relabel.host.output)")
	w.line("forward_to = [pyroscope.write.core.receiver]")
	w.line("}")
	w.discovery(p, "scrape", TargetsScrape)
	w.scrape("containers", "scrape", "http", false, p, false)
	w.write(p)
	out := w.b.String()
	// Compose reads $ in the add-on's configs: content, so Alloy's "$1" is
	// written $$1.
	return strings.ReplaceAll(out, "$", "$$"), nil
}
