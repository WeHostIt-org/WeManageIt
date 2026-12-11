package live

// channelPrefix starts the NOTIFY channel; the schema follows, so
// installations sharing a database (and tests) do not hear each other.
const channelPrefix = "wmi_live:"

// schema holds the trigger functions. Row triggers send the row's
// tenant_id (when it is not the platform's) as the event's tenant;
// statement triggers have no row and send none, so their events reach the
// platform's streams only.
//
// schema holds the trigger functions. wmi_live_row publishes an API path
// per pair of arguments: a prefix and the column whose value ends it.
// wmi_live_table publishes its arguments as they are, once per statement,
// for tables whose rows change in bulk. wmi_live_job publishes an
// execution's state changes, never its output.
const schema = `
CREATE OR REPLACE FUNCTION wmi_live_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE r jsonb := to_jsonb(CASE WHEN TG_OP='DELETE' THEN OLD ELSE NEW END); i int := 0;
BEGIN
 WHILE i+1 < TG_NARGS LOOP
  IF r->>TG_ARGV[i+1] IS NOT NULL THEN
   PERFORM pg_notify('` + channelPrefix + `'||current_schema(), json_strip_nulls(json_build_object('k','api','i',TG_ARGV[i]||(r->>TG_ARGV[i+1]),'t',NULLIF((r->>'tenant_id')::bigint,1)))::text);
  END IF;
  i := i+2;
 END LOOP;
 RETURN NULL;
END $$;
CREATE OR REPLACE FUNCTION wmi_live_table() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 FOR i IN 0..TG_NARGS-1 LOOP
  PERFORM pg_notify('` + channelPrefix + `'||current_schema(), json_build_object('k','api','i',TG_ARGV[i])::text);
 END LOOP;
 RETURN NULL;
END $$;
CREATE OR REPLACE FUNCTION wmi_live_job() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.state IS DISTINCT FROM OLD.state THEN
  PERFORM pg_notify('` + channelPrefix + `'||current_schema(), json_strip_nulls(json_build_object('k','job','i',NEW.id,'r',left(NEW.resource,300),'a',NEW.actor_id,'t',NULLIF((to_jsonb(NEW)->>'tenant_id')::bigint,1)))::text);
 END IF;
 RETURN NULL;
END $$;
`

// Core snapshots leave these functions and triggers out, since they are
// installed on every start: add new ones to recreated in internal/backup.
//
// tracked are the tables background work writes, with the API paths that
// show them. Writes through the API are published by Watch as well.
var tracked = []struct{ table, trigger string }{
	{"jobs", `CREATE TRIGGER jobs_live AFTER INSERT OR UPDATE OF state ON jobs FOR EACH ROW EXECUTE FUNCTION wmi_live_job()`},
	{"vuln_plans", `CREATE TRIGGER vuln_plans_live AFTER INSERT OR UPDATE OR DELETE ON vuln_plans FOR EACH ROW EXECUTE FUNCTION wmi_live_row('/vulnerabilities/plans/','id')`},
	{"vuln_runs", `CREATE TRIGGER vuln_runs_live AFTER INSERT OR UPDATE OR DELETE ON vuln_runs FOR EACH ROW EXECUTE FUNCTION wmi_live_row('/vulnerabilities/runs/','id','/vulnerabilities/plans/','plan_id')`},
	{"vuln_findings", `CREATE TRIGGER vuln_findings_live AFTER INSERT OR UPDATE OR DELETE ON vuln_findings FOR EACH STATEMENT EXECUTE FUNCTION wmi_live_table('/vulnerabilities/findings')`},
	// Each scan rewrites a server's links: its software tab refreshes.
	{"vuln_links", `CREATE TRIGGER vuln_links_live AFTER INSERT OR DELETE ON vuln_links FOR EACH ROW EXECUTE FUNCTION wmi_live_row('/vulnerabilities/software/servers/','environment_id')`},
}
