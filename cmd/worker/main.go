// Command worker runs WeManageIt Action executions on this host for a
// worker group: wemanageit-worker --url https://core --token wmw_…
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"wemanageit/internal/version"
	"wemanageit/internal/worker"
)

func main() {
	var o worker.Options
	flag.StringVar(&o.URL, "url", os.Getenv("WMI_URL"), "Core's address (WMI_URL)")
	flag.StringVar(&o.Token, "token", os.Getenv("WMI_WORKER_TOKEN"), "the worker group's token (WMI_WORKER_TOKEN)")
	flag.StringVar(&o.Name, "name", os.Getenv("WMI_WORKER_NAME"), "this worker's name in its group (default: the host name)")
	flag.StringVar(&o.Dir, "dir", os.Getenv("WMI_WORKER_DIR"), "where executions' files go while they run")
	flag.StringVar(&o.CAFile, "ca-file", os.Getenv("WMI_CA_FILE"), "certificate authority for Core's HTTPS, such as Core's own from Settings → HTTPS Certificate (WMI_CA_FILE)")
	flag.BoolVar(&o.Insecure, "insecure", false, "skip TLS verification (testing only; logged as a warning and reported to Core)")
	tokenFile := flag.String("token-file", os.Getenv("WMI_WORKER_TOKEN_FILE"), "a file holding the worker group's token, such as a Compose secret (WMI_WORKER_TOKEN_FILE)")
	sandboxMode := flag.String("sandbox", os.Getenv("WMI_WORKER_SANDBOX"), "process runs every execution in a process sandbox with outbound network only, refusing to run without one, as the bundled runner does (WMI_WORKER_SANDBOX)")
	config := flag.String("config", os.Getenv("WMI_WORKER_CONFIG"), "a YAML file with url, token or tokenFile, name, dir, caFile and insecure; flags and the environment win over it (WMI_WORKER_CONFIG)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}
	if *config != "" {
		c, err := worker.LoadConfig(*config)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		set := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
		c.Fill(&o, set)
	}
	if o.Token == "" && *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		o.Token = strings.TrimSpace(string(b))
	}
	switch *sandboxMode {
	case "":
	case "process":
		o.Sandbox = worker.RunnerSandbox()
	default:
		fmt.Fprintln(os.Stderr, "--sandbox takes process, or nothing")
		os.Exit(2)
	}
	if o.URL == "" || o.Token == "" {
		fmt.Fprintln(os.Stderr, "usage: wemanageit-worker --url https://core.example --token wmw_… [--name NAME] [--dir DIR], or --config worker.yaml")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The bundled runner's CA file is written by Core once it starts: wait
	// for it rather than give up on trusting Core.
	if err := worker.WaitForFile(ctx, o.CAFile, os.Stderr); err != nil {
		return
	}
	if err := worker.New(o).Run(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
