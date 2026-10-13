package templates

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/params"
)

// whole matches a scalar that is exactly one parameter reference, which
// keeps the type of its value (a number stays a number).
var whole = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$`)

// Render substitutes parameter values into a Compose file or Kubernetes
// manifest. Substitution happens inside YAML scalars after parsing, so a
// value can never add keys, items or documents, whatever it contains.
// References to names that are not parameters stay for Compose.
func Render(definition string, values map[string]string) (string, error) {
	dec := yaml.NewDecoder(strings.NewReader(definition))
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	docs := 0
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("The definition is not valid YAML: %s", err)
		}
		if err = substitute(&doc, values); err != nil {
			return "", err
		}
		if err = enc.Encode(&doc); err != nil {
			return "", err
		}
		docs++
	}
	if docs == 0 {
		return "", errors.New("The definition is empty")
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func substitute(n *yaml.Node, values map[string]string) error {
	if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "$") {
		_, known := values[name(whole.FindStringSubmatch(n.Value))]
		out, _, err := params.Interpolate(n.Value, values, params.Options{Keep: true})
		if err != nil {
			return err
		}
		n.Value = out
		// A plain scalar that was exactly one parameter takes the type of
		// its value: numbers and booleans stay plain, anything else is a
		// string the encoder quotes as needed.
		if known && n.Style == 0 {
			n.Tag = "!!str"
			var probe any
			if yaml.Unmarshal([]byte(out), &probe) == nil {
				switch probe.(type) {
				case int, float64, bool:
					n.Tag = ""
				}
			}
		}
	}
	for _, c := range n.Content {
		if err := substitute(c, values); err != nil {
			return err
		}
	}
	return nil
}

func name(m []string) string {
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func yamlMarshal(v any) (string, error) {
	b, err := yaml.Marshal(v)
	return string(b), err
}
