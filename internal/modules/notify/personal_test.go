package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestPersonal: a personal note reaches only its person, through their
// preferences, is never routed and stays off the Events page.
func TestPersonal(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	db := h.nm.DB
	h.nm.Channels = h.am
	h.am.Prefs = h.nm
	h.am.Now = func() time.Time { return h.now }
	uid, other := platform.ID(), platform.ID()
	for _, id := range []string{uid, other} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','operator')`, id, "p"+id[:6]); err != nil {
			t.Fatal(err)
		}
	}
	inbox := func(id string) []string {
		t.Helper()
		rows, err := db.Query(ctx, `SELECT title FROM user_notifications WHERE user_id::text=$1 ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	note := PersonalNote{Type: "work.issue.commented", Severity: "info", Title: "ada commented on OPS-1", Body: "Secret summary", Link: "#work/OPS-1", Context: "Work"}
	// Below the default minimum level (warning): only InboxAlways keeps it.
	if err := h.nm.Personal(ctx, uid, note); err != nil {
		t.Fatal(err)
	}
	if got := inbox(uid); len(got) != 0 {
		t.Fatalf("an info note passed the minimum level: %v", got)
	}
	note.InboxAlways = true
	if err := h.nm.Personal(ctx, uid, note); err != nil {
		t.Fatal(err)
	}
	if got := inbox(uid); len(got) != 1 || got[0] != note.Title {
		t.Fatalf("inbox: %v", got)
	}
	if got := inbox(other); len(got) != 0 {
		t.Fatalf("someone else got it: %v", got)
	}
	// A warning reaches the inbox through the preferences, once.
	if err := h.nm.Personal(ctx, uid, PersonalNote{Type: "work.issue.mentioned", Severity: "warning", Title: "Mentioned In OPS-1", Context: "Work", InboxAlways: true}); err != nil {
		t.Fatal(err)
	}
	if got := inbox(uid); len(got) != 2 {
		t.Fatalf("inbox after a mention: %v", got)
	}
	// Never routed, generic in the event log, and off the Events page.
	var unrouted, leaked int
	_ = db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE routed_at IS NULL),count(*) FILTER (WHERE title LIKE '%OPS-1%' OR body LIKE '%Secret%') FROM notify_events WHERE type LIKE 'work.%'`).Scan(&unrouted, &leaked)
	if unrouted != 0 || leaked != 0 {
		t.Fatalf("%d unrouted, %d with the note's text", unrouted, leaked)
	}
	r := httptest.NewRequest("GET", "/api/notify/events", nil)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: platform.ID(), Username: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "work.issue") {
		t.Fatalf("the Events page lists personal notes: %s", w.Body.String())
	}
	// A mute stops even the inbox.
	until := h.now.Add(time.Hour)
	b, _ := json.Marshal(map[string]any{"until": until})
	r = httptest.NewRequest("PUT", "/api/me/notify/mute", bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: uid, Username: "p", Role: "operator"}))
	w = httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("mute: %d %s", w.Code, w.Body.String())
	}
	if err := h.nm.Personal(ctx, uid, note); err != nil {
		t.Fatal(err)
	}
	if got := inbox(uid); len(got) != 2 {
		t.Fatalf("a muted person got a note: %v", got)
	}
}
