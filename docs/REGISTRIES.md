# Container registries

**Integrations → Registries** (administrators only) stores credentials for private container registries. WeManageIt uses them automatically whenever an environment pulls an image from that registry: image pulls, container creation and redeployment, Procedures, Resource Syncs, and Compose stacks, including Git-backed stacks. You can also browse a registry's repositories and tags and pull a tag to any environment. Source product names identify requirements; this is not Komodo or Portainer compatibility.

## Supported registries

| Provider | Address | User name | Secret |
|---|---|---|---|
| Docker Hub | `docker.io` | Docker ID | Personal access token |
| GitHub Container Registry | `ghcr.io` | GitHub user | Personal access token with `read:packages` |
| GitLab | `registry.gitlab.com` or your instance | User or deploy-token user | Access or deploy token |
| Quay.io | `quay.io` | User or robot account | Password or robot token |
| Google Artifact Registry / GCR | `REGION-docker.pkg.dev`, `gcr.io` | `_json_key` | Service account JSON key |
| Azure Container Registry | `NAME.azurecr.io` | Service principal ID or admin user | Password |
| Amazon ECR | `ACCOUNT.dkr.ecr.REGION.amazonaws.com` | Access key ID | Secret access key |
| Other / self-hosted | Any host and optional port | User name | Password or token |

**Amazon ECR** passwords expire after 12 hours. WeManageIt therefore stores the IAM access key, and exchanges it for a fresh registry password each time the registry is used. The key needs `ecr:GetAuthorizationToken`, plus `ecr:DescribeRepositories` for browsing.

## Which credentials a pull uses

The registry is chosen by the image's host. `nginx` and `team/app` are Docker Hub images, and `ghcr.io/team/app` is a GHCR image.

- **Scope:** a registry can apply to every environment (the default), or only to the environments and [environment groups](FLEETS.md) ticked under **Use for**. A group's registry applies to the environments in the group, including ones that join it later.
- **Precedence:** one registry per address may apply everywhere. Others for the same address must name environments or groups. An environment's own registry wins, then one limited to a group it belongs to, then the global one. Two registries for one address may not share an environment or a group.
- **When:** credentials are looked up when the pull runs, never stored with a queued job. Rotating a token therefore affects every later pull, including scheduled Procedures. If Core cannot read a registry's secret (for example a missing secret file), the pull fails with that reason rather than continuing anonymously.
- **Containers:** the engine receives the credentials for the single pull (Docker's `X-Registry-Auth`). They are not saved on the engine.
- **Compose:** each run writes a temporary Docker `config.json` holding every registry that applies to the environment, and removes it afterwards. On agent-managed servers, Core sends the same file with that run only.
- **Agents:** private pulls on an agent-managed server need an agent upgraded together with this release. Older agents drop the credentials and pull anonymously.

## Secrets

- **Stored:** passwords and tokens are encrypted with Core's master key. They are never returned by the API or UI; to change one, enter it again.
- **Secret file:** a secret can instead be read from a file on Core, such as a Docker secret (`/run/secrets/ghcr_token`). The API shows only the path. The file is read each time the registry is used, so it can be rotated without visiting WeManageIt.
- **Self-signed certificates:** for a registry with a private certificate authority, paste the CA certificate so that Core can test and browse it. Docker engines must trust that CA themselves (`/etc/docker/certs.d/HOST/ca.crt`) to pull.

- **Sign-in hosts:** many registries send clients to another host to sign in, and name that host themselves. WeManageIt sends credentials only to the registry's own host and to the hosts allowed for it under **Sign-In Hosts** at the bottom of the page. Docker Hub, GitLab.com, DigitalOcean, Red Hat and LinuxServer are there from the start. A self-hosted GitLab usually signs in at its web address, so add a line such as `registry.example.com git.example.com`; until then, tests, browsing and version checks from Core fail and name the host to allow. Pulls by Docker engines are not affected.

## Testing and browsing

- **Test Connection** signs in to the registry API from Core and reports whether the credentials were accepted.
- **List Repositories** lists repositories from:
  - the registry catalog (self-hosted registries, Harbor, Azure, Google);
  - the Docker Hub account;
  - Amazon ECR.

  GitHub, GitLab.com and Quay do not list repositories, so enter a repository name to see its tags.
- **Pull** on a tag queues an image pull on the environment you choose, which you can follow in Executions.

## Vulnerability scans

A registry that scans the images it holds shows what it found beside each tag: the worst counts, **Nothing Found** or
**Not Scanned Yet**. **Show Findings** lists up to 200, worst first, with the affected packages and the version that fixes
each. WeManageIt only reads the registry's own scanner; it scans nothing here.

The **Registry** add-on in the Marketplace runs such a registry (zot). It is saved under Registries by itself, and its
settings hold the clean-up rules and the scans. Other registries that offer zot's search endpoint work too. The hosted
registries have none, so they show no scans.

## API

See the [OpenAPI contract](openapi.json):

- `GET/POST /api/registries` and `PUT/DELETE /api/registries/{id}` (versioned);
- `GET/PUT /api/registries/settings` (versioned): the sign-in hosts;
- `POST /api/registries/{id}/test`;
- `GET /api/registries/{id}/repositories`;
- `GET /api/registries/{id}/tags?repository=team/app`;
- `GET /api/registries/{id}/scans?repository=team/app` and `GET /api/registries/{id}/findings?repository=team/app&tag=1.0`.

Pull with `POST /api/environments/{id}/images/pull`. [Image builds](BUILDS.md) push with the same credentials when **Push** is on.

## Not included

- Registry credentials held on agents instead of Core.
- Searching Docker Hub's public catalogue.
- Business Edition governance: registry policies, per-team registry access, and fleet-wide rules (WMI-0438–0440). Registries are administrator-only.

## Verification

- `internal/modules/registries`:
  - AWS Signature Version 4 is checked against the published AWS example.
  - `TestRegistries` covers:
    - validation and roles;
    - secrets and CA certificates never being returned;
    - scope conflicts and environment-specific precedence;
    - Docker Hub image matching and secret files, including an unreadable file;
    - Compose `config.json` contents and versioned updates;
    - a TLS registry with a private CA: the token handshake, catalog pagination, tags, errors and a wrong password;
    - registries without a catalog, Docker Hub account listing, and Amazon ECR token exchange and repository pages;
    - audit records.
- `internal/modules/containers` checks that pulls send the registry's credentials, fail when credentials cannot be resolved, and stay anonymous otherwise.
- `internal/modules/stacks` checks that Compose reads the credentials on Core and that Core sends them to agents (upgrading legacy runs only when needed); agents use only what Core sends.
- `internal/agent` `TestRegistryAuthThroughAgent` checks that credentials reach the server's Docker engine through a real enrolled agent.
- `web/tests/registries.mjs` (`npm run test:registries`) runs the UI against the real server, an HTTPS registry fixture and an HTTPS engine fixture:
  - provider presets, saving with a private CA, and secrets never shown;
  - connection test success and failure;
  - browsing, and pulling a tag with the stored credentials;
  - environment scoping, viewer restrictions, the mobile layout and deletion.

Live acceptance (`REG-LIVE`) still requires pulls from real Docker Hub, GHCR, GitLab, Google, Azure and ECR accounts, on direct engines and agents, including Compose stacks.
