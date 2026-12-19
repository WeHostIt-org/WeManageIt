package crowdsecconf

import (
	"bytes"
	"errors"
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
}

var (
	templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	labelType    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	unitName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@_.:-]{0,127}$`)
	containerRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	logSegment   = regexp.MustCompile(`^[A-Za-z0-9_.*@+-]{1,100}$`)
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
	buf.WriteString("# Written by WeManageIt. Change it from the Server's CrowdSec tab.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", nil, err
	}
	_ = enc.Close()
	return rel, buf.Bytes(), nil
}
