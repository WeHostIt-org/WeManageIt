package moves

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestMoveOfStackWithCommands: moving a Stack with Stack commands to another
// Server takes what setting the commands there takes; other moves do not.
func TestMoveOfStackWithCommands(t *testing.T) {
	req := func(role string, reach func(kind, id string) bool) *http.Request {
		r := httptest.NewRequest("POST", "/api/moves", nil)
		ctx := platform.WithUser(r.Context(), platform.User{ID: "u1", Role: role})
		if reach != nil {
			ctx = platform.WithReacher(ctx, func(_ *http.Request, level string) platform.Reach {
				return func(kind, id string) bool { return reach(kind, id) }
			})
		}
		return r.WithContext(ctx)
	}
	scripted := source{kind: "stack", id: "s1", scripted: true}
	plain := source{kind: "stack", id: "s1"}
	// An administrator who may not write to the destination Server.
	noDestination := req("admin", func(kind, id string) bool { return !(kind == "server" && id == "dest") })
	if err := mayMoveCommands(noDestination, scripted, "dest"); err == nil || !strings.Contains(err.Error(), "runs commands") {
		t.Fatalf("scripted Stack moved without the destination's write: %v", err)
	}
	if err := mayMoveCommands(noDestination, plain, "dest"); err != nil {
		t.Fatalf("Stack without commands: %v", err)
	}
	if err := mayMoveCommands(req("admin", nil), scripted, "dest"); err != nil {
		t.Fatalf("instance administrator: %v", err)
	}
	if err := mayMoveCommands(req("operator", nil), scripted, "dest"); err == nil {
		t.Fatal("operator moved a scripted Stack")
	}
	if err := mayMoveCommands(noDestination, source{kind: "container", scripted: true}, "dest"); err != nil {
		t.Fatalf("container: %v", err)
	}
}
