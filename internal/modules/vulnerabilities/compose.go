package vulnerabilities

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// ComposeEdit is how a service's image is changed: in the file itself, or
// in the variable the file takes it from (Value is then the variable's new
// value: the whole reference, or only the tag for image: name:${TAG}).
type ComposeEdit struct {
	Service  string `json:"service"`
	From     string `json:"from"`
	To       string `json:"to"`
	Variable string `json:"variable,omitempty"`
	Value    string `json:"value,omitempty"`
	Line     int    `json:"line"`
}

var (
	wholeVariable = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(?::?[-?])[^}]*)?\}$`)
	tagVariable   = regexp.MustCompile(`^([^$]+):\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(?::?[-?])[^}]*)?\}$`)
)

// setComposeImage changes a service's image to image, keeping the rest of
// the file as it was (comments, quoting, order). When the file takes the
// image from a variable, the file is left alone and the edit names the
// variable and its new value.
func setComposeImage(definition, service, image string) (string, ComposeEdit, error) {
	edit := ComposeEdit{Service: service, To: image}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
		return "", edit, fmt.Errorf("the Compose file does not parse: %w", err)
	}
	if len(doc.Content) == 0 {
		return "", edit, errors.New("the Compose file is empty")
	}
	services := mappingValue(doc.Content[0], "services")
	if services == nil {
		return "", edit, errors.New("the Compose file has no services")
	}
	svc := mappingValue(services, service)
	if svc == nil {
		return "", edit, fmt.Errorf("the Compose file has no service %s", service)
	}
	value := mappingValue(svc, "image")
	switch {
	case value == nil:
		return "", edit, fmt.Errorf("service %s has no image line (it may be built or extended); change it by hand", service)
	case value.Kind == yaml.AliasNode || value.Anchor != "":
		return "", edit, fmt.Errorf("service %s takes its image from a YAML anchor; change it by hand", service)
	case value.Kind != yaml.ScalarNode:
		return "", edit, fmt.Errorf("service %s has an invalid image", service)
	}
	edit.From, edit.Line = value.Value, value.Line
	if m := wholeVariable.FindStringSubmatch(value.Value); m != nil {
		edit.Variable, edit.Value = m[1], image
		return definition, edit, nil
	}
	if m := tagVariable.FindStringSubmatch(value.Value); m != nil {
		name, tag, digest := splitImage(image)
		if name != m[1] || tag == "" || digest != "" {
			return "", edit, fmt.Errorf("service %s sets only the tag of %s from %s, so it cannot run %s", service, m[1], m[2], image)
		}
		edit.Variable, edit.Value = m[2], tag
		return definition, edit, nil
	}
	if strings.Contains(value.Value, "$") {
		return "", edit, fmt.Errorf("service %s builds its image from variables (%s); change it by hand", service, value.Value)
	}
	// Replace the scalar where it stands.
	lines := strings.SplitAfter(definition, "\n")
	if value.Line < 1 || value.Line > len(lines) {
		return "", edit, errors.New("the image line was not found")
	}
	line := lines[value.Line-1]
	start := len(string([]rune(line)[:min(value.Column-1, len([]rune(line)))]))
	rest := line[start:]
	var end int
	switch value.Style {
	case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
		quote := rest[:1]
		close := strings.Index(rest[1:], quote)
		if close < 0 {
			return "", edit, errors.New("the image line spans several lines; change it by hand")
		}
		end = close + 2
		image = quote + image + quote
	case 0:
		end = len(rest)
		if i := strings.Index(rest, " #"); i >= 0 {
			end = i
		}
		end = len(strings.TrimRight(rest[:end], " \t\r\n"))
		if strings.TrimSpace(rest[:end]) != value.Value {
			return "", edit, errors.New("the image line spans several lines; change it by hand")
		}
	default:
		return "", edit, errors.New("the image is a block scalar; change it by hand")
	}
	lines[value.Line-1] = line[:start] + image + rest[end:]
	out := strings.Join(lines, "")
	// The result must still parse and say what was meant.
	var check yaml.Node
	if err := yaml.Unmarshal([]byte(out), &check); err != nil {
		return "", edit, fmt.Errorf("changing the image would break the file: %w", err)
	}
	if v := mappingValue(mappingValue(mappingValue(check.Content[0], "services"), service), "image"); v == nil || v.Value != edit.To {
		return "", edit, errors.New("changing the image did not give the expected file")
	}
	return out, edit, nil
}

// mappingValue is a mapping's value for a key, or nil.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
