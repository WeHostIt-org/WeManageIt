package main

import (
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

// TestServiceStop reports Running, turns a Stop request into SIGTERM for
// Core, reports StopPending, and returns once Core has stopped.
func TestServiceStop(t *testing.T) {
	quit := make(chan os.Signal, 1)
	stopped := make(chan struct{})
	requests := make(chan svc.ChangeRequest)
	status := make(chan svc.Status, 4)
	done := make(chan uint32, 1)
	go func() {
		_, code := (&service{quit: quit, stopped: stopped}).Execute(nil, requests, status)
		done <- code
	}()
	if s := <-status; s.State != svc.Running || s.Accepts&svc.AcceptStop == 0 || s.Accepts&svc.AcceptShutdown == 0 {
		t.Fatalf("first status %+v", s)
	}
	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	if s := <-status; s.State != svc.StopPending {
		t.Fatalf("stopping %+v", s)
	}
	select {
	case sig := <-quit:
		if sig != syscall.SIGTERM {
			t.Fatalf("signal %v", sig)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Core was not told to stop")
	}
	select {
	case <-done:
		t.Fatal("returned before Core stopped")
	case <-time.After(100 * time.Millisecond):
	}
	close(stopped)
	if code := <-done; code != 0 {
		t.Fatalf("exit code %d", code)
	}

	// Core stopping on its own reports a failure, so recovery restarts it.
	stopped = make(chan struct{})
	go func() {
		_, code := (&service{quit: make(chan os.Signal, 1), stopped: stopped}).Execute(nil, make(chan svc.ChangeRequest), make(chan svc.Status, 1))
		done <- code
	}()
	close(stopped)
	if code := <-done; code != 1 {
		t.Fatalf("exit code %d after Core stopped on its own", code)
	}
}
