package remote

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
)

func TestBlockedAndCleanPath(t *testing.T) {
	exts := []string{"exe", "ps1"}
	for name, want := range map[string]bool{"setup.EXE": true, "/tmp/a.ps1": true, "notes.txt": false, "Makefile": false, "a.exe.txt": false} {
		if blocked(name, exts) != want {
			t.Errorf("%s: blocked %v", name, !want)
		}
	}
	for in, want := range map[string]string{"": ".", "a/../b": "b", "/etc//x/": "/etc/x"} {
		if got, err := cleanPath(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"a\x00b", "a\nb", strings.Repeat("a", maxPath+1)} {
		if _, err := cleanPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestForwardRefusedWhenRecordingRequired(t *testing.T) {
	dial := func(context.Context) (net.Conn, error) { return nil, io.EOF }
	if _, err := openForward(&terminals.RemoteTarget{RecordingRequired: true}, Connection{}, dial); err == nil {
		t.Fatal("a policy that requires recording refuses a forward")
	}
	if _, err := openForward(&terminals.RemoteTarget{}, Connection{Recording: "required"}, dial); err == nil {
		t.Fatal("a connection that requires recording refuses a forward")
	}
	s, err := openForward(&terminals.RemoteTarget{Host: "db.example.com", Port: 5432}, Connection{}, dial)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 200)
	n, _ := s.Read(buf)
	if !strings.Contains(string(buf[:n]), "db.example.com:5432") {
		t.Fatalf("the log names the target: %q", buf[:n])
	}
	if k, err := s.Write([]byte("typed")); k != 5 || err != nil {
		t.Fatal("input is dropped")
	}
	s.Close()
	if _, err := s.Read(buf); err != io.EOF {
		t.Fatalf("a closed forward ends its log: %v", err)
	}
}

// TestPortForwardNeedsApproval: standing access, an administrator's too,
// lets a person ask for a forward, never open one; an approved request
// opens it without any policy asking.
func TestPortForwardNeedsApproval(t *testing.T) {
	m := &Module{Now: time.Now}
	conn := Connection{ID: "c1", FolderID: "f1", Protocol: "tcp", Host: "db.example.com", Port: 5432}
	g := &gate{u: platform.User{ID: "a1", Role: "admin"}, principals: []string{"user:a1"}, folders: map[string]Folder{"f1": {ID: "f1"}},
		grants: map[string]AccessRequest{}, reach: map[string]bool{}, now: time.Now()}
	ctx := context.Background()
	if v := g.judge(ctx, m, conn); v.Open || !v.Request || !v.Visible {
		t.Fatalf("a forward without approval %+v", v)
	}
	g.grants["c1"] = AccessRequest{ID: "r1", ConnectionID: "c1", Minutes: 30, Fingerprint: fingerprint(conn, 30)}
	if v := g.judge(ctx, m, conn); !v.Open || v.Grant == nil {
		t.Fatalf("an approved forward %+v", v)
	}
	moved := conn
	moved.Port = 22
	if v := g.judge(ctx, m, moved); v.Open {
		t.Fatalf("approval counts only for the port approved %+v", v)
	}
}

// fakeCalendar is a Change Calendar for the gate.
type fakeCalendar struct {
	on     map[string]bool
	frozen string
	err    error
}

func (f fakeCalendar) WindowsOn(context.Context, []string, time.Time) (map[string]bool, error) {
	return f.on, f.err
}
func (f fakeCalendar) Frozen(context.Context, string) (string, error) { return f.frozen, f.err }
func (f fakeCalendar) Windows(context.Context) ([]changes.Window, error) {
	return []changes.Window{{ID: "w1", Title: "Weekend"}}, f.err
}

func TestChangeFreezeClosesConnections(t *testing.T) {
	conn := Connection{ID: "c1", FolderID: "f1", Protocol: "ssh", EnvironmentID: "e1"}
	base := func(cal Calendar) (*Module, *gate) {
		m := &Module{Now: time.Now, Calendar: cal}
		g := &gate{u: platform.User{ID: "a1", Role: "admin"}, principals: []string{"user:a1"}, folders: map[string]Folder{"f1": {ID: "f1"}},
			grants: map[string]AccessRequest{}, reach: map[string]bool{}, now: time.Now(),
			policies: []Policy{{Name: "Freeze", Enabled: true, Principals: []string{"user:a1"}, Folders: []string{"f1"}, ChangeFreezes: true, BreakGlass: true}}}
		return m, g
	}
	ctx := context.Background()
	m, g := base(fakeCalendar{})
	if v := g.judge(ctx, m, conn); !v.Open {
		t.Fatalf("no freeze %+v", v)
	}
	m, g = base(fakeCalendar{frozen: "Release freeze"})
	if v := g.judge(ctx, m, conn); v.Open || !strings.Contains(v.Why, "Release freeze") {
		t.Fatalf("a freeze closes it %+v", v)
	}
	g.grants["c1"] = AccessRequest{ID: "r1", ConnectionID: "c1", BreakGlass: true, Minutes: 30, Fingerprint: fingerprint(conn, 30)}
	if v := g.judge(ctx, m, conn); !v.Open {
		t.Fatalf("break-glass goes through a freeze %+v", v)
	}
	// A calendar that cannot answer closes it.
	m, g = base(fakeCalendar{err: io.ErrUnexpectedEOF})
	if v := g.judge(ctx, m, conn); v.Open {
		t.Fatalf("an unreadable calendar %+v", v)
	}
	m, g = base(nil)
	if v := g.judge(ctx, m, conn); v.Open {
		t.Fatalf("no calendar while a policy asks for freezes %+v", v)
	}
}

func TestValidateRA5(t *testing.T) {
	m := &Module{Calendar: fakeCalendar{}}
	ctx := context.Background()
	p := Policy{Commands: []CommandInput{{Pattern: " ^rm ", Action: "DENY"}}, BlockedExtensions: []string{".EXE", "exe", " ps1"}, ChangeWindows: []string{"W1"}}
	if err := m.validateRA5(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if p.Commands[0].Pattern != "^rm" || p.Commands[0].Action != "deny" || len(p.BlockedExtensions) != 2 || p.ChangeWindows[0] != "w1" {
		t.Fatalf("cleaned %+v", p)
	}
	for name, bad := range map[string]Policy{
		"pattern":   {Commands: []CommandInput{{Pattern: "(", Action: "deny"}}},
		"action":    {Commands: []CommandInput{{Pattern: "x", Action: "block"}}},
		"long":      {Commands: []CommandInput{{Pattern: strings.Repeat("a", maxCommandPattern+1), Action: "deny"}}},
		"extension": {BlockedExtensions: []string{"a b"}},
		"window":    {ChangeWindows: []string{"w9"}},
	} {
		if err := m.validateRA5(ctx, &bad); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	many := Policy{}
	for range maxCommandRules + 1 {
		many.Commands = append(many.Commands, CommandInput{Pattern: "x", Action: "deny"})
	}
	if err := m.validateRA5(ctx, &many); err == nil {
		t.Error("too many rules accepted")
	}
}

func TestMarkerInRecording(t *testing.T) {
	evs := []event{{ms: 0, kind: kindOutput, data: []byte("$ ")}, {ms: 10, kind: kindMarker, data: []byte("Typed by guest")}, {ms: 20, kind: kindOutput, data: []byte("ls\r\n")}}
	back, err := decodeEvents(encodeEvents(evs))
	if err != nil || len(back) != 3 || back[1].kind != kindMarker {
		t.Fatalf("%v %+v", err, back)
	}
	var b bytes.Buffer
	cw, err := newCastWriter(&b, map[string]any{"version": 2, "width": 80, "height": 24}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range back {
		if err := cw.write(e); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(b.String(), `[0.010, "m", "Typed by guest"]`) {
		t.Fatalf("cast %s", b.String())
	}
}
