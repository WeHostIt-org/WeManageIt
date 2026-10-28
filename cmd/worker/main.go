// Command worker runs WeManageIt Action executions on this host for a
// worker group: wemanageit-worker --url https://core --token wmw_…
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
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
	if o.URL == "" || o.Token == "" {
		fmt.Fprintln(os.Stderr, "usage: wemanageit-worker --url https://core.example --token wmw_… [--name NAME] [--dir DIR], or --config worker.yaml")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := worker.New(o).Run(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
