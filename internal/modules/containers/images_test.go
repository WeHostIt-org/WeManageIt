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
