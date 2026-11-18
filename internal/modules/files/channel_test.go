package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fileshare"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

type sessionConn struct{ terminal.Session }

// TestAgentFilesThroughChannel: with the file channel, uploads stream to
// the server without the 64 MiB limit, downloads without the 8 MiB one,
// uploads resume, changes go through the channel with the same checks, and
// agents that predate channels keep the host task path.
func TestAgentFilesThroughChannel(t *testing.T) {
	ctx, db := database(t)
	agentID := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'channel',$2)`, agentID, "agent://"+agentID); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	env := &environments.Module{DB: db, Vault: vault}
	if _, err := hosts.New(ctx, db, env); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "srv"), 0o755)
	var tasks []string
	env.AgentHostChange = func(_ context.Context, id, action, path string, c hostinfo.Change, content string) (*http.Response, error) {
		tasks = append(tasks, action+" "+path)
		return reply(200, `{"entry":{"name":"x","type":"file"}}`), nil
	}
	env.AgentHost = func(_ context.Context, id, action, p string) (*http.Response, error) {
		tasks = append(tasks, action+" "+p)
		b, _ := json.Marshal(hostinfo.File{Path: p, Name: filepath.Base(p), Content: []byte("by task")})
		return reply(200, string(b)), nil
	}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { return true }
	share, err := fileshare.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fileshare.New(ctx, db); err != nil {
		t.Fatal("migration must be repeatable", err)
	}
	supported := true
	opened := 0
	share.Open = func(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, error) {
		if agent != agentID {
			t.Errorf("channel to %s", agent)
		}
		if !supported {
			return nil, filechannel.ErrUnsupported
		}
		opened++
		s, err := filechannel.NewSession(root, terminal.FilesSpec{Root: "/", ReadOnly: readOnly})
		if err != nil {
			return nil, err
		}
		return filechannel.NewClient(sessionConn{s})
	}
	t.Cleanup(share.Close)
	m.Share = share
	mux := http.NewServeMux()
	m.Register(mux)
	user := platform.User{ID: platform.ID(), Username: "admin-user", Role: "admin"}
	do := func(method, path string, body io.Reader, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, body).WithContext(platform.WithUser(ctx, user))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	text := func(s string) io.Reader { return strings.NewReader(s) }
	base := "/api/environments/" + agentID + "/host/files"

	// Downloads need Host Management; changes also Allow File Changes.
	do("GET", base+"/download?path=/srv/a.txt", nil, 403)
	if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, agentID); err != nil {
		t.Fatal(err)
	}
	do("PUT", base+"/content?path=/srv/a.txt", text("x"), 403)
	do("POST", base+"/uploads", text(`{"path":"/srv/a.txt","size":1}`), 403)
	do("PUT", base+"/settings", text(`{"allowChanges":true}`), 200)

	// A streamed upload larger than the host task's 64 MiB limit is not
	// held in Core's memory or staged; 9 MiB keeps the test quick while
	// passing the 8 MiB download limit.
	big := make([]byte, 9<<20+17)
	rand.Read(big)
	var out Changed
	json.Unmarshal(do("PUT", base+"/content?path=/srv/big.bin&create=1", bytes.NewReader(big), 200), &out)
	if out.Entry == nil || out.Entry.Size != int64(len(big)) {
		t.Fatalf("entry %+v", out.Entry)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "srv", "big.bin")); !bytes.Equal(got, big) {
		t.Fatal("uploaded content differs")
	}
	do("PUT", base+"/content?path=/srv/big.bin&create=1", text("again"), 409)
	sum := sha256.Sum256(big)
	do("PUT", base+"/content?path=/srv/big.bin&expect="+strings.Repeat("ab", 32), text("stale"), 409)
	do("PUT", base+"/content?path=/srv/big.bin&expect="+hex.EncodeToString(sum[:]), text("edited"), 200)
	do("PUT", base+"/content?path=/proc/x", text("x"), 400)
	if got, _ := os.ReadFile(filepath.Join(root, "srv", "big.bin")); string(got) != "edited" {
		t.Fatalf("edit: %q", got)
	}
	os.WriteFile(filepath.Join(root, "srv", "big.bin"), big, 0o644)
	if got := do("GET", base+"/download?path=/srv/big.bin", nil, 200); !bytes.Equal(got, big) {
		t.Fatal("downloaded content differs")
	}
	do("GET", base+"/download?path=/srv/missing", nil, 404)
	do("GET", base+"/download?path=/srv", nil, 400)

	// Changes through the channel, with the hostinfo refusals.
	do("POST", base+"/change", text(`{"action":"mkdir","path":"/srv/new"}`), 200)
	do("POST", base+"/change", text(`{"action":"mkdir","path":"/srv/new"}`), 409)
	do("POST", base+"/change", text(`{"action":"delete","path":"/proc/1"}`), 400)
	do("POST", base+"/change", text(`{"action":"rename","path":"/srv/new","target":"/srv/renamed"}`), 200)
	if info, err := os.Stat(filepath.Join(root, "srv", "renamed")); err != nil || !info.IsDir() {
		t.Fatal("rename through the channel")
	}

	// A resumable upload: started, interrupted, resumed, committed.
	content := make([]byte, 5<<20+3)
	rand.Read(content)
	var up fileshare.Upload
	start := fmt.Sprintf(`{"path":"/srv/resumed.bin","size":%d,"create":true}`, len(content))
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &up)
	if up.ID == "" || up.Received != 0 {
		t.Fatalf("start %+v", up)
	}
	piece := func(offset, end int, want int) []byte {
		return do("PATCH", fmt.Sprintf("%s/uploads/%s?offset=%d", base, up.ID, offset), bytes.NewReader(content[offset:end]), want)
	}
	piece(0, 2<<20, 200)
	b := piece(4<<20, len(content), 409)
	var off struct{ Received int64 }
	json.Unmarshal(b, &off)
	if off.Received != 2<<20 {
		t.Fatalf("offset answer %s", b)
	}
	do("POST", base+"/uploads/"+up.ID+"/commit", text(`{}`), 409)
	// Starting again resumes where it stands.
	var again fileshare.Upload
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &again)
	if again.ID != up.ID || again.Received != 2<<20 {
		t.Fatalf("resume %+v", again)
	}
	piece(2<<20, len(content), 200)
	do("POST", base+"/uploads/"+up.ID+"/commit", text(`{"sha256":"`+strings.Repeat("00", 32)+`"}`), 409)
	sum = sha256.Sum256(content)
	json.Unmarshal(do("POST", base+"/uploads/"+up.ID+"/commit", text(`{"sha256":"`+hex.EncodeToString(sum[:])+`"}`), 200), &out)
	if got, _ := os.ReadFile(filepath.Join(root, "srv", "resumed.bin")); !bytes.Equal(got, content) {
		t.Fatal("resumed content differs")
	}
	do("POST", base+"/uploads/"+up.ID+"/commit", text(`{}`), 404)
	do("POST", base+"/uploads", text(start), 409)
	entries, _ := os.ReadDir(filepath.Join(root, "srv"))
	for _, e := range entries {
		if hostinfo.IsPart(e.Name()) {
			t.Fatalf("part left: %s", e.Name())
		}
	}
	if len(tasks) != 0 {
		t.Fatalf("host tasks with the channel: %v", tasks)
	}
	if opened != 2 {
		t.Errorf("channels opened %d, want one read-only and one writable", opened)
	}

	// Agents that predate the channel: host tasks, with their limits.
	share.Close()
	supported = false
	if got := do("GET", base+"/download?path=/srv/big.bin", nil, 200); string(got) != "by task" {
		t.Fatalf("download by task %q", got)
	}
	do("PUT", base+"/content?path=/srv/old.txt", text("x"), 200)
	do("POST", base+"/change", text(`{"action":"mkdir","path":"/srv/x"}`), 200)
	do("POST", base+"/uploads", text(start), 501)
	if strings.Join(tasks, ",") != "read /srv/big.bin,write /srv/old.txt,mkdir /srv/x" {
		t.Fatalf("host tasks %v", tasks)
	}

	var n int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='host.download'`).Scan(&n)
	if n != 4 {
		t.Errorf("download audit entries %d", n)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='files.upload' AND outcome='success'`).Scan(&n)
	if n != 3 {
		t.Errorf("upload audit entries %d", n)
	}
}
