package kuma

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"wemanageit/internal/netguard"
)

// MariaDB reads Kuma 2.x's MariaDB (or MySQL) database directly, in a
// read-only transaction. Kuma 2.x's default SQLite file is read through the
// live connection instead.
type MariaDB struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
	// TLS requires an encrypted connection; otherwise TLS is used when the
	// server offers it.
	TLS bool
	// HistoryDays reads heartbeats over that many days (0 for none).
	HistoryDays int
	// Timeout bounds connecting (default 10 seconds).
	Timeout time.Duration
}

func (d MariaDB) open() (*sql.DB, error) {
	if strings.TrimSpace(d.Host) == "" || d.User == "" {
		return nil, errors.New("Enter the MariaDB host and user name")
	}
	if d.Port == 0 {
		d.Port = 3306
	}
	if d.Port < 1 || d.Port > 65535 {
		return nil, errors.New("The port is 1 to 65535")
	}
	if d.Database == "" {
		d.Database = "kuma"
	}
	if d.Timeout == 0 {
		d.Timeout = 10 * time.Second
	}
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(strings.TrimSpace(d.Host), strconv.Itoa(d.Port))
	cfg.User = d.User
	cfg.Passwd = d.Password
	cfg.DBName = d.Database
	cfg.Timeout = d.Timeout
	cfg.ReadTimeout = 60 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.TLSConfig = "preferred"
	if d.TLS {
		cfg.TLSConfig = "true"
	}
	conn, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(1)
	return db, nil
}

// rows reads a whole table (or query) into Objects keyed by column name.
func rows(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]Object, error) {
	r, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	cols, err := r.Columns()
	if err != nil {
		return nil, err
	}
	out := []Object{}
	for r.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Scan(ptrs...); err != nil {
			return nil, err
		}
		o := Object{}
		for i, c := range cols {
			switch v := vals[i].(type) {
			case []byte:
				o[c] = string(v)
			case int64:
				o[c] = float64(v)
			case float32:
				o[c] = float64(v)
			default:
				o[c] = v
			}
		}
		out = append(out, o)
	}
	return out, r.Err()
}

// Read connects, checks this is Kuma's database, and reads everything.
func (d MariaDB) Read(ctx context.Context) (Inventory, error) {
	if d.HistoryDays < 0 || d.HistoryDays > 365 {
		return Inventory{}, errors.New("History is 1 to 365 days, or none")
	}
	if d.Port == 0 {
		d.Port = 3306
	}
	if d.Database == "" {
		d.Database = "kuma"
	}
	if d.Timeout == 0 {
		d.Timeout = 10 * time.Second
	}
	db, err := d.open()
	if err != nil {
		return Inventory{}, err
	}
	defer db.Close()
	pctx, cancel := context.WithTimeout(ctx, d.Timeout+5*time.Second)
	defer cancel()
	if err := db.PingContext(pctx); err != nil {
		return Inventory{}, fmt.Errorf("Could not connect to MariaDB: %s", trimErr(err))
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Inventory{}, fmt.Errorf("Could not start a read-only transaction: %s", trimErr(err))
	}
	defer tx.Rollback()
	monitors, err := rows(ctx, tx, "SELECT * FROM monitor ORDER BY id")
	if err != nil {
		return Inventory{}, fmt.Errorf("This database has no Uptime Kuma monitor table: %s", trimErr(err))
	}
	inv := Inventory{Source: "mariadb", Address: fmt.Sprintf("mariadb://%s/%s", net.JoinHostPort(d.Host, strconv.Itoa(d.Port)), d.Database), Notes: []string{}}
	optional := func(what, query string) []Object {
		out, err := rows(ctx, tx, query)
		if err != nil {
			inv.Notes = append(inv.Notes, fmt.Sprintf("%s could not be read: %s.", what, trimErr(err)))
			return nil
		}
		return out
	}
	byMonitor := func(list []Object) map[string][]Object {
		out := map[string][]Object{}
		for _, o := range list {
			out[o.Str("monitor_id")] = append(out[o.Str("monitor_id")], o)
		}
		return out
	}
	notifs := byMonitor(optional("Monitor notifications", "SELECT monitor_id,notification_id FROM monitor_notification"))
	tagRows := optional("Tags", "SELECT id,name,color FROM tag ORDER BY id")
	tagByID := map[string]Object{}
	for _, t := range tagRows {
		tagByID[t.ID()] = t
	}
	monitorTags := byMonitor(optional("Monitor tags", "SELECT monitor_id,tag_id,value FROM monitor_tag"))
	for _, m := range monitors {
		ids := map[string]bool{}
		for _, n := range notifs[m.ID()] {
			ids[n.Str("notification_id")] = true
		}
		m["notificationIDList"] = ids
		tags := []any{}
		for _, t := range monitorTags[m.ID()] {
			tag := tagByID[t.Str("tag_id")]
			tags = append(tags, map[string]any{"tag_id": t.Str("tag_id"), "name": tag.Str("name"), "color": tag.Str("color"), "value": t.Str("value")})
		}
		m["tags"] = tags
	}
	inv.Monitors = monitors
	for _, n := range optional("Notifications", "SELECT * FROM notification ORDER BY id") {
		inv.Notifications = append(inv.Notifications, notification(n))
	}
	inv.Tags = tagsFromMonitors(monitors, tagRows)
	inv.Proxies = optional("Proxies", "SELECT * FROM proxy ORDER BY id")
	inv.DockerHosts = optional("Docker hosts", "SELECT * FROM docker_host ORDER BY id")
	inv.RemoteBrowsers = optional("Remote browsers", "SELECT * FROM remote_browser ORDER BY id")
	if keys := optional("API keys", "SELECT id FROM api_key"); keys != nil {
		inv.APIKeys = len(keys)
	}
	windows := optional("Maintenance", "SELECT * FROM maintenance ORDER BY id")
	wm := optional("Maintenance monitors", "SELECT maintenance_id,monitor_id FROM monitor_maintenance")
	wp := optional("Maintenance status pages", "SELECT maintenance_id,status_page_id FROM maintenance_status_page")
	for _, w := range windows {
		mons, pages := []string{}, []string{}
		for _, x := range wm {
			if x.Str("maintenance_id") == w.ID() {
				mons = append(mons, x.Str("monitor_id"))
			}
		}
		for _, x := range wp {
			if x.Str("maintenance_id") == w.ID() {
				pages = append(pages, x.Str("status_page_id"))
			}
		}
		w["monitors"], w["statusPages"] = mons, pages
		inv.Maintenance = append(inv.Maintenance, w)
	}
	pages := optional("Status pages", "SELECT * FROM status_page ORDER BY id")
	cnames := optional("Status page domains", "SELECT status_page_id,domain FROM status_page_cname")
	groups := optional("Status page groups", "SELECT * FROM `group` ORDER BY weight,id")
	members := optional("Status page monitors", "SELECT * FROM monitor_group ORDER BY weight,id")
	incidents := optional("Incidents", "SELECT * FROM incident ORDER BY id")
	for _, p := range pages {
		page := StatusPage{Config: p, Domains: []string{}}
		for _, c := range cnames {
			if c.Str("status_page_id") == p.ID() {
				page.Domains = append(page.Domains, c.Str("domain"))
			}
		}
		for _, g := range groups {
			// Kuma shows only public groups (group.public = 1).
			if g.Str("status_page_id") != p.ID() || !g.BoolOr(true, "public") {
				continue
			}
			group := Group{Name: g.Str("name"), Monitors: []GroupMonitor{}}
			for _, mg := range members {
				if mg.Str("group_id") == g.ID() {
					group.Monitors = append(group.Monitors, GroupMonitor{ID: mg.Str("monitor_id"), SendURL: mg.Bool("send_url")})
				}
			}
			page.Groups = append(page.Groups, group)
		}
		// The pinned incident, as Kuma's status page shows it:
		// pin = 1 AND active = 1 (StatusPage.getStatusPageData).
		for _, in := range incidents {
			if in.Str("status_page_id") == p.ID() && in.Bool("pin") && in.BoolOr(true, "active") {
				page.Incident = in
			}
		}
		inv.StatusPages = append(inv.StatusPages, page)
	}
	inv.DockerHosts = dockerHostsFromMonitors(inv.Monitors, inv.DockerHosts)
	if d.HistoryDays > 0 {
		inv.HistoryDays = d.HistoryDays
		inv.Beats = map[string][]Beat{}
		since := time.Now().UTC().AddDate(0, 0, -d.HistoryDays)
		// The newest MaxBeats, read newest first so the limit keeps them.
		beats, err := rows(ctx, tx, "SELECT monitor_id,status,LEFT(msg,500) AS msg,time,ping,important FROM heartbeat WHERE time > ? ORDER BY time DESC LIMIT ?", since, MaxBeats+1)
		if err != nil {
			inv.Notes = append(inv.Notes, "The history could not be read: "+trimErr(err)+".")
		}
		if len(beats) > MaxBeats {
			beats = beats[:MaxBeats]
			inv.Notes = append(inv.Notes, fmt.Sprintf("The history has more than %d beats; only the newest %d are imported.", MaxBeats, MaxBeats))
		}
		for i := len(beats) - 1; i >= 0; i-- {
			if b, ok := beatFrom(beats[i]); ok {
				id := beats[i].Str("monitor_id")
				inv.Beats[id] = append(inv.Beats[id], b)
			}
		}
		capped := 0
		for id, list := range inv.Beats {
			var cut bool
			if inv.Beats[id], cut = newestBeats(list, MaxMonitorBeats); cut {
				capped++
			}
		}
		if capped > 0 {
			inv.Notes = append(inv.Notes, fmt.Sprintf("%d monitor(s) have more than %d beats; only the newest are imported.", capped, MaxMonitorBeats))
		}
	}
	return inv, nil
}
