//go:build probe_lean

package probe

import (
	"context"
	"errors"
)

// Agents drive only a remote browser: they never start one, so neither that
// nor the proxy it would go through is in their build.

var errRemoteOnly = errors.New("an agent needs the address of a remote browser")

func localBrowser(context.Context, *Env, ...string) (*cdpConn, error) { return nil, errRemoteOnly }

func (n *pageNet) listen() error { return errRemoteOnly }
