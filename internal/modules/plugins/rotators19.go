package plugins

import (
	"context"
	"encoding/json"
	"errors"

	"wemanageit/internal/pluginkit"
)

// Plugin API 19: ways to rotate a provider's token (pluginkit/api19.go).
// Secrets Management runs the handlers itself, for nobody, without a
// connection, and only where the rotator says.

// rotatorRun is the contribution of a run that was given a secret to
// rotate. Its plugin could keep the secret anywhere it may write, so such a
// run only reads the plugin's own data (rotatorReads), and what it writes
// to its log is dropped.
const rotatorRun = "secretRotator"

var rotatorReads = map[string]bool{"store.get": true, "store.list": true, "secrets.get": true}

// SecretRotator is an installed plugin's way to rotate a secret.
type SecretRotator struct {
	Plugin, Name string
	// Digest is the installed plugin's. A rotation goes on only with the
	// one it began with.
	Digest  string
	Rotator pluginkit.SecretRotator
}

// SecretRotators lists them.
func (m *Module) SecretRotators(ctx context.Context) ([]SecretRotator, error) {
	ps, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []SecretRotator{}
	for _, p := range ps {
		for _, r := range p.Manifest.SecretRotators() {
			out = append(out, SecretRotator{Plugin: p.ID, Name: p.Manifest.Name, Digest: p.Digest, Rotator: r})
		}
	}
	return out, nil
}

// RunSecretRotator runs one of a rotator's handlers. hosts are the only
// ones it reaches. What the handler says when it fails is not passed on: it
// can hold the value in any form, also a new one that Core never saw.
func (m *Module) RunSecretRotator(ctx context.Context, plugin, digest, handler string, args map[string]any, hosts, secrets []string) (json.RawMessage, error) {
	var installed string
	if err := m.DB.QueryRow(ctx, `SELECT digest FROM plugins WHERE id=$1`, plugin).Scan(&installed); err != nil {
		return nil, errNotInstalled
	}
	if installed != digest {
		return nil, errors.New("The plugin changed since this rotation began")
	}
	out, err := m.runForCore(ctx, NotifyRun{Plugin: plugin, Handler: handler, Args: args, Hosts: hosts, Secrets: secrets}, rotatorRun, 19)
	var said handlerError
	if errors.As(err, &said) {
		return nil, errors.New("The plugin's " + handler + " handler failed. Its message is not shown, because it can hold the secret: look at the provider")
	}
	return out, err
}
