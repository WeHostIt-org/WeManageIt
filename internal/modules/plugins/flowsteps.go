package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Flow steps (API 4): a plugin's read or write handler as a step type of
// Flows, named plugin:<plugin>:<step>. Core checks the step's inputs
// against the declared fields before the call and its result against the
// declared outputs after it, runs it as the administrator running the
// Flow, and records it in Activity as plugin.call.

// flowStep finds the plugin and step a reference names.
func (m *Module) flowStep(ctx context.Context, ref string) (*Installed, pluginkit.FlowStep, error) {
	rest, ok := strings.CutPrefix(ref, "plugin:")
	plugin, step, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 {
		return nil, pluginkit.FlowStep{}, fmt.Errorf("%q is not a plugin step (plugin:<plugin>:<step>)", ref)
	}
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		b, ok := m.builtin(ctx, plugin)
		if !ok {
			return nil, pluginkit.FlowStep{}, fmt.Errorf("The plugin for step %q is not installed", ref)
		}
		p = *builtinInstalled(plugin, b)
	}
	s, ok := p.Manifest.FlowStep(step)
	if !ok || p.Manifest.API < 4 {
		return nil, pluginkit.FlowStep{}, fmt.Errorf("%s has no Flow step %q", p.Manifest.Name, step)
	}
	return &p, s, nil
}

// CheckFlowStep says whether a Flow step reference names an installed
// plugin's step, and finds the connection it names.
func (m *Module) CheckFlowStep(ctx context.Context, ref, connection string) error {
	p, _, err := m.flowStep(ctx, ref)
	if err != nil {
		return err
	}
	_, err = m.stepConnection(ctx, p, connection)
	return err
}

// stepConnection resolves a step's connection, by ID or name.
func (m *Module) stepConnection(ctx context.Context, p *Installed, connection string) (string, error) {
	if !p.Manifest.Connection.Multiple {
		if connection != "" {
			return "", fmt.Errorf("%s has one connection; leave the step's connection empty", p.Manifest.Name)
		}
		return "", nil
	}
	if connection == "" {
		return "", fmt.Errorf("Choose one of %s's connections for the step", p.Manifest.Name)
	}
	if b, ok := m.builtin(ctx, p.ID); ok && p.Source == "core" {
		return b.Connection(ctx, connection)
	}
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM plugin_connections WHERE plugin=$1 AND (id::text=$2 OR name=$2) ORDER BY id::text=$2 DESC LIMIT 1`, p.ID, connection).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("%s has no connection %q", p.Manifest.Name, connection)
	}
	return id, nil
}

// RunFlowStep runs a plugin's Flow step for a Flow run as actor, who must
// be an active administrator. run names the Flow run and step, for
// Activity.
func (m *Module) RunFlowStep(ctx context.Context, actor platform.User, ref, connection string, args map[string]any, run string) (any, error) {
	p, s, err := m.flowStep(ctx, ref)
	if err != nil {
		return nil, err
	}
	var u platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND role='admin'`, actor.ID).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return nil, errors.New("Plugin steps run for an active administrator; whoever started this run is not one")
	}
	conn, err := m.stepConnection(ctx, p, connection)
	if err != nil {
		return nil, err
	}
	in, err := stepInputs(s.Inputs, args)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.Label, err)
	}
	if b, ok := m.builtin(ctx, p.ID); ok && p.Source == "core" {
		// Core does this step itself now; it audits the call.
		out, err := runBuiltin(platform.WithUser(ctx, u), b, u, conn, s.Handler, in)
		if err == nil {
			err = stepOutputs(s.Outputs, out)
			if err != nil {
				err = fmt.Errorf("%s returned %v", s.Label, err)
			}
		}
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	ctx = platform.WithUser(withInvocation(ctx, invocation{Connection: conn, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}}), u)
	res, err := m.Run(ctx, p.ID, s.Handler, in)
	outcome := "success"
	var out any
	switch {
	case err != nil:
		outcome = "failure: " + err.Error()
	case res.Error != "":
		err = errors.New(res.Error)
		outcome = "failure: " + res.Error
	default:
		if err = json.Unmarshal(res.Result, &out); err == nil {
			err = stepOutputs(s.Outputs, out)
		}
		if err != nil {
			err = fmt.Errorf("%s returned %v", s.Label, err)
			outcome = "failure: " + err.Error()
		}
	}
	if len(outcome) > 300 {
		outcome = outcome[:300]
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "plugin.call", Resource: p.ID + "/" + s.Handler, Outcome: outcome,
		Details: map[string]any{"flowStep": ref, "run": run, "connection": m.connectionName(ctx, p, conn)}})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// stepInputs checks a step's inputs against its fields: required ones
// are given, values have the field's type, select values are options,
// and nothing undeclared is passed. API 5 adds multiple selects (a list,
// or comma-separated text), lists of objects checked item by item, code,
// and fields left out while their when does not match.
func stepInputs(fields []pluginkit.Field, args map[string]any) (map[string]any, error) {
	known := map[string]bool{}
	for _, f := range fields {
		known[f.ID] = true
	}
	for k := range args {
		if !known[k] {
			return nil, fmt.Errorf("the step takes no input %q", k)
		}
	}
	out := map[string]any{}
	for _, f := range fields {
		if !shown(f, out) {
			continue
		}
		v, ok := args[f.ID]
		if !ok || v == nil || v == "" {
			if f.Default != nil {
				v, ok = f.Default, true
			} else if f.Required {
				return nil, fmt.Errorf("%s is required", f.Label)
			} else {
				continue
			}
		}
		v, err := stepValue(f, v)
		if err != nil {
			return nil, err
		}
		out[f.ID] = v
	}
	return out, nil
}

// shown says whether a field's when matches the values before it.
func shown(f pluginkit.Field, values map[string]any) bool {
	for id, want := range f.When {
		var got []string
		switch v := values[id].(type) {
		case []string:
			got = v
		case string:
			got = []string{v}
		case bool:
			got = []string{strconv.FormatBool(v)}
		case float64:
			got = []string{strconv.FormatFloat(v, 'f', -1, 64)}
		}
		match := false
		for _, g := range got {
			for _, w := range want {
				match = match || g == w
			}
		}
		if !match {
			return false
		}
	}
	return true
}

func stepValue(f pluginkit.Field, v any) (any, error) {
	switch {
	case f.Type == "number":
		switch n := v.(type) {
		case float64:
			return n, nil
		case string:
			x, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, fmt.Errorf("%s must be a number", f.Label)
			}
			return x, nil
		}
		return nil, fmt.Errorf("%s must be a number", f.Label)
	case f.Type == "boolean":
		switch b := v.(type) {
		case bool:
			return b, nil
		case string:
			if b != "true" && b != "false" {
				return nil, fmt.Errorf("%s must be true or false", f.Label)
			}
			return b == "true", nil
		}
		return nil, fmt.Errorf("%s must be true or false", f.Label)
	case f.Type == "select" && f.Multiple:
		var list []any
		switch x := v.(type) {
		case []any:
			list = x
		case string:
			for _, part := range strings.Split(x, ",") {
				if part = strings.TrimSpace(part); part != "" {
					list = append(list, part)
				}
			}
		default:
			return nil, fmt.Errorf("%s must be a list of its options", f.Label)
		}
		chosen := []string{}
		for _, e := range list {
			s, ok := e.(string)
			if !ok || !isOption(f, s) {
				return nil, fmt.Errorf("%s must be a list of its options", f.Label)
			}
			chosen = append(chosen, s)
		}
		if f.Required && len(chosen) == 0 {
			return nil, fmt.Errorf("%s is required", f.Label)
		}
		return chosen, nil
	case f.Type == "list":
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a list of objects", f.Label)
		}
		least, most := f.Min, f.Max
		if f.Required && least == 0 {
			least = 1
		}
		if most == 0 {
			most = 100
		}
		if len(list) < least || len(list) > most {
			return nil, fmt.Errorf("%s takes %d to %d items", f.Label, least, most)
		}
		items := []any{}
		for i, e := range list {
			obj, ok := e.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s item %d must be an object", f.Label, i+1)
			}
			item, err := stepInputs(f.Fields, obj)
			if err != nil {
				return nil, fmt.Errorf("%s item %d: %w", f.Label, i+1, err)
			}
			items = append(items, item)
		}
		return items, nil
	}
	s, isString := v.(string)
	if !isString {
		switch n := v.(type) {
		case float64:
			s = strconv.FormatFloat(n, 'f', -1, 64)
		case bool:
			s = strconv.FormatBool(n)
		default:
			return nil, fmt.Errorf("%s must be text", f.Label)
		}
	}
	if len(s) > 64<<10 {
		return nil, fmt.Errorf("%s is too long", f.Label)
	}
	if f.Type == "select" && !isOption(f, s) {
		return nil, fmt.Errorf("%s must be one of its options", f.Label)
	}
	return s, nil
}

func isOption(f pluginkit.Field, v string) bool {
	for _, o := range f.Options {
		if o.Value == v {
			return true
		}
	}
	return false
}

// stepOutputs checks a step's result against its declared outputs.
func stepOutputs(outputs []pluginkit.Output, result any) error {
	if len(outputs) == 0 {
		return nil
	}
	obj, ok := result.(map[string]any)
	if !ok {
		return errors.New("no object with its outputs")
	}
	for _, o := range outputs {
		v, ok := obj[o.Key]
		if !ok || v == nil {
			return fmt.Errorf("no %s (%s)", o.Label, o.Key)
		}
		good := false
		switch o.Type {
		case "string":
			_, good = v.(string)
		case "number":
			_, good = v.(float64)
		case "boolean":
			_, good = v.(bool)
		case "object":
			_, good = v.(map[string]any)
		case "list":
			_, good = v.([]any)
		}
		if !good {
			return fmt.Errorf("%s (%s) that is not a %s", o.Label, o.Key, o.Type)
		}
	}
	return nil
}
