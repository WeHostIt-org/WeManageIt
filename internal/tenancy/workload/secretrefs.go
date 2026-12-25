package workload

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// SecretName is the name of one of a tenant's secrets.
var SecretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

var secretRef = regexp.MustCompile(`\$\{secret:([^}]*)\}`)

// HasSecretRefs says whether a Compose file may name secrets.
func HasSecretRefs(definition string) bool { return strings.Contains(definition, "${secret:") }

// ExpandSecrets puts values in place of ${secret:NAME} in the environment of
// a tenant's services, the only place it is read; anywhere else it stays,
// and the policy refuses it like every other variable. A value is always
// text, whatever it looks like, and its dollar signs are escaped, so it
// can add no key, no reference and no variable. The result still has to
// pass the policy (PrepareCompose). names are the secrets it uses, sorted.
func ExpandSecrets(definition string, value func(name string) (string, error)) (out string, names []string, err error) {
	if !HasSecretRefs(definition) {
		return definition, nil, nil
	}
	if len(definition) > MaxComposeBytes {
		return "", nil, refuse("Compose files larger than 256 KB")
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(definition), &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return "", nil, refuse("a Compose file that cannot be read")
	}
	expand := func(n *yaml.Node) error {
		if n.Kind != yaml.ScalarNode || !HasSecretRefs(n.Value) {
			return nil
		}
		var failed error
		n.Value = secretRef.ReplaceAllStringFunc(n.Value, func(ref string) string {
			name := secretRef.FindStringSubmatch(ref)[1]
			if !SecretName.MatchString(name) {
				failed = refuse("a secret's name other than letters, digits and underscores")
				return ref
			}
			v, err := value(name)
			if err != nil {
				failed = err
				return ref
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
			return strings.ReplaceAll(v, "$", "$$")
		})
		n.Tag, n.Style = "!!str", yaml.DoubleQuotedStyle
		return failed
	}
	services := get(doc.Content[0], "services")
	if services != nil && services.Kind == yaml.MappingNode {
		for i := 1; i < len(services.Content); i += 2 {
			env := get(services.Content[i], "environment")
			if env == nil {
				continue
			}
			for j, n := range env.Content {
				// A name is never expanded, only what it is set to.
				if env.Kind == yaml.MappingNode && j%2 == 0 {
					continue
				}
				if env.Kind == yaml.SequenceNode {
					if name, _, ok := strings.Cut(n.Value, "="); !ok || HasSecretRefs(name) {
						continue
					}
				}
				if err := expand(n); err != nil {
					return "", nil, err
				}
			}
		}
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if enc.Encode(&doc) != nil {
		return "", nil, refuse("a Compose file that cannot be read")
	}
	_ = enc.Close()
	slices.Sort(names)
	return b.String(), names, nil
}

// SecretRefs are the secrets a Compose file uses.
func SecretRefs(definition string) []string {
	_, names, _ := ExpandSecrets(definition, func(string) (string, error) { return "", nil })
	return names
}

// WithoutSecrets is the file with every secret empty, for work that needs
// no value: stopping a Stack, or listing its services.
func WithoutSecrets(definition string) string {
	out, _, err := ExpandSecrets(definition, func(string) (string, error) { return "", nil })
	if err != nil {
		return definition
	}
	return out
}
