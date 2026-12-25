package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hoststats"
)

const (
	serviceAccount  = "/var/run/secrets/kubernetes.io/serviceaccount/"
	maxSnapshotPart = 4 << 20
)

func (c *Client) kind() string {
	if c.config.Kubernetes {
		return "kubernetes"
	}
	return "docker"
}

// runAsync checks in on an interval with a snapshot of the server. When Core
// has work it asks the agent to stay connected, and the agent serves live
// operations until Core lets it sleep again.
func (c *Client) runAsync(ctx context.Context) error {
	interval := c.config.CheckinInterval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	for ctx.Err() == nil {
		started := time.Now()
		if err := c.renew(ctx); err != nil {
			slog.ErrorContext(ctx, "Certificate renewal failed", "error", err)
		}
		var reply agentprotocol.CheckinReply
		snapshot := c.snapshot(ctx)
		telemetry, restore := c.snapshotTelemetry()
		if telemetry != nil {
			snapshot[agentprotocol.TelemetrySnapshot] = telemetry
		}
		_, err := c.post(ctx, "checkin", agentprotocol.Checkin{Mode: "async", Interval: int(interval / time.Second), Snapshot: snapshot, Observe: c.observeDigest(), SecretFiles: c.config.SecretFiles}, &reply, true)
		if err != nil {
			restore()
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "Check-in failed", "error", err)
			}
		}
		if err == nil && reply.Wake {
			if err = c.serve(ctx, "async"); err != nil {
				return err
			}
		}
		wait := interval - time.Since(started)
		if wait < time.Second {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return nil
}

// snapshot captures the read-only responses Core shows while the agent sleeps.
func (c *Client) snapshot(ctx context.Context) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	get := func(client *http.Client, base, path string, auth string) {
		req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		if err != nil {
			return
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := client.Do(req)
		if err != nil {
			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, maxSnapshotPart+1))
		if err == nil && res.StatusCode == 200 && len(body) <= maxSnapshotPart && json.Valid(body) {
			out[c.kind()+":"+path] = body
		}
	}
	if c.config.Kubernetes {
		token, _ := os.ReadFile(c.config.KubeTokenFile)
		for _, p := range agentprotocol.KubernetesSnapshot {
			get(c.kube, c.config.KubeAPI, p, "Bearer "+strings.TrimSpace(string(token)))
		}
		return out
	}
	if c.shares(agentprotocol.ShareContainers) && !c.personal.Load() {
		for _, p := range agentprotocol.DockerSnapshot {
			get(c.docker, "http://docker", p, "")
		}
	}
	if sample, err := hoststats.Collect(ctx, c.procRoot, 500*time.Millisecond); err == nil {
		if b, err := json.Marshal(sample); err == nil {
			out["stats"] = b
		}
	}
	return out
}

// configureKubernetes reads the in-cluster service account configuration.
func (c *Client) configureKubernetes() error {
	if c.config.KubeAPI == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" || port == "" {
			return errors.New("Kubernetes mode runs inside a cluster (KUBERNETES_SERVICE_HOST is not set)")
		}
		c.config.KubeAPI = "https://" + net.JoinHostPort(host, port)
	}
	if c.config.KubeTokenFile == "" {
		c.config.KubeTokenFile = serviceAccount + "token"
	}
	if c.config.KubeCAFile == "" {
		c.config.KubeCAFile = serviceAccount + "ca.crt"
	}
	pem, err := os.ReadFile(c.config.KubeCAFile)
	if err != nil {
		return fmt.Errorf("read the cluster CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return errors.New("Invalid cluster CA certificate")
	}
	if _, err = os.Stat(c.config.KubeTokenFile); err != nil {
		return fmt.Errorf("read the service account token: %w", err)
	}
	c.kube = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	return nil
}

// kubernetesPath allows read-only API paths; Core never sends writes yet.
func kubernetesPath(p string) bool {
	path, _, _ := strings.Cut(p, "?")
	return (path == "/version" || strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/apis/") || path == "/api" || path == "/apis") && !strings.Contains(path, "..") && !strings.Contains(p, "#")
}

// kubernetes proxies one read-only request with the service account token,
// which is read on every request because the kubelet rotates it.
func (c *Client) kubernetes(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if !c.config.Kubernetes || c.kube == nil {
		return errors.New("This agent is not running in Kubernetes mode")
	}
	if task.Method != "GET" || !kubernetesPath(task.Path) {
		return errors.New("Only read-only Kubernetes API requests are allowed")
	}
	token, err := os.ReadFile(c.config.KubeTokenFile)
	if err != nil {
		return errors.New("Could not read the service account token")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.config.KubeAPI+task.Path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Accept", "application/json")
	res, err := c.kube.Do(req)
	if err != nil {
		return fmt.Errorf("Kubernetes API unavailable: %w", err)
	}
	defer res.Body.Close()
	out.status = res.StatusCode
	out.header.Set("Content-Type", res.Header.Get("Content-Type"))
	if err = out.send(nil, false, nil); err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(res.Body, 32<<20))
	return err
}
