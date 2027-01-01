# Contributing To WeManageIt

Thank you for helping. WeManageIt is licensed [AGPL-3.0-only](LICENSE); contributions are accepted under the same license.

## Where Things Are

| | |
|---|---|
| **Issues** | Report a bug or ask for a feature under **Issues** of the project you got this from. Search first; one problem per issue. |
| **Conduct** | [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) applies everywhere the project meets. |
| **Support** | [What gets fixes, and where to ask](docs/SUPPORT.md) |
| **Security** | [The security policy](SECURITY.md). Report a vulnerability as a confidential issue, never as a public one. |
| **Merge Requests** | Open them against `staging` |
| **Changelog** | [CHANGELOG.md](CHANGELOG.md), updated by each release |
| **Guides** | [docs/](docs), which is also the in-app Wiki and the website's documentation |

## Branches

- **`staging`** is where every change goes. Open your merge request against it.
- **`main`** is the released branch. `staging` merges into `main` once it is stable, and each change to shipped code that reaches `main` is released automatically (see [Releases and images](docs/RELEASES.md)).
- After a release, the release job commits the updated `CHANGELOG.md` to `main`; `staging` picks it up the next time `main` is merged into it.

## Set Up

You need Go 1.26+, Node.js 24+, PostgreSQL 18, Git, and the Docker CLI with Compose. Actions, plugins and apps need Deno 2. WeManageIt Desktop needs Rust (see [desktop/README.md](desktop/README.md)).

```sh
export DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/wemanageit?sslmode=disable'
go run ./cmd/server
```

In a second terminal:

```sh
cd web
npm ci
npm run dev
```

The [README](README.md#development) and [Architecture](docs/ARCHITECTURE.md) describe the layout: one package per feature under `internal/modules/`, with its UI under `web/src/modules/`.

## Before You Open A Merge Request

Run what the pipeline runs for the parts you changed:

```sh
go vet ./...
go test ./...
# With real PostgreSQL integration tests (a dedicated test database, never production):
TEST_DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/TEST_DB?sslmode=disable' go test ./...
```

```sh
cd web
npm run build
npm run test:unit
```

Then check the following.

- **Tests.** A fix comes with a test that fails without it; a feature comes with tests of what it promises.
- **Documentation.** Update the guide in `docs/` in the same merge request. The in-app Wiki and the website are built from it.
- **API contract.** When you add or change an API operation, regenerate the OpenAPI contract and the clients, and commit the result (see [API integration](docs/API-INTEGRATION.md)).
- **Desktop.** When a change adds or alters something people use, apply it to WeManageIt Desktop too where it applies (see [Desktop](docs/DESKTOP.md)).
- **Design.** New UI follows [DESIGN.md](DESIGN.md): design tokens rather than literal colors and sizes, Title Case for titles, buttons and labels, sentence case for body text, and keyboard and screen-reader access.
- **No ties to other projects.** Core does not hard-code connections to any one company's services. Integrations belong in [plugins](docs/PLUGINS.md) and [Core add-ons](docs/ADDONS.md).
- **Secrets.** Never commit credentials, keys, tokens or `.secrets/`.

## Commit Messages

The release job reads commit subjects to decide the next version and to write the changelog, so write them to release cleanly:

- Start the subject with a verb, in the imperative: `Fix …`, `Add …`, `Update …`.
- **Add, Implement, Introduce, Support, Enable** or **Allow** (or a `feat:` prefix) marks a new feature: a minor release.
- Anything else that changes shipped code is a fix or improvement: a patch release.
- Mark an incompatible change explicitly with `BREAKING CHANGE` in the message, `feat!: …` or a `Breaking:` subject. Nothing else produces a major release.
- `[skip release]` leaves a commit out of the release and the changelog.

A merge request with more than one feature or fix lists each of them in a file of its own, `changelog/<name>.md`. Its lines stand in the changelog in place of the commit's subject. The headings are the changelog's own, with areas below them where that helps:

```markdown
### Features

#### Cloud

- Import a provider's invoices and compare them with the estimates

### Fixes and improvements

- Fit the Apps editor on a phone
```

Write one line for every change that people notice, in their words. When branches are combined into one merge request, keep each branch's file. Squash the merge request, so that one commit carries the files.

Changes to documentation, tests and CI alone do not produce a release. The full rules are in [Releases and images](docs/RELEASES.md).

## Review

A maintainer reviews each merge request. The pipeline must pass: builds, Go and web tests, the image builds and the security scans. Keep a merge request to one change; a smaller one is reviewed sooner.
