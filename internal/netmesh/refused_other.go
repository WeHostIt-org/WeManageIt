//go:build !windows

package netmesh

func refusedByHost(error) bool { return false }
