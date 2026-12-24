package uptime

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// targetKey names the spec settings that pick where a check connects
// (url, hostname, port, grpc.url, auth.tokenUrl, kafka.brokers, …); a
// change there is a new destination for the monitor's stored secrets.
var targetKey = regexp.MustCompile(`(?i)(url|host|hostname|port|brokers|server|servers|endpoint|address)$`)

// checkTargets lists a spec's destination settings, top level and one level
// down, URLs reduced to scheme, host and port.
func checkTargets(spec map[string]any) map[string]string {
	out := map[string]string{}
	var walk func(prefix string, m map[string]any, depth int)
	walk = func(prefix string, m map[string]any, depth int) {
		for k, v := range m {
			if child, ok := v.(map[string]any); ok {
				if depth == 0 {
					walk(k+".", child, 1)
				}
				continue
			}
			if targetKey.MatchString(k) {
				if s := checkTarget(v); s != "" {
					out[prefix+k] = s
				}
			}
		}
	}
	walk("", spec, 0)
	return out
}

func checkTarget(v any) string {
	switch t := v.(type) {
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		if strings.Contains(s, "://") {
			if u, err := url.Parse(s); err == nil {
				return u.Scheme + "://" + strings.TrimSuffix(u.Host, ".")
			}
		}
		return strings.TrimSuffix(s, ".")
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			parts = append(parts, checkTarget(x))
		}
		return strings.Join(parts, ",")
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// keptAcrossHosts lists the stored secrets an update would keep (left empty
// and not cleared) although the monitor now connects somewhere else than
// oldSpec did: they must be entered again, so a secret is never sent to a
// host it was not entered for. For a journey another proxy is another place
// as well.
func keptAcrossHosts(oldSpec json.RawMessage, oldProxy *string, in *MonitorInput, stored map[string]any) []string {
	if len(stored) == 0 {
		return nil
	}
	old, next := map[string]any{}, map[string]any{}
	_ = json.Unmarshal(oldSpec, &old)
	if len(in.Spec) > 0 && string(in.Spec) != "null" {
		_ = json.Unmarshal(in.Spec, &next)
	}
	given := splitSecrets(next)
	splitSecrets(old)
	if isJourney(in.Type) {
		return journeyKept(old, next, given, stored, in.ClearSecrets, deref(oldProxy) != deref(in.ProxyID))
	}
	a, b := checkTargets(old), checkTargets(next)
	if len(a) == len(b) && func() bool {
		for k, v := range a {
			if b[k] != v {
				return false
			}
		}
		return true
	}() {
		return nil
	}
	kept := []string{}
	for k := range stored {
		if _, ok := given[k]; !ok && !slices.Contains(in.ClearSecrets, k) {
			kept = append(kept, k)
		}
	}
	slices.Sort(kept)
	return kept
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
