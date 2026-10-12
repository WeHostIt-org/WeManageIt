//go:build !windows && !darwin

package main

func defaultPaths() (keyFile, identity, socket string) {
	return "/etc/wemanageit/enrollment.key", "/var/lib/wemanageit-agent/identity.json", "/var/run/docker.sock"
}
