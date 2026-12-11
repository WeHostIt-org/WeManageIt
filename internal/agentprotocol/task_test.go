package agentprotocol

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestTaskSignature signs a task, sends it through JSON as the poll does,
// and checks that any change, another agent or a passed deadline fails.
func TestTaskSignature(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	task := Task{ID: "t1", Kind: "docker", Method: "POST", Path: "/containers/x/start", Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{}`), Deadline: now.Add(time.Hour)}
	SignTask("agent-a", &task, key)
	raw, _ := json.Marshal(task)
	var got Task
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := VerifyTask("agent-a", got, pub, now); err != nil {
		t.Fatalf("signed task: %v", err)
	}
	if err := VerifyTask("agent-b", got, pub, now); err == nil {
		t.Fatal("verified for another agent")
	}
	if err := VerifyTask("agent-a", got, pub, now.Add(2*time.Hour)); err == nil {
		t.Fatal("verified after its deadline")
	}
	other, _, _ := ed25519.GenerateKey(nil)
	if err := VerifyTask("agent-a", got, other, now); err == nil {
		t.Fatal("verified with another key")
	}
	// A deadline past the time agents remember task IDs could be replayed
	// after it was forgotten; 24 hours (the longest tasks) is fine.
	for ahead, ok := range map[time.Duration]bool{24 * time.Hour: true, MaxTaskLifetime + time.Minute: false, 30 * 24 * time.Hour: false} {
		far := Task{ID: "t2", Kind: "backup", Deadline: now.Add(ahead)}
		SignTask("agent-a", &far, key)
		if err := VerifyTask("agent-a", far, pub, now); (err == nil) != ok {
			t.Fatalf("deadline %s ahead: %v", ahead, err)
		}
	}
	for name, change := range map[string]func(*Task){
		"path":     func(t *Task) { t.Path = "/containers/x/kill" },
		"body":     func(t *Task) { t.Body = []byte(`{"x":1}`) },
		"header":   func(t *Task) { t.Header.Set("X-Registry-Auth", "x") },
		"kind":     func(t *Task) { t.Kind = "compose" },
		"deadline": func(t *Task) { t.Deadline = t.Deadline.Add(time.Hour) },
		"id":       func(t *Task) { t.ID = "t2" },
		"artifact": func(t *Task) { t.ArtifactSHA256 = "00" },
	} {
		c := got
		c.Header = got.Header.Clone()
		change(&c)
		if err := VerifyTask("agent-a", c, pub, now); err == nil {
			t.Errorf("changed %s still verifies", name)
		}
	}
	got.Signature = ""
	if err := VerifyTask("agent-a", got, pub, now); err != ErrUnsignedTask {
		t.Fatalf("unsigned: %v", err)
	}
}

// TestTenantTaskSignature: the tenant is signed (version 2), so it cannot
// be removed, added or changed in transit, and an agent from before
// tenants (which computes version 1 without the field) cannot verify a
// tenant task.
func TestTenantTaskSignature(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	task := Task{ID: "t1", Kind: "docker", Method: "GET", Path: "/containers/json", Deadline: now.Add(time.Hour), Tenant: "7"}
	SignTask("agent-a", &task, key)
	if err := VerifyTask("agent-a", task, pub, now); err != nil {
		t.Fatalf("tenant task: %v", err)
	}
	for _, tenant := range []string{"", "8", "70"} {
		c := task
		c.Tenant = tenant
		if VerifyTask("agent-a", c, pub, now) == nil {
			t.Fatalf("tenant changed to %q still verifies", tenant)
		}
	}
	old := task
	old.Tenant = ""
	if ed25519.Verify(pub, TaskMessage("agent-a", old), mustDecode(t, task.Signature)) {
		t.Fatal("an agent ignoring the tenant would verify the task")
	}
	platform := Task{ID: "t2", Kind: "docker", Deadline: now.Add(time.Hour)}
	if string(TaskMessage("agent-a", platform)[:11]) != "wmi-task/1\n" {
		t.Fatal("platform tasks must keep version 1 for older agents")
	}
	SignTask("agent-a", &platform, key)
	platform.Tenant = "7"
	if VerifyTask("agent-a", platform, pub, now) == nil {
		t.Fatal("a tenant added to a platform task verifies")
	}
}

func mustDecode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
