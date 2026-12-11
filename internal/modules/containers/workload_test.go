package containers

import (
	"context"
	"errors"
	"testing"
	"time"

	"wemanageit/internal/platform/statecache"
)

// TestWorkloadOf: the container count is Docker's own total (running,
// paused and stopped together), volumes are counted, and any answer whose
// shape is not Docker's, or a read that failed, is an error: never empty.
func TestWorkloadOf(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	host := func(info string) statecache.Result {
		return statecache.Result{Data: []byte(`{"/info":` + info + `,"/version":{}}`), At: at}
	}
	vols := func(body string) statecache.Result {
		return statecache.Result{Data: []byte(body), At: at.Add(-time.Minute)}
	}
	ok := []struct {
		name             string
		host, vols       statecache.Result
		containers, nvol int
	}{
		{"empty", host(`{"Containers":0,"ContainersRunning":0}`), vols(`{"Volumes":[],"Warnings":null}`), 0, 0},
		{"no volumes (null)", host(`{"Containers":0}`), vols(`{"Volumes":null}`), 0, 0},
		{"stopped containers count", host(`{"Containers":2,"ContainersRunning":0,"ContainersStopped":2}`), vols(`{"Volumes":[]}`), 2, 0},
		{"volumes count", host(`{"Containers":0}`), vols(`{"Volumes":[{"Name":"a"},{"Name":"b"}]}`), 0, 2},
	}
	for _, tc := range ok {
		c, v, when, err := workloadOf(tc.host, tc.vols)
		if err != nil || c != tc.containers || v != tc.nvol {
			t.Errorf("%s: %d %d %v", tc.name, c, v, err)
		}
		// The older of the two reads.
		if !when.Equal(at.Add(-time.Minute)) {
			t.Errorf("%s: at %v", tc.name, when)
		}
	}
	bad := []struct {
		name       string
		host, vols statecache.Result
	}{
		{"no containers field", host(`{"ContainersRunning":0}`), vols(`{"Volumes":[]}`)},
		{"containers as text", host(`{"Containers":"0"}`), vols(`{"Volumes":[]}`)},
		{"negative containers", host(`{"Containers":-1}`), vols(`{"Volumes":[]}`)},
		{"no info", statecache.Result{Data: []byte(`{"/version":{}}`), At: at}, vols(`{"Volumes":[]}`)},
		{"host not an object", statecache.Result{Data: []byte(`[]`), At: at}, vols(`{"Volumes":[]}`)},
		{"no volumes field", host(`{"Containers":0}`), vols(`{"Warnings":[]}`)},
		{"volumes as object", host(`{"Containers":0}`), vols(`{"Volumes":{"a":1}}`)},
		{"volumes answer null", host(`{"Containers":0}`), vols(`null`)},
		{"volumes not JSON", host(`{"Containers":0}`), vols(`<html>`)},
		{"host read failed", statecache.Result{Data: host(`{"Containers":0}`).Data, At: at, Error: "engine down"}, vols(`{"Volumes":[]}`)},
		{"volumes read failed", host(`{"Containers":0}`), statecache.Result{Data: []byte(`{"Volumes":[]}`), At: at, Error: "timeout"}},
	}
	for _, tc := range bad {
		if c, v, _, err := workloadOf(tc.host, tc.vols); err == nil {
			t.Errorf("%s: taken as %d containers, %d volumes", tc.name, c, v)
		}
	}
}

// TestWorkloadTimeouts: a Server whose engine does not answer in time, or
// answers with an error, has no workload to report: the caller treats it
// as not empty.
func TestWorkloadTimeouts(t *testing.T) {
	for _, mode := range []string{"slow", "error"} {
		c := &statecache.Cache{Wait: 50 * time.Millisecond}
		load := func(ctx context.Context, server string) ([]byte, error) {
			if mode == "error" {
				return nil, errors.New("engine down")
			}
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
			}
			return []byte(`{"/info":{"Containers":0}}`), nil
		}
		c.Register(StateHost, statecache.Kind{Load: load})
		c.Register(StateVolumes, statecache.Kind{Load: func(context.Context, string) ([]byte, error) { return []byte(`{"Volumes":[]}`), nil }})
		m := &Module{State: c}
		if n, v, _, err := m.Workload(context.Background(), "srv-"+mode, false); err == nil {
			t.Errorf("%s: an engine that did not answer reported %d containers, %d volumes", mode, n, v)
		}
	}
}
