package pgmaint

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/backups"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/selfupgrade"
)

// Step keys.
const (
	StepCheck   = "check"
	StepPull    = "pull"
	StepBackup  = "backup"
	StepRestart = "restart"
	StepRebuild = "rebuild"
	StepVector  = "vector"
	StepStart   = "start"
)

// Options configure a maintenance run.
type Options struct {
	// Version is Core's version.
	Version string
	// BackupDir is where database snapshots go (DATA_DIR/backups).
	BackupDir string
	// Socket is the Docker socket.
	Socket string
	// HA: several Cores share the database, so none replaces its container.
	HA bool
}

// Run is planned maintenance.
type Run struct {
	st      *State
	db      *pgxpool.Pool
	o       Options
	before  Collation
	rebuild bool
	// switching: the database container moves to target.
	switching bool
	engine    *containers.Engine
	database  *Database
	target    string
}

// State is the run's progress.
func (r *Run) State() *State { return r.st }

// Plan checks, quickly, whether Core must do maintenance before it starts,
// and returns nil when not.
func Plan(ctx context.Context, db *pgxpool.Pool, o Options) (*Run, error) {
	c, err := ReadCollation(ctx, db)
	if err != nil {
		return nil, err
	}
	recorded, err := stored(ctx, db)
	if err != nil {
		return nil, err
	}
	r := &Run{db: db, o: o, before: c, rebuild: NeedsRebuild(c, recorded), target: TargetImage()}
	if !r.rebuild {
		// The indexes match the collation: say so, so a later change is
		// seen even where PostgreSQL records no collation version.
		if err = record(ctx, db, c, 0); err != nil {
			return nil, err
		}
	}
	r.planSwitch(ctx)
	if !r.rebuild && !r.switching {
		return nil, nil
	}
	r.st = NewState("pgvector", o.Version,
		Step{Key: StepCheck, Label: "Check the Database"},
		Step{Key: StepPull, Label: "Download PostgreSQL With pgvector"},
		Step{Key: StepBackup, Label: "Back Up the Database"},
		Step{Key: StepRestart, Label: "Restart the Database"},
		Step{Key: StepRebuild, Label: "Rebuild Text Indexes"},
		Step{Key: StepVector, Label: "Turn On pgvector"},
		Step{Key: StepStart, Label: "Start WeManageIt"})
	if !r.switching {
		r.st.SetReason("collation")
		r.st.Drop(StepPull, StepBackup, StepRestart, StepVector)
	}
	return r, nil
}

// planSwitch decides whether Core moves its database container to the
// pgvector image: it lacks pgvector, Core runs from Compose with the Docker
// socket, the container runs the official postgres 18 image, and the last
// attempt did not fail with this same version.
func (r *Run) planSwitch(ctx context.Context) {
	if strings.EqualFold(os.Getenv("WMI_POSTGRES_SWITCH"), "off") || r.o.HA {
		return
	}
	self := selfupgrade.OwnContainer()
	if self == "" {
		return
	}
	var have bool
	if err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name='vector')`).Scan(&have); err != nil || have {
		return
	}
	e, err := Engine(ctx, r.o.Socket)
	if err != nil {
		slog.ErrorContext(ctx, "Database: PostgreSQL has no pgvector, and Docker cannot be reached to move it to the pgvector image", "target", r.target, "error", err)
		return
	}
	d, reason, err := FindDatabase(ctx, e, self, r.db.Config().ConnConfig.Host)
	switch {
	case err != nil:
		reason = err.Error()
	case d != nil && !officialPostgres18(d.Image):
		reason = "the database container runs " + d.Image + ", not the official postgres 18 image"
		d = nil
	}
	if d == nil {
		e.Close()
		slog.InfoContext(ctx, "Database: PostgreSQL has no pgvector and Core leaves its container as it is", "reason", reason)
		return
	}
	last, err := readSwitch(ctx, r.db)
	if err != nil || (last != nil && last.Status == "failed" && last.Version == r.o.Version) {
		e.Close()
		if err == nil {
			slog.WarnContext(ctx, "Database: not moving the container to the pgvector image again with this version; the last attempt failed", "container", d.Name, "target", r.target, "detail", last.Detail)
		}
		return
	}
	r.switching, r.engine, r.database = true, e, d
}

// Do runs the maintenance. It returns an error only when Core cannot start
// safely; a failed image switch puts the previous container back and
// returns nil (the state's outcome says kept).
func (r *Run) Do(ctx context.Context) error {
	if r.engine != nil {
		defer r.engine.Close()
	}
	st := r.st
	var pgVersion string
	_ = r.db.QueryRow(ctx, `SHOW server_version`).Scan(&pgVersion)
	pgVersion, _, _ = strings.Cut(pgVersion, " ")
	indexes, err := CollationIndexes(ctx, r.db, r.before)
	if err != nil {
		return r.fail(StepCheck, err)
	}
	var size int64
	for _, x := range indexes {
		size += x.Bytes
	}
	where := map[string]string{"musl": "Alpine", "glibc": "glibc"}[r.before.Libc]
	if where == "" {
		where = r.before.Libc
	}
	if r.switching {
		st.Set(StepCheck, Done, fmt.Sprintf("PostgreSQL %s on %s; %d text indexes, %s, to rebuild.", pgVersion, where, len(indexes), bytesText(size)))
		if kept := r.switchImage(ctx); kept != "" {
			st.Set(StepRebuild, Skipped, "")
			st.Set(StepVector, Skipped, "")
			if r.rebuild {
				if err := r.rebuildIndexes(ctx); err != nil {
					return err
				}
			}
			st.Set(StepStart, Running, "")
			st.Finish(OutcomeKept, kept)
			return nil
		}
	} else {
		st.Set(StepCheck, Done, fmt.Sprintf("PostgreSQL %s orders text differently than when the indexes were built; %d text indexes, %s, to rebuild.", pgVersion, len(indexes), bytesText(size)))
	}
	if err := r.rebuildIndexes(ctx); err != nil {
		if !r.switching {
			return err
		}
		// Put the previous image back; its order matches the indexes not
		// yet rebuilt, and the rebuilt ones are rebuilt again.
		slog.ErrorContext(ctx, "Database: an index could not be rebuilt; putting the previous image back", "image", r.database.Image, "error", err)
		st.Set(StepRebuild, Failed, "An index could not be rebuilt in the new order. The previous database was put back.")
		if rerr := selfupgrade.Replace(ctx, r.engine, r.database.Name, r.database.Image, logWriter("Database: ")); rerr != nil {
			return r.fail(StepRebuild, fmt.Errorf("%v, and the previous image could not be put back: %w", err, rerr))
		}
		r.db.Reset()
		if werr := waitDatabase(ctx, r.db); werr != nil {
			return r.fail(StepRebuild, werr)
		}
		_ = writeSwitch(ctx, r.db, r.o.Version, r.database, r.target, "failed", err.Error(), "")
		if _, rerr := Rebuild(ctx, r.db, nil, ""); rerr != nil {
			return r.fail(StepRebuild, rerr)
		}
		st.Set(StepVector, Skipped, "")
		st.Set(StepStart, Running, "")
		st.Finish(OutcomeKept, "An index could not be rebuilt in the new database's order, so the previous database was put back. WeManageIt starts without pgvector; vector stores still work, with exact search. Core's log names the index.")
		return nil
	}
	if r.switching {
		st.Set(StepVector, Running, "")
		var v string
		_, err := r.db.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS wmi_ext; CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA wmi_ext`)
		if err == nil {
			err = r.db.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname='vector'`).Scan(&v)
		}
		if err != nil {
			slog.ErrorContext(ctx, "Database: pgvector could not be turned on", "error", err)
			st.Set(StepVector, Failed, "pgvector could not be turned on; vector stores use exact search. Core's log says why.")
		} else {
			st.Set(StepVector, Done, "pgvector "+v+".")
		}
	}
	st.Set(StepStart, Running, "")
	st.Finish(OutcomeDone, "")
	return nil
}

// switchImage moves the database container to the pgvector image. It
// returns "" when it did, or why the previous one was kept.
func (r *Run) switchImage(ctx context.Context) string {
	st, d := r.st, r.database
	keep := func(step, detail string, err error) string {
		slog.ErrorContext(ctx, "Database: the container was not moved to the pgvector image", "container", d.Name, "target", r.target, "error", err)
		st.Set(step, Failed, detail)
		_ = writeSwitch(ctx, r.db, r.o.Version, d, r.target, "failed", err.Error(), "")
		return detail + " Nothing was lost. WeManageIt is starting without pgvector; vector stores still work, with exact search. Settings → Versions says why, and it is tried again with the next version."
	}
	// Download.
	st.Set(StepPull, Running, r.target)
	start := time.Now()
	var pulled PullProgress
	err := Pull(ctx, r.engine, r.target, func(p PullProgress) {
		pulled = p
		frac := 0.0
		if p.BytesTotal > 0 {
			frac = float64(p.BytesDone) / float64(p.BytesTotal)
		}
		st.Report(StepPull, Progress{BytesDone: p.BytesDone, BytesTotal: p.BytesTotal, ETASeconds: eta(time.Since(start), frac)})
	})
	if err != nil {
		return keep(StepPull, "The new PostgreSQL image could not be downloaded.", err)
	}
	detail := r.target + "."
	if pulled.BytesTotal > 0 {
		detail = fmt.Sprintf("%s, %s.", r.target, bytesText(pulled.BytesTotal))
	}
	st.Set(StepPull, Done, detail)
	// Back up, unless an upgrade just did.
	if s, ok := recentSnapshot(r.o.BackupDir, time.Hour); ok {
		st.Set(StepBackup, Skipped, fmt.Sprintf("Skipped: the upgrade took a snapshot %s ago.", ago(time.Since(s.Created))))
	} else {
		st.Set(StepBackup, Running, "")
		if err := r.snapshot(ctx); err != nil {
			return keep(StepBackup, "The database could not be backed up, so it was not changed.", err)
		}
	}
	// Restart on the new image; Replace puts the old container back when
	// the new one does not become healthy.
	st.Set(StepRestart, Running, "")
	start = time.Now()
	if err := selfupgrade.Replace(ctx, r.engine, d.Name, r.target, logWriter("Database: ")); err != nil {
		r.db.Reset()
		_ = waitDatabase(ctx, r.db)
		return keep(StepRestart, "The new PostgreSQL did not start, so the previous one was put back.", err)
	}
	r.db.Reset()
	if err := waitDatabase(ctx, r.db); err != nil {
		return keep(StepRestart, "The new PostgreSQL did not accept connections.", err)
	}
	var have bool
	if err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name='vector')`).Scan(&have); err != nil || !have {
		if err == nil {
			err = fmt.Errorf("%s has no pgvector", r.target)
		}
		if rerr := selfupgrade.Replace(ctx, r.engine, d.Name, d.Image, logWriter("Database: ")); rerr == nil {
			r.db.Reset()
			_ = waitDatabase(ctx, r.db)
		}
		return keep(StepRestart, "The new PostgreSQL has no pgvector, so the previous one was put back.", err)
	}
	st.Set(StepRestart, Done, fmt.Sprintf("Running the new image; took %s.", time.Since(start).Round(time.Second)))
	if err := writeSwitch(ctx, r.db, r.o.Version, d, r.target, "switched", "", d.ConfigHash); err != nil {
		slog.ErrorContext(ctx, "Database: the switch could not be recorded", "error", err)
	}
	slog.InfoContext(ctx, "Database: the container now runs the pgvector image", "container", d.Name, "image", r.target)
	return ""
}

// rebuildIndexes runs the rebuild step.
func (r *Run) rebuildIndexes(ctx context.Context) error {
	st := r.st
	st.Set(StepRebuild, Running, "Text is ordered differently on the new image, so indexes on text are rebuilt before anything is written.")
	if !r.switching {
		st.Set(StepRebuild, Running, "Indexes on text are rebuilt in the new order before anything is written.")
	}
	start := time.Now()
	n, err := Rebuild(ctx, r.db, st, StepRebuild)
	if err != nil {
		return err
	}
	if n == 0 {
		st.Set(StepRebuild, Skipped, "No index needed rebuilding.")
		return nil
	}
	st.Set(StepRebuild, Done, fmt.Sprintf("%d indexes in %s.", n, ago(time.Since(start))))
	return nil
}

func (r *Run) fail(step string, err error) error {
	slog.Error("Database maintenance failed", "step", step, "error", err)
	r.st.Set(step, Failed, "Core's log says why.")
	r.st.Finish(OutcomeFailed, "WeManageIt cannot start until this is fixed; Core's log says why. It tries again when it restarts.")
	return err
}

// snapshot backs up the database into the backup directory, reporting the
// bytes written so far.
func (r *Run) snapshot(ctx context.Context) error {
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	watch, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-watch.Done():
				return
			case <-t.C:
			}
			if files, _ := filepath.Glob(filepath.Join(r.o.BackupDir, ".snapshot-*.tmp")); len(files) > 0 {
				if info, err := os.Stat(files[0]); err == nil {
					r.st.Report(StepBackup, Progress{BytesDone: info.Size()})
				}
			}
		}
	}()
	s, err := backups.Create(ctx, conn.Conn(), r.o.BackupDir, r.o.Version, "database-image", "system", time.Now())
	if err != nil {
		return err
	}
	r.st.Set(StepBackup, Done, fmt.Sprintf("%s, %s.", s.Name, bytesText(s.Size)))
	return nil
}

// recentSnapshot is the newest snapshot an upgrade took within d.
func recentSnapshot(dir string, d time.Duration) (backups.Snapshot, bool) {
	list, err := backups.List(dir)
	if err != nil {
		return backups.Snapshot{}, false
	}
	for _, s := range list {
		if time.Since(s.Created) <= d && s.Trigger == "upgrade" {
			return s, true
		}
	}
	return backups.Snapshot{}, false
}

// waitDatabase waits up to two minutes for the database to answer.
func waitDatabase(ctx context.Context, db *pgxpool.Pool) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := db.Ping(pctx)
		cancel()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func ago(d time.Duration) string {
	switch m := int(d.Round(time.Minute).Minutes()); {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case m == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", m)
	}
}

// logWriter logs each line written to it with prefix.
func logWriter(prefix string) io.Writer {
	pr, pw := io.Pipe()
	go func() {
		s := bufio.NewScanner(pr)
		for s.Scan() {
			slog.Info(strings.TrimSuffix(prefix, ": ")+" container replacement", "line", s.Text())
		}
	}()
	return pw
}

// Watch stops Core (calls stop) when the database's collation changes
// while it runs, for example when `docker compose up` puts another
// PostgreSQL image under it: Core restarts and rebuilds the indexes before
// it writes more.
func Watch(ctx context.Context, db *pgxpool.Pool, every time.Duration, stop func()) {
	c, err := ReadCollation(ctx, db)
	if err != nil {
		return
	}
	want := c.Fingerprint()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		c, err := ReadCollation(qctx, db)
		cancel()
		if err == nil && c.Fingerprint() != want {
			slog.WarnContext(ctx, "Database: PostgreSQL now orders text differently, so Core restarts to rebuild its text indexes", "collation", c.Fingerprint(), "was", want)
			stop()
			return
		}
	}
}
