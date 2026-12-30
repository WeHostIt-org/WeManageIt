# Supply Chain

**Security & Access → Supply Chain** shows where the images you run come from, what is in them, and what may be deployed. It is part of the full app and of [WeSecureIt](WESECUREIT.md).

It builds on what is already there: component lists come from [vulnerability scans](VULNERABILITIES.md), and registries and their accounts from [Registries](REGISTRIES.md). Nothing is scanned twice.

| Tab | What it is for |
|---|---|
| Images | Every image that runs: who signed it, what it is built on, and its component lists |
| Components | Find what uses a package |
| Rules | Who you trust, what must be signed before it is deployed, and what the rules decided |
| Licences | The licences your components bring, against your lists |
| VEX | Statements about vulnerabilities that do not matter for an image |
| Settings | Licence lists, operating system end dates, public registries, images without a rule and limits |

Images are read every 15 minutes. **Check Signatures** in an image's menu asks its registry at once.

## Find a Component

Type a part of a name, such as `openssl`, or a package URL, such as `pkg:npm/lodash@4.17.21`. A package URL without a version finds every version. The result names each container and Server that has it.

Images without a component list are not covered. **Images → No Component List** shows which those are.

## Component Lists from Your Pipeline

A build pipeline can hand in the component list (SBOM) of each image it builds, as CycloneDX or SPDX JSON. Name the image with its digest, so that the list belongs to exactly that content:

```sh
wmi supply-chain sbom registry.example.com/team/web@sha256:… sbom.json --stack STACK_ID
```

or, without the command line client:

```sh
jq -n --arg image "$IMAGE@$DIGEST" --rawfile content sbom.json '{image: $image, content: $content}' |
  curl --fail -H "Authorization: Bearer $WMI_API_KEY" -H "Content-Type: application/json" --data-binary @- \
  https://wemanageit.example.com/api/supply-chain/sboms
```

The API key needs the operator role. If its owner is limited to some Servers or Stacks, it can hand in lists only for images that one of those Servers runs or that the Stack named with `--stack` uses. `--stack` is optional otherwise.

A list has at most 16 MiB, and one person's keys can hand in 120 an hour. An administrator changes both under **Settings**, up to 64 MiB.

Handing in the same image and format again replaces the list.

The list can be searched at once. It is matched against vulnerability data at once when an administrator hands it in, otherwise with the next refresh of that data. This also covers images that run nowhere yet. Those are marked **Built Only**.

## Trusted Signers

Signatures count only when they come from someone you trust. Under **Rules → Trusted Signers**, add:

- **A public key** (PEM), when your images are signed with a key.
- **An authority**, when your pipelines sign with short-lived certificates: its certificates, and the public keys of the transparency log that proves when something was signed. Both are PEM.

WeManageIt reads signatures and build provenance from the image's own registry, in the formats of Sigstore: signature and attestation tags, and bundles found through the registry's referrers list. It checks them itself and asks no other service.

An image is then:

| State | Meaning |
|---|---|
| Signed | At least one signature by someone you trust |
| Not Trusted | It has signatures, but none that you trust. The reason is shown |
| Unsigned | Its registry has no signature for it |
| Not Checked | Nobody is trusted yet, the registry could not be read, or the image was not pulled from a registry |

A signature belongs to one digest. One copied from another image does not count.

## Deployment Rules

Without rules, any image may be deployed. A rule says who must have signed the images it covers:

1. **Images**: name patterns, such as `registry.example.com/team/*`.
2. **If Not Met**: **Warn and Deploy**, or **Block the Deployment**.
3. **Signed By**: the keys and authorities it accepts. With an authority, also name the identity, such as `https://git.example.com/team/*`, and its exact issuer.
4. **Built From** (optional): the source repositories the image may be built from. The build provenance or the signer's certificate must name one.
5. **Servers** (optional): leave empty for every Server.

Start with **Warn**, look at **Decisions** for a while, then switch to **Block**.

Every rule that covers an image must be met. What cannot be checked does not meet a rule: a registry that is down blocks a deployment that a blocking rule covers.

An image is matched by its full name in one spelling: `docker.io/library/nginx`, `index.docker.io/nginx`, `nginx` and `Registry.Example.com:443/…` against `registry.example.com/…` are the same to a rule. An image given by its ID or a local tag is matched by the registry names its content has on the Server.

### Signers Are Required

A rule that is next to an authority must name its signers, because an authority vouches for anyone. A rule without signers is met only by a trusted **key**, and cannot be saved while an authority is trusted.

Rules from before this requirement that named no signers show **Needs Signers**. They are not enforced: they only warn, with a notice at the top of **Rules**, until an administrator names who must sign.

### Images Without a Rule

On the page's **Settings** tab, **Images Without a Rule** decides about every image that no rule covers: **Allow** (the default), **Warn** or **Block**. Each is listed under **Decisions** in any case, so you can see what your rules miss.

### What Is Checked

| Deployment | How |
|---|---|
| Stacks: deploy, create and start, also from Git, [Update Proposals](UPDATE-PROPOSALS.md) and website previews | After the pull, before anything restarts |
| Containers: create, replace, move and relocate | The same |
| Swarm: services and stacks | The service is pinned to the digest that was checked |
| Kubernetes: manifests, Helm charts, image changes and the API proxy | Under a blocking rule the image must be written with its digest, because the cluster pulls it itself |
| [Tenants](TENANCY.md): stacks and containers | On the way to the server. A tenant only uses images that are there already; the work is pinned to what was checked. A tenant learns which image was refused, not the rule |

These rules never replace another check, and no other check replaces them. A deployment has to pass each one, in this order, and the first that refuses ends it:

1. The server's own restrictions, or the tenant's limits
2. [Readiness](READINESS.md) rules
3. [Deploy Policies](DEPLOY-POLICIES.md) and [vulnerability](VULNERABILITIES.md) rules. For a Stack the policies come first, since they only read its file; for a container the vulnerability rules do
4. Supply chain rules, last, on the images as they are then

An override or an exception in Deploy Policies does not skip the supply chain rules.

What runs is exactly the content that was checked: a container is created from its ID, and a Stack is compared after it starts. A tag that moves in between stops the deployment.

> **Not checked.** These paths can start an image without a decision, so do not rely on a rule for them:
>
> - commands typed in a terminal, and anything else done outside WeManageIt, unless [Starts Outside a Deployment](#starts-outside-a-deployment) is on
> - starting or restarting a container that exists already, unless [Starts Outside a Deployment](#starts-outside-a-deployment) is on, and a Kubernetes workload in any case
> - rollbacks and restores from a backup: putting back what ran before is always possible, so a rule cannot stand in the way
> - jobs a [fleet](FLEETS.md) runs on edge servers
> - images inside custom Kubernetes resources that an operator starts
> - images a Stack's own deployment script starts beyond those its Compose file lists
> - the tool containers of Actions, infrastructure code, backup checks and security scans, and WeManageIt's own upgrade
>
> A built image has no signature at a registry yet. It is checked when it is deployed, not when it is built.

Each decision is listed under **Decisions** for a year and written to the audit log.

### Starts Outside a Deployment

A deployment is checked once. Afterwards a container can start again without Core: after a reboot, by its restart policy, or by a command typed on the server, also while Core is away. The setting **Containers That Start Outside a Deployment** (under **Settings**) has each server's agent hold those starts to the same rules:

| Choice | What the agent does when an image does not meet the rules |
|---|---|
| **Do Not Check** (the default) | Nothing. It does not look |
| **Report** | It tells Core, which lists a warning under **Decisions** |
| **Stop the Container** | It stops the container and tells Core. A rule that only warns still only warns |

Before you choose **Stop the Container**, look at **Starts Outside a Deployment** under **Rules**: it lists, for each server, the images that would not be let start again. Sign them, change the rule, or choose **Allow on This Server** for an image, with a reason. The allowance ends when you remove it, or a day after the last container with the image is gone. An image that a rollback put back is allowed by itself.

How it works:

- Core gives each agent the rules for its server and the images there that meet them, whenever something changes and at least every hour. The agent keeps them on the server.
- A container that starts from any other image is a question to Core. Core may ask the registry; a check it kept counts however old it is, so a registry that is down does not stop what ran before.
- While Core cannot be reached, the agent decides by the rules it kept: an image that a blocking rule covers and that Core never accepted is stopped. Core lists what happened when it is back.
- After the agent itself was away, it looks at everything that started in the meantime.

Its limits:

- The container has started before the agent can look, so it runs for a moment, usually less than a second when the agent decides alone and longer when a registry has to be read.
- A Swarm would start a stopped task again, so tasks are only reported. So are WeManageIt's own containers, because without them nobody could change a rule.
- A container that WeManageIt creates itself, such as an Action's tool container or a restored one, is not judged at its first start. Later starts are.
- Servers without an agent and Kubernetes clusters are not watched. Somebody with full rights on a server can stop the agent.

## Base Images

When an image names its base (the labels `org.opencontainers.image.base.name` and `org.opencontainers.image.base.digest`), its registry is asked which build of it is current. **Newer Build** means that rebuilding the image brings updates.

**No More Updates** means that the image's operating system release no longer gets any. The dates are under **Settings**; add your own systems there, one per line with the date last.

If an open [update proposal](UPDATE-PROPOSALS.md) changes the image or its base, it is linked.

## Licences

Enter patterns under **Settings**, by their [SPDX](https://spdx.org/licenses/) names: **Denied Licences** such as `AGPL-*`, and **Allowed Licences** if only listed ones are fine. Denied wins over allowed.

Combined licences are understood: for `MIT OR GPL-3.0-only` the better choice counts, for `MIT AND GPL-3.0-only` the worse part. `GPL-2.0-only WITH Classpath-exception-2.0` can be listed as it is.

The report shows what needs attention. **Add Exception** accepts a licence for a component, with a reason and an end within two years. **Export CSV** has every component that is not allowed.

The report shows what component lists say, which can be wrong or missing. It is not legal advice.

## VEX Statements

A VEX statement says whether a vulnerability matters for an image. Add one, or import an OpenVEX or CycloneDX document from an image's publisher.

- Name the image without a digest for every version of it, or with one for that version only.
- Name a package to cover only that package.
- **Not Affected** and **Fixed** suppress the findings. They do so as an exception under **Vulnerabilities**: if exceptions need a second administrator, these do too, and **Covers** shows how many wait.
- **Affected** and **Under Investigation** suppress nothing.
- The newest statement about the same vulnerability, image and package counts. Removing it brings the one before back.
- Each statement ends within a year, so someone looks at it again. Its findings then show again.
- A statement counts only while the person who added it is still an administrator. Otherwise it stays in the list, marked, and suppresses nothing. Add it again to keep it.

**Export** writes the current statements as one OpenVEX document.

## Who May Do What

| | Viewer | Operator | Administrator |
|---|---|---|---|
| Read and export | Yes | Yes | Yes |
| Check signatures, hand in component lists | | Yes | Yes |
| Signers, rules, exceptions, statements, settings | | | Yes |

People limited to some Servers under **Vulnerabilities → Policy** see only what runs there, and no lists of images that run nowhere.

The page is closed to [tenants](TENANCY.md), because it shows what runs on the platform's Servers. The rules still apply to what tenants deploy.

## Security

- Registry accounts come from the sealed store and go only to the registry and its [allowed sign-in hosts](REGISTRIES.md). They are never in checks, decisions or the audit log.
- Only registries saved under Registries or listed under **Public Registries** are asked, always over checked TLS.
- Everything a registry answers is size-limited, and everything read by digest is compared with it.
- Some registries send large files from a separate storage host. It gets no credentials, and must have a public address.

## Command Line, API and AI

`wmi supply-chain search | images | sbom | vex` ([CLI](CLI.md#supply-chain)), the routes below `/api/supply-chain` ([API](API.md)), and two reading [MCP](MCP.md) tools.
