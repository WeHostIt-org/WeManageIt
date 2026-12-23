package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/demo"
	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
	"wemanageit/internal/version"
)

// checkUpgradeCommand updates a copy of the database as this version of
// Core would on its first start, and stops (docs/UPGRADES.md, "Try an
// upgrade first"). The installer runs it from the new image before it
// changes anything.
const checkUpgradeCommand = "check-upgrade"

// trialSuffix is how the copy's name must end, so this can never run on an
// installation's own database by mistake.
const trialSuffix = "_trial"

func checkUpgrade() error {
	databaseURL, err := platform.DatabaseURL()
	if err != nil {
		return err
	}
	c, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return errors.New("the database settings are not valid")
	}
	if !strings.HasSuffix(c.Database, trialSuffix) {
		return fmt.Errorf("this runs only on a copy whose name ends with %s, and DATABASE_NAME is %s", trialSuffix, c.Database)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := platform.OpenDatabase(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if found, err := demo.Holds(ctx, db); err != nil {
		return err
	} else if found {
		return demo.ErrDemoData
	}
	var users int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil || users == 0 {
		return errors.New("the copy holds no WeManageIt data")
	}
	key, err := platform.MasterKey(get("DATA_DIR", "data"))
	if err != nil {
		return err
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		return err
	}
	ed, err := edition.FromEnv()
	if err != nil {
		return err
	}
	// The copy is not the installation: nothing here may act on its
	// servers or tell anyone anything. The files Core keeps are left alone
	// too.
	data, err := os.MkdirTemp("", "wmi-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(data)
	_ = os.Setenv("DATA_DIR", data)
	demo.Seal()
	start := time.Now()
	if _, err = server.NewWithOptions(db, vault, "", get("WEB_DIR", "web/dist"), true, server.Options{Edition: ed, StartLeaderLater: true}); err != nil {
		return fmt.Errorf("version %s could not update the copy: %w", version.Version, err)
	}
	fmt.Printf("Version %s updated the copy in %s. %d accounts are in place.\n", version.Version, time.Since(start).Round(time.Second), users)
	return nil
}
