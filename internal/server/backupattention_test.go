package server

import "testing"

// TestBackupAttentionExplained checks what the backup dashboard says about a
// failed policy: the error in plain words, and the newest snapshot that can
// still be restored. It needs no restic, unlike TestBackupDashboard.
func TestBackupAttentionExplained(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Auth.DB
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const policy = "11111111-1111-4111-8111-111111111111"
	exec(`INSERT INTO backup_policies(id,name,environment_id,definition,owner_id) SELECT $1::uuid,'nightly',$2::uuid,'{}',id FROM users WHERE username='inc-admin'`, policy, f.env)
	exec(`INSERT INTO backup_repositories(id,name,url,password) VALUES(gen_random_uuid(),'primary','/a','x'),(gen_random_uuid(),'second','/b','x')`)
	// The newer snapshot is in the second repository.
	exec(`INSERT INTO backup_snapshots(id,repository_key,repository_id,repository_name,snapshot,time,host,paths,tags,policy_id,provenance)
 SELECT gen_random_uuid(),name,id,name,name,now()-CASE name WHEN 'second' THEN interval '1 hour' ELSE interval '1 day' END,'h','[]','[]',$1::uuid,'policy' FROM backup_repositories`, policy)
	exec(`INSERT INTO backup_runs(id,policy_id,trigger,status,error) VALUES(gen_random_uuid(),$1::uuid,'manual','failed','repository is already locked by PID 7')`, policy)

	type explained struct{ Code, Summary, Fix string }
	recoverable := func() string {
		t.Helper()
		var d struct {
			Recent    []struct{ Explained *explained }
			Attention []struct {
				Status, Error string
				Explained     *explained
				Recoverable   *struct{ Repository string }
			}
		}
		f.decode(f.call(f.admin, "GET", "/api/backup-dashboard", nil, 200), &d)
		if len(d.Recent) != 1 || d.Recent[0].Explained == nil || len(d.Attention) != 1 {
			t.Fatalf("%+v", d)
		}
		a := d.Attention[0]
		if a.Status != "failed" || a.Error == "" || a.Explained == nil || a.Explained.Code != "repository-locked" || a.Explained.Fix == "" {
			t.Fatalf("%+v", a)
		}
		if a.Recoverable == nil {
			return ""
		}
		return a.Recoverable.Repository
	}
	if got := recoverable(); got != "second" {
		t.Fatal(got)
	}
	// A repository that failed its integrity check is not promised.
	exec(`UPDATE backup_repositories SET verify_status='damaged' WHERE name='second'`)
	if got := recoverable(); got != "primary" {
		t.Fatal(got)
	}
	exec(`UPDATE backup_repositories SET verify_status='damaged'`)
	if got := recoverable(); got != "" {
		t.Fatal(got)
	}
}
