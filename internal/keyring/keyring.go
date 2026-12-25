// Package keyring replaces Core's master key while Core keeps running
// (docs/MASTER-KEY.md).
//
// A replacement has steps, each recorded in core_master_key before or after
// the one thing it changes, so it can stop anywhere and go on:
//
//	idle      one key, in master.key
//	prepared  the new key is in master.key.next on every Core
//	running   new values are sealed with the new key; older ones are moved
//	verified  a full read found nothing left under the old key
//	idle      committed: the new key is the master key, master.key is replaced
//	reverting from running or verified: everything moves back
//
// Both keys stay on disk until the commit or the way back is complete, and
// the database holds a sealed ring, so either file alone still opens every
// value it can hold. No key ever reaches the database unsealed, a log, the
// audit trail or the API: keys are named by platform.KeyID.
package keyring

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const schema = `
CREATE TABLE core_master_key(
 id boolean PRIMARY KEY DEFAULT true CHECK(id), phase text NOT NULL DEFAULT 'idle' CHECK(phase IN ('idle','prepared','running','verified','reverting')),
 current_id text NOT NULL, ring text NOT NULL DEFAULT '', next_id text NOT NULL DEFAULT '', next_ring text NOT NULL DEFAULT '',
 rotation uuid, cursor jsonb NOT NULL DEFAULT '{}', report jsonb NOT NULL DEFAULT '{}', message text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE core_master_key_rotations(
 id uuid PRIMARY KEY, from_id text NOT NULL, to_id text NOT NULL, username text NOT NULL, reason text NOT NULL, approver text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('running','committed','reverted')), report jsonb NOT NULL DEFAULT '{}', started_at timestamptz NOT NULL DEFAULT now(), ended_at timestamptz);
CREATE TABLE core_master_key_cores(
 id uuid PRIMARY KEY, keys text[] NOT NULL, sealing text NOT NULL, seen_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('keyring',1);`

// Phases of a replacement.
const (
	Idle      = "idle"
	Prepared  = "prepared"
	Running   = "running"
	Verified  = "verified"
	Reverting = "reverting"
)

const (
	ringPurpose = "core.keyring"
	currentFile = "master.key"
	nextFile    = "master.key.next"
	// stale is when a Core that has not reported counts as stopped.
	stale = 30 * time.Second
)

// ringKeys is what a sealed ring holds: the first master key, and older
// ones that only open what a move did not reach.
type ringKeys struct {
	Data    string   `json:"data"`
	Retired []string `json:"retired"`
}

// Files is where this Core reads its master key.
type Files struct {
	// Dir is DATA_DIR.
	Dir string
	// External is MASTER_KEY_FILE, which Core reads and never writes.
	External string
}

func (f Files) current() string {
	if f.External != "" {
		return f.External
	}
	return filepath.Join(f.Dir, currentFile)
}
func (f Files) next() string { return filepath.Join(f.Dir, nextFile) }

// read returns the keys on disk by ID. A file that is missing is not an
// error: whether its key is needed is for the caller to say.
func (f Files) read() map[string][]byte {
	out := map[string][]byte{}
	for _, p := range []string{f.current(), f.next()} {
		if k, err := platform.LoadKeyFile(p); err == nil {
			out[platform.KeyID(k)] = k
		}
	}
	return out
}

// write puts key into path so that a crash leaves the old file or the new
// one, never a part of it.
func write(path string, key []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".key-*")
	if err != nil {
		return Refusal("Could not write to Core's data directory")
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err == nil || os.PathSeparator == '\\' {
		_, err = tmp.Write(key)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return Refusal("Could not write to Core's data directory")
	}
	back, err := platform.LoadKeyFile(path)
	if err != nil || string(back) != string(key) {
		return Refusal("The key file did not read back as written")
	}
	return nil
}

// Module replaces the master key.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Files Files
	// Movers move sealed values the generic pass cannot reach: inside
	// another system's envelope, or in files. Each returns how many it
	// moved, given a function that reseals one text.
	Movers map[string]Mover
	// Derived move what is encrypted, signed or hashed with a key derived
	// from the master key (platform.Vault.Derive).
	Derived map[string]DerivedMover
	// Committing change what can only change together with the master key,
	// in the transaction that does.
	Committing []func(ctx context.Context, tx pgx.Tx, from, to string) error
	// Interrupt is called before and after every step in tests; an error
	// stops Core there, as a crash would.
	Interrupt func(at string) error

	// Audit writes the entry of a completed way back.
	Audit func(ctx context.Context, tx platform.Execer, e platform.AuditEntry) error

	id   string
	mu   sync.Mutex
	held map[string][]byte
}

// Mover moves one place's values: reseal returns the text to store and
// whether it changed. With dry set it only counts.
type Mover func(ctx context.Context, dry bool, reseal func(string) (string, bool)) (moved int, err error)

// DerivedMover brings one tenant's data of one kind to the vault's current
// keys, reading it with those DeriveAccepted gives, and returns how much is
// left. What neither key fits was changed by somebody: it stays as it is,
// still recognizably wrong, and does not count. It can be stopped anywhere
// and called again. With dry set it only counts.
type DerivedMover func(ctx context.Context, dry bool) (left int, err error)

type state struct {
	Phase, Current, Ring, Next, NextRing string
	Rotation                             *string
	Cursor, Report                       []byte
	Message                              string
}

func (m *Module) at(step string) error {
	if m.Interrupt == nil {
		return nil
	}
	return m.Interrupt(step)
}

func load(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, lock string) (s state, err error) {
	err = q.QueryRow(ctx, `SELECT phase,current_id,ring,next_id,next_ring,rotation::text,cursor,report,message FROM core_master_key`+lock).
		Scan(&s.Phase, &s.Current, &s.Ring, &s.Next, &s.NextRing, &s.Rotation, &s.Cursor, &s.Report, &s.Message)
	return s, err
}

// New creates the tables and gives the vault the ring the database says it
// needs. Call it before anything opens a sealed value. Without the right
// key files it fails, and says which key is missing.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, files Files) (*Module, error) {
	ctx = tenant.AsPlatform(ctx)
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.keyring.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL, version integer NOT NULL, PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='keyring' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Files: files, Movers: map[string]Mover{}, Derived: map[string]DerivedMover{}, Audit: platform.WriteAudit, id: platform.ID()}
	// The key the vault was opened with; tests have no file for it.
	m.held = map[string][]byte{platform.KeyID(vault.Master()): vault.Master()}
	return m, m.Follow(ctx)
}

// Available says whether this Core can keep a new key: it needs a data
// directory.
func (m *Module) Available() bool { return m.Files.Dir != "" }

func openRing(key []byte, id, sealed string) (data []byte, retired [][]byte, err error) {
	if sealed == "" {
		return key, nil, nil
	}
	v, err := platform.NewVault(key)
	if err != nil {
		return nil, nil, err
	}
	plain, err := v.OpenBound(ringPurpose, id, sealed)
	var r ringKeys
	if err == nil {
		err = json.Unmarshal([]byte(plain), &r)
	}
	if err == nil {
		data, err = hex.DecodeString(r.Data)
	}
	for _, s := range r.Retired {
		k, e := hex.DecodeString(s)
		if err = errors.Join(err, e); err == nil {
			retired = append(retired, k)
		}
	}
	if err != nil {
		return nil, nil, errors.New("the sealed key ring does not open")
	}
	return data, retired, nil
}

func sealRing(key []byte, data []byte, retired [][]byte) (string, error) {
	v, err := platform.NewVault(key)
	if err != nil {
		return "", err
	}
	r := ringKeys{Data: hex.EncodeToString(data), Retired: []string{}}
	for _, k := range retired {
		r.Retired = append(r.Retired, hex.EncodeToString(k))
	}
	raw, _ := json.Marshal(r)
	return v.SealFor(ringPurpose, platform.KeyID(key), string(raw)), nil
}

// Follow brings this Core's vault to what the database says and reports
// which keys it holds. Every Core calls it at start and every few seconds.
func (m *Module) Follow(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ctx = tenant.AsPlatform(ctx)
	s, err := load(ctx, m.DB, "")
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Never replaced: the vault has its one key.
	}
	if err != nil {
		return fmt.Errorf("reading the master key's state: %w", err)
	}
	for id, k := range m.Files.read() {
		m.held[id] = k
	}
	current, next := m.held[s.Current], m.held[s.Next]
	needs := func(id string) error {
		return fmt.Errorf("Core does not have the master key %s that this database's secrets need. Put it into %s (see docs/MASTER-KEY.md, Recovery)", id, m.Files.current())
	}
	keys := platform.Keys{Master: current, Partner: next}
	switch s.Phase {
	case Idle, Prepared:
		if current == nil {
			return needs(s.Current)
		}
		if keys.Data, keys.Retired, err = openRing(current, s.Current, s.Ring); err != nil {
			return err
		}
	default:
		// The ring under the new key holds the old one too, so the new
		// key alone is enough to go on or back.
		if next == nil {
			return needs(s.Next)
		}
		if keys.Data, keys.Retired, err = openRing(next, s.Next, s.NextRing); err != nil {
			return err
		}
		if current == nil {
			for _, k := range append([][]byte{keys.Data}, keys.Retired...) {
				if platform.KeyID(k) == s.Current {
					current = k
				}
			}
			if current == nil {
				return needs(s.Current)
			}
			m.held[s.Current] = current
		}
		keys.Master, keys.Partner = next, current
		if s.Phase == Reverting {
			keys.Master, keys.Partner = current, next
		}
	}
	if err = m.Vault.SetKeys(keys); err != nil {
		return err
	}
	if m.Files.Dir != "" {
		m.tidy(s)
	}
	have := []string{}
	for id := range m.held {
		if id != "" {
			have = append(have, id)
		}
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO core_master_key_cores(id,keys,sealing) VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET keys=EXCLUDED.keys,sealing=EXCLUDED.sealing,seen_at=now()`,
		m.id, have, platform.KeyID(keys.Master))
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM core_master_key_cores WHERE seen_at<now()-interval '1 day'`)
	}
	return err
}

// tidy brings the files to what the state needs: during a replacement both
// keys are on disk, even if someone removed one; afterwards master.key has
// the key in use. An external key file is the operator's to replace, and
// until then the key in use stays in master.key.next.
func (m *Module) tidy(s state) {
	files := m.Files.read()
	switch s.Phase {
	case Prepared, Running, Verified, Reverting:
		if k := m.held[s.Next]; k != nil && files[s.Next] == nil {
			_ = write(m.Files.next(), k)
		}
		if k := m.held[s.Current]; k != nil && files[s.Current] == nil && m.Files.External == "" {
			_ = write(m.Files.current(), k)
		}
	case Idle:
		onDisk, err := platform.LoadKeyFile(m.Files.current())
		if err != nil || platform.KeyID(onDisk) != s.Current {
			if m.Files.External != "" || write(m.Files.current(), m.held[s.Current]) != nil {
				return
			}
		}
		if err = os.Remove(m.Files.next()); err == nil || os.IsNotExist(err) {
			for id := range m.held {
				if id != s.Current {
					delete(m.held, id)
				}
			}
		}
	}
}

// Run follows the state until ctx ends. Every Core runs it.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(tenant.AsPlatform(context.Background()), 3*time.Second)
			_, _ = m.DB.Exec(c, `DELETE FROM core_master_key_cores WHERE id=$1`, m.id)
			cancel()
			return
		case <-t.C:
			_ = m.Follow(ctx)
		}
	}
}

// NeedsFile is where the operator has to put the key in use, when Core
// cannot write it itself: an external file, or a read-only mount.
func (m *Module) NeedsFile() string {
	if m.Files.Dir == "" && m.Files.External == "" {
		return ""
	}
	path := m.Files.current()
	k, err := platform.LoadKeyFile(path)
	if err == nil && platform.KeyID(k) == platform.KeyID(m.Vault.Master()) {
		return ""
	}
	return path
}

// ready checks that every Core that runs holds key id, or, with sealing
// set, seals with it.
func (m *Module) ready(ctx context.Context, id string, sealing bool) error {
	var missing int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM core_master_key_cores WHERE seen_at>now()-$2::interval AND NOT CASE WHEN $3 THEN sealing=$1 ELSE $1=ANY(keys) END`, id, stale.String(), sealing).Scan(&missing); err != nil {
		return Refusal("Could not check the other Cores")
	}
	if !sealing {
		// A Core of an older version does not report here and would not
		// understand the new values.
		var old bool
		if err := m.DB.QueryRow(ctx, `SELECT to_regclass('core_replicas') IS NOT NULL`).Scan(&old); err == nil && old {
			_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM core_replicas WHERE seen_at>now()-$1::interval)>(SELECT count(*) FROM core_master_key_cores WHERE seen_at>now()-$1::interval)`, stale.String()).Scan(&old)
			if old {
				return Refusal("A Core that shares this database is still starting or runs an older version. Update every Core first.")
			}
		}
	}
	if missing > 0 && sealing {
		return Refusal(fmt.Sprintf("%d other Core(s) still seal with the other key. Try again in a few seconds.", missing))
	}
	if missing > 0 {
		return Refusal(fmt.Sprintf("%d other Core(s) do not have the new key yet. Copy %s from this Core's data directory into theirs; they read it within seconds.", missing, nextFile))
	}
	return nil
}

// Refusal is an error whose text is for the person who asked.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Plain words an error for the page. Others than refusals can hold a
// path or a row, so they are not quoted.
func Plain(err error) string {
	var r Refusal
	if errors.As(err, &r) {
		return string(r)
	}
	return "Core could not finish this step. Nothing is lost: reload to see where it stands."
}

// ErrPhase is a step asked for at the wrong time.
var ErrPhase error = Refusal("The master key's state changed. Reload and try again.")

// Prepare makes the new key and writes it next to the old one. Nothing is
// sealed with it yet.
func (m *Module) Prepare(ctx context.Context, record func(tx pgx.Tx, from, to string) error) (string, error) {
	ctx = tenant.AsPlatform(ctx)
	if !m.Available() {
		return "", Refusal("Core has no data directory to keep a new key in")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", Refusal("Could not make a key")
	}
	id := platform.KeyID(key)
	master := platform.KeyID(m.Vault.Master())
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO core_master_key(current_id) VALUES($1) ON CONFLICT DO NOTHING`, master); err != nil {
			return err
		}
		s, err := load(ctx, tx, " FOR UPDATE")
		if err != nil {
			return err
		}
		if s.Phase != Idle || s.Current != master {
			return ErrPhase
		}
		if m.NeedsFile() != "" {
			return Refusal("The master key file does not hold the key in use yet. Replace it first.")
		}
		// The file first: a row that names a key nobody has could not
		// go on. A file without its row is overwritten by the next try.
		if err = m.at("before the key file"); err != nil {
			return err
		}
		if err = write(m.Files.next(), key); err != nil {
			return err
		}
		if err = m.at("after the key file"); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE core_master_key SET phase='prepared',next_id=$1,next_ring='',cursor='{}',report='{}',message='',updated_at=now()`, id); err != nil {
			return err
		}
		return record(tx, s.Current, id)
	})
	if err != nil {
		return "", err
	}
	if err = m.at("after preparing"); err != nil {
		return "", err
	}
	return id, m.Follow(ctx)
}

// Start seals new values with the new key from now on. Move moves the
// others.
func (m *Module) Start(ctx context.Context, by, reason, approver string, record func(tx pgx.Tx, from, to string) error) error {
	ctx = tenant.AsPlatform(ctx)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		s, err := load(ctx, tx, " FOR UPDATE")
		if err != nil || s.Phase != Prepared {
			return ErrPhase
		}
		if err = m.ready(ctx, s.Next, false); err != nil {
			return err
		}
		m.mu.Lock()
		current, next := m.held[s.Current], m.held[s.Next]
		m.mu.Unlock()
		if current == nil || next == nil {
			return Refusal("This Core does not have both keys")
		}
		data, retired, err := openRing(current, s.Current, s.Ring)
		if err != nil {
			return err
		}
		ring, err := sealRing(next, data, append(retired, current))
		if err != nil {
			return err
		}
		id := platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO core_master_key_rotations(id,from_id,to_id,username,reason,approver,state) VALUES($1,$2,$3,$4,$5,$6,'running')`, id, s.Current, s.Next, by, reason, approver); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE core_master_key SET phase='running',next_ring=$1,rotation=$2,cursor='{}',report='{}',message='',updated_at=now()`, ring, id); err != nil {
			return err
		}
		return record(tx, s.Current, s.Next)
	})
	if err != nil {
		return err
	}
	if err = m.at("after starting"); err != nil {
		return err
	}
	return m.Follow(ctx)
}

// Revert goes back to the old key: at once when nothing was sealed with the
// new one, otherwise by moving everything back.
func (m *Module) Revert(ctx context.Context, record func(tx pgx.Tx, from, to string) error) error {
	ctx = tenant.AsPlatform(ctx)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		s, err := load(ctx, tx, " FOR UPDATE")
		if err != nil {
			return ErrPhase
		}
		switch s.Phase {
		case Prepared:
			_, err = tx.Exec(ctx, `UPDATE core_master_key SET phase='idle',next_id='',next_ring='',updated_at=now()`)
		case Running, Verified:
			_, err = tx.Exec(ctx, `UPDATE core_master_key SET phase='reverting',cursor='{}',report='{}',message='',updated_at=now()`)
		default:
			return ErrPhase
		}
		if err != nil {
			return err
		}
		return record(tx, s.Current, s.Next)
	})
	if err != nil {
		return err
	}
	if err = m.at("after asking to go back"); err != nil {
		return err
	}
	return m.Follow(ctx)
}

// Commit makes the new key the master key. The database decides in one
// step; the files follow, also after a crash in between.
func (m *Module) Commit(ctx context.Context, record func(tx pgx.Tx, from, to string) error) error {
	ctx = tenant.AsPlatform(ctx)
	if err := m.at("before committing"); err != nil {
		return err
	}
	// The old key opens nothing from here on. A value somebody wrote back
	// since the verification, as they had read it before, would be lost.
	if s, err := load(ctx, m.DB, ""); err != nil || s.Phase != Verified {
		return ErrPhase
	}
	last, err := m.verify(ctx)
	if err != nil {
		return err
	}
	if last.Left > 0 {
		_, _ = m.DB.Exec(ctx, `UPDATE core_master_key SET phase='running',cursor='{}',report='{}',updated_at=now() WHERE phase='verified'`)
		return Refusal("Some values came back under the old key since the verification. Core is moving them; commit again when that is done.")
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		s, err := load(ctx, tx, " FOR UPDATE")
		if err != nil || s.Phase != Verified {
			return ErrPhase
		}
		if err = m.ready(ctx, s.Next, true); err != nil {
			return err
		}
		for _, change := range m.Committing {
			if err = change(ctx, tx, s.Current, s.Next); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE core_master_key SET phase='idle',current_id=next_id,ring=next_ring,next_id='',next_ring='',rotation=NULL,updated_at=now()`); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE core_master_key_rotations SET state='committed',ended_at=now(),report=$2 WHERE id::text=$1`, s.Rotation, s.Report); err != nil {
			return err
		}
		return record(tx, s.Current, s.Next)
	})
	if err != nil {
		return err
	}
	if err = m.at("after committing"); err != nil {
		return err
	}
	return m.Follow(ctx)
}
