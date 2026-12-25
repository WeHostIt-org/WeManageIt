# Versions, Git sync and promotion

Delivery moves a workspace's **definitions** (its Actions, Flows, Apps, HTTP routes, Schedules, event Triggers and the shared variables) between versions, Git, forks, workspaces and instances. Each move goes through the workspace's protection rules and tests. The pages are under **Automation**: *Versions*, *Changes & Promotion* and *Delivery Settings*.

## Definitions

Definitions use one format everywhere: Git, `wmi sync`, the VS Code extension, MCP and promotions.

```text
actions/report.yaml        name, runtime, settings, … and scriptFile: report.py
actions/report.py          the script
flows/nightly.yaml         name and definition (OpenFlow)
apps/dashboard/app.yaml    the App's settings; its files under apps/dashboard/files/
routes/hello.yaml          method, path, mode, auth, and the action or flow it runs
schedules/nightly.yaml     expression or runAt, enabled, args, and what it runs
triggers/inbox.yaml        kind, config, secret, argument, and what it runs
variables.yaml             shared variables; secrets by name only
variables.prod.yaml        values for one environment, over variables.yaml
```

Items refer to each other **by name** (`action: report`, a Flow step's `path: report`), never by ID. A container Action's Docker server is named (`settings.environment`). Settings a file leaves out keep Core's defaults; for example, an Action's inputs are inferred from its script. Secret values are never exported: `variables.yaml` lists a secret with `secret: true` and no value. The target keeps its own value, and promotions say when one is missing.

**Path prefixes.** HTTP route paths, App paths and SMTP trigger addresses are unique across an instance. A workspace's **path prefix** (Delivery Settings) keeps its copies apart: with prefix `dev`, the route `/hello` is served at `/r/dev/hello`, the App `dash` at `/apps/dev-dash`, and the address `orders` becomes `dev-orders`. Definitions leave the prefix out, so the same files apply to every workspace. Forks get a prefix from their name.

Static route files (uploaded with a static HTTP route) are not part of definitions.

## Versions

Every deployment keeps a version of what changed: saving an Action, Flow, App, route, Schedule or Trigger, or a shared variable. It records the deploy message (from the Action deploy message, `X-WMI-Message` on API calls, the Git commit, or the promotion), the author and the time. Saving with no change keeps no version.

**Automation → Versions** lists them per workspace. **Compare or Redeploy** shows the difference with the version before, or with what is deployed now. **Redeploy** makes an earlier version current again, as a new version, under the workspace's protection. Variables keep their value history; secret values are never shown, only a fingerprint of each change, made with a key so that nobody can test guesses against it, and a redeploy restores the earlier secret.

`wmi versions list|diff|redeploy`, `/api/item-versions`.

## Git sync

In **Delivery Settings → Git Sync**, choose a repository (from **Integrations → Git Repositories**) and a directory:

- **Commit each deployment to Git:** a deployment commits the workspace's definitions to the branch, replacing the owned directories (`actions/`, `flows/`, `apps/`, `routes/`, `schedules/`, `triggers/`, `variables.yaml`) and keeping everything else. Deployments made within two seconds share one commit. The message lists the versions with their messages; the author is whoever deployed.
- **Deploy new commits:** Core polls the branch (every 60 seconds by default), or deploys at once when the repository calls the **webhook URL** shown there. Commits it made itself are not deployed back. **Preview a Pull** shows what a pull would change.
- **Delete items removed from Git** (prune).

Pulls and promotions apply item by item: one item's error is reported (status *partial*) and the others still apply. Git deploys into a protected workspace as a promotion would.

### Credentials: GitHub Apps and GitLab project access tokens

Besides a username and token, Git accounts can be:

- a **GitHub App** installation (*kind* `github-app`: app ID, installation ID, private key). Core signs a JWT and mints a one-hour installation token whenever it needs one, and caches it until five minutes before it expires. For GitHub Enterprise Server the API is `https://<host>/api/v3` (or set *API*).
- a **managed GitLab project access token** (*kind* `gitlab-project`: project ID or path, and a token allowed to manage the project's access tokens). Core creates a project access token with `read_repository` and `write_repository` for 30 days, and rotates it when fewer than seven days remain. Only that project token is used for Git.

## Forks

**Delivery Settings → Forks → Create Fork** copies a workspace into a new one. The fork's Routes, Schedules and Triggers start disabled, so a fork does not answer production traffic or events, and its paths carry its prefix. The fork is paired with its parent: its changes go back by **promotion**, with review. **Forks** shows how each item changed in the fork and in the parent since forking, and flags conflicts. **Update From** (with the parent's name) takes the parent's changes the fork did not make and lists conflicts for you to resolve. A workspace can forbid forks.

## Promotion

**Changes & Promotion → Promote Changes** compares the workspace with its paired production workspace (or any other, or a workspace on another instance) and lists the items that differ. Choose items: what they need comes with them when it differs in the target (the Actions a Flow runs, what a route, Schedule or Trigger starts). Each item shows its difference with the target, its tests and notes such as secrets the target lacks. Choose the **identity** the promoted routes, Schedules and Triggers run as in the target (an active administrator), and request it.

A request snapshots the items and the target's state. Reviewers (not the requester) approve or reject. **Apply** deploys it once:

- the target's required approvals are given;
- with *require tests*, each item's tests passed for exactly the content being promoted;
- the target has not changed since the request (**drift**). Otherwise *Refresh* takes the current source and target, and reviews start over;
- no promoted Flow has steps **mocked in tests**. A mocked step returns its pinned result in test runs, so those tests did not exercise it. Turn the mocks off first.

The review shows three separate stages: the request, the reviews, and whether the promotion was applied. **Approving does not apply anything.** After applying, the status is *applied*; *partial* when some items applied and others failed, so the target now mixes old and new versions; or *failed* when nothing applied. Promotions do not roll back automatically: redeploy earlier versions from **Versions** in the target, or promote them again.

The target's bypass users may apply before approvals and tests (audited), never with drift. Promotions are a separate step from deploying a draft: a promotion deploys what is already deployed in the source.

### Other instances

Add an instance under **Other Instances to Promote to**, with an administrator's API key there. The key is checked before it is saved. Promotions to it compare with its workspace's definitions, need the approvals and tests set for that instance here, and apply through its API as the key's user. A protected workspace there accepts them only when that user is one of its bypass users.

## Protection and rules

Delivery Settings hold a workspace's rules:

- **Promotes to:** pairs a development workspace with its production one.
- **Protected:** items change only by promotion or Git. Direct saves, deletes, moves and deploys are refused, and the page shows *Production* with a lock. **Bypass users** (and groups) may still change it, audited (`delivery.protection.bypass`); when any are set, only they can change the rules.
- **Approvals** and **passing tests** for promotions into it.
- **No forks**, **no apps open to anyone** (members-only Apps), **no public links to runs**.

## Tests (CI)

A **test** is an Action associated with an item. Name it in the test's script, for example `// wmi:test flow/nightly`, or add it under **Delivery Settings → Tests**. After each deployment of the item, its tests run with `kind`, `name`, `version` and `workspace`; the latest result per test shows there and on promotions. A test passes when its run succeeds.

## Local development

```sh
wmi init ./automation          # editor schemas, Deno types, an example Action
wmi sync pull ./automation --workspace Development
wmi lint ./automation          # offline; --server also checks against Core
wmi sync diff ./automation --workspace Development
wmi sync push ./automation --workspace Development --env dev --message "Add totals"
wmi promote request --from Development --item flow/nightly --message "Release 12"
```

The [VS Code extension](../clients/vscode/README.md) validates definitions as you save, pulls and deploys, and runs Actions from their scripts. AI tools use the same definitions through [MCP](MCP.md).

## API

`/api/item-versions`, `/api/workspaces/{id}/delivery`, `/api/workspaces/{id}/definitions`, `/api/workspaces/{id}/git/{push,pull,plan}`, `/api/workspaces/{id}/fork`, `/api/promotions`, `/api/remote-instances`, `/api/ci-tests`, `/api/ci-results`, `/api/jobs/{id}/links` and the public `/hooks/workspace-git/{id}` and `/run-links/{token}`. See the [OpenAPI contract](openapi.json).

## Desktop app

The desktop app shows Versions, Changes & Promotion and Delivery Settings as the web does, natively: comparing and redeploying versions, reviewing, approving, rejecting and applying promotions, Promote Changes with its preview, adding remote instances (their key is typed once and never shown), the promotion, protection and Git settings with Preview a Pull, Pull Now and Commit Now, forks and their updates, and adding tests. Removing a remote instance and removing a test open the browser.
