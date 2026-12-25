# Credentials

A **Credential** is how a Flow node reaches an API without seeing its secret: an API key, a header, a user name and password, a bearer token, or an OAuth2 sign-in. Credentials are part of Automation v2.

A Credential is a [connection resource](AUTOMATION-RESOURCES.md) of a **credential type**. So it gets everything resources have: it is sealed with the workspace key, kept on rotation, filed in folders, shared through resource permissions, and moved to the trash when deleted. Its fields can refer to `$var:` Shared configuration values and `$secret:` [secret backends](AUTOMATION-RESOURCES.md#external-secret-backends). These include HashiCorp Vault KV version 2, which OpenBao also serves.

Open **Automation → Connections → Credentials**. The list shows each Credential's type, allowed hosts, status, when it was last used and how many requests used it. It updates live.

## Credential Types

| Type | Fields (secret in bold) | Added to requests as |
|---|---|---|
| API Key (`api_key`) | Send in (header or query), Name, **Key** | the `Name: Key` header, or the `Name=Key` query parameter |
| Header Auth (`header_auth`) | **Headers**: one `Name: value` per line, up to 10 | each header, replacing any the node set |
| Basic Auth (`basic_auth`) | User, **Password** | `Authorization: Basic …` |
| Bearer Token (`bearer_token`) | **Token** | `Authorization: Bearer …` |
| SSH (`ssh`) | User, **Private key**, **Key passphrase**, **Password**, Host keys, Run without an Approval | not sent with requests: the SSH, SFTP and Git nodes log in with it ([SSH Credentials](#ssh-credentials)) |
| Remote Desktop (`remote_desktop`) | User, **Password**, Domain | not sent with requests: Remote Access gives it to the graphical gateway (guacd) for RDP and VNC connections, never to the browser ([Graphical sessions](REMOTE-ACCESS.md#graphical-sessions)) |
| OAuth2 (`oauth2`) | Grant, Authorization URL, Token URL, Client ID, **Client secret**, Scopes, Audience, Extra authorization parameters, Send client credentials in (header or body), PKCE | `Authorization: Bearer <access token>` |
| AI providers: Anthropic (`ai_anthropic`), OpenAI (`ai_openai`), xAI Grok (`ai_xai`), DeepSeek (`ai_deepseek`), Mistral (`ai_mistral`), Google Gemini (`ai_gemini`), Ollama (`ai_ollama`), Voyage AI (`ai_voyage`, embeddings only), OpenAI-compatible (`ai_openai_compatible`) | **API key** (optional for Ollama and OpenAI-compatible), Base URL (required for OpenAI-compatible) | `X-Api-Key` (Anthropic), `X-Goog-Api-Key` (Gemini), else `Authorization: Bearer …` when a key is set |
| JWT Key (`jwt_key`) | Algorithm (HS256 to EdDSA), **Secret** (HS), **Private key** (PEM), Public key (PEM), Key ID | Never sent: the [JWT](flow-nodes/jwt.md) node signs and verifies with it in Core |
| Runner Environment Variables (`iac_env`) | **Variables** (one `NAME=value` per line), **Not Secret** (names, separated by commas, whose values may show in output) | Never sent by Core: an [infrastructure plan](IAC.md)'s container gets the variables for its run only, and every value not marked Not Secret is masked in its output. Names that change how the tool or shell behaves (`TF_*`, `WMI_*`, `LD_*`, `GIT_*`, `PATH`, `HOME`, proxies) are refused |
| TOTP Secret (`totp`) | **Secret** (Base32), Algorithm, Digits, Period, Label | Never sent: the [TOTP](flow-nodes/totp.md) node makes and checks codes with it in Core |
| Plugin types (`plugin:<plugin>:<id>`) | The fields the plugin asks for | As the plugin says: a bearer token, a header, Basic authentication, a query parameter, a body field, a token it signs in for, a signature on each request (HMAC, a JWT, AWS Signature Version 4, Azure Shared Key or Snowflake key-pair), or OAuth2 with the provider settings the plugin fixes |

Installed plugins that use plugin API 7 add their own credential types; they are listed and used like the built-in ones. The plugin fixes the hosts each is sent to, and its secret fields never reach expressions or handlers. A type that signs in for a token keeps it like an OAuth2 token, and signs in again when you save the Credential; a failed sign-in shows on the Credential. See [Plugins: Flow Builder Nodes](PLUGINS.md#flow-builder-nodes-api-7).

Every built-in type that is sent in requests has **Allowed hosts**, which is required; the AI provider types fill in their provider's host. JWT Key, TOTP Secret and Runner Environment Variables have none: `Do` refuses them, and their nodes open them as described in [Connection Resources in Node Slots](#connection-resources-in-node-slots). The AI nodes use them: see [AI in Flows](FLOWS-AI.md#providers). A Voyage AI Credential serves only the RAG nodes' embeddings (Embeddings, Vector Store Insert and Vector Store Query); it has no chat models, so AI Agent and LLM Call do not offer it ([Retrieval in Flows](FLOWS-RAG.md#embedding-providers)). Allowed hosts is a list of 1 to 20 hosts, without a scheme, separated by commas, spaces or new lines:

- `api.example.com` matches that host on any port.
- `*.example.com` matches its subdomains, but not `example.com` itself.
- `host:8443` limits the entry to that port.

Core adds a Credential only to requests whose host matches. A bare `*` and whole top-level domains such as `*.com` are refused.

A Credential's status is **Ready** (every type but an Authorization Code OAuth2 client), **Not Connected** or **Connected** (Authorization Code), or **Reconnect Needed**. Credentials have no **Test Connection** button: connect an OAuth2 Credential, or test the node that uses it. The Connection Resources the Database and Object Storage nodes use have one (see [Connection Resources](AUTOMATION-RESOURCES.md)).

Header Auth cannot set `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Upgrade`, `TE`, `Trailer`, `Proxy-Authorization` or `Cookie`.

## OAuth2

### Authorization Code

1. Register Core's **Redirect URL** with the provider. It is `<public URL>/oauth/callback`, shown in the Credential with a Copy button. The public URL is the **public address** set under **Identity & Access → Providers → Sign-In Settings**, and Connect needs it.
2. A person with edit access chooses **Connect**. Core makes a single-use `state` (32 random bytes, valid for 10 minutes) and a PKCE verifier, sent as an S256 challenge unless **PKCE** is off. It stores their hashes and the sealed verifier, bound to that person. It also sets a `SameSite=Lax` cookie bound to their browser. Core's session cookie is `Strict`, so it does not come back from the provider, and the cookie shows that the browser that returns is the one that started. The provider's consent page opens in a popup.
3. The provider sends the browser to `GET /oauth/callback`. Core takes the state once, whatever happens next, and checks four things: it has not expired, the browser's cookie matches, the person is still active, and they may still edit the Credential. Then Core exchanges the code with the verifier, seals the tokens with the workspace key, and audits `credential.oauth.connect`.
4. The callback page says whether it worked, tells the Credential's tab, and closes. The tab also updates live on its own. The page has a strict Content Security Policy, is never cached, and never shows the code, the state or a token. A provider's error is shown escaped.

### Client Credentials

Client Credentials needs no sign-in. Core exchanges the client's ID and secret for a token the first time the Credential is used, and keeps the token until shortly before it expires.

### Refresh

- Before each use, Core checks the token. If it expires within a minute, Core refreshes it. A provider's rotated refresh token is kept.
- The refresh runs under a row lock taken after a shared lock on the workspace key. So replicas and concurrent nodes refresh once, and a key rotation waits for them.
- If an API answers 401, Core gets one fresh token and tries the request once more. It does this only when the request body can be sent again.
- If the provider answers `invalid_grant`, `invalid_client` or `unauthorized_client`, the Credential's status becomes **Reconnect Needed** and Core audits `credential.oauth.refresh` as a failure. For Authorization Code, nodes that use it fail with "needs reconnecting", and Core stops refreshing it until someone chooses **Reconnect**. A Client Credentials Credential tries again on its next use, and is **Ready** again once it gets a token.
- If the provider gave no refresh token, the Credential needs reconnecting when its access token expires.
- Changing the provider or client fields (grant, URLs, client ID or secret, scopes, audience) forgets the old tokens.

**Disconnect** forgets the stored tokens. The Credential itself stays.

## Egress

Flow nodes store only a Credential's ID. The graph engine hands each outgoing request and the ID to `credentials.Service` (`internal/modules/credentials`). The server exposes it as `App.Credentials`.

| Method | Does |
|---|---|
| `Do(ctx, use, req)` | Checks that the Credential is in the run's workspace and that the run's user may **use** it. Checks the request's host against Allowed hosts, adds the secret, and sends the request. |
| `Describe(ctx, use)` | Returns the name, type, allowed hosts and status, never a secret. |
| `Done(ctx, use, err)` | Writes the node run's audit entry. |

`Do` refuses some requests:

- requests with credentials in the URL;
- plain `http`, unless an instance administrator acting as themselves saved the Credential;
- private-network addresses, under the same rule;
- metadata addresses, always.

It never uses a proxy, and follows at most 5 redirects, each only to the same scheme and host, so a secret never travels to another host. The secrets and any access token are hidden in the job's output. Errors are scrubbed of them before they are returned.

Secrets never reach items, expressions or logs. A Code node gets a handle whose requests go through `Do`.

### Connection Resources in Node Slots

The [Database](flow-nodes/database.md), [Object Storage](flow-nodes/object-storage.md) and [Send Email](flow-nodes/send-email.md) nodes talk to their services with Core's own drivers, so their slot takes a Connection Resource of type `postgresql`, `mysql`, `mssql`, `s3` or `smtp` instead of a Credential. The [JWT](flow-nodes/jwt.md) and [TOTP](flow-nodes/totp.md) nodes open their JWT Key or TOTP Secret Credential the same way, to sign or make codes in Core. Core opens it for the run as the run's owner, who needs **use** access to it, as for a Credential. Its password, keys, connection string and access tokens reach only the driver and are hidden in the run's records and output. Each node run's use is audited once as `credential.use`, and a refused use at once as `denied`.

### SSH Credentials

An SSH Credential (`ssh`) is a login for the [SSH](flow-nodes/ssh.md), [SFTP](flow-nodes/sftp.md) and [Git](flow-nodes/git.md) nodes, which reach hosts that do not run the WeManageIt agent. Like a Connection Resource, Core opens it for the run as the run's owner, who needs **use** access, and uses it with its own SSH client: the key and password reach only that client, are hidden in the run's records and output, and never reach items, expressions or logs.

| Field | What It Holds |
|---|---|
| User | Required. The login, unless a Git repository's address names one (`git@…`). |
| **Private key** | An OpenSSH or PEM private key. Give a private key, a password or both. |
| **Key passphrase** | Only for an encrypted private key. |
| **Password** | Tried after the key, also for keyboard-interactive logins. |
| Host keys | Required. The hosts' public keys, one per line as in `known_hosts` (`host key-type key`), or `SHA256:` fingerprints. Core connects only when the host shows one of them; a node that meets an unknown key says which line to add. |
| Allowed hosts | Required. The hosts the Credential may log in to, as for other types; `host:22` limits the port. |
| Run without an Approval | SSH commands, SFTP changes and Git pushes with this Credential run without asking for an Approval; the change calendar still applies. It counts only when an instance administrator saved the Credential last. |

Core dials SSH hosts through the egress guard: metadata addresses are always refused, and private addresses are allowed only when an instance administrator saved the Credential last, or the host is in the Flow settings' **Private Hosts**.

## Who Can Do What

| Workspace role | Can |
|---|---|
| Viewer | see Credentials and their non-secret fields and status (**read**) |
| Operator | also pick them in nodes and run with them (**use**) |
| Developer, admin | also create, edit, connect, disconnect and delete them (**edit**) |

Resource permissions and folders change this per Credential, as for any resource: sharing a Credential to run gives **use**, and a restricted folder hides it from members who are not its owners. Instance administrators may do everything.

A run uses a Credential as the run's owner, checked on every request: the person who ran, tested or retried it, or, for a Flow's own triggers (Webhook, Form, WeManageIt Event), whoever last saved the Flow. See [Who a Run Acts As](FLOWS.md#who-a-run-acts-as). If the owner may no longer use the Credential, the node fails and the refusal is audited.

[Secrets](SECRETS.md) lists every Credential with what uses it and with findings, for administrators. It shows metadata only.

## Audit

- `credential.use`: one entry per node run that used a Credential or a node slot's Connection Resource. It records the Flow, node, job, request count, failures and hosts. The outcome is `success` or `failure`. Each refused use is recorded at once as `denied`, with its reason.
- `credential.oauth.start`, `credential.oauth.connect` (success or failure), `credential.oauth.refresh` (failures) and `credential.oauth.disconnect`.
- `resource.save` and `resource.delete`, as for every resource.

Audit entries name fields and hosts, never values. Each Credential also counts its uses and shows when and where it was last used.

## API

| Route | Does |
|---|---|
| `GET /api/credentials?workspaceId=&types=` | The workspace's Credentials the caller may read, with their status and use counts, and `redirectUrl`. `types` (comma-separated) narrows the list; it may also name the Connection Resource types node slots take (`postgresql`, `mysql`, `mssql`, `s3`, `smtp`). |
| `GET /api/credentials/{id}` | One Credential. |
| `POST /api/credentials/{id}/oauth/start` | Starts an Authorization Code sign-in (edit access) and returns the provider's URL. |
| `POST /api/credentials/{id}/oauth/disconnect` | Forgets an OAuth2 Credential's tokens (edit access). |
| `GET /oauth/callback` | The provider's return. It needs no session; the state and the browser's cookie prove who started the sign-in. |

Credentials are created, changed and deleted through `/api/connection-resources` with a credential `type`. Secret values and tokens are never returned.

## Web

- **Connections → Credentials**: the list, and an inspector for the selected Credential. OAuth2 Credentials have a **Connection** section (status, who connected, token expiry, granted scopes, Redirect URL, Connect or Reconnect, Disconnect). Every Credential has a **Usage** section.
- In the Builder, each credential slot in a node's **Settings** has a picker (`CredentialPicker`, `web/src/modules/connections/Credentials.tsx`). It lists the Credentials, or for Database, Object Storage and Send Email the Connection Resources, that you may use, filtered to the types the slot accepts, with their status. It holds only the ID. **New Credential…** and **Edit** open Connections in a new tab. A Credential that is gone, or that you may no longer use, is flagged.

## Not Included Yet

- OAuth1 and mTLS client certificates.
- A Credential's own `bao://` references. OpenBao is reached through the Vault secret backend.
- Revoking tokens at the provider on Disconnect.

## Verification

- `internal/modules/connresources`: allowed-host parsing and matching, header rules, save-time checks, every type's injection, same-host redirects, token exchange (JSON and form answers, client authentication in the header or body), error scrubbing, and the OAuth2 config fingerprint.
- `internal/server` `TestCredentials`, against a fake provider. It covers:
  - Validation: https only for members, hosts required, no `*`, operators cannot create.
  - Sign-in: the public URL is required; Connect is limited to editors; a callback from another browser is refused and burns the state; a replayed or forged state is refused; a provider error is escaped; PKCE is checked; the page's headers are set.
  - Egress: allowed hosts, a refused cross-host redirect, viewers and other workspaces refused.
  - Refresh: six concurrent uses refresh once; a 401 retries with a fresh token; tokens are sealed at rest and survive key rotation; revoked consent leads to Reconnect Needed without further refreshes.
  - Disconnect, Client Credentials caching, and member Credentials kept off plain http and private networks.
  - Audit: the use count; and no secret or token in any API response or audit entry.
- `web/tests/credentials.mjs` (`npm run test:credentials`), in a browser against a fake provider. It covers:
  - creating an OAuth2 Credential whose secret never reaches the page;
  - the Redirect URL;
  - connecting in a popup;
  - live status, and disconnecting;
  - the separate tab, and the phone layout.
