package actions

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentLogCodex: the events of `codex exec --json` become lines a
// person can follow, and the last message the result. The end-to-end test
// (TestAgentLibrary) covers Claude Code's.
func TestAgentLogCodex(t *testing.T) {
	var out bytes.Buffer
	l := &agentLog{out: &out}
	for _, part := range []string{
		"Installing Codex CLI.\n{\"type\":\"thread.started\",\"thr", "ead_id\":\"t-9\"}\n",
		`{"type":"turn.started"}` + "\n",
		`{"type":"item.started","item":{"type":"command_execution","command":"go test ./..."}}` + "\n",
		`{"type":"item.completed","item":{"type":"command_execution","command":"go test ./...","exit_code":1}}` + "\n",
		`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"a.go","kind":"update"}]}}` + "\n",
		`{"type":"item.completed","item":{"type":"agent_message","text":"Fixed."}}` + "\n",
		`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}` + "\n",
		`{"not":"an event"}`,
	} {
		if n, err := l.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	l.Close()
	want := "Installing Codex CLI.\n> go test ./...\n  exited with status 1\n> update a.go\nFixed.\nTurn finished: 10 tokens in, 2 out.\n{\"not\":\"an event\"}\n"
	if out.String() != want {
		t.Fatalf("log:\n%s", out.String())
	}
	var res map[string]any
	json.Unmarshal(l.result(), &res)
	if res["result"] != "Fixed." || res["session"] != "t-9" || res["turns"] != float64(1) || l.failed {
		t.Fatalf("result %v", res)
	}
	l.Write([]byte(`{"type":"turn.failed","error":{"message":"out of tokens"}}` + "\n"))
	if !l.failed || !strings.Contains(out.String(), "Agent error: out of tokens") {
		t.Fatal(out.String())
	}

	// An agent without events: its output is the result. A line too long to
	// read is left out and the next one is kept.
	out.Reset()
	l = &agentLog{out: &out}
	l.Write(bytes.Repeat([]byte("x"), maxAgentLine+5))
	l.Write([]byte("yy\n42\n"))
	if out.String() != "[a line over 1 MB was left out]\n42\n" {
		t.Fatalf("%.80q", out.String())
	}
	json.Unmarshal(l.result(), &res)
	if res["result"] != "42" {
		t.Fatalf("result %v", res)
	}
}

// TestUnpackKeepsFilesInside: an archive from a container writes regular
// files into its folder only.
func TestUnpackKeepsFilesInside(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(h tar.Header, body string) {
		h.Size, h.Mode = int64(len(body)), 0o777
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	add(tar.Header{Name: "out/", Typeflag: tar.TypeDir}, "")
	add(tar.Header{Name: "out/a/b.txt", Typeflag: tar.TypeReg}, "ok")
	add(tar.Header{Name: "out/../../../evil/x.txt", Typeflag: tar.TypeReg}, "no")
	add(tar.Header{Name: "out/link", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, "")
	add(tar.Header{Name: "out/link/passwd", Typeflag: tar.TypeReg}, "inside")
	add(tar.Header{Name: "out/web/node_modules/x.js", Typeflag: tar.TypeReg}, "no")
	tw.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	n, err := unpack(tar.NewReader(&buf), dir, uncopied)
	if err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a/b.txt")); string(b) != "ok" {
		t.Fatalf("%q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "link/passwd")); string(b) != "inside" {
		t.Fatalf("%q", b)
	}
	if list, _ := os.ReadDir(root); len(list) != 1 {
		t.Fatalf("files outside: %v", list)
	}
	if _, err := os.Stat(filepath.Join(dir, "web")); err == nil {
		t.Fatal("node_modules was copied")
	}
}

func TestMountAndArtifactFolders(t *testing.T) {
	mount := func(paths ...string) error {
		s := Settings{}
		for i, p := range paths {
			s.Volumes = append(s.Volumes, Volume{Name: "v" + string(rune('a'+i)), Path: p})
		}
		return s.checkMounts()
	}
	for _, ok := range [][]string{{"data"}, {"/workspace"}, {"/srv/a", "/srv/b"}, {"data", "/data"}} {
		if err := mount(ok...); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{"/"}, {"/etc"}, {"/usr/lib"}, {"/work/x"}, {"/a/../etc"}, {"../x"}, {"node_modules"}, {"/a", "/a/b"}, {"data", "data"}, {"a", "b", "c", "d", "e"}} {
		if mount(bad...) == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	for in, want := range map[string]string{"/builds/": "builds", "a/b": "a/b", "": ""} {
		if got, err := storageFolder(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"a/../b", "a//b", "volumes/x", "a\\b"} {
		if _, err := storageFolder(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
