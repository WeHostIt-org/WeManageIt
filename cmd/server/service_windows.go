package main

import (
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows/svc"
)

// asService runs Core under the Windows service manager when the service
// manager started it: it reports Running, turns Stop and Shutdown into a
// signal on quit, and writes Core's log to core.log in the data directory
// (a service has no console). It returns the function main calls once Core
// has stopped, which reports the service stopped.
func asService(quit chan<- os.Signal) func() {
	is, err := svc.IsWindowsService()
	if err != nil || !is {
		return func() {}
	}
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		if f, err := os.OpenFile(filepath.Join(dir, "core.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			os.Stderr = f
			log.SetOutput(f)
		}
	}
	stopped, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		_ = svc.Run(serviceName, &service{quit: quit, stopped: stopped})
	}()
	return func() {
		close(stopped)
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
		}
	}
}

type service struct {
	quit    chan<- os.Signal
	stopped chan struct{}
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				// Core finishes running work and closes its listeners within
				// about 15 seconds.
				status <- svc.Status{State: svc.StopPending, WaitHint: 30000}
				select {
				case s.quit <- syscall.SIGTERM:
				default:
				}
				<-s.stopped
				return false, 0
			}
		case <-s.stopped:
			// Core stopped on its own, after an error: the service manager's
			// recovery actions restart it.
			return false, 1
		}
	}
}
