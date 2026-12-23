//go:build linux

package agent

import (
	"syscall"

	"wemanageit/internal/agentprotocol"
)

// neighbours6 asks the kernel for its IPv6 neighbours, which /proc does not
// show.
func neighbours6(names map[int]string) []agentprotocol.NetworkNeighbour {
	b, err := syscall.NetlinkRIB(syscall.RTM_GETNEIGH, syscall.AF_INET6)
	if err != nil {
		return nil
	}
	msgs, err := syscall.ParseNetlinkMessage(b)
	if err != nil {
		return nil
	}
	list := [][]byte{}
	for _, m := range msgs {
		if m.Header.Type == syscall.RTM_NEWNEIGH {
			list = append(list, m.Data)
		}
	}
	return parseNeighbours(list, names)
}
