package keyring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Moving the values. The pass does not know what any table is for: it reads
// every text, JSON and binary column of every table, finds what the old key
// sealed, and writes it back sealed by the key in charge. A row that
// someone changes meanwhile is left alone, because what they wrote is under
// that key already.

// ownTables hold the rings, which are sealed for one key each.
const ownTables = "core_master_key"

// bytesHead is how a binary column that holds a sealed text begins.
const bytesHead = `^(v2:(m:)?)?[A-Za-z0-9+/]{30,}$`

type column struct{ Name, Type string }

type table struct {
	Name    string
	Pages   int64
	Secured bool
	Columns []column
}

// TableReport is what a pass found in one table; it names places, never
// values.
type TableReport struct {
	Table string `json:"table"`
	// Moved values were resealed; Left are still under the other key.
	Moved int `json:"moved"`
	Left  int `json:"left"`
	// Unknown columns hold a text that looks sealed and is not Core's.
	Unknown []string `json:"unknown,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Report is the verification report.
type Report struct {
	Tables     []TableReport `json:"tables"`
	Read       int           `json:"read"`
	Moved      int           `json:"moved"`
	Left       int           `json:"left"`
	VerifiedAt *time.Time    `json:"verifiedAt"`
}

type cursor struct {
	Pass  int    `json:"pass"`
	Table string `json:"table"`
	Page  int64  `json:"page"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

const pagesPerStep = 128

// maxBytes is the longest sealed text a bytea column is read for.
var maxBytes = 32 << 20

// settleWait is how long one try waits for older transactions.
var settleWait = time.Minute

// errUnsettled is not a failure: Core tries again and again.
var errUnsettled = errors.New("a database transaction from before the change of keys is still open")

func quoted(s string) string { return pgx.Identifier{s}.Sanitize() }

// tables lists what can hold a sealed value, in a fixed order: columns of
// text, varchar, json, jsonb, text[], jsonb[] and bytea. A module that keeps
// one in a column of another type has to move it itself (Derived).
func (m *Module) tables(ctx context.Context) ([]table, error) {
	rows, err := m.DB.Query(ctx, `SELECT c.relname,pg_relation_size(c.oid)/current_setting('block_size')::bigint,row_security_active(c.oid),
 array_agg(a.attname::text ORDER BY a.attnum),array_agg(format_type(a.atttypid,NULL) ORDER BY a.attnum)
 FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid JOIN pg_type t ON t.oid=a.atttypid
 WHERE c.relkind='r' AND c.relpersistence<>'t' AND c.relnamespace=current_schema()::regnamespace AND a.attnum>0 AND NOT a.attisdropped AND a.attgenerated=''
 AND a.atttypid IN ('text'::regtype,'varchar'::regtype,'json'::regtype,'jsonb'::regtype,'text[]'::regtype,'jsonb[]'::regtype,'bytea'::regtype)
 AND c.relname NOT LIKE $1 GROUP BY c.oid,c.relname ORDER BY c.relname`, strings.ReplaceAll(ownTables, "_", `\_`)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []table
	for rows.Next() {
		var t table
		var names, types []string
		if err = rows.Scan(&t.Name, &t.Pages, &t.Secured, &names, &types); err != nil {
			return nil, err
		}
		for i := range names {
			t.Columns = append(t.Columns, column{names[i], types[i]})
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// tenants are the ones to read a table as: only once, unless the database
// itself keeps tenants apart from Core's role.
func (m *Module) tenants(ctx context.Context) ([]string, error) {
	out := []string{tenant.Platform.String()}
	var has bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('tenants') IS NOT NULL`).Scan(&has); err != nil || !has {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM tenants WHERE id<>1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

type change struct {
	ctid, column, kind string
	before, after      string
}

// read visits the sealed values in pages [from,to) of t and returns what
// has to change.
func (m *Module) read(ctx context.Context, tx pgx.Tx, t table, from, to int64, out *TableReport) ([]change, int, error) {
	cols, tests := []string{"ctid::text"}, []string{}
	for _, c := range t.Columns {
		q := quoted(c.Name)
		if c.Type == "bytea" {
			// Only one that begins like a sealed text is read, and not
			// more of it than a sealed text can have.
			test := `encode(substring(` + q + ` from 1 for 38),'escape') ~ '` + bytesHead + `'`
			cols = append(cols, `CASE WHEN `+test+` THEN encode(substring(`+q+` from 1 for `+strconv.Itoa(maxBytes+1)+`),'escape') END`)
			tests = append(tests, `(`+q+` IS NOT NULL AND `+test+`)`)
			continue
		}
		cols = append(cols, `CASE WHEN `+q+`::text ~ '`+platform.SealedPattern+`' THEN `+q+`::text END`)
		tests = append(tests, `(`+q+` IS NOT NULL AND `+q+`::text ~ '`+platform.SealedPattern+`')`)
	}
	rows, err := tx.Query(ctx, `SELECT `+strings.Join(cols, ",")+` FROM `+quoted(t.Name)+` WHERE ctid>=$1::tid AND ctid<$2::tid AND (`+strings.Join(tests, " OR ")+`)`,
		fmt.Sprintf("(%d,0)", from), fmt.Sprintf("(%d,0)", to))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var list []change
	read := 0
	for rows.Next() {
		values := make([]*string, len(cols))
		into := make([]any, len(cols))
		for i := range values {
			into[i] = &values[i]
		}
		if err = rows.Scan(into...); err != nil {
			return nil, 0, err
		}
		for i, c := range t.Columns {
			v := values[i+1]
			if v == nil {
				continue
			}
			read++
			if c.Type == "bytea" && len(*v) > maxBytes {
				// Too long for anything Core seals there. The report names it.
				if !contains(out.Unknown, c.Name) {
					out.Unknown = append(out.Unknown, c.Name)
				}
				continue
			}
			next, found := m.Vault.Reseal(*v)
			if found.Unknown > 0 && !contains(out.Unknown, c.Name) {
				out.Unknown = append(out.Unknown, c.Name)
			}
			if found.Moved > 0 {
				list = append(list, change{*values[0], c.Name, c.Type, *v, next})
			}
		}
	}
	return list, read, rows.Err()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (c change) apply(ctx context.Context, tx pgx.Tx, t table) (bool, error) {
	q, set, same := quoted(c.column), "$2::text::"+c.kind, "::text=$3"
	if c.kind == "bytea" {
		set, same = "decode($2::text,'escape')", "=decode($3::text,'escape')"
	}
	tag, err := tx.Exec(ctx, `UPDATE `+quoted(t.Name)+` SET `+q+`=`+set+` WHERE ctid=$1::tid AND `+q+same, c.ctid, c.after, c.before)
	return tag.RowsAffected() == 1, err
}

// errStopped ends a pass whose state changed, for example by a revert.
var errStopped = errors.New("the replacement's state changed")

// step runs one transaction of a pass: it holds the state still, does the
// work as one tenant and records how far it came.
func (m *Module) step(ctx context.Context, phase, tenantID string, at cursor, do func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		raw, _ := json.Marshal(at)
		tag, err := tx.Exec(ctx, `UPDATE core_master_key SET cursor=$2,updated_at=now() WHERE phase=$1`, phase, raw)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errStopped
		}
		if _, err = tx.Exec(ctx, `SELECT set_config($1,$2,true),set_config('lock_timeout','5s',true)`, tenant.Setting, tenantID); err != nil {
			return err
		}
		return do(tx)
	})
}

// move reseals what the other key sealed, from the recorded place on.
func (m *Module) move(ctx context.Context, phase string, at cursor) error {
	list, err := m.tables(ctx)
	if err != nil {
		return err
	}
	everyone, err := m.tenants(ctx)
	if err != nil {
		return err
	}
	at.Total = len(list)
	for i, t := range list {
		if t.Name < at.Table {
			continue
		}
		if t.Name != at.Table {
			at.Table, at.Page = t.Name, 0
		}
		at.Done = i
		who := everyone
		if !t.Secured {
			who = everyone[:1]
		}
		// A last step past the end takes what was added meanwhile.
		for from := at.Page; from <= t.Pages; from += pagesPerStep {
			to := from + pagesPerStep
			if to > t.Pages {
				to = 1 << 31
			}
			for _, id := range who {
				at.Page = from
				if err = m.at("move " + t.Name); err != nil {
					return err
				}
				var todo []change
				var found TableReport
				err = m.step(ctx, phase, id, at, func(tx pgx.Tx) error {
					if todo, _, err = m.read(ctx, tx, t, from, to, &found); err != nil {
						return err
					}
					for _, c := range todo {
						if _, err := c.apply(ctx, tx, t); err != nil {
							return err
						}
					}
					return nil
				})
				if errors.Is(err, errStopped) || ctx.Err() != nil {
					return errStopped
				}
				if err != nil && len(todo) == 0 {
					return fmt.Errorf("reading %s: %w", t.Name, err)
				}
				if err != nil {
					// One row that is locked or refuses must not keep
					// the others back; the verification reports it.
					for _, c := range todo {
						if err = m.step(ctx, phase, id, at, func(tx pgx.Tx) error { _, err := c.apply(ctx, tx, t); return err }); errors.Is(err, errStopped) {
							return err
						}
					}
				}
				if len(todo) > 0 {
					if err = m.at("moved " + t.Name); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, name := range names(m.Movers) {
		if err = m.at("move " + name); err != nil {
			return err
		}
		if _, err = m.Movers[name](ctx, false, m.resealOne); err != nil {
			return fmt.Errorf("moving %s: %w", name, err)
		}
	}
	for _, name := range names(m.Derived) {
		at.Table, at.Page, at.Done = "~"+name, 0, at.Total
		if err = m.step(ctx, phase, tenant.Platform.String(), at, func(pgx.Tx) error { return nil }); err != nil {
			return err
		}
		if err = m.at("move " + name); err != nil {
			return err
		}
		// One that fails must not keep the others back; the verification
		// reports it.
		if _, err = m.derived(ctx, name, everyone, false); ctx.Err() != nil {
			return errStopped
		} else if err != nil {
			slog.ErrorContext(ctx, "The master key replacement could not move "+name, "error", plainError(err))
		}
		if err = m.at("moved " + name); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) derived(ctx context.Context, name string, everyone []string, dry bool) (int, error) {
	left := 0
	var failed error
	for _, s := range everyone {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return left, err
		}
		n, err := m.Derived[name](tenant.With(ctx, tenant.ID(id)), dry)
		left, failed = left+n, errors.Join(failed, err)
	}
	return left, failed
}

func (m *Module) resealOne(s string) (string, bool) {
	next, found := m.Vault.Reseal(s)
	return next, found.Moved > 0
}

func names[T any](from map[string]T) []string {
	out := []string{}
	for name := range from {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// verify reads everything in one snapshot, so no row can slip past by
// moving, and changes nothing.
func (m *Module) verify(ctx context.Context) (Report, error) {
	r := Report{Tables: []TableReport{}}
	list, err := m.tables(ctx)
	if err != nil {
		return r, err
	}
	everyone, err := m.tenants(ctx)
	if err != nil {
		return r, err
	}
	err = pgx.BeginTxFunc(ctx, m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		for _, t := range list {
			out := TableReport{Table: t.Name}
			who := everyone
			if !t.Secured {
				who = everyone[:1]
			}
			var pages int64
			if err := tx.QueryRow(ctx, `SELECT pg_relation_size($1::regclass)/current_setting('block_size')::bigint`, quoted(t.Name)).Scan(&pages); err != nil {
				return err
			}
			for _, id := range who {
				if _, err := tx.Exec(ctx, `SELECT set_config($1,$2,true)`, tenant.Setting, id); err != nil {
					return err
				}
				for from := int64(0); from <= pages; from += pagesPerStep {
					to := from + pagesPerStep
					if to > pages {
						to = 1 << 31
					}
					todo, read, err := m.read(ctx, tx, t, from, to, &out)
					if err != nil {
						return fmt.Errorf("reading %s: %w", t.Name, err)
					}
					out.Left += len(todo)
					r.Read += read
				}
			}
			r.Left += out.Left
			if out.Left > 0 || len(out.Unknown) > 0 {
				r.Tables = append(r.Tables, out)
			}
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	for _, name := range names(m.Movers) {
		out := TableReport{Table: name}
		if out.Left, err = m.Movers[name](ctx, true, m.resealOne); err != nil {
			out.Error = "This place could not be read"
			out.Left++
		}
		if r.Left += out.Left; out.Left > 0 {
			r.Tables = append(r.Tables, out)
		}
	}
	for _, name := range names(m.Derived) {
		out := TableReport{Table: name}
		if out.Left, err = m.derived(ctx, name, everyone, true); err != nil {
			out.Error = "This place could not be read"
			out.Left++
		}
		if r.Left += out.Left; out.Left > 0 {
			r.Tables = append(r.Tables, out)
		}
	}
	return r, nil
}

// settle waits until no transaction from before the change of keys is open:
// it could still write a value sealed with the other key. Without knowing
// that, nothing is moved.
func (m *Module) settle(ctx context.Context) error {
	var before string
	if err := m.DB.QueryRow(ctx, `SELECT pg_current_xact_id()::text`).Scan(&before); err != nil {
		return err
	}
	for until := time.Now().Add(settleWait); time.Now().Before(until); {
		var done bool
		if err := m.DB.QueryRow(ctx, `SELECT pg_snapshot_xmin(pg_current_snapshot())>$1::text::xid8`, before).Scan(&done); err != nil || done {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errUnsettled
}

// Work does what the state asks for: moving forward, or back. The active
// Core calls it again and again; after a restart it goes on where it was.
func (m *Module) Work(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	s, err := load(ctx, m.DB, "")
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || s.Phase != Running && s.Phase != Reverting {
		return err
	}
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var mine bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema() || ':wmi.keyring.move'))`).Scan(&mine); err != nil || !mine {
		return err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext(current_schema() || ':wmi.keyring.move'))`)
	if err = m.Follow(ctx); err != nil {
		return err
	}
	target := s.Next
	if s.Phase == Reverting {
		target = s.Current
	}
	if platform.KeyID(m.Vault.Master()) != target {
		return nil
	}
	if err = m.ready(ctx, target, true); err != nil {
		return nil // The other Cores follow within seconds.
	}
	if err = m.settle(ctx); errors.Is(err, errUnsettled) {
		_, err = m.DB.Exec(ctx, `UPDATE core_master_key SET message='Waiting for a database transaction from before the change of keys to end. Core tries again; if this stays, look for one that never ends on the database server.' WHERE phase=$1`, s.Phase)
		return err
	}
	if err != nil {
		return err
	}
	var at cursor
	_ = json.Unmarshal(s.Cursor, &at)
	for ; at.Pass < 5; at = (cursor{Pass: at.Pass + 1}) {
		if err = m.move(ctx, s.Phase, at); err != nil {
			return m.stopped(ctx, err)
		}
		if err = m.at("before verifying"); err != nil {
			return err
		}
		report, err := m.verify(ctx)
		if err != nil {
			return m.stopped(ctx, err)
		}
		if err = m.record(ctx, s, report); err != nil {
			return m.stopped(ctx, err)
		}
		if report.Left == 0 {
			return m.at("after verifying")
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE core_master_key SET message='Some values could not be moved. The report names the tables. Core tries again.',cursor='{}' WHERE phase=$1`, s.Phase)
	return err
}

// stopped records that a pass failed, without the error's text: it could
// quote a row.
func (m *Module) stopped(ctx context.Context, err error) error {
	if errors.Is(err, errStopped) {
		return nil
	}
	if m.Interrupt == nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE core_master_key SET message='Core was interrupted while it moved values. It goes on by itself.' WHERE phase IN ('running','reverting')`)
	}
	return err
}

// record stores what the verification found. Clean, it ends the pass: a
// move forward then waits for the commit, one back is complete.
func (m *Module) record(ctx context.Context, s state, r Report) error {
	now := time.Now().UTC()
	r.VerifiedAt = &now
	raw, _ := json.Marshal(r)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		q := `UPDATE core_master_key SET report=$2,message='',updated_at=now() WHERE phase=$1`
		if r.Left == 0 && s.Phase == Running {
			q = `UPDATE core_master_key SET phase='verified',cursor='{}',report=$2,message='',updated_at=now() WHERE phase=$1`
		}
		if r.Left == 0 && s.Phase == Reverting {
			q = `UPDATE core_master_key SET phase='idle',cursor='{}',report=$2,message='',next_id='',next_ring='',rotation=NULL,updated_at=now() WHERE phase=$1`
			if _, err := tx.Exec(ctx, `UPDATE core_master_key_rotations SET state='reverted',ended_at=now(),report=$2 WHERE id::text=$1`, s.Rotation, raw); err != nil {
				return err
			}
			if err := m.Audit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "secret.master_key.reverted", Resource: "master-key", Outcome: "success", Category: "change",
				Details: map[string]any{"from": s.Next, "to": s.Current}}); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, q, s.Phase, raw)
		if err == nil && tag.RowsAffected() != 1 {
			return errStopped
		}
		return err
	})
	if err != nil {
		return err
	}
	return m.Follow(ctx)
}

// plainError words an error for the log. A database error can quote a row,
// so only its code is given.
func plainError(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return "database error " + pg.Code
	}
	return err.Error()
}

// RunWorker keeps a replacement going on the active Core.
func (m *Module) RunWorker(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if err := m.Work(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "The master key replacement stopped; Core tries again", "error", plainError(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Status is the state for the page: key IDs, never keys.
type Status struct {
	Phase     string     `json:"phase"`
	Current   string     `json:"current"`
	Next      string     `json:"next"`
	Message   string     `json:"message"`
	Available bool       `json:"available"`
	NeedsFile string     `json:"needsFile"`
	Done      int        `json:"done"`
	Total     int        `json:"total"`
	Report    *Report    `json:"report"`
	Cores     []Core     `json:"cores"`
	History   []Rotation `json:"history"`
}

// Core is one running Core and whether it has the new key.
type Core struct {
	ID    string `json:"id"`
	Ready bool   `json:"ready"`
}

// Rotation is one replacement.
type Rotation struct {
	ID        string     `json:"id"`
	From      string     `json:"from"`
	To        string     `json:"to"`
	Username  string     `json:"username"`
	Reason    string     `json:"reason"`
	Approver  string     `json:"approver"`
	State     string     `json:"state"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

// Status reads the state.
func (m *Module) Status(ctx context.Context) (Status, error) {
	ctx = tenant.AsPlatform(ctx)
	out := Status{Phase: Idle, Current: platform.KeyID(m.Vault.Master()), Available: m.Available(), NeedsFile: m.NeedsFile(), Cores: []Core{}, History: []Rotation{}}
	s, err := load(ctx, m.DB, "")
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Phase, out.Current, out.Next, out.Message = s.Phase, s.Current, s.Next, s.Message
	var at cursor
	if json.Unmarshal(s.Cursor, &at) == nil {
		out.Done, out.Total = at.Done, at.Total
	}
	var r Report
	if json.Unmarshal(s.Report, &r) == nil && r.VerifiedAt != nil {
		out.Report = &r
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,$1=ANY(keys) FROM core_master_key_cores WHERE seen_at>now()-$2::interval ORDER BY id`, s.Next, stale.String())
	if err != nil {
		return out, err
	}
	if out.Cores, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Core]); err != nil {
		return out, err
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,from_id,to_id,username,reason,approver,state,started_at,ended_at FROM core_master_key_rotations ORDER BY started_at DESC LIMIT 20`)
	if err != nil {
		return out, err
	}
	out.History, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Rotation])
	return out, err
}
