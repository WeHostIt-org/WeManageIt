package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/platform"
)

// Admin commands recover access when nobody can sign in, so they connect to
// Core's database directly instead of using an API key. Run them where Core
// runs, for example: docker compose exec app wmi admin promote alice.
func (c *CLI) admin(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "database" {
		return c.database(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "self-check" {
		return c.selfCheck(ctx, args[1:])
	}
	fs := flag.NewFlagSet("admin", flag.ContinueOnError)
	fromStdin := fs.Bool("password-stdin", false, "read the new password from stdin")
	removeMFA := fs.Bool("remove-mfa", false, "also remove TOTP, passkeys and recovery codes")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 2 || (rest[0] != "reset-password" && rest[0] != "promote") {
		return usageError("usage: wmi admin reset-password <username> [--password-stdin] [--remove-mfa] | wmi admin promote <username> | wmi admin self-check [--json]")
	}
	raw := c.Getenv("DATABASE_URL")
	if raw == "" {
		if raw, err = platform.DatabaseURL(); err != nil {
			return err
		}
	}
	db, err := pgxpool.New(ctx, raw)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		return fmt.Errorf("connect to the database: %w", err)
	}
	if rest[0] == "promote" {
		return c.promote(ctx, db, rest[1])
	}
	return c.resetPassword(ctx, db, rest[1], *fromStdin, *removeMFA)
}

func lookupUser(ctx context.Context, tx pgx.Tx, username string) (id, role, status string, err error) {
	err = tx.QueryRow(ctx, `SELECT id,role,status FROM users WHERE username=$1 FOR UPDATE`, strings.TrimSpace(username)).Scan(&id, &role, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = fmt.Errorf("no user named %q", username)
	}
	return
}

func audit(ctx context.Context, tx pgx.Tx, action, resource string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('wmi-cli',$1,$2,'success')`, action, resource)
	return err
}

// revoke signs the user out everywhere, as a password change in the browser does.
func revoke(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx, `UPDATE users SET auth_epoch=auth_epoch+1 WHERE id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id=$1`, id)
	return err
}

func (c *CLI) resetPassword(ctx context.Context, db *pgxpool.Pool, username string, fromStdin, removeMFA bool) error {
	password, generated := "", false
	switch {
	case fromStdin:
		line, err := bufio.NewReader(c.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		password = strings.TrimRight(line, "\r\n")
	case c.ReadSecret != nil:
		first, err := c.ReadSecret("New password for " + username + " (empty to generate one): ")
		if err != nil {
			return err
		}
		if first != "" {
			again, err := c.ReadSecret("Repeat the password: ")
			if err != nil {
				return err
			}
			if again != first {
				return errors.New("the passwords do not match")
			}
		}
		password = first
	}
	if password == "" && !fromStdin {
		password, generated = randomPassword(), true
	}
	if len(password) < 12 || len(password) > 72 {
		return errors.New("use a password of 12–72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	id, _, status, err := lookupUser(ctx, tx, username)
	if err != nil {
		return err
	}
	// Service accounts never sign in interactively, so they get no password.
	var service bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='users' AND column_name='kind') AND (SELECT kind FROM users WHERE id=$1)='service'`, id).Scan(&service)
	if service {
		return fmt.Errorf("%s is a service account: it signs in only with keys and trusted tokens", username)
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, id, string(hash)); err != nil {
		return err
	}
	if err = revoke(ctx, tx, id); err != nil {
		return err
	}
	if removeMFA {
		for _, table := range []string{"auth_totp", "auth_passkeys", "auth_recovery"} {
			if _, err = tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id=$1`, id); err != nil {
				return err
			}
		}
		if err = audit(ctx, tx, "user.mfa-reset", id); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, "user.password-reset", id); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Reset the password for %s and signed them out everywhere.", username)
	if removeMFA {
		fmt.Fprint(c.Stdout, " Second factors were removed.")
	}
	fmt.Fprintln(c.Stdout)
	if generated {
		fmt.Fprintf(c.Stdout, "Temporary password (shown once): %s\nChange it after signing in.\n", password)
	}
	if status != "active" {
		fmt.Fprintf(c.Stdout, "Note: the account is %s; run wmi admin promote %s or approve it to allow sign-in.\n", status, username)
	}
	return nil
}

func (c *CLI) promote(ctx context.Context, db *pgxpool.Pool, username string) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Same lock as account status changes in the browser.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.users'))`); err != nil {
		return err
	}
	id, role, status, err := lookupUser(ctx, tx, username)
	if err != nil {
		return err
	}
	// Promotion is the way back in when no super administrator is left, so
	// the account becomes one (on databases that have super administrators).
	var hasSuper, super bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='users' AND column_name='super_admin')`).Scan(&hasSuper); err != nil {
		return err
	}
	if hasSuper {
		if err = tx.QueryRow(ctx, `SELECT super_admin FROM users WHERE id=$1`, id).Scan(&super); err != nil {
			return err
		}
	}
	if role == "admin" && status == "active" && (super || !hasSuper) {
		fmt.Fprintf(c.Stdout, "%s is already an active administrator.\n", username)
		return nil
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET role='admin',status='active' WHERE id=$1`, id); err != nil {
		return err
	}
	if hasSuper {
		if _, err = tx.Exec(ctx, `UPDATE users SET super_admin=true WHERE id=$1`, id); err != nil {
			return err
		}
	}
	if err = revoke(ctx, tx, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, "user.promote", id); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s is now an active super administrator (was %s, %s). They must sign in again; existing API keys keep their own role.\n", username, role, status)
	return nil
}

// randomPassword returns 26 base32 characters (130 bits).
func randomPassword() string { return rand.Text() }
