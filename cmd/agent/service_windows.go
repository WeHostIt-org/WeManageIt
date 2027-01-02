package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"

	"wemanageit/internal/winagent"
)

func serviceMain(args []string) int { return winagent.Main(args) }

// asService runs the agent under the Windows service manager when that
// started it: it reports Running, ends the returned context on Stop and
// Shutdown, and writes the log to agent.log beside the identity file. The
// returned function says that the agent has stopped.
func asService(ctx context.Context, identity string) (context.Context, func()) {
	if !winagent.IsService() {
		return ctx, func() {}
	}
	if log, err := winagent.OpenLog(filepath.Join(filepath.Dir(identity), "agent.log")); err == nil {
		slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	}
	if exe, err := os.Executable(); err == nil {
		winagent.Sweep(exe)
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &service{cancel: cancel, stopped: make(chan struct{})}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if err := svc.Run(winagent.ServiceName, s); err != nil {
			slog.Error("The service manager cannot be answered", "error", err)
			cancel()
		}
	}()
	return ctx, func() {
		close(s.stopped)
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
		}
	}
}

type service struct {
	cancel  func()
	stopped chan struct{}
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	stopping := false
	for {
		select {
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 40000}
				stopping = true
				s.cancel()
			}
		case <-s.stopped:
			if stopping {
				return false, 0
			}
			// It ended by itself: the recovery actions start it again.
			return true, 1
		}
	}
}
