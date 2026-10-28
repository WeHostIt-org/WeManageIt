# Pangolin

[Pangolin](https://docs.pangolin.net) owns routing, tunnels and network access. WeManageIt works with it in two ways:

- **The Pangolin plugin** links a Pangolin organization's routing and access to the containers, Compose services and servers WeManageIt manages: inventory, publishing, sites and connectors, blueprints, changes, recoveries, containment, events and role alignment. Install it from **Integrations → Marketplace** (official catalog). Its documentation is in its [README](https://git.wehostit.org/wehostit_public/wemanageit-plugins/-/blob/main/plugins/pangolin/README.md).
- **Running WeManageIt behind Pangolin**, below, which needs no plugin.

## Upgrading from the built-in integration

Pangolin was part of WeManageIt before plugin API 3. Upgrading keeps its tables and renames what referred to it: Procedure steps become the plugin's **Run an approved Pangolin change** and **Recover an application and move its Pangolin route** steps, alerts become the plugin's **Pangolin sites and targets** type, roles granted by Pangolin role bindings keep a `plugin:wemanageit.pangolin:` role source, and containment mitigations name the plugin.

Until the plugin is installed, those steps fail with a message saying so, and contained resources stay as they are in Pangolin. Installing the plugin carries over each connection under its old ID, with its inventory, links, changes, recoveries, events and role alignment; the install's Execution lists what it carried over. **Turn event streaming on again** for connections that streamed: the address Pangolin sends events to moved to `/hooks/plugins/wemanageit.pangolin/events/<connection>/<key>`.

## Running WeManageIt behind Pangolin

Pangolin can publish WeManageIt itself as an HTTP resource. Pangolin decides who reaches it; WeManageIt still signs people in and checks its own roles.

- **Address**: set the public origin under **Security & Access → Identity & Access → Providers → Sign-In Settings** to the Pangolin address, such as `https://manage.example.com`. OIDC callbacks (`/auth/callback/<provider>`), approval links, plugin hooks and the address Actions call are built from it, never from `Host` or `X-Forwarded-Host`.
- **Sign-in**: Pangolin sign-in in front of WeManageIt is an extra gate, not a WeManageIt login. A shared OIDC provider (where your Pangolin edition supports one) can sign people in to both, but each keeps its own authorization. WeManageIt **never** reads identity or roles from proxy headers (`Remote-User`, `Remote-Email`, `Remote-Role`, `X-Forwarded-User`, `X-Auth-Request-User`): a request carrying them is anonymous unless it has a WeManageIt session or API key, and a viewer stays a viewer.
- **WebSockets**: terminals, job and execution streams and the API socket (`/api/ws`) work through Pangolin's proxy with the browser's WeManageIt session.
- **API and CLI**: API clients keep using `Authorization: Bearer <WeManageIt API key>`. To pass a Pangolin resource that requires sign-in, create a resource **access token** in Pangolin and give `wmi` it as `WMI_PANGOLIN_TOKEN=<id>.<token>`. It is sent as Pangolin's `P-Access-Token-Id` and `P-Access-Token` headers on every request, including terminal WebSockets. Pangolin's header authentication uses HTTP Basic `Authorization`, which would replace the API key, so use access tokens for API clients instead.
- **Agents** connect to Core outbound with their own certificates and enrollment; give them a route that does not require Pangolin sign-in (a separate resource, or a direct address).
- **Plugin hooks** (`/hooks/plugins/…`), such as the Pangolin plugin's event stream, need a route that does not require Pangolin sign-in too.

`TestBehindPangolin` covers this: Core behind a Pangolin-like proxy that injects identity headers, WebSockets, CLI tokens and OIDC callbacks.
