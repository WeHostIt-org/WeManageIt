# Releases and images

GitLab CI builds these images and publishes them to the project's container registry:

| Image | What it is |
|---|---|
| `$CI_REGISTRY_IMAGE/server` | Core: the API, web app and background workers. It includes git, Deno (for Actions), and the docker CLI with Compose and Buildx (for stacks and builds). |
| `$CI_REGISTRY_IMAGE/agent` | The agent for Docker hosts (with the Docker socket mounted, see [Agent setup](AGENT-SETUP.md#docker-container)) and Kubernetes clusters (`deploy/kubernetes-agent.yaml`). It includes the docker CLI with Compose and Buildx, and a shell. |
| `$CI_REGISTRY_IMAGE/runner` | The bundled runner, for scripts set to run on WeManageIt ([Workers](WORKERS.md#the-bundled-runner)). |
| `$CI_REGISTRY_IMAGE/wemonitorit` | WeMonitorIt, the Status edition of WeManageIt ([Editions](EDITIONS.md), [Installing WeMonitorIt](WEMONITORIT.md)): the same Core, which runs `WMI_EDITION=status` unless told otherwise, without Trivy, Helm, kubectl and omnictl. |
| `$CI_REGISTRY_IMAGE/weobserveit` | WeObserveIt, the Observe edition of WeManageIt ([Installing WeObserveIt](WEOBSERVEIT.md)): the same Core, which runs `WMI_EDITION=observe` unless told otherwise, without Trivy, Helm, kubectl and omnictl. |
| `$CI_REGISTRY_IMAGE/wesecureit` | WeSecureIt, the Vulnerabilities edition of WeManageIt ([Installing WeSecureIt](WESECUREIT.md)): the same Core, which runs `WMI_EDITION=vulnerabilities` unless told otherwise, with Trivy (its scans) and without Helm, kubectl and omnictl. |
| `$CI_REGISTRY_IMAGE/werecoverit` | WeRecoverIt, the Backup edition of WeManageIt ([Installing WeRecoverIt](WERECOVERIT.md)): the same Core, which runs `WMI_EDITION=backup` unless told otherwise, without Trivy, Helm, kubectl and omnictl. Backups run on the `agent` image, which carries restic and rclone. |

Each standalone app's image is built from the server's `Dockerfile` to its `edition` target (`edition-scanner` for WeSecureIt, which adds Trivy), with the app's edition baked in as the default (`scripts/image-args.sh` holds the list; `EDITION_IMAGES` in `.gitlab-ci.yml` names the apps CI publishes). Every image is released together, under one version and one signed manifest.

When the registry address includes the default HTTPS port (`registry.example.org:443`), the release job drops `:443` from the image names, because BuildKit cannot match credentials saved under that spelling. All are built for `linux/amd64` and `linux/arm64`. Each release is tagged with its full version, such as `1.4.2`, and also `1.4`, `1` and `latest`. `latest` (what `compose.yaml` uses) can be [upgraded in the app](UPGRADES.md#in-app-upgrades); pin a full version or a major version (`:1`) when you upgrade by hand instead. Run agents at the same version as Core.

`wmi version` and `wemanageit-agent -version` report the running version (`GET /healthz` answers only `{"status":"ok"}`, so anonymous callers do not learn it). **Settings → Updates & Platform → Versions** shows Core's and every agent's version and whether a newer release is out, read from the project's release feed (while the project is private, the feed needs an access token there; see [Upgrades](UPGRADES.md)); [Upgrades](UPGRADES.md) describes upgrading Core and then agents one at a time, with a backup and readiness checks. Local builds report `dev`. Branch builds of the binaries report `0.0.0-git.<commit>`.

## When a release happens

Every pipeline on the default branch runs the **release** job after the build and test stages pass:

1. It finds the highest `v*` tag in the commit's history and lists the commits since then (merge commits are skipped; their branches' commits count).
2. It decides the next version:
   - The first release is **1.0.0**.
   - **Major** (2.0.0) when a commit is marked as breaking: `BREAKING CHANGE` in its message, a Conventional Commits `!` (`feat!: …`), a subject starting with `Breaking:`, or `[major]`.
   - **Minor** (1.1.0) when a commit adds a feature: a subject starting with Add, Implement, Introduce, Support, Enable or Allow, a `feat:` prefix, or `[minor]`.
   - **Patch** (1.0.1) for any other change: fixes, updates, refactoring, dependency bumps, or `[patch]`.
   - The largest bump among the commits wins.

   A commit with several changes brings a file in `changelog/` that lists them ([Contributing](../CONTRIBUTING.md#commit-messages)). The changelog and the release's description then show that file's lines in place of the commit's subject, and a feature in it asks for a minor release. A file named after a commit, such as `changelog/0e2082d9.md`, does the same for a commit that is already merged. Editing a file corrects the changelog at the next release.
3. Only commits that change shipped files count: the Go server, agent and CLI sources, the web app, `go.mod`/`go.sum`, the Dockerfiles, `.dockerignore` and the server image's entrypoint (`scripts/wmi-entrypoint.sh`). When a merge only changes documentation, tests, CI, client libraries, integrations or deployment examples, nothing is released; the in-app Wiki, built from `docs/`, picks such changes up with the next release. `[skip release]` in a commit message leaves that commit out.
4. It builds every image natively and smoke-tests it. The image's `wmi version` must report the new version, and the server is started against PostgreSQL and Valkey (the same pinned image, password file, no persistence and `noeviction` as `compose.yaml`) and must answer `/healthz`. The server starts as Compose starts it: from password files owned by root with mode 0600, which Core, running as uid 10001, must read through the entrypoint's private copy while the original stays unchanged. A standalone app's image must also run its own edition (`GET /api/auth/status`) and leave out the full image's Trivy, Helm, kubectl and omnictl, except Trivy in WeSecureIt's, whose `trivy --version` must answer. Then it builds every image for every platform and pushes them.
5. It creates the GitLab release `WeManageIt <version>`, which also creates the `v<version>` tag at that commit. The release description has:
   - a summary (the kind of release and what it contains);
   - the image names and tags;
   - upgrade notes;
   - the changelog, grouped into breaking changes, features, fixes and improvements, and documentation, tests and tooling, with links to the commits.

6. It commits the full changelog (every release, rebuilt from the tags) as [`CHANGELOG.md`](../CHANGELOG.md) on the default branch, in one commit named `Update the changelog for WeManageIt <version> [skip ci] [skip release]`. GitLab links the file from the project page as **Changelog**. The commit starts no pipeline and is left out of the next release. It needs `RELEASE_TOKEN`, with permission to push to the default branch; without it, or when GitLab refuses the commit, the job says so and the release still succeeds. Running the job again commits it. `staging` receives the file the next time the default branch is merged into it. The in-app Wiki shows it as **Release Notes**, without the commit links. The job puts the new file in place before it builds the images, so a version's Wiki has its own notes, and so does the website.

The job also saves `RELEASE_NOTES.md`, the full `CHANGELOG.md` and `release.env` as artifacts. It runs one at a time (`resource_group: release`). If an older commit's pipeline finishes after a newer release, it is skipped rather than released twice.

To decide the bump yourself, run a pipeline on the default branch with the CI/CD variable `RELEASE_BUMP` set to `patch`, `minor` or `major`. To write commits that release cleanly, start their subjects with a verb such as Add or Fix. Mark incompatible changes explicitly, because nothing else produces a major release.

## Check a release

Everything a release contains is signed with one key. Its public half is [`internal/releasekey/release-signing.pub`](https://github.com/WeHostIt-org/WeManageIt/blob/main/internal/releasekey/release-signing.pub) in the public GitHub repository; get it once, and keep it. The checks use [cosign](https://docs.sigstore.dev/cosign/system_config/installation/). `--insecure-ignore-tlog=true` only means that the signatures are not in a public log; the signature itself is checked.

**The installer**, with `wemanageit-install.sh.sig` beside it:

```sh
cosign verify-blob --key release-signing.pub --insecure-ignore-tlog=true \
  --signature wemanageit-install.sh.sig wemanageit-install.sh
```

A verified installer names each image by its digest, so Docker only runs the images that belong to it.

**The packages**, with `SHA256SUMS` and `SHA256SUMS.sig`:

```sh
cosign verify-blob --key release-signing.pub --insecure-ignore-tlog=true \
  --signature SHA256SUMS.sig SHA256SUMS
sha256sum --ignore-missing -c SHA256SUMS
```

**An image**, with the digest from the release notes:

```sh
cosign verify --key release-signing.pub --insecure-ignore-tlog=true \
  registry.example.com/wemanageit/server@sha256:...
```

**What is in an image, and how it was built.** Each image has a software bill of materials (SPDX) and build provenance (SLSA) attached. They lie under the signed digest, so checking the image checks them too:

```sh
docker buildx imagetools inspect registry.example.com/wemanageit/server@sha256:... --format "{{ json .SBOM }}"
docker buildx imagetools inspect registry.example.com/wemanageit/server@sha256:... --format "{{ json .Provenance }}"
```

The installer and packages are made by `scripts/release-files.sh` and kept as artifacts of the release job under `release/files`. The job uploads them nowhere and does not attach them to the release, so whoever hands them out must give the `.sig` files along. Releases made before these files existed have signed images only.

**What the attestations say.** The bill of materials lists the packages in the image. The provenance is the shortest form (`mode=min`): the builder, the time, the base images by digest and the platform. It leaves out the build arguments and the build steps. The labels on an image name its commit and the project it was built in.

## Pipeline

- **Every branch:**
  - builds the web app, agent binaries and CLI binaries;
  - runs the Go, client and integration tests;
  - builds every image (server, agent, runner and the standalone apps') for `linux/amd64` and runs the same smoke tests, by hand on unprotected branches. Nothing is pushed;
  - builds the website's docs bundle (the `docs-bundle` job), so a change that would break it shows up before it is merged.
- **Default branch:** runs the release job described above, then publishes the release's docs to the website (see [Docs on the website](#docs-on-the-website)) and runs container scanning of the released `server:latest`, `agent:latest`, `runner:latest`, `wemonitorit:latest`, `weobserveit:latest`, `wesecureit:latest` and `werecoverit:latest`.
- SAST, secret detection and dependency scanning run as before. The Auto DevOps template was replaced by these explicit security templates. Its own build and Kubernetes deploy jobs would have built a third image and needed a cluster.
- Tag pipelines are skipped, because the release job creates the tags.

## Docs health

Every pipeline checks that the documentation still matches the app, in the `web-checks` job. It reads files only and takes a few seconds:

| Check | Finds |
| --- | --- |
| Links and pictures | A link to a file or heading that does not exist, and a missing picture, in every document |
| Wiki | A document without a title, an opening paragraph or a place in the Wiki (`web/src/modules/wiki/catalog-spec.json`), and a place without a document |
| API routes | An `/api` route in the text that the API contract does not have, or that does not answer the method named |
| Pages and Settings | A page link or a path in Settings, written in bold with arrows, that does not exist |
| Titles | A Settings category or card whose title is not Title Case |
| Checklist | Wrong, repeated or retired ids in the feature checklist, a built group without a document, and counts written by hand |
| Tables | A number of tables written into the [tenancy](TENANCY.md#table-inventory) document |
| Rows | A table row with more or fewer cells than its heading, or outside any table, except in designs |
| README | A workspace of the switcher that the README does not describe |
| Registries | A page that opens nothing or shares its section, a section Core names that is no page, a right that is not described, not documented or names a route that does not exist, and an add-on missing from [Add-ons](ADDONS.md) |

Anything it finds fails the job. The merge request lists each finding under **Code Quality**, with its file and line. To run it before you push:

```sh
cd web
npm run docs:health
```

It also prints how many items of the [feature checklist](FEATURE-CHECKLIST.md) are implemented and remaining in each area. The file itself holds no counts, so branches that add items do not conflict over them: add the item, and there is nothing to recount. The same goes for the tables in the tenancy inventory, which are counted from `internal/tenancy/registry.go`.

A route or setting of another product that looks like WeManageIt's own is listed in `elsewhere` in `web/scripts/docs-health.mjs`.

## Docs on the website

The website, a project of its own (`WEBSITE_PROJECT`), shows the same pages as the in-app Wiki, for the released version. It reads them from its own `wiki/` folder, which each release updates:

1. After the release job, the **publish-docs** job builds the docs bundle for the new version (`npm run docs:bundle` in `web/`): `manifest.json`, with the version, commit and the Wiki's sections and pages in the Wiki's order, and `pages/<slug>.md`, each document's Markdown unchanged. The [comparison with Grafana](GRAFANA-COMPARISON.md) is the one page made in the pipeline: the `grafana-comparison` job measures the version being released, and its page takes the place of the copy in the source.
2. It commits the bundle to the `main` branch of the website's project (`WEBSITE_PROJECT`) as one commit, `Update docs to WeManageIt v<version>`, so `wiki/` matches the bundle exactly: new pages are added, changed ones updated and ones the Wiki no longer has deleted.

When nothing was released, the job does nothing, so a documentation-only change reaches the website with the next release, as it reaches the in-app Wiki.

Which documents are shown, in which sections and order, is `web/src/modules/wiki/catalog-spec.json`. The Wiki, the command palette's index and the website's bundle all read it, so a document left out of the Wiki is never published either. Each section's line on the Wiki's home is its `description` there: at most 90 characters, about what its documents cover.

**Pages that stay off the website.** An entry with `"published": false` is in the in-app Wiki but not in the bundle: neither its text, title and summary nor a link to it. On the pages that are published, a link to it becomes plain text. Remove the marker to publish the page with the next release. The installation, demo, support and migration pages have it until their owner decides otherwise.

The job needs two CI/CD variables: `WEBSITE_PROJECT`, the website's project such as `group/website`, and `WEBSITE_DOCS_TOKEN`: a project access token created on the website repository, with the `api` scope and a role that can push to `main` (Developer, or Maintainer if `main` is protected against Developers). Make the variable masked and protected. Without it the job prints that the docs were not published and succeeds.

To see what a publish would change, build the bundle and run the publish script with `DOCS_PUBLISH_DRY_RUN=1`; it lists each file it would create, update or delete and commits nothing (with `WEBSITE_DOCS_TOKEN` set it compares against the website's current `wiki/`, without it every file is planned as new):

```sh
cd web
VERSION=1.22.1 npm run docs:bundle
DOCS_PUBLISH_DRY_RUN=1 VERSION=1.22.1 npm run docs:publish
```

## Where a build comes from

The source names no registry, release feed or plugin catalog. One build-time setting does, and it is empty unless whoever builds gives it:

```sh
docker build --build-arg VERSION=1.4.2 \
  --build-arg ORIGIN=images=registry.example.com/wemanageit,feed=https://git.example.com/api/v4/projects/1/releases/permalink/latest,plugins=https://git.example.com/catalog/v3/index.json .
```

| Name | What it is | Without it |
|---|---|---|
| `images` | The registry path of the images | The install command for an agent in Docker needs `WMI_AGENT_IMAGE` on Core |
| `feed` | The address of the latest release | A new installation checks for no updates until an address is saved under **Settings → Updates & Platform → Versions** |
| `plugins` | The official plugin catalog's index | A new installation lists no official plugins until `WMI_OFFICIAL_CATALOG_URL` is set |

The release job fills in `images` and `feed` from its own project, and `plugins` from the CI/CD variable `OFFICIAL_CATALOG_URL`. `scripts/package-server.sh` takes the same value as `WMI_ORIGIN`. Installations keep the feed and catalog they already saved.

## Runner and token requirements

- The image jobs use Docker-in-Docker (`docker:28-dind`), so the runner must allow privileged containers. arm64 images are built with QEMU emulation, set up by the job (`tonistiigi/binfmt`).
- The release job publishes with the job token. If your GitLab version or project settings do not let the job token create releases and tags, add a masked CI/CD variable `RELEASE_TOKEN`: a project access token with the `api` scope and the Maintainer role. Protected tags matching `v*` also need that token. Committing `CHANGELOG.md` after a release always needs it, and the default branch's protection must allow the token's role to push.
- The publish-docs job commits to the website repository with `WEBSITE_DOCS_TOKEN` (see [Docs on the website](#docs-on-the-website)).
- Set `IMAGE_PLATFORMS` to change the platforms, for example `linux/amd64` alone for faster releases.
- The release job signs the server, agent and runner images and the release's image digests (the signed manifest names all three) with cosign (`COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD` in the protected `release` environment). In-app upgrades install only signed digests; check a runner image with `cosign verify --key release-signing.pub --insecure-ignore-tlog=true <runner image>@<digest>` from the release notes. See [security/04-release-integrity.md](security/04-release-integrity.md) for the key and the GitLab settings.

## Using the images

WeManageIt's images are in the public registry `registry.wehostit.org/wehostit_staff/wemanageit`, which needs no login. For images from a private registry of your own, put its address in its place and run `docker login` first.

Core with Docker Compose: `compose.yaml` runs `$WMI_REGISTRY/server:$WMI_TAG` and PostgreSQL. With no `WMI_TAG` that is `:latest`, which can be [upgraded in the app](UPGRADES.md#in-app-upgrades):

```sh
echo 'WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit' >> .env
docker compose pull app && docker compose up -d
```

When the image names in your registry start with a prefix (`<registry>/wemanageit-server` instead of `<registry>/server`), also set `WMI_IMAGE_PREFIX`, here to `wemanageit-`. Every Compose file reads both settings. In-app upgrades keep the address the container runs, so they work with either naming when the registry holds the same signed images.

To pin a version, set `WMI_TAG=1.4.2`. To run an image built from the checkout (`docker build -t wemanageit-server:local .`), edit the `image:` line of the `app` service. A pinned image is upgraded by hand. An agent on a Docker host uses `compose.agent.yaml` with the same settings. The Swarm stack (`deploy/swarm/stack.yaml`) needs `WEMANAGEIT_IMAGE`: the server image with its version and digest. For Kubernetes, see `deploy/kubernetes-agent.yaml`.

Upgrading by hand is pulling a newer tag and recreating the container; database changes are applied when the server starts. Back up the database and the `/data` volume before a major upgrade.

## WeManageIt Desktop installers

A release that built WeManageIt Desktop lists its installers under **Assets** on the release page (**Deploy → Releases** in GitLab):

- `WeManageIt-Desktop-<app version>-x64.msi` for Windows;
- `WeManageIt-Desktop-<app version>-x86_64.AppImage` and `-aarch64.AppImage` for Linux.

The app has its own version (`desktop/Cargo.toml`), separate from the release's.

- **Where the files are:** in the project's package registry (**Deploy → Package Registry**, package `wemanageit-desktop`, under the release version). The Assets entries are links to them, so a download needs a GitLab account that may read the project.
- **Checking a download:** the release notes give each file's SHA-256. On Windows: `certutil -hashfile WeManageIt-Desktop-<app version>-x64.msi SHA256`.
- **Updates:** an installed, signed-in app updates itself through Core, which passes on only a file the signed release manifest names.
- **Not yet:** the installers are not code-signed, so Windows shows an unknown-publisher warning. There is no macOS installer until a Mac runner exists.
