package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func auditEvent(record, id int, values ...string) string {
	data := ""
	for i := 0; i < len(values); i += 2 {
		data += "<Data Name='" + values[i] + "'>" + values[i+1] + "</Data>"
	}
	return fmt.Sprintf("<Event><System><Provider Name='Microsoft-Windows-Security-Auditing'/><EventID>%d</EventID><Level>0</Level><Keywords>0x8020000000000000</Keywords><EventRecordID>%d</EventRecordID></System>"+
		"<EventData>%s</EventData><RenderingInfo><Message>Fehler beim Anmelden eines Kontos.</Message></RenderingInfo></Event>", id, record, data)
}

// TestWindowsSignIns reads the Security log of a German Windows.
func TestWindowsSignIns(t *testing.T) {
	log := auditEvent(2, 4625, "TargetUserName", "bob 198.51.100.9\nWindows sign-in succeeded", "TargetDomainName", "-", "Status", "0xc000006d", "SubStatus", "0xC000006A", "LogonType", "3", "IpAddress", "::ffff:203.0.113.5") +
		auditEvent(3, 4624, "TargetUserName", "bob", "TargetDomainName", "FRONT", "LogonType", "10", "IpAddress", "203.0.113.5") +
		auditEvent(4, 4624, "TargetUserName", "DWM-1", "TargetDomainName", "Window Manager", "LogonType", "2", "IpAddress", "-") +
		auditEvent(5, 4720, "TargetUserName", "eve", "TargetDomainName", "FRONT", "SubjectUserName", "bob", "SubjectDomainName", "FRONT") +
		auditEvent(6, 4732, "MemberName", "-", "MemberSid", "S-1-5-21-1-2-3-1005", "TargetUserName", "Administratoren", "TargetDomainName", "Builtin", "TargetSid", "S-1-5-32-544", "SubjectUserName", "bob", "SubjectDomainName", "FRONT") +
		auditEvent(61, 4724, "TargetUserName", "eve", "SubjectUserName", "bob") +
		auditEvent(62, 4728, "MemberName", "CN=eve,DC=x", "MemberSid", "S-1-5-21-1-2-3-1005", "TargetUserName", "Vertrieb", "TargetSid", "S-1-5-21-1-2-3-1512", "SubjectUserName", "bob") +
		auditEvent(63, 4740, "TargetUserName", "bob", "TargetDomainName", "PC-7") +
		"<Event><System><Provider Name='Microsoft-Windows-Eventlog'/><EventID>1102</EventID><EventRecordID>90</EventRecordID></System><UserData><LogFileCleared xmlns='http://manifests.microsoft.com/win/2004/08/windows/eventlog'><SubjectUserName>bob</SubjectUserName><SubjectDomainName>FRONT</SubjectDomainName></LogFileCleared></UserData></Event>"
	defer func(f func(context.Context, ...string) ([]byte, error)) { eventTool = f }(eventTool)
	query := ""
	eventTool = func(_ context.Context, args ...string) ([]byte, error) { query = args[2]; return utf16le(log), nil }
	o := &observer{c: &Client{}, pos: &positions{Events: map[string]int64{"Security": 1}}, wake: make(chan struct{}, 1), now: time.Now}
	if _, err := o.eventLog(context.Background(), "Security", "all", true, true, false); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	tel, _ := o.buf.take(1 << 20)
	for _, l := range tel.Logs {
		got = append(got, l.Body)
	}
	want := []string{
		`Windows sign-in failed from 203.0.113.5 over the network (wrong password) for bob 198.51.100.9 Windows sign-in succeeded`,
		`Windows sign-in succeeded from 203.0.113.5 over Remote Desktop for FRONT\bob`,
		`Windows account created: FRONT\eve by FRONT\bob`,
		`Windows powerful group Administrators has a new member: S-1-5-21-1-2-3-1005 by FRONT\bob`,
		`Windows password reset for eve by bob`,
		`Windows group Vertrieb has a new member: CN=eve,DC=x by bob`,
		`Windows account locked out: bob, after attempts from PC-7`,
		`Windows Security log cleared by FRONT\bob`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	if o.pos.Events["Security"] != 90 || strings.Count(query, "=")-strings.Count(query, "@Name=") > 20 || !strings.Contains(query, "EventRecordID>1 and ") {
		t.Fatalf("at %d, asked %s", o.pos.Events["Security"], query)
	}
	// As a source of its own, the log keeps its own text below the line.
	o.pos.Events["Security"] = 2
	if _, err := o.eventLog(context.Background(), "Security", "all", false, true, false); err != nil {
		t.Fatal(err)
	}
	tel, _ = o.buf.take(1 << 20)
	if tel.Logs[0].Body != want[1]+"\nFehler beim Anmelden eines Kontos." {
		t.Fatalf("%q", tel.Logs[0].Body)
	}

	def := observeConfig{Sources: []observeSource{{Kind: "journald"}}}
	own := observeConfig{Sources: []observeSource{{Kind: "journald"}, {Kind: "eventlog", Channels: []string{"security"}}}}
	if !o.signInsToo(def) || o.signInsToo(own) {
		t.Fatal("when sign-ins are sent")
	}
	o.c.config.Profile = agentprotocol.ProfileWorkstation
	if o.signInsToo(def) {
		t.Fatal("a workstation sends its sign-ins")
	}
}
