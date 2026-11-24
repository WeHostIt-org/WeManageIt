# Image builds

**Automation → Image Builds** turn source into Docker images, and can push them to your [registries](REGISTRIES.md). It covers Komodo's Build resources; it is not compatible with Komodo's API.

## Sources

| Source | Context | Use it for |
|---|---|---|
| **Git repository** | A directory of a saved [Git repository](GIT.md) (`.` or a subdirectory), with the Dockerfile path relative to it | Application images built from your code |
| **Dockerfile written here** | An empty context, with a Dockerfile you write in WeManageIt | Small images derived from others, built only from remote sources |
| **Context on the server** | An absolute directory on the build server, with the Dockerfile path relative to it | Sources that already live on the server, such as a [checkout](CHECKOUTS.md) |

For Git builds:

- **Branch and commit:** a build follows the repository's branch or pinned commit. Set **Branch** to follow another branch, or **Pinned commit** (a full SHA) to build one exact commit.
- **How Core fetches:** Core fetches the commit with the repository's account and CA, as Git deployments do, and sends it as an archive. Build hosts need neither Git nor the credentials.

## Where builds run

A build runs on the environment you choose:

- **Docker engines connected directly** (the local socket or Docker over TLS): Core runs the docker CLI against the engine. The Core image includes the CLI and Buildx. Contexts on the server need the local socket, where Core is the host.
- **Build runners:** a pool of servers, where each build takes the least busy one, or temporary AWS instances started for each build. Builds on a Build Runner push their images. See [Build runners](BUILDERS.md).
- **Servers running the agent:** the agent builds with the server's own docker CLI. Builds are off unless the agent is started with `-builds`, because pre-build commands run there as the agent's user. With the Ansible role, set `wemanageit_agent_builds: true`; by hand, add `-builds` to ExecStart in a systemd drop-in (see [AGENT-SETUP.md](AGENT-SETUP.md)). Upgrade agents with Core first.

## Settings

| Setting | Effect |
|---|---|
| Builder | `docker buildx build` (default) or `docker build`. The classic builder runs with BuildKit enabled so secrets work. |
| Image and tags | The image (such as `registry.example.org/team/app`) and its tags. Tags may use `{number}` (the build number), `{commit}` (12-character SHA), `{branch}` and `{date}` (UTC, YYYYMMDD). The default is `latest` and `{number}`. |
| Push | Push every tag after building, with the registry credentials that match the image host and the build environment. Buildx pushes directly; `docker build` pushes each tag afterwards. Without push, the image is loaded into the build host's engine. |
| Build arguments | `--build-arg NAME=value` for each line. |
| Build secrets | `--secret id=…`, for `RUN --mount=type=secret,id=…`. Values are encrypted and write-only: the page and API list only their names, and a build passes them to docker through its environment, never as arguments or in the output. |
| Labels | `--label key=value`. Every build also adds `org.opencontainers.image.created`, and `org.opencontainers.image.revision` for Git builds. |
| Extra flags | Any other flags, one per line, such as `--platform=linux/amd64,linux/arm64`, `--target=release` or `--no-cache`. Flags that the settings above control (`--push`, `--load`, `--output`, `--tag`, `--file`, `--secret`, `--build-arg`, `--label`, `--builder`, `--iidfile`, `--metadata-file`) are refused. |
| Pre-build command | Runs with `sh -c` in the context on the build host before the build, such as `make assets`. |

Each run is an execution with the build's output. Cancelling the execution stops the build. A build runs once at a time: starting it while it runs is refused.

## Triggers

- **Manually:** **Build** on the page (**New Build** creates one), or `POST /api/builds/{id}/run`.
- **Procedures:** the **Build an image** step, chosen directly or by the environment's tags.
- **Git webhooks:** a trigger with the **Build image** action builds each pushed commit (see [WEBHOOKS.md](WEBHOOKS.md)). If another push arrives while an earlier build from the trigger is queued or running, that build is cancelled, so rapid pushes end with one build of the newest commit.

## API

All build routes are for administrators.

- `GET /api/builds`
- `POST /api/builds`, `PUT /api/builds/{id}` (current `version`) and `DELETE /api/builds/{id}`.
- `POST /api/builds/{id}/run` returns 202 Job, or 409 while the build runs.

Fields: `name`, `environmentId` or `builderId`, `source` (`git`, `inline` or `host`), `repositoryId`, `branch`, `commit`, `context`, `dockerfile`, `dockerfileContent`, `builder`, `args`, `secrets` (an empty value keeps the saved one; omit a name to remove it), `labels`, `flags`, `preBuild`, `image`, `tags` and `push`. See the [OpenAPI contract](openapi.json).

## Not included

- **Deploying from a build (WMI-0034):** deploy the pushed image from Compose stacks, containers or [image updates](IMAGE-UPDATES.md).
- **Shared variables in build settings (WMI-0210).**

## Verification

- `internal/imagebuild` tests run builds against a stand-in docker. They check:
  - Buildx and classic commands, push behaviour, secrets passed only through the environment, and inline Dockerfiles;
  - failures, and validation of contexts, Dockerfile paths, images, flags, arguments and secrets.
- `internal/agent` `TestBuildsThroughAgent` builds through a real enrolled agent. It checks:
  - the disabled message;
  - a source archive downloaded from Core and extracted, the server's socket, registry credentials and secrets;
  - a context on the server, and mismatched sources refused.
- `internal/server` `TestImageBuilds` uses a Git repository over HTTPS and the full server with a stand-in docker. It covers:
  - validation;
  - a Git build with every setting, registry credentials, numbering and tag templates, and secrets kept write-only;
  - the classic builder pushing each tag, inline and server-side contexts;
  - cancellation and refused concurrent runs, and a Procedure step;
  - webhooks cancelling an older build for the newest commit, the repository deletion guard, and Resources.
- `web/tests/builds.mjs` (`npm run test:builds`) covers:
  - the form with tag and flag validation, and secrets kept on edit;
  - a run's progress, the Procedure action, Resources, the mobile layout and deletion.

Live acceptance (`BUILD-LIVE`) still requires:

- real Docker engines and agents, with Buildx multi-platform builds and BuildKit secrets;
- pushes to Docker Hub, GHCR and private registries;
- webhook bursts from real providers.

## Desktop app

The desktop app shows Image Builds as the web does: New Build, Edit, Build and Edit Details are native, and build secrets are never shown (saved ones are kept when left empty). Delete opens the page in the browser, because it removes the build for good.
