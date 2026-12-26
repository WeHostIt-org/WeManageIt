# Connection resources

A **connection resource** is a named, typed connection of an [automation workspace](WORKSPACES.md): a database, a bucket, an API or any system your Actions, Flows and apps talk to. Scripts name the resource instead of carrying its address and credentials, so a credential lives in one place and changes in one place.

Open **Automation → Connections**: its **Resources** tab lists the workspace's resources, **Credentials** the [Credentials](CREDENTIALS.md) Flow nodes use (resources of the credential types), and **Types** their types.

## Resource types

A resource's **type** says which fields it has, as a JSON Schema object (the same subset as [Action inputs](ACTIONS.md#inputs-and-main-functions)). Fields with the `password` format are **secret**.

Built-in types:

| Type | Fields |
|---|---|
| `postgresql` | host, port, user, auth, password, identity, dbname, sslmode |
| `mysql` | host, port, user, auth, password, identity, database, tls |
| `mssql` | host, port, user, auth, password, identity, database, encrypt |
| `entra_id` | tenantId, clientId, clientSecret, authorityHost, allowPrivate (an Entra ID app, for [cloud database identities](#cloud-database-identities)) |
| `s3` | bucket, region, endpoint, accessKeyId, secretAccessKey, pathStyle (Amazon S3, Cloudflare R2, MinIO) |
| `azure_blob` | accountName, accountKey, container, endpoint |
| `gcs` | bucket, serviceAccountKey |
| `aws` | region, accessKeyId, secretAccessKey, sessionToken |
| `http` | baseUrl, authorization |
| `smtp` | host, port, user, password, from, tls |
| `redis` | host, port, user, password, database, tls |
| `mongodb` | connectionString, database |
| `oracledb` | host, port, service, user, password, tls |
| `kafka` | brokers, sasl, user, password, tls |
| `amqp` | host, port, vhost, user, password, tls (RabbitMQ and other AMQP 0-9-1 brokers) |
| `mqtt` | host, port, user, password, tls (MQTT 3.1.1 brokers) |
| `api_key`, `header_auth`, `basic_auth`, `bearer_token`, `oauth2` | [Credentials](CREDENTIALS.md#credential-types), each with allowedHosts; listed under the Credentials tab |

Workspace developers and admins add their own types under **Connections → Types**, with a schema editor beside a preview of the form it produces. A type that resources still use cannot be deleted.

## Secrets

- Secret fields are encrypted with the workspace's own key, which is itself encrypted with Core's master key.
- They are never sent back to the browser: the editor shows **Stored**, and leaving the field empty keeps the value. **Clear** empties it.
- Audit records name the fields that changed, never their values.
- Deleted resources go to the workspace's trash with their secrets still encrypted.

## Workspace key

Each workspace has its own encryption key for its resources' secrets. **Workspace Settings → Encryption Key** shows its fingerprint, when it was created and last rotated, and how many sealed values it protects; the key itself never leaves Core.

- **Rotate Key** (workspace admins) generates a new key, re-encrypts every sealed value of the workspace, in its resources and in its trash, in one transaction, and discards the old key. It is recorded in Activity as `workspace.key.rotate` with both fingerprints.
- Administrators may **import** a key instead: 64 hexadecimal characters, for example to match another installation.
- A rotation names the key it replaces, so two people rotating at once cannot rotate twice by accident (the second gets 409). A resource saved at the very moment of a rotation is refused with "save again", never stored under the old key.
- The key is read for every use, so a rotation applies at once on every Core replica.

## References

A text field can hold a reference instead of a value:

| Reference | Is |
|---|---|
| `$res:name` | Another resource of the workspace, as an object |
| `$var:NAME` | A [Shared configuration](SHARED-CONFIGURATION.md) value. Administrators refer to any; workspace members only to the values an administrator allowed for the workspace (`PUT /api/workspaces/{id}/shared-values`; there is no page for it yet), as for Action bindings. |
| `$secret:backend/key` | A secret in an [external secret backend](#external-secret-backends). Workspace members refer only to backends that serve their workspace. |
| `bao://mount/path#key` | A secret in the [default OpenBao or Vault backend](#bao-references). `#key` defaults to `value`. |
| `azurekv://backend/name` | A secret in the Azure Key Vault backend with this name. |
| `awssm://backend/name#field` | A secret in the AWS Secrets Manager backend with this name, or one field of its JSON. |

References are followed when a run uses the resource, at most five deep, and a resource that refers back to itself is refused. A `$var:` reference is checked against the workspace's allowed values again at each run, unless the run's user is an administrator, so taking a value off the list stops resources from reaching it.

## External secret backends

Secrets can stay in the secret manager you already run. Administrators add backends under **Integrations → Shared Configuration → Secret Backends**:

| Backend | Settings | Credentials (sealed on Core) | Key in `$secret:<backend>/<key>` |
|---|---|---|---|
| HashiCorp Vault (KV version 2) | Address, mount (`secret` by default), optional namespace, optional AppRole role ID | A token, or the AppRole secret ID | A path, optionally `#field` (default `value`): `apps/db#password` |
| Azure Key Vault | Vault URL, tenant ID, client ID, optional authority host for sovereign clouds | The client secret (Entra ID client credentials) | A secret name: `db-password` |
| AWS Secrets Manager | Region, access key ID, optional endpoint (LocalStack, VPC endpoints) | The secret access key (requests are signed with Signature Version 4) | A name or ARN, optionally `#field` of its JSON: `prod/db#password` |

- Azure and AWS addresses have to be `https`, for reading too. Core does not call an address in a private network unless you tick **Allow Private Addresses** on that backend: for a private endpoint, or when Core reaches the cloud through an outgoing proxy. It never calls link-local addresses, or those where a cloud gives machines their credentials. Behind a proxy Core cannot see which address a name leads to: that is up to the proxy. It refuses an address in a private network that is written in the URL itself, so add a private endpoint to `NO_PROXY`. Hosts are written in plain letters and digits; a name in another script needs its `xn--` form. OpenBao and HashiCorp Vault may be on any private network; see [how they work with a proxy](SECRETS.md#secrets-backends).
- Each backend lists the **workspaces** whose resources may refer to it. Resources of administrators may refer to any backend. Somebody who acts as an administrator only through a role they were given for a while is held to the list of the workspace. The list is checked when a resource is saved and again at each run.
- A value is fetched from the backend for each run that uses the resource. It is never stored, and it is hidden in the run's output.
- Reads **fail closed**. When the backend is unreachable or refuses, the run fails with the backend's name and reason, never with an empty value.
- **Test Read** reads one key and says whether that worked and how long it took, never with the value. It is recorded in Activity as `secret.backend.test`.
- Credentials are never returned. Leaving them empty when editing keeps them.
- `$secret:` references only read. Core writes to a backend for secrets that administrators [keep there](SECRETS.md#where-a-secret-is-kept), and to the default OpenBao or HashiCorp Vault one with **New Secret** in the reference picker, see below.
- A workspace's **path prefix** limits its members to one folder, for every reference to the backend. For OpenBao and HashiCorp Vault it begins with the mount: `secret/team-a`. In Azure, which has no folders, it means names that begin with the prefix and a dash. So two workspaces cannot have the prefixes `team` and `team-a` in one Azure backend, nor the same one: the first would reach what the second keeps there.
- Before this version the prefix did not hold for `$secret:` references to OpenBao and HashiCorp Vault. A resource that names a key outside its workspace's prefix now fails at its next run: move the key, or change the prefix.
- The list shows what Core can do with each backend and its [health](SECRETS.md#health). OpenBao and HashiCorp Vault can also lend [database accounts](SECRETS.md#database-accounts-for-a-run) and [wrap workspace keys](SECRETS.md#workspace-keys-wrapped-by-transit).
- When you change where a backend's credentials are sent, give the credentials again.
- Use **OpenBao** as the kind for an OpenBao server you run yourself. It takes the same settings as HashiCorp Vault. For Vault and OpenBao, a **CA certificate** pins the server's certificate instead of trusting the system's CAs.

### bao references

`bao://<mount>/<path>#<key>` names a secret in the **default** backend: one OpenBao or Vault backend marked **Default backend for bao:// references**. The [OpenBao add-on](ADDONS.md#openbao) registers itself as the default when no other backend is. A reference never names its backend, so moving to another OpenBao or Vault means only changing the default.

References work in these places:

- **Shared Values** of type **Reference**, and so in every binding that uses them.
- **Stack env** lines, `KEY=bao://…`. They are read at each deploy and given to Compose; Core never stores the values.
- **Action and Procedure secret inputs.**
- **Plugin secret settings.**
- **Connection resource fields.**

Each value is read when it is used, once per run, and hidden in the run's output. Wherever a secret can be chosen, **Choose OpenBao Secret** opens a picker:

- Browse the default backend's folders and secrets, then choose a key.
- **Test Reference** reports only whether the reference resolves, with the secret's version and how long the read took. It is recorded as `secret.reference.test`.
- **New Secret** writes a new secret. It never replaces an existing one, and the values are not shown again. It is recorded as `secret.reference.create`, with the values redacted.

`azurekv://<backend>/<name>` and `awssm://<backend>/<name>#<field>` name a secret in an Azure Key Vault or AWS Secrets Manager backend, by the backend's name, and work in the same places. Type them: the picker browses the default backend only. **Test Reference** works for them too.

Administrators acting as themselves may use the whole default backend. Workspace admins and developers may use it only through a workspace that the backend lists, and only under that workspace's **path prefix** when one is set. Core checks this when a reference is saved and again at each run.

Core signs in to OpenBao or Vault with the backend's AppRole or token and caches the token until half its lease has passed. A read that cannot reach the server is retried after 1 and 3 seconds. A sealed add-on is unsealed once and read again. Anything else fails at once, naming the backend.

## Who can do what

Resources take their access from [workspace roles](WORKSPACES.md#who-can-do-what), folders and item permissions, like other items:

| | Viewers | Operators | Developers and workspace admins |
|---|---|---|---|
| See the resource and its non-secret fields | Yes | Yes | Yes |
| Use it in runs, and **Test Connection** | No | Yes | Yes |
| Create, edit and delete it | No | No | Yes |

Sharing a folder or the resource with **run** gives use, and **write** gives edit. People outside the workspace get 404.

## Using resources

**As inputs.** An argument `"$res:warehouse"` reaches the script as the resolved object:

```ts
export async function main(db: { host: string; user: string; password: string; dbname: string }) {
  console.log("Connecting to", db.host);
}
```

An input whose schema has `"x-wmi-resource": "connection:postgresql"` shows a resource picker in run forms and receives the resource the same way; the run's stored arguments keep the name.

**From the client.** In TypeScript Actions on Deno:

```ts
const api = await wmi.getResource<{ baseUrl: string; authorization: string }>("acme");
const res = await fetch(api.baseUrl + "/orders", { headers: { Authorization: api.authorization } });
```

Other runtimes call the API with the run's token:

```sh
curl -fsS -H "Authorization: Bearer $WMI_TOKEN" "$WMI_API_URL/api/connection-resources/value?name=acme"
```

The generated [client libraries](CLIENTS.md) have the same operation (`getConnectionResourceValue`). Resolution answers only to running Actions: browser sessions and API keys are refused, so a resource's secrets reach only the runs that use it.

**SQL Actions.** **Connection** accepts `$res:name` for a `postgresql`, `mysql` or `mssql` resource, as well as a Shared configuration secret. The resource must match the Action's database.

## Cloud database identities

Database resources sign in with a password by default. **Authentication** `dynamic` borrows a [short-lived account](SECRETS.md#database-accounts-for-a-run) from OpenBao or HashiCorp Vault for each run. The field also offers two cloud identities, with **Identity** naming the resource that holds the credentials (`$res:name`):

| Authentication | For | Identity | What WeManageIt sends |
|---|---|---|---|
| `aws-iam` | PostgreSQL and MySQL on Amazon RDS or Aurora | An `aws` resource (region, access key, optional session token) | An RDS authentication token as the password: a Signature Version 4 presigned `connect` request for the user, valid for 15 minutes |
| `entra-id` | Azure Database for PostgreSQL or MySQL, Azure SQL and SQL Server | An `entra_id` resource (tenant, client ID, client secret, optional authority host) | An access token from the app's client credentials: as the password for PostgreSQL and MySQL, through the driver's access-token connector for SQL Server |

- A new token is made for each connection, and it is hidden in the run's output like the connection string.
- Both identities need TLS. PostgreSQL connections use at least `require`, and MySQL connections turn TLS on and send the token as a cleartext password over it, as RDS and Azure expect.
- Core signs in to Entra ID over `https` only. It does not call an authority host in a private network, or go through an outgoing proxy, unless **Allow Private Addresses** is on in the `entra_id` resource. Only administrators turn it on, and again when the authority host changes; the host then has to be written there, not a reference. A resource with an `http` authority host, or a Core that reaches Entra ID through a proxy, needs this change after the update.
- The database user must be set up for the identity: `rds_iam` for RDS, or the Entra principal for Azure.
- SQL Actions and **Test Connection** use these identities. They are tested against fake services, not yet against real AWS and Azure (live check `CONNRES-LIVE`).

**Flows and apps.** Flow script and Action steps pass `$res:` strings through their inputs like any argument. App backends are Actions, so they resolve resources the same way. The graph Flow nodes [Database](flow-nodes/database.md), [Object Storage](flow-nodes/object-storage.md) and [Send Email](flow-nodes/send-email.md) take a `postgresql`, `mysql`, `mssql`, `s3` or `smtp` resource in their slot and connect with Core's own drivers, honouring its TLS and cloud identity settings; each node run's use is audited once as `credential.use`.

Every resolution runs as the run's user, who needs use access to each resource involved. A run started by an operator uses the resources the operator may use.

## Hidden in run output

Every value a run resolves is hidden in its output, as `[REDACTED]`, whether the run is on Core or on a worker:

- a resource's secret fields
- secret Shared configuration values reached through `$var:`
- Shared configuration bindings: Action inputs that pick a secret, environment bindings, SQL connections and SSH hosts
- a SQL connection string built from a resource

Values shorter than four characters are not hidden. Encoded or transformed values (base64, a substring, a hash) cannot be recognized, so do not print them. The values are held, encrypted, only while the run lasts.

## Testing a connection

**Test Connection** connects to `postgresql`, `mysql` and `mssql` databases (a query or a ping), checks an `s3` bucket, and sends a request to an `http` API. It answers whether it worked and how long it took, never with the resource's values, and is recorded in Activity as `resource.test`.

## API

| Route | Does |
|---|---|
| `GET/POST /api/resource-types`, `PUT/DELETE /api/resource-types/{id}` | Types: built-in and the workspace's own (`workspaceId`). |
| `GET/POST /api/connection-resources`, `GET/PUT/DELETE /api/connection-resources/{id}` | Resources, versioned; `GET` filters by `workspaceId` and `type`. Secret values are never returned. |
| `POST /api/connection-resources/{id}/test` | Tests the connection. |
| `GET /api/connection-resources/value?name=` | Resolves a resource for a running Action (run token only). |
| `GET/POST /api/workspaces/{id}/encryption-key` | The workspace key's status, and rotating or importing it. |
| `GET/POST /api/secret-backends`, `PUT/DELETE /api/secret-backends/{id}`, `POST /api/secret-backends/{id}/test` | External secret backends, for administrators acting as themselves. |
| `GET /api/credentials`, `GET /api/credentials/{id}`, `POST /api/credentials/{id}/oauth/start`, `POST /api/credentials/{id}/oauth/disconnect` | [Credentials](CREDENTIALS.md#api) and their OAuth2 sign-in. |

Resources also appear in the workspace catalog as kind `resource`.

## Not included yet

- Vault's JWT authentication and Azure workload identity federation.
- Cloud identities for app tables, which still connect with a Shared configuration secret; managed identities and workload identity federation.
- OAuth1 and mTLS client certificate credentials ([Credentials](CREDENTIALS.md#not-included-yet)).
- Importing types from Windmill Hub.

## Verification

- `internal/server` `TestConnectionResources` covers:
  - built-in and custom types, and type deletion while in use
  - sealed storage, secrets never returned, kept on update and cleared on request
  - viewer, operator, developer and outsider access
  - `$var:` references limited to the workspace's allowed shared values for members, and `$res:` references
  - a Deno Action receiving a resource as an input and through `wmi.getResource`, with the token hidden in its output
  - a SQL Action connecting through a resource, a dialect mismatch, and an unknown resource refused on save
  - connection tests, the catalog, the trash and restoring
  - audit records without secrets
- `internal/server` `TestWorkspaceKeyRotation` covers the key's status for members, rotation by workspace admins only, a stale rotation refused, importing a key, the key never stored in plain text, and resources (one restored from the trash) opening in runs after rotation and import.
- `web/tests/connections.mjs` also rotates the key from Workspace settings.
- `internal/server` `TestSecretBackends` covers a Vault backend (a fake server): administrators only, credentials never returned, the workspace list checked when saving a resource, test reads, a run receiving the value hidden in its output, and a run failing closed once the backend is down. `internal/modules/connresources` tests cover Vault tokens, AppRole, namespaces and fields, Entra ID and Key Vault, and signed Secrets Manager reads with JSON fields, against fake servers. `web/tests/connections.mjs` adds a backend and test-reads it.
- `internal/modules/connresources` tests cover presigning against AWS's published example, RDS tokens (with session tokens), connections with AWS IAM and Entra ID (a fake Entra ID token endpoint) for PostgreSQL, MySQL and SQL Server, connection strings, the built-in types and references.
- `internal/modules/jobs` tests cover masking.
