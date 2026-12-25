package main

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/demo"
	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
	"wemanageit/internal/version"
)

// runDemo serves the read-only demo (WMI_DEMO=on, docs/DEMO.md) until quit
// or its reset time, and returns the exit status: 0 when told to stop, 1 to
// be started again with fresh sample data. It always serves plain HTTP, for
// the HTTPS reverse proxy in front of it.
func runDemo(quit <-chan os.Signal) int {
	failed := func(msg string, err error) int { slog.Error(msg, "error", err); return 1 }
	c, err := demo.FromEnv()
	if err != nil {
		return failed("Invalid demo settings", err)
	}
	databaseURL, err := platform.DatabaseURL()
	if err != nil {
		return failed("Invalid database settings", err)
	}
	// The real installation's key never enters a demo: this one is made now
	// and forgotten when the process ends, as are its files.
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return failed("Generating the demo's key failed", err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		return failed("Opening the demo's vault failed", err)
	}
	data, err := os.MkdirTemp("", "wmi-demo-")
	if err != nil {
		return failed("Making the demo's directory failed", err)
	}
	defer os.RemoveAll(data)
	_ = os.Setenv("DATA_DIR", data)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		select {
		case <-quit:
			stop()
		case <-ctx.Done():
		}
	}()
	if c.Sandbox {
		// The Core that started this process holds its standard input open.
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	}
	if err = demo.Prepare(ctx, databaseURL); err != nil {
		return failed("The demo's database cannot be used", err)
	}
	db, err := platform.OpenDatabase(ctx, databaseURL)
	if err != nil {
		return failed("Database startup failed", err)
	}
	defer db.Close()
	demo.Seal()
	ed, err := edition.FromEnv()
	if err != nil {
		return failed("Invalid WMI_EDITION", err)
	}
	if !ed.IsFull() {
		return failed("A demo shows the full edition", errors.New("unset WMI_EDITION"))
	}
	webDir := get("WEB_DIR", "web/dist")
	app, err := server.NewWithOptions(db, vault, "", webDir, true, server.Options{Edition: ed, StartLeaderLater: true})
	if err != nil {
		return failed("Core startup failed", err)
	}
	d, err := demo.Start(ctx, app, db, vault, webDir, c)
	if err != nil {
		return failed("Making the sample data failed", err)
	}
	reset := false
	done := make(chan struct{})
	go func() { defer close(done); d.Run(ctx, func() { reset = true; stop() }) }()
	srv := &http.Server{Addr: get("LISTEN_ADDR", "127.0.0.1:8080"), Handler: d.Handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}()
	l, err := listenDemo(srv.Addr, c.Sandbox)
	if err != nil {
		return failed("Listening failed", err)
	}
	slog.Info("The read-only demo is listening (plain HTTP, for a reverse proxy)", "version", version.Version, "addr", l.Addr().String(), "reset", c.Reset.String())
	if err = srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return failed("HTTP server stopped", err)
	}
	stop()
	<-done
	if reset {
		return 1
	}
	return 0
}

// listenDemo listens on a TCP address, or, for the sample data view only,
// on the Unix socket ("unix:path") the Core that started it made a private
// directory for.
func listenDemo(address string, sandbox bool) (net.Listener, error) {
	socket, ok := strings.CutPrefix(address, "unix:")
	if ok != sandbox {
		return nil, errors.New("the sample data view, and nothing else, listens on a Unix socket")
	}
	if !ok {
		return net.Listen("tcp", address)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(socket, 0o600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// refuseDemoData stops an ordinary Core from working on a demo's database,
// which the next demo to start would erase.
func refuseDemoData(ctx context.Context, db *pgxpool.Pool) error {
	if found, err := demo.Holds(ctx, db); err != nil {
		return err
	} else if found {
		return demo.ErrDemoData
	}
	return nil
}
