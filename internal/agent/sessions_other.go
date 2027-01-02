//go:build !windows

package agent

import "wemanageit/internal/agentprotocol"

func windowsSessions() ([]agentprotocol.DeviceSession, error) { return nil, nil }
