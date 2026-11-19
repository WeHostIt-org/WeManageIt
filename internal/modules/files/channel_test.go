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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/auth"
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
	// Shares reference accounts and groups, which the auth module owns.
	if _, err = auth.New(ctx, db, vault, "", false); err != nil {
		t.Fatal(err)
	}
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

	// A piece crossing the size is refused without writing past it, with or
	// without a Content-Length, and the right piece then completes it.
	small := []byte("0123456789")
	start = `{"path":"/srv/crossing.bin","size":10}`
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &up)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=0", strings.NewReader("0123too much here"), 413)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=0", io.MultiReader(strings.NewReader("0123"), strings.NewReader("too much here")), 413)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=0", bytes.NewReader(small[:4]), 200)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=4", io.MultiReader(bytes.NewReader(small[4:]), strings.NewReader("x")), 413)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=4", bytes.NewReader(small[4:]), 200)
	do("POST", base+"/uploads/"+up.ID+"/commit", text(`{}`), 200)
	if got, _ := os.ReadFile(filepath.Join(root, "srv", "crossing.bin")); string(got) != string(small) {
		t.Fatalf("crossing upload %q", got)
	}

	// A cancelled upload is removed at once.
	start = `{"path":"/srv/cancelled.bin","size":10}`
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &up)
	do("PATCH", base+"/uploads/"+up.ID+"?offset=0", bytes.NewReader(small[:3]), 200)
	do("DELETE", base+"/uploads/"+up.ID, nil, 200)
	do("DELETE", base+"/uploads/"+up.ID, nil, 200)
	do("POST", base+"/uploads/"+up.ID+"/commit", text(`{}`), 404)
	noParts := func() {
		t.Helper()
		entries, _ := os.ReadDir(filepath.Join(root, "srv"))
		for _, e := range entries {
			if hostinfo.IsPart(e.Name()) {
				t.Fatalf("part left: %s", e.Name())
			}
		}
	}
	noParts()

	// An upload older than a day is not resumed, and starting the same path
	// again replaces it rather than failing on the unique index.
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &up)
	db.Exec(ctx, `UPDATE file_upload_parts SET touched_at=now()-interval '2 days' WHERE id=$1`, up.ID)
	var fresh fileshare.Upload
	json.Unmarshal(do("POST", base+"/uploads", text(start), 200), &fresh)
	if fresh.ID == up.ID {
		t.Fatal("resumed an upload past its life")
	}
	db.Exec(ctx, `UPDATE file_upload_parts SET touched_at=now()-interval '2 days' WHERE id=$1`, fresh.ID)
	// The sweep leaves parts alone while Allow File Changes is off, and
	// removes them once it is on.
	do("PUT", base+"/settings", text(`{"allowChanges":false}`), 200)
	if err := share.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	var rows int
	db.QueryRow(ctx, `SELECT count(*) FROM file_upload_parts WHERE id=$1`, fresh.ID).Scan(&rows)
	if rows != 1 {
		t.Fatal("swept with changes off")
	}
	do("PUT", base+"/settings", text(`{"allowChanges":true}`), 200)
	if err := share.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM file_upload_parts WHERE id=$1`, fresh.ID).Scan(&rows)
	if rows != 0 {
		t.Fatal("not swept")
	}
	noParts()

	// Names with ; , ' ( ) are encoded in filename* (RFC 5987).
	os.WriteFile(filepath.Join(root, "srv", "a;b,c'(d) é.txt"), []byte("x"), 0o644)
	req := httptest.NewRequest("GET", base+"/download?path="+url.QueryEscape("/srv/a;b,c'(d) é.txt"), nil).WithContext(platform.WithUser(ctx, user))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if cd := rec.Header().Get("Content-Disposition"); rec.Code != 200 || !strings.HasSuffix(cd, "filename*=UTF-8''a%3Bb%2Cc%27%28d%29%20%C3%A9.txt") {
		t.Fatalf("download %d, disposition %q", rec.Code, cd)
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
	if n != 5 {
		t.Errorf("download audit entries %d", n)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='files.upload' AND outcome='success'`).Scan(&n)
	if n != 4 {
		t.Errorf("upload audit entries %d", n)
	}
}

// growing writes more than its file's size said: a log written to while it
// downloads, or a pseudo-file of size 0.
type growing []byte

func (g growing) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(g)
	return int64(n), err
}

// TestServeFile: a file is sent as the size it had, also when it grew; a
// file of size 0 (pseudo-files) streams without Content-Length; a file
// that shrank fails.
func TestServeFile(t *testing.T) {
	for _, c := range []struct {
		name    string
		src     growing
		size    int64
		want    string
		length  string
		success bool
	}{
		{"grew", growing("first part, then more"), 10, "first part", "10", true},
		{"exact", growing("exact"), 5, "exact", "5", true},
		{"pseudo", growing("cpu MHz: 3000"), 0, "cpu MHz: 3000", "", true},
		{"shrank", growing("abc"), 10, "abc", "10", false},
	} {
		w := httptest.NewRecorder()
		ok := serveFile(w, c.src, "f.txt", c.size)
		if ok != c.success || w.Body.String() != c.want || w.Header().Get("Content-Length") != c.length {
			t.Errorf("%s: ok %v body %q length %q", c.name, ok, w.Body.String(), w.Header().Get("Content-Length"))
		}
	}
	if got := extValue("a;b,c'(d) é.txt"); got != "a%3Bb%2Cc%27%28d%29%20%C3%A9.txt" {
		t.Errorf("extValue %q", got)
	}
}
