# Command-line client (`wmi`)

`wmi` manages WeManageIt from a terminal or a CI job. Remote commands use a role-limited API key over the [HTTP API](API-INTEGRATION.md). Admin commands run where Core runs and connect to its database to recover access. Source product names identify requirements; `wmi` is the WeManageIt equivalent of Komodo's `km`, not a compatible replacement.

## Install

- **Docker installation:** the Core image includes `wmi` at `/usr/local/bin/wmi`, for example `docker compose exec app wmi admin promote alice`.
- **Other machines:** CI publishes static `wmi` binaries for Linux, macOS and Windows (amd64 and arm64) with `SHA256SUMS`. You can also build one with `go build -o wmi ./cmd/wmi`.

Use a `wmi` built from the same release as Core: the operation list is compiled in.

## Sign in

Create a key under **Security & Access → Security → API Keys**. Choose the lowest role the work needs (`viewer`, `operator` or `admin`) and an expiry. Then:

```sh
wmi login --url https://wmi.example.com    # prompts for the key without echo
echo "$WMI_KEY" | wmi login --url https://wmi.example.com
wmi whoami                                  # cli-bot (operator) on https://wmi.example.com
wmi logout                                  # forgets the key; revoke it in the browser as well
wmi version                                 # the client's version
```

The server and key are saved to `wemanageit/cli.json` in the user configuration directory (`~/.config` on Linux, `%AppData%` on Windows), readable only by the owner. Settings from the environment take precedence:

| Variable | Purpose |
|---|---|
| `WMI_URL`, `WMI_API_KEY` | Server and key, for CI without a saved configuration |
| `WMI_CA_FILE` | PEM bundle to trust for a private certificate authority |
| `WMI_PANGOLIN_TOKEN` | A Pangolin resource access token (`id.token`) when [Pangolin protects WeManageIt](PANGOLIN.md#running-wemanageit-behind-pangolin); sent as `P-Access-Token-Id` and `P-Access-Token` on every request, including terminals |
| `WMI_CONFIG` | Path of the configuration file |

Keys keep their limits: a key's role cannot exceed its owner's current role, the owner's [per-resource permissions](PERMISSIONS.md) apply to it, and account-security, user and authentication-provider routes need a browser session. `wmi login` warns when it is given a plain-HTTP address other than localhost.

## Everyday commands

```sh
wmi stacks list
wmi stacks deploy web                       # also start, stop, restart, down, validate
wmi stacks deploy web --services api,worker
wmi actions list
wmi actions run cleanup --arg target=staging --args '{"dryRun": false}'
wmi procedures run "Nightly release"
wmi flows list                              # also schedules, routes and triggers list
wmi flows run "Dev/nightly report" --arg day=monday
wmi actions run "Platform Operations/cleanup"  # workspace/name when a name is in several workspaces
wmi actions metadata report.py --server web1   # writes report.py.schema.json and report.py.lock
wmi actions push report.py --server web1 --codebase ./lib --message "Add totals"
wmi jobs list --state running
wmi jobs show <id>
wmi jobs wait <id>
wmi jobs cancel <id>
wmi vars list
wmi vars set REGION eu-west
wmi vars set DB_PASSWORD --secret < password.txt   # or type it at the prompt
wmi vars rm REGION
wmi backups create                          # snapshot Core's database on Core
wmi backups list
wmi backups download latest --out wmi.sql.gz
```

Backup policies and repositories (see [Backup administration](BACKUP-ADMINISTRATION.md#day-to-day-operations)):

```sh
wmi backup-policies list
wmi backup-policies run nightly                     # waits and prints the output
wmi repositories list
wmi repositories snapshots offsite --limit 50
wmi repositories verify offsite --server storage-01 --mode full
wmi repositories restore offsite --server storage-01 --target /restore --path /srv/app
wmi repositories keys offsite --server storage-01
```

### Update proposals

Newer image versions waiting for review (see [Update proposals](UPDATE-PROPOSALS.md)). `apply` merges a request, or queues
the update of a Stack or container; `rollback` proposes a revert, or puts the previous version back.

```sh
wmi updates list                                    # --past for applied, closed and failed ones
wmi updates show 3f6c…
wmi updates apply 3f6c…
wmi updates close 3f6c…                             # these versions are not proposed again
wmi updates rollback 3f6c…
```

### Network inventory

Prefixes, addresses and reservations (see [Network Inventory](NETWORK-INVENTORY.md)).

```bash
wmi network search 192.0.2.17                       # or a MAC address or a name
wmi network prefixes                                # how full each is, and its next free address
wmi network reserve 192.0.2.0/24 --key web-7        # the same key gives the same address
wmi network release web-7
wmi network import plan.csv --format csv --kind prefixes --preview
wmi network export > network.json
```

### Devices

Servers and workstations with an agent (see [Devices](DEVICES.md)).

```bash
wmi devices list
wmi devices show 3f6c…                              # inventory, policies and what the agent can do
wmi devices refresh 3f6c…                           # read it now, or when it connects
wmi devices policies
wmi devices assets --expiring                       # warranties that end soon or have ended
wmi devices code laptop-07 --updates --assist       # prints an install command that works once
wmi devices patch-runs
wmi devices stop-patch-run 3f6c…
```

### Supply chain

Components, image signatures and VEX statements (see [Supply Chain](SUPPLY-CHAIN.md)). `sbom` is made for build pipelines and needs an operator's API key; `-` reads standard input.

```sh
wmi supply-chain search openssl                     # or pkg:npm/lodash@4.17.21
wmi supply-chain images                             # who signed what runs, and what it is built on
wmi supply-chain sbom registry.example.com/team/web@sha256:… sbom.json --stack 7c1e…
wmi supply-chain vex vendor.openvex.json            # administrators
```

### Recovery

Recovery readiness, plans, runs, drills and the quarterly report (see [Recovery](RECOVERY.md#quarterly-report)). These
commands only read: runs and drills are started, approved and decided in the app. `--json` prints what the API answers.

```sh
wmi recovery overview                               # readiness score and services by protection
wmi recovery plans
wmi recovery runs --kind drill --active             # also --plan ID
wmi recovery run 3f6c…                              # one run's steps and what to do next
wmi recovery drills --plan 3f6c…                    # measured RTO and RPO of drills
wmi recovery report --quarter 2026-Q4               # summary, trend and gaps
wmi recovery report --format pdf --out q4.pdf       # also csv or json
```

[App catalogs](APP-CATALOG.md#making-a-catalog): `lint`, `index`, `sign`, `keygen` and `import` work on files and need no instance.

```sh
wmi catalog lint                          # check every app of the catalog in this directory
wmi catalog index --name "Our Apps"       # write catalog.yaml, with a new serial when an app changed
wmi catalog sign --key signing.key        # write catalog.yaml.sig
wmi catalog import casaos docker-compose.yml > app.yaml
wmi catalog list                          # apps of this instance; also installed, show, add, sync
```

[Start pages](START-PAGE.md):

```sh
wmi start list                            # the pages you may open
wmi start show 3f6c...                    # its tiles with their states
wmi start export 3f6c... > team.yaml      # and start import team.yaml --shared
wmi start check 3f6c...                   # fails when an address does not answer
wmi start link 3f6c... --name "Lobby" --days 30
wmi start links 3f6c...                   # and start unlink <link id>
```

Your [Quick Access](QUICK-ACCESS.md#command-line) favourites (`wmi qa` for short):

```sh
wmi quick-access list
wmi quick-access add observe/alert-rules --label "Rules"   # workspace/page
wmi quick-access move observe/alert-rules 0                # position within its workspace
wmi quick-access remove observe/alert-rules                # or the entry's id
wmi quick-access defaults list                             # administrators: default favourites
wmi quick-access defaults add incidents/on-call --group <group-id>
```

Your [setup checklist and tours](ONBOARDING.md#command-line):

```sh
wmi onboarding status
wmi onboarding reset                                      # yours; --user <user-id> or --everyone as an administrator
```

Tenants ([Tenants](TENANTS.md); an API key of someone with the Tenant administration right):

```sh
wmi tenant list
wmi tenant create acme --name "Acme Ltd" --owner-invite   # prints the first owner's invitation link once
wmi tenant suspend acme --reason "Invoice overdue"         # read-only for its members; servers keep running
wmi tenant resume acme
wmi tenant invite acme --role admin --days 3
wmi tenant export acme --out acme.json
wmi tenant usage acme                                     # its plan, use and limits
wmi tenant plans
```

Archive and support access need a browser session with a fresh sign-in, so they are on the Tenants page only.

Reports:

```sh
wmi report summary --format md             # also vulnerabilities, sboms, backups, remediation
wmi report vulnerabilities --format csv --out findings.csv
wmi report send summary                     # to the Alerters (administrators)
```

Secrets (read-only, never a value; see [Secrets](SECRETS.md)):

```sh
wmi secrets list --finding any             # secrets that need attention
wmi secrets usage DB_PASSWORD              # what uses a secret, and what needs a redeploy
wmi secrets rotations                      # past rotations and how they ended
wmi secrets access DB_PASSWORD             # who else may use, bind, reveal or manage it
wmi secrets exposures                      # places a value was found in that should not have it
wmi secrets files                          # config file trees
wmi secrets commits                        # what looks like a secret in the commits of repositories
wmi secrets deliveries                     # what each Server has of them
```

Revealing and rotating a secret need a recent sign-in in a browser, so they are on the Secrets page only.

Firewalls (read-only; see [Firewall](FIREWALL.md#command-line)):

```sh
wmi firewall status                         # each Server's firewall state and when it was read
wmi firewall blocks 203.0.113.0/24          # blocked addresses in a range, across sources
wmi firewall watch --server web-1 --interval 2   # new firewall events, live, until Ctrl+C
wmi firewall traffic --server web-1 --hours 24  # traffic totals and top talkers
wmi firewall exposure --server web-1        # verified addresses and ports, declared against observed
wmi firewall findings --status open         # exposure findings
wmi firewall rulesets                       # rule sets, their Servers and drift
wmi firewall changes --server web-1         # recent rule changes and their outcome
wmi firewall feeds                          # threat intel feeds and their state
wmi firewall responses --rule "SSH Brute Force"  # active response rules and recent responses
wmi cloud overview                          # kill switch, connections with their rails, server counts
wmi cloud servers --connection Main --kind unmanaged   # servers in the connected accounts
wmi cloud pools                             # pools with their size, mode and state
wmi cloud activity                          # creates, destroys, resizes, stops and starts
wmi cloud findings                          # billed servers and resources that may not be needed
wmi cloud resources --kind volume           # snapshots, volumes, addresses, firewalls, networks and keys
wmi cloud spend --by customer               # estimated spend, the month's end, budgets and revenue
wmi cloud prices --location nbg1            # sizes with their price, cheapest first
wmi cloud limits                            # how much of each account's limits is used
wmi cloud stop-all --reason "Runaway pool"  # turn the kill switch on
wmi firewall ids --hours 24                  # intrusion detection: sensors, alert counts and top signatures
wmi firewall ip 203.0.113.7                 # investigate an address: events, Servers, blocks, feeds, alerts
wmi firewall host web-1                      # investigate a Server
wmi firewall attackers --hours 24           # top attackers
wmi firewall hunt --source traefik --address 203.0.113.0/24 --format csv > hunt.csv  # search events
wmi firewall hunts                          # saved hunts
wmi firewall report attacks --days 30 --format pdf --out attacks.pdf  # build a report
wmi firewall reports                        # report schedules and kept reports
```

Security analytics (read-only; see [Security analytics](SECURITY-ANALYTICS.md)):

```sh
wmi security overview                       # rule counts, hits in 24 hours and the latest hits
wmi security hits --severity high --status open   # detection hits, newest first
wmi security hit 42                         # one hit with what it grouped by and its samples
wmi security rules                          # detection rules, their state and hits
wmi security cases --search web-1           # Cases you can open (open ones by default)
wmi security case 7                         # one Case, by number or ID
wmi security coverage                       # ATT&CK techniques and the rules covering them
wmi security secrets --status all           # secret findings, with the secret masked
wmi security digest --days 30 --format md   # the security digest as Markdown, CSV or JSON
wmi security hunt /var/log --format json    # behaviour detectors over log files, offline (no Core needed)
wmi security retention                      # how long each kind of data is kept (administrators)
```

`wmi security` changes nothing. It shows what the API gives the key's owner: hits, Cases and findings of the Servers
they can read, with secrets masked and addresses truncated as on the pages. Triage, Case work and settings stay on the
pages.

- Resources are named by ID or by name (exact, or case-insensitive when unambiguous).
- `apps new|dev|push|pull|list` develop [apps](APPS.md#local-development) locally: `new` writes a template and `app.json`, `dev` serves the app with hot reload against Core's backends and tables, `push` creates or updates it (`--deploy` builds and deploys it), and `pull` writes an app's files.
- `actions metadata` and `actions push` are for developing Actions locally. `metadata` writes a script's inputs (`<file>.schema.json`) and its dependency lock (`<file>.lock`), resolved on the server, next to it. `push` creates or updates the Action named after the file (or `--name`) in `--workspace` and deploys it with them, with `--codebase DIR` packed as its codebase (`.git`, `node_modules`, `__pycache__`, `.venv`, `venv` and `target` are left out) and `--message` as the version's message. The runtime follows the file extension (`.ts` is Deno) unless `--runtime` says otherwise; container runtimes need `--server`. See [Actions](ACTIONS.md#local-development).
- Commands that queue an execution print its ID, stream its output until it finishes, and exit with 0 only if it succeeded. A failure or cancellation exits with 1. Add `--detach` to return straight after queuing.
- Interrupting with Ctrl+C stops waiting, not the execution. Cancel it with `wmi jobs cancel <id>`.
- Every run uses the resource's current version, so the server rejects it (HTTP 409) if someone changed the resource in the meantime. Run the command again.
- `--arg key=value` passes strings to Actions. `--args` takes a JSON object, `@file` or `-` for stdin. Both are merged over the Action's saved defaults.
- `vars` manages the shared values that Compose stacks bind to (see [STACKS.md](STACKS.md)). Secret values are never shown. When no value is given, `vars set` prompts for it without echo, or reads it from stdin, so secrets stay out of shell history. `--secret` or `--plain` sets whether the value is secret; otherwise an existing value keeps its kind. A changed value takes effect on each stack's next deploy.
- `init`, `lint`, `sync`, `versions` and `promote` work with [workspace definitions](DELIVERY.md#local-development): `init` writes editor schemas, Deno types and an example; `lint` checks files offline (`--server` also against Core, with a dry run); `sync pull` writes a workspace's definitions (removing stale ones in the directories it owns, keeping other files); `sync diff` and `sync push` show and deploy changes (`--env E` applies `variables.E.yaml`, `--prune` deletes what the files lack); `versions` lists, compares and redeploys versions; `promote` requests, reviews and applies promotions.
- List commands accept `--json`.
- `backups` needs an administrator key. `download` checks the whole file before keeping it. See [Backups](BACKUPS.md).
- `cloud` only reads [Cloud](CLOUD.md): it never creates, resizes, stops or destroys a server. Names and messages read from a provider are printed without control characters.
- `report` prints a vulnerability report as Markdown (default), CSV or JSON, or writes it with `--out`. See [Vulnerabilities](VULNERABILITIES.md#reports).
- `ai evals` lists the [assistant and helper evaluations](AI-EVALUATIONS.md); `ai evals run NAME` runs one as the key's person, waits up to ten minutes, prints each case and exits 1 when a case failed or the run stopped, for CI; `ai evals runs NAME` lists recent runs. `ai models` lists the [local model servers](AI-LOCAL-MODELS.md) and `ai models check NAME` checks one now, exiting 1 when it is down. The key's person needs Use AI and Manage AI.
- `changes list` prints [what changed](CHANGE-TIMELINE.md), newest first, in the last 24 hours; `--from`, `--to`, `--areas`, `--server`, `--stack`, `--actor`, `--search` and `--limit` narrow it. `changes related KIND:ID` prints the changes shortly before a problem (`--at`, now by default) to that object or near it, such as `stack:<ID>`, `server:<ID>`, `container:<Server ID>/<name>` or `asset:<ID>`.
- `changes announce TITLE` shows a change under way on the [Change Calendar](CHANGE-CALENDAR.md) for `--minutes` (30 by default), for the `--stack`, `--server` and `--tag` it touches (each may be repeated). It only warns; nothing is held. It needs an administrator or the Change management right.
- `ci-token` trades a CI job's own OIDC token, in `WMI_ID_TOKEN`, for a key that lasts minutes, and prints only the key: `WMI_API_KEY=$(wmi ci-token)`. `--minutes` shortens it. See [CI/CD workload federation](PERMISSIONS.md#cicd-workload-federation) and [Manage WeManageIt from Code](MANAGE-FROM-CODE.md#gitlab-ci).
- `repositories test-restore REPOSITORY` restores a snapshot (the newest, or `--snapshot`) into a temporary folder on a server, reads every file back and removes it.
- `readiness list`, `readiness show SERVICE` and `readiness overview` read the [readiness](READINESS.md) scorecards of the services you can see. `list` takes `--team`, `--tier` and `--below`. `readiness export` prints them as CSV or, with `--format json`, JSON, or writes them to `--out FILE`. `readiness evaluate` runs the checks now and needs the Manage readiness right.
- `policy check FILE...` checks Compose files, or with `--type swarm` or `--type kubernetes` (and `--namespace`) Swarm stack files or Kubernetes manifests, against the [deploy policies](DEPLOY-POLICIES.md#check-policy) that would apply (`--name`, `--server`, `--env-file`), or against rules in a file with `--policy FILE`, which needs no Core. It exits 1 when a rule asks for an approval or blocks; `--fail-on warn|approve|block` sets from which mode. `policy list`, `policy violations` and `policy decisions` read the policies, what runs and breaks them, and what was held.
- `journeys list`, `journeys runs MONITOR` (`--failed`) and `journeys show MONITOR RUN` read [journeys](JOURNEYS.md), named by name or ID, their runs and what each step did. `journeys test FILE` runs a journey from a `{type, spec}` file once, without saving it, and exits 1 when it fails. It needs an administrator key.
- `errors projects` lists the applications whose [Errors](ERROR-TRACKING.md) you may see. `errors sourcemaps upload FOLDER --project NAME --release VERSION` uploads every source map in a build's folder; `--prefix` names the path the website serves the folder at, and `--dry-run` only lists the names. A map with a debug ID needs no release.
- `slo list`, `slo show ID` and `slo breaches` read [Service Level Objectives](OBSERVABILITY.md#slos): their target, result, error budget left and when it was spent. `slo report` prints a report for `--month` or `--from` and `--to` as JSON or, with `--format`, CSV or PDF (which needs `--out FILE`).
- `changes ical-token create` prints your private [Change Calendar](CHANGE-CALENDAR.md#subscribe-in-a-calendar-app) address for calendar apps, once, and revokes the one you had; `--kinds`, `--classes`, `--servers` and `--stacks` add filters. `changes ical-token show` says whether you have one and when it was last used; `revoke` stops it. The address is a secret: anyone who has it can read the calendar as you.

### Work

Projects, issues, boards and sprints (see [Work](WORK.md)).

```sh
wmi work projects
wmi work issues --project OPS --assignee me --open
wmi work search 'project = OPS and priority = High'
wmi work issue OPS-12
wmi work create --project OPS --type Task --summary "Renew the certificate"
wmi work comment OPS-12 --body "Done on web-01"     # --public for the customer of a request
wmi work move OPS-12 --status Done
wmi work boards --project OPS
wmi work sprints 3f6c… --state active
```

## Terminals

```sh
wmi ssh web-01                              # open or reattach a host shell named after the server
wmi ssh web-01 --name maintenance --shell /bin/bash
wmi ssh web-01 --new                        # always open another session
wmi exec production web-1                   # interactive shell inside a container
wmi exec production web-1 -- tail -n 50 /var/log/app.log
wmi terminals list
wmi terminals attach maintenance
wmi terminals rm maintenance
```

- **`wmi ssh`** reattaches to a running server terminal of the same name, otherwise it opens one. It needs an agent-managed server started with `-terminal` (see [TERMINALS.md](TERMINALS.md)).
- **Interactive sessions:** the local terminal switches to raw mode and the remote size follows the window. **Ctrl+]** detaches and leaves the session running; reattach with `wmi terminals attach`. When the shell exits, `wmi` exits with its status.
- **`wmi exec` with a command** after `--` runs it in a new container session, prints its output, exits with its status and closes the session. `--timeout` is in seconds and defaults to 60. Without a command, it opens an interactive shell and closes the session when the shell exits. If you detach instead, the session is kept.
- **Sharing:** sessions are shared with the browser. A session opened with `wmi ssh` appears under **Terminals**, and the reverse.

## Remote connections

```sh
wmi connections                     # your Remote Access catalogue
wmi connections --json
wmi connect "Orders database"       # open or reattach, by name or ID
wmi connect server:<id> --new       # always open another session
```

- **`wmi connect`** opens a [Remote Access](REMOTE-ACCESS.md) connection as a terminal, with the same checks as the browser: Connect access, the Terminal permission on the connection's server, and the server's rules. It reattaches to a running terminal of the same connection unless `--new` is given; `--name` names the session.
- Connections that cannot be opened, such as Telnet entries, are listed with the reason and refused. RDP and VNC desktops open in the browser only: `wmi connect` says so and opens nothing.
- Administrators read and set the [graphical gateway](REMOTE-ACCESS.md#graphical-sessions) with `wmi call readGraphicalGatewaySettings` and `wmi call saveGraphicalGatewaySettings`.

```sh
wmi sessions --live                 # live Remote Access sessions you may see
wmi recordings "edge"               # recordings you may watch, searched
wmi recordings verify <recording>   # Verified, Not Yet Verified or Does Not Match
wmi recordings export <recording> -o session.cast
```

- **`wmi sessions`** and **`wmi recordings`** show what [Remote Access](REMOTE-ACCESS.md#sessions) shows in the browser: administrators see all, everyone else their own sessions and what their Watch access or a share covers.
```sh
wmi remote end <session> --reason "Rotating keys"   # administrators
wmi remote share <session> <user-id>                # let a person type in your session
wmi remote unshare <session> <user-id>
wmi remote files "Orders files" ls /var/log
wmi remote files "Orders files" get /var/log/app.log -o app.log
wmi remote files "Orders files" put ./fix.sql /tmp/fix.sql [--overwrite]
wmi remote files "Orders files" mkdir /tmp/upload
wmi remote forward "Orders DB" --listen 127.0.0.1:15432
wmi remote wake "Office desktop"
wmi remote teleport --live                          # platform administrators
```

- **`wmi remote files`** opens an [SFTP files session](REMOTE-ACCESS.md#files) for each command and closes it after, with the same access, policies, limits, scan and audit as the browser.
- **`wmi remote forward`** opens a [port forward](REMOTE-ACCESS.md#port-forwards), which needs an approved access request (`wmi access request`), and listens on a loopback IP address only (`127.0.0.1` or `[::1]`, not a name); each program that connects gets its own connection through Core. Ctrl+C ends it.
- **`wmi remote wake`** sends a [Wake-on-LAN](REMOTE-ACCESS.md#wake-on-lan) packet for the connection's host through its Server's agent.
- **`wmi remote share`** and **`unshare`** choose who may type in your live terminal session ([Typing together](REMOTE-ACCESS.md#typing-together)).

- **`wmi recordings export`** saves a recording as asciicast v2. Like a replay in the browser it is checked as it streams and recorded in the audit trail; an export that ends early or does not match is not saved. The file is what a host printed: open it in a terminal player, not a browser.

```sh
wmi access requests                 # your access requests and break-glass uses
wmi access request "Orders database" --reason "Rotate the payment keys" --minutes 60
wmi access break-glass "Orders database" --reason "Payments are down and the on-call lead is away"  # points you to the browser
wmi access cancel <request>         # withdraw it, or end its access early
wmi access policies --json          # administrators
```

- **`wmi access request`** asks for time-boxed access to a connection an [access policy](REMOTE-ACCESS.md#access-policies) lets you request; it is answered in Approvals, never by you. **`wmi access break-glass`** does not give break-glass access: break-glass needs a recent sign-in in a browser or the desktop app, so the command points you there. Break-glass is audited, raises a critical alert and waits for a review.

## Infrastructure as code

```sh
wmi iac projects                    # projects you may see, with environment IDs
wmi iac plan <environment> --wait   # plan the branch's newest commit and print it
wmi iac plan <environment> --commit <sha>
wmi iac plan <environment> --limit web-1,tag_db --tags nginx   # an Ansible check on some hosts and tags
wmi iac runs --project <project>
wmi iac run <run>                   # output, resource changes or host results, secrets masked
wmi iac cancel <run>
wmi iac images                      # runner images, licences and approval
wmi iac review <run>                 # what a merge request plan's commit changes
wmi iac networks                    # networks administrators allowed for plans
wmi iac state <environment>         # built-in state: lock and versions
wmi iac outputs <environment>       # outputs of the newest apply, sensitive ones hidden
wmi iac drift [--state open]        # drift reports of scheduled plans and checks
wmi iac policies                    # administrators' policies and their waivers
wmi iac policy-results <run>        # a plan's policy verdicts
wmi iac resources [--environment <environment>] [--cloud hetzner]   # resources built-in state manages
wmi iac unmanaged                   # cloud servers no IaC environment manages
```

- **`wmi iac`** works like the [Infrastructure as code](IAC.md) pages and needs the same rights. Plans never apply. Approving a merge request's commit, and asking for or approving an apply, happen in the web app, after signing in again. Plan files are downloaded in the browser or with `wmi call` and the Download plan files right.
## Any API operation

Every operation an API key may call is available under the same name as the Actions client method (`wmi.listEnvironments()` in a script is `wmi call listEnvironments`):

```sh
wmi ops                                     # all operations, methods, paths and roles
wmi ops monitoring                          # filter
wmi ops queueComposeAction                  # describe one operation
wmi call listEnvironments
wmi call updateEnvironment <id> -d @environment.json
wmi call readHistoricalServerMetrics -q range=7d
wmi call queuePublicImagePull <id> -d '{"image":"nginx:alpine"}' --wait
```

Path parameters follow the operation name in order. `-d` takes JSON, `@file` or `-`. Responses are printed as JSON. `--wait` follows an execution that the call queued. This covers modifying any resource the API manages. Changes are versioned exactly as in the browser, so include the current `version` in update bodies.

## Plugins

`wmi plugin` writes, checks, bundles and signs plugins locally, and reviews and installs them on Core. See [Plugins](PLUGINS.md#writing-a-plugin).

```sh
wmi plugin init my-plugin                  # plugin.json and handlers/main.ts
wmi plugin check my-plugin
wmi plugin pack my-plugin --out site/my-plugin-1.0.0.wmip
wmi plugin keygen --out catalog.key        # prints the public key
wmi plugin index site --key catalog.key --name "Example plugins"
wmi plugin list
wmi plugin install site/my-plugin-1.0.0.wmip        # prints the review
wmi plugin install site/my-plugin-1.0.0.wmip --yes  # installs and follows the execution
wmi plugin install wemanageit.mailcow --yes         # from the Marketplace
wmi plugin uninstall wemanageit.mailcow --yes
wmi plugin tools                                        # read-only tools installed plugins offer
wmi plugin tool wemanageit.traefik explain url=https://app.example.com/ --connection Edge
```

`wmi plugin tools` lists the read-only tools of installed plugins, with their inputs (optional ones in brackets), and `wmi plugin tool <plugin> <tool> name=value …` runs one and prints its answer as JSON. `--connection` names one of the plugin's connections and is needed only when it has several. A tool never changes anything. See [Tools](PLUGINS.md#tools).

### Flow Builder Node Plugins (API 7)

```sh
wmi plugin init my-nodes --template node            # a declarative node, with an icon
wmi plugin init my-nodes --template node-handler    # a node run by a handler
wmi plugin init my-nodes --template trigger         # a trigger node
wmi plugin node my-nodes list_records --input run.json          # prints the request it would send
wmi plugin node my-nodes list_records list --input run.json --send
```

`--template` is `page` (the default, the plugin above), `node`, `node-handler` or `trigger`; `--id` and `--name` fill in the plugin's ID and name. Every template also writes `plugin.schema.json` and `handlers/wmi-plugin.d.ts`, the handler types, for your editor.

`wmi plugin node <dir> <node> [operation]` builds the request a declarative operation, or a poll trigger's request, would send, as Core builds it, and prints it with secrets redacted. The `--input` file is JSON with `parameters`, `items`, `credential` (the credential's values; they are only used to send) and, when the node's slot takes several types, `type`. `--send` sends the request and prints the items it gives; only the first page is requested. It needs no sign-in. See [Plugins: Flow Builder nodes](PLUGINS.md#flow-builder-nodes-api-7).

## Migrating from Komodo or Portainer

For a full import with a reviewed plan, use **Integrations → Import** in the app ([Import](IMPORT.md)).

`wmi import` writes Resource Sync TOML to review, commit and apply through a Resource Sync's plan. It changes nothing in WeManageIt and needs no sign-in.

```sh
wmi import komodo komodo/*.toml --map server-01=production --out wemanageit.toml
WMI_PORTAINER_TOKEN=ptr_… wmi import portainer --url https://portainer.example.org:9443 [--ca portainer-ca.pem] --map local=production --out wemanageit.toml
```

`--map` names the WeManageIt environment for a Komodo server or Portainer environment. The report on standard error lists what needs a manual step. See [Client libraries and integrations](CLIENTS.md#migrating-from-komodo-or-portainer).

## Instance configuration

`wmi instance export|plan|apply` manages the instance and worker configuration as one YAML document: general settings, executions, service logs, monitoring and worker groups. `apply` shows the plan and changes nothing without `--yes`; `--prune` also deletes worker groups the file does not list. See [Configuration as code](CONFIGURATION.md).

`wmi operator` applies WeManageIt custom resources in Kubernetes (`--namespace`, `--interval`, `--resync`, `--once`). See [Kubernetes operator](OPERATOR.md).

## Administration on Core

These commands recover access when nobody can sign in. They read `DATABASE_URL`, or the Docker Compose defaults (`DATABASE_PASSWORD_FILE`, `DATABASE_HOST`), so in the default installation they work as-is inside the Core container:

```sh
docker compose exec app wmi admin reset-password alice              # prompts, or generates a password
docker compose exec -T app wmi admin reset-password alice --password-stdin < new-password.txt
docker compose exec app wmi admin reset-password alice --remove-mfa # also removes TOTP, passkeys and recovery codes
docker compose exec app wmi admin promote alice                     # active super administrator
```

- **Reset password:** sets a 12–72 byte password and signs the user out everywhere. When no password is entered, it generates and prints a temporary one. `--remove-mfa` is for a lost authenticator.
- **Promote:** makes the account an active super administrator and signs it out: the way back in when no super administrator is left (see [Permissions](PERMISSIONS.md#super-administrators)). Existing API keys keep their own, possibly lower, role.
- **Audit:** both commands write audit events with the actor `wmi-cli`.

### Check an installation

```sh
docker compose exec app wmi admin self-check          # add --json for a program to read
```

Looks at the database, the encryption key, free disk space, the newest backup and whether Core answers, and says what to do about each problem. It changes nothing, contacts nothing outside the installation and prints no secret. It ends with an error when it finds a problem, but not for warnings.

### Database backup, restore and copy

```sh
docker compose exec app wmi admin database backup --keep 14        # into /data/backups
docker compose exec -T app wmi admin database backup --out - > wmi.sql.gz
docker compose stop app
docker compose run --rm --entrypoint wmi app admin database restore --latest
docker compose start app
wmi admin database copy --to postgres://wmi:secret@new-db:5432/wemanageit --yes
```

- **backup** writes a gzip-compressed SQL snapshot into `$DATA_DIR/backups` (or `--dir`), or to `--out` (`-` for stdout). `--keep N` then removes older snapshots in that directory.
- **restore** replaces every table, in one transaction, from a file, a snapshot name in the directory, or `--latest`. It refuses while a Core server uses the database, and asks for `yes` unless `--yes` is given.
- **copy** streams the current database into the one at `--to`, replacing its tables. Use it to move to a new PostgreSQL server, and copy `master.key` along.

See [Backups](BACKUPS.md).

Anyone who can run commands in the Core container or read its database password already controls the installation. These commands add no access beyond that.

## Verification

- `internal/cli` tests cover flag parsing, output streaming across truncated logs and that every operation can be called with an API key.
- `internal/server` `TestCLIAgainstServer` runs `wmi` in-process against the full server and PostgreSQL:
  - sign-in validation and the saved configuration;
  - operation listing, descriptions and generic calls with path, query and body errors;
  - shared values, with secrets never printed;
  - stack deploys and Procedure runs queued while dispatch is paused, then inspected, interrupted and cancelled;
  - real Deno Action runs with merged arguments, streamed output and exit codes;
  - viewer-key 403s, logout;
  - direct-database promotion, password resets (supplied, generated and with MFA removal), sign-out and audit records.
- `internal/server` `TestDatabaseBackups` runs `wmi backups create`, `list` and `download` with an API key. It then runs `wmi admin database restore` (refused while Core runs, cancelled without confirmation, then reverting later changes), `backup --keep`, and `copy` to a schema that a second Core starts on.
- `internal/server` `TestTerminals` runs `wmi exec` (one-shot and interactive), detaching, `wmi ssh` refusal on a direct engine, `terminals list` and `terminals rm` against the terminals API.
