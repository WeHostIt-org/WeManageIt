// Package integrations holds the one description of the objects people
// manage from Terraform, OpenTofu and Ansible. The provider's schemas and
// documentation and the collection's modules are generated from it, and a
// test checks it against the API contract, so the three cannot drift apart.
package integrations

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

//go:embed resources.json
var table []byte

// Version is the version of the provider and the collection. Raise it with
// each change to resources.json, and add a row to
// docs/MANAGE-FROM-CODE.md.
const Version = "0.3.0"

// Resource is one kind of object.
type Resource struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Doc   string `json:"doc"`
	// Since is the version that added it, when not 0.2.0.
	Since string `json:"since"`
	// Path is where objects are created (POST), or the one address of an
	// object that is only ever set (PUT) when Single names the field that
	// identifies it.
	Path   string `json:"path"`
	Single string `json:"single"`
	// List and Item are where objects are read, when not Path and Path/{id}.
	List string `json:"list"`
	Item string `json:"item"`
	// Read is item to read one object by its ID instead of from the list.
	Read string `json:"read"`
	// ID and Version are the answer's names for them.
	ID      string `json:"id"`
	Version string `json:"version"`
	// Unwrap names the object inside the answer to a creation.
	Unwrap string `json:"unwrap"`
	// Key is the field people know an object by, or Keys the fields that
	// tell it apart together.
	Key  string   `json:"key"`
	Keys []string `json:"keys"`
	// Link: the object joins two others, which its path names, and has no
	// ID of its own.
	Link *Link `json:"link"`
	// Gone is a flag of objects that count as deleted.
	Gone      string `json:"gone"`
	Immutable bool   `json:"immutable"`
	// Delete is empty to delete, none to only forget, reset to set nothing.
	Delete        string `json:"delete"`
	DeleteVersion bool   `json:"deleteVersion"`
	Special       string `json:"special"`
	// Input and Output are the contract's schemas. Ignore lists what Input
	// has and the integrations leave out on purpose.
	Input   string   `json:"input"`
	Output  string   `json:"output"`
	Ignore  []string `json:"ignore"`
	Fields  []Field  `json:"fields"`
	Returns *struct {
		Name string `json:"name"`
		Doc  string `json:"doc"`
	} `json:"returns"`
}

// Link is how an object that joins two others is made and found.
type Link struct {
	// Method and Path make it; Path is the resource's own when left out.
	Method string `json:"method"`
	Path   string `json:"path"`
	// List holds the links of the first object the path names: as the list
	// itself or, with In, as that part of the first object in a list.
	List string `json:"list"`
	In   string `json:"in"`
	// Match is the answer's name for the second object.
	Match string `json:"match"`
}

// Known is what an object is found by.
func (r Resource) Known() []string {
	switch {
	case r.Link != nil:
		out := []string{}
		for _, p := range strings.Split(r.Path, "/") {
			if strings.HasPrefix(p, "{") {
				out = append(out, strings.Trim(p, "{}"))
			}
		}
		return out
	case len(r.Keys) > 0:
		return r.Keys
	case r.Single != "":
		return []string{r.Single}
	case r.Key != "":
		return []string{r.Key}
	}
	return nil
}

// Field is one setting of an object.
type Field struct {
	Name string `json:"name"`
	// API is the contract's name when it differs.
	API string `json:"api"`
	// Kind is string, int, bool, strings or json; Shape tells a json
	// field's dict from its list, and a string that is a duration (5m).
	Kind     string   `json:"kind"`
	Shape    string   `json:"shape"`
	Doc      string   `json:"doc"`
	Required bool     `json:"required"`
	Default  any      `json:"default"`
	Choices  []string `json:"choices"`
	// Computed: the server decides when it is left out.
	Computed bool `json:"computed"`
	// Replace: changing it needs a new object.
	Replace bool `json:"replace"`
	// Secret: sent, never stored or read back.
	Secret bool `json:"secret"`
	// Merge: its parts go into the field of the same API name.
	Merge bool `json:"merge"`
	// InputOnly: sent and stored, never read back.
	InputOnly bool `json:"inputOnly"`
	// Path: part of the address, not of the body.
	Path bool `json:"path"`
	// Part: the answer lists objects, and this part of each is the value.
	Part string `json:"part"`
	// Hidden names the answer's list of parts the server does not show.
	Hidden string `json:"hidden"`
}

// APIName is the field's name in the contract.
func (f Field) APIName() string {
	if f.API != "" {
		return f.API
	}
	return f.Name
}

// Resources reads the table.
func Resources() []Resource {
	var out []Resource
	if err := json.Unmarshal(table, &out); err != nil {
		panic("resources.json: " + err.Error())
	}
	return out
}

type schema struct {
	Type       any               `json:"type"`
	Ref        string            `json:"$ref"`
	Properties map[string]schema `json:"properties"`
	Required   []string          `json:"required"`
}

type contract struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]schema `json:"schemas"`
	} `json:"components"`
}

func (s schema) kinds() []string {
	switch t := s.Type.(type) {
	case string:
		return []string{t}
	case []any:
		out := []string{}
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	return nil
}

// Drift lists where the table and an OpenAPI document disagree: addresses
// and fields that are gone or changed type, and settings the contract has
// that the table neither offers nor leaves out on purpose.
func Drift(openapi []byte) []string {
	var c contract
	if err := json.Unmarshal(openapi, &c); err != nil {
		return []string{"the contract cannot be read: " + err.Error()}
	}
	out := []string{}
	problem := func(r Resource, format string, args ...any) {
		out = append(out, r.Name+": "+fmt.Sprintf(format, args...))
	}
	has := func(r Resource, method, path string) {
		methods := map[string]json.RawMessage{}
		for p, m := range c.Paths {
			if shape(p) == shape(path) {
				methods = m
			}
		}
		if _, ok := methods[strings.ToLower(method)]; !ok {
			problem(r, "%s %s is not in the contract", method, path)
		}
	}
	wants := map[string][]string{"string": {"string"}, "int": {"integer", "number"}, "bool": {"boolean"}, "strings": {"array"}, "json": {"object", "array"}}
	for _, r := range Resources() {
		item := r.Path + "/{id}"
		switch {
		case r.Link != nil:
			has(r, r.Link.Method, first(r.Link.Path, r.Path))
			has(r, "GET", r.Link.List)
			item = r.Path
		case r.Special != "":
			has(r, "GET", r.Path)
			has(r, "PUT", r.Path)
		case r.Single != "":
			has(r, "PUT", r.Path)
			has(r, "GET", first(r.List, r.Item, r.Path))
			item = r.Path
		default:
			has(r, "POST", r.Path)
			if !r.Immutable {
				has(r, "PUT", item)
			}
			if r.Read == "item" {
				has(r, "GET", item)
			} else {
				has(r, "GET", r.Path)
			}
		}
		if r.Delete == "" && r.Special == "" {
			has(r, "DELETE", item)
		}
		in, ok := c.Components.Schemas[r.Input]
		if !ok && r.Input != "" {
			problem(r, "there is no schema %s", r.Input)
			continue
		}
		answer, ok := c.Components.Schemas[r.Output]
		if !ok {
			problem(r, "there is no schema %s", r.Output)
			continue
		}
		if r.Link != nil {
			if _, ok := answer.Properties[r.Link.Match]; !ok {
				problem(r, "%s has no %s", r.Output, r.Link.Match)
			}
		}
		offered := map[string]bool{first(r.Version, "version"): true, "id": true}
		for _, f := range r.Fields {
			if f.Path {
				continue
			}
			name := f.APIName()
			offered[name] = true
			p, ok := in.Properties[name]
			if !ok {
				problem(r, "%s has no %s", r.Input, name)
				continue
			}
			if kinds := p.kinds(); len(kinds) > 0 && !slices.ContainsFunc(kinds, func(k string) bool { return slices.Contains(wants[f.Kind], k) }) {
				problem(r, "%s.%s is %s, not %s", r.Input, name, strings.Join(kinds, " or "), f.Kind)
			}
			if r.Special == "" && !f.Secret && !f.InputOnly {
				if _, ok := answer.Properties[name]; !ok {
					problem(r, "%s has no %s", r.Output, name)
				}
			}
		}
		for _, name := range r.Ignore {
			if _, ok := in.Properties[name]; !ok {
				problem(r, "leaves out %s, which %s does not have", name, r.Input)
			}
			offered[name] = true
		}
		for _, name := range in.Required {
			if !offered[name] {
				problem(r, "%s needs %s", r.Input, name)
			}
		}
		for name := range in.Properties {
			if !offered[name] {
				problem(r, "%s has %s, which the integrations do not offer; add it to resources.json, as a field or under ignore", r.Input, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// shape is a path with its parameters' names removed.
func shape(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") {
			parts[i] = "{}"
		}
	}
	return strings.Join(parts, "/")
}

func first(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}
