package compliance

// Version 1: the catalog (frameworks, controls, checks, benchmarks),
// assignments, scans, results, findings, events and daily scores.
const schemaV1 = `CREATE TABLE compliance_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),settings jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
INSERT INTO compliance_settings(singleton) VALUES(true);
CREATE TABLE compliance_frameworks(id text PRIMARY KEY,name text NOT NULL,version text NOT NULL,origin text NOT NULL CHECK(origin IN ('builtin','custom')),
 description text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE compliance_controls(framework_id text NOT NULL REFERENCES compliance_frameworks(id) ON DELETE CASCADE,control text NOT NULL,title text NOT NULL,
 parent text NOT NULL DEFAULT '',sort integer NOT NULL DEFAULT 0,manual boolean NOT NULL DEFAULT false,PRIMARY KEY(framework_id,control));
CREATE TABLE compliance_checks(id text PRIMARY KEY,source text NOT NULL CHECK(source IN ('builtin','lynis','openscap','kube-bench','tls','policy','drift','plugin')),
 asset_kind text NOT NULL,title text NOT NULL,rationale text NOT NULL DEFAULT '',severity text NOT NULL CHECK(severity IN ('critical','high','medium','low','info')),
 definition jsonb NOT NULL DEFAULT '{}',fix jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,retired boolean NOT NULL DEFAULT false);
CREATE TABLE compliance_check_controls(check_id text NOT NULL REFERENCES compliance_checks(id) ON DELETE CASCADE,framework_id text NOT NULL,control text NOT NULL,
 strength text NOT NULL CHECK(strength IN ('direct','partial')),FOREIGN KEY(framework_id,control) REFERENCES compliance_controls ON DELETE CASCADE,
 PRIMARY KEY(check_id,framework_id,control));
CREATE TABLE compliance_benchmarks(id text PRIMARY KEY,name text NOT NULL,asset_kind text NOT NULL,origin text NOT NULL,source text NOT NULL DEFAULT 'builtin',
 checks text[] NOT NULL,params jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1);
CREATE TABLE compliance_assignments(id uuid PRIMARY KEY,benchmark_id text NOT NULL REFERENCES compliance_benchmarks(id),selector jsonb NOT NULL DEFAULT '{}',
 params jsonb NOT NULL DEFAULT '{}',schedule text NOT NULL DEFAULT 'daily',enabled boolean NOT NULL DEFAULT true,workspace_id uuid,last_run timestamptz,
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE compliance_scans(id uuid PRIMARY KEY,assignment_id uuid REFERENCES compliance_assignments(id) ON DELETE SET NULL,benchmark_id text NOT NULL,asset text NOT NULL,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,job_id uuid,source text NOT NULL,tool text NOT NULL DEFAULT '',tool_version text NOT NULL DEFAULT '',
 status text NOT NULL CHECK(status IN ('queued','running','done','failed','partial')),error text NOT NULL DEFAULT '',facts_digest text NOT NULL DEFAULT '',
 raw bytea,started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,passed integer NOT NULL DEFAULT 0,failed integer NOT NULL DEFAULT 0,other integer NOT NULL DEFAULT 0);
CREATE INDEX compliance_scans_asset ON compliance_scans(asset,started_at DESC);
CREATE TABLE compliance_results(scan_id uuid NOT NULL REFERENCES compliance_scans(id) ON DELETE CASCADE,check_id text NOT NULL,
 status text NOT NULL CHECK(status IN ('pass','fail','warn','na','error','manual')),evidence jsonb NOT NULL DEFAULT '{}',PRIMARY KEY(scan_id,check_id));
CREATE TABLE compliance_findings(id uuid PRIMARY KEY,check_id text NOT NULL,asset text NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,workspace_id uuid,
 source text NOT NULL,severity text NOT NULL,state text NOT NULL CHECK(state IN ('open','resolved','waived','muted')),title text NOT NULL,evidence jsonb NOT NULL DEFAULT '{}',
 key text NOT NULL DEFAULT '',first_seen timestamptz NOT NULL DEFAULT now(),last_seen timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz,
 waiver_id uuid,alert_key text NOT NULL DEFAULT '',last_scan uuid,UNIQUE(check_id,asset,key));
CREATE INDEX compliance_findings_open ON compliance_findings(state,severity) WHERE state='open';
CREATE INDEX compliance_findings_asset ON compliance_findings(asset);
CREATE INDEX compliance_findings_search ON compliance_findings USING gin(to_tsvector('simple',title||' '||check_id||' '||asset));
CREATE TABLE compliance_events(id bigserial PRIMARY KEY,finding_id uuid NOT NULL REFERENCES compliance_findings(id) ON DELETE CASCADE,at timestamptz NOT NULL DEFAULT now(),
 kind text NOT NULL,actor text NOT NULL DEFAULT '',detail jsonb NOT NULL DEFAULT '{}');
CREATE INDEX compliance_events_finding ON compliance_events(finding_id,id);
CREATE TABLE compliance_scores(day date NOT NULL,scope text NOT NULL,framework_id text NOT NULL DEFAULT '',passed integer NOT NULL,failed integer NOT NULL,
 waived integer NOT NULL,na integer NOT NULL,weighted_score real NOT NULL,raw_score real NOT NULL,PRIMARY KEY(day,scope,framework_id));
CREATE TABLE compliance_manual(framework_id text NOT NULL,control text NOT NULL,period text NOT NULL,evidence text NOT NULL,link text NOT NULL DEFAULT '',
 actor text NOT NULL,at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(framework_id,control,period));
CREATE TABLE compliance_facts(asset text PRIMARY KEY,environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,facts jsonb NOT NULL,
 collected_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE compliance_endpoints(id uuid PRIMARY KEY,host text NOT NULL,port integer NOT NULL,source text NOT NULL DEFAULT 'manual',vantage text NOT NULL DEFAULT '',
 internal boolean NOT NULL DEFAULT false,environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,created_by text NOT NULL DEFAULT '',UNIQUE(host,port));`

// Version 2: policies, admission decisions and waivers.
const schemaV2 = `CREATE TABLE compliance_policies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',workspace_id uuid,subjects text[] NOT NULL,
 selector jsonb NOT NULL DEFAULT '{}',expr text NOT NULL,message text NOT NULL DEFAULT '',params jsonb NOT NULL DEFAULT '{}',severity text NOT NULL,
 admission text NOT NULL DEFAULT 'audit' CHECK(admission IN ('off','audit','warn','approve','enforce')),continuous boolean NOT NULL DEFAULT true,enabled boolean NOT NULL DEFAULT true,
 origin text NOT NULL DEFAULT 'custom',template text NOT NULL DEFAULT '',approval jsonb NOT NULL DEFAULT '{}',controls jsonb NOT NULL DEFAULT '[]',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE compliance_policy_versions(policy_id uuid NOT NULL REFERENCES compliance_policies(id) ON DELETE CASCADE,version integer NOT NULL,body jsonb NOT NULL,
 at timestamptz NOT NULL DEFAULT now(),actor text NOT NULL,PRIMARY KEY(policy_id,version));
CREATE TABLE compliance_admissions(id uuid PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),hook text NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 subject text NOT NULL,subject_digest text NOT NULL,job_id uuid,actor text NOT NULL,
 outcome text NOT NULL CHECK(outcome IN ('passed','warned','approval','approved','blocked')),breaches jsonb NOT NULL DEFAULT '[]',waivers uuid[] NOT NULL DEFAULT '{}',
 approval_id uuid,approved_until timestamptz);
CREATE INDEX compliance_admissions_at ON compliance_admissions(at DESC);
CREATE INDEX compliance_admissions_digest ON compliance_admissions(subject_digest,environment_id);
CREATE TABLE compliance_waivers(id uuid PRIMARY KEY,scope jsonb NOT NULL,reason text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('accept','compensating','false-positive','admission')),severity text NOT NULL DEFAULT 'medium',owner_id uuid NOT NULL,
 expires_at timestamptz NOT NULL,status text NOT NULL CHECK(status IN ('pending','active','expired','revoked','rejected')),approval_id uuid,
 admission_id uuid REFERENCES compliance_admissions(id) ON DELETE SET NULL,renews uuid,workspace_id uuid,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),
 decided_by text NOT NULL DEFAULT '',decided_at timestamptz,reminded_at timestamptz);`

// Version 3: drift and host baselines.
const schemaV3 = `CREATE TABLE compliance_baselines(id uuid PRIMARY KEY,name text NOT NULL,selector jsonb NOT NULL,snapshot jsonb NOT NULL,allow jsonb NOT NULL DEFAULT '{}',
 source_environment uuid,status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved')),created_by text NOT NULL DEFAULT '',
 approved_by text NOT NULL DEFAULT '',approved_at timestamptz,version integer NOT NULL DEFAULT 1);
CREATE TABLE compliance_drift(id uuid PRIMARY KEY,detector text NOT NULL,asset text NOT NULL,key text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('changed','missing','extra','ahead','behind')),environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 desired text NOT NULL DEFAULT '',actual text NOT NULL DEFAULT '',diff text NOT NULL DEFAULT '',first_seen timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz,UNIQUE(detector,asset,key));
CREATE INDEX compliance_drift_search ON compliance_drift USING gin(to_tsvector('simple',asset||' '||key));`

// Version 4: remediation plans and generated reports.
const schemaV4 = `CREATE TABLE compliance_plans(id uuid PRIMARY KEY,name text NOT NULL,
 status text NOT NULL CHECK(status IN ('draft','pending','approved','rejected','stale','running','done','failed')),findings uuid[] NOT NULL,steps jsonb NOT NULL,
 inputs text NOT NULL,dry_run jsonb,dry_run_at timestamptz,approval_id uuid,job_id uuid,result jsonb,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),
 workspace_id uuid);
CREATE TABLE compliance_reports(id uuid PRIMARY KEY,kind text NOT NULL,format text NOT NULL CHECK(format IN ('pdf','csv','json')),params jsonb NOT NULL,sha256 text NOT NULL,
 size integer NOT NULL,actor text NOT NULL,at timestamptz NOT NULL DEFAULT now(),schedule_id uuid);`

// schemaV5 keeps each Git Stack's last drift check: the commits compared,
// the directory read and how far behind its branch it is.
const schemaV5 = `CREATE TABLE compliance_stack_checks(stack_id text PRIMARY KEY,checked_at timestamptz NOT NULL DEFAULT now(),head text NOT NULL DEFAULT '',
 deployed text NOT NULL DEFAULT '',pinned text NOT NULL DEFAULT '',compared text NOT NULL DEFAULT '',disk_commit text NOT NULL DEFAULT '',disk_source text NOT NULL DEFAULT '',
 directory text NOT NULL DEFAULT '',behind integer NOT NULL DEFAULT 0,behind_unknown boolean NOT NULL DEFAULT false,files_checked integer NOT NULL DEFAULT 0,
 note text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '');`

// schemaV6 marks evidence another module recorded (its source), so that
// module finds its own evidence by the mark and never by the text.
const schemaV6 = `ALTER TABLE compliance_manual ADD COLUMN source text NOT NULL DEFAULT '';`

// schemaV7 holds deploy policies (deploy.go) and lets an administrator's
// override of a held deployment be recorded.
const schemaV7 = `CREATE TABLE compliance_deploy_policies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',rules jsonb NOT NULL,scope jsonb NOT NULL DEFAULT '{}',
 enabled boolean NOT NULL DEFAULT true,pack text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
ALTER TABLE compliance_admissions DROP CONSTRAINT IF EXISTS compliance_admissions_outcome_check;
ALTER TABLE compliance_admissions ADD CONSTRAINT compliance_admissions_outcome_check CHECK(outcome IN ('passed','warned','approval','approved','blocked','overridden'));
ALTER TABLE compliance_admissions ADD COLUMN reason text NOT NULL DEFAULT '';`
