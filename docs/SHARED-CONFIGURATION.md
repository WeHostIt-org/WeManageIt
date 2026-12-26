# Shared configuration variables and secrets

Administrators manage workspace-wide values from **Integrations → Shared Configuration**, or the **Shared Values** dialog in Compose Stacks. Both screens and the existing CLI use the same encrypted store. No migration or copying of existing stack values is required.

## Management and access

Names are case-sensitive, 1–128 characters, and match `[A-Za-z_][A-Za-z0-9_]*`. Values allow multiline text, up to 16 KiB, without NUL. Both variables and secrets are encrypted at rest. Variables are visible to administrators; secret values are omitted from list responses and never loaded back into the shared-value editor. Leave an existing secret blank to retain it. Converting a secret into a visible variable requires an explicit replacement value. Creates, updates and deletes are versioned and transactionally audited; a stale editor cannot overwrite a newer change.

`GET /api/shared-values`, `PUT /api/shared-values/{name}` and `DELETE /api/shared-values/{name}` require administrator access. PUT accepts `{"value":"…","secret":true,"version":0}` for creation; updates and deletion require the current version. Omit `value` to retain an existing value; an explicit empty string saves an empty value. The `/api/stack-values` routes remain compatible aliases, including for the existing `wmi` CLI. OpenAPI and generated TypeScript/Rust clients include the new routes.

A value of type **Reference** holds a `bao://<mount>/<path>#<key>`, `azurekv://<backend>/<name>` or `awssm://<backend>/<name>#<field>` reference instead of the secret (PUT with `"reference":true`). The reference is shown, and **Choose OpenBao Secret** and **Test Reference** help pick and check it. The secret itself is read from the default OpenBao or Vault backend, or the Azure or AWS one it names, each time the value is used, so rotating it there needs no change here. A deploy or run that cannot read it fails, naming the backend. See [bao references](AUTOMATION-RESOURCES.md#bao-references).

**Secret backends** on the same page connect OpenBao, HashiCorp Vault, Azure Key Vault and AWS Secrets Manager, which [connection resources](AUTOMATION-RESOURCES.md#external-secret-backends) read with `$secret:<backend>/<key>`. [Secrets](SECRETS.md#where-a-secret-is-kept) can keep a value in any of them. The backend marked as the default also serves `bao://` references.

**Hand-offs**: some features save a credential they create straight into a secret Shared Value, so that no person needs to see it. CrowdSec's **Register Again** saves a new bouncer key or machine credentials this way (see [CrowdSec](CROWDSEC.md#registrations)), and CrowdSec notifications read their webhook address from a secret Shared Value. A hand-off creates a secret, or replaces an existing plain secret only when asked; it is audited as `stack-value.save` with the name only.

For programs that read a file instead, [config files](CONFIG-FILES.md) fill in the same secrets.

[Secrets](SECRETS.md) lists these secrets with every other one WeManageIt keeps, shows what uses each, and reveals one to an administrator who signs in again and gives a reason. A value something still uses cannot be deleted here; remove it there first, or ask for a forced delete under **Secrets**.

Somebody who is not an administrator can name a secret in a Stack, a container or an event trigger only with [access to it](SECRETS.md#who-may-use-a-secret). Visible variables need none.

## Containers and deployment configurations

In **Create Container** or **Edit & Redeploy**, enter **Shared value bindings**, one `ENV_KEY=SHARED_NAME` per line:

```text
DATABASE_PASSWORD=PRODUCTION_DB_PASSWORD
REGION=DEFAULT_REGION
```

The API accepts the same mapping in `bindings`. Up to 64 bindings are allowed. These inject literal container environment values and override matching entries in `env`; `$`, quotes and newlines are not shell-expanded. Image names, commands, labels and other fields are not template-expanded. Docker labels retain only the binding names. Reopening the editor returns the references and removes their concrete values from `env`. Removing a binding also removes its injected environment value unless you explicitly enter a literal replacement.

Create, replacement and image-update jobs resolve bindings before queue acceptance and store the resulting configuration in the encrypted job snapshot. Rotation or deletion does not change an accepted job. New submissions fail if any reference is missing. Rotation requires a new deployment; running containers are not automatically restarted. Backups retain their original environments under the normal replacement policy.

GitOps TOML deployment declarations support the same references:

```toml
[[deployment]]
name = "api"
environment = "production"
image = "example/api:1"
bindings = { DATABASE_PASSWORD = "PRODUCTION_DB_PASSWORD" }
```

Plans, diffs and exports contain references rather than resolved values. GitOps resolves references when the deployment step executes. Changing a shared value alone does not alter the declaration digest or trigger an unchanged GitOps resource: change the declaration and review/apply it to deploy a rotation. Missing references fail the deployment step before Docker is changed.

## Compose and builds

Use **Environment and shared values** in a stack to bind `REGION=DEFAULT_REGION`, then refer to `${REGION}` in Compose YAML or stack `.env` interpolation. Shared bindings override matching `.env` entries. Existing Compose process-control restrictions apply, including reserved `DOCKER_*`, `COMPOSE_*` and `PATH` keys. Direct stack jobs and Procedure submissions snapshot resolved values. See [STACKS.md](STACKS.md) for agent and host-file requirements.

For an existing host build context, select **Files on the Host**, bind `APP_VERSION=RELEASE_VERSION` and `PACKAGE_TOKEN=BUILD_PACKAGE_TOKEN`, and add `--build` to **Deploy arguments**. Use ordinary build arguments for non-secret configuration and a BuildKit secret mount for credentials:

```yaml
services:
  app:
    build:
      context: .
      args:
        APP_VERSION: ${APP_VERSION}
      secrets:
        - package_token
secrets:
  package_token:
    environment: PACKAGE_TOKEN
```

```dockerfile
# syntax=docker/dockerfile:1
FROM alpine:3.22
ARG APP_VERSION
LABEL app.version=$APP_VERSION
RUN --mount=type=secret,id=package_token,required=true \
    test -s /run/secrets/package_token
```

Replace the illustrative `RUN` with your package fetch command, reading the mounted file without printing its contents. Docker documents [Compose build arguments and secrets](https://docs.docker.com/reference/compose-file/build/) and [BuildKit secret mounts](https://docs.docker.com/build/building/secrets/). Secret values must not be passed as `ARG` or baked into `ENV`/image layers. This uses the existing host-file Compose build path; uploaded editor bundles do not include a build context. Standalone [image builds](BUILDS.md) take build secrets of their own, not shared-value bindings.

## Output and operational boundaries

Compose and container deployment execution output and returned errors mask literal bound values, including matches split across output writes. A trailing partial match is conservatively masked too. Both variables and secrets are masked; short values can obscure ordinary output. Encoded, transformed or separately emitted fragments cannot be reliably hidden. This is not a general workload-log scrubber. Administrators with Docker inspect access and host/engine administrators can still see runtime environment values. Use file-based Compose secrets when applications support them. Never echo credentials in a build or workload.

Tests cover encrypted storage and queued snapshots, role restrictions, conflicts, rotation/deletion, editor metadata, binding removal, GitOps references, build-option transport, and output masking. Browser checks cover central management, the compatible Compose dialog, container bindings and desktop/mobile layouts. Real Linux Docker/Compose builds, secret mounts and agent deployment remain a deployment acceptance check (SV-LIVE).
