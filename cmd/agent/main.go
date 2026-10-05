package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"wemanageit/internal/agent"
)

func main() {
	hostname, _ := os.Hostname()
	var config agent.Config
	flag.StringVar(&config.Core, "core", "", "Core HTTPS origin")
	flag.StringVar(&config.Name, "name", hostname, "Unique server name at enrollment")
	flag.StringVar(&config.KeyFile, "key-file", "/etc/wemanageit/enrollment.key", "Enrollment key file; unused after identity is saved")
	flag.StringVar(&config.StateFile, "identity", "/var/lib/wemanageit-agent/identity.json", "Persistent private identity file")
	flag.StringVar(&config.Socket, "socket", "/var/run/docker.sock", "Local Docker-compatible Unix socket")
	flag.StringVar(&config.CAFile, "ca", "", "Optional private CA PEM for Core HTTPS")
	flag.StringVar(&config.HostRoot, "host-root", "", "Optional host filesystem root for read-only host management, such as /; disabled when empty")
	flag.BoolVar(&config.Terminal, "terminal", false, "Allow interactive host shells from Core administrators; container terminals do not need this")
	flag.Parse()
	client, err := agent.New(config)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = client.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
