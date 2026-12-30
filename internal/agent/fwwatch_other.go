//go:build !linux

package agent

import "context"

func watchRuleset(_ context.Context, changed chan<- struct{}) { close(changed) }
