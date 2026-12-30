# dbt Projects

**Automation → Pipelines → dbt Projects** runs existing [dbt](https://docs.getdbt.com/) projects on your own workers or Docker servers. It shows each project's models, how they depend on each other and what their last build and tests did, and lets you edit the SQL and build again.

dbt projects build into PostgreSQL.

## Importing a Project

**Import dbt Project** takes a Git repository or a folder from your computer:

- **Repository**: its address, branch and, when `dbt_project.yml` is not at the top, its folder. A private repository also needs a user and an access token, which is stored encrypted. **Pull** fetches the newest files.
- **Folder**: the browser uploads the files. Choose a folder again in the project's settings to replace them.

At most 2,000 files, 1 MiB each and 4 MiB together are kept. `target`, `dbt_packages`, `logs`, `profiles.yml` and `.env` are left out: WeManageIt writes the profile itself, from the project's settings.

| Setting | Meaning |
|---|---|
| Database | A PostgreSQL connection of the workspace. New projects start with the data tables' connection. |
| Schema | Where dbt creates its tables. |
| Runs On | The Default Docker Server, a Docker server you choose, or workers with a tag. |
| Threads, Stop After | How many models dbt builds at once, and when a run is stopped. |
| Build on a Schedule | A cron expression and time zone, optionally a dbt selection such as `tag:daily`, and whether to pull the repository first. |

Scheduled builds run as the last person who saved the project. If that person no longer has access, nothing runs and the page says why.

## The Graph

After an import, dbt reads the project and the page draws its sources, seeds, snapshots and models in the order they depend on each other. Each model shows how it is materialized and what its last build did, including how many of its tests failed. Choose one to see its file, table, tests and what it reads.

**Refresh Graph** reads the project again. The page says when files changed since the graph was read.

## Building

- **Build** runs `dbt build` for the whole project: models, seeds, snapshots and tests.
- **Build This and Downstream** builds the chosen model and everything that reads it.
- **Runs** lists each run with its results, output and time. A running one can be stopped.

One run at a time: another is refused until it ends.

## Editing

**Edit SQL** on a model, or **Files** for any file, opens the editor. **Save and Refresh Graph** saves the change and reads the graph again, so you see new dependencies and mistakes before you build.

Changes stay in WeManageIt. They lie over the repository's version until you discard them, or until the repository has the same text. WeManageIt never pushes to the repository.

## Where dbt Runs

On a Docker server dbt runs in a Python container, which installs `dbt-core` and `dbt-postgres`. A worker needs Python 3. When its Python has no dbt, the first run installs it with pip or uv into the worker user's cache, which takes about 20 seconds. Install `dbt-core` and `dbt-postgres` in the worker's Python beforehand when it cannot reach PyPI. A project with `packages.yml` also downloads its packages, so it needs the network.

Runs by people who are not instance administrators are isolated: in a sandboxed container, or in a process sandbox on a worker, which needs bubblewrap. See [Workers](WORKERS.md).

The database password reaches dbt as a secret environment variable, never in a file or the output.

## Who Can Do What

| | Viewers | Operators | Developers and workspace admins |
|---|---|---|---|
| See projects, graph, files and runs | Yes | Yes | Yes |
| Build, refresh the graph, stop a run | No | Yes | Yes |
| Import, pull, edit files and settings, delete | No | No | Yes |

## API

All paths start with `/api/workspaces/{id}/dbt-projects`.

| Method | Path | |
|---|---|---|
| GET, POST | | List, import |
| GET, PUT, DELETE | `/{project}` | Detail with graph and runs, change, delete |
| POST | `/{project}/pull` | Fetch the repository |
| GET, PUT | `/{project}/file` | `?path=`; `{path, body}`, `{path, remove}` or `{path, discard}` |
| POST | `/{project}/runs` | `{command: "build" or "parse", select, fullRefresh}` |
| GET | `/{project}/runs/{run}` | A run with its results and output |
| POST | `/{project}/runs/{run}/cancel` | Stop it |

## Verification

`TestDbtProjects` (internal/server) imports, pulls from Git, edits, schedules and builds a project through a real worker, with the real dbt when `WMI_TEST_DBT` names a Python that has it. `web/tests/dbt-projects.mjs` drives the page with the real dbt and PostgreSQL.
