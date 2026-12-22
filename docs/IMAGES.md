# Docker image management

**Infrastructure → Images** (and the **Images** tab of a Server's page) lists the images on each environment's engine, the containers that use each one, and whether newer images are available. Administrators can view layers and raw inspection, remove or untag images, prune unused ones, and pull. Every connection type is supported: the local socket, TLS engines and agent-managed servers. Source product names identify requirements; this is not Komodo or Portainer compatibility.

## What the list shows

- **Images:** each image's tags, with its short ID and creation date under them, its size, and how many containers (running or stopped) use it. Untagged images left behind by rebuilt or re-pulled tags are shown as dangling.
- **Summary:** the totals, the space taken by images no container uses and, after a check, how many updates are available.
- **Search and filters:** search tags and IDs, and filter to in use, unused, dangling or updates available.

Everyone who can see the environment can list its images. Inspection and layers are administrator-only, because build arguments and environment values baked into an image can contain secrets.

## Checking for newer images

**Check For Updates** (operators and administrators) asks each image's registry which digest it now serves for every local tag, up to 100 tags per check:

| Badge | Meaning |
|---|---|
| Up to date | The registry serves the digest that was pulled for this tag. |
| Update available | The tag now points to a different image. **Pull Update** fetches it. |
| Local only | The image was built or loaded on this engine, so there is no registry digest to compare. |
| Check failed | The registry could not be reached, or needs credentials; hover for the reason. |

- **Credentials:** checks use a matching registry's credentials from [Registries](REGISTRIES.md), or anonymous access for public images.
- **No pulls:** checks never pull. They use `HEAD` requests, which do not count towards Docker Hub's pull limits.
- **Redeploying:** pulling an update does not change running containers. Redeploy them (a container's **Edit / redeploy**, or a Stack deploy) to use the new image. A Stack's **Deploy** pulls on its own the services whose registry has a newer image, and **Pull Images** pulls a Stack's images without recreating anything; see [Pulling images](STACKS.md#pulling-images).
- **Scheduling:** this check runs when asked. Scheduled checks of the images containers run, notifications and automatic redeploys are under [Image Updates](IMAGE-UPDATES.md).

## Removing and pruning

- **Remove** deletes an image with all its tags. If it has several tags, you can untag just one instead. Docker refuses to remove images that containers use (running or stopped) or that have several tags, unless you choose **Force removal**. Existing containers keep running, but recreating them pulls the image again.
- **Prune** (after a line at the end of the header) names the Server it prunes and runs as an execution, with its output kept in Executions:
  - by default (**Dangling images only**) it removes dangling images;
  - **Every image no container uses** removes any image without a container. Stopped containers count as using their image.

  The execution reports what was removed and how much space was reclaimed.
- **Pull Image** queues a pull and applies matching registry credentials.

Removals and prunes are administrator-only. Removals are audited, and prunes appear in Executions.

## API

See the [OpenAPI contract](openapi.json):

- `GET /api/environments/{id}/images`;
- `GET .../images/{image}/inspect` and `.../images/{image}/history`;
- `DELETE .../images/{image}` with an optional `{"tag", "force"}` body;
- `POST .../images/prune` with `{"all"}` (202 job);
- `POST .../images/updates`;
- `POST .../images/pull`.

`{image}` is an image ID (`sha256:…` or at least 12 hex characters).

## Verification

- `internal/modules/registries` checks image-reference parsing (Docker Hub `library/`, ports, `localhost`, digests) and manifest digest lookups, with stored credentials and anonymously.
- `internal/server` `TestImageManagement` runs the full server against a TLS engine fixture and a TLS registry fixture. It covers:
  - listing order, tags, dangling images and usage counts;
  - role checks;
  - layers and inspection;
  - in-use refusal, untagging only this image's tags, and forced removal, with the exact engine calls;
  - both prune modes and reclaimed space;
  - update statuses using registry credentials;
  - audit records.
- `web/tests/images.mjs` (`npm run test:images`) runs the UI against the real server with HTTPS fixtures:
  - listing, summary, filters and search;
  - an update check, then pulling the update with stored credentials;
  - layers and inspection;
  - removal refused, then a forced untag;
  - pruning unused images;
  - operator and viewer restrictions, and the 390px layout.

Live acceptance (`IMG-LIVE`) still requires real engines (local socket, TLS and agent), multi-architecture images on Docker Hub and GHCR, and large inventories.
