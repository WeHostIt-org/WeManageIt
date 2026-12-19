package iac

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/iac/iactest"
)

// lostAgent is a runner reached through an agent that goes offline once the
// container has started: every later request fails as the agent transport
// fails it, with agentprotocol.ErrOutcomeUnknown.
type lostAgent struct {
	next    http.RoundTripper
	started atomic.Bool
}

func (l *lostAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	if l.started.Load() {
		return nil, agentprotocol.OutcomeUnknown("The server went offline during the operation. Its outcome is unknown")
	}
	res, err := l.next.RoundTrip(r)
	if strings.HasSuffix(r.URL.Path, "/start") {
		l.started.Store(true)
	}
	return res, err
}

// TestServerDropsDuringApply: an apply whose runner's Server drops after
// the container started ends promptly (no hang), started and not exited,
// so it is Outcome Unknown with the lock kept; never a plain failure. The
// agent's ErrOutcomeUnknown reaches the decision intact.
func TestServerDropsDuringApply(t *testing.T) {
	state := []byte(`{"version":4,"serial":7,"lineage":"l1"}`)
	run := func(t *testing.T, engine *iactest.Engine, client func() *http.Client) (containerResult, error) {
		t.Helper()
		e := engine.Client()
		if client != nil {
			e.HTTP = client()
		}
		s := spec(t, nil).withApply()
		s.Timeout = 2 * time.Minute
		type result struct {
			res containerResult
			err error
		}
		done := make(chan result, 1)
		go func() {
			res, err := runContainer(context.Background(), e, nil, s, nil, nil, &bytes.Buffer{})
			done <- result{res, err}
		}()
		select {
		case r := <-done:
			return r.res, r.err
		case <-time.After(90 * time.Second):
			t.Fatal("the apply hung after its Server dropped")
		}
		return containerResult{}, nil
	}

	// The Server drops mid-output: its connections close unanswered.
	engine := iactest.New()
	defer engine.Close()
	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "WMI_STEP apply\n", Offline: true, Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": state}}
	}
	res, err := run(t, engine, nil)
	if err == nil || !res.Started || res.Exited || !applyInterrupted(res, err) {
		t.Fatalf("dropped: %v %+v", err, res)
	}
	if _, read := res.Files["/work/.wmi-state/terraform.tfstate"]; read {
		t.Fatal("state was read from an offline Server")
	}
	if e := res.ReadErrors["/work/.wmi-state/terraform.tfstate"]; e == nil || errors.Is(e, errNoFile) {
		t.Fatalf("an unreachable state must not look missing: %v", e)
	}

	// Through an agent: the transport's outcome-unknown error.
	engine.SetOffline(false)
	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "WMI_STEP apply\n", Hang: true}
	}
	res, err = run(t, engine, func() *http.Client {
		c := *engine.Server.Client()
		c.Transport = &lostAgent{next: c.Transport}
		return &c
	})
	if !errors.Is(err, agentprotocol.ErrOutcomeUnknown) || !res.Started || res.Exited || !applyInterrupted(res, err) {
		t.Fatalf("agent lost: %v %+v", err, res)
	}

	// The decision itself: only an apply that started and ended without
	// its own exit status is interrupted.
	lost := agentprotocol.OutcomeUnknown("The server went offline")
	for _, c := range []struct {
		res  containerResult
		err  error
		want bool
	}{
		{containerResult{}, lost, false},                                          // never started: nothing applied
		{containerResult{Started: true}, lost, true},                              // dropped while running
		{containerResult{Started: true, Exited: true, ExitCode: 10}, lost, false}, // ended before applying
		{containerResult{Started: true, Exited: true, ExitCode: 14}, errors.New("x"), false},
		{containerResult{Started: true, Exited: true}, nil, false},
	} {
		if got := applyInterrupted(c.res, c.err); got != c.want {
			t.Errorf("%+v %v: interrupted %v", c.res, c.err, got)
		}
	}
}
