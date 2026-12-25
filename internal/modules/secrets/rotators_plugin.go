package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"wemanageit/internal/pluginkit"
)

// PluginRotator is a way to rotate that an installed plugin adds (plugin
// API 23): the provider makes the new value.
type PluginRotator struct {
	Plugin, Name, Digest string
	pluginkit.SecretRotator
}

// creator is a Rotator whose source makes the new value. The engine calls
// Create instead of Generate and Apply, after it noted that something
// outside may have changed.
type creator interface {
	Create(ctx context.Context, t Target) (string, error)
}

// pinKey is where a run keeps which plugin it began with, next to the
// policy's settings. No setting can have this name.
const pinKey = "@plugin"

// fromPlugin gets the value itself, and so does the provider: what the
// policy names counts as a place the value is shown to. Such a rotation
// waits for a second administrator whenever a reveal does.
type fromPlugin struct {
	m *Module
	p PluginRotator
}

func (x fromPlugin) Info() RotatorInfo {
	out := RotatorInfo{ID: pluginkit.NotifyKind(x.p.Plugin, x.p.ID), Label: x.p.Label, Description: strings.TrimSpace(x.p.Description + " From the plugin " + x.p.Name + "."), Overlap: true, Fields: []RotatorField{}, SentTo: x.p.Hosts, pin: x.p.Digest}
	for _, s := range x.p.Settings {
		out.Fields = append(out.Fields, RotatorField{Key: s.Name, Label: s.Label, Hint: s.Hint, Required: s.Required})
	}
	return out
}

func (x fromPlugin) Validate(c map[string]string) error { _, err := x.hosts(c); return err }

// hosts are the provider's, and those in settings that hold an address.
func (x fromPlugin) hosts(c map[string]string) ([]string, error) {
	out := append([]string{}, x.p.Hosts...)
	for _, s := range x.p.Settings {
		if !s.Egress {
			continue
		}
		u, err := url.Parse(c[s.Name])
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Host, "*, ") {
			return nil, errors.New(s.Label + " is an address that starts with https://")
		}
		out = append(out, "https://"+u.Host)
	}
	return out, nil
}

func (fromPlugin) Generate(map[string]string, string) (string, error) {
	return "", errors.New("the provider makes this value")
}

func (x fromPlugin) call(ctx context.Context, t Target, handler, value, with string) (json.RawMessage, error) {
	if x.m.RunRotator == nil {
		return nil, errors.New("plugins are unavailable")
	}
	hosts, err := x.hosts(t.Config)
	if err != nil {
		return nil, err
	}
	settings := map[string]string{}
	for _, s := range x.p.Settings {
		settings[s.Name] = t.Config[s.Name]
	}
	args := map[string]any{"settings": settings, "value": passwordOf(value)}
	if with != "" {
		args["with"] = passwordOf(with)
	}
	p := x.p
	p.Digest = t.Config[pinKey]
	return x.m.RunRotator(ctx, p, handler, args, hosts, []string{passwordOf(value), passwordOf(with)})
}

func (x fromPlugin) check(ctx context.Context, t Target, value string) error {
	_, err := x.call(ctx, t, x.p.Check, value, "")
	return err
}

func (x fromPlugin) Create(ctx context.Context, t Target) (string, error) {
	raw, err := x.call(ctx, t, x.p.Create, t.Old, "")
	if err != nil {
		return "", err
	}
	var made struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &made) != nil || strings.TrimSpace(made.Value) == "" || len(made.Value) > 16<<10 {
		return "", errors.New("the plugin did not answer with the new value")
	}
	return replacePassword(t.Old, made.Value), nil
}

func (x fromPlugin) Current(ctx context.Context, t Target) error { return x.check(ctx, t, t.Old) }
func (fromPlugin) Apply(context.Context, Target) error           { return nil }
func (x fromPlugin) Verify(ctx context.Context, t Target) error  { return x.check(ctx, t, t.New) }

// Revert ends the new value; the old one never stopped working. When it is
// not known, nothing here can end it.
func (x fromPlugin) Revert(ctx context.Context, t Target) error {
	if t.New == "" {
		return x.check(ctx, t, t.Old)
	}
	_, err := x.call(ctx, t, x.p.Revoke, t.New, t.Old)
	return err
}

func (x fromPlugin) Revoke(ctx context.Context, t Target) error {
	_, err := x.call(ctx, t, x.p.Revoke, t.Old, t.New)
	return err
}

// allRotators are the built-in ones and the plugins'. One whose plugin
// cannot be read now is left out.
func (m *Module) allRotators(ctx context.Context) []Rotator {
	out := append([]Rotator{}, m.rotators...)
	if m.PluginRotators != nil {
		list, _ := m.PluginRotators(ctx)
		for _, p := range list {
			out = append(out, fromPlugin{m, p})
		}
	}
	return out
}
