package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var updateExamples = flag.Bool("update-examples", false, "rewrite docs/examples/notifications from the payloads sent")

// TestNotificationExamples sends example backup, repository and
// vulnerability alerts through the webhook, Slack and Discord Alerters and
// checks the payloads match docs/examples/notifications, which the recipes
// in docs/NOTIFICATION-RECIPES.md use. The signature check recipe runs
// against a signed payload with Node when it is installed.
func TestNotificationExamples(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "docs", "examples", "notifications")
	at := time.Date(2026, 10, 11, 3, 0, 12, 0, time.UTC)
	m := &Module{Now: func() time.Time { return at }}
	type sent struct {
		body      []byte
		signature string
		event     string
	}
	var last sent
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		last = sent{b, r.Header.Get("X-WMI-Signature"), r.Header.Get("X-WMI-Event")}
	}))
	defer receiver.Close()
	failed := Alert{ID: 4182, Type: BackupRun, Level: "critical", EnvironmentID: "6381a36e-7ee9-4e8a-9612-23b2a96f9dbf", Environment: "storage-01",
		ResourceKind: "environment", ResourceID: "6381a36e-7ee9-4e8a-9612-23b2a96f9dbf", ResourceName: "storage-01", Title: "Backup failed: nightly",
		Message: "offsite: Fatal: unable to open repository: connection refused",
		Details: map[string]string{"Policy": "nightly", "Run": "a339cd8f-b238-4f80-97ba-95194b676dc7", "Execution": "0098f5b6-7510-4f57-8bde-c084d8b10a4a",
			"Status": "failed", "Repositories": "primary succeeded; offsite failed (Fatal: unable to open repository: connection refused)", "Error": "offsite: Fatal: unable to open repository: connection refused"},
		StartedAt: at, Deliveries: nil}
	resolved := failed
	resolvedAt := at.Add(24 * time.Hour)
	resolved.ResolvedAt, resolved.Message = &resolvedAt, "The next backup of nightly succeeded"
	damaged := Alert{ID: 4190, Type: BackupMaintenance, Level: "critical", EnvironmentID: failed.EnvironmentID, Environment: "storage-01", ResourceKind: "environment",
		ResourceID: failed.EnvironmentID, ResourceName: "storage-01", Title: "Repository damaged: offsite",
		Message: "restic found errors in the repository: pack 12c68ecd not found. Affected packs: 12c68ecd25c5083b64c6d6b4fcdadb948a965c57bd9a789c9418b5e865fdbe67. See the repair steps above",
		Details: map[string]string{"Repository": "offsite", "Action": "verify", "Server": "storage-01", "Mode": "all data",
			"Error": "restic found errors in the repository: pack 12c68ecd not found", "Execution": "5d0c9a2e-1f43-4c51-9b0e-6a7d2c8e9f10"},
		StartedAt: at}
	report := Alert{ID: 4201, Type: VulnerabilityReport, Level: "info", Title: "Weekly vulnerability report",
		Message: "3 critical and 11 high findings on 4 servers; 2 fixed this week. Top: CVE-2026-1234 in openssl 3.0.13 (storage-01, web-01).", StartedAt: at, ResolvedAt: &at}
	cases := []struct {
		file, kind string
		event      string
		alert      Alert
	}{
		{"webhook-backup-failed.json", "webhook", "open", failed},
		{"webhook-backup-resolved.json", "webhook", "resolve", resolved},
		{"webhook-repository-damaged.json", "webhook", "open", damaged},
		{"webhook-vulnerability-report.json", "webhook", "open", report},
		{"slack-backup-failed.json", "slack", "open", failed},
		{"discord-backup-failed.json", "discord", "open", failed},
	}
	if *updateExamples {
		os.MkdirAll(dir, 0755)
	}
	for _, c := range cases {
		a := Alerter{Kind: c.kind, Destination: Destination{URL: receiver.URL, Secret: "example-secret"}}
		if c.kind != "webhook" {
			a.Destination.Secret = ""
		}
		if err := m.send(context.Background(), a, Notification{Event: c.event, Alert: c.alert}); err != nil {
			t.Fatal(c.file, err)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, last.body, "", "  "); err != nil {
			t.Fatal(err)
		}
		pretty.WriteString("\n")
		path := filepath.Join(dir, c.file)
		if *updateExamples {
			os.WriteFile(path, pretty.Bytes(), 0644)
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v (run with -update-examples)", c.file, err)
		}
		if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), pretty.Bytes()) {
			t.Fatalf("%s differs from what is sent (run with -update-examples):\n%s", c.file, pretty.String())
		}
		if c.kind == "webhook" && last.event != "alert."+c.event {
			t.Fatalf("%s event header %q", c.file, last.event)
		}
		// The signature check recipe accepts the signed body and refuses a
		// changed one.
		if c.file == "webhook-backup-failed.json" {
			node, err := exec.LookPath("node")
			if err != nil {
				t.Log("node not installed: the signature recipe was not run")
				continue
			}
			body := filepath.Join(t.TempDir(), "body.json")
			os.WriteFile(body, last.body, 0600)
			script := `const fs = require("fs"); const { verify } = require(process.argv[1]); const body = fs.readFileSync(process.argv[2]);
process.exit(verify(body, process.argv[3], "example-secret") && !verify(Buffer.concat([body, Buffer.from(" ")]), process.argv[3], "example-secret") ? 0 : 1);`
			verifier, _ := filepath.Abs(filepath.Join(dir, "verify-signature.js"))
			if out, err := exec.Command(node, "-e", script, verifier, body, last.signature).CombinedOutput(); err != nil {
				t.Fatalf("the signature recipe rejected a signed payload: %v %s", err, out)
			}
		}
	}
}
