# Docker Compose stack management

Administrators manage stacks from **Infrastructure → Compose Stacks**. All deployment and lifecycle actions use the persistent Jobs queue, including service-only actions. Procedures and schedules capture the same advanced stack settings when they submit work.

## The Compose Stacks list

The page opens on the list of saved Stacks. Each shows its Server, source (**Editor**, **Host Files** or **Git** with its repository), latest deploy, state (**Running**, **Partly Running**, **Stopped** or **Unknown**) and health, and updates live. If the list cannot be read, the page says why with **Retry**.

Choose a Stack to open it in the editor, or **New Compose Stack** to start one. The Stack's name, its Server and whether it is saved (**Saved**, **Unsaved Changes** or **Not Saved Yet**) stay in view above the editor, in one bar with **Save Definition**, **Deploy** and the other actions. In a narrow window the actions show as icons; point at one for its name and what it does. **Save Definition** is available once you change something, and **Start** is not while every service runs. A new Stack shows only **Save Definition** and **Cancel** until it is saved. With unsaved changes, opening another Stack, another tab or another page, or going back with **All Stacks**, asks first. On a phone the open Stack takes the whole page.

- **Search** matches the Stack's name (also its Compose project name), its Server, its Git repository, branch, run directory and file paths, its host file paths, and its services by name or image. A Stack found by a service lists the matching services under its name.
- **Filters**: **Server**, **Status**, **Source** (Editor, Host Files or Git), **Git Repository** and **Git Branch**, **Auto Update** (on or off), **Show Only** (**Git Behind**, **Drifted From Git**, **Image Updates Available**, **Webhook On**, **Starred**), **Tag** (Stacks with every tag chosen), **Last Deploy** (Succeeded, Failed or Never) and **Deployed Within** (1, 7 or 30 days). Clearing the filters keeps the sort and grouping.
- **Sort** by **Name**, **Server**, **Status** (what needs attention first: partly running, stopped, unknown, then running), **Last Deployed** (newest first) or **Services** (most first); ties fall back to the name. **Group by Server** groups the list by Server.
- The search, filters and sort are kept in the page's address (for example `#Compose%20stacks?server=web-1&status=stopped`), so a filtered list survives a reload and can be linked.
- The open Stack is in the address too, as `stack=` and its ID. A reload or a link opens that Stack beside the list, and Back and Forward move between the Stacks you opened and the list, asking first when there are unsaved changes. Without `stack=` the page shows the list. A link to a Stack that is no longer saved shows the list and says so.
- The star at the end of a Stack's row, and beside its name once it is open, keeps the Stack in [Quick Access](QUICK-ACCESS.md#star-one-item).
- A Git Stack whose running configuration differs from its repository is marked **Drifted From Git** with an icon beside its name, and an image update with another; point at an icon for what it means. Open it for **Review Git Differences**: the differences and how to resolve them, with **Deploy From Git** and **Keep Server Changes** ([Bringing a Stack back in line with Git](COMPLIANCE.md#bringing-a-stack-back-in-line-with-git)). **Select Drifted Stacks** ticks every drifted Stack shown, to deploy them together.

### Git drift and image updates

These are two different things, and a Stack can have either, both or neither:

| The list says | What it means | What settles it |
| --- | --- | --- |
| **Drifted From Git** | A Git Stack runs with other settings than its repository has: someone changed the Stack, its files or its containers on the Server. | Open the Stack, **Review Git Differences**, then **Deploy From Git** or **Keep Server Changes** |
| **Image Update Available** | A registry has a newer image for a tag the Stack uses. Its settings are unchanged. | **Pull Images**, then **Deploy**; or **Update** on several Stacks |

A Git Stack whose repository has newer commits is neither: it is **behind**, and the **Git Behind** filter finds it.

### Acting on several Stacks at once

Tick the box beside each Stack, or use **Select All Shown** (every Stack the search and filters show), **Select Stacks With Updates** (Stacks with image updates available) or **Select Drifted Stacks** (Git Stacks that differ from their repository; **Deploy** then brings them all back in line with Git). A bar then shows how many are selected and the actions; **Clear Selection** unticks them all. The selection keeps Stacks a filter later hides, and the bar counts them.

- **Update** pulls every image again, then deploys (as **Pull and Redeploy** does). It leads the bar when a selected Stack has image updates.
- **Deploy**, **Pull Images**, **Start** and **Stop** run the same action as on one Stack. **Restart** stops each Stack, then starts it once the stop has finished.

One confirmation names the action and lists the Stacks. Stop and Restart say that services go down. Stacks the action does not apply to are listed as skipped with the reason (Start skips a running Stack or one with no containers yet; Stop skips one that is not running). The impact check and change windows apply to the whole batch, as for one Stack.

Three Stacks run at a time; each is an execution of its own through the single Stack's endpoint (`POST /api/stacks/{id}/{action}`), so it shows in Executions and the audit trail as it would alone. The dialog shows each Stack's outcome: **Done**, **Failed** with the error the execution ended with, or **Skipped** with the reason (including a Stack you may not act on, or one a Git-only lock or freeze window holds), with a link to its execution. **Stop Queueing** lets running executions finish and starts no more. When the batch ends, the Stacks that failed or never started stay selected, so the same action can be tried again.

**Change Repository** points the ticked Git Stacks at another saved repository, after a preview that checks each Stack's files there. Nothing is redeployed; see [One repository per remote](GIT.md#one-repository-per-remote).

The desktop app shows the list beside the editor, with the same filters, settings and dialogs (Pull Images with its results, Shared Values, Choose OpenBao Secret, Not Managed Yet with Take Over, Adopt Running Directories, Move, Edit Details, and Commands with Find Scripts). Deleting a shared value and Forget open the browser. Ticking several Stacks for one action and **Change Repository** work there too. **Review Git Differences** opens the Stack's page from the web app inside the desktop app's window, where the differences, **Deploy From Git** and **Keep Server Changes** are.

## A Stack's page

Opening a Stack opens its page (`#stack/<stack>/<tab>`). The header shows the services, the Server and [its connection](HOSTS.md#when-a-server-cannot-be-reached), health and when it was read, the saved version and the Stack's **Links**; **Review and Deploy** opens its configuration. A summary strip shows services (and how many are ignored for health), instances running, the source (WeManageIt, host files, the Git repository with the commit deployed or available, or the Resource Sync that owns it, with whether it drifted) and the version. Its tabs:

- **Overview**: **Services** with their containers, **Deployment Source** and **Operational Context**.
- **Info** (Git Stacks): the repository, branch, run directory, files, the commit deployed and the latest one fetched, and the **Drift** panel with **Check Now**, **View Diff**, **Deploy From Git** and **Keep Server Changes** ([Git Stack drift](COMPLIANCE.md#bringing-a-stack-back-in-line-with-git)). On the other tabs, a drifted Stack shows a notice with **Review Git Differences**.
- **Configuration**: the Stack's settings, in **General** (Server, Source, Compose Files, Environment, Image Updates, Git Polling, Links, Webhooks) and **Advanced** (Project Name, Extra Args, Ignore Services, Image Registry, Deploy Steps) sections, and its deploy and lifecycle actions.
- On the other tabs, administrators have **Deploy**, **Pull Images**, **Restart**, **Start**, **Stop** and **Tear Down** in a bar under the summary, so there is no need to open the configuration first.
- **Software**: the packages in the images the Stack runs, from their SBOMs, with CycloneDX and SPDX exports ([Software inventory](VULNERABILITIES.md#software-inventory)).
- **Logs**: all services' logs together, read live from the engine; **Open in Explore** opens the Stack's stored logs.
- **Observe**: the Stack in [Observe](OBSERVABILITY.md#inventory-and-observe): its containers' CPU and memory with the Stack's deploys marked, its stored logs, **Recent Deploys** and traces, each with **Open in Explore**.
- **Cost**: the Stack's share of its Server's cost ([Cost](COST.md)).

## Definitions and host files

**Editor / uploaded files** keeps a base `compose.yaml` and up to seven ordered override files. Uploading replaces the editor files; the first selected file becomes the base. Later files override earlier files using native Compose merge semantics. Each file is limited to 256 KiB; combined Compose and `.env` contents are limited to 1 MiB. Definitions and configuration are encrypted in PostgreSQL. Execution writes mode-0600 temporary files and removes its temporary directory on completion or handled cancellation.

**Check Policy** shows what the [deploy policies](DEPLOY-POLICIES.md) say about the definition in the editor, saved or not, without deploying it. A deployment that breaks a blocking rule stops before Compose runs, and its output names the rule and the fix.

**Files on the host** accepts 1–8 absolute Linux paths. It runs on the selected agent host, or inside Core when using Core's local Docker socket. For a containerized Core, explicitly mount the required host directory into Core and enter the path visible inside that container. A remote HTTPS Docker endpoint cannot provide access to that host's filesystem; use an agent for host-file stacks. Upgrade agents alongside Core before using advanced stack settings: they use the new `compose-v2` operation. Old agents reject that operation rather than silently discarding options.

Host paths are captured in a job, but their contents are read by Compose at execution time. They are not immutable content snapshots. The first file's directory is the project working directory, so companion files, relative mounts and build contexts must exist there, unless the Stack has its own **working directory** and **host env files**, as a project taken over in place has (see [Taking over a running project](#taking-over-a-running-project)). Host files are never rewritten or removed. The application checks that the selected files are regular files no larger than 256 KiB each, but host administrators can still change them between checks and execution. Editor/uploaded bundles contain only the supplied YAML files and `.env` contents; arbitrary companion files and build contexts are not uploaded. For companion files and build contexts kept in Git, use a Git Stack (below).

## Git Stacks

**Git repository** makes a saved [Git repository](GIT.md) the Stack's source. Choose the repository, an optional branch (the repository's when empty) or a pinned 40-character commit, the **run directory** in the repository (its root when empty) and 1–8 **file paths** relative to it, passed to Compose with `-f` in order. **Reclone** removes the project directory before writing the commit's files, instead of updating them in place. A Stack adopted from another tool keeps its own **working directory** instead; see [Adopted Stacks](#adopted-stacks-and-their-working-directory).

Each deploy, validation, start, stop or down runs this pipeline:

1. **Core** loads the Stack and its credentials, fetches the commit with the repository's account (credentials never leave Core), and reads the Compose files from it. A push of the commit already deployed stops here unless **Force deploy** is on.
2. **Core** checks the Server's restrictions, governance policies (every Compose file) and the vulnerability gate, as for any Stack, and tars the commit.
3. The files go to the **project directory**: on an agent, `<-projects>/<project>` through a signed `compose-tree-v2` task (the agent must run with `-projects`, and must be this version or later; older agents answer that they predate Git Stacks); with Core's local engine, `$DATA_DIR/projects/<environment>/<project>`. Remote Docker connections over TLS cannot hold the files, so Git Stacks are refused on them when saved.
4. The **environment** is written to the env file path in the run directory (`.env` unless set; mode 0600, replacing a file of that name from the repository), and Compose gets `--env-file` for each **additional env file**, in order, then for the env file, so the environment wins.
5. The **deploy steps** run, when turned on: `compose pull` (pre pull), `compose build` (pre build), `compose down` (destroy before deploy, whole-Stack deploys only), then `compose up -d --remove-orphans` with the Stack's arguments, in the run directory.

Relative bind mounts, `env_file`, `configs`, `include` and build contexts resolve in the run directory. Files deleted upstream are removed and files the containers created are kept between deploys, as for [repositories deployed with their files](GIT.md#deploying-with-the-repositorys-files). The first Compose file at the deployed commit is saved as the Stack's definition, for its services, search and drift; saving a Git Stack never changes it. The Stack's page shows the repository, branch, run directory, files, the commit deployed and the latest one fetched.

Pre/post deploy commands and Compose command wrappers (such as `sops exec-env`) are not available yet: they will need the agent's opt-in `-stack-commands` switch and a step-up to change.

### Adopted Stacks and their working directory

A Stack adopted from another tool, such as Komodo, already runs from a directory on its Server: Komodo runs Compose in `/etc/komodo/stacks/<stack>/<run directory>`, and Compose resolves relative paths (`./data`, `./config`, `./letsencrypt`) there. Deploying the same Stack from the projects directory would recreate its containers with empty paths in place of that data.

So a Git Stack can keep its **working directory** (Configuration, Advanced): the absolute directory Compose runs in, ending with the run directory. Deploys write the commit's tracked files into the repository root above it and run Compose there, so relative bind mounts keep pointing at the same data:

- **What is written:** the commit is extracted to a staging directory first. A tracked file where the directory has a directory, or a path through a file, stops the deploy before anything is written. Tracked files are then rewritten in place (containers that bind-mount one see the new content). Files the repository does not track (data, certificates, a hand-written `.env`) are never changed or removed; a file is removed only when a commit WeManageIt deployed there had it and the new one does not. Reclone cannot be used with a working directory.
- **Allowed directories:** the Server allows working directories only below the directories in `WMI_STACK_DIRS` (comma-separated), set for the agent (see [AGENT-SETUP.md](AGENT-SETUP.md#adopted-stacks-and-their-directories)) or for Core's own engine. Agents before this version refuse Git Stack deploys and ask to be upgraded, rather than deploy from the wrong directory.
- **Adopting:** importing a running Stack records its containers' `com.docker.compose.project.working_dir` as its working directory. For Stacks imported before, **Adopt Running Directories** on Compose Stacks lists each Git Stack's running directory and records them (`POST /api/stacks/working-directories`); a Stack's own Working Directory setting also offers the directory its containers run from.
- **Guard:** before a deploy recreates containers, the Server checks the project's existing containers. When they ran from another directory and bind-mount paths inside it, the deploy stops and names the directory to set, whether or not a working directory is set. Absolute bind mounts and named volumes never move, so they do not stop a deploy.

### Relocating a Stack

**Relocate…** moves a Stack out of another tool's directory into its Server's projects directory, so that directory no longer has to exist or be allowed with `WMI_STACK_DIRS`. It is under the Stack in the Compose Stacks list, on the Stack's page and beside Working Directory (Configuration, Advanced) for every Stack with a working directory outside the projects directory. **Relocate Stacks** on Compose Stacks does the same for the Stacks of one Server, one after another. While a Server cannot be reached, its Stacks cannot be relocated, deployed, started or stopped; the page says so, and actions on several Stacks skip them.

The dialog first shows a preview, which changes nothing: the old and new directories, the data to copy and the free space, the containers that stop and the expected downtime, the relative bind mounts that move, and the absolute bind mounts and named volumes that stay. It names anything in the way:

| In the way | What to do |
| --- | --- |
| Not enough space, or the new directory exists and is not empty | Free space, or move what is there away on the Server |
| Another Stack or container uses the directory | Move or change that one first |
| Files the agent cannot read, or devices | Fix them on the Server |
| A mount names the old directory by its absolute path | Write it relative to the Compose file |
| A relative mount leads outside the directory | Write it as an absolute path |
| The Server has no projects directory | [Turn it on](AGENT-SETUP.md#projects-with-repository-files) |

The move then runs as an execution:

1. For a Git Stack, the deployed commit is fetched first, so an unreachable repository costs no downtime.
2. The Stack stops, and its directory is copied with owners, modes, times, links and extended attributes (owners and attributes on Linux only). Other files of the repository come with the next step.
3. The copy is compared with the original: every file with its size, mode and owner, or also its content with **Verify with Checksums**.
4. The Stack's containers are created again from the new directory, at the same commit and without its deploy steps or scripts, and must keep running. Turn on **Keep the Stack Stopped After the Move** to only create them. A Stack that was stopped stays stopped; in a Stack that runs, all services start, as with a deploy.
5. A Git Stack's working directory is cleared, so it uses the projects directory like any other. A Stack of host files gets the new directory as its working directory, and its files' paths follow.

If a step fails, the Stack starts again from the original directory, which is never written to, and its settings stay as they were. A copy that was already in place is set aside in `.relocate/set-aside` in the projects directory; delete it there when you no longer need it.

**The old directory is kept.** The Stack's page shows "Old directory kept at" with its path until you choose **Remove Old Directory…** and type the path. That deletes it permanently. The Server refuses a directory it did not record as this Stack's old one, and one that a Stack, container, volume or link still uses. The agent needs write access to delete it, so keep the directory in `WMI_STACK_DIRS` until then, or delete it on the Server yourself.

Relocating takes the right to edit the Stack (and, for a Stack with [commands](#commands), the right to change those). Only an administrator with write access to the Server may remove the old directory; permissions on the Stack do not allow it. Activity records `stack.relocate`, `stack.relocated` with the outcome, and `stack.old-directory.remove`. It works on Servers with an agent and on Core's own engine. An older agent answers that it must be upgraded, before anything stops. An agent with `-docker-restricted` copies only directories below `WMI_STACK_DIRS`.

### Info

A Git Stack's page has an **Info** tab showing what is deployed and what Git has now:

- **Deployed:** the repository, branch and run directory, and the commit deployed: its SHA (a link to it on GitHub, GitLab, Gitea, Forgejo and Bitbucket), subject, author and time. It also shows who ran the last successful deploy, and when.
- **Latest:** the branch's head, or the pinned commit. The Stack is **Up to date** or **N commits behind**. Core counts up to 500 commits; beyond that, or when the deployed commit is no longer on the branch, it says so. **Refresh** fetches again and records the latest commit. **Deploy** deploys the branch's head; it needs execute permission on the Stack.
- **Compose Files:** each file (run directory plus file paths), read-only and highlighted, at the deployed or the latest commit, with a line diff between them.
- **Env Files:** the env file and additional env files the repository holds, with keys only: values are masked. **Reveal Values** shows them to administrators, when Settings allow it (not to people reading through a permission). Each reveal is audited.
- **Services:** each service's containers with their image, the registry digest of the image in use, and their status.
- **Deployed Config:** what the last deploy ran, recorded at the deploy: the configuration `docker compose config` rendered on the Server just before `up`, the Compose files, and the env keys (repository env files and the Stack's own environment). Every environment value is masked in the rendered configuration, and values from the environment, env files and shared values are masked wherever they appear; nothing unmasked is kept. Records are sealed like other Stack settings, and each Stack keeps its last 10, listed under **Deploy History** with who deployed which commit and when. A deploy through an agent that does not render the configuration records its files only.

Core fetches the commits with the repository's account, so credentials never reach the browser. It reuses what it fetched for a minute. Counting commits behind fetches commits only, without files, from Git servers that support partial fetches (GitHub, GitLab, Gitea and Forgejo do); others may be slower. Reading the Info needs read permission on the Stack (`GET /api/stacks/{id}/git`).

### Updates, polling and webhooks

- **Image updates:** turn on **Auto update** in the Stack's settings to redeploy it when the image update check finds new images (an automatic update policy). By default only the services with new images are redeployed; **Full stack** redeploys every service but the ignored ones. **Ignore services during auto update** keeps those services' images.
- **Git polling:** polls the branch every 1–1440 minutes. With **Deploy new commits automatically** a new commit is deployed at that commit; without it, the Stack shows that a commit is available. Polling is GitOps automation of kind `stack` and takes change windows and Git-only locks like repository automation.
- **Webhooks:** with **Webhook enabled**, set a secret under Webhooks (generated, or your own of 24–256 characters, such as one a migrated webhook already sends; it is not shown again). The Git provider calls `/hooks/stack/{id}/deploy` to deploy a push to the Stack's branch at the pushed commit, or `/hooks/stack/{id}/refresh` to only record it. Authentication follows the repository's provider, or GitHub signatures or GitLab tokens when chosen. Deliveries are deduplicated; the administrator who set the secret owns the jobs. Pushes to the repository's own webhook, `/hooks/git/{repository-id}`, also deploy its Git Stacks that have webhooks on, so converted repositories keep working. Webhook triggers (`stack.deploy`) can deploy a Git Stack too.

**Links** add addresses to the Stack's page. **Image registry**: pulls and builds log in with the registry credentials saved for the Stack's Server.

### From Git repository deployments

A [Git repository deployment](GIT.md#deploying-compose-from-git) keeps working unchanged. **Convert to Git Stack** on the repository turns it into a Git Stack of the same Server, project and Compose file (`POST /api/git/repositories/{id}/convert`). A saved Stack of that project is adopted, keeping its id, environment, shared values, arguments and update policy; its editor files are replaced. The repository keeps its source settings and webhook; its GitOps automation and deploy triggers move to the Stack; nothing is deployed. Repositories a Resource Sync manages are not converted: their `[[repository]]` declarations keep deploying as before.

## Environment and shared values

The **Stack .env contents** box is the script editor: keys, values, quoted text, comments, `${VARIABLES}` and `bao://` references each have their own colour, and what a `.env` line may not hold (such as `export`) is marked. It follows the theme and text size. **Tab** moves on to the next field; press **F1** in it for the editor's own commands. Drag its lower edge to make it taller.

Stack `.env` contents accept one `KEY=value` assignment per line, with blank lines, comments and single-line quoted values. Multiline quoted values and `export` prefixes are not supported. Compose performs native `${NAME}`, default/required-value and `.env` interpolation. The application always supplies the saved `.env` contents explicitly; it does not load an implicit host `.env`.

**Shared Values** manages workspace variables and secrets for Compose. All values are encrypted at rest. Plain variables are visible to administrators; secret values are omitted from list responses and cannot be recovered through this API. Leave the secret field blank when editing to retain its value. API callers may send an explicit empty string to clear a value. Converting a secret into a visible variable requires supplying a replacement value.

A Stack that gets a secret that needs a second administrator needs their approval again whenever its content changes: see [Secrets](SECRETS.md#require-a-second-administrator).

Bind an environment name to a shared value using `PASSWORD=PRODUCTION_DB_PASSWORD`, then use `${PASSWORD}` in the Compose YAML. Bound values override matching stack `.env` values and are snapshotted when a direct job or Procedure is submitted. Updating or deleting a shared value does not modify accepted jobs. Deleting a referenced value rejects future submissions until the binding is fixed. Compose/Docker/process-control environment names are reserved, so bindings and `.env` contents cannot override the selected endpoint, project, credential directory or Compose file list.

### Bound values as files

A value that Compose puts into an environment can be read by everybody who may inspect the container. Under **Deliver**, choose
for each binding how containers get it:

| Deliver as | What a container gets | In the Compose YAML |
| --- | --- | --- |
| Variable | What `${PASSWORD}` stands for, usually an environment variable. This is the default | `environment: { DB_PASSWORD: "${PASSWORD}" }` |
| File | `/run/secrets/PASSWORD`, written into the container when it is made. It is not in its environment, but in its files on the Server's disk | `secrets: [PASSWORD]` at the service |
| File in Memory | A file `PASSWORD` in a folder that is only in the Server's memory | `volumes: ["${WMI_SECRET_FILES}:/run/secrets:ro"]` at the service |

Many images read a password from a file when a variable ends in `_FILE`, such as `POSTGRES_PASSWORD_FILE: /run/secrets/PASSWORD`.
`${PASSWORD}` is empty for a value that is delivered as a file, so it cannot reach the environment by mistake. For **File**, Core
declares the secret itself: do not add a `secrets` section of that name at the top level.

**File in Memory** needs a Server with the agent and its [directory for config files](CONFIG-FILES.md#set-it-up). Only the superuser
can read the files, unless you set **Owner of the Files in Memory** to the user and group ID the container runs as. A value
that changes is replaced in the folder within minutes. After a restart of the Server the folder is empty until the agent has
asked Core, so a container that ends without the file needs a restart policy. The folder is removed when the Stack is deleted
or no value is delivered this way any more.

A deployment makes the containers again when a value delivered as a file has changed, because they read it when they start. For a
value kept in a [backend](SECRETS.md#secrets-backends) Core cannot tell, so every deployment does. A Stack with values as files
cannot be moved to another directory, and one that runs its own commands gets variables only. Containers that are not part of a
Stack get variables.

Bound values are masked in execution output and errors, including matches split across writes. Transformed values and workload logs are not covered; Docker inspection and runtime configuration can still expose environment secrets. Execution output remains encrypted and administrator-only. The same store now supports central management, standalone container bindings and host-file Compose builds; see [Shared configuration](SHARED-CONFIGURATION.md).

## CLI options and service operations

Options are separate argument tokens, never shell commands. Enter one argument per line, using `--flag=value` for options with values:

| Scope | Supported options |
| --- | --- |
| Global | `--profile=name`, `--parallel=1` through `32`, `--compatibility` |
| Deploy | `--pull=always\|missing\|never`, `--force-recreate`, `--no-recreate`, `--no-deps`, `--wait`, `--wait-timeout=1..3600`, `--no-build`, `--quiet-pull`, `--always-recreate-deps`, `--renew-anon-volumes` |
| Host-file and Git deploy | Also `--build` for the build contexts there |
| Deploy, stop, down | `--timeout=0..600` |
| Down | `--remove-orphans` |

File/project/endpoint overrides, arbitrary subcommands, attached output, volume deletion and unsupported flags are rejected. Compose itself reports conflicting supported options. Whole-stack deploy retains the existing `up -d --remove-orphans` behavior. Service-only deploy uses `up -d --no-deps` and never adds orphan removal. Start, stop and restart can also target selected services. All service and whole-stack jobs share the endpoint/project lock, including Git-backed deployments.

## Pulling images

Compose's `up` pulls only images that are missing on the Server. A Stack that follows a moving tag such as `latest` therefore kept running the image it was first deployed with, even after a newer one was published and Image Updates reported it: Deploy found the old image under that tag and reused it.

- **Deploy** (and redeploys from Git, webhooks and Procedures) now checks each service's image first. Core asks the registry, with the Server's registry credentials, which digest the image's tag names now, and compares it with the image under that tag on the Server:
  - a newer image in the registry: Core pulls just those services (`compose pull`), then deploys, so `latest` and other moving tags deploy their newest image;
  - the cached image is the latest: it is deployed as it is, without pulling;
  - the registry cannot be reached, or the pull fails: the cached image is deployed and the log says so;
  - images pinned by digest (`@sha256:`), built images, images built or loaded on the Server without a registry digest, and references Core cannot resolve (`${VAR}`) are never pulled by this check; Compose still pulls images that are missing.

  The deploy log has one line per service with the decision, for example `web: nginx:latest has a newer image in its registry (d1 → d2); pulling it.` A Git Stack's services are checked from its running containers, because its Compose files are fetched when the deploy runs. **Recreate** and rollbacks deploy from the images on the Server and skip the check. The API's `pull: true` still pulls every image (`up --pull always`), and `local: true` never pulls.
- **Pull Images** (Stack actions, and **Pull {service}** on each service) pulls the images of the Stack, or of the chosen services, without recreating anything (`compose pull`; a service with both `image` and `build` pulls its image too). Before it starts, the dialog lists what a redeploy interrupts, each container once. It then shows each image as Compose pulls it, then a table with the image each service runs, the image its reference named before and after the pull (digest, or ID when there is none), and its state: newer image pulled, already latest, built on the Server, pinned by digest, not on the Server, skipped by Compose (not compared with its registry), or unknown. Services whose containers run an older image than the one now pulled can be recreated from there: **Recreate** deploys just those services from the images on the Server (`up --pull never --no-deps`). **Pull and Redeploy** pulls and deploys in one step.
- Pull Images is queued like other Stack actions: administrators (or people a permission raises), the Git-only lock and the per-project lock apply, and it is audited as `stack.pull` (Pull and Redeploy and Recreate as `stack.redeploy`). The last ten results of each Stack are kept; `GET /api/stacks/{id}/pull` returns the latest, or one execution's with `job=`.
- After a pull, Core checks the Server's images against their registries again, so Image Updates shows the new digest. After every deploy it compares what now runs with the digests it last found (without asking registries), so a recreated service stops showing an update straight away.
- Agents too old for automatic image updates do not know `pull` and fetch only missing images; upgrade them.

## Services, health and import

**Services** shows each service of the open Stack on two lines. The first has its name and, at the end, how long it is up and its state in words. The second has its container (a link to the container's page), its image and its published ports and, at the end, its buttons:

- **Deploy** applies the saved definition to the service, and **Pull** gets its image again.
- **Restart** when the service runs, or **Start** when none of its containers does.
- **Stop** stops its containers.
- **More** has **Ignore for Health** (or **Include in Health**) and **Logs**.

Where the list is narrow the buttons show only their icons; their names stay as tooltips and for screen readers. While the Stack has unsaved changes, or its Server cannot be reached, the first four are unavailable and the page says why.

Choose a service's name to see each of its containers with its status, image, ports and **Terminal**. With more than 10 services, **Find a Service** searches names and images. On a phone each part has its own line, and nothing scrolls sideways. The list follows the Stack's executions.

### Restart

**Restart** beside **Deploy** and **Stop** restarts every container the Stack has; **Restart** on a running service restarts that service's containers. It is an execution like the others: the same administrators or people with execute on the Stack may run it, the same change windows, approvals and Git-only locks hold it, it waits its turn behind the Stack's other work, and Activity records it.

A restart runs `docker compose restart` by the project's name. It reads no Compose file, fetches nothing from Git and applies no saved change: containers restart as they are, with a short interruption. Choose **Deploy** to apply changes. A service the Stack does not have is refused. A Stack's [Commands](#commands) do not replace Restart. An agent from before this version answers that it must be updated; nothing stops.

The **Restart** for several ticked Stacks still stops each one, then starts it. Swarm Stacks have a page of their own and restart per service there.

**Services** groups engine containers using exact `com.docker.compose.project` and `com.docker.compose.service` labels. One-off containers are excluded. It shows container names, images and states. A service is unhealthy if any discovered container is stopped or unhealthy; health checks still starting produce a starting state. Running containers without a health check count as healthy in this operational summary. Ignored services remain visible and manageable but do not affect the aggregate. With no included containers, health is unknown. This is a discovered-container view: missing or never-created services and desired replica counts are not evaluated. Use **Refresh Services** to update the view.

**Not Managed Yet** lists the Compose projects running on the **Server** chosen in its dialog, whoever started them: by hand with `docker compose`, by Komodo, by Portainer or by another tool (the list says which tool, when its labels show one). Projects that already are Stacks say so. Each other project has two ways in:

- **Take Over** adopts it as a Stack where it runs; see [Taking over a running project](#taking-over-a-running-project).
- **Supply Definition** imports it by exact project name with a Compose definition or host paths you give, then save. The server rechecks the project exists. This does not reconstruct YAML from containers and does not immediately change workloads. A later deployment can recreate services and adopt existing containers/networks according to Compose semantics.

Project name and environment remain fixed after saving; saved definitions remain unique per environment/project. Forgetting a stack leaves its containers and volumes in place.

### Taking over a running project

**Take Over** (on Not Managed Yet, or **Take Over Project** under **More** on any of the project's containers) saves a running Compose project as a Stack in place, so WeManageIt manages it fully from then on. It works for any project its containers describe, such as mailcow started by hand in `/opt/mailcow-dockerized`, a Komodo Stack in `/etc/komodo/stacks/<stack>` or a Portainer stack.

- **What it reads:** the containers' Compose labels: the project name, its Compose files in order (`com.docker.compose.project.config_files`, so several `-f` files are kept), the directory it runs from (`com.docker.compose.project.working_dir`) and its env files (`com.docker.compose.project.environment_file`, or that directory's `.env` when none is recorded). The dialog shows them before anything is saved.
- **What it saves:** a Stack of host files with the same project name, those files, a **working directory** and **host env files** (Configuration). Nothing is moved, rewritten or recreated by taking over, and no execution runs.
- **How it runs afterwards:** every deploy, pull, start, stop, service action, logs view, Tear Down and Forget works as for any Stack. Compose runs from the working directory (`--project-directory`) with the same files and env files, so relative paths, `COMPOSE_FILE` style multi-file setups and the project's `.env` keep working. A missing env file is skipped with a note.
- **Allow the directory:** the Server runs a Stack in its working directory only when it allows that directory with `WMI_STACK_DIRS` (for an agent, `install.sh --update-options --stack-dirs /opt/mailcow-dockerized`, or `ReadWritePaths=` in a drop-in such as `deploy/wemanageit-agent-stack-dirs.conf`; for Core's own engine, Core's `WMI_STACK_DIRS`). Until then, actions stop with a message naming the directory to allow. Taking over itself does not need it.
- **Portainer:** Portainer keeps its stacks' files in its own data (`/data/compose/<id>`). When Portainer runs on the same Server, Take Over maps those paths to where its data volume is on the host. When it does not, use [Import](IMPORT.md) from Portainer, or Supply Definition.
- **When it cannot:** a project whose containers do not record their Compose files, one on a Server reached over a plain Docker connection (taking over needs the agent or Core's local engine), or one with more than eight files gives the reason and points to Supply Definition.
- **Another tool still running:** when the project came from Komodo, Portainer or Coolify, the dialog warns that the tool may still manage it. Stop managing it there after taking over, or it can recreate the containers.
- **Activity:** each take over is recorded as `stack.take-over` with the project, the tool and the files.

The API is `GET /api/environments/{id}/compose-projects/{project}/take-over` (what it would save, or why it cannot: `ready` and `reason`) and `POST` to the same path (saves the Stack; 409 when it already is one or cannot be taken over). After taking over, the dialog lists the scripts it found in the project's directory (see [Commands](#commands)); none is turned on.

## Commands

Some projects deploy and update themselves with their own scripts rather than plain Compose. mailcow is the best known: it is installed with `generate_config.sh` and updated with `update.sh`, which pulls its Git repository, migrates its configuration, pulls images and recreates containers. `docker compose pull && docker compose up -d` is not the supported way to update it.

A Stack of host files with a working directory (any project you took over in place) has a **Commands** card under **Advanced** in its settings. For each of **Deploy**, **Update**, **Pull**, **Stop** and **Down** choose:

- **Compose (Default):** what WeManageIt does for any Stack.
- **Script:** a command run in the Stack's working directory, such as `./update.sh --force`, with optional environment and a timeout (30 minutes unless you set one, at most 4 hours; the execution timeout in Settings also applies).

Which action is which: **Deploy** is Deploy; **Update** is Pull and Redeploy, an automatic image update and a scheduled or Flow update that pulls first; **Pull** is Pull Images; **Stop** and **Down** are Stop and Tear Down. Start, Recreate (deploying from the images on the Server), rollbacks and any action on chosen services always use Compose, since a script runs for the whole Stack. Bulk actions, schedules, Flows, GitOps and automatic updates queue the same executions, so they run the script too, and the confirmation of a Stack whose action is a script names the command.

**Find Scripts** reads the working directory (only reads: nothing is run) and suggests what it finds: `update.sh`, `upgrade.sh`, `deploy.sh`, `install.sh`, and `Makefile` targets `update`, `upgrade` and `deploy`. A non-interactive flag (`--force`, `--yes`, `--non-interactive` and the like) is added only when the script's own text parses it; otherwise the suggestion says the script may ask questions. **Use** fills the action in; nothing is saved until you save the settings.

### How a command runs

- It runs without a shell. The first word is the program: a path inside the working directory such as `./update.sh`, an absolute path, or a program on the agent's `PATH` such as `make`. The rest are its arguments. Quotes group words and a backslash escapes a character, but variables, globs, pipes, redirects and `&&` mean nothing; put several steps in a script and run that. No other Stack field is ever put into the command.
- It runs as the agent's user in the working directory, which the Server must allow with `WMI_STACK_DIRS` as for Compose; otherwise it stops with a message naming the directory to allow. Its environment is the agent's `PATH` and `HOME`, `DOCKER_HOST` for the Server's engine, `WMI_STACK_ACTION` (deploy, update, pull, stop or down), registry credentials as Compose gets them, and the variables you set. A variable may be a `bao://` reference: it is read from OpenBao when the run is queued and shown as `[REDACTED]` in the output.
- Input is closed. A script that asks a question gets no answer, so it usually stops; when its last output looks like a question, the execution says to add its non-interactive flag.
- It is an execution like any deploy: live output, exit code, duration and who ran it, in Executions and the activity log. **Cancel** stops it with everything it started; so does its timeout. A second run for the same Stack while one runs is refused.
- Afterwards the Stack's page reads its services again, and after an Update the image update check asks the registries again, so updates the script made show at once.
- A Server with restrictions (an agent started with `-docker-restricted`, or Stack restrictions on the Server) refuses commands, since a script could do anything.
- Variables that make an interpreter or a password helper run code first are refused, such as `LD_PRELOAD`, `BASH_ENV`, `ENV`, `NODE_OPTIONS`, `RUBYOPT`, `JAVA_TOOL_OPTIONS`, `PERL5OPT`, `PYTHONSTARTUP` and any name ending in `_ASKPASS`.
- Like every execution, its saved output keeps the latest 64 KiB; earlier output is replaced by a line saying it was cut.
- A Git repository deployment of the same project cannot be converted into a Git Stack while any action is a Script: set the actions back to Compose (Default) first.

### Worked example: mailcow

1. On the agent's Server, allow mailcow's directory: `install.sh --update-options --stack-dirs /opt/mailcow-dockerized`. mailcow's `update.sh` must run as root, so the agent must run as root (the systemd service does).
2. In Compose Stacks, open **Not Managed Yet**, choose **Take Over** on `mailcowdockerized` and confirm. The dialog lists `update.sh --force` for Update.
3. Open the new Stack's settings. Under **Commands**, press **Find Scripts**, then **Use** beside Update (or set Update to **Script** and enter `./update.sh --force`). Leave Deploy, Pull, Stop and Down on Compose. Save.
4. Press **Pull Images**, then **Pull and Redeploy**: the confirmation names `./update.sh --force`, and the execution shows the script's output as it runs.

`--force` is the flag mailcow's `update.sh` documents as "Force update, do not ask questions"; WeManageIt suggests it only when the script in the directory parses it. Some of its prompts have no flag (a hostname without a subdomain, `SYSCTL_IPV6_DISABLED=1` in `mailcow.conf`): with input closed they end the run, so fix the cause and run it again. `update.sh` can also change files outside its directory; under the agent's systemd sandbox only allowed directories are writable.

### Who may set commands

A command runs any program on the Server, so changing a Stack's commands takes more than editing the Stack. Only an instance administrator acting as themselves (not raised by a workspace role, a right or a delegation) who may manage the Server and deploy the Stack may set or change them, as for Scripts that run on Server hosts. A command such as `./update.sh` is found in the working directory, so on a Stack with any Script action the same goes for changing its working directory, its source, its Compose files on the Server or its env files on the Server; on a Stack without scripts those stay ordinary settings. Moving a Stack with scripts to another Server (Move) needs the same on the Server it moves to. Each change is recorded as `stack.commands` with the old and new commands and where they run (source, working directory and files on the Server; variable names, never their values). Running a Stack whose action is a script needs only the Stack's deploy permission: the command is the one saved with the Stack when the run was queued, never one from the request. **Find Scripts** needs what changing commands needs.

### Older agents

Core sends a run with a Stack command only as a task older agents do not know, so an agent from before Stack commands refuses it with a message to upgrade it (or set the action back to Compose) and never runs Compose in its place. Runs that use Compose reach older agents as before. Find Scripts on an older agent says it predates Stack commands.


## API additions

All routes require administrator access; mutations require the normal `X-WMI-Request: 1` header.

- Stack create/update accepts `configuration` with `source`, ordered `files` (`name`, `content`), `hostFiles`, `envFile`, `bindings`, `arguments` and `ignoredServices`; lists return configuration and `version`. Updates with configuration require the current version. Legacy updates that omit configuration preserve settings and use a version read inside that request.
- Git Stacks use `source: "git"` with `git` (`repositoryId`, `branch`, `commit`, `runDirectory`, `filePaths`, `reclone`), `envFilePath` and `additionalEnvFiles` (`path`, `track`). Every source takes `links` (`label`, `url`), `prePull`, `destroyBeforeDeploy` and, for host and Git Stacks, `preBuild`; Git Stacks take `webhook` (`enabled`, `auth`: empty, `github` or `gitlab`, `forceDeploy`). Lists also return `gitCommit`, `gitLatest` and whether a webhook secret is set.
- `POST /api/stacks/{id}/webhook/secret` generates a Git Stack's webhook secret (returned once), or sets `{"secret":"…"}` (never returned).
- `POST /api/stacks` optionally accepts `import: true` to require an existing engine project.
- Host Stacks take `hostEnvFiles` (absolute paths, up to 8) and `workingDirectory` (the directory Compose runs in, allowed with `WMI_STACK_DIRS`), as Take Over saves them. `GET /api/environments/{id}/compose-projects` returns each project's `tool` when another tool's labels show one.
- Host Stacks with a working directory take `commands`: for `deploy`, `update`, `pull`, `stop` and `down`, `mode` (`compose` or `script`), `command`, `env` and `timeoutSeconds` (10 to 14400). Changing them needs an instance administrator (see [Who may set commands](#who-may-set-commands)); others get 403. `GET /api/stacks/{id}/commands` suggests commands from the working directory (`project`, `suggestions` with `action`, `command`, `file` and `note`).
- `POST /api/stacks/{id}/relocate/preview` returns what [Relocate Stack](#relocating-a-stack) would do, with `blockers` and `warnings`. `POST /api/stacks/{id}/relocate` queues it (`version`, `checksums`, `keepStopped`). `DELETE /api/stacks/{id}/relocate/old-directory` takes `path` and queues its removal. Lists return `relocatable` and `keptDirectories` (`path`, `movedAt`, `to`).
- `POST /api/stacks/{id}/{action}` optionally accepts `{"version":1,"services":["web"]}`. `action` is `validate`, `deploy`, `start`, `stop`, `restart`, `pull` or `down`. Service selection supports deploy/start/stop/restart/pull, up to 64 unique names. An empty service list targets the whole stack. Existing empty-body clients remain supported.
- `GET /api/stacks/{id}/services` returns services and aggregate health.
- `GET /api/stacks/status` returns every saved stack's state (running, partial, stopped or unknown) and latest finished deploy, listing each server's containers once; the Compose Stacks list filters and sorts on it.
- `GET /api/environments/{id}/compose-projects` returns discovered project names and counts.
- `GET /api/stack-values` lists variable values and secret metadata.
- `PUT /api/stack-values/{name}` accepts `value`, `secret`, `version` (0 creates; current version updates). Omit `value` to retain a stored secret.
- `DELETE /api/stack-values/{name}` requires `{"version":1}`.

Stack saves and shared-value mutations are transactionally audited. Stack settings and resolved bindings are included in encrypted job input. Resolved bundles are limited to 2 MiB. Cancellation/restart recovery follows [JOBS.md](JOBS.md); changes already made by Docker cannot be rolled back.

## Freeze windows

Deploy, start, stop, restart, down and Pull Images (`compose.*` executions other than validate, test and removing an old directory, so Relocate Stack too) are Deploys for [freeze windows](CHANGE-CALENDAR.md). While a freeze holds them, the confirm dialog says so, the Stack shows a **Frozen** chip, and a refused action offers Request Approval or Override Freeze. Pull and Redeploy is held the same way.

## Verification and live acceptance

Git Stack tests cover validation, the pipeline on Core's local engine and on an agent (ordered files, env files, the written environment, deploy steps, reclone, service deploys), a real HTTPS Git fetch with its files, webhook secrets and pushes, conversion and the Komodo importer's mapping. Automated checks also cover encrypted persistence, hidden/retained secrets, stale writes, shared-value snapshots, reserved arguments/environment names, project filtering, health exclusions, imports, service locks, actual subprocess arguments/temp cleanup, and agent v2 routing. An optional `TEST_COMPOSE_BINARY` check runs real `docker compose config` to verify ordered-file merging and interpolation without a daemon. A Linux-only subprocess test checks that host-file execution preserves the working directory and leaves host files intact. Browser tests use the real app API and an HTTPS Docker fixture, with the queue paused; they do not operate real containers.

`web/src/modules/stacks/landing.test.tsx` and `npm run test:browse-first` (in a browser, no Core needed) cover the list the page opens on, the editor's name and Server staying in view, discarding changes and the failed and empty states. `web/src/modules/stacks/services.test.tsx` and `npm run test:stack-services` cover the services list (30 and more services, 320px, 200% text), Restart, the `.env` editor and the drift marker.

Run `npm run test:stacks` with a fresh disposable database and the executable-mode variables documented in [PROCEDURES.md](PROCEDURES.md), plus `WMI_FIXTURE_CERT` and `WMI_FIXTURE_KEY` pointing at a disposable test certificate/key with an IP SAN for `127.0.0.1`.

Before production acceptance, upgrade a real Linux agent, deploy a host-file project with companion files, verify `.env` and shared bindings, target individual services, exclude a completed migration from health, import an existing project, and test cancellation/restart and volume preservation. These remain **CS-LIVE** in the feature checklist.
