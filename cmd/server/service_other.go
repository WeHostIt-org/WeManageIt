//go:build !windows

package main

import "os"

// asService does nothing outside Windows: systemd and launchd run Core as
// an ordinary process and stop it with SIGTERM.
func asService(chan<- os.Signal) func() { return func() {} }
