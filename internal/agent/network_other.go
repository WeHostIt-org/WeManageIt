//go:build !linux

package agent

import "wemanageit/internal/agentprotocol"

func neighbours6(map[int]string) []agentprotocol.NetworkNeighbour { return nil }
