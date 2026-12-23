//go:build !linux

package agent

func readClock() (bool, float64, float64, error) { return false, 0, 0, errNothing }
