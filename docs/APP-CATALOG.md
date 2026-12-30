# App catalog

**Infrastructure → App catalog** installs self-hosted apps on your Docker servers and sets up what belongs around them: a domain, a monitor, a backup policy and a tile on the [Start page](START-PAGE.md). It then keeps an eye on all of that, repairs what drifted, updates the app and takes it away again. The page is for administrators. Tenants can install the apps you choose for them from their own Stacks page.

An app runs as an ordinary [Stack](STACKS.md), so everything you can do with a Stack still works. The app catalog is part of the full WeManageIt.

For your own templates and self-service deployments, see [Application templates](TEMPLATES.md).

## Installing an app

1. Choose an app under **Apps** and select **Install**.
2. Choose the server and a name, and fill in the app's settings. A password left empty is generated.
3. Choose what is set up around it (see [What is set up](#what-is-set-up)).
4. Select **Review**. WeManageIt checks everything first and changes nothing.
5. Accept the risks the review lists, if there are any.
6. Select **Install App**. An execution does the work, and you can follow it.

What is installed is what you reviewed. If the app in the catalog or the settings changed since, nothing is installed, and WeManageIt asks you to review it again.

The review checks:

| Check | What it looks at |
| --- | --- |
| Server | It is a Docker server that is still there |
| Name | No Stack or app on the server has it |
| Settings | Every setting has a value the app accepts |
| Signature | Whether the app came from a signed catalog. An unsigned one shows a warning |
| Risks | Everything the app asks for beyond its own containers. Each one needs your approval |
| Image | Whether each image is pinned by its digest |
| Port | No container on the server uses the app's ports |
| Needs | The apps it depends on are installed on the same server. They are used as they are |
| Governance | The server's enforced policies allow it |
| Room | The free memory and disk the server last reported, against what the app suggests |
| Domain | The host name is well formed and nothing WeManageIt knows of answers to it: other apps, proxy routes on your servers, websites and their previews, public Docs sites, status pages, File Sharing, tenants' domains, Proxmox guests and WeManageIt itself. Host names in the app's own labels are checked too |

If the containers do not start, the app is taken down again and nothing else is set up. Its volumes stay, so you can try again.

### Risks to accept

An app may ask for more than containers of its own, such as a directory of the server, the Docker socket, privileged mode, the server's network or extra capabilities. Each of these is listed by itself, and nothing installs until you accept each one. Accepting asks you to confirm your sign-in, and is written to the audit trail. None of the official apps asks for any.

You accept exactly what the review lists: every label a proxy or another tool reads, every host name those labels claim, and whether a directory is mounted for reading or for writing. When a new version changes any of it, the review asks again.

A directory of the server that holds its settings, programs, engine data or kernel interfaces (`/etc`, `/root`, `/boot`, `/usr`, `/var/lib/docker`, `/var/run`, `/proc`, `/sys`, `/dev` and others), anything inside one and anything around one counts as control of the whole server, even when it is mounted for reading only.

### Signed and unsigned apps

Every app shows **Signed** or **Not Signed**. The official apps are part of WeManageIt and count as signed. Apps of a catalog you added are signed when you gave its public key and the signature matched. Apps you added here, and apps of a catalog without a key, are not: nothing proves who wrote them. You can still install them, after a warning. Tenants cannot, unless you [allow it](#tenants).

## What is set up

Every part is optional, and the app's page shows how each went.

| Part | What is made |
| --- | --- |
| Domain, through a proxy | A route from the host name to the app, through a plugin that can route host names, with TLS as that proxy does it |
| Domain, through Traefik labels | Labels on the app for a Traefik on the same server, which must already have the network you name |
| Monitor | An HTTP monitor in [Status](STATUS.md), every minute |
| Backup | A [backup policy](BACKUP-POLICIES.md) for the app's volumes, with database dumps where the app has a database. It keeps 7 daily, 4 weekly and 6 monthly snapshots; change that on the policy |
| Database | A database and a user of the app's own on a [shared database server](#shared-database), instead of a database container for each app |
| Start page | A tile that opens the app |
| Secrets | Entered and generated passwords, sealed in WeManageIt |
| Single sign-on | An application with your identity provider, through a plugin that can register one, such as authentik. See [Single sign-on](#single-sign-on). Without one, the redirect addresses to register yourself and the settings to fill in |

A part that fails does not undo the rest. The app's page says what went wrong, and **Repair** tries it again.

### Single sign-on

Under **Single Sign-On**, choose the identity provider connection that registers the app. The list shows the connections of plugins that can do this, and the field is only there for apps that use OpenID Connect. The provider makes a client with the app's redirect addresses, and WeManageIt keeps the client's secret sealed.

- **Apps that take the client from their settings**, such as Mealie, start with it filled in. The install form does not ask for those settings, and an update keeps them. If the provider cannot register the app, the app is not started; **Repair** tries again.
- **Apps you set up on their own pages**, such as Nextcloud, start as usual. Copy the issuer and client ID from the app's page, and the secret after **Show Secrets**.

When an update moves the app to another port, the provider gets the new redirect address. Uninstalling removes the application from the provider. If the plugin's connection is gone by then, the uninstall goes on and the application stays with the provider. Who may sign in is up to the provider.

### Shared database

Most apps bring a database container of their own. To run one server for several apps, install **PostgreSQL 17** or **MariaDB 11** from the catalog first. Then choose it under **Database** when you install an app. The field lists the installed database servers on the same Docker server that match what the app uses. Of the official apps, Mattermost, Nextcloud and Paperless-ngx use PostgreSQL, and BookStack and WordPress use MariaDB.

- Each app gets a database and a user of its own, named `app_` and the app's name. The user reaches no other app's database.
- The app joins the database server's Docker network. The server publishes no port.
- WeManageIt never takes over a database it did not make, even when the name is the same.
- An update can change the password. If the update goes back, so does the password.
- **Back the app up first** on an update also runs the database server's backup policy, because the app's data is there. Give the server a policy when you install it.
- Uninstalling an app keeps its database and locks its user, unless you also delete the data. When you install the app again under the same name, it gets the kept database back.
- A database server cannot be uninstalled while apps use it.

Choose the server when you install. An app that already runs stays on the database it has.

## An installed app

The app's page shows its state, what was set up, its settings and its images. **Needs Attention** lists what is no longer as it was made: a changed Compose file, stopped containers, a removed monitor or backup policy, a policy that was turned off, or a proxy connection that is gone. **Repair** makes the missing parts again and leaves the others alone, so it never makes a second monitor or policy.

Updating, repairing and uninstalling first check that the Stack and the containers with the app's name carry its label, `wemanageit.app`. If another Stack has taken the name, nothing is touched and the app's page says so.

**Show Secrets** shows the app's passwords, such as the first administrator's. It asks you to confirm your sign-in and is audited. **Export** downloads the app's manifest, settings and options without its secrets.

### Updating

When the catalog has a newer version, the app's page says so and shows the notes of every version in between. An update:

1. runs the app's backup policy first, if you choose so, and stops when that fails;
2. deploys the new version;
3. waits up to five minutes for every container to be healthy;
4. deploys the version before again when they are not.

Going back does not undo what the new version did to the app's data. A backup is what restores that. A catalog never moves an app to an older version, and a new version that asks for more than the old one has to be accepted.

**Change Settings** does the same without a new version.

Installs, updates, repairs and uninstalls follow the [change calendar](CHANGE-CALENDAR.md): a freeze on the server stops them.

### Uninstalling

Uninstalling removes the containers and the route. You choose whether the monitor, the backup policy and the data go too, and the review lists all of it before anything happens. Data is kept unless you say otherwise. Deleting it asks you to type the app's name and to confirm your sign-in, and cannot be undone. Snapshots already taken stay in their repository.

## Tenants

**App catalog → Tenants** says which apps tenants may install: none (the default), the official ones, or a list. A tenant can have its own choice. Tenants find **Install App** on their Stacks page.

The app becomes a Stack of the tenant, checked exactly like a Compose file the tenant wrote (see [Tenancy](TENANCY.md)): the server must be offered to the tenant, every service gets a memory, processor and process limit unless the manifest sets that limit itself, and the tenant's own limits apply. Tenants cannot pull images, so the server needs the app's images already; the form names them. An app that needs a risk accepted, or another app, is never offered to a tenant, even when it is on the list. Neither is an app that is not signed, unless you select **Allow apps that are not signed** under **Every Tenant**, which counts for all of them.

## Catalogs

The official catalog is built into WeManageIt and needs no network. Add others under **Catalogs**:

- **Git repository**: a repository you added under [Git](GIT.md), private ones included, and the directory `catalog.yaml` is in. The repository needs an `https` address.
- **Https address**: the address of a `catalog.yaml`. Addresses on the private network are refused unless you allow them for that catalog.

Catalogs are read when you save them, when you select **Read Now**, and every six hours. Nothing about your instance is sent. A catalog that cannot be read keeps the apps it had. An app that is not valid is left out, with the reason. A catalog may hold up to 32 MiB, and a Git directory up to four files for each of the 500 apps a catalog may have.

With a public key, a catalog is refused unless `catalog.yaml.sig` signs it. The index holds the digest of every manifest, so the signature covers them all.

The index also holds a serial and a date, which the signature covers too. WeManageIt remembers the last serial of each catalog and refuses a lower one, so nobody can serve an old signed catalog again to bring back a version with a known hole. The same serial with other contents is refused as well. A signed index without a serial is refused: write it again with `wmi catalog index` and sign it. If you really have to start over, change the catalog's address or key, which forgets the serial.

**Added Here** holds apps you write or convert yourself.

## The app format

An app is one YAML file, `app.yaml`, of at most 256 KiB. This is version 1 of the format.

```yaml
schemaVersion: 1
id: notes
name: Notes
version: "2.1.0"
summary: Notes in Markdown, shared with your team
categories: [wiki]
icon: book
licence: MIT
maintainer: Example Team
links: { website: "https://notes.example.com" }
resources: { memoryMb: 256, cpus: 1, diskGb: 1 }
variables:
  - { name: HTTP_PORT, label: Web Port, type: port, default: "8080", required: true }
  - { name: ADMIN_PASSWORD, label: Administrator Password, type: secret, generate: 16 }
web: { service: app, port: 8080, portVariable: HTTP_PORT, healthPath: /health }
backup: { volumes: [data] }
compose: |
  services:
    app:
      image: example.com/notes:2.1.0@sha256:<digest>
      restart: unless-stopped
      ports: ["${HTTP_PORT}:8080"]
      environment:
        ADMIN_PASSWORD: ${ADMIN_PASSWORD}
        BASE_URL: ${APP_URL}
      volumes: ["data:/data"]
  volumes:
    data:
```

| Field | Meaning |
| --- | --- |
| `schemaVersion` | Always `1` |
| `id` | Lower-case letters, digits and dashes. It never changes |
| `version`, `revision` | The app's version, and a number that grows when only the manifest changes |
| `name`, `summary`, `description`, `notes` | Plain text. `notes` shows after the install |
| `categories`, `icon` | From WeManageIt's own lists. Images from a catalog are not loaded |
| `licence`, `maintainer`, `links` | The app's licence, who keeps the manifest, and `https` or `http` links |
| `variables` | Settings, of type `text`, `number`, `boolean`, `select`, `port` or `secret`. `generate` is how many random bytes an empty secret gets. `advanced` puts one under **More Settings** |
| `web` | The service people open, its port, the variable that publishes it, and the paths to open and to check |
| `resources` | What the app suggests. Shown and checked, not enforced |
| `backup` | Named volumes, and `dumps`: a service and the command that writes a dump into one of its volumes before the backup |
| `sso` | The protocol, the redirect addresses (starting with `${APP_URL}`) and the variables to fill in. `fills` names the variables an identity provider's client goes into: `clientId`, `clientSecret`, `issuer` or `discovery` (the address of its configuration), and `enabled`, a boolean that is set to true |
| `database` | The app's own database, which a [shared server](#shared-database) can take the place of: `engine` (`postgres` or `mariadb`), the `service` that runs it, the `name` and `user` it is made with, and `password`, the secret variable with the user's password. The Compose file then uses `${DB_HOST}`, `${DB_NAME}` and `${DB_USER}`. `clients` lists services that use the database without `${DB_HOST}` |
| `serves` | Makes the app a database server others can share: its `engine` and the `service` that runs it |
| `requires` | Ids of apps that must be installed on the same server |
| `upgrade` | `minimumVersion` that can move to this version, and `notes` per version, with `breaking` for those that need care |
| `compose` | The Compose file |

`${NAME}` in the Compose file is a variable, or one of `APP_NAME` (the Stack), `APP_URL` and `APP_HOST` (where people open it). Values are put into the parsed file, never into its text, so a value cannot add a setting.

A Compose file may use the settings an app needs and no others. Unknown ones are errors, as are `build`, `extends`, `include`, `env_file`, `container_name`, `secrets` and `configs`. YAML anchors, aliases, merge keys (`<<`) and tags are refused, and so is a key written twice. What reaches beyond the app's own containers is a [risk to accept](#risks-to-accept).

## Making a catalog

A catalog is a directory with `apps/<id>/app.yaml` for each app. The [command line](CLI.md) checks and builds it without an instance:

```sh
wmi catalog lint                       # check every app
wmi catalog index --name "Our Apps"    # write catalog.yaml
wmi catalog keygen --out signing.key   # once; keep the key out of the repository
wmi catalog sign --key signing.key     # write catalog.yaml.sig
```

`wmi catalog index` raises the serial by one when an app changed and leaves the file alone when none did. `--serial` sets one yourself; it has to be higher than the last.

A CI job for a catalog's repository:

```yaml
catalog:
  image: your-registry.example.com/wmi:latest
  script:
    - wmi catalog lint
    - wmi catalog index
    - git diff --exit-code catalog.yaml
```

### Adding an app to the official catalog

Put the manifest in `internal/appmanifest/official/apps/<id>/app.yaml` and open a merge request. A reviewer checks that:

- `wmi catalog lint internal/appmanifest/official` passes, and `go test ./internal/appmanifest` too;
- the manifest was written for this format from the app's own public documentation, not copied from another catalog;
- every image comes from the app's own publisher and is pinned by version and digest;
- it asks for no risk to accept, or says in the merge request why it cannot do without;
- no password has a default, and secrets are generated;
- the backup covers all of the app's data, with a dump for a database;
- the licence is right and lets people run the app themselves;
- `upgrade` has a note for every breaking change since the version before.

## Importing from other formats

**Catalogs → Add App** converts one app definition you paste or give the https address of. It then shows what was kept, changed and lost, and what you still have to fix, and saves nothing until you do. The converted app is checked like any other, so a definition that mounts the Docker socket still has to be accepted.

| Format | Files |
| --- | --- |
| Portainer templates | The template list, versions 2 and 3 |
| CasaOS | `docker-compose.yml` with its `x-casaos` section |
| Runtipi | `config.json` and `docker-compose.json` |
| Umbrel | `umbrel-app.yml` and `docker-compose.yml` |

WeManageIt ships none of these projects' app definitions and does not read their stores by itself. The licences we found on 23 December 2026:

| Source | Licence of the app definitions | What that means here |
| --- | --- | --- |
| Portainer templates | No licence file | Nothing shipped. Import only what you may use |
| CasaOS AppStore | Apache-2.0 | Nothing shipped. Reuse is allowed with its notices |
| Runtipi app store | GPL-3.0 | Nothing shipped. A definition you pass on stays under GPL-3.0 |
| Umbrel apps | No licence file. umbrelOS itself is PolyForm Noncommercial 1.0.0 | Nothing shipped. Without a licence all rights are reserved, so ask before you use one |

The twenty-two official manifests were written for this format from the apps' public documentation.

## API and command line

Everything on the page is in the [API](API.md) under `/api/app-catalog`, for administrators, and `/api/tenant/apps` for tenants.

```sh
wmi catalog list                       # with whether each app is signed
wmi catalog installed
wmi catalog show <installation id>
wmi catalog import casaos docker-compose.yml > app.yaml
wmi catalog add app.yaml
wmi catalog sync <catalog id>
```

An install or update over the API takes two calls. The first one, to the same address with `/review`, answers with `risks` and `reviewed`. Send the same input again with `reviewed` as it came and the ids of the risks in `accept`:

```json
{
  "environmentId": "<server id>",
  "name": "bookmarks",
  "values": { "HTTP_PORT": "8080" },
  "options": { "address": "192.0.2.10" },
  "accept": [],
  "reviewed": { "manifest": "<from the review>", "plan": "<from the review>" }
}
```

On the command line these are `wmi call reviewAppInstallation official linkding -d @app.json` and `wmi call installCatalogApp official linkding -d @app.json`. Without `reviewed` the answer is 400, and 409 when the app changed since the review. Tenants send the `sha256` of the app as the list gave it.

## Not built yet

- Registering an app that signs in with SAML. The page gives the instructions instead.
- The desktop app does not have the App catalog yet.
