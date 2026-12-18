package terminals

import "testing"

// TestNarrower: a graphical session ends when the policies now give it
// fewer rights than it opened with; more rights do not end it.
func TestNarrower(t *testing.T) {
	was := RemoteTarget{Clipboard: true, ClipboardKB: 8, FileTransfer: true, TransferMB: 10, Audio: true, Resize: true}
	if narrower(was, was) {
		t.Fatal("same rights ended it")
	}
	more := was
	more.Drive, more.ClipboardKB = true, 16
	if narrower(more, was) {
		t.Fatal("more rights ended it")
	}
	for name, change := range map[string]func(*RemoteTarget){
		"clipboard":       func(r *RemoteTarget) { r.Clipboard = false },
		"clipboard limit": func(r *RemoteTarget) { r.ClipboardKB = 4 },
		"files":           func(r *RemoteTarget) { r.FileTransfer = false },
		"file limit":      func(r *RemoteTarget) { r.TransferMB = 1 },
		"audio":           func(r *RemoteTarget) { r.Audio = false },
		"resize":          func(r *RemoteTarget) { r.Resize = false },
	} {
		now := was
		change(&now)
		if !narrower(now, was) {
			t.Errorf("%s: fewer rights kept the session", name)
		}
	}
}
