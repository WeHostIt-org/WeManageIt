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

## Tests

`TestWebsites` in `internal/server` covers connecting, membership, drafts, review, publishing and releases against a real Git fixture, with stand-ins for the registry, the engine and the site's address: standalone and Compose deploys, health-check and HTTP-check failures with their rollbacks, and missing images. Unit tests are in `internal/modules/websites`.
