package containers

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// cancelOn keeps the output and cancels once it holds a text.
type cancelOn struct {
	jobs.Output
	text   string
	cancel context.CancelFunc
	at     time.Time
}

func (c *cancelOn) Write(p []byte) (int, error) {
	n, err := c.Output.Write(p)
	if c.at.IsZero() && strings.Contains(c.Output.String(), c.text) {
		c.at = time.Now()
		c.cancel()
	}
	return n, err
}

func TestPullStreamsProgressAndCancels(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
			return
		}
		fmt.Fprintln(w, `{"id":"layer","status":"Pulling","progress":"1/2"}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	cert := srv.TLS.Certificates[0]
	key, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	payload, _ := json.Marshal(imageExecution{Image: "test:latest", Environment: environments.Environment{Endpoint: srv.URL, Name: "fixture"}, TLS: &environments.TLSCredentials{CA: ca, Certificate: ca, Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}})
	// Cancelled when the progress arrives, not after a fixed time: a busy
	// machine may take longer than that to connect.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	output := &cancelOn{text: "layer Pulling 1/2", cancel: cancel}
	err := (&Module{}).executePull(ctx, payload, output)
	if output.at.IsZero() {
		t.Fatal("streamed progress missing", err, output.String())
	}
	if !errors.Is(err, context.Canceled) || time.Since(output.at) > 20*time.Second {
		t.Fatalf("pull did not cancel: %v after %v", err, time.Since(output.at))
	}
}

func TestPullSendsRegistryCredentials(t *testing.T) {
	var got string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
			return
		}
		got = r.Header.Get("X-Registry-Auth")
		fmt.Fprintln(w, `{"status":"Downloaded newer image"}`)
	}))
	defer srv.Close()
	cert := srv.TLS.Certificates[0]
	key, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	payload, _ := json.Marshal(imageExecution{Image: "ghcr.io/team/app:1", Environment: environments.Environment{ID: "env-1", Endpoint: srv.URL, Name: "fixture"}, TLS: &environments.TLSCredentials{CA: ca, Certificate: ca, Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}})
	m := &Module{RegistryAuth: func(_ context.Context, env, image string) (string, string, error) {
		if env != "env-1" || image != "ghcr.io/team/app:1" {
			return "", "", nil
		}
		return "encoded-auth", "GitHub", nil
	}}
	var output jobs.Output
	if err := m.executePull(context.Background(), payload, &output); err != nil {
		t.Fatal(err)
	}
	if got != "encoded-auth" || !strings.Contains(output.String(), "Using credentials from registry GitHub") {
		t.Fatalf("header %q output %q", got, output.String())
	}
	m.RegistryAuth = func(context.Context, string, string) (string, string, error) {
		return "", "", fmt.Errorf("Registry GitHub: Core cannot read its secret file")
	}
	if err := m.executePull(context.Background(), payload, &output); err == nil || !strings.Contains(err.Error(), "secret file") {
		t.Fatalf("credential errors must fail the pull: %v", err)
	}
	m.RegistryAuth = func(context.Context, string, string) (string, string, error) { return "", "", nil }
	if err := m.executePull(context.Background(), payload, &output); err != nil || got != "" {
		t.Fatalf("anonymous pull sent %q: %v", got, err)
	}
}
