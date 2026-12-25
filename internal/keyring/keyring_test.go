package keyring

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// install is a small Core: a schema with sealed values of every form in
// every kind of column, and a data directory with its key.
type install struct {
	t     *testing.T
	ctx   context.Context
	db    *pgxpool.Pool
	dir   string
	mod   *Module
	first []byte
	stop  string // the step to crash at
	seen  []string
	disk  string // a sealed file a mover owns
}

// rowsEach fills more than one page of each table.
const rowsEach = 40

var errCrash = errors.New("crash")

func open(t *testing.T) *install {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	schema := "keyring_test_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close(ctx)
	})
	dir := t.TempDir()
	key, err := platform.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	i := &install{t: t, ctx: ctx, db: db, dir: dir, first: key, disk: filepath.Join(dir, "code.bin")}
	i.exec(`CREATE TABLE plain(id int PRIMARY KEY,secret text NOT NULL,note text NOT NULL)`)
	i.exec(`CREATE TABLE bound(id int PRIMARY KEY,secret text NOT NULL,doc jsonb NOT NULL,list text[] NOT NULL,raw bytea NOT NULL,upper text GENERATED ALWAYS AS (upper(secret)) STORED)`)
	i.exec(`CREATE TABLE signed(id int PRIMARY KEY,mac text NOT NULL)`)
	i.start()
	v := i.mod.Vault
	for n := 0; n < rowsEach; n++ {
		mac := hex.EncodeToString(v.Derive(fmt.Sprint("signed-", n)))
		if n == 0 {
			mac = "forged"
		}
		i.exec(`INSERT INTO signed VALUES($1,$2)`, n, mac)
	}
	for n := 0; n < rowsEach; n++ {
		nested, _ := json.Marshal(map[string]string{"token": v.Seal(fmt.Sprint("nested-", n)), "bound": v.SealFor("doc", fmt.Sprint(n), fmt.Sprint("inner-", n))})
		i.exec(`INSERT INTO plain VALUES($1,$2,$3)`, n, v.Seal(fmt.Sprint("plain-", n)), "a note "+strings.Repeat("ab12", 16)+" with a hash")
		doc, _ := json.Marshal(map[string]any{"a": v.SealFor("json", fmt.Sprint(n), fmt.Sprint("json-", n)), "b": []string{v.Seal(fmt.Sprint("array-", n))}})
		i.exec(`INSERT INTO bound(id,secret,doc,list,raw) VALUES($1,$2,$3,$4,$5)`, n, v.SealFor("bound", fmt.Sprint(n), fmt.Sprint("bound-", n)), doc,
			[]string{"x", v.Seal(string(nested))}, []byte(v.SealFor("raw", fmt.Sprint(n), fmt.Sprint("raw-", n))))
	}
	if err = os.WriteFile(i.disk, []byte(v.Seal("codebase")), 0600); err != nil {
		t.Fatal(err)
	}
	return i
}

func (i *install) exec(q string, args ...any) {
	i.t.Helper()
	if _, err := i.db.Exec(i.ctx, q, args...); err != nil {
		i.t.Fatal(err)
	}
}

// start is a fresh Core process: it knows only its files and the database.
func (i *install) start() {
	i.t.Helper()
	key, err := platform.LoadKey(i.dir)
	if err != nil {
		i.t.Fatal(err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		i.t.Fatal(err)
	}
	if i.mod != nil {
		i.exec(`DELETE FROM core_master_key_cores WHERE id::text=$1`, i.mod.id)
	}
	if i.mod, err = New(i.ctx, i.db, vault, Files{Dir: i.dir}); err != nil {
		i.t.Fatal("start: ", err)
	}
	i.mod.Audit = func(context.Context, platform.Execer, platform.AuditEntry) error { return nil }
	i.mod.Movers["files"] = func(_ context.Context, dry bool, reseal func(string) (string, bool)) (int, error) {
		b, err := os.ReadFile(i.disk)
		if err != nil {
			return 0, err
		}
		next, moved := reseal(string(b))
		if !moved {
			return 0, nil
		}
		if !dry {
			err = os.WriteFile(i.disk, []byte(next), 0600)
		}
		return 1, err
	}
	i.mod.Derived["signatures"] = i.sign
	i.mod.Interrupt = func(at string) error {
		i.seen = append(i.seen, at)
		if at == i.stop {
			i.stop = ""
			return errCrash
		}
		return nil
	}
}

// sign moves the signatures: one step at a time, so a crash can be between.
func (i *install) sign(ctx context.Context, dry bool) (int, error) {
	left := 0
	for n := 0; n < rowsEach; n++ {
		var mac string
		if err := i.db.QueryRow(ctx, `SELECT mac FROM signed WHERE id=$1`, n).Scan(&mac); err != nil {
			return left, err
		}
		keys := i.mod.Vault.DeriveAccepted(fmt.Sprint("signed-", n))
		if len(keys) < 2 || mac != hex.EncodeToString(keys[1]) {
			continue
		}
		if dry {
			left++
			continue
		}
		if n == rowsEach/2 {
			if err := i.mod.at("half of the signatures"); err != nil {
				return left, err
			}
		}
		if _, err := i.db.Exec(ctx, `UPDATE signed SET mac=$2 WHERE id=$1`, n, hex.EncodeToString(keys[0])); err != nil {
			return left, err
		}
	}
	return left, nil
}

func note(pgx.Tx, string, string) error { return nil }

func (i *install) phase() string {
	i.t.Helper()
	s, err := i.mod.Status(i.ctx)
	if err != nil {
		i.t.Fatal(err)
	}
	return s.Phase
}

// readable opens every value the way its owner does.
func (i *install) readable(when string) {
	i.t.Helper()
	v := i.mod.Vault
	bad := 0
	same := func(got string, err error, want string) {
		if err != nil || got != want {
			bad++
		}
	}
	rows, err := i.db.Query(i.ctx, `SELECT p.id,p.secret,b.secret,b.doc,b.list,b.raw FROM plain p JOIN bound b USING(id)`)
	if err != nil {
		i.t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id int
		var plain, bound string
		var doc struct {
			A string
			B []string
		}
		var list []string
		var raw []byte
		if err = rows.Scan(&id, &plain, &bound, &doc, &list, &raw); err != nil {
			i.t.Fatal(err)
		}
		n++
		k := fmt.Sprint(id)
		s, err := v.Open(plain)
		same(s, err, "plain-"+k)
		s, err = v.OpenBound("bound", k, bound)
		same(s, err, "bound-"+k)
		s, err = v.OpenBound("json", k, doc.A)
		same(s, err, "json-"+k)
		s, err = v.Open(doc.B[0])
		same(s, err, "array-"+k)
		s, err = v.OpenBound("raw", k, string(raw))
		same(s, err, "raw-"+k)
		s, err = v.Open(list[1])
		var nested map[string]string
		_ = json.Unmarshal([]byte(s), &nested)
		s, err = v.Open(nested["token"])
		same(s, err, "nested-"+k)
		s, err = v.OpenBound("doc", k, nested["bound"])
		same(s, err, "inner-"+k)
	}
	macs, err := i.db.Query(i.ctx, `SELECT id,mac FROM signed`)
	if err != nil {
		i.t.Fatal(err)
	}
	defer macs.Close()
	for macs.Next() {
		var id int
		var mac string
		if err = macs.Scan(&id, &mac); err != nil {
			i.t.Fatal(err)
		}
		holds := false
		for _, key := range v.DeriveAccepted(fmt.Sprint("signed-", id)) {
			holds = holds || mac == hex.EncodeToString(key)
		}
		if holds != (id > 0) {
			i.t.Fatalf("%s: signature %d holds: %v", when, id, holds)
		}
	}
	b, _ := os.ReadFile(i.disk)
	s, err := v.Open(string(b))
	same(s, err, "codebase")
	if bad > 0 || n != rowsEach {
		i.t.Fatalf("%s: %d values do not open (%d rows)", when, bad, n)
	}
}

// useless checks that key opens nothing that is stored: neither a value nor
// the outer layer of a bound one.
func (i *install) useless(key []byte) {
	i.t.Helper()
	old, _ := platform.NewVault(key)
	// Nor can its holder put in anything that Core takes for its own.
	now := i.mod.Vault
	if _, err := now.Open(old.Seal("forged")); err == nil {
		i.t.Fatal("a value sealed with a retired key opens")
	}
	if _, err := now.OpenBound("bound", "1", old.SealFor("bound", "1", "forged")); err == nil {
		i.t.Fatal("a bound value sealed with a retired key opens")
	}
	if next, found := now.Reseal(old.Seal("forged")); found.Moved > 0 || next == "" {
		i.t.Fatal("a value sealed with a retired key is moved")
	}
	if bytes.Equal(now.Derive("x"), old.Derive("x")) {
		i.t.Fatal("a derived key did not change")
	}
	var signed int
	if err := i.db.QueryRow(i.ctx, `SELECT count(*) FROM signed WHERE mac=$1`, hex.EncodeToString(old.Derive("signed-1"))).Scan(&signed); err != nil || signed > 0 {
		i.t.Fatal("a signature of the retired key is left", err)
	}
	for _, q := range []string{`SELECT secret FROM plain`, `SELECT secret FROM bound`, `SELECT doc->>'a' FROM bound`, `SELECT doc->'b'->>0 FROM bound`, `SELECT list[2] FROM bound`, `SELECT convert_from(raw,'UTF8') FROM bound`, `SELECT ring FROM core_master_key`, `SELECT next_ring FROM core_master_key WHERE next_ring<>''`} {
		rows, err := i.db.Query(i.ctx, q)
		if err != nil {
			i.t.Fatal(err)
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			i.t.Fatal(err)
		}
		for _, s := range list {
			if _, found := old.Reseal(s); found.Moved > 0 {
				i.t.Fatalf("%s: a value still opens with a retired key", q)
			}
			if _, err := old.Open(s); err == nil {
				i.t.Fatalf("%s: a value still opens with a retired key", q)
			}
			if _, err := old.OpenBound(ringPurpose, platform.KeyID(key), s); err == nil {
				i.t.Fatal("the ring still opens with a retired key")
			}
			if strings.HasPrefix(s, "v2:") && !strings.HasPrefix(s, "v2:m:") && !strings.Contains(q, "ring") {
				i.t.Fatalf("%s: a bound value has no layer of the new key", q)
			}
		}
	}
}

// rotate goes through a replacement, crashing where stop says, and going
// on after every crash with a new process.
func (i *install) rotate() {
	i.t.Helper()
	for n := 0; n < 12; n++ {
		var err error
		switch i.phase() {
		case Idle:
			if n > 0 && platform.KeyID(i.mod.Vault.Master()) != platform.KeyID(i.first) {
				return
			}
			_, err = i.mod.Prepare(i.ctx, note)
		case Prepared:
			err = i.mod.Start(i.ctx, "alex", "a test", "", note)
		case Running:
			err = i.mod.Work(i.ctx)
		case Verified:
			err = i.mod.Commit(i.ctx, note)
		}
		if err != nil && !errors.Is(err, errCrash) {
			i.t.Fatal(i.phase(), ": ", err)
		}
		if err != nil {
			i.start()
			i.readable("after the crash")
		}
	}
	i.t.Fatal("the replacement did not end")
}

func distinct(list []string) []string {
	out := []string{}
	for _, s := range list {
		if !contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func TestReplaceTheKeyWithACrashAtEveryStep(t *testing.T) {
	i := open(t)
	i.rotate()
	i.readable("after the replacement")
	i.useless(i.first)
	i.start()
	i.readable("after a restart")
	steps := distinct(i.seen)
	if len(steps) < 12 {
		t.Fatalf("too few steps to interrupt: %q", steps)
	}
	files, _ := filepath.Glob(filepath.Join(i.dir, "*"))
	if len(files) != 2 {
		t.Fatalf("files left behind: %d", len(files))
	}
	// A value that comes back under the old key between the verification
	// and the commit is not lost: it is moved first.
	old, _ := platform.NewVault(i.mod.Vault.Master())
	before := i.mod.Vault.Master()
	for i.phase() != Verified {
		var err error
		switch i.phase() {
		case Idle:
			_, err = i.mod.Prepare(i.ctx, note)
		case Prepared:
			err = i.mod.Start(i.ctx, "alex", "a test", "", note)
		default:
			err = i.mod.Work(i.ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	i.exec(`UPDATE plain SET secret=$1 WHERE id=1`, old.Seal("plain-1"))
	if err := i.mod.Commit(i.ctx, note); err == nil || i.phase() != Running {
		t.Fatal("committed over a value under the old key", err)
	}
	if err := errors.Join(i.mod.Work(i.ctx), i.mod.Commit(i.ctx, note)); err != nil {
		t.Fatal(err)
	}
	i.readable("after the late value")
	i.useless(before)
	// Every step of the next replacements crashes once. They also show
	// that a key that was replaced twice still leaves everything readable.
	for _, at := range steps {
		before := i.mod.Vault.Master()
		i.first, i.stop = before, at
		i.rotate()
		if i.stop != "" {
			t.Fatalf("%s was not reached", at)
		}
		i.readable("after crashing at " + at)
		i.useless(before)
		if bytes.Equal(before, i.mod.Vault.Master()) {
			t.Fatal("the key did not change")
		}
	}
}

func TestRevertAtEveryStep(t *testing.T) {
	i := open(t)
	back := func(when string) {
		t.Helper()
		if err := i.mod.Revert(i.ctx, note); err != nil && !errors.Is(err, errCrash) {
			t.Fatal(when, err)
		} else if err != nil {
			i.start()
		}
		for n := 0; i.phase() != Idle; n++ {
			if n > 5 {
				t.Fatal(when, ": did not end")
			}
			if err := i.mod.Work(i.ctx); err != nil && !errors.Is(err, errCrash) {
				t.Fatal(when, err)
			} else if err != nil {
				i.start()
				i.readable(when)
			}
		}
		if platform.KeyID(i.mod.Vault.Master()) != platform.KeyID(i.first) {
			t.Fatal(when, ": not the old key")
		}
		i.start()
		i.readable(when)
		var layered int
		if err := i.db.QueryRow(i.ctx, `SELECT count(*) FROM bound WHERE secret LIKE 'v2:m:%'`).Scan(&layered); err != nil || layered != 0 {
			t.Fatal(when, ": layers left", layered, err)
		}
		if _, err := os.Stat(filepath.Join(i.dir, nextFile)); !os.IsNotExist(err) {
			t.Fatal(when, ": the new key is still on disk")
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	prepare := func() { t.Helper(); _, err := i.mod.Prepare(i.ctx, note); must(err) }
	start := func() { t.Helper(); prepare(); must(i.mod.Start(i.ctx, "alex", "a test", "", note)) }

	prepare()
	back("prepared")
	start()
	back("started")
	for _, at := range []string{"moved bound", "moved plain", "before verifying"} {
		start()
		i.stop = at
		if err := i.mod.Work(i.ctx); !errors.Is(err, errCrash) {
			t.Fatal(at, err)
		}
		i.start()
		back("half moved: " + at)
	}
	start()
	must(i.mod.Work(i.ctx))
	if i.phase() != Verified {
		t.Fatal(i.phase())
	}
	// The way back is interrupted too.
	for _, at := range []string{"after asking to go back", "moved bound", "moved plain", "after verifying"} {
		if i.phase() == Idle {
			start()
			must(i.mod.Work(i.ctx))
		}
		i.stop = at
		back("going back: " + at)
		if i.stop != "" {
			t.Fatal(at, " was not reached")
		}
	}
	if err := i.mod.Revert(i.ctx, note); !errors.Is(err, ErrPhase) {
		t.Fatal("a replacement that is over was reverted", err)
	}
}

func TestReplacementNeedsItsKeysAndEveryCore(t *testing.T) {
	i := open(t)
	// Another Core that has only the old key.
	i.exec(`INSERT INTO core_master_key_cores(id,keys,sealing) VALUES($1,$2,'old')`, platform.ID(), []string{platform.KeyID(i.first)})
	if _, err := i.mod.Prepare(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if err := i.mod.Start(i.ctx, "alex", "a test", "", note); err == nil || !strings.Contains(err.Error(), "do not have the new key") {
		t.Fatal(err)
	}
	next, err := platform.LoadKeyFile(filepath.Join(i.dir, nextFile))
	if err != nil {
		t.Fatal(err)
	}
	i.exec(`UPDATE core_master_key_cores SET keys=$1`, []string{platform.KeyID(i.first), platform.KeyID(next)})
	if err = i.mod.Start(i.ctx, "alex", "a test", "", note); err != nil {
		t.Fatal(err)
	}
	// It still seals with the old key, so nothing is moved.
	if err = i.mod.Work(i.ctx); err != nil || i.phase() != Running {
		t.Fatal(err, i.phase())
	}
	i.exec(`DELETE FROM core_master_key_cores WHERE sealing='old'`)
	if err = i.mod.Work(i.ctx); err != nil || i.phase() != Verified {
		t.Fatal(err, i.phase())
	}
	// A value changed meanwhile keeps its new content.
	i.exec(`UPDATE plain SET note='x' WHERE id=1`)
	// The new key's file alone is enough to go on; the old one is put
	// back from the ring.
	if err = os.Remove(filepath.Join(i.dir, currentFile)); err != nil {
		t.Fatal(err)
	}
	i.start()
	i.readable("without the old key's file")
	if err = i.mod.Commit(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if k, err := platform.LoadKeyFile(filepath.Join(i.dir, currentFile)); err != nil || !bytes.Equal(k, next) {
		t.Fatal("master.key is not the new key", err)
	}
	// A Core with only the old key refuses to start, and names the key.
	vault, _ := platform.NewVault(i.first)
	if _, err = New(i.ctx, i.db, vault, Files{Dir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), platform.KeyID(next)) || strings.Contains(err.Error(), base64.StdEncoding.EncodeToString(next)) {
		t.Fatal("started without the key:", err)
	}
	// An external key file is the operator's: Core keeps the key in
	// master.key.next until the file has it.
	file := filepath.Join(t.TempDir(), "external")
	if err = os.WriteFile(file, next, 0600); err != nil {
		t.Fatal(err)
	}
	vault, _ = platform.NewVault(next)
	dir := t.TempDir()
	m, err := New(i.ctx, i.db, vault, Files{Dir: dir, External: file})
	if err != nil {
		t.Fatal(err)
	}
	i.exec(`DELETE FROM core_master_key_cores WHERE id::text<>$1`, m.id)
	m.Movers = i.mod.Movers
	if _, err = m.Prepare(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(i.ctx, "alex", "a test", "", note); err != nil {
		t.Fatal(err)
	}
	if err = m.Work(i.ctx); err != nil {
		t.Fatal(err)
	}
	if err = m.Commit(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if k, _ := platform.LoadKeyFile(file); !bytes.Equal(k, next) || m.NeedsFile() != file {
		t.Fatal("the external file was touched, or is not asked for")
	}
	if _, err = m.Prepare(i.ctx, note); err == nil {
		t.Fatal("a second replacement began before the external file was replaced")
	}
	old, _ := platform.NewVault(next)
	if m, err = New(i.ctx, i.db, old, Files{Dir: dir, External: file}); err != nil {
		t.Fatal("restart before the external file was replaced:", err)
	}
	if err = os.WriteFile(file, m.Vault.Master(), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.Follow(i.ctx); err != nil || m.NeedsFile() != "" {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, nextFile)); !os.IsNotExist(err) {
		t.Fatal("the next file is left")
	}
}

func TestReplaceTheKeyOfALargeInstall(t *testing.T) {
	i := open(t)
	v := i.mod.Vault
	rows := [][]any{}
	for n := 1000; n < 41000; n++ {
		rows = append(rows, []any{n, v.Seal(fmt.Sprint("plain-", n)), ""})
	}
	if _, err := i.db.CopyFrom(i.ctx, pgx.Identifier{"plain"}, []string{"id", "secret", "note"}, pgx.CopyFromRows(rows)); err != nil {
		t.Fatal(err)
	}
	if _, err := i.mod.Prepare(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if err := i.mod.Start(i.ctx, "alex", "a test", "", note); err != nil {
		t.Fatal(err)
	}
	// Core goes on writing while the values move.
	done, wrote := make(chan error, 1), 0
	quit := make(chan struct{})
	go func() {
		var err error
		for n := 0; err == nil; n++ {
			select {
			case <-quit:
				done <- nil
				return
			default:
			}
			id := 1000 + n*37%40000
			_, err = i.db.Exec(i.ctx, `UPDATE plain SET secret=$2,note='changed' WHERE id=$1`, id, v.Seal(fmt.Sprint("changed-", id)))
			wrote++
		}
		done <- err
	}()
	if err := i.mod.Work(i.ctx); err != nil || i.phase() != Verified {
		t.Fatal(err, i.phase())
	}
	close(quit)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := i.mod.Commit(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	i.start()
	bad, changed := 0, 0
	list, err := i.db.Query(i.ctx, `SELECT id,secret,note FROM plain WHERE id>=1000`)
	if err != nil {
		t.Fatal(err)
	}
	for list.Next() {
		var id int
		var s, n string
		if err = list.Scan(&id, &s, &n); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprint("plain-", id)
		if n == "changed" {
			changed++
			want = fmt.Sprint("changed-", id)
		}
		if got, err := i.mod.Vault.Open(s); err != nil || got != want {
			bad++
		}
	}
	if bad > 0 || changed == 0 || list.Err() != nil {
		t.Fatalf("%d values lost, %d changed, %d writes, %v", bad, changed, wrote, list.Err())
	}
	i.useless(i.first)
}

// TestSettleFailsClosed: while a transaction from before is open, nothing
// is moved and the page says why.
func TestSettleFailsClosed(t *testing.T) {
	i := open(t)
	wait := settleWait
	settleWait = 700 * time.Millisecond
	t.Cleanup(func() { settleWait = wait })
	if _, err := i.mod.Prepare(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	tx, err := i.db.Begin(i.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(i.ctx)
	if _, err = tx.Exec(i.ctx, `SELECT pg_current_xact_id()`); err != nil {
		t.Fatal(err)
	}
	if err = i.mod.Start(i.ctx, "alex", "a test", "", note); err != nil {
		t.Fatal(err)
	}
	if err = i.mod.Work(i.ctx); err != nil || i.phase() != Running {
		t.Fatal(err, i.phase())
	}
	var message string
	if err = i.db.QueryRow(i.ctx, `SELECT message FROM core_master_key`).Scan(&message); err != nil || !strings.Contains(message, "Waiting for a database transaction") {
		t.Fatal(message, err)
	}
	if err = tx.Rollback(i.ctx); err != nil {
		t.Fatal(err)
	}
	settleWait = time.Minute
	if err = i.mod.Work(i.ctx); err != nil || i.phase() != Verified {
		t.Fatal(err, i.phase())
	}
}

// TestLongBytes: no more of a bytea is read than a sealed text can have.
func TestLongBytes(t *testing.T) {
	i := open(t)
	most := maxBytes
	maxBytes = 4096
	t.Cleanup(func() { maxBytes = most })
	i.exec(`CREATE TABLE uploads(id int PRIMARY KEY,data bytea NOT NULL)`)
	i.exec(`INSERT INTO uploads VALUES(1,convert_to(repeat('A',100000),'UTF8'))`)
	if _, err := i.mod.Prepare(i.ctx, note); err != nil {
		t.Fatal(err)
	}
	if err := i.mod.Start(i.ctx, "alex", "a test", "", note); err != nil {
		t.Fatal(err)
	}
	if err := i.mod.Work(i.ctx); err != nil || i.phase() != Verified {
		t.Fatal(err, i.phase())
	}
	var report string
	if err := i.db.QueryRow(i.ctx, `SELECT report::text FROM core_master_key`).Scan(&report); err != nil || !strings.Contains(report, "uploads") {
		t.Fatal(report, err)
	}
}
