package remote

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Shared typing (docs/REMOTE-ACCESS.md, "Typing together"): the person
// who opened a terminal session may let up to three others type in it.
// Each needs Watch access to the session's connection, must be able to
// open that connection now, and every access policy that covers it for
// them and for the owner must allow shared typing. They type through the
// watch socket; the session says who may type, the recording marks who
// typed, and the owner takes typing back at once.

// TypistInput names the person to let type.
type TypistInput struct {
	UserID string `json:"userId"`
}

// mayType checks whether u may type in session s now: Watch access, the
// connection open to them, and shared typing allowed by the policies that
// cover them. Its error says why not.
func (m *Module) mayType(ctx context.Context, u platform.User, s Session) error {
	scope, err := m.watchScope(ctx, u)
	if err != nil {
		return errUnavailable("could not check Watch access", err)
	}
	if !scope.covers(s.ConnectionID) {
		return errors.New("They need Watch access to this connection")
	}
	t, err := m.Recheck(ctx, u, s.ConnectionID)
	if err != nil {
		return errors.New("They may not open this connection now")
	}
	if !t.SharedTyping {
		return errors.New("No access policy lets them type in shared sessions here")
	}
	return nil
}

func (m *Module) addTypist(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := person(r)
	var in TypistInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, ok := m.session(w, r, watchScope{})
	if !ok {
		return
	}
	if s.UserID != me.ID {
		platform.Error(w, 403, "Only the person who opened the session chooses who may type in it")
		return
	}
	m.place(&s)
	if !s.Live || s.Elsewhere || m.Invite == nil {
		platform.Error(w, 409, "The session has ended")
		return
	}
	if s.ConnectionID == "" || terminals.Graphical(s.Protocol) || terminals.Service(s.Protocol) != "" {
		platform.Error(w, 409, "Only terminal sessions opened from a connection can be shared for typing")
		return
	}
	// The owner's own policies must allow sharing too.
	if own, err := m.Recheck(ctx, me, s.ConnectionID); err != nil || !own.SharedTyping {
		platform.Error(w, 403, "No access policy lets you share typing in this session")
		return
	}
	in.UserID = strings.TrimSpace(in.UserID)
	if in.UserID == me.ID {
		platform.Error(w, 400, "You already type in your own session")
		return
	}
	who := platform.User{ID: in.UserID}
	if !anyUUID.MatchString(in.UserID) || m.DB.QueryRow(ctx, `SELECT username,role FROM users WHERE id::text=$1`+m.usersHere(ctx, "users.id", 2),
		in.UserID, int64(tenant.Of(ctx))).Scan(&who.Username, &who.Role) != nil {
		platform.Error(w, 400, "Choose a person of this organisation")
		return
	}
	if err := m.mayType(ctx, who, s); err != nil {
		if errors.Is(err, platform.ErrCheckUnavailable) {
			platform.Error(w, 503, "Could not check their access")
			return
		}
		platform.Error(w, 403, err.Error())
		return
	}
	if err := m.Invite(s.TerminalID, me.ID, terminals.Typist{ID: who.ID, Name: who.Username}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	m.audit(r, "remote.session.typist.add", "remote-session:"+s.ID, "success", map[string]any{"terminal": s.TerminalID, "typist": who.Username, "typistId": who.ID})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeTypist(w http.ResponseWriter, r *http.Request) {
	me := person(r)
	s, ok := m.session(w, r, watchScope{all: realAdmin(r)})
	if !ok {
		return
	}
	if s.UserID != me.ID && !realAdmin(r) {
		platform.Error(w, 403, "Only the person who opened the session, or an administrator, takes typing back")
		return
	}
	if m.Uninvite == nil {
		platform.Error(w, 409, "The session has ended")
		return
	}
	owner := me.ID
	if s.UserID != me.ID {
		owner = ""
	}
	user := r.PathValue("user")
	if err := m.Uninvite(s.TerminalID, owner, user); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	m.audit(r, "remote.session.typist.remove", "remote-session:"+s.ID, "success", map[string]any{"terminal": s.TerminalID, "typistId": user})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
