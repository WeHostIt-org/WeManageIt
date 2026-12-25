package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"wemanageit/internal/modules/backups"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// Finding is one line of wmi admin self-check. State is ok, warning or
// problem; Advice says what to do about the last two.
type Finding struct {
	Check  string `json:"check"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Advice string `json:"advice,omitempty"`
}

// selfCheck looks at this installation from where Core runs: its database,
// its key, its disk, its backups and whether it answers. It changes
// nothing, reaches nothing outside the installation and prints no secret.
func (c *CLI) selfCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("self-check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usageError("usage: wmi admin self-check [--json]")
	}
	limit := c.CheckTimeout
	if limit <= 0 {
		limit = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	list := c.findings(ctx)
	problems := 0
	for _, f := range list {
		if f.State == "problem" {
			problems++
		}
	}
	if *asJSON {
		e := json.NewEncoder(c.Stdout)
		e.SetIndent("", "  ")
		if err = e.Encode(map[string]any{"version": version.Version, "findings": list}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(c.Stdout, "WeManageIt %s\n", version.Version)
		for _, f := range list {
			fmt.Fprintf(c.Stdout, "  %-8s %s: %s\n", f.State, f.Check, f.Detail)
			if f.Advice != "" {
				fmt.Fprintf(c.Stdout, "           %s\n", f.Advice)
			}
		}
	}
	if problems > 0 {
		return fmt.Errorf("%d problem(s) found", problems)
	}
	return nil
}

func (c *CLI) findings(ctx context.Context) []Finding {
	out := []Finding{}
	add := func(check, state, detail, advice string) { out = append(out, Finding{check, state, detail, advice}) }
	data := c.Getenv("DATA_DIR")
	if data == "" {
		data = "data"
	}

	// Core itself, on its loopback listener.
	address := c.Getenv("LOCAL_ADDR")
	if address == "" {
		address = "127.0.0.1:8081"
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	answered := false
	for _, a := range []string{address, "127.0.0.1:8080"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+a+"/readyz", nil)
		if err != nil {
			continue
		}
		res, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = res.Body.Close()
		answered = true
		if res.StatusCode == 200 {
			add("Core", "ok", "answers and is ready", "")
		} else {
			add("Core", "problem", "answers but is not ready (status "+strconv.Itoa(res.StatusCode)+")", "Read Core's log: docker compose logs app")
		}
		break
	}
	if !answered {
		add("Core", "problem", "does not answer on this machine", "Start it, or run this where Core runs: docker compose exec app wmi admin self-check")
	}

	// The vault's key. Only its size and mode are looked at.
	file := c.Getenv("MASTER_KEY_FILE")
	if file == "" {
		file = filepath.Join(data, "master.key")
	}
	switch info, err := os.Stat(file); {
	case errors.Is(err, os.ErrNotExist):
		add("Vault key", "problem", file+" does not exist", "Put back your copy of it before Core starts (docs/DISASTER-RECOVERY.md)")
	case err != nil:
		add("Vault key", "warning", file+" cannot be looked at from here", "")
	case runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0:
		add("Vault key", "warning", fmt.Sprintf("%s can be read by others (mode %04o)", file, info.Mode().Perm()), "chmod 600 it")
	default:
		add("Vault key", "ok", "is in place. Keep a copy somewhere else", "")
	}

	// The newest snapshot of Core's own database.
	switch snapshots, err := backups.List(filepath.Join(data, "backups")); {
	case err != nil || len(snapshots) == 0:
		add("Database backups", "warning", "none found in "+filepath.Join(data, "backups"), "Make one: wmi admin database backup")
	default:
		newest := snapshots[0].Created
		for _, s := range snapshots {
			if s.Created.After(newest) {
				newest = s.Created
			}
		}
		if age := time.Since(newest); age > 49*time.Hour {
			add("Database backups", "warning", fmt.Sprintf("the newest is %d days old", int(age.Hours()/24)), "Look at the daily backup's Schedule")
		} else {
			add("Database backups", "ok", fmt.Sprintf("%d kept, the newest from %s", len(snapshots), newest.UTC().Format("2006-01-02 15:04 UTC")), "")
		}
	}

	raw := c.Getenv("DATABASE_URL")
	if raw == "" {
		var err error
		if raw, err = platform.DatabaseURL(); err != nil {
			add("Database", "problem", "no settings for it here", err.Error())
			return out
		}
	}
	db, err := connectDatabase(ctx, raw)
	if ctx.Err() != nil {
		add("Database", "problem", "did not answer in time", "Look at PostgreSQL's log and at how busy its host is, and check that its address is right")
		return out
	}
	if err != nil {
		add("Database", "problem", "does not answer", "Check that PostgreSQL runs and that its password file matches")
		return out
	}
	defer db.Close(context.Background())
	var number, locks, connections, administrators int
	var now time.Time
	if err = db.QueryRow(ctx, `SELECT current_setting('server_version_num')::int,current_setting('max_locks_per_transaction')::int,current_setting('max_connections')::int,clock_timestamp()`).Scan(&number, &locks, &connections, &now); err != nil {
		add("Database", "problem", "could not be read", "Read PostgreSQL's log")
		return out
	}
	if number < 150000 {
		add("Database", "problem", fmt.Sprintf("PostgreSQL %d is too old", number/10000), "Use PostgreSQL 18, as compose.yaml does")
	} else {
		add("Database", "ok", fmt.Sprintf("PostgreSQL %d answers", number/10000), "")
	}
	if locks*connections < 18000 {
		add("Database locks", "warning", fmt.Sprintf("max_locks_per_transaction is %d, too low to restore a backup", locks), "Set it to 256 and restart PostgreSQL (docs/BACKUPS.md)")
	} else {
		add("Database locks", "ok", "enough to restore a backup", "")
	}
	if off := time.Since(now).Abs(); off > 5*time.Second {
		add("Clock", "warning", fmt.Sprintf("this machine and the database differ by %s", off.Round(time.Second)), "Turn on time synchronisation on both")
	} else {
		add("Clock", "ok", "agrees with the database's", "")
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND status='active'`).Scan(&administrators); err != nil || administrators == 0 {
		add("Administrators", "warning", "there is no active administrator", "Finish the first setup in the browser, or run wmi admin promote <username>")
	} else {
		add("Administrators", "ok", fmt.Sprintf("%d active", administrators), "")
	}
	return out
}
