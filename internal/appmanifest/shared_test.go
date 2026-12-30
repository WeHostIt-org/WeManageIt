package appmanifest

import (
	"slices"
	"strings"
	"testing"
)

// TestSharedDatabase (WMI-3781): an app is rendered with its own database
// as before, or without it for a shared server, and nothing of the database
// it does not use stays behind.
func TestSharedDatabase(t *testing.T) {
	apps, err := Official()
	if err != nil {
		t.Fatal(err)
	}
	with, serving := map[string]string{}, map[string]string{}
	for _, a := range apps {
		m := a.Manifest
		if m.Serves != nil {
			serving[m.Serves.Engine] = m.Serves.Service
		}
		if m.Database == nil {
			if m.External() != m {
				t.Errorf("%s has no database to leave out", m.ID)
			}
			continue
		}
		with[m.ID] = m.Database.Engine
		own, err := m.Render(m.sample())
		if err != nil || strings.Contains(own, "DB_HOST}") || !strings.Contains(own, m.Database.Name) {
			t.Fatalf("%s with its own database: %v\n%s", m.ID, err, own)
		}
		e := m.External()
		values := e.sample()
		values["DB_HOST"], values["DB_NAME"], values["DB_USER"] = "pg-db-1", "app_x", "app_x"
		s, err := e.Render(values)
		if err != nil {
			t.Fatal(err)
		}
		if s, err = e.Reach(s, "pg_default"); err != nil {
			t.Fatal(err)
		}
		in, err := e.Preview()
		if err != nil || slices.Contains(in.Services, "db") || slices.Contains(in.Volumes, "db") || len(e.Backup.Dumps) != 0 || e.variable("DB_ROOT_PASSWORD") != nil || e.variable(m.Database.Password) == nil {
			t.Errorf("%s still has its database: %+v %v", m.ID, in, err)
		}
		if strings.Contains(s, "service_healthy") || !strings.Contains(s, "pg-db-1") || !strings.Contains(s, "name: \"pg_default\"") || strings.Count(s, "- wmi-database") != len(e.clients()) {
			t.Errorf("%s with a shared server:\n%s", m.ID, s)
		}
		// The catalog's copy is not changed by it.
		if before, _ := m.Render(m.sample()); before != own {
			t.Errorf("%s was changed", m.ID)
		}
	}
	if len(with) != 5 || serving["postgres"] != "db" || serving["mariadb"] != "db" {
		t.Fatalf("apps %v, servers %v", with, serving)
	}
	for change, want := range map[string]string{
		"engine: postgres":      "is one of postgres, mariadb",
		"service: db, name":     "name the service that runs",
		"password: DB_PASSWORD": "name the secret variable",
		"clients: [cron]":       "no other service",
	} {
		raw, _ := official.ReadFile("official/apps/nextcloud/app.yaml")
		bad := map[string]string{"engine: postgres": "engine: oracle", "service: db, name": "service: nothing, name", "password: DB_PASSWORD": "password: ADMIN_USER", "clients: [cron]": "clients: [db]"}[change]
		if _, err := Parse([]byte(strings.Replace(string(raw), change, bad, 1))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
