package actions

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Schema is an Action's inputs as a subset of JSON Schema: types, titles,
// descriptions, defaults, required fields, enums, formats, bounds, and
// nested objects and arrays. Extensions start with x-wmi-.
type Schema struct {
	Type        string             `json:"type,omitempty"`
	Title       string             `json:"title,omitempty"`
	Description string             `json:"description,omitempty"`
	Default     any                `json:"default,omitempty"`
	Enum        []any              `json:"enum,omitempty"`
	Format      string             `json:"format,omitempty"`
	Minimum     *float64           `json:"minimum,omitempty"`
	Maximum     *float64           `json:"maximum,omitempty"`
	MinLength   *int               `json:"minLength,omitempty"`
	MaxLength   *int               `json:"maxLength,omitempty"`
	Pattern     string             `json:"pattern,omitempty"`
	Properties  map[string]*Schema `json:"properties,omitempty"`
	Required    []string           `json:"required,omitempty"`
	Items       *Schema            `json:"items,omitempty"`
	// Order lists an object's properties in the order to show them, and for
	// a script's main function, the order to pass them.
	Order []string `json:"x-wmi-order,omitempty"`
	// Resource makes a field a picker: secret (a Shared configuration value,
	// whose value the run receives) or a resource kind (its ID).
	Resource string `json:"x-wmi-resource,omitempty"`
	// Inferred marks a property read from the script's main function.
	Inferred bool `json:"x-wmi-inferred,omitempty"`
	// Main marks the root of a script whose main function takes the inputs.
	Main bool `json:"x-wmi-main,omitempty"`
}

var (
	propertyName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$`)
	types        = []string{"string", "number", "integer", "boolean", "object", "array"}
	// Formats are the string formats the generated form knows.
	Formats = []string{"", "date", "date-time", "time", "email", "uri", "textarea", "password", "code", "file"}
	// ResourceKinds are what pickers can choose.
	ResourceKinds = []string{"secret", "environment", "stack", "repository", "checkout", "build", "procedure", "action", "schedule", "registry"}
)

const maxSchema = 64 << 10

// check validates a schema's own shape.
func (s *Schema) check(path string, depth int) error {
	if depth > 8 {
		return errors.New("Inputs nest at most 8 levels deep")
	}
	if s.Type != "" && !slices.Contains(types, s.Type) {
		return fmt.Errorf("%s: unknown type %q", path, s.Type)
	}
	if !slices.Contains(Formats, s.Format) {
		return fmt.Errorf("%s: unknown format %q", path, s.Format)
	}
	if t, ok := strings.CutPrefix(s.Resource, "connection:"); ok {
		if !connectionType.MatchString(t) {
			return fmt.Errorf("%s: name a resource type: connection:<type>", path)
		}
	} else if s.Resource != "" && !slices.Contains(ResourceKinds, s.Resource) {
		return fmt.Errorf("%s: unknown resource %q", path, s.Resource)
	}
	if s.Format == "file" && s.Type != "object" {
		return fmt.Errorf("%s: file inputs are objects ({s3: key})", path)
	}
	if s.Pattern != "" {
		if _, err := regexp.Compile(s.Pattern); err != nil {
			return fmt.Errorf("%s: invalid pattern", path)
		}
	}
	if utf8.RuneCountInString(s.Title) > 120 || utf8.RuneCountInString(s.Description) > 1000 {
		return fmt.Errorf("%s: keep titles to 120 and descriptions to 1000 characters", path)
	}
	for name, p := range s.Properties {
		if !propertyName.MatchString(name) {
			return fmt.Errorf("%s: invalid input name %q", path, name)
		}
		if p == nil {
			return fmt.Errorf("%s.%s: empty definition", path, name)
		}
		if err := p.check(path+"."+name, depth+1); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := s.Items.check(path+"[]", depth+1); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks a stored schema.
func (s *Schema) Validate() error {
	if s == nil {
		return nil
	}
	if b, _ := json.Marshal(s); len(b) > maxSchema {
		return errors.New("Keep the inputs schema under 64 KiB")
	}
	if s.Type != "" && s.Type != "object" {
		return errors.New("The inputs schema is an object")
	}
	return s.check("inputs", 0)
}

// Empty reports whether the schema declares no inputs.
func (s *Schema) Empty() bool { return s == nil || len(s.Properties) == 0 }

// Names lists an object's properties in display order.
func (s *Schema) Names() []string {
	out := []string{}
	for _, n := range s.Order {
		if _, ok := s.Properties[n]; ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	rest := []string{}
	for n := range s.Properties {
		if !slices.Contains(out, n) {
			rest = append(rest, n)
		}
	}
	slices.Sort(rest)
	return append(out, rest...)
}

// Apply fills defaults and checks values against the schema, returning the
// arguments to run with. Arguments the schema does not declare pass
// through unchanged.
func (s *Schema) Apply(args map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range args {
		out[k] = v
	}
	if s.Empty() {
		return out, nil
	}
	var problems []string
	s.apply(out, "", &problems)
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return out, nil
}

func (s *Schema) apply(obj map[string]any, path string, problems *[]string) {
	for _, name := range s.Names() {
		p := s.Properties[name]
		label := strings.TrimPrefix(path+"."+name, ".")
		v, ok := obj[name]
		if (!ok || v == nil) && p.Default != nil {
			obj[name], v, ok = p.Default, p.Default, true
		}
		if !ok || v == nil {
			if slices.Contains(s.Required, name) {
				*problems = append(*problems, label+" is required")
			}
			continue
		}
		if v, problem := p.value(v, label, problems); problem != "" {
			*problems = append(*problems, problem)
		} else {
			obj[name] = v
		}
	}
}

// value checks one value, converting integral numbers for integer fields.
func (p *Schema) value(v any, label string, problems *[]string) (any, string) {
	// A connection resource, by reference or picked by name, is resolved
	// when the run starts; its shape is the resource type's.
	if s, ok := v.(string); ok && (strings.HasPrefix(s, ResourcePrefix) || strings.HasPrefix(p.Resource, "connection:")) {
		return v, ""
	}
	switch p.Type {
	case "string":
		s, ok := v.(string)
		if !ok {
			return v, label + " must be text"
		}
		if p.MinLength != nil && utf8.RuneCountInString(s) < *p.MinLength {
			return v, fmt.Sprintf("%s must be at least %d characters", label, *p.MinLength)
		}
		if p.MaxLength != nil && utf8.RuneCountInString(s) > *p.MaxLength {
			return v, fmt.Sprintf("%s must be at most %d characters", label, *p.MaxLength)
		}
		if p.Pattern != "" {
			if re, err := regexp.Compile(p.Pattern); err == nil && !re.MatchString(s) {
				return v, label + " does not match the expected pattern"
			}
		}
	case "number", "integer":
		n, ok := v.(float64)
		if !ok {
			if i, isInt := v.(int); isInt {
				n, ok = float64(i), true
			}
		}
		if !ok {
			return v, label + " must be a number"
		}
		if p.Type == "integer" && n != math.Trunc(n) {
			return v, label + " must be a whole number"
		}
		if p.Minimum != nil && n < *p.Minimum {
			return v, fmt.Sprintf("%s must be at least %v", label, *p.Minimum)
		}
		if p.Maximum != nil && n > *p.Maximum {
			return v, fmt.Sprintf("%s must be at most %v", label, *p.Maximum)
		}
		v = n
	case "boolean":
		if _, ok := v.(bool); !ok {
			return v, label + " must be true or false"
		}
	case "object":
		o, ok := v.(map[string]any)
		if !ok {
			return v, label + " must be an object"
		}
		if key, _ := o["s3"].(string); p.Format == "file" && key == "" {
			return v, label + " must be a file: {s3: key}"
		}
		p.apply(o, label, problems)
	case "array":
		a, ok := v.([]any)
		if !ok {
			return v, label + " must be a list"
		}
		if p.Items != nil {
			for i, item := range a {
				if item == nil {
					continue
				}
				if fixed, problem := p.Items.value(item, fmt.Sprintf("%s[%d]", label, i), problems); problem != "" {
					return v, problem
				} else {
					a[i] = fixed
				}
			}
		}
	}
	if len(p.Enum) > 0 && !slices.ContainsFunc(p.Enum, func(e any) bool { return fmt.Sprint(e) == fmt.Sprint(v) }) {
		return v, label + " must be one of the listed values"
	}
	return v, ""
}

// ResourcePrefix starts a reference to a connection resource by name, in
// arguments and in a SQL Action's connection.
const ResourcePrefix = "$res:"

// connectionType is a resource type's name.
var connectionType = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// ResourcePickers lists the top-level inputs that pick a connection
// resource (x-wmi-resource: connection:<type>); their values are resource
// names, which runs receive resolved.
func (s *Schema) ResourcePickers() []string {
	out := []string{}
	if s.Empty() {
		return out
	}
	for _, n := range s.Names() {
		if strings.HasPrefix(s.Properties[n].Resource, "connection:") {
			out = append(out, n)
		}
	}
	return out
}

// Secrets lists the top-level inputs that pick Shared configuration values.
func (s *Schema) Secrets() []string {
	out := []string{}
	if s.Empty() {
		return out
	}
	for _, n := range s.Names() {
		if s.Properties[n].Resource == "secret" {
			out = append(out, n)
		}
	}
	return out
}

// InferSchema merges a script's parameters into its inputs, as saving does.
func InferSchema(runtime, script string, current *Schema) *Schema {
	params, main := Infer(runtime, script)
	merged := Merge(current, params, main)
	if !main && len(merged.Properties) == 0 {
		return nil
	}
	return merged
}

// Merge updates a schema from a script's main function: parameters keep
// their customizations (titles, descriptions, formats, enums, pickers,
// defaults set by hand and whether they are required); new parameters
// appear; removed ones go. Inputs added by hand stay when the script has
// no main function.
func Merge(current *Schema, params []Param, main bool) *Schema {
	out := &Schema{Type: "object", Properties: map[string]*Schema{}, Main: main}
	if current == nil {
		current = &Schema{}
	}
	if !main {
		for name, p := range current.Properties {
			if !p.Inferred {
				out.Properties[name] = p
			}
		}
		for _, n := range current.Order {
			if _, ok := out.Properties[n]; ok {
				out.Order = append(out.Order, n)
			}
		}
		for _, r := range current.Required {
			if _, ok := out.Properties[r]; ok {
				out.Required = append(out.Required, r)
			}
		}
		return out
	}
	for _, param := range params {
		p, known := current.Properties[param.Name]
		if !known || p == nil {
			p = &Schema{}
		}
		p.Inferred = true
		if param.Type != "" {
			p.Type = param.Type
		}
		if param.Items != "" {
			if p.Items == nil {
				p.Items = &Schema{}
			}
			p.Items.Type = param.Items
		}
		if len(param.Enum) > 0 {
			p.Enum = param.Enum
		}
		if param.Format != "" && p.Format == "" {
			p.Format = param.Format
		}
		if p.Default == nil && param.Default != nil {
			p.Default = param.Default
		}
		out.Properties[param.Name] = p
		out.Order = append(out.Order, param.Name)
		switch {
		case known && slices.Contains(current.Required, param.Name):
			out.Required = append(out.Required, param.Name)
		case !known && !param.Optional && param.Default == nil:
			out.Required = append(out.Required, param.Name)
		}
	}
	return out
}
