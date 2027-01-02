//go:build !windows

package winps

import "os/exec"

func shell() string { return "" }

func hide(*exec.Cmd) {}
