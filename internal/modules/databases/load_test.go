package databases

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform/valkey"
)

// TestSamplerLoad measures what live watching costs a database, at 1 and
// 5 seconds and with one and fifty viewers. It is what the numbers in
// docs/DATABASES.md come from, and fails when viewers multiply the
// readings. It takes about a minute, so it runs only when it is given
// servers to measure on this Linux machine, which it fills with idle
// sessions and statements:
//
//	WMI_LOAD_POSTGRES=postgres://… (with pg_stat_statements preloaded)
//	WMI_LOAD_VALKEY=127.0.0.1:7001,127.0.0.1:7002,127.0.0.1:7003,127.0.0.1:7004
func TestSamplerLoad(t *testing.T) {
	pg, vk := os.Getenv("WMI_LOAD_POSTGRES"), os.Getenv("WMI_LOAD_VALKEY")
	if pg == "" && vk == "" {
		t.Skip("WMI_LOAD_POSTGRES or WMI_LOAD_VALKEY required")
	}
	const sessions, window = 150, 50 * time.Second
	ctx := context.Background()
	cases := []struct {
		every   time.Duration
		viewers int
	}{{time.Second, 1}, {time.Second, 50}, {5 * time.Second, 1}, {5 * time.Second, 50}}
	// watch runs one case; cpu reads the seconds of processor time the
	// server has spent on the sampler.
	watch := func(t *testing.T, r reader, engine string, every time.Duration, viewers int, cpu func() float64) {
		h := newHub(&Module{MaxFast: 1})
		h.m.hub = h
		h.opener = func(context.Context, string) (reader, target, error) { return r, target{engine: engine}, nil }
		// One reading outside the window: connecting and first plans.
		if _, err := r.read(ctx, readOptions{Detail: true}); err != nil {
			t.Fatal(err)
		}
		before := cpu()
		var first *watcher
		stops := []func(){}
		for range viewers {
			w, _, stop, err := h.watch("x", every)
			if err != nil {
				t.Fatal(err)
			}
			stops = append(stops, stop)
			if first == nil {
				first = w
				continue
			}
			go func() {
				for range w.ch {
				}
			}()
		}
		n, skipped, took := 0, 0, int64(0)
		end := time.After(window)
	loop:
		for {
			select {
			case s := <-first.ch:
				if !s.OK {
					t.Fatal(s.Error)
				}
				n++
				skipped += s.Skipped
				took += s.DurationMs
			case <-end:
				break loop
			}
		}
		used := cpu() - before
		for _, stop := range stops {
			stop()
		}
		if n == 0 || n > int(window/every)+2 {
			t.Fatalf("%d readings in %s at one every %s", n, window, every)
		}
		t.Logf("%s every %s, %d viewers: %d readings, %d skipped, %.1f ms each, %.2f ms of processor each, %.2f%% of one core",
			engine, every, viewers, n, skipped, float64(took)/float64(n), used*1000/float64(n), used/window.Seconds()*100)
	}
	if pg != "" {
		admin, err := pgx.Connect(ctx, pg)
		if err != nil {
			t.Fatal(err)
		}
		defer admin.Close(ctx)
		if _, err = admin.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_stat_statements`); err != nil {
			t.Fatal(err)
		}
		for i := range 1000 {
			if _, err = admin.Exec(ctx, "SELECT 1"+strings.Repeat(",1", i)); err != nil {
				t.Fatal(err)
			}
		}
		for range sessions {
			c, err := pgx.Connect(ctx, pg)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close(ctx)
		}
	}
	addresses := strings.Split(vk, ",")
	if vk != "" && len(addresses) != len(cases) {
		t.Fatal("WMI_LOAD_VALKEY takes one server for each case, 4 in all")
	}
	t.Run("cases", func(t *testing.T) {
		for i, c := range cases {
			if pg != "" {
				t.Run(fmt.Sprintf("postgres-%s-%d", c.every, c.viewers), func(t *testing.T) {
					t.Parallel()
					config, err := pgxpool.ParseConfig(pg)
					if err != nil {
						t.Fatal(err)
					}
					config.MaxConns = 1
					pool, err := pgxpool.NewWithConfig(ctx, config)
					if err != nil {
						t.Fatal(err)
					}
					defer pool.Close()
					var pid int
					if err = pool.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
						t.Fatal(err)
					}
					watch(t, &pgReader{pool: pool, core: true}, "postgres", c.every, c.viewers, func() float64 { return processorSeconds(t, pid) })
				})
			}
			if vk != "" {
				t.Run(fmt.Sprintf("valkey-%s-%d", c.every, c.viewers), func(t *testing.T) {
					t.Parallel()
					options := valkey.Options{Address: addresses[i], Password: os.Getenv("WMI_LOAD_VALKEY_PASSWORD"), Timeout: 2 * time.Second}
					for range sessions {
						app := valkey.New(options)
						defer app.Close()
						if _, err := app.Do(ctx, "PING"); err != nil {
							t.Fatal(err)
						}
					}
					control := valkey.New(options)
					defer control.Close()
					r := &valkeyReader{client: valkey.New(options), engine: "valkey"}
					defer r.close()
					watch(t, r, "valkey", c.every, c.viewers, func() float64 {
						info, err := control.Do(ctx, "INFO", "cpu")
						if err != nil {
							t.Fatal(err)
						}
						total := 0.0
						for line := range strings.Lines(fmt.Sprint(info)) {
							if name, v, _ := strings.Cut(strings.TrimSpace(line), ":"); name == "used_cpu_user" || name == "used_cpu_sys" {
								f, _ := strconv.ParseFloat(v, 64)
								total += f
							}
						}
						return total
					})
				})
			}
		}
	})
}

// processorSeconds is the processor time a process on this machine used.
func processorSeconds(t *testing.T, pid int) float64 {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/schedstat", pid))
	if err != nil {
		t.Fatal(err)
	}
	ns, err := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
	if err != nil {
		t.Fatal(err)
	}
	return ns / 1e9
}
