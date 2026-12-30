// Command observebench measures how a Core serves a 60-panel dashboard that
// several people watch, refreshing every 5 seconds (docs/OBSERVABILITY.md,
// "Live data"), and prints the results as a table.
//
//	go run ./cmd/observebench -url http://127.0.0.1:8080 -setup-token … -viewers 1,5,10,20
//
// Run it only against a fresh, disposable Core: it creates users, a token
// and data. With -cgroup it also reads the processor time and memory of the
// (version 1) control group that Core, PostgreSQL and Valkey run in.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/observebench"
)

func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func main() {
	o := observebench.Options{Settle: 20 * time.Second}
	flag.StringVar(&o.URL, "url", "http://127.0.0.1:8080", "Core's address")
	flag.StringVar(&o.SetupToken, "setup-token", "", "the setup token of a fresh Core")
	flag.IntVar(&o.Servers, "servers", 20, "servers that send metrics, 250 series each")
	flag.DurationVar(&o.History, "history", 70*time.Minute, "how much history is written first")
	flag.DurationVar(&o.Phase, "phase", time.Minute, "how long each number of viewers is measured")
	flag.StringVar(&o.Cgroup, "cgroup", "", "control group of the measured processes")
	viewers := flag.String("viewers", "1,5,10,20", "how many viewers, one measurement each")
	flag.Parse()
	for field := range strings.SplitSeq(*viewers, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n < 1 {
			fatal("-viewers is a list of numbers, such as 1,5,10")
		}
		o.Viewers = append(o.Viewers, n)
	}
	fmt.Println("| Viewers | First load (median, slowest) | Refresh (median, 95th percentile) | Refreshes missed | Age of the newest sample (median, 95th percentile) | Sent to each viewer | Processors used | Memory |")
	fmt.Println("|---|---|---|---|---|---|---|---|")
	err := observebench.Run(context.Background(), o, func(r observebench.Result) {
		label := strconv.Itoa(r.Viewers)
		if r.Own {
			label += ", each with their own time range"
		}
		used, memory := "", ""
		if o.Cgroup != "" {
			used, memory = fmt.Sprintf("%.1f", r.Processor), fmt.Sprintf("%.1f GiB", float64(r.Memory)/(1<<30))
		}
		q := observebench.Quantile
		fmt.Printf("| %s | %s, %s | %s, %s | %d of %d | %s, %s | %.0f KiB/s | %s | %s |\n", label, ms(q(r.First, 0.5)), ms(slices.Max(r.First)), ms(q(r.Refresh, 0.5)), ms(q(r.Refresh, 0.95)),
			r.Missed, r.Missed+len(r.Refresh), ms(q(r.Age, 0.5)), ms(q(r.Age, 0.95)), r.BytesPerSecond/1024, used, memory)
	})
	if err != nil {
		fatal("The measurement failed", "error", err)
	}
}

func ms(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
	return fmt.Sprintf("%d ms", d.Milliseconds())
}
