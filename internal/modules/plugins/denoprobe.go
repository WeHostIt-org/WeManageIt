package plugins

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/sandbox"
)

// What Deno can do here is asked once by running it. Only a yes is kept for
// as long as Core runs. A no is asked again later, and no answer at all (a
// busy server, no space for a temporary file) soon, with more time each
// round: a slow start must never keep plugins from working until Core
// restarts.

type answer int

const (
	unsure answer = iota
	no
	yes
)

const (
	probeTimeout    = 30 * time.Second
	probeMaxTimeout = 2 * time.Minute
	probeRetry      = 2 * time.Second
	probeMaxRetry   = time.Minute
	// probeAgain is when a plain no is asked again: Deno may have been
	// updated in place.
	probeAgain = 10 * time.Minute
)

// ability is one question and what is known about it.
type ability struct {
	mu     sync.Mutex
	answer answer
	// misses counts rounds without an answer in a row; next is when to ask
	// again; asking is closed when the round that runs now ends.
	misses int
	next   time.Time
	asking chan struct{}
}

// get answers from what is known, or asks. Callers share one round, which
// goes on when the caller that started it gives up.
func (a *ability) get(ctx context.Context, now func() time.Time, ask func(context.Context) answer) answer {
	a.mu.Lock()
	if a.answer == yes || a.asking == nil && now().Before(a.next) {
		defer a.mu.Unlock()
		return a.answer
	}
	if a.asking == nil {
		done := make(chan struct{})
		a.asking = done
		timeout := min(probeTimeout<<min(a.misses, 4), probeMaxTimeout)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			got := ask(ctx)
			a.mu.Lock()
			defer a.mu.Unlock()
			a.answer = got
			switch got {
			case unsure:
				a.next = now().Add(min(probeRetry<<min(a.misses, 6), probeMaxRetry))
				a.misses++
			default:
				a.misses, a.next = 0, now().Add(probeAgain)
			}
			a.asking = nil
			close(done)
		}()
	}
	done := a.asking
	a.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return unsure
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answer
}

// denoAbilities are whether one Deno takes address ranges in --deny-net,
// and whether bubblewrap can run it as nobody.
type denoAbilities struct{ denyRanges, bwrap ability }

var denoProbes sync.Map // by the path of Deno

const denoUnsure = "Core could not check in time whether its Deno keeps plugins away from private and metadata addresses, probably because the server is busy. Try again in a minute; Core then checks again"

func probeDeno(ctx context.Context, deno string) (denyRanges answer, bwrap bool) {
	v, _ := denoProbes.LoadOrStore(deno, &denoAbilities{})
	a := v.(*denoAbilities)
	denyRanges = a.denyRanges.get(ctx, time.Now, func(ctx context.Context) answer { return asksDenyRanges(ctx, deno) })
	if sandbox.Available() == nil {
		bwrap = a.bwrap.get(ctx, time.Now, func(ctx context.Context) answer {
			args := bwrapArgs(sandbox.Wrap(sandbox.Profile{Mode: "process", Network: "none"}, os.TempDir(), map[string]bool{filepath.Dir(deno): false}, []string{deno, "--version"}, false))
			return runs(ctx, exec.CommandContext(ctx, args[0], args[1:]...))
		}) == yes
	}
	return denyRanges, bwrap
}

func asksDenyRanges(ctx context.Context, deno string) answer {
	dir, err := os.MkdirTemp("", "wmi-deno-probe-*")
	if err != nil {
		return unsure
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "probe.js")
	if os.WriteFile(file, []byte("0;\n"), 0o600) != nil {
		return unsure
	}
	cmd := exec.CommandContext(ctx, deno, "run", "--quiet", "--no-prompt", "--no-config", "--deny-net="+strings.Join(denyNet(nil, false), ","), file)
	cmd.Env = []string{"NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1", "DENO_DIR=" + filepath.Join(dir, "cache"), "HOME=" + dir}
	return runs(ctx, cmd)
}

// runs reports whether a command succeeds. One that was stopped, killed or
// could not start says nothing about what it can do.
func runs(ctx context.Context, cmd *exec.Cmd) answer {
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return yes
	case ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() > 0:
		return no
	}
	return unsure
}
