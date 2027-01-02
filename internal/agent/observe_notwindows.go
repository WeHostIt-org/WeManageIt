//go:build !windows

package agent

import "time"

func windowsMetrics(time.Time) []metric { return nil }
func windowsRelease() string            { return "" }
