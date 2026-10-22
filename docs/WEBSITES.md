# Websites

**Websites** edits websites your team already runs. Git holds each site's source, and a container that WeManageIt manages runs the image built from it. Editors change content through forms. The changes are reviewed and published as one commit, and the release then replaces the running container with CI's image of that commit.

Sites keep their own framework, components and styling. Nothing is converted to a builder format, and WeManageIt never renders a site with its own templates. Product context is in [PRODUCT.md](../PRODUCT.md), and the interaction design is in [the Websites concept](design/websites/README.md).

## Connecting a site

Administrators connect a site under **Websites › Sites › Connect a website**:

| Field | Meaning |
| --- | --- |
| Name, Domains | How the site is listed and searched. |
| Git repository, Branch | A repository saved under Integrations › Git repositories. Published changes are committed to the branch (empty uses the repository's). |
| Content directory, Asset directories | Where the site keeps its JSON content files and its images. |
| Server | The environment that runs the site. |
| Container or Compose service | The container that serves the site. For a Compose service, name its container, such as `site-web-1`. |
| Image repository | The image CI pushes, without a tag, such as `registry.example.com/team/site`. |
| Check address | Fetched after each release starts (see below). Empty uses the first domain over HTTPS. |
| Preview server, Dockerfile, Port | Where and how [previews](#previews) are built and served. |

## Releases

Publishing commits the draft to the branch. The release then:

1. **Waits for CI's image.** It asks the registry for the image repository tagged with the commit: GitLab's 8-character short SHA, Git's 7-character one or the full SHA. It waits up to 45 minutes.
2. **Replaces what runs the site.**
   - A **standalone container** is recreated with the new image and its full configuration. The previous container is kept, stopped, until the new one passes its checks.
   - A **Compose service** is found from the container's Compose labels. Its project must be saved in WeManageIt under **Stacks**. The release image is pulled and tagged as the image reference the service's definition names, such as `registry.example.com/team/site:latest`. Then that service alone is deployed again from the saved stack, without pulling, so Compose recreates it with the release image. A service that names its image by digest cannot be replaced this way; name it by tag.
3. **Checks the new version.** The container must run and, when its image has a health check, report healthy (90 seconds). The site must then answer its **check address** with a status below 400 within the same time; up to 5 redirects are followed. A site with no domains and no check address is not checked over HTTP, and the release log says so.
   - The check is guarded like uptime probes. Every connection is checked against the address it reaches, after name resolution and on every redirect. Loopback, link-local, multicast and cloud metadata addresses are never reached. Private networks are allowed, but a check that starts at a public address is not redirected to a private one. No proxy from the environment is used.
   - Only the status is used: the body is discarded, and the log names the problem (refused address, time-out, certificate, name) without the addresses resolved.
4. **Goes back when a check fails.** A standalone container is recreated with the image it ran before. A Compose service's previous image ID is tagged as its reference again and the service is redeployed. The release is marked failed with the reason; the commit stays on the branch.

Each release records its commit, image, digest, approver, log and outcome. **Deploy again** retries a failed release or goes back to an earlier one.

The Compose path keeps the service's definition unchanged: the commit is recorded on the release, while the server's local tag for the service's reference names the release image. A later `docker compose pull` of that project fetches the registry's version of the reference again.

## Previews

**Websites › Preview** builds the site from its own source and runs it for a while at its own address, so editors see their changes exactly as the site's code renders them, before anyone publishes.

- **Draft** builds the draft's base commit with the draft's content, image and code changes written over it.
- **Live** builds the deployed commit, or the branch head before any release.

A preview of the same source that is already building or running is reused, and its time is extended.

### Setting up

1. An administrator sets a **preview domain** under **Websites › Sites › Previews**, such as `preview.example.com`.
   - Point a wildcard DNS record (`*.preview.example.com`) at WeManageIt, with a certificate that covers it: on your reverse proxy, or in WeManageIt's own HTTPS settings.
   - The domain must be apart from WeManageIt's own address. Previews are off until it is set.
2. The site's connection names the **preview server**, its **Dockerfile** and the **port** the built image serves the site on.
   - The preview server is a server with the agent, started with `-builds`. Without one, the site's own server is used.
   - The Dockerfile defaults to `Dockerfile`, and the port to 80.
3. **Minutes a preview runs** (10–1440, default 60) counts from when the preview is ready.

### What happens

1. **Fetch the source.** The commit's archive is written to a temporary file; for a draft, the changed files are written over it.
2. **Build the image.** The agent builds the Dockerfile from that archive. The build uses the existing image build path, tagged `wmi-preview/<site>:<preview>`. Nothing is pushed. The build gets registry credentials only to pull base images; it gets no build secrets and none of the site's runtime settings.
3. **Start the container**, with nothing from the production container (no environment, volumes or published ports), on the internal `wmi-previews` network with no route out. It runs with 512 MiB of memory, one CPU, 256 processes, all capabilities dropped except those web servers need to start, `no-new-privileges`, and no restart.
4. **Wait for the site to answer** on its port, for up to 90 seconds. A container that stops first fails the preview, with its last output in the log.

Each step, the build's output and any failure are shown as they happen. A preview that WeManageIt was building when it stopped is marked failed, and its container is removed. Previews stop by themselves when their time runs out, or with **Stop**: the container and image are removed. At most 4 previews per site, and 20 in all, build or run at once.

### Isolation

A preview runs the site's own scripts, which an administrator may have changed in Code, so it is kept away from WeManageIt:

- **Its own origin.** A preview is served only at `p-<random>.<preview domain>`, with 120 random bits in the name. Nothing of WeManageIt answers on those hosts: no app, no API, no sign-in. WeManageIt's own address never serves a preview.
- **No cookies or credentials.** Requests to the preview carry no cookies, `Authorization` or forwarding headers, and the preview cannot set cookies.
- **A sandbox.** Every answer carries `Content-Security-Policy: sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox`. The site's scripts therefore run in an opaque origin without cookies or storage. `frame-ancestors` names only the WeManageIt address that started the preview, `form-action 'none'` stops form submissions, and `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` and `X-Robots-Tag: noindex` are set too.
- **GET and HEAD only.** Previews are for looking at, so other methods are refused.
- **Reached only through the agent.** Core asks the agent for each request (`preview-http`). The agent answers only for a container labelled with that preview's ID, on the preview network, at its labelled port. It passes on only `Accept`, `Accept-Language`, `If-None-Match`, `If-Modified-Since`, `Range` and `User-Agent`.

Anyone with the address can open a preview while it runs, as with a share link, so treat the address like one.

## Tests

`TestWebsites` in `internal/server` covers connecting, membership, drafts, review, publishing and releases against a real Git fixture, with stand-ins for the registry, the engine and the site's address: standalone and Compose deploys, health-check and HTTP-check failures with their rollbacks, and missing images. It also covers previews, with a stand-in agent:
- the draft's files are written into the build's archive;
- previews are reused, and the live source is built without the draft;
- the preview host answers without cookies or credentials and under the sandbox, and WeManageIt's API is not reachable there;
- other methods, unknown hosts, stopping and expiry are handled;
- a failed build reports its output.

Unit tests are in `internal/modules/websites`, including the archive overlay and the sandbox policy. `TestPreviewRequest` in `internal/agent` checks that the agent relays only to labelled previews.
