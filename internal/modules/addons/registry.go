package addons

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// The Registry add-on (WMI-3558) is zot. WeManageIt renders its
// configuration from what was chosen: who may sign in, which tags its
// clean-up keeps and whether it scans what it holds.

// RegistryUser is the account the Registry add-on is made with. It may
// push, pull and delete; nobody else may sign in.
const RegistryUser = "wemanageit"

// RegistryAccount is what Registries saves for an installation.
type RegistryAccount struct {
	Deployment string
	Name       string
	Address    string // host[:port], as images name it
	Username   string
	Password   string
}

type (
	keepTags struct {
		Patterns                []string `json:"patterns"`
		MostRecentlyPushedCount int      `json:"mostRecentlyPushedCount,omitempty"`
		PushedWithin            string   `json:"pushedWithin,omitempty"`
		PulledWithin            string   `json:"pulledWithin,omitempty"`
	}
	retentionPolicy struct {
		Repositories    []string   `json:"repositories"`
		DeleteReferrers bool       `json:"deleteReferrers"`
		DeleteUntagged  bool       `json:"deleteUntagged"`
		KeepTags        []keepTags `json:"keepTags,omitempty"`
	}
)

// signatureTags are how signatures, attestations and component lists of an
// image are stored as tags: zot drops those of deleted images itself, so
// they neither count as tags nor go on their own.
const signatureTags = `^sha256-[a-f0-9]{64}\.(sig|att|sbom)$`

var keepTag = regexp.MustCompile(`^[A-Za-z0-9_*][A-Za-z0-9_.*-]{0,127}$`)

// ProvideRegistry fills in the Registry add-on's configuration. save is
// told of the installation, to save it under Registries.
func ProvideRegistry(in Provision, save func(ctx context.Context, a RegistryAccount)) (Provided, error) {
	host, err := registryHost(in.Values["BASE_URL"])
	if err != nil {
		return Provided{}, err
	}
	config, err := registryConfig(in.Values)
	if err != nil {
		return Provided{}, err
	}
	password := in.Values["PASSWORD"]
	// bcrypt reads 72 bytes at most.
	if len(password) < 16 || len(password) > 72 {
		return Provided{}, &inputError{"Password: enter 16 to 72 characters, or leave it empty to generate one"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Provided{}, err
	}
	out := Provided{Values: map[string]string{"REGISTRY_CONFIG": config, "REGISTRY_USERS": RegistryUser + ":" + string(hash)}}
	if save != nil {
		out.Installed = func(ctx context.Context, deployment string) {
			save(ctx, RegistryAccount{Deployment: deployment, Name: in.Name, Address: host, Username: RegistryUser, Password: password})
		}
	}
	return out, nil
}

// registryHost is the host[:port] images on the registry are named by.
func registryHost(base string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", &inputError{"Address: enter an https address without a path, such as https://registry.example.com"}
	}
	return strings.ToLower(strings.TrimSuffix(u.Host, ":443")), nil
}

// registryConfig is zot's configuration as JSON.
func registryConfig(v map[string]string) (string, error) {
	number := func(name, label string, min, max int) (int, error) {
		n, err := strconv.Atoi(strings.TrimSpace(v[name]))
		if err != nil || n < min || n > max {
			return 0, &inputError{fmt.Sprintf("%s: enter %d to %d", label, min, max)}
		}
		return n, nil
	}
	newest, err := number("KEEP_NEWEST", "Newest tags kept", 1, 10000)
	if err != nil {
		return "", err
	}
	days, err := number("KEEP_DAYS", "Days a tag is kept", 1, 3650)
	if err != nil {
		return "", err
	}
	untagged, err := number("UNTAGGED_DAYS", "Days an untagged image is kept", 1, 3650)
	if err != nil {
		return "", err
	}
	always, err := tagPatterns(v["KEEP_TAGS"])
	if err != nil {
		return "", err
	}
	hours := func(d int) string { return strconv.Itoa(d*24) + "h" }
	policy := retentionPolicy{Repositories: []string{"**"}}
	switch v["CLEANUP"] {
	case "off":
	case "preview", "on":
		policy.DeleteReferrers, policy.DeleteUntagged = true, true
		policy.KeepTags = []keepTags{{Patterns: append([]string{signatureTags}, always...)},
			{Patterns: []string{".*"}, MostRecentlyPushedCount: newest, PushedWithin: hours(days), PulledWithin: hours(days)}}
	default:
		return "", &inputError{"Clean up old images: choose off, preview or on"}
	}
	search := map[string]any{"enable": true}
	switch v["SCAN"] {
	case "on":
		search["cve"] = map[string]any{"updateInterval": "24h"}
	case "off":
	default:
		return "", &inputError{"Scan for vulnerabilities: choose on or off"}
	}
	raw, err := json.MarshalIndent(map[string]any{
		"distSpecVersion": "1.1.1",
		"storage": map[string]any{
			"rootDirectory": "/var/lib/registry", "dedupe": true, "gc": true, "gcDelay": "2h", "gcInterval": "1h",
			"retention": map[string]any{"dryRun": v["CLEANUP"] == "preview", "delay": hours(untagged), "policies": []retentionPolicy{policy}},
		},
		"http": map[string]any{
			"address": "0.0.0.0", "port": "5000", "externalUrl": strings.TrimRight(strings.TrimSpace(v["BASE_URL"]), "/"),
			// Docker's own image format, which docker push still sends.
			"compat": []string{"docker2s2"},
			"auth":   map[string]any{"htpasswd": map[string]any{"path": "/etc/wmi/htpasswd"}, "failDelay": 2},
			"accessControl": map[string]any{
				"repositories": map[string]any{"**": map[string]any{"defaultPolicy": []string{}, "anonymousPolicy": []string{}}},
				"adminPolicy":  map[string]any{"users": []string{RegistryUser}, "actions": []string{"read", "create", "update", "delete"}},
			},
		},
		"log":        map[string]any{"level": "info"},
		"extensions": map[string]any{"search": search, "ui": map[string]any{"enable": true}},
	}, "", "  ")
	return string(raw), err
}

// tagPatterns turns tags separated by commas, with * for anything, into the
// regular expressions zot matches tags by.
func tagPatterns(s string) ([]string, error) {
	out := []string{}
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if !keepTag.MatchString(t) || len(out) >= 50 {
			return nil, &inputError{"Tags always kept: enter up to 50 tags separated by commas, such as latest, v*"}
		}
		out = append(out, "^"+strings.ReplaceAll(regexp.QuoteMeta(t), `\*`, ".*")+"$")
	}
	return out, nil
}
