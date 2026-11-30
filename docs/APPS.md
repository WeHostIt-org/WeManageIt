# Apps

**Automation → Apps** builds internal applications from code: a React, Svelte or plain TypeScript frontend, backend scripts that run on your workers, and the database tables the app may use. Apps belong to an [automation workspace](WORKSPACES.md) like Actions and Flows, and are served at `/apps/<path>`.

## Creating and editing

- **New App** starts from a template (React, Svelte, or TypeScript without a framework): `index.html`, `src/`, `package.json`, a stylesheet and a backend in `backend/hello.ts`.
- **Editing in the browser:** the **Code** tab edits the files with Monaco: add, rename and delete files. TypeScript is checked across the app's files and against the `wmi` module's types. npm packages are declared loosely, since the editor does not download them.
- **Styling:** use CSS files, CSS imported from npm packages, and any frontend library in `package.json`. Files in `public/` are served as they are.

## The wmi module

The frontend imports `wmi`:

```ts
import { backend, table, user } from "wmi";

const total = await backend.total<number>({ a: 40, b: 2 }); // runs backend/total.ts
const rows = await table("orders").select({ where: { status: "open" }, orderBy: "created", descending: true, limit: 50 });
await table("orders").update({ status: "shipped" }, { id: 7 });
const me = await user(); // { username, anonymous }
```

- **`backend`** has a typed function for each file in `backend/`. Each file is a script like an Action's (`backend/<name>.ts` on Deno, or `.py` with a server set in **Settings**). Its `main` function's parameters are the arguments; `wmi.d.ts` declares them for editors.
- **`table(name)`** selects, inserts, updates and deletes rows of a table the app is allowed:
  - `where` matches columns by equality;
  - `update` and `delete` require it;
  - `select` returns up to 1000 rows.

## Building and deploying

- **Preview** builds the editor's files without saving or deploying them, and opens the result in a frame. Previews are for administrators.
- **Deploy** builds the saved version and serves it at `/apps/<path>`.
- **What a build does:**
  - installs the packages in `package.json` with Deno (from the npm registry, cached between builds);
  - compiles Svelte components with the app's own Svelte;
  - bundles the frontend with esbuild (React JSX, TypeScript, CSS, images and fonts);
  - snapshots each backend with its dependencies, as an Action.
- **Isolation:** package code runs during a build, so a build gets none of Core's environment (only `PATH`, the locale, proxies and `NPM_CONFIG_REGISTRY`), runs Deno without configuration files and with reads and writes limited to the app and Deno's cache, runs in a [process sandbox](SCRIPT-ISOLATION.md) where Core has bubblewrap, and bundles no file outside the app. App sources cannot carry `deno.json`, `deno.jsonc`, `import_map.json`, `.npmrc` or other package manager configuration, and `package.json` takes registry versions only (no `overrides`, `resolutions`, paths, links, Git or URLs). Apps with packages are deployed and previewed by instance administrators only, not by people with delegated administration. See [security workstream 2](security/02-core-exec.md).
- **Builds** lists the builds (each is an `app.build` execution) and their output. An app keeps its last 10 builds and its deployed one.

## Settings and execution policy

- **Who can use it:**
  - *Signed-in members of the workspace* (workspace members and administrators);
  - *Anyone*, when an administrator allows apps to be published without signing in. That option is at the top of **Apps** and is off by default.
  - *Members, and guests* from chosen identity providers (optionally only those in some of the provider's groups). See [Guests](#guests).
- **Backends run as:**
  - *the publisher*, whoever deployed the app last, as an administrator: workspace viewers use the app without running anything else;
  - *the person using the app*, who must then be an administrator.
- **Backend timeout:** 60 seconds by default, at most 300.
- **Tables:** each table is:
  - a name the app uses;
  - a PostgreSQL or MySQL table;
  - a connection string in a shared secret;
  - the allowed operations;
  - optionally, the columns the app may read and write.

  Queries are built by Core with parameters and quoted identifiers; apps never send SQL.

## Isolation

The page at `/apps/<path>` runs the app in a sandboxed frame without `allow-same-origin`, and the frame's files carry a sandbox Content Security Policy. Its origin is opaque, so app code:
- cannot read the viewer's WeManageIt cookies;
- cannot call Core's API;
- cannot touch the page around it.

It asks that page for backend calls, table operations and the viewer's name (`postMessage`), and only the page calls Core, with the viewer's session. Build file URLs contain the build's random ID.

## Local development

```sh
wmi apps new dashboard --framework react    # or svelte, vanilla
cd dashboard && npm install                 # or deno install
wmi apps push .                             # creates the app on WeManageIt; app.json remembers it
wmi apps dev .                              # http://127.0.0.1:5173 with hot reload
wmi apps push . --deploy
wmi apps pull "Orders board" ./orders
```

`wmi apps dev`:
- builds the app with the same builder (Svelte needs Node.js or Deno on the PATH);
- rebuilds and reloads the page when files change;
- writes `wmi.d.ts` for editors;
- runs backends from the local files on Core, as you (with the API key);
- uses the app's tables there.

## API

| Route | Does |
|---|---|
| `GET/POST /api/apps`, `GET/PUT/DELETE /api/apps/{id}` | Apps with their files, versioned. |
| `POST /api/apps/{id}/deploy`, `POST /api/apps/{id}/preview`, `GET /api/apps/{id}/builds` | Builds (202 with the execution; the build ID in `X-WMI-Build`). |
| `POST /api/apps/types`, `GET /api/apps/templates` | `wmi.d.ts` for files, and the templates. |
| `POST /api/apps/{id}/backends/{name}/test` | Run a backend's source, for `wmi apps dev`. |
| `GET/PUT /api/apps/settings` | Whether apps may be anonymous. |
| `GET /app-api/{path}/info`, `POST /app-api/{path}/backends/{name}`, `POST /app-api/{path}/tables/{table}` | What the page around an app calls, with the viewer's session or none. |
| `GET /app-files/{path}/{build}/…` | A build's files, sandboxed. |

## Guests

Guests are people outside the organization, such as partners or customers, who sign in with an identity provider to use particular apps and nothing else.

1. In the provider's **Sign-in policy**, turn on **Guests** (OIDC, Google, GitHub and SAML providers). New sign-ins through it become guest accounts; people already linked or invited keep their accounts. Guests providers are not offered on the main sign-in page.
2. In the app's **Settings**, choose *Members, and guests*, tick the providers and optionally list the groups a guest must be in (exact values the provider reports, refreshed at each sign-in).

A visitor opening the app sees **Sign in with** buttons for those providers and returns to the app afterwards. Guest accounts:

- are viewers, named `guest-…` with the provider's display name, without a password; role mappings, groups and role changes give them nothing;
- reach app traffic, `GET /api/me` and their own sessions; every other API request is refused (403);
- open only apps that admit their provider (and group), and apps whose backends run as the publisher;
- appear under **Security & Access → Identity & Access** with a *Guest* tag, where administrators suspend or remove them like other accounts.

Apps see guests through `user()`, which returns `guest: true` and `displayName`.

## Not included

- Package registries other than npm's public registry for app builds.
- Server-side rendering, and frameworks other than React and Svelte (others work when they need no compiler plugin).
- Custom domains for apps.

## Desktop app

The desktop app lists apps as the web does, with whether they may be published to anyone; New App is native, and an app's editor (files, settings, backends, tables, builds and previews) opens in the embedded web view.
