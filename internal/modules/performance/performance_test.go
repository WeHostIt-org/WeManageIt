package performance

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform/perfcache"
)

// TestSettingsReloadByOneCaller: when the settings are due, one caller
// reloads them while the others keep the previous settings, instead of
// every caller reading the database at once.
func TestSettingsReloadByOneCaller(t *testing.T) {
	var loads atomic.Int64
	release := make(chan struct{})
	first := perfcache.Defaults()
	m := &Module{}
	m.reload = func(context.Context) (View, error) {
		n := loads.Add(1)
		if n == 1 {
			return View{Settings: first, Version: 1}, nil
		}
		<-release
		next := perfcache.Defaults()
		next.Enabled = false
		return View{Settings: next, Version: 2}, nil
	}
	if !m.Settings().Enabled {
		t.Fatal("first load")
	}
	m.forget()
	started := make(chan struct{})
	go func() { close(started); m.Settings() }()
	<-started
	// Wait until the reload is under way.
	for loads.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !m.Settings().Enabled {
				t.Error("a caller got settings that were not loaded yet")
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("callers waited for the reload instead of keeping the previous settings")
	}
	if loads.Load() != 2 {
		t.Fatalf("%d loads, want one reload", loads.Load())
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for m.Settings().Enabled {
		if time.Now().After(deadline) {
			t.Fatal("the reloaded settings never took effect")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestSettingsAreNotSharedBetweenCallers: every use of the layer reads
// the settings and normalises them; callers on many goroutines must not
// write into one shared map ("concurrent map writes" ends Core). Run with
// -race to see a data race as well.
func TestSettingsAreNotSharedBetweenCallers(t *testing.T) {
	m := &Module{}
	m.reload = func(context.Context) (View, error) {
		// A stored row missing a kind and out of bounds: Normalize changes it.
		return View{Settings: perfcache.Settings{Enabled: true, Lifetimes: map[perfcache.Kind]int{perfcache.DNS: 99999}}}, nil
	}
	m.Settings()
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				s := m.Settings().Normalize()
				s.Lifetimes[perfcache.Proxmox] = 1
				_ = m.Settings().Validate()
			}
		}()
	}
	wg.Wait()
	if got := m.Settings().Lifetimes; len(got) != 1 || got[perfcache.DNS] != 99999 {
		t.Fatalf("callers changed the shared settings: %v", got)
	}
}
