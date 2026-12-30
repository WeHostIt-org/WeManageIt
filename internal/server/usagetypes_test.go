package server

import (
	"bytes"
	"encoding/json"
	"testing"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// CPU, memory and disk usage were one alert type, server_usage. An
// installation that upgrades keeps getting all three wherever it had chosen
// that one, and from then on may choose each on its own.
func TestUsageAlertTypesSplit(t *testing.T) {
	f := newBackupFixture(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var user string
	if err := f.db.QueryRow(f.ctx, `SELECT id::text FROM users LIMIT 1`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	id := platform.ID()
	exec(`INSERT INTO alerters(id,name,kind,destination,types) VALUES($1,'Old','webhook','x','{server_usage,backup_run}')`, id)
	exec(`INSERT INTO user_notification_settings(user_id,min_level,types) VALUES($1,'info','{server_usage}')`, user)
	exec(`INSERT INTO alerts(key,type,level,title) VALUES('usage:a:cpu','server_usage','warning','CPU'),('usage:a:memory','server_usage','warning','Memory'),('usage:a:disk','server_usage','warning','Disk')`)
	exec(`INSERT INTO notify_routes(id,name,match) VALUES($1,'Old','{"types":["alert.server_usage","alert.backup_run"]}'),(gen_random_uuid(),'Every type','{}')`, id)
	exec(`INSERT INTO notify_subscribers(id,kind,name) VALUES($1,'external','Old')`, id)
	exec(`INSERT INTO notify_preferences(subscriber_id,event_type,min_level) VALUES($1,'alert.server_usage','critical')`, id)
	exec(`INSERT INTO notify_templates(id,event_type,format,body) VALUES($1,'alert.server_usage','text','mine')`, id)
	exec(`INSERT INTO notify_event_types(key,label,origin) VALUES('alert.server_usage','Server Resource Usage','core')`)
	exec(`INSERT INTO notify_events(type,source_id,severity,action,title,dedup_key) SELECT 'alert.server_usage',id,'warning','open','Old event','alert:usage:a:memory' FROM notify_sources WHERE slug='wemanageit'`)
	exec(`INSERT INTO incident_rules(id,name,position,source,conditions,action) VALUES($1,'Old',9,'alert','{"types":["server_usage"],"minLevel":"warning"}','incident')`, id)
	exec(`INSERT INTO asset_runbooks(id,asset_id,position,title,kind,alert_types) VALUES($1,$1,1,'Old','wiki','{server_usage}')`, id)
	exec(`INSERT INTO runbooks(id,workspace_id,name,owner_id) VALUES($1,$1,'Old',$2)`, id, user)
	exec(`INSERT INTO runbook_links(runbook_id,kind,ref) VALUES($1,'alert-type','server_usage'),($1,'tag','server_usage')`, id)
	exec(`INSERT INTO work_projects(id,key,name,template,alert_intake) VALUES($1,'OLD','Old','tasks','{"enabled":true,"types":["server_usage"]}')`, id)
	exec(`DELETE FROM module_migrations WHERE (module,version) IN (('alerts',12),('notify',8),('runbooks',3),('work',62)) OR module='incidents' AND version=(SELECT max(version) FROM module_migrations WHERE module='incidents')`)

	vault, _ := platform.NewVault(bytes.Repeat([]byte{41}, 32))
	upgraded, err := New(f.db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	upgraded.Close()

	all := `server_usage_cpu,server_usage_memory,server_usage_disk`
	events := `alert.server_usage_cpu,alert.server_usage_memory,alert.server_usage_disk`
	for _, c := range []struct{ what, sql, want string }{
		{"channel", `SELECT array_to_string(types,',') FROM alerters WHERE name='Old'`, "backup_run," + all},
		{"inbox settings", `SELECT array_to_string(types,',') FROM user_notification_settings`, all},
		{"alerts", `SELECT string_agg(type,',' ORDER BY id) FROM alerts WHERE key LIKE 'usage:a:%'`, all},
		{"route", `SELECT string_agg(x,',') FROM notify_routes,jsonb_array_elements_text(match->'types') x WHERE name='Old'`, events + ",alert.backup_run"},
		{"route for every type", `SELECT match::text FROM notify_routes WHERE name='Every type'`, "{}"},
		{"preferences", `SELECT string_agg(event_type||' '||min_level,',' ORDER BY event_type) FROM notify_preferences WHERE event_type LIKE 'alert.server_usage%'`, "alert.server_usage_cpu critical,alert.server_usage_disk critical,alert.server_usage_memory critical"},
		{"templates", `SELECT string_agg(event_type||' '||body,',' ORDER BY event_type) FROM notify_templates WHERE event_type LIKE 'alert.server_usage%'`, "alert.server_usage_cpu mine,alert.server_usage_disk mine,alert.server_usage_memory mine"},
		{"event types", `SELECT string_agg(label,',' ORDER BY key) FROM notify_event_types WHERE key LIKE 'alert.server_usage%'`, "Server CPU Usage,Server Disk Usage,Server Memory Usage"},
		{"event", `SELECT type FROM notify_events WHERE title='Old event'`, "alert.server_usage_memory"},
		{"incident rule", `SELECT string_agg(x,',')||' '||min(conditions->>'minLevel') FROM incident_rules,jsonb_array_elements_text(conditions->'types') x WHERE name='Old'`, all + " warning"},
		{"asset runbook", `SELECT array_to_string(alert_types,',') FROM asset_runbooks`, all},
		{"runbook links", `SELECT string_agg(kind||' '||ref,',' ORDER BY kind,ref) FROM runbook_links`, "alert-type server_usage_cpu,alert-type server_usage_disk,alert-type server_usage_memory,tag server_usage"},
		{"work intake", `SELECT string_agg(x,',') FROM work_projects,jsonb_array_elements_text(alert_intake->'types') x WHERE key='OLD'`, all},
	} {
		var got string
		if err := f.db.QueryRow(f.ctx, c.sql).Scan(&got); err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.what, got, err, c.want)
		}
	}

	exec(`DELETE FROM alerters WHERE name='Old'`)

	// A script that still sends the old type selects all three, and a Channel
	// may take disk alerts alone.
	save := func(types ...string) (id string) {
		t.Helper()
		var out alerts.Alerter
		b := f.call("POST", "/api/alerters", map[string]any{"name": "New " + types[0], "kind": "webhook", "enabled": true, "minLevel": "warning", "types": types,
			"destination": map[string]any{"url": "https://hooks.example.com/x"}}, 200)
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	old, disk := save("server_usage"), save("server_usage_disk")
	env := platform.ID()
	exec(`INSERT INTO environments(id,name,endpoint) VALUES($1,'split','unix:///nowhere')`, env)
	for _, r := range []string{"cpu", "memory", "disk"} {
		f.app.Alerts.UsageChange(f.ctx, env, r, "critical", 95, 90)
	}
	sent := func(alerter string) string {
		t.Helper()
		var got string
		if err := f.db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(a.type,',' ORDER BY a.id),'') FROM alert_deliveries d JOIN alerts a ON a.id=d.alert_id WHERE d.alerter_id=$1`, alerter).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := sent(old); got != all {
		t.Errorf("old type delivers %q", got)
	}
	if got := sent(disk); got != "server_usage_disk" {
		t.Errorf("disk only delivers %q", got)
	}
}
