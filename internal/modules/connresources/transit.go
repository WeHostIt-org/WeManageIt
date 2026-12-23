package connresources

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Workspace keys wrapped by OpenBao transit: with a transit key set on a
// backend, each workspace's data key, sealed with Core's master key as
// always, is encrypted once more by the backend. Opening one then needs
// both: the database and Core's master key are not enough, and neither is
// the backend, which only ever sees the sealed form.
//
// Rotating the transit key makes a new version and moves each workspace
// key to it one by one. Older versions keep decrypting, so nothing waits.
// A wrapped key names its backend and transit key, so it opens while
// others are being moved.

const transitPrefix = "transit:"

// transitKeep is how long Core keeps an unwrapped key in memory, still
// sealed with the master key, so a short outage of the backend does not
// stop every Credential.
const transitKeep = 5 * time.Minute

type unwrapped struct {
	sealed string
	until  time.Time
}

var unwraps sync.Map

// envelope is a wrapped key as stored: the backend, its transit key as
// <mount>/<key>, and the ciphertext.
func envelope(backend, key, ciphertext string) string {
	return transitPrefix + backend + ":" + key + ":" + ciphertext
}

func splitEnvelope(s string) (backend, key, ciphertext string, ok bool) {
	rest, found := strings.CutPrefix(s, transitPrefix)
	if !found {
		return "", "", "", false
	}
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// unwrap turns a stored key into its master-sealed form; one that is not
// wrapped is that already.
func (m *Module) unwrap(ctx context.Context, stored string) (string, error) {
	backend, key, ciphertext, ok := splitEnvelope(stored)
	if !ok {
		return stored, nil
	}
	id := sha256.Sum256([]byte(stored))
	if v, ok := unwraps.Load(id); ok && time.Now().Before(v.(unwrapped).until) {
		return v.(unwrapped).sealed, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, _, _, err := m.openBackend(ctx, backend)
	if err != nil {
		return "", err
	}
	mount, name, _ := strings.Cut(key, "/")
	sealed, err := c.Unwrap(ctx, mount, name, ciphertext)
	if err != nil {
		return "", err
	}
	unwraps.Range(func(k, v any) bool {
		if time.Now().After(v.(unwrapped).until) {
			unwraps.Delete(k)
		}
		return true
	})
	unwraps.Store(id, unwrapped{sealed, time.Now().Add(transitKeep)})
	return sealed, nil
}

// wrap encrypts a master-sealed key with the transit key in use, if there
// is one, and checks that it opens again before anything relies on it.
func (m *Module) wrap(ctx context.Context, sealed string) (string, error) {
	var backend, key string
	err := m.DB.QueryRow(ctx, `SELECT id::text,transit_key FROM secret_backends WHERE transit_key<>'' ORDER BY id LIMIT 1`).Scan(&backend, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return sealed, nil
	}
	if err != nil {
		return "", errors.New("Could not load the secret backends")
	}
	return m.wrapWith(ctx, backend, key, sealed)
}

func (m *Module) wrapWith(ctx context.Context, backend, key, sealed string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, _, _, err := m.openBackend(ctx, backend)
	if err != nil {
		return "", err
	}
	mount, name, _ := strings.Cut(key, "/")
	ciphertext, err := c.Wrap(ctx, mount, name, sealed)
	if err != nil {
		return "", err
	}
	if back, err := c.Unwrap(ctx, mount, name, ciphertext); err != nil {
		return "", err
	} else if back != sealed {
		return "", errors.New("The transit key does not decrypt what it encrypted. Nothing was changed.")
	}
	return envelope(backend, key, ciphertext), nil
}

// TransitInput changes how workspace keys are wrapped: wrap with Key,
// rotate the transit key, or unwrap back to Core's master key alone.
type TransitInput struct {
	Action string `json:"action"`
	Key    string `json:"key"`
	// Reason is needed to unwrap, which another administrator approves.
	Reason string `json:"reason"`
}

// TransitResult is how many workspace keys were moved, and how many are
// left because the backend stopped answering. Doing it again goes on.
type TransitResult struct {
	// Waiting: another administrator was asked, and nothing was moved.
	Waiting bool   `json:"waiting"`
	Moved   int    `json:"moved"`
	Left    int    `json:"left"`
	Error   string `json:"error"`
}

func (m *Module) transit(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	var in TransitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	c, _, id, err := m.openBackend(ctx, r.PathValue("id"))
	if err != nil {
		status := 409
		if id == "" {
			status = 404
		}
		platform.Error(w, status, err.Error())
		return
	}
	var current string
	var other bool
	if err = m.DB.QueryRow(ctx, `SELECT transit_key,EXISTS(SELECT 1 FROM secret_backends o WHERE o.transit_key<>'' AND o.id<>b.id) FROM secret_backends b WHERE id::text=$1`, id).Scan(&current, &other); err != nil {
		platform.Error(w, 500, "Could not load the backend")
		return
	}
	in.Key = strings.Trim(strings.TrimSpace(in.Key), "/")
	switch {
	case in.Action == "wrap" && !roleRe.MatchString(in.Key):
		platform.Error(w, 400, "Name the transit key as <mount>/<key>, such as transit/wemanageit")
		return
	case in.Action == "wrap" && other:
		platform.Error(w, 409, "Another backend wraps workspace keys already. Stop that first.")
		return
	case (in.Action == "rotate" || in.Action == "unwrap") && current == "" && !m.wrapped(ctx, id):
		platform.Error(w, 409, "This backend does not wrap workspace keys")
		return
	case in.Action != "wrap" && in.Action != "rotate" && in.Action != "unwrap":
		platform.Error(w, 400, "The action is wrap, rotate or unwrap")
		return
	}
	if !m.recent(w, r) {
		return
	}
	approver := ""
	// Unwrapping takes away what keeps Credentials closed to whoever has the
	// database and the master key. Going on with one that was agreed to and
	// did not finish needs no new approval.
	if in.Action == "unwrap" && current != "" {
		if m.Agree == nil {
			platform.Error(w, 503, "Approvals are unavailable")
			return
		}
		var waiting bool
		approver, waiting, err = m.Agree(ctx, r, "transit", "transit:"+id+":"+current, in.Reason, "Stop wrapping workspace keys with "+c.B.Name,
			"The database and Core's master key together then open every Credential again, without "+c.B.Name+".", "secret.backend.unwrap")
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if waiting {
			platform.JSON(w, 202, TransitResult{Waiting: true})
			return
		}
	}
	switch in.Action {
	case "wrap":
		// Try the key first: a wrong name or a missing permission must not
		// become the way new keys are wrapped.
		if _, err = m.wrapWith(ctx, id, in.Key, "check"); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		current = in.Key
	case "rotate":
		mount, name, _ := strings.Cut(current, "/")
		if current == "" {
			err = errors.New("Wrap the keys again before you rotate")
		} else {
			err = c.RotateTransit(ctx, mount, name)
		}
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	case "unwrap":
		current = ""
	}
	// From here on new and rotated workspace keys follow the new choice.
	if _, err = m.DB.Exec(ctx, `UPDATE secret_backends SET transit_key=$2 WHERE id::text=$1`, id, current); err != nil {
		platform.Error(w, 500, "Could not save the backend")
		return
	}
	out := m.move(ctx, id, current)
	outcome := "success"
	if out.Left > 0 {
		outcome = "failed"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.backend.transit", c.B.Name, outcome, map[string]any{"action": in.Action, "key": current, "moved": out.Moved, "left": out.Left, "reason": in.Reason, "approver": approver}))
	platform.JSON(w, 200, out)
}

func (m *Module) wrapped(ctx context.Context, id string) (ok bool) {
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_keys WHERE key LIKE $1)`, transitPrefix+id+":%").Scan(&ok)
	return ok
}

// move brings every workspace key to the newest version of a transit key,
// or back to the master key alone. Each is replaced only if it is still
// what was read, so a rotation of the workspace key at the same time wins.
func (m *Module) move(ctx context.Context, backend, key string) (out TransitResult) {
	rows, err := m.DB.Query(ctx, `SELECT workspace_id::text,key FROM workspace_keys ORDER BY workspace_id`)
	if err != nil {
		return TransitResult{Error: "Could not load the workspace keys", Left: 1}
	}
	type row struct{ id, key string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.key)
	})
	if err != nil {
		return TransitResult{Error: "Could not load the workspace keys", Left: 1}
	}
	for _, x := range list {
		next, err := m.moved(ctx, x.key, backend, key)
		if err == nil && next != x.key {
			_, err = m.DB.Exec(ctx, `UPDATE workspace_keys SET key=$3 WHERE workspace_id::text=$1 AND key=$2`, x.id, x.key, next)
		}
		if err != nil {
			out.Left++
			out.Error = err.Error()
			continue
		}
		if next != x.key {
			out.Moved++
		}
	}
	return out
}

func (m *Module) moved(ctx context.Context, stored, backend, key string) (string, error) {
	at, with, ciphertext, wrapped := splitEnvelope(stored)
	switch {
	case key == "" && (!wrapped || at != backend):
		return stored, nil
	case key == "":
		return m.unwrap(ctx, stored)
	case wrapped && at == backend && with == key:
		c, _, _, err := m.openBackend(ctx, backend)
		if err != nil {
			return "", err
		}
		mount, name, _ := strings.Cut(key, "/")
		next, err := c.Rewrap(ctx, mount, name, ciphertext)
		if err != nil {
			return "", err
		}
		return envelope(backend, key, next), nil
	}
	sealed, err := m.unwrap(ctx, stored)
	if err != nil {
		return "", err
	}
	return m.wrapWith(ctx, backend, key, sealed)
}

// Reseal moves the workspace keys that a backend wraps to another master
// key (internal/keyring): the value inside the envelope is what the master
// key sealed.
func (m *Module) Reseal(ctx context.Context, dry bool, reseal func(string) (string, bool)) (int, error) {
	rows, err := m.DB.Query(ctx, `SELECT workspace_id::text,key FROM workspace_keys WHERE key LIKE $1`, transitPrefix+"%")
	if err != nil {
		return 0, errors.New("Could not load the workspace keys")
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Key string }])
	if err != nil {
		return 0, errors.New("Could not load the workspace keys")
	}
	n := 0
	for _, x := range list {
		sealed, err := m.unwrap(ctx, x.Key)
		if err != nil {
			return n, err
		}
		next, changed := reseal(sealed)
		if !changed {
			continue
		}
		n++
		if dry {
			continue
		}
		backend, key, _, _ := splitEnvelope(x.Key)
		stored, err := m.wrapWith(ctx, backend, key, next)
		if err != nil {
			return n, err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE workspace_keys SET key=$3 WHERE workspace_id::text=$1 AND key=$2`, x.ID, x.Key, stored); err != nil {
			return n, errors.New("Could not store a workspace key")
		}
	}
	return n, nil
}
