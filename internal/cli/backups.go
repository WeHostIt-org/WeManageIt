package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/backup"
	"wemanageit/internal/modules/backups"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// backups manages snapshots through Core's API, so they work from any
// machine with an administrator API key.
func (c *CLI) backups(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("backups", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	out := fs.String("out", "", "file to write")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	const help = "usage: wmi backups list | wmi backups create [--detach] | wmi backups download <snapshot|latest> [--out FILE]"
	if len(rest) == 0 {
		return usageError(help)
	}
	switch rest[0] {
	case "list", "ls":
		var o backups.Overview
		if err = c.api(ctx, "GET", "/api/backups", nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o.Snapshots)
		}
		rows := [][]string{}
		for _, s := range o.Snapshots {
			rows = append(rows, []string{s.Name, s.Created.Local().Format("2006-01-02 15:04"), sizeText(s.Size), s.Trigger, s.Version})
		}
		c.table("SNAPSHOT\tCREATED\tSIZE\tTRIGGER\tVERSION", rows)
		return nil
	case "create", "now":
		var j job
		if err = c.api(ctx, "POST", "/api/backups", nil, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	case "download", "get":
		if len(rest) != 2 {
			return usageError(help)
		}
		name := rest[1]
		if name == "latest" {
			var o backups.Overview
			if err = c.api(ctx, "GET", "/api/backups", nil, &o); err != nil {
				return err
			}
			if len(o.Snapshots) == 0 {
				return errors.New("Core has no snapshots yet; run wmi backups create")
			}
			name = o.Snapshots[0].Name
		}
		if !backups.Pattern.MatchString(name) {
			return usageError("snapshot names look like wemanageit-20261008-030000.sql.gz")
		}
		return c.download(ctx, name, *out)
	}
	return usageError(help)
}

func (c *CLI) download(ctx context.Context, name, out string) error {
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", cfg.URL+"/api/backups/"+url.PathEscape(name)+"/download", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("User-Agent", "wmi-cli")
	// Large snapshots take longer than API calls.
	download := *client
	download.Timeout = 0
	res, err := download.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return &APIError{Status: res.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	if out == "" {
		out = name
	}
	tmp := out + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, res.Body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// Check the download completely before keeping it.
		var in *os.File
		if in, err = os.Open(tmp); err == nil {
			_, err = backup.Inspect(in)
			in.Close()
		}
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	fmt.Fprintf(c.Stdout, "Saved %s (%s).\n", out, sizeText(n))
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

const databaseHelp = `usage: wmi admin database backup [--dir DIR] [--keep N] [--out FILE]
       wmi admin database restore <FILE> | --latest [--dir DIR] [--yes]
       wmi admin database copy --to URL [--yes]`

// database backs up, restores and copies Core's database directly, for
// recovery and moving installations. Restore and copy replace every table in
// the destination and refuse to run while a Core server uses it.
func (c *CLI) database(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("database", flag.ContinueOnError)
	dir := fs.String("dir", "", "snapshot directory (default $DATA_DIR/backups)")
	keep := fs.Int("keep", 0, "after a backup, keep only the newest N snapshots in the directory")
	out := fs.String("out", "", "write the snapshot to this file instead of the directory")
	latest := fs.Bool("latest", false, "restore the newest snapshot in the directory")
	to := fs.String("to", "", "destination database URL for copy")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(databaseHelp)
	}
	if *dir == "" {
		data := c.Getenv("DATA_DIR")
		if data == "" {
			data = "data"
		}
		*dir = filepath.Join(data, "backups")
	}
	source := c.Getenv("DATABASE_URL")
	if source == "" {
		if source, err = platform.DatabaseURL(); err != nil {
			return err
		}
	}
	switch rest[0] {
	case "backup":
		if len(rest) != 1 || *keep < 0 {
			return usageError(databaseHelp)
		}
		conn, err := connectDatabase(ctx, source)
		if err != nil {
			return err
		}
		defer conn.Close(context.Background())
		if *out != "" {
			return c.backupFile(ctx, conn, *out)
		}
		s, err := backups.Create(ctx, conn, *dir, version.Version, "cli", "wmi-cli", time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote %s: %d tables, %d rows, %s.\n", filepath.Join(*dir, s.Name), s.Tables, s.Rows, sizeText(s.Size))
		if *keep > 0 {
			removed, err := backups.Prune(*dir, *keep)
			for _, name := range removed {
				fmt.Fprintf(c.Stdout, "Removed %s.\n", name)
			}
			return err
		}
		return nil
	case "restore":
		file := ""
		switch {
		case *latest && len(rest) == 1:
			list, err := backups.List(*dir)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return fmt.Errorf("no snapshots in %s", *dir)
			}
			file = filepath.Join(*dir, list[0].Name)
		case !*latest && len(rest) == 2:
			file = rest[1]
			// A bare snapshot name refers to the directory.
			if backups.Pattern.MatchString(file) {
				if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
					file = filepath.Join(*dir, file)
				}
			}
		default:
			return usageError(databaseHelp)
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		summary, err := backup.Inspect(f)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = c.confirm(*yes, fmt.Sprintf("Restore %s (taken %s by version %s, %d tables) over the database at %s?", filepath.Base(file),
			summary.Created.Local().Format("2006-01-02 15:04"), summary.Version, summary.Tables, redact(source))); err != nil {
			return err
		}
		conn, err := c.exclusive(ctx, source)
		if err != nil {
			return err
		}
		defer conn.Close(context.Background())
		if _, err = backup.Restore(ctx, conn, f); err != nil {
			return fmt.Errorf("restore failed and changed nothing: %w", err)
		}
		_, _ = conn.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('wmi-cli','database.restore',$1,'success')`, filepath.Base(file))
		fmt.Fprintf(c.Stdout, "Restored %s: %d tables, %d rows. Start Core again; it applies any newer migrations on startup.\n", filepath.Base(file), summary.Tables, summary.Rows)
		if summary.Version != version.Version {
			fmt.Fprintf(c.Stdout, "The snapshot came from version %s; this is %s. Restore with the same or a newer Core.\n", summary.Version, version.Version)
		}
		return nil
	case "copy":
		if len(rest) != 1 || *to == "" {
			return usageError(databaseHelp)
		}
		if err = c.confirm(*yes, fmt.Sprintf("Replace every table in %s with a copy of %s?", redact(*to), redact(source))); err != nil {
			return err
		}
		from, err := connectDatabase(ctx, source)
		if err != nil {
			return err
		}
		defer from.Close(context.Background())
		dest, err := c.exclusive(ctx, *to)
		if err != nil {
			return err
		}
		defer dest.Close(context.Background())
		summary, err := backup.Copy(ctx, from, dest, version.Version)
		if err != nil {
			return fmt.Errorf("copy failed and changed nothing: %w", err)
		}
		fmt.Fprintf(c.Stdout, "Copied %d tables and %d rows. Copy master.key from the source data directory to use the new database.\n", summary.Tables, summary.Rows)
		return nil
	}
	return usageError(databaseHelp)
}

// backupFile writes one snapshot to a file, or to stdout for "-".
func (c *CLI) backupFile(ctx context.Context, conn *pgx.Conn, out string) error {
	if out == "-" {
		_, err := backup.WriteGzip(ctx, conn, c.Stdout, version.Version)
		return err
	}
	tmp := out + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	summary, err := backup.WriteGzip(ctx, conn, f, version.Version)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	fmt.Fprintf(c.Stdout, "Wrote %s: %d tables, %d rows.\n", out, summary.Tables, summary.Rows)
	return nil
}

func connectDatabase(ctx context.Context, raw string) (*pgx.Conn, error) {
	conn, err := pgx.Connect(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	return conn, nil
}

// exclusive connects and takes the job worker's lock, which a running Core
// holds, so a restore cannot replace tables under a live server.
func (c *CLI) exclusive(ctx context.Context, raw string) (*pgx.Conn, error) {
	conn, err := connectDatabase(ctx, raw)
	if err != nil {
		return nil, err
	}
	var free bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema() || ':wmi.jobs.worker'))`).Scan(&free); err != nil || !free {
		conn.Close(context.Background())
		if err == nil {
			err = errors.New("Core is running against this database; stop it first (for example: docker compose stop app)")
		}
		return nil, err
	}
	return conn, nil
}

func (c *CLI) confirm(yes bool, question string) error {
	if yes {
		return nil
	}
	fmt.Fprintf(c.Stderr, "%s\nEvery table is replaced. Type yes to continue: ", question)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(strings.ToLower(line)) != "yes" {
		return errors.New("cancelled; nothing changed (pass --yes to skip this question)")
	}
	return nil
}

// redact hides the password in a database URL.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the configured database"
	}
	if _, ok := u.User.Password(); ok {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	u.RawQuery = ""
	return u.String()
}
