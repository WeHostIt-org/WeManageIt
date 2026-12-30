//go:build !linux

package agent

import "errors"

func forgetConnections() error { return errors.New("only Linux can do that") }
