// Package cli implements wmi, the WeManageIt command-line client. Remote
// commands use a bearer API key against the HTTP API; admin commands connect
// to Core's database directly for account recovery.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"
	"wemanageit/internal/version"

	"golang.org/x/term"
)

// CLI holds the process environment so tests can run commands in-process.
type CLI struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	// ReadSecret prompts without echo; nil when stdin is not a terminal.
	ReadSecret   func(prompt string) (string, error)
	HTTP         *http.Client
	PollInterval time.Duration
	// CheckTimeout bounds self-check; 30 seconds when zero.
	CheckTimeout time.Duration
	// tokened is set once HTTP carries WMI_PANGOLIN_TOKEN.
	tokened bool
}

// pangolinToken presents a Pangolin resource access token on every request,
// so the CLI reaches a WeManageIt that Pangolin protects. It uses Pangolin's
// token headers, leaving Authorization for WeManageIt's API key.
type pangolinToken struct {
	base      http.RoundTripper
	id, token string
}

func (p pangolinToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("P-Access-Token-Id", p.id)
	r.Header.Set("P-Access-Token", p.token)
	return p.base.RoundTrip(r)
}

// New returns a CLI bound to the current process.
func New() *CLI {
	c := &CLI{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv, PollInterval: time.Second}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		c.ReadSecret = func(prompt string) (string, error) {
			fmt.Fprint(os.Stderr, prompt)
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			return string(b), err
		}
	}
	return c
}

// usageError makes Run print the message and exit with status 2.
type usageError string

func (e usageError) Error() string { return string(e) }

// jobExit carries a finished execution's exit status without another message.
type jobExit int

func (e jobExit) Error() string { return fmt.Sprintf("exit %d", int(e)) }

const usage = `wmi — WeManageIt command-line client

Usage: wmi <command> [arguments]

Connection:
  login [--url URL]           Save the server URL and an API key (read without echo or from stdin)
  logout                      Forget the saved API key
  whoami                      Show the identity and effective role of the API key
  ci-token [--minutes N]      Trade a CI job's OIDC token (WMI_ID_TOKEN) for a short-lived key and print it
  version                     Print the client version

Resources:
  stacks list
  stacks deploy|start|stop|restart|down|validate <stack> [--services a,b] [--detach]
  actions list
  actions run <action> [--arg key=value]... [--args JSON|@file] [--detach]
  actions metadata <file> [--runtime R] [--workspace W] [--server S]
      write <file>.schema.json (inputs) and <file>.lock (pinned dependencies)
  actions push <file> [--name N] [--codebase DIR] [--message M] [--runtime R] [--workspace W] [--server S] [--image I]
      deploy a script with its metadata, lock and codebase
  apps list
  apps new <dir> [--framework react|svelte|vanilla] [--name N] [--path P] [--workspace W]
  apps dev <dir> [--port 5173]  Serve a local app with hot reload, backends and tables from Core
  apps push <dir> [--deploy]    Create or update the app, and deploy it
  apps pull <app> <dir>
  flows list
  flows run <flow> [--arg key=value]... [--args JSON|@file] [--detach]
  schedules|routes|triggers list
  procedures list
  procedures run <procedure> [--detach]
  jobs list [--state STATE]
  jobs show|wait|cancel <id>
  vars list
  vars set <name> [value] [--secret|--plain]   Value is prompted or read from stdin when omitted
  vars rm <name>
  backups list
  backups create [--detach]   Take a snapshot of Core's database on Core
  backups download <snapshot|latest> [--out FILE]
  backup-policies list | run <policy> [--detach]   Back servers up with their policies
  repositories list | snapshots <repository> [--limit N]
  repositories verify <repository> --server S [--mode metadata|sampled|full]
  repositories restore <repository> --server S --target DIR [--snapshot ID] [--path DIR]
  repositories keys <repository> --server S
  updates list [--past] | show <id>          Image update proposals
  updates apply <id> | close <id> | rollback <id>
  supply-chain search <name|package URL> | images
  supply-chain sbom <image@digest> <file> [--stack <id>] | vex <file>
  network search <address|MAC|name> | prefixes | reserve <prefix> --key <key> | release <key>
  network import <file> --format <format> | export [--kind <kind> --format csv]
  devices list | show <id> | refresh <id> | policies | assets [--expiring]
  devices code <name> [--personal] | patch-runs | stop-patch-run <id>
  repositories test-restore <repository> [--snapshot ID] [--server S] [--path P] [--detach]
                              Restore a snapshot to a temporary folder, check it and remove it
  recovery overview | plans    Recovery readiness and plans (read only)
  recovery runs [--plan ID] [--kind live|drill] [--active] | run <id>
  recovery drills [--plan ID]  Measured RTO and RPO of drills
  recovery report [--quarter 2026-Q4] [--format text|json|csv|pdf] [--out FILE]
  report <summary|vulnerabilities|sboms|backups|remediation> [--format md|csv|json] [--out FILE]
  report send <kind>          Send a vulnerability report to the Alerters

Start pages (see docs/START-PAGE.md):
  start list | show <page id> | export <page id>
  start import <file.yaml> [--shared]    Add a page from an exported file
  start check <page id>                  Say which addresses do not answer
  start link <page id> --name NAME [--days N] [--addresses]   Make a wall link
  start links <page id> | unlink <link id>

App catalogs (see docs/APP-CATALOG.md):
  catalog lint [dir] [--json]            Check every app of a catalog; needs no instance
  catalog index [dir] [--name N] [--serial N]  Write catalog.yaml
  catalog sign [dir] --key FILE          Write catalog.yaml.sig
  catalog keygen --out FILE              Make a signing key
  catalog import <format> <file> [compose-file]   Convert another format; prints the manifest
  catalog list | installed | show <id>
  catalog add <app.yaml> [--replace]     Add an app to this instance
  catalog sync <catalog id>              Read a catalog again

Your Quick Access (favourite pages; see docs/QUICK-ACCESS.md):
  quick-access list
  quick-access add <workspace/page> [--label L]   Such as observe/alert-rules
  quick-access remove <id|workspace/page>
  quick-access move <id|workspace/page> <position>   Position within its workspace, from 0

Welcome page, checklist and tours (see docs/ONBOARDING.md):
  onboarding status           Your checklist and the tours you took
  onboarding reset [--user ID | --everyone]   Start again: yours, or as an administrator others'

Workspace definitions (the same files as Git sync; see docs/DELIVERY.md):
  init [dir]                  Editor schemas, Deno types and an example Action
  lint [dir] [--env E] [--server [--workspace W]]
                              Check definition files (offline, or also against Core)
  sync pull [dir] [--workspace W] [--kinds K]
  sync push|diff [dir] [--workspace W] [--env E] [--prune] [--dry-run] [--message M]
                              variables.<env>.yaml overrides variables.yaml with --env
  versions list <kind> <name> [--workspace W]
  versions diff <version-id> [--against previous|current|ID]
  versions redeploy <version-id> [--message M]
  promote request --from W [--to W] [--item kind/name]... [--message M]
  promote list | show|approve|reject|apply|refresh <id> [--comment C]

Terminals (Ctrl+] detaches and leaves the session running):
  ssh <server> [--name NAME] [--shell PATH] [--new]
                              Open or reattach a host shell on an agent-managed server
  exec <environment> <container> [--shell PATH] [-- command...]
                              Run a command in a container, or open a shell there
  terminals list
  terminals attach|rm <terminal>
  connect <connection> [--name NAME] [--new]
                              Launch a Remote Access connection (docs/REMOTE-ACCESS.md)
  connections [--json]        Remote Access connections you may launch
  sessions [--live] [--json]  Remote Access sessions, live and ended
  remote end|share|unshare|files|forward|teleport ...
                              Remote Access: end sessions, shared typing, SFTP files,
                              port forwards, Teleport sessions (wmi remote for help)
  recordings [query] [--json] Session recordings you may watch
  recordings verify <recording> [--json]
                              Check a recording's hash chain against the audit trail
  recordings export <recording> [-o FILE]
                              Save a recording as asciicast v2 (audited)
  access requests [--all] [--json]
                              Your access requests and break-glass uses
  access request <connection> --reason TEXT [--minutes N]
                              Ask for time-boxed access (answered in Approvals)
  access break-glass <connection> --reason TEXT
                              Emergency access where a policy allows it (audited, alerts)
  access cancel <request>     Withdraw a request, or end its access early
  access policies [--json]    Access policies (administrators)

Infrastructure as code (docs/IAC.md; plans never apply):
  iac projects [--json]       Projects you may see, with their environments
  iac runs [--project ID] [--json]
  iac run <run> [--json]      A run's output and resource changes
  iac plan <environment> [--commit SHA] [--limit HOSTS] [--tags TAGS] [--wait]
  iac cancel <run>            Stop a run
  iac images [--json]         Runner images and their licences

Work (docs/WORK.md):
  work projects [--json]      Projects you may browse
  work issues [--project KEY] [--q TEXT] [--assignee me|none|ID] [--open] [--json]
  work issue <KEY> [--json]   One issue
  work create --project KEY --type NAME --summary TEXT
  work comment <KEY> --body TEXT [--public]
  work move <KEY> --status NAME|--transition ID [--resolution R]
  work transitions <KEY> [--json]
  work boards [--project KEY] [--json]
  work sprints <BOARD-ID> [--state future|active|closed] [--json]
  work rank <KEY> --before KEY|--after KEY
  work search <WQL> [--filter ID] [--limit N] [--json]
  work filters [--json]
  work notes <VERSION-ID> [--json]
  work mute|unmute <PROJECT>

Firewall (read-only):
  firewall status [--json]    Every Server's firewall state and freshness
  firewall blocks [address|range] [--source S] [--json]
                              Blocked addresses merged across sources
  firewall watch [--server NAME] [--interval 1-5]
                              Follow firewall events live until Ctrl+C
  firewall traffic [--server NAME] [--hours 1|24|168] [--json]
                              Traffic totals and top talkers
  firewall exposure [--server NAME] [--json]
                              Verified addresses and ports, declared against observed
  firewall findings [--server NAME] [--status S] [--json]
                              Exposure findings (active by default)

Cloud (reads, and the kill switch; see docs/CLOUD.md):
  cloud overview [--json]     Kill switch, connections with their rails, server counts
  cloud servers [--kind K] [--connection NAME] [--json]
                              Servers in the connected accounts
  cloud pools [--json]        Pools with their size, mode and state
  cloud activity [--json]     Creates, destroys, resizes, stops and starts
  cloud findings [--json]     Billed servers and resources that may not be needed
  cloud resources [--kind K] [--connection NAME] [--json]
                              Snapshots, volumes, addresses, firewalls, networks and keys
  cloud spend [--by GROUP] [--tag NAME] [--month YYYY-MM] [--json]
                              Estimated spend, the month's end, budgets and revenue
  cloud prices [--connection NAME] [--location L] [--json]
                              Sizes with their price, cheapest first
  cloud limits [--json]       How much of each account's limits is used
  cloud stop-all --reason TEXT
                              Turn the kill switch on (only a person turns it off)

AI (see docs/AI-EVALUATIONS.md and docs/AI-LOCAL-MODELS.md):
  ai evals [--json]           Assistant and helper evaluations with their last run
  ai evals run NAME|ID [--version N] [--hash H] [--json]
                              Run one as you and wait; exits 1 when a case fails;
                              --version and --hash refuse a changed evaluation
  ai evals runs NAME|ID [--json]
                              An evaluation's recent runs
  ai models [--json]          Local model servers: state, models, speed, provider
  ai models check NAME|ID [--json]
                              Check one now; exits 1 when it is down

Security analytics (read-only, see docs/SECURITY-ANALYTICS.md):
  security overview [--json]  Rule counts, hits in 24 hours and the latest hits
  security hits [--rule ID] [--severity S] [--server ID] [--status S] [--limit N] [--json]
                              Detection hits, newest first
  security hit ID [--json]    One hit with its group and samples
  security rules [--json]     Detection rules with their state and hits
  security cases [--status S] [--severity S] [--search TEXT] [--limit N] [--json]
                              Cases you can open (open ones by default)
  security case ID|NUMBER [--json]
                              One Case
  security coverage [--json]  ATT&CK techniques and the rules covering them
  security secrets [--status S] [--kind K] [--server ID] [--json]
                              Secret findings, masked (open ones by default)
  security hunt <PATH> [--format text|json|csv|html] [--out FILE] [--window 24h]
        [--detectors a,b|all] [--exclude ADDR,...] [--baseline-days N]
                              Behaviour detectors over log files on disk, offline
                              (Zeek, dnsmasq and Pi-hole, syslog, journal JSON,
                              CloudTrail JSON); works without Core
  security digest [--days 7|30] [--format json|md|csv]
                              The security digest (Markdown by default)
  security retention [--json] How long each kind of data is kept (administrators)

Secrets (read-only, metadata only, see docs/SECRETS.md):
  secrets list [--finding KIND|any] [--json]
                              Every secret, where it is kept and what needs attention
  secrets usage [NAME] [--server ID] [--json]
                              What uses each secret
  secrets rotations [NAME] [--json]
                              Past rotations and how they ended
  secrets access [NAME] [--json]
                              Who may use, bind, reveal or manage a secret, and where

Recent Changes (see docs/CHANGE-TIMELINE.md):
  changes list [--from T] [--to T] [--areas A] [--server ID] [--stack NAME] [--actor NAME] [--search WORDS] [--limit N]
                              What changed, newest first (the last 24 hours by default)
  changes related KIND:ID [--at T] [--minutes N] [--limit N]
                              Changes shortly before a problem, to it or near it
  changes announce TITLE [--minutes N] [--description TEXT] [--stack NAME]... [--server NAME]... [--tag TAG]...
                              Show a change under way on the Change Calendar; it only warns

Readiness (scorecards of the service catalog, see docs/READINESS.md):
  readiness list [--team ID|none] [--tier N] [--below] [--json]
                              Services with their score, level and what is missing
  readiness show SERVICE [--json]
                              One service's checks, with how to close its gaps
  readiness overview [--json] The fleet: average, top gaps and what slipped this week
  readiness export [--format csv|json] [--out FILE]
                              Every scorecard you may see
  readiness evaluate          Evaluate now instead of at the next interval

Deploy policies (see docs/DEPLOY-POLICIES.md):
  policy check FILE... [--type compose|swarm|kubernetes] [--server SERVER]
        [--name STACK] [--namespace NAMESPACE] [--env-file FILE]
               [--policy FILE|ID] [--fail-on block|approve|warn] [--json]
                              Check files before a deployment; exits 1 when a
                              policy would stop them. With a policy file, needs no Core
  policy list | violations | decisions [--json]
                              The policies, what runs and breaks them, and the
                              latest deployments they held or warned about

Journeys (see docs/JOURNEYS.md):
  journeys list [--json]      The journey monitors and their state
  journeys runs MONITOR [--failed] [--json]
                              A journey's runs, newest first
  journeys show MONITOR RUN [--json]
                              What each step of a run did
  journeys test FILE [--json] Run a journey from a file once, without saving
                              it; exits 1 when it fails

Errors (see docs/ERROR-TRACKING.md):
  errors projects [--json]    The applications whose errors you may see
  errors sourcemaps upload FOLDER --project NAME [--release VERSION] [--prefix PATH] [--dry-run]
                              Upload every source map in a build's folder

Service Level Objectives (read-only, see docs/OBSERVABILITY.md):
  slo list [--service ID] [--state healthy|low|exhausted|unknown] [--json]
                              SLOs with their target, result and error budget left
  slo show ID [--json]        One SLO with its burn rates
  slo breaches [--open] [--json]
                              When error budgets were spent, newest first
  slo report [--month YYYY-MM | --from DATE --to DATE] [--service ID] [--format json|csv|pdf] [--out FILE]
                              Results over a period (this month so far by default)

Change Calendar (see docs/CHANGE-CALENDAR.md):
  changes ical-token create [--kinds K] [--classes C] [--servers IDS] [--stacks IDS]
                              Make your iCal feed address (shown once; revokes the old one)
  changes ical-token show|revoke

Any API operation:
  ops [filter]                List operations available to API keys
  ops <operation>             Describe one operation
  call <operation> [path parameters...] [-d JSON|@file|-] [-q key=value]... [--wait]

Plugins (build and sign locally; install on Core):
  plugin init <dir> [--id ID] [--name NAME]   Start a plugin: plugin.json and a handler
  plugin check <dir>          Validate plugin.json and the handler files
  plugin pack <dir> [--out FILE]   Write a .wmip bundle and print its sha256
  plugin keygen [--out FILE]  Make a catalog signing key; prints the public key
  plugin index <dir> --key FILE [--name NAME] [--channel NAME] [--days N]
                              Write a signed index.json for the .wmip files in dir
  plugin list
  plugin tools [--json]       Read-only tools installed plugins offer
  plugin tool <plugin> <tool> [input=value ...] [--connection NAME]
  plugin install <file.wmip|id> [--yes] [--detach]   Shows the review; --yes installs
  plugin uninstall <id> --yes

Migration (writes Resource Sync TOML to review and apply; changes nothing):
  import komodo <file.toml>... [--map server=environment]... [--out FILE]
  import portainer --url URL [--ca FILE] [--map environment=environment]... [--out FILE]
                              Reads stacks with the token in WMI_PORTAINER_TOKEN

Instance configuration (YAML; see docs/CONFIGURATION.md):
  instance export [--out FILE]  Write the instance and worker configuration
  instance plan -f FILE [--prune] [--json]
                              Show what applying FILE would change
  instance apply -f FILE [--prune] [--yes]
                              Apply FILE (shows the plan; --yes applies it)
  operator [--namespace NS|*] [--interval 30s] [--resync 10m] [--once]
                              Apply WeManageIt custom resources in Kubernetes (see docs/OPERATOR.md)

Tenants (platform staff with Tenant administration; see docs/TENANTS.md):
  tenant list | show <tenant>
  tenant create <slug> --name NAME [--contact C] [--ref R] [--owner-invite] [--days N]
                              Prints the first owner's invitation link once
  tenant suspend <tenant> --reason R | resume <tenant>
  tenant members|invitations <tenant>
  tenant invite <tenant> --role ROLE [--note N] [--days N]
  tenant export <tenant> [--out FILE]
                              Archive and support access need a browser session

Administration (runs on Core with database access):
  admin reset-password <username> [--password-stdin] [--remove-mfa]
  admin promote <username>    Make a user an active super administrator
  admin self-check [--json]   Check this installation: Core, its key, database,
                              backups and clock. Changes nothing
  admin database backup [--dir DIR] [--keep N] [--out FILE|-]
  admin database restore <FILE> | --latest [--dir DIR] [--yes]
                              Replace every table; refuses while Core is running
  admin database copy --to URL [--yes]
                              Copy the database to another PostgreSQL database

List commands accept --json. Commands that queue an execution wait for it and
stream its output unless --detach is given; the exit status is 0 only when it
succeeds. Environment: WMI_URL, WMI_API_KEY, WMI_CA_FILE, WMI_CONFIG,
WMI_PORTAINER_TOKEN, WMI_PANGOLIN_TOKEN (a Pangolin access token, id.token,
when Pangolin protects WeManageIt); admin commands use DATABASE_URL or DATABASE_PASSWORD_FILE
and DATABASE_HOST, and DATA_DIR for the snapshot directory.
`

// Run executes one command and returns the process exit status.
func (c *CLI) Run(ctx context.Context, args []string) int {
	if c.Getenv == nil {
		c.Getenv = func(string) string { return "" }
	}
	if c.PollInterval == 0 {
		c.PollInterval = time.Second
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(c.Stdout, usage)
		return 0
	}
	var err error
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(c.Stdout, version.Version)
	case "login":
		err = c.login(ctx, args[1:])
	case "logout":
		err = c.logout(args[1:])
	case "ci-token":
		err = c.ciToken(ctx, args[1:])
	case "whoami":
		err = c.whoami(ctx, args[1:])
	case "ops":
		err = c.ops(args[1:])
	case "call":
		err = c.call(ctx, args[1:])
	case "stacks", "stack":
		err = c.stacks(ctx, args[1:])
	case "actions", "action":
		err = c.actions(ctx, args[1:])
	case "apps", "app":
		err = c.apps(ctx, args[1:])
	case "procedures", "procedure":
		err = c.procedures(ctx, args[1:])
	case "jobs", "job", "executions":
		err = c.jobs(ctx, args[1:])
	case "vars", "var", "variables":
		err = c.vars(ctx, args[1:])
	case "terminals", "terminal":
		err = c.terminals(ctx, args[1:])
	case "ssh":
		err = c.ssh(ctx, args[1:])
	case "connect":
		err = c.connect(ctx, args[1:])
	case "connections":
		err = c.connections(ctx, args[1:])
	case "access":
		err = c.access(ctx, args[1:])
	case "sessions":
		err = c.remoteSessions(ctx, args[1:])
	case "remote":
		err = c.remote(ctx, args[1:])
	case "recordings", "recording":
		err = c.recordings(ctx, args[1:])
	case "iac":
		err = c.iac(ctx, args[1:])
	case "work":
		err = c.work(ctx, args[1:])
	case "exec":
		err = c.exec(ctx, args[1:])
	case "report", "reports":
		err = c.reports(ctx, args[1:])
	case "firewall":
		err = c.firewall(ctx, args[1:])
	case "secrets":
		err = c.secrets(ctx, args[1:])
	case "security":
		err = c.security(ctx, args[1:])
	case "backups", "backup":
		err = c.backups(ctx, args[1:])
	case "recovery":
		err = c.recovery(ctx, args[1:])
	case "devices":
		err = c.devices(ctx, args[1:])
	case "network":
		err = c.network(ctx, args[1:])
	case "supply-chain":
		err = c.supplyChain(ctx, args[1:])
	case "updates":
		err = c.updates(ctx, args[1:])
	case "backup-policies", "backup-policy":
		err = c.policies(ctx, args[1:])
	case "repositories", "repository", "repos":
		err = c.repositories(ctx, args[1:])
	case "admin":
		err = c.admin(ctx, args[1:])
	case "import":
		err = c.importer(ctx, args[1:])
	case "flows", "flow", "schedules", "schedule", "routes", "route", "triggers", "trigger":
		kind := strings.TrimSuffix(args[0], "s") + "s"
		err = c.items(ctx, kind, args[1:])
	case "sync":
		err = c.sync(ctx, args[1:])
	case "lint":
		err = c.lint(ctx, args[1:])
	case "init":
		err = c.initDir(args[1:])
	case "versions", "version-history":
		err = c.versions(ctx, args[1:])
	case "plugin", "plugins":
		err = c.plugins(ctx, args[1:])
	case "promote", "promotions":
		err = c.promotions(ctx, args[1:])
	case "changes", "change":
		err = c.changes(ctx, args[1:])
	case "errors":
		err = c.errorTracking(ctx, args[1:])
	case "slo", "slos":
		err = c.slo(ctx, args[1:])
	case "readiness":
		err = c.readiness(ctx, args[1:])
	case "policy", "policies":
		err = c.deployPolicy(ctx, args[1:])
	case "journeys", "journey":
		err = c.journeys(ctx, args[1:])
	case "cloud":
		err = c.cloud(ctx, args[1:])
	case "instance":
		err = c.instance(ctx, args[1:])
	case "operator":
		err = c.operator(ctx, args[1:])
	case "start":
		err = c.startPages(ctx, args[1:])
	case "catalog":
		err = c.catalog(ctx, args[1:])
	case "quick-access", "qa":
		err = c.quickAccess(ctx, args[1:])
	case "onboarding":
		err = c.onboarding(ctx, args[1:])
	case "tenants", "tenant":
		err = c.tenants(ctx, args[1:])
	case "ai":
		err = c.ai(ctx, args[1:])
	default:
		err = usageError("unknown command " + args[0] + "; run wmi help")
	}
	var exit jobExit
	var bad usageError
	var detached detachedError
	switch {
	case err == nil, errors.As(err, &detached):
		return 0
	case errors.As(err, &exit):
		return int(exit)
	case errors.As(err, &bad):
		fmt.Fprintln(c.Stderr, "wmi:", err)
		return 2
	default:
		fmt.Fprintln(c.Stderr, "wmi:", err)
		return 1
	}
}

// parse accepts flags before, between and after positional arguments; what
// follows a -- is never a flag.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var positional []string
	args, plain := untilDashes(fs, args)
	for {
		if err := fs.Parse(args); err != nil {
			return nil, usageError(err.Error())
		}
		args = fs.Args()
		if len(args) == 0 {
			return append(positional, plain...), nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

// untilDashes splits args at the first -- that is not a flag's value.
func untilDashes(fs *flag.FlagSet, args []string) (before, after []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return args[:i], args[i+1:]
		}
		if len(a) < 2 || a[0] != '-' || strings.Contains(a, "=") {
			continue
		}
		f := fs.Lookup(strings.TrimPrefix(a[1:], "-"))
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
			i++
		}
	}
	return args, nil
}

// multi collects a repeated flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

type config struct {
	URL string `json:"url"`
	Key string `json:"key,omitempty"`
}

func (c *CLI) configPath() (string, error) {
	if p := c.Getenv("WMI_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "wemanageit", "cli.json"), nil
}

func (c *CLI) loadConfig() (config, error) {
	var cfg config
	path, err := c.configPath()
	if err != nil {
		return cfg, err
	}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return cfg, err
}

func (c *CLI) saveConfig(cfg config) error {
	path, err := c.configPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// target resolves the server and key: environment variables override the
// saved configuration.
func (c *CLI) target() (config, error) {
	cfg, err := c.loadConfig()
	if err != nil {
		return cfg, fmt.Errorf("read configuration: %w", err)
	}
	if v := c.Getenv("WMI_URL"); v != "" {
		cfg.URL = v
	}
	if v := c.Getenv("WMI_API_KEY"); v != "" {
		cfg.Key = v
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	if cfg.URL == "" || cfg.Key == "" {
		return cfg, errors.New("not signed in: run wmi login, or set WMI_URL and WMI_API_KEY")
	}
	return cfg, nil
}

func (c *CLI) client() (*http.Client, error) {
	if c.HTTP == nil {
		built, err := c.newClient()
		if err != nil {
			return nil, err
		}
		c.HTTP = built
	}
	if token := c.Getenv("WMI_PANGOLIN_TOKEN"); token != "" && !c.tokened {
		id, secret, found := strings.Cut(token, ".")
		if !found || id == "" || secret == "" || strings.ContainsAny(token, " \r\n") {
			return nil, errors.New("WMI_PANGOLIN_TOKEN must be a Pangolin resource access token, id.token")
		}
		base := c.HTTP.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		c.HTTP = &http.Client{Transport: pangolinToken{base, id, secret}, Timeout: c.HTTP.Timeout, Jar: c.HTTP.Jar, CheckRedirect: c.HTTP.CheckRedirect}
		c.tokened = true
	}
	return c.HTTP, nil
}

func (c *CLI) newClient() (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if file := c.Getenv("WMI_CA_FILE"); file != "" {
		pem, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		pool, _ := x509.SystemCertPool()
		if pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("WMI_CA_FILE contains no PEM certificates")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: 2 * time.Minute}, nil
}

// APIError is a non-success HTTP response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

// do calls the API and decodes a JSON response into out when it is not nil.
func (c *CLI) do(ctx context.Context, cfg config, method, path string, query url.Values, body any, out any) (int, error) {
	client, err := c.client()
	if err != nil {
		return 0, err
	}
	var reader io.Reader
	if body != nil {
		raw, ok := body.(json.RawMessage)
		if !ok {
			raw, _ = json.Marshal(body)
		}
		reader = bytes.NewReader(raw)
	}
	u := cfg.URL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "wmi-cli")
	if method != http.MethodGet {
		req.Header.Set("X-WMI-Request", "1")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return res.StatusCode, err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
			if e.Error == "" {
				e.Error = http.StatusText(res.StatusCode)
			}
		}
		return res.StatusCode, &APIError{Status: res.StatusCode, Message: e.Error}
	}
	if out != nil {
		if raw, ok := out.(*json.RawMessage); ok {
			*raw = data
		} else if err = json.Unmarshal(data, out); err != nil {
			return res.StatusCode, fmt.Errorf("unexpected response from %s: %w", path, err)
		}
	}
	return res.StatusCode, nil
}

// api resolves the saved target, then calls the API.
func (c *CLI) api(ctx context.Context, method, path string, body, out any) error {
	cfg, err := c.target()
	if err != nil {
		return err
	}
	_, err = c.do(ctx, cfg, method, path, nil, body, out)
	return err
}

func (c *CLI) login(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	server := fs.String("url", "", "server URL")
	rest, err := parse(fs, args)
	if err != nil || len(rest) > 0 {
		return usageError("usage: wmi login [--url URL]   (the API key is prompted or read from stdin)")
	}
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	if *server == "" {
		*server = c.Getenv("WMI_URL")
	}
	if *server == "" {
		*server = cfg.URL
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(*server), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return usageError("give the server address with --url, for example --url https://wmi.example.com")
	}
	key := c.Getenv("WMI_API_KEY")
	if key == "" && c.ReadSecret != nil {
		key, err = c.ReadSecret("API key (create one under Security → API keys): ")
	} else if key == "" {
		key, err = bufio.NewReader(c.Stdin).ReadString('\n')
		if errors.Is(err, io.EOF) {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "wmi_") {
		return errors.New("that is not a WeManageIt API key (they start with wmi_)")
	}
	next := config{URL: u.String(), Key: key}
	var me struct{ Username, Role string }
	if _, err = c.do(ctx, next, "GET", "/api/me", nil, nil, &me); err != nil {
		return fmt.Errorf("could not sign in to %s: %w", next.URL, err)
	}
	if err = c.saveConfig(next); err != nil {
		return err
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		fmt.Fprintln(c.Stderr, "Warning: this server uses plain HTTP, so the API key is sent unencrypted.")
	}
	path, _ := c.configPath()
	fmt.Fprintf(c.Stdout, "Signed in to %s as %s (%s). Saved to %s\n", next.URL, me.Username, me.Role, path)
	return nil
}

func loopback(host string) bool {
	return host == "localhost" || strings.HasPrefix(host, "127.") || host == "::1"
}

func (c *CLI) logout(args []string) error {
	if len(args) > 0 {
		return usageError("usage: wmi logout")
	}
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	cfg.Key = ""
	if err = c.saveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, "Removed the saved API key. Revoke it under Security → API keys if it is no longer needed.")
	return nil
}

func (c *CLI) whoami(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return usageError("usage: wmi whoami")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	var me struct{ Username, Role string }
	if _, err = c.do(ctx, cfg, "GET", "/api/me", nil, nil, &me); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s (%s) on %s\n", me.Username, me.Role, cfg.URL)
	return nil
}

func (c *CLI) table(header string, rows [][]string) {
	w := tabwriter.NewWriter(c.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, header)
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = termSafe(c)
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	w.Flush()
}

// termSafe keeps a table cell from steering the terminal: what servers,
// logs and attackers wrote (rule names, hosts, titles) loses control and
// bidirectional formatting characters, and tabs and line breaks become
// spaces so columns stay put.
func termSafe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0), r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			return -1
		}
		return r
	}, s)
}

func (c *CLI) printJSON(v any) error {
	if raw, ok := v.(json.RawMessage); ok {
		var buf bytes.Buffer
		if json.Indent(&buf, raw, "", "  ") == nil {
			buf.WriteByte('\n')
			_, err := c.Stdout.Write(buf.Bytes())
			return err
		}
		_, err := c.Stdout.Write(raw)
		return err
	}
	enc := json.NewEncoder(c.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// readValue returns data from an argument: literal JSON, @file or - for stdin.
func (c *CLI) readValue(v string) ([]byte, error) {
	switch {
	case v == "-":
		return io.ReadAll(c.Stdin)
	case strings.HasPrefix(v, "@"):
		return os.ReadFile(v[1:])
	}
	return []byte(v), nil
}
