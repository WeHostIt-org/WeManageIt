package fileshare

import (
	"strings"
	"testing"
)

func TestParseSCP(t *testing.T) {
	for cmd, want := range map[string]scpCommand{
		"scp -t /drop/":                 {sink: true, target: "/drop/"},
		"scp -r -t -- '/drop/my dir'":   {sink: true, recursive: true, target: "/drop/my dir"},
		"scp -pdt \"/a b\"":             {sink: true, dirTarget: true, target: "/a b"},
		"scp -f /drop/x\\ y.txt":        {source: true, target: "/drop/x y.txt"},
		"scp -v -f .":                   {source: true, target: "/"},
		"scp -t -- -odd-name":           {sink: true, target: "-odd-name"},
		"scp -f '/it'\"'\"'s here.txt'": {source: true, target: "/it's here.txt"},
	} {
		got, err := parseSCP(cmd)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", cmd, got, err, want)
		}
	}
	for _, cmd := range []string{"ls", "scp", "scp -t", "scp -t -f /x", "scp -t /a /b", "scp -t /x; rm -rf /", "scp -t $(id)", "scp -t `id`", "scp -x -t /", "scp -t '/x", "bash -c 'scp -t /'"} {
		if _, err := parseSCP(cmd); err == nil {
			t.Errorf("%q accepted", cmd)
		}
	}
}

func TestSCPHeader(t *testing.T) {
	if mode, size, name, err := scpHeader("C0644 12 report.txt"); err != nil || mode != "0644" || size != 12 || name != "report.txt" {
		t.Fatalf("%s %d %s %v", mode, size, name, err)
	}
	if _, _, name, err := scpHeader("C0644 1 name with spaces"); err != nil || name != "name with spaces" {
		t.Fatalf("%q %v", name, err)
	}
	for _, line := range []string{"C0644 1 ../x", "C0644 1 a/b", "C0644 1 ..", "C0644 1 .", "C0644 -1 x", "C0644 1", "C644 1 x", "C0644 x y", "D0755 0 /abs", "C0644 1 a\x00b"} {
		if _, _, _, err := scpHeader(line); err == nil {
			t.Errorf("%q accepted", line)
		}
	}
}

func FuzzSCPHeader(f *testing.F) {
	for _, s := range []string{"C0644 12 report.txt", "D0755 0 dir", "C0644 1 ../x", "T1 0 1 0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		if line == "" {
			return
		}
		_, size, name, err := scpHeader(line)
		if err != nil {
			return
		}
		if size < 0 || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			t.Fatalf("accepted %q: %d %q", line, size, name)
		}
	})
}

func FuzzParseSCP(f *testing.F) {
	for _, s := range []string{"scp -t /x", "scp -r -f -- '/a b'", "scp -t \"x\\\"y\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		c, err := parseSCP(cmd)
		if err != nil {
			return
		}
		if c.sink == c.source || c.target == "" {
			t.Fatalf("accepted %q as %+v", cmd, c)
		}
	})
}

func TestReduced(t *testing.T) {
	write, read, upload := capsOf("write"), capsOf("read"), capsOf("upload")
	if reduced(read, write) || !reduced(write, read) || !reduced(read, upload) {
		t.Fatal("reduced")
	}
}
