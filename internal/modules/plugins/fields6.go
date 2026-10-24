package plugins

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/pluginkit"
)

// API 6 connection fields: lists (whose items may name egress, item 34),
// selects taking several values (an egress pattern's values, item 20) and
// fields shown only for some values (when, item 31); and cidr fields in
// dialogs and forms, checked again before a handler runs (item 46).

// shownByWhen says whether a connection field is shown for the values:
// every field its when names has one of the listed values.
func shownByWhen(f pluginkit.Field, values map[string]string) bool {
	for id, allowed := range f.When {
		got := pluginkit.SelectValues(values[id])
		if !slices.ContainsFunc(got, func(v string) bool { return slices.Contains(allowed, v) }) {
			return false
		}
	}
	return true
}

// checkConnectionValue checks one API 6 connection value: a list's JSON
// items, or a multiple select's values. It returns the value to save.
func checkConnectionValue(f pluginkit.Field, v string) (string, error) {
	switch {
	case f.Type == "list":
		var items []map[string]any
		if err := json.Unmarshal([]byte(v), &items); err != nil {
			return "", fmt.Errorf("%s is a list of items", f.Label)
		}
		max := f.Max
		if max == 0 {
			max = 10
		}
		if len(items) < f.Min || len(items) > max {
			return "", fmt.Errorf("%s takes %d to %d items", f.Label, f.Min, max)
		}
		known := map[string]pluginkit.Field{}
		for _, x := range f.Fields {
			known[x.ID] = x
		}
		out := []map[string]any{}
		for i, item := range items {
			clean := map[string]any{}
			for k, raw := range item {
				x, ok := known[k]
				if !ok {
					return "", fmt.Errorf("%s item %d has no field %q", f.Label, i+1, k)
				}
				s := strings.TrimSpace(fmt.Sprint(raw))
				if raw == nil || s == "" {
					continue
				}
				if len(s) > 2048 {
					return "", fmt.Errorf("%s item %d: %s is too long", f.Label, i+1, x.Label)
				}
				val, err := itemValue(x, s)
				if err != nil {
					return "", fmt.Errorf("%s item %d: %v", f.Label, i+1, err)
				}
				clean[k] = val
			}
			for _, x := range f.Fields {
				if _, set := clean[x.ID]; x.Required && !set {
					return "", fmt.Errorf("%s item %d: %s is required", f.Label, i+1, x.Label)
				}
			}
			out = append(out, clean)
		}
		raw, _ := json.Marshal(out)
		return string(raw), nil
	case f.Type == "select" && f.Multiple:
		chosen := pluginkit.SelectValues(v)
		if len(chosen) == 1 && strings.Contains(chosen[0], ",") && !strings.HasPrefix(strings.TrimSpace(v), "[") {
			chosen = strings.Split(chosen[0], ",")
		}
		out := []string{}
		for _, c := range chosen {
			c = strings.TrimSpace(c)
			if c == "" || slices.Contains(out, c) {
				continue
			}
			if !slices.ContainsFunc(f.Options, func(o pluginkit.Option) bool { return o.Value == c }) {
				return "", fmt.Errorf("Choose options of %s; %q is not one", f.Label, c)
			}
			out = append(out, c)
		}
		raw, _ := json.Marshal(out)
		return string(raw), nil
	}
	return v, nil
}

// itemValue checks one value of a list item.
func itemValue(x pluginkit.Field, s string) (any, error) {
	switch x.Type {
	case "url":
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return nil, fmt.Errorf("%s must be an http or https address", x.Label)
		}
		return strings.TrimRight(s, "/"), nil
	case "fingerprint":
		fp := pluginkit.Fingerprint(s)
		if fp == "" {
			return nil, fmt.Errorf("%s must be a SHA-256 certificate fingerprint", x.Label)
		}
		return fp, nil
	case "number":
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("%s must be a number", x.Label)
		}
		return n, nil
	case "boolean":
		if s != "true" && s != "false" {
			return nil, fmt.Errorf("%s must be true or false", x.Label)
		}
		return s == "true", nil
	case "select":
		if !slices.ContainsFunc(x.Options, func(o pluginkit.Option) bool { return o.Value == s }) {
			return nil, fmt.Errorf("Choose one of the options for %s", x.Label)
		}
	}
	return s, nil
}

// connectionValue6 gives handlers a list as objects and a multiple
// select as a list.
func connectionValue6(f pluginkit.Field, v string) (any, bool) {
	switch {
	case f.Type == "list":
		items := pluginkit.ListValue(v)
		if items == nil {
			items = []map[string]any{}
		}
		return items, true
	case f.Type == "select" && f.Multiple:
		vals := pluginkit.SelectValues(v)
		if vals == nil {
			vals = []string{}
		}
		return vals, true
	}
	return nil, false
}

// handlerFields are the fields whose values reach a handler from the
// page: its actions' and forms' fields, and the filters of tables and
// charts it fills.
func handlerFields(m *pluginkit.Manifest, handler string) []pluginkit.Field {
	var out []pluginkit.Field
	if m.Page == nil {
		return out
	}
	var walk func([]pluginkit.View)
	walk = func(views []pluginkit.View) {
		for _, v := range views {
			if v.Type == "form" && v.Handler == handler {
				out = append(out, v.Fields...)
			}
			if v.Source == handler {
				out = append(out, v.Filters...)
			}
			for _, a := range append(append([]pluginkit.Action{}, v.Toolbar...), v.Actions...) {
				if a.Handler == handler {
					out = append(out, a.Fields...)
				}
			}
			if v.Detail != nil {
				walk(v.Detail.Sections)
			}
		}
	}
	for _, t := range m.Page.Tabs {
		walk(t.Sections)
	}
	return out
}

// checkCallFields checks what Core can of a page call's input before the
// handler runs: cidr fields (API 6) hold prefixes, and only the whole
// address space when the field allows it.
func checkCallFields(m *pluginkit.Manifest, handler string, args map[string]any) error {
	for _, f := range handlerFields(m, handler) {
		if f.Type != "cidr" {
			continue
		}
		v, ok := args[f.ID]
		if !ok || v == nil {
			continue
		}
		var list []string
		switch x := v.(type) {
		case string:
			if f.Multiple {
				for _, s := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '\n' }) {
					list = append(list, s)
				}
			} else {
				list = []string{x}
			}
		case []any:
			if !f.Multiple {
				return fmt.Errorf("%s takes one prefix", f.Label)
			}
			for _, e := range x {
				s, ok := e.(string)
				if !ok {
					return fmt.Errorf("%s takes prefixes such as 10.0.0.0/24", f.Label)
				}
				list = append(list, s)
			}
		default:
			return fmt.Errorf("%s takes prefixes such as 10.0.0.0/24", f.Label)
		}
		for _, s := range list {
			if strings.TrimSpace(s) == "" {
				continue
			}
			if err := pluginkit.CheckCIDR(s, f.AllowAll); err != nil {
				return fmt.Errorf("%s: %v", f.Label, err)
			}
		}
	}
	return nil
}
