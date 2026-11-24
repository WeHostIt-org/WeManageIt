# Checkouts

A **checkout** keeps a Git repository on a server, so its scripts and tools can run there. Use it to keep maintenance scripts current on every server, or to compile programs or produce files directly on the server. It covers Komodo's Repo resources; it is not compatible with Komodo's API.

A checkout pairs one of your [Git repositories](GIT.md) with a server running the agent. It also has three scripts:

- an **on-clone** script, run after the first pull;
- an **on-pull** script, run after each later pull;
- a **saved command**, run on demand or from Procedures.

## How it works

- **Fetching:** Core fetches the repository's branch or pinned commit with the repository's own account and CA, exactly as Git deployments do.
- **Sending:** Core sends the commit to the server as a tar archive (at most 1 GiB). The agent downloads it over its signed connection and writes it to `<checkouts directory>/<name>`. Servers need neither Git nor the repository's credentials.
- **Pulling:** a pull overwrites the repository's files and removes files deleted upstream. Files the scripts created, such as build outputs, stay. `.wmi-checkout.json` in the checkout records the commit and its files.
- **Running scripts:** scripts run with `sh -c` in the checkout, as the agent's user (root with the standard unit). They get the checkout's variables plus `WMI_CHECKOUT`, `WMI_COMMIT` and `WMI_REPOSITORY`. Output streams into the execution. A non-zero exit fails it.
- **What a checkout contains:** only the repository's files. There is no `.git` directory, submodules, or Git LFS content (LFS files stay pointers), and `export-ignore` paths are left out.
- **Path safety:** paths that would leave the checkout, including through symbolic links, are rejected.

Operations are executions, one at a time per checkout:

- **Clone/Pull:** fetches the current branch head (or the pinned commit), updates the server, then runs the on-clone or on-pull script. The commit is recorded when the pull and its script succeed.
- **Run:** runs the saved command, or a command typed in the dialog or sent with the API.
- **Remove From Server:** deletes the checkout directory, including build outputs. **Delete** only forgets the checkout in WeManageIt, and its files stay on the server.

Renaming a checkout or moving it to another server leaves the old copy in place. The next pull clones afresh.

## Enable checkouts on a server

Checkouts are off unless the agent is started with `-checkouts <directory>`, because their scripts run arbitrary commands on the server. Install [deploy/wemanageit-agent-checkouts.conf](../deploy/wemanageit-agent-checkouts.conf) as `/etc/systemd/system/wemanageit-agent.service.d/checkouts.conf`, then run `systemctl daemon-reload && systemctl restart wemanageit-agent`. Upgrade the agent with Core first; older agents report that they predate checkouts.

Scripts inherit the unit's sandbox and can write only below `/var/lib/wemanageit-agent`. Add `ReadWritePaths=` lines to the drop-in for anything else they must change, such as `/opt/tools`. Kubernetes agents and Docker engines connected directly cannot hold checkouts.

## Using checkouts

1. Add the repository under **Integrations → Git Repositories**. A Compose file and deployment are optional.
2. Open **Automation → Checkouts → New Checkout**. Choose a name (also the directory name), the repository, the server, scripts and variables (`NAME=value` lines, stored encrypted).
3. Click **Clone**. The execution shows the fetch, the transfer and the script's output.

**Procedures** have **Pull checkout on its Server** and **Run a checkout's saved command** steps. Steps choose checkouts directly or by their server's tags, so a Procedure can update and run a tool across many servers. Schedules can run those Procedures. Checkouts also appear in **Infrastructure → Inventory**, with tags, descriptions and quick links.

## API

All checkout routes are for administrators.

- `GET /api/checkouts`
- `POST /api/checkouts`, `PUT /api/checkouts/{id}` (current `version` required) and `DELETE /api/checkouts/{id}`. Fields: `name`, `repositoryId`, `environmentId` or `builderId`, `onClone`, `onPull`, `command` and `env`.
- `POST /api/checkouts/{id}/pull`, `/run` (optional `{"command": "…"}`) and `/remove` queue executions (202).

See the [OpenAPI contract](openapi.json). With the CLI, use for example `wmi call queueCheckoutOperation <id> pull --wait`.

## On Build runners and from webhooks

A checkout can run on a [Build Runner](BUILDERS.md) instead of one server. Each pull or run then takes a server from the Build Runner, clones afresh (running the on-clone script), runs the command for **Run**, and removes the directory. Several can run at once across the Build Runner.

A Git webhook with the **Pull checkout** action pulls the pushed commit (see [WEBHOOKS.md](WEBHOOKS.md)). On a Build Runner with a saved command, each push runs that command after the fresh clone, which makes a checkout a small CI job.

## Not included

- **Repository history on the server:** checkouts carry no Git history, and changes made on the server are not pushed back.

## Verification

- `internal/agent` covers the agent side:
  - `TestExtractCheckout`: traversal, absolute paths, forged manifests and escaping or absolute links are refused, and executable bits are kept.
  - `TestCheckoutsThroughAgent` runs a real enrolled agent and checks:
    - checkouts disabled without `-checkouts`;
    - clone with the on-clone script, its variables and outputs;
    - pull removing deleted files and keeping outputs;
    - a failing command's status, removal and invalid names.
- `internal/server` `TestCheckouts` runs a private repository over HTTPS, the full server over TLS and a real agent. It covers:
  - validation and access;
  - clone, saved and ad-hoc commands, and pull to a new commit;
  - a Procedure pulling by server tag, then running;
  - Resources, version conflicts, removal, and the repository deletion guard.
- `web/tests/checkouts.mjs` (`npm run test:checkouts`) drives the agent binary behind a TLS proxy and a repository served by `git http-backend`. It covers:
  - the form;
  - clone, run and pull;
  - Procedure steps;
  - removal, deletion and the mobile layout.

Live acceptance (`CHK-LIVE`) still requires Linux servers with the systemd drop-in, large repositories, long-running builds, and agents reconnecting during a transfer.

## Desktop app

The desktop app shows Checkouts as the web does: New Checkout, Edit, Pull, Run and Edit Details are native, and variable values are never shown. Removing a checkout or its files opens the page in the browser, because it is for good.
