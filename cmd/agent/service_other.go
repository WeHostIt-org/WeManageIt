//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
)

// asService is for Windows; systemd and containers stop the agent with a
// signal.
func asService(ctx context.Context, _ string) (context.Context, func()) {
	return ctx, func() {}
}

func serviceMain([]string) int {
	fmt.Fprintln(os.Stderr, "The service command is for Windows; on Linux use install.sh")
	return 2
}
