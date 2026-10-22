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
	"strings"
	"syscall"
	"time"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/platform"
	"wemanageit/internal/selfupgrade"
	"wemanageit/internal/server"
	"wemanageit/internal/tracing"
	"wemanageit/internal/version"
)

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	// The in-app upgrade's helper container runs this binary from the new image.
	if len(os.Args) > 1 && os.Args[1] == selfupgrade.Command {
		os.Exit(selfupgrade.Main(os.Args[2:]))
	}
	// Native installations keep their settings in a KEY=VALUE file
	// (--env-file or WMI_ENV_FILE); see docs/NATIVE.md.
	if file := platform.EnvFileArg(os.Args[1:]); file != "" {
		if _, err := platform.LoadEnvFile(file); err != nil {
			log.Fatal(err)
		}
	}
	// Signals stop Core, and so does the Windows service manager when it
	// runs Core as a service.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer asService(quit)()
	// A native installation keeps the web app beside the binary.
	if os.Getenv("WEB_DIR") == "" {
		if exe, err := os.Executable(); err == nil {
			if dir := filepath.Join(filepath.Dir(exe), "web"); fileExists(filepath.Join(dir, "index.html")) {
				os.Setenv("WEB_DIR", dir)
			}
		}
	}
	// Outbound HTTP through Go's default transport is traced while
	// OpenTelemetry export is on (Settings → OpenTelemetry).
	tracing.Install()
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
	key, err := platform.MasterKey(get("DATA_DIR", "data"))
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
	// Core serves HTTPS unless TLS=off, which is meant for running behind
	// an HTTPS reverse proxy; see docs/TLS.md.
	tlsMode := strings.ToLower(get("TLS", "on"))
	if tlsMode != "on" && tlsMode != "off" && tlsMode != "auto" {
		log.Fatal("TLS must be on or off")
	}
	tlsOn := tlsMode != "off" || os.Getenv("TLS_CERT_FILE") != ""
	app, err := server.New(db, vault, token, get("WEB_DIR", "web/dist"), get("SECURE_COOKIES", map[bool]string{true: "true", false: "false"}[tlsOn]) == "true")
	if err != nil {
		log.Fatal(err)
	}
	// The official plugin catalog; overridden to test a catalog or until
	// this build carries the official key.
	app.Plugins.OfficialURL = get("WMI_OFFICIAL_CATALOG_URL", app.Plugins.OfficialURL)
	app.Plugins.OfficialKey = get("WMI_OFFICIAL_CATALOG_KEY", app.Plugins.OfficialKey)
	listen := get("LISTEN_ADDR", "127.0.0.1:8080")
	local := ""
	if tlsOn {
		var names []string
		if raw := os.Getenv("TLS_HOSTNAMES"); raw != "" {
			if names, err = certificates.Hostnames(strings.Split(raw, ",")); err != nil {
				log.Fatal("TLS_HOSTNAMES: ", err)
			}
		}
		var acmeDomains []string
		if raw := os.Getenv("TLS_ACME_DOMAINS"); raw != "" {
			for _, d := range strings.Split(raw, ",") {
				if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
					if !certificates.PublicName(d) {
						log.Fatal("TLS_ACME_DOMAINS: ", d, " is not a public DNS name")
					}
					acmeDomains = append(acmeDomains, d)
				}
			}
		}
		app.Certificates.Options = certificates.Options{Enabled: true, CertFile: os.Getenv("TLS_CERT_FILE"), KeyFile: os.Getenv("TLS_KEY_FILE"), Hostnames: names,
			ACMEDomains: acmeDomains, ACMEEmail: os.Getenv("TLS_ACME_EMAIL"), ACMEDirectory: os.Getenv("TLS_ACME_DIRECTORY")}
		app.Certificates.HSTS = strings.ToLower(os.Getenv("TLS_HSTS"))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = app.Certificates.Start(ctx)
		cancel()
		if err != nil {
			log.Fatal("TLS: ", err)
		}
		app.Certificates.Serving = true
		// Health checks and Actions on this machine use a plain HTTP
		// listener that only accepts loopback connections.
		local = get("LOCAL_ADDR", "127.0.0.1:8081")
		if h, _, err := net.SplitHostPort(local); err != nil || !net.ParseIP(h).IsLoopback() {
			log.Fatal("LOCAL_ADDR must be a loopback address and port, such as 127.0.0.1:8081")
		}
	}
	// Actions call back into this server on its own listening address.
	host, port, _ := net.SplitHostPort(listen)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	base := "http://" + net.JoinHostPort(host, port)
	if local != "" {
		base = "http://" + local
	}
	app.Actions.APIBase = get("ACTIONS_API_URL", base)
	if err := server.CheckCallback(app.Actions.APIBase, listen, local, tlsOn); err != nil {
		log.Fatal("ACTIONS_API_URL: ", err)
	}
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
	// Traces and logs go out in batches; settings changed on another Core
	// apply within 30 seconds.
	exportDone, otelDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(exportDone); app.OpenTelemetry.Tracer.Run(workerCtx) }()
	go func() { defer close(otelDone); app.OpenTelemetry.Run(workerCtx) }()
	supervisionDone := make(chan struct{})
	go func() { defer close(supervisionDone); app.Workers.Run(workerCtx) }()
	// Critical failures of Core and its workers raise Instance health alerts.
	healthDone := make(chan struct{})
	go func() { defer close(healthDone); app.Health.Run(workerCtx) }()
	// Queue and concurrency samples, each minute, for Workers → Queue.
	samplesDone := make(chan struct{})
	go func() { defer close(samplesDone); app.Workers.RunSamples(workerCtx) }()
	retentionDone := make(chan struct{})
	go func() { defer close(retentionDone); app.Jobs.RunRetention(workerCtx) }()
	// Event triggers; WMI_SMTP_ADDR (such as :2525) receives their email.
	app.Triggers.SMTPAddr, app.Triggers.SMTPDomain = os.Getenv("WMI_SMTP_ADDR"), os.Getenv("WMI_SMTP_DOMAIN")
	triggersDone := make(chan struct{})
	go func() { defer close(triggersDone); app.Triggers.Run(workerCtx) }()
	// Workspaces that pull their definitions from Git.
	deliveryDone := make(chan struct{})
	go func() { defer close(deliveryDone); app.Delivery.Run(workerCtx) }()
	newServer := func(addr string, h http.Handler) *http.Server {
		return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	}
	srv := newServer(listen, app)
	// extra are the loopback and redirect listeners that run beside HTTPS.
	var extra []*http.Server
	if tlsOn {
		// One port serves HTTPS and answers plain HTTP with a redirect, so
		// http:// links keep working; see server.Sniff.
		observe := func(p server.Plain) { app.Certificates.Observe(string(p)) }
		srv.Handler = server.Transport(server.PlainHTTP(app, app.Certificates.ACMEHTTP, observe), app.Certificates.HSTSFor)
		srv.TLSConfig = app.Certificates.TLSConfig()
		extra = append(extra, newServer(local, server.LoopbackOnly(app)))
		if addr := os.Getenv("HTTP_REDIRECT_ADDR"); addr != "" {
			extra = append(extra, newServer(addr, app.Certificates.ACMEHTTP(server.RedirectHTTPS(port))))
		}
		go app.Certificates.Run(workerCtx)
	} else {
		srv.Handler = server.ObservePlain(app, func(p server.Plain) { app.Certificates.Observe(string(p)) })
	}
	for _, s := range extra {
		go func() {
			log.Printf("Also listening on %s (plain HTTP)", s.Addr)
			if err := s.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("HTTP listener %s stopped: %v", s.Addr, err)
			}
		}()
	}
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
	uptimeDone := make(chan struct{})
	go func() { defer close(uptimeDone); app.Uptime.Run(workerCtx) }()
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
	go app.Versions.RunUpgrades(workerCtx)
	// A starved connection pool is logged before Core stops answering.
	go platform.WatchPool(workerCtx, db)
	hostsDone := make(chan struct{})
	go func() { defer close(hostsDone); app.Hosts.Run(workerCtx, time.Minute) }()
	vulnsDone := make(chan struct{})
	go func() { defer close(vulnsDone); app.Vulns.Run(workerCtx) }()
	swarmDone := make(chan struct{})
	go func() { defer close(swarmDone); app.Swarm.Run(workerCtx, time.Minute) }()
	pluginsDone := make(chan struct{})
	go func() { defer close(pluginsDone); app.Plugins.RunBackground(workerCtx) }()
	// Builders terminate temporary instances left by ended executions.
	buildersDone := make(chan struct{})
	go func() { defer close(buildersDone); app.Builders.Run(workerCtx) }()
	app.Workspaces.Start(workerCtx)
	// Workspace error handlers run for failed Actions and Flows.
	errorHandlersDone := make(chan struct{})
	go func() { defer close(errorHandlersDone); app.Workspaces.RunErrorHandlers(workerCtx, 5*time.Second) }()
	// The audit trail is sealed, forwarded and pruned in the background.
	auditDone := make(chan struct{})
	go func() { defer close(auditDone); app.Audit.Run(workerCtx) }()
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
		for _, s := range extra {
			_ = s.Shutdown(ctx)
		}
		_ = srv.Shutdown(ctx)
	}()
	if tlsOn {
		var l net.Listener
		if l, err = net.Listen("tcp", srv.Addr); err == nil {
			log.Printf("WeManageIt %s listening on %s (HTTPS; plain HTTP is redirected)", version.Version, srv.Addr)
			err = srv.Serve(server.Sniff(l, srv.TLSConfig))
		}
	} else {
		log.Printf("WeManageIt %s listening on %s (plain HTTP: TLS=off)", version.Version, srv.Addr)
		err = srv.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		log.Printf("HTTP server stopped: %v", err)
	}
	stopWorker()
	app.Terminals.Shutdown()
	<-terminalsDone
	<-updatesDone
	<-vulnsDone
	<-swarmDone
	<-pluginsDone
	<-buildersDone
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
	<-healthDone
	<-samplesDone
	<-retentionDone
	<-triggersDone
	<-deliveryDone
	<-logsDone
	<-otelDone
	<-exportDone
	<-resumesDone
	<-monitoringDone
	<-uptimeDone
	<-auditDone
	<-errorHandlersDone
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
