//go:build !linux

package metrics

// process reports nothing outside Linux, where Core's container runs.
func process() []Sample { return nil }
