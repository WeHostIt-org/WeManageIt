package kubernetes

import (
	"encoding/json"
	"testing"
)

// Pods and Jobs count for themselves only when no other workload made them
// and they have not finished.
func TestOwnWork(t *testing.T) {
	for name, c := range map[string]struct {
		object string
		want   bool
	}{
		"a Pod":                       {`{"status":{"phase":"Running"}}`, true},
		"a Pod of a ReplicaSet":       {`{"metadata":{"ownerReferences":[{"kind":"ReplicaSet"}]}}`, false},
		"a mirror of the node's own":  {`{"metadata":{"ownerReferences":[{"kind":"Node"}]}}`, false},
		"a Pod of a custom resource":  {`{"metadata":{"ownerReferences":[{"kind":"Database"}]}}`, true},
		"a Pod that finished":         {`{"status":{"phase":"Succeeded"}}`, false},
		"a Job that runs":             {`{"status":{"active":1,"conditions":[{"type":"Suspended","status":"False"}]}}`, true},
		"a Job of a CronJob":          {`{"metadata":{"ownerReferences":[{"kind":"CronJob"}]}}`, false},
		"a Job that finished":         {`{"status":{"conditions":[{"type":"Complete","status":"True"}]}}`, false},
		"a Job that has not finished": {`{"status":{"conditions":[{"type":"Complete","status":"False"}]}}`, true},
	} {
		var o map[string]any
		if err := json.Unmarshal([]byte(c.object), &o); err != nil {
			t.Fatal(err)
		}
		if got := ownWork(o); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
