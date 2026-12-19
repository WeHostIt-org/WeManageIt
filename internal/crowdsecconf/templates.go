package crowdsecconf

import (
	"bytes"
	"errors"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Template kinds: the only configuration WeManageIt writes. Each renders
// one file, acquis.d/wmi-<name>.yaml, through the YAML encoder.
const (
	TemplateFile     = "acquisition-file"
	TemplateJournald = "acquisition-journald"
	TemplateDocker   = "acquisition-docker"
	// TemplateRemove removes one of WeManageIt's own acquisition files.
	TemplateRemove = "acquisition-remove"
)

// Template asks for one acquisition change.
type Template struct {
	Kind string `json:"kind"`
	// Name names the file: wmi-<name>.yaml in acquis.d.
	Name string `json:"name"`
	// Type is the log type label parsers pick the logs by (syslog, nginx).
	Type string `json:"type,omitempty"`
	// Paths are log files below /var/log (acquisition-file).
	Paths []string `json:"paths,omitempty"`
	// Unit is a systemd unit (acquisition-journald).
	Unit string `json:"unit,omitempty"`
	// Containers are container names (acquisition-docker).
	Containers []string `json:"containers,omitempty"`
	// SecretValue names the Shared Value holding a notification's webhook
	// address; HeaderValue the one holding its Authorization header
	// (notification-http, optional). The values themselves are never part
	// of a template or a plan.
	SecretValue string `json:"secretValue,omitempty"`
	HeaderValue string `json:"headerValue,omitempty"`
}

var (
	templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	labelType    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	unitName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@_.:-]{0,127}$`)
	containerRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	logSegment   = regexp.MustCompile(`^[A-Za-z0-9_.*@+-]{1,100}$`)
	// sharedName is a Shared Value's name.
	sharedName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// TemplatePath is the relative path of a template's file.
func TemplatePath(name string) (string, error) {
	if !templateName.MatchString(name) {
		return "", errors.New("Name the source in lower-case letters, digits and dashes, up to 40")
	}
	return "acquis.d/wmi-" + name + ".yaml", nil
}

// OwnFile reports whether rel is one of WeManageIt's acquisition files.
func OwnFile(rel string) bool {
	name, ok := strings.CutPrefix(rel, "acquis.d/wmi-")
	if !ok {
		return false
	}
	name, ok = strings.CutSuffix(name, ".yaml")
	return ok && templateName.MatchString(name)
}

// logPath checks a log file path: absolute, clean, below /var/log, plain
// segments (a * glob is allowed, ".." never).
func logPath(p string) error {
	if !strings.HasPrefix(p, "/var/log/") || path.Clean(p) != p || len(p) > 300 {
		return errors.New("Log files are absolute paths below /var/log")
	}
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if seg == "." || seg == ".." || !logSegment.MatchString(seg) {
			return errors.New("Log file paths use letters, digits, dots, dashes, underscores and *")
		}
	}
	return nil
}

// acquisition is the document a template writes; the field order is the
// file's.
type acquisition struct {
	Source           string            `yaml:"source,omitempty"`
	Filenames        []string          `yaml:"filenames,omitempty"`
	JournalctlFilter []string          `yaml:"journalctl_filter,omitempty"`
	ContainerName    []string          `yaml:"container_name,omitempty"`
	Labels           map[string]string `yaml:"labels"`
}

// Render checks a template and renders its file. Remove renders nothing:
// content is nil.
func Render(t Template) (rel string, content []byte, err error) {
	if rel, err = TemplatePath(t.Name); err != nil {
		return "", nil, err
	}
	if t.Kind == TemplateRemove {
		return rel, nil, nil
	}
	if !labelType.MatchString(t.Type) {
		return "", nil, errors.New("The type is a label such as syslog or nginx: lower-case letters, digits, dashes and underscores")
	}
	doc := acquisition{Labels: map[string]string{"type": t.Type}}
	switch t.Kind {
	case TemplateFile:
		if len(t.Paths) == 0 || len(t.Paths) > 20 {
			return "", nil, errors.New("Give 1 to 20 log files")
		}
		for _, p := range t.Paths {
			if err := logPath(p); err != nil {
				return "", nil, err
			}
		}
		doc.Source, doc.Filenames = "file", t.Paths
	case TemplateJournald:
		if !unitName.MatchString(t.Unit) {
			return "", nil, errors.New("Give a systemd unit such as ssh.service")
		}
		doc.Source, doc.JournalctlFilter = "journalctl", []string{"_SYSTEMD_UNIT=" + t.Unit}
	case TemplateDocker:
		if len(t.Containers) == 0 || len(t.Containers) > 20 {
			return "", nil, errors.New("Give 1 to 20 container names")
		}
		for _, c := range t.Containers {
			if !containerRe.MatchString(c) {
				return "", nil, errors.New("Container names use letters, digits, dots, dashes and underscores")
			}
		}
		doc.Source, doc.ContainerName = "docker", t.Containers
	default:
		return "", nil, errors.New("Unknown template")
	}
	var buf bytes.Buffer
	buf.WriteString(OwnHeader)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", nil, err
	}
	_ = enc.Close()
	return rel, buf.Bytes(), nil
}

// Notification templates: one notification plugin's configuration,
// notifications/wmi-<name>.yaml, rendered through the YAML encoder. The
// secret (the webhook address, a header) is never part of the template:
// it names a Shared Value, resolved by Core only when the plan is applied
// and written straight into the file (mode 0600). Plans show the file's
// keys only.
const (
	TemplateNotifyHTTP   = "notification-http"
	TemplateNotifySlack  = "notification-slack"
	TemplateNotifyRemove = "notification-remove"
)

// NotifyPath is the relative path of a notification template's file.
func NotifyPath(name string) (string, error) {
	if !templateName.MatchString(name) {
		return "", errors.New("Name the notification in lower-case letters, digits and dashes, up to 40")
	}
	return "notifications/wmi-" + name + ".yaml", nil
}

// OwnNotification reports whether rel is one of WeManageIt's notification
// files.
func OwnNotification(rel string) bool {
	name, ok := strings.CutPrefix(rel, "notifications/wmi-")
	if !ok {
		return false
	}
	name, ok = strings.CutSuffix(name, ".yaml")
	return ok && templateName.MatchString(name)
}

// IsNotification reports whether a template kind is a notification one.
func IsNotification(kind string) bool {
	return kind == TemplateNotifyHTTP || kind == TemplateNotifySlack || kind == TemplateNotifyRemove
}

// PluginName is the name profiles.yaml refers to a WeManageIt notification by.
func PluginName(name string) string { return "wmi-" + name }

// notification is the document a notification template writes.
type notification struct {
	Type     string            `yaml:"type"`
	Name     string            `yaml:"name"`
	LogLevel string            `yaml:"log_level"`
	Format   string            `yaml:"format"`
	URL      string            `yaml:"url,omitempty"`
	Method   string            `yaml:"method,omitempty"`
	Headers  map[string]string `yaml:"headers,omitempty"`
	Webhook  string            `yaml:"webhook,omitempty"`
}

// Fixed message formats (CrowdSec's own Go templates): never taken from
// input.
const (
	httpFormat  = "{{.|toJson}}\n"
	slackFormat = "{{range . -}}\n{{$alert := . -}}\n{{range .Decisions -}}\n{{.Value}} will get {{.Type}} for the next {{.Duration}} for triggering {{.Scenario}}.\n{{end -}}\n{{end -}}\n"
)

// SecretValues are the resolved secrets a notification template needs.
type SecretValues struct {
	URL    string
	Header string
}

// webhookURL checks a webhook address: https only, no user name or
// password in it, no spaces or control characters.
func webhookURL(raw string) error {
	if len(raw) > 2000 || strings.ContainsAny(raw, " \t\r\n\x00") {
		return errors.New("The webhook address in the Shared Value is not a plain URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("The webhook address in the Shared Value must be an https URL without a user name or password in it")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalMulticast() || metadataAddr(ip) {
			return errors.New("The webhook address in the Shared Value points at a loopback, link-local or cloud metadata address")
		}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata" || strings.HasPrefix(host, "metadata.") || strings.HasSuffix(host, ".internal") {
		return errors.New("The webhook address in the Shared Value names a local or cloud metadata host")
	}
	return nil
}

// metadataAddr reports the cloud metadata addresses outside link-local
// ranges (AWS's IPv6 one, Alibaba's 100.100.100.200).
func metadataAddr(ip netip.Addr) bool {
	return ip == netip.MustParseAddr("fd00:ec2::254") || ip == netip.MustParseAddr("100.100.100.200")
}

// RenderNotification checks a notification template and renders its file
// with the secrets given; with masked true every secret is Mask (for the
// plan's view). Remove renders nothing.
func RenderNotification(t Template, sec SecretValues, masked bool) (rel string, content []byte, err error) {
	if rel, err = NotifyPath(t.Name); err != nil {
		return "", nil, err
	}
	if t.Kind == TemplateNotifyRemove {
		return rel, nil, nil
	}
	if !sharedName.MatchString(t.SecretValue) {
		return "", nil, errors.New("Choose the Shared Value that holds the webhook address")
	}
	if t.HeaderValue != "" && (!sharedName.MatchString(t.HeaderValue) || t.Kind != TemplateNotifyHTTP) {
		return "", nil, errors.New("Choose the Shared Value that holds the Authorization header")
	}
	if masked {
		sec = SecretValues{URL: "https://" + Mask, Header: Mask}
	} else {
		if err := webhookURL(sec.URL); err != nil {
			return "", nil, err
		}
		if len(sec.Header) > 4000 || strings.ContainsAny(sec.Header, "\r\n\x00") {
			return "", nil, errors.New("The Authorization header in the Shared Value is not one line")
		}
	}
	doc := notification{Name: PluginName(t.Name), LogLevel: "info"}
	switch t.Kind {
	case TemplateNotifyHTTP:
		doc.Type, doc.Format, doc.URL, doc.Method = "http", httpFormat, sec.URL, "POST"
		doc.Headers = map[string]string{"Content-Type": "application/json"}
		if t.HeaderValue != "" {
			doc.Headers["Authorization"] = sec.Header
		}
	case TemplateNotifySlack:
		doc.Type, doc.Format, doc.Webhook = "slack", slackFormat, sec.URL
	default:
		return "", nil, errors.New("Unknown template")
	}
	var buf bytes.Buffer
	buf.WriteString(OwnHeader)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", nil, err
	}
	_ = enc.Close()
	return rel, buf.Bytes(), nil
}

// OwnHeader starts every file WeManageIt writes from a template; a file
// named like one of its own without it is not WeManageIt's.
const OwnHeader = "# Written by WeManageIt. Change it from the Server's CrowdSec tab.\n"
