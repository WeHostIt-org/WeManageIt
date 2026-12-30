// Command parity writes docs/GRAFANA-PARITY.md from internal/parity, runs
// the query checks that compare WeManageIt with Prometheus, and feeds both a
// live series (web/tests/grafana-comparison.mjs uses the last two).
//
//	go run ./cmd/parity -write docs/GRAFANA-PARITY.md
//	go run ./cmd/parity compare -prometheus http://prometheus:9090 -core http://127.0.0.1:8080 -setup-token-file setup-token
//	go run ./cmd/parity feed -prometheus http://prometheus:9090 -core http://127.0.0.1:8080 -ingest-token-file ingest-token
//
// compare writes the same generated series to Prometheus (started with
// --web.enable-remote-write-receiver) and to Core, waits until both answer,
// runs every case and writes results.json and results.md. It exits 1 when a
// check differs. Core is reached either fresh, with its first-run setup
// token (an administrator and an ingest token are made), or with an API
// token and an ingest token (-api-token-file, -ingest-token-file).
//
// feed writes parity_sent_ms to both every second until it is stopped: the
// time it was sent, so a panel showing it tells how old its data is.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wemanageit/internal/parity"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "compare" {
		if err := compare(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "parity:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "feed" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := feed(ctx, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "parity:", err)
			os.Exit(1)
		}
		return
	}
	write := flag.String("write", "", "write the report to this file")
	check := flag.String("check", "", "exit 1 when this file is not the current report")
	flag.Parse()
	m, cases, err := parity.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "parity:", err)
		os.Exit(1)
	}
	report := parity.Report(m, cases)
	switch {
	case *write != "":
		if err := os.WriteFile(*write, []byte(report), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "parity:", err)
			os.Exit(1)
		}
	case *check != "":
		b, err := os.ReadFile(*check)
		if err != nil || string(b) != report {
			fmt.Fprintln(os.Stderr, "parity:", *check, "is not current: run go run ./cmd/parity -write", *check)
			os.Exit(1)
		}
	default:
		fmt.Print(report)
	}
}

func feed(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("feed", flag.ExitOnError)
	prom := fs.String("prometheus", "http://127.0.0.1:9090", "Prometheus address")
	core := fs.String("core", "http://127.0.0.1:8080", "WeManageIt Core address")
	ingestFile := fs.String("ingest-token-file", "", "file holding a Core ingest token for metrics")
	_ = fs.Parse(args)
	token, err := readSecret(*ingestFile)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		batch := parity.Sent(time.Now())
		// At the same moment, so neither has a head start.
		failed := make(chan error, 2)
		go func() {
			failed <- parity.Push(ctx, client, strings.TrimRight(*prom, "/")+"/api/v1/write", nil, batch)
		}()
		go func() {
			failed <- parity.Push(ctx, client, strings.TrimRight(*core, "/")+"/ingest/v1/write", http.Header{"Authorization": {"Bearer " + token}}, batch)
		}()
		if err := errors.Join(<-failed, <-failed); err != nil && ctx.Err() == nil {
			return err
		}
	}
}

func compare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	prom := fs.String("prometheus", "http://127.0.0.1:9090", "Prometheus address")
	core := fs.String("core", "http://127.0.0.1:8080", "WeManageIt Core address")
	setupFile := fs.String("setup-token-file", "", "file holding Core's first-run setup token")
	apiFile := fs.String("api-token-file", "", "file holding a Core API token (instead of the setup token)")
	ingestFile := fs.String("ingest-token-file", "", "file holding a Core ingest token for metrics (with -api-token-file)")
	out := fs.String("out", "parity-results", "directory for results.json and results.md")
	wait := fs.Duration("wait", 2*time.Minute, "how long to wait for both to answer with the data")
	_ = fs.Parse(args)
	_, cases, err := parity.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 60 * time.Second}

	coreTarget := parity.Target{Base: strings.TrimRight(*core, "/") + "/api/prom", Header: http.Header{"X-Wmi-Request": {"1"}}, Client: client}
	var ingestToken string
	switch {
	case *setupFile != "":
		setup, err := readSecret(*setupFile)
		if err != nil {
			return err
		}
		jar, _ := cookiejar.New(nil)
		coreTarget.Client = &http.Client{Timeout: 60 * time.Second, Jar: jar}
		pw := make([]byte, 18)
		_, _ = rand.Read(pw)
		if _, err := call(ctx, coreTarget, *core, "POST", "/api/auth/setup", map[string]string{"username": "parity", "password": hex.EncodeToString(pw), "setupToken": setup}); err != nil {
			return fmt.Errorf("setting up Core: %w", err)
		}
		b, err := call(ctx, coreTarget, *core, "POST", "/api/observe/ingest-tokens", map[string]any{"name": "Grafana parity", "signals": []string{"metrics"}})
		if err != nil {
			return fmt.Errorf("making an ingest token: %w", err)
		}
		var tok struct{ Token string }
		if json.Unmarshal(b, &tok) != nil || tok.Token == "" {
			return errors.New("making an ingest token: no token in the answer")
		}
		ingestToken = tok.Token
	case *apiFile != "" && *ingestFile != "":
		api, err := readSecret(*apiFile)
		if err != nil {
			return err
		}
		coreTarget.Header.Set("Authorization", "Bearer "+api)
		if ingestToken, err = readSecret(*ingestFile); err != nil {
			return err
		}
	default:
		return errors.New("give -setup-token-file, or -api-token-file with -ingest-token-file")
	}

	end := time.Now().Truncate(time.Minute)
	batch := parity.Generate(end)
	if err := parity.Push(ctx, client, strings.TrimRight(*prom, "/")+"/api/v1/write", nil, batch); err != nil {
		return fmt.Errorf("writing to Prometheus: %w", err)
	}
	if err := parity.Push(ctx, client, strings.TrimRight(*core, "/")+"/ingest/v1/write", http.Header{"Authorization": {"Bearer " + ingestToken}}, batch); err != nil {
		return fmt.Errorf("writing to Core: %w", err)
	}
	promTarget := parity.Target{Base: *prom, Client: client}
	start := end.Add(-parity.Span + 10*time.Minute)
	ready := func(t parity.Target) bool {
		m, err := parity.QueryRange(ctx, t, "count(parity_temperature)", end.Add(-time.Minute), end, time.Minute)
		return err == nil && len(m) == 1
	}
	deadline := time.Now().Add(*wait)
	for !(ready(promTarget) && ready(coreTarget)) {
		if time.Now().After(deadline) {
			return errors.New("the data did not become queryable on both in time")
		}
		time.Sleep(2 * time.Second)
	}

	results := parity.Compare(ctx, promTarget, coreTarget, cases, start, end, 30*time.Second)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	js, _ := json.MarshalIndent(results, "", "  ")
	if err := os.WriteFile(filepath.Join(*out, "results.json"), js, 0o644); err != nil {
		return err
	}
	md := parity.ResultsMarkdown(results)
	if err := os.WriteFile(filepath.Join(*out, "results.md"), []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Print(md)
	for _, r := range results {
		if !r.OK {
			return errors.New("some checks differ from Prometheus")
		}
	}
	return nil
}

func call(ctx context.Context, t parity.Target, base, method, path string, body any) ([]byte, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	for k, v := range t.Header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := t.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 != 2 {
		// Answers carry errors, never the secrets sent.
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		return nil, fmt.Errorf("%s %s answered %d: %s", method, path, res.StatusCode, e.Error)
	}
	return data, nil
}

func readSecret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return s, nil
}
