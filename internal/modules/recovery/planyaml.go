package recovery

import (
	"bytes"
	"errors"
	"io"

	"gopkg.in/yaml.v3"
)

// planKind names the YAML form of a plan, so another file is refused.
const planKind = "wemanageit.recovery-plan/v1"

// Limits of a YAML import: its size, how deep it nests and how many nodes
// it has, checked before it is decoded.
const (
	maxYAMLBytes = 512 << 10
	maxYAMLDepth = 12
	maxYAMLNodes = 50000
)

// PlanFile is a plan as YAML, for keeping plans in Git. It holds
// references by ID and never a secret.
type PlanFile struct {
	Kind         string        `yaml:"kind"`
	Name         string        `yaml:"name"`
	Description  string        `yaml:"description,omitempty"`
	Variables    []Variable    `yaml:"variables"`
	Environments []Environment `yaml:"environments"`
	Stages       []Stage       `yaml:"stages"`
	ParallelRuns bool          `yaml:"parallelRuns,omitempty"`
}

// ExportYAML writes a plan as YAML.
func ExportYAML(name, description string, d Definition) ([]byte, error) {
	f := PlanFile{Kind: planKind, Name: name, Description: description, Variables: d.Variables, Environments: d.Environments, Stages: d.Stages, ParallelRuns: d.ParallelRuns}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ImportYAML reads a plan from YAML: one document of at most 512 KiB, at
// most 12 levels deep, without anchors or aliases, with only known fields
// and known step types. The definition is normalized (normalize); its
// references are not checked here.
func ImportYAML(raw []byte) (PlanFile, error) {
	if len(raw) > maxYAMLBytes {
		return PlanFile{}, planErr("The file is larger than 512 KiB")
	}
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&root); err != nil {
		return PlanFile{}, planErr("The file is not valid YAML")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return PlanFile{}, planErr("The file holds more than one document")
	}
	nodes := 0
	if err := walk(&root, 0, &nodes); err != nil {
		return PlanFile{}, err
	}
	var f PlanFile
	strict := yaml.NewDecoder(bytes.NewReader(raw))
	strict.KnownFields(true)
	if err := strict.Decode(&f); err != nil {
		return PlanFile{}, planErr("The file does not describe a recovery plan: %s", yamlReason(err))
	}
	if f.Kind != planKind {
		return PlanFile{}, planErr("The file is not a WeManageIt recovery plan (kind %s)", planKind)
	}
	d := Definition{Variables: f.Variables, Environments: f.Environments, Stages: f.Stages, ParallelRuns: f.ParallelRuns}
	if err := normalize(&d); err != nil {
		return PlanFile{}, err
	}
	f.Variables, f.Environments, f.Stages = d.Variables, d.Environments, d.Stages
	return f, nil
}

// walk checks a node tree's depth and size, and refuses anchors and
// aliases (which can make a small file expand without bound).
func walk(n *yaml.Node, depth int, count *int) error {
	*count++
	switch {
	case *count > maxYAMLNodes:
		return planErr("The file is too large")
	case depth > maxYAMLDepth:
		return planErr("The file nests deeper than %d levels", maxYAMLDepth)
	case n.Kind == yaml.AliasNode || n.Anchor != "":
		return planErr("The file uses YAML anchors or aliases, which plans do not allow")
	}
	for _, c := range n.Content {
		if err := walk(c, depth+1, count); err != nil {
			return err
		}
	}
	return nil
}

// yamlReason is a decode error's first line, without the library prefix.
func yamlReason(err error) string {
	msg := err.Error()
	msg = trimPrefix(msg, "yaml: unmarshal errors:\n  ")
	msg = trimPrefix(msg, "yaml: ")
	if i := bytes.IndexByte([]byte(msg), '\n'); i > 0 {
		msg = msg[:i]
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

func trimPrefix(s, p string) string {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return s
}
