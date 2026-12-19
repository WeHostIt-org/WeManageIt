package vulnerabilities

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeEngine(api string, rt roundTrip) *containers.Engine {
	return &containers.Engine{HTTP: &http.Client{Transport: rt}, Base: "http://engine", Prefix: "/v1.47", APIVersion: api}
}

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// hangingBody is an agent stream that never ends: it sends one chunk and
// then nothing, until the request's context ends.
type hangingBody struct {
	ctx  context.Context
	sent bool
}

func (b *hangingBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, "partial"), nil
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}
func (b *hangingBody) Close() error { return nil }

func withExportIdle(t *testing.T, d time.Duration) {
	old := exportIdle
	exportIdle = d
	t.Cleanup(func() { exportIdle = old })
}

// TestExportStalls: an export whose stream stops sending, or whose engine
// never answers, ends after exportIdle with an error that says so, and a
// cancelled run ends it at once.
func TestExportStalls(t *testing.T) {
	withExportIdle(t, 100*time.Millisecond)
	archive := filepath.Join(t.TempDir(), "image.tar")
	body := fakeEngine("1.47", func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: &hangingBody{ctx: r.Context()}}, nil
	})
	headers := fakeEngine("1.47", func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	for name, e := range map[string]*containers.Engine{"stream never closes": body, "no answer": headers} {
		start := time.Now()
		err := exportImage(context.Background(), e, "sha256:"+strings.Repeat("a", 64), "linux/amd64", archive)
		if err == nil || !strings.Contains(err.Error(), "sent no data") {
			t.Fatalf("%s: %v", name, err)
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("%s: took %s", name, time.Since(start))
		}
	}
	// A cancelled run unblocks it at once, with the run's reason.
	withExportIdle(t, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	if err := exportImage(ctx, body, "sha256:"+strings.Repeat("a", 64), "linux/amd64", archive); err == nil || strings.Contains(err.Error(), "sent no data") || time.Since(start) > 5*time.Second {
		t.Fatalf("cancelled: %v after %s", err, time.Since(start))
	}
}

// TestExportSlowButSteady: data that keeps coming is never taken as a stall.
func TestExportSlowButSteady(t *testing.T) {
	withExportIdle(t, 150*time.Millisecond)
	e := fakeEngine("1.47", func(r *http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		go func() {
			for range 6 {
				time.Sleep(60 * time.Millisecond)
				pw.Write([]byte("chunk"))
			}
			pw.Close()
		}()
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: pr}, nil
	})
	archive := filepath.Join(t.TempDir(), "image.tar")
	if err := exportImage(context.Background(), e, "sha256:"+strings.Repeat("a", 64), "linux/amd64", archive); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(archive); string(b) != strings.Repeat("chunk", 6) {
		t.Fatalf("archive %q", b)
	}
}

// TestExportOtherPlatform: when Docker says the image does not provide the
// platform asked for, the export is asked again without one; and on API
// 1.48 the platform the server has is the one exported.
func TestExportOtherPlatform(t *testing.T) {
	var paths []string
	e := fakeEngine("1.48", func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.RequestURI())
		if r.URL.Query().Get("platform") != "" {
			return reply(404, `{"message":"image with reference x was found but does not provide the specified platform (linux/amd64)"}`), nil
		}
		return reply(200, "archive"), nil
	})
	archive := filepath.Join(t.TempDir(), "image.tar")
	if err := exportImage(context.Background(), e, "sha256:abc", "linux/amd64", archive); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || !strings.Contains(paths[0], "platform=") || strings.Contains(paths[1], "platform=") {
		t.Fatalf("requests %v", paths)
	}
	// Other errors are not asked again.
	paths = nil
	e = fakeEngine("1.48", func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.RequestURI())
		return reply(500, `{"message":"no space left on device"}`), nil
	})
	if err := exportImage(context.Background(), e, "sha256:abc", "linux/amd64", archive); err == nil || len(paths) != 1 {
		t.Fatalf("%v %v", err, paths)
	}

	manifests := `{"Id":"sha256:abc","Manifests":[
 {"Kind":"image","Available":false,"ImageData":{"Platform":{"os":"linux","architecture":"amd64"}}},
 {"Kind":"attestation","Available":true},
 {"Kind":"image","Available":true,"ImageData":{"Platform":{"os":"linux","architecture":"arm64","variant":"v8"}}}]}`
	e = fakeEngine("1.48", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1.48/images/sha256:abc/json" || r.URL.Query().Get("manifests") != "1" {
			return reply(404, "{}"), nil
		}
		return reply(200, manifests), nil
	})
	if got := localPlatform(context.Background(), e, "sha256:abc", "linux/amd64"); got != "linux/arm64/v8" {
		t.Fatalf("platform %q", got)
	}
	if got := localPlatform(context.Background(), e, "sha256:abc", "linux/arm64/v8"); got != "" {
		t.Fatalf("the inspected platform is there, but got %q", got)
	}
	// Engines before 1.48 are not asked.
	if got := localPlatform(context.Background(), fakeEngine("1.47", nil), "sha256:abc", "linux/amd64"); got != "" {
		t.Fatalf("1.47: %q", got)
	}
	// Several platforms on the server: the one its running container runs,
	// asked through the engine's own path prefix.
	several := `{"Id":"sha256:abc","Manifests":[
 {"Kind":"image","Available":true,"ImageData":{"Platform":{"os":"linux","architecture":"amd64"}}},
 {"Kind":"image","Available":true,"ImageData":{"Platform":{"os":"linux","architecture":"arm64","variant":"v8"}}}]}`
	ctrs := `[{"ImageID":"sha256:abc","State":"exited","ImageManifestDescriptor":{"platform":{"os":"linux","architecture":"amd64"}}},
 {"ImageID":"sha256:abc","State":"running","ImageManifestDescriptor":{"platform":{"os":"linux","architecture":"arm64","variant":"v8"}}}]`
	e = fakeEngine("1.48", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/engine/v1.48/images/sha256:abc/json":
			return reply(200, several), nil
		case "/engine/v1.48/containers/json":
			return reply(200, ctrs), nil
		}
		return reply(404, "{}"), nil
	})
	e.Prefix = "/engine/v1.47"
	if got := localPlatform(context.Background(), e, "sha256:abc", "linux/amd64"); got != "linux/arm64/v8" {
		t.Fatalf("several platforms: %q", got)
	}
	if got := exportPath(e.Prefix, "1.48", "sha256:abc", "linux/arm64/v8"); !strings.HasPrefix(got, "/engine/v1.48/images/") {
		t.Fatalf("export path %q", got)
	}
}

// TestWatchStep: a step that writes nothing for the stall time is stopped;
// one that does not stop is left behind; one that keeps writing finishes.
func TestWatchStep(t *testing.T) {
	old := stopGrace
	stopGrace = 200 * time.Millisecond
	defer func() { stopGrace = old }()
	var out bytes.Buffer
	var mu sync.Mutex
	locked := writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return out.Write(p) })
	progress := newProgressWriter(locked)

	w := watchStep(context.Background(), progress, 100*time.Millisecond, func(ctx context.Context) { <-ctx.Done() })
	if !w.Stalled || w.Abandoned {
		t.Fatalf("honours its context: %+v", w)
	}
	var left atomic.Bool
	release := make(chan struct{})
	start := time.Now()
	w = watchStep(context.Background(), progress, 100*time.Millisecond, func(context.Context) { <-release; left.Store(true) })
	if !w.Stalled || !w.Abandoned || time.Since(start) > 5*time.Second {
		t.Fatalf("ignores its context: %+v after %s", w, time.Since(start))
	}
	close(release)
	// Writing every 25ms against a 500ms stall time leaves room for a busy
	// machine; the step still runs for twice the stall time.
	w = watchStep(context.Background(), progress, 500*time.Millisecond, func(ctx context.Context) {
		for range 40 {
			time.Sleep(25 * time.Millisecond)
			fmt.Fprintln(progress, "still working")
		}
	})
	if w.Stalled || w.Abandoned {
		t.Fatalf("kept writing: %+v", w)
	}
	// A stage marked busy (a backup run first) is not a stall. The stall
	// time is fifty ticks, so a busy machine that delays the ticker for a
	// moment does not look like a stall; the stage stays quiet for longer
	// than the stall time, so without busy it would be one.
	oldTick := busyTick
	busyTick = 20 * time.Millisecond
	defer func() { busyTick = oldTick }()
	w = watchStep(context.Background(), progress, time.Second, func(ctx context.Context) {
		working := busy(ctx)
		time.Sleep(1500 * time.Millisecond)
		working()
	})
	if w.Stalled {
		t.Fatalf("busy: %+v", w)
	}
	// The run's cancellation is not a stall.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if w = watchStep(ctx, progress, time.Hour, func(ctx context.Context) { <-ctx.Done() }); w.Stalled {
		t.Fatalf("cancelled: %+v", w)
	}
	if d := stalledDetail(40*time.Minute, watched{Stalled: true}, "Rescanning"); !strings.Contains(d, "wrote nothing for 40m0s") || !strings.Contains(d, "check the Server") {
		t.Fatal(d)
	}
	if got := stallAfter(30*time.Minute, 2*time.Minute); got != imageLimit+stallMargin {
		t.Fatalf("stall %s", got)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestRescanScope: a step's rescan makes SBOMs only for the images the step
// changed, does not try again what failed earlier in the run, and keeps
// the others.
func TestRescanScope(t *testing.T) {
	before := []ContainerState{{Name: "web", ImageID: "sha256:old"}, {Name: "db", ImageID: "sha256:db"}}
	after := []ContainerState{{Name: "web", Image: "web:1", ImageID: "sha256:new"}, {Name: "db", ImageID: "sha256:db"}}
	changed := changedImages(before, after)
	if len(changed) != 1 || !changed["sha256:new"] {
		t.Fatalf("changed %v", changed)
	}
	scope := &verifyScope{Changed: changed, Failed: map[string]string{"sha256:broken": "does not provide the specified platform"}}
	made, failed, kept := planRescan([]string{"sha256:broken", "sha256:db", "sha256:new", "sha256:other"}, scope)
	if !slices.Equal(made, []string{"sha256:new"}) || !slices.Equal(failed, []string{"sha256:broken"}) || !slices.Equal(kept, []string{"sha256:db", "sha256:other"}) {
		t.Fatalf("made %v failed %v kept %v", made, failed, kept)
	}
	// A run's failures are shared between its rescans, by copy.
	ctx := withRunFailures(context.Background())
	first := runFailures(ctx, "web-01")
	first["sha256:broken"] = "export stalled"
	if len(runFailures(ctx, "web-01")) != 0 {
		t.Fatal("a rescan changed the run's failures before recording them")
	}
	recordFailures(ctx, "web-01", first)
	if runFailures(ctx, "web-01")["sha256:broken"] != "export stalled" {
		t.Fatal("failures not kept for the run")
	}
	// The same image on another server is tried there.
	if len(runFailures(ctx, "web-02")) != 0 {
		t.Fatal("a failure on one server skipped the image on another")
	}
}

// TestUnscannedNotVerified: a step whose rescan could not read the image
// its containers run now (or the host's packages, or did not finish) cannot
// be verified, whatever the database says about the old image.
func TestUnscannedNotVerified(t *testing.T) {
	after := []ContainerState{{Name: "web-1", Image: "web:1", ImageID: "sha256:" + strings.Repeat("n", 64)}, {Name: "web-2", Image: "web:1", ImageID: "sha256:" + strings.Repeat("n", 64)}}
	done := scanOutcome{Unread: map[string]string{}, Linked: true, Complete: true}
	if got := unscanned("web-01", false, after, done, nil); len(got) != 0 {
		t.Fatalf("all read: %v", got)
	}
	failed := scanOutcome{Unread: map[string]string{"sha256:" + strings.Repeat("n", 64): "Could not export the image: context deadline exceeded"}, Linked: true, Complete: true}
	got := unscanned("web-01", false, after, failed, fmt.Errorf("Some of web-01 could not be scanned"))
	if len(got) != 1 || !strings.Contains(got[0], "web:1 (nnnnnnnnnnnn) on web-01 could not be scanned (Could not export") {
		t.Fatalf("export failed: %v", got)
	}
	// An unrelated image that failed does not stop a host step's verification.
	if got := unscanned("web-01", true, after, failed, nil); len(got) != 0 {
		t.Fatalf("host step: %v", got)
	}
	host := scanOutcome{Unread: map[string]string{}, HostFailed: "agent offline", Linked: true, Complete: true}
	if got := unscanned("web-01", true, nil, host, nil); len(got) != 1 || !strings.Contains(got[0], "packages of web-01 could not be read") {
		t.Fatalf("host failed: %v", got)
	}
	for name, o := range map[string]scanOutcome{"nothing linked": {}, "not matched": {Linked: true}} {
		if got := unscanned("web-01", false, after, o, context.DeadlineExceeded); len(got) != 1 || !strings.Contains(got[0], "did not finish") {
			t.Fatalf("%s: %v", name, got)
		}
	}
}

// TestRunOutput: layer progress is said once per image with its size,
// lone durations and progress bars are left out, and Compose's obsolete
// version warning appears once per file.
func TestRunOutput(t *testing.T) {
	var out bytes.Buffer
	o := newRunOutput(&out)
	warning := "time=\"2026-12-14T10:00:00Z\" level=warning msg=\"/srv/shop/compose.yaml: the attribute `version` is obsolete, it will be ignored\""
	lines := []string{
		"Running Compose up for shop.",
		warning,
		" db Pulling",
		" 3f4ca61aafcd Pulling fs layer",
		" 3f4ca61aafcd Downloading [==>      ]  5.243MB/31.4MB",
		" 3f4ca61aafcd Downloading [=======> ]  25.1MB/31.4MB",
		" 9b1d2c3e4f5a Downloading [=>       ]  1.2MB/2MB",
		" 9b1d2c3e4f5a Extracting [==================>] 2MB/2MB",
		"Extracting 1B",
		"1 s",
		" 3f4ca61aafcd Pull complete",
		" db Pulled",
		warning,
		"Connecting to web-01 to pull web:1.",
		"web:1 Pulling from team/web ",
		"aabbccddeeff Pulling fs layer ",
		"aabbccddeeff Downloading [=>   ] 1MB/4MB",
		" Digest: sha256:" + strings.Repeat("d", 64),
		" Status: Image is up to date for web:1",
		" ✔ Container shop-db-1  Running",
	}
	io.WriteString(o, strings.Join(lines, "\n")[:200])
	io.WriteString(o, strings.Join(lines, "\n")[200:]+"\n")
	o.Flush()
	got := out.String()
	for _, gone := range []string{"Downloading", "Extracting", "Pulling fs layer", "\n1 s\n", "db Pulling\n", "Pulling from"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still there:\n%s", gone, got)
		}
	}
	// The digest says what was pulled, so it stays.
	for _, want := range []string{" db Pulled (3 layers, 33.4 MB)\n", " Status: Image is up to date for web:1 (1 layer, 4.0 MB)\n", "Running Compose up for shop.\n", " ✔ Container shop-db-1  Running\n", " Digest: sha256:" + strings.Repeat("d", 64) + "\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "is obsolete"); n != 1 {
		t.Errorf("warning %d times:\n%s", n, got)
	}
	// Our own lines that start like a layer's status stay.
	out.Reset()
	fmt.Fprintln(o, "Downloading the advisory database from mirror.")
	o.Flush()
	if out.String() != "Downloading the advisory database from mirror.\n" {
		t.Fatalf("%q", out.String())
	}
}

// TestPullOutput: only Compose and pull output is filtered, and its layer
// lines still count as the step's progress; the run's own lines and a
// Procedure's output reach the log as they are.
func TestPullOutput(t *testing.T) {
	var log bytes.Buffer
	progress := newProgressWriter(&log)
	progress.last.Store(0)
	ctx := context.WithValue(context.Background(), progressKey{}, progress)
	w, done := pullOutput(ctx, progress)
	io.WriteString(w, " 3f4ca61aafcd Downloading [==>      ]  5.243MB/31.4MB\n")
	if progress.quiet() > time.Minute {
		t.Fatal("a filtered layer line did not count as progress")
	}
	io.WriteString(w, " db Pulled\n")
	done()
	// A Procedure's output, written to the run's writer.
	io.WriteString(progress, "Extracting 1B\nDigest: sha256:abc\n")
	got := log.String()
	if strings.Contains(got, "Downloading") || !strings.Contains(got, " db Pulled (1 layer, 31.4 MB)\n") || !strings.Contains(got, "Extracting 1B\nDigest: sha256:abc\n") {
		t.Fatalf("%q", got)
	}
}

// TestStackUpToDate: a stack whose pulls all get the images its containers
// run is not redeployed; one newer image redeploys it.
func TestStackUpToDate(t *testing.T) {
	images := map[string]string{"postgres:16": "sha256:pg", "web:1": "sha256:web"}
	pulls := []string{}
	m := &Module{Pull: func(_ context.Context, _, image string, out io.Writer) error {
		pulls = append(pulls, image)
		return nil
	}}
	e := fakeEngine("1.47", func(r *http.Request) (*http.Response, error) {
		ref := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1.47/images/"), "/json")
		return reply(200, `{"Id":"`+images[ref]+`"}`), nil
	})
	before := []ContainerState{
		{Name: "shop-db-1", Image: "postgres:16", ImageID: "sha256:pg"},
		{Name: "shop-web-1", Image: "web:1", ImageID: "sha256:web"},
		{Name: "shop-web-2", Image: "web:1", ImageID: "sha256:web"},
	}
	stack := Target{Kind: "stack", Name: "shop", Containers: []string{"shop-db-1", "shop-web-1", "shop-web-2"}}
	var out bytes.Buffer
	if !m.stackUpToDate(context.Background(), e, environments.Environment{ID: "e1", Name: "web-01"}, stack, before, &out) {
		t.Fatal("same images: redeployed")
	}
	if !slices.Equal(pulls, []string{"postgres:16", "web:1"}) || !strings.Contains(out.String(), "shop: the pull got the images its services already run") {
		t.Fatalf("pulls %v, output %q", pulls, out.String())
	}
	images["web:1"] = "sha256:newer"
	if m.stackUpToDate(context.Background(), e, environments.Environment{ID: "e1"}, stack, before, io.Discard) {
		t.Fatal("a newer image: not redeployed")
	}
	// Without the step's containers it cannot tell.
	if m.stackUpToDate(context.Background(), e, environments.Environment{ID: "e1"}, Target{Kind: "stack", Name: "shop"}, before, io.Discard) {
		t.Fatal("no containers: not redeployed")
	}
}
