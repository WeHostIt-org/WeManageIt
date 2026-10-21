package agentprotocol

import (
	"crypto/ed25519"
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
