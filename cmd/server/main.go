package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
	"wemanageit/internal/version"
)

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	databaseURL, err := platform.DatabaseURL()
	if err != nil {
		log.Fatal(err)
	}
	db, err := platform.OpenDatabase(ctx, databaseURL)
	cancel()
	if err != nil {
		log.Fatal("Database startup failed: ", err)
	}
	defer db.Close()
	key, err := platform.LoadKey(get("DATA_DIR", "data"))
	if err != nil {
		log.Fatal(err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		log.Fatal(err)
	}
	b := make([]byte, 24)
	if _, err = rand.Read(b); err != nil {
		log.Fatal(err)
	}
	token := hex.EncodeToString(b)
	var count int
	if err = db.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&count); err != nil {
		log.Fatal(err)
	}
	if count == 0 {
		log.Printf("First-run setup token (required only once): %s", token)
	}
	app, err := server.New(db, vault, token, get("WEB_DIR", "web/dist"), get("SECURE_COOKIES", "false") == "true")
	if err != nil {
		log.Fatal(err)
	}
	// Actions call back into this server on its own listening address.
	listen := get("LISTEN_ADDR", "127.0.0.1:8080")
	host, port, _ := net.SplitHostPort(listen)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	app.Actions.APIBase = get("ACTIONS_API_URL", "http://"+net.JoinHostPort(host, port))
	app.Actions.Deno = get("DENO_BIN", "deno")
	if dir, err := filepath.Abs(filepath.Join(get("DATA_DIR", "data"), "deno")); err == nil {
		app.Actions.DenoDir = dir
	}
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	// Core's log lines also go to the service logs, for the UI.
	log.SetOutput(io.MultiWriter(os.Stderr, app.ServiceLogs.Writer("core")))
	logsDone := make(chan struct{})
	go func() { defer close(logsDone); app.ServiceLogs.Run(workerCtx) }()
	supervisionDone := make(chan struct{})
	go func() { defer close(supervisionDone); app.Workers.Run(workerCtx) }()
	retentionDone := make(chan struct{})
	go func() { defer close(retentionDone); app.Jobs.RunRetention(workerCtx) }()
	// Event triggers; WMI_SMTP_ADDR (such as :2525) receives their email.
	app.Triggers.SMTPAddr, app.Triggers.SMTPDomain = os.Getenv("WMI_SMTP_ADDR"), os.Getenv("WMI_SMTP_DOMAIN")
	triggersDone := make(chan struct{})
	go func() { defer close(triggersDone); app.Triggers.Run(workerCtx) }()
	// Workspaces that pull their definitions from Git.
	deliveryDone := make(chan struct{})
	go func() { defer close(deliveryDone); app.Delivery.Run(workerCtx) }()
	srv := &http.Server{Addr: get("LISTEN_ADDR", "127.0.0.1:8080"), Handler: app, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	directoryDone := make(chan struct{})
	go func() { defer close(directoryDone); app.Auth.RunDirectorySync(workerCtx) }()
	schedulesDone := make(chan struct{})
	go func() { defer close(schedulesDone); app.Schedules.Run(workerCtx) }()
	// Durable workflows resume when their tasks finish or sleeps end.
	workflowsDone := make(chan struct{})
	go func() { defer close(workflowsDone); app.Actions.RunWorkflows(workerCtx) }()
	// Flows waiting for approvals resume on new executions.
	resumesDone := make(chan struct{})
	go func() { defer close(resumesDone); app.Flows.RunResumes(workerCtx) }()
	monitoringDone := make(chan struct{})
	go func() { defer close(monitoringDone); app.Monitoring.Run(workerCtx) }()
	automationDone := make(chan struct{})
	go func() { defer close(automationDone); app.Automation.Run(workerCtx, 30*time.Second) }()
	terminalsDone := make(chan struct{})
	go func() { defer close(terminalsDone); app.Terminals.Run(workerCtx) }()
	alertsDone := make(chan struct{})
	go func() { defer close(alertsDone); app.Alerts.Run(workerCtx, time.Minute) }()
	backupsDone := make(chan struct{})
	go func() { defer close(backupsDone); app.Backups.Run(workerCtx) }()
	catalogDone := make(chan struct{})
	go func() { defer close(catalogDone); app.Policies.Run(workerCtx) }()
	updatesDone := make(chan struct{})
	go func() { defer close(updatesDone); app.Updates.Run(workerCtx, time.Minute) }()
	versionsDone := make(chan struct{})
	go func() { defer close(versionsDone); app.Versions.Run(workerCtx) }()
	hostsDone := make(chan struct{})
	go func() { defer close(hostsDone); app.Hosts.Run(workerCtx, time.Minute) }()
	vulnsDone := make(chan struct{})
	go func() { defer close(vulnsDone); app.Vulns.Run(workerCtx) }()
	pangolinDone := make(chan struct{})
	go func() { defer close(pangolinDone); app.Pangolin.Run(workerCtx) }()
	app.Workspaces.Start(workerCtx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		if err := app.Jobs.Run(workerCtx); err != nil {
			log.Printf("Background worker stopped: %v", err)
			select {
			case quit <- syscall.SIGTERM:
			default:
			}
		}
	}()
	go func() {
		<-quit
		stopWorker()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	log.Printf("WeManageIt %s listening on %s", version.Version, srv.Addr)
	if err = srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Printf("HTTP server stopped: %v", err)
	}
	stopWorker()
	app.Terminals.Shutdown()
	<-terminalsDone
	<-updatesDone
	<-vulnsDone
	<-pangolinDone
	<-hostsDone
	<-versionsDone
	<-backupsDone
	<-catalogDone
	<-alertsDone
	<-automationDone
	<-workerDone
	<-directoryDone
	<-schedulesDone
	<-workflowsDone
	<-supervisionDone
	<-retentionDone
	<-triggersDone
	<-deliveryDone
	<-logsDone
	<-resumesDone
	<-monitoringDone
}
