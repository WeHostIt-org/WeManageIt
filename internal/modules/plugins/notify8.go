package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Plugin API 8: Notifications runs a plugin's poll, webhook and send
// handlers itself (docs/PLUGINS.md, "Notifications"). They act for nobody,
// need no plugin connection, get the source's or Channel's settings as
// arguments and reach only the hosts Notifications names.

// NotifyPlugin is an installed plugin with Notifications contributions.
type NotifyPlugin struct {
	ID        string
	Name      string
	Publisher string
	Version   string
	Notify    pluginkit.Notify
	// Setup holds the Markdown files the plugin's sources name.
	Setup map[string]string
}

// NotifyPlugins lists the installed plugins that add to Notifications.
func (m *Module) NotifyPlugins(ctx context.Context) ([]NotifyPlugin, error) {
	ps, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []NotifyPlugin{}
	for _, p := range ps {
		mf := p.Manifest
		if mf.API < 8 || mf.Contributes == nil || mf.Contributes.Notify == nil {
			continue
		}
		np := NotifyPlugin{ID: p.ID, Name: mf.Name, Publisher: mf.Publisher, Version: p.Version, Notify: *mf.Contributes.Notify, Setup: map[string]string{}}
		var b *pluginkit.Bundle
		for _, s := range np.Notify.Sources {
			if s.Setup == "" {
				continue
			}
			if b == nil {
				var packed []byte
				if err := m.DB.QueryRow(ctx, `SELECT bundle FROM plugins WHERE id=$1`, p.ID).Scan(&packed); err != nil {
					break
				}
				if b, err = pluginkit.Read(packed); err != nil {
					break
				}
			}
			if raw, ok := b.Files[s.Setup]; ok && len(raw) <= 64<<10 {
				np.Setup[s.Setup] = string(raw)
			}
		}
		out = append(out, np)
	}
	return out, nil
}

// NotifyRun is one handler run for Notifications.
type NotifyRun struct {
	Plugin  string
	Handler string
	Args    map[string]any
	// Hosts are the only hosts the handler may reach, as URLs or
	// host[:port]. None means no network at all.
	Hosts []string
	// Secrets are values scrubbed from any error the handler returns.
	Secrets []string
	// Digest, when set, is the SHA-256 the installed bundle must have.
	Digest string
}

// errNotifyHost is an egress setting that does not name one host.
var errNotifyHost = errors.New("an egress setting must be an http(s) address or a host name")

// NotifyHost turns an egress setting into host:port for the sandbox.
func NotifyHost(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || strings.ContainsAny(v, " *,") {
		return "", errNotifyHost
	}
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return "", errNotifyHost
		}
		return hostPort(u.Host, u.Scheme == "http"), nil
	}
	host := v
	if h, _, err := net.SplitHostPort(v); err == nil {
		host = h
	}
	if host == "" || strings.ContainsAny(host, "/?#@") {
		return "", errNotifyHost
	}
	return hostPort(v, false), nil
}

// RunNotify runs a plugin's Notifications handler. Errors never carry the
// run's secrets.
func (m *Module) RunNotify(ctx context.Context, run NotifyRun) (json.RawMessage, error) {
	return m.runForCore(ctx, run, "", 8)
}

// runForCore runs a handler for a part of Core, reaching only the run's
// hosts. contribution names what the handler serves, when only that part
// may run it.
func (m *Module) runForCore(ctx context.Context, run NotifyRun, contribution string, api int) (json.RawMessage, error) {
	var packed []byte
	if err := m.DB.QueryRow(ctx, `SELECT bundle FROM plugins WHERE id=$1`, run.Plugin).Scan(&packed); err != nil {
		return nil, errNotInstalled
	}
	// The bundle that runs is the one compared.
	if run.Digest != "" && pluginkit.SHA256(packed) != run.Digest {
		return nil, errors.New("The plugin changed since this rotation began")
	}
	b, err := pluginkit.Read(packed)
	if err != nil {
		return nil, err
	}
	mf := b.Manifest
	if mf.API < api {
		return nil, fmt.Errorf("%s needs plugin API %d for this", mf.Name, api)
	}
	h, ok := mf.Handlers[run.Handler]
	if !ok {
		return nil, fmt.Errorf("%s has no handler %q", mf.Name, run.Handler)
	}
	hosts := []string{}
	for _, v := range run.Hosts {
		hp, err := NotifyHost(v)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, hp)
	}
	tier := TierLocal
	_ = m.DB.QueryRow(ctx, `SELECT tier FROM plugins WHERE id=$1`, run.Plugin).Scan(&tier)
	inv := invocation{Purpose: "notify", ForCore: true, Tier: tier, Mode: h.Mode, NotifyHosts: hosts, Contribution: contribution}
	if contribution != "" {
		inv.Purpose = contribution
	}
	ctx = withInvocation(platform.WithUser(ctx, platform.User{}), inv)
	timeout := m.ReadTimeout
	if h.Mode != "read" {
		timeout = m.WriteTimeout
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := m.execute(ctx, b, run.Handler, h, run.Args, map[string]string{})
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if err != nil {
		return nil, handlerError(scrubNotify(err.Error(), run.Secrets))
	}
	return res.Result, nil
}

// handlerError is what a handler, or running it, said went wrong.
type handlerError string

func (e handlerError) Error() string { return string(e) }

// scrubNotify replaces secrets in a message.
func scrubNotify(msg string, secrets []string) string {
	for _, s := range secrets {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "••••")
		}
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}
