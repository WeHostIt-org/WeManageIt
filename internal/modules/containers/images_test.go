package containers

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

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
	var output jobs.Output
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := (&Module{}).executePull(ctx, payload, &output)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatal("pull did not cancel", err)
	}
	if !strings.Contains(output.String(), "layer Pulling 1/2") {
		t.Fatal("streamed progress missing", output.String())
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
