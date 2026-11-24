# Build runners

A **Build Runner** is where [image builds](BUILDS.md) and [checkouts](CHECKOUTS.md) run when one fixed server is not enough. Build runners were called Builders before Automation v2. The API and object type keep the name `builder` (`/api/builders`), and old `#Builders` links still open the page. The [Flow Builder](FLOWS.md#the-flow-builder) is something else: the canvas for editing Flows.

Build runners cover Komodo's Builder resources; they are not compatible with Komodo's API. They are under **Automation → Build Runners** and are for administrators.

There are two kinds:

- **Servers you manage:** a pool of Docker engines and agent-managed servers. Each run takes the least busy online server with a free slot (**Runs per Server at once**, 1–16). When every server is busy or offline, the run waits, saying so in its output, until a slot frees. Simultaneous runs therefore spread across the pool.
- **Temporary AWS instances:** each run launches one EC2 instance, on-demand or Spot, runs the work on it and terminates it.

Choose a Build Runner as **Build on** in an image build, or **Runs on** in a checkout.

## Server pools

- Any Docker server or engine can join a pool, and a server can be in several pools. Slots are counted per pool.
- Agent servers that are offline are skipped. Direct engines are assumed reachable.
- A slot is held for the run's execution and freed when it ends, including after a crash or a cancelled run.
- Checkouts need servers that run the agent, so a pool used by checkouts must contain only agent servers.
- Builds on agent servers need the agent's `-builds` flag, and checkouts need `-checkouts`, as on a single server.

**Check Servers** reports how many of the pool's servers can take work.

## AWS instances

Settings: region, access key ID and secret access key (stored encrypted, write-only), the AMI, instance type, and optionally a subnet, security groups, key pair and instance profile.

- **Spot:** use Spot capacity, optionally with a maximum price per hour. **Launch on-demand when Spot capacity is refused** retries on-demand when AWS answers with a capacity or price error.
- **Instances at once** (1–50): later runs wait for an instance to finish.
- **Core address for instances:** the HTTPS address instances use to reach Core. It defaults to the public URL in Settings. Add **Core CA** when Core uses a private or [generated certificate](TLS.md).
- **Agent image:** defaults to WeManageIt's registry image. Use the **Setup script** for `docker login` when the image is private.
- **Minutes to start** (2–60) and **Time limit** (10–1440 minutes).

### What a run does

1. Core records the instance and issues a one-time onboarding key, valid only until the start deadline.
2. It launches the instance with a first-boot script. The script installs Docker when the AMI lacks it (`dnf`, `yum` or `apt-get`), runs your setup script, and starts the agent container with `-builds` and `-checkouts`. The instance is set to terminate when it shuts down, and the script schedules a shutdown at the time limit, so it ends even if Core cannot reach AWS.
3. Core waits for the agent to enroll and connect (it appears briefly under Servers), then runs the build or checkout on it.
4. Afterwards, whether the work succeeded, failed or was cancelled, Core revokes the key, removes the server and terminates the instance.

A minute-by-minute cleanup terminates instances whose execution has ended, for example after a Core restart. It also retries terminations AWS refused. The Build Runners page lists recent instances with their state and any error.

**Check AWS Access** asks AWS for a dry-run launch with the saved settings. It confirms the credentials, permissions, AMI and network settings without starting anything.

### AWS permissions

The access key needs `ec2:RunInstances`, `ec2:TerminateInstances` and `ec2:CreateTags`, and `iam:PassRole` when you set an instance profile. Instances need outbound HTTPS to Core, the agent image registry and whatever the build pulls or pushes. No inbound ports are needed.

## Builds and checkouts on a Build Runner

- **Image builds** on a Build Runner must push their images, because the server that built them may be gone or different next time. They can use a Git repository or a Dockerfile written in WeManageIt, not a context on a server. Registry credentials scoped to particular environments do not apply to temporary instances; use credentials for every environment, or an instance profile for ECR.
- **Checkouts** on a Build Runner start from a fresh clone each time: the on-clone script runs, then the command for **Run**, and the directory is removed afterwards. **Remove From Server** does not apply. Their operations can run at the same time, spread across the Build Runner.
- **Git webhooks:** the **Pull checkout** action pulls the pushed commit into a checkout. On a Build Runner with a saved command, each push clones afresh and runs that command, for example tests or a build script. **Build image** triggers work for builds on Build runners as for any build.

## API

- `GET /api/builders`, `POST /api/builders`, `PUT /api/builders/{id}` (current `version`) and `DELETE /api/builders/{id}` (refused while builds or checkouts use it, or its instances are not yet terminated).
- `POST /api/builders/{id}/check`.
- Builds and checkouts take `builderId` instead of `environmentId`.

See the [OpenAPI contract](openapi.json).

## Verification

- `internal/modules/builders` tests run against PostgreSQL with stand-ins for the agent hooks and a fake EC2 endpoint that checks Signature Version 4. They cover:
  - spreading simultaneous runs, waiting for a free slot, freeing slots of ended executions, cancelled waits, slots per server and agent-only pools;
  - Spot launches falling back to on-demand, the first-boot script, the instance limit, teardown, a boot timeout that still terminates, the reaper and the dry-run check.
- `internal/server` `TestImageBuilds` runs two builds at once on a pool of two engines and checks each went to a different engine and pushed.
- `internal/server` `TestCheckouts` runs a checkout on a Builder through a real enrolled agent. It checks the fresh clone, the command, removal of the directory, a GitLab push webhook running the saved command at the pushed commit, and validation.

Live acceptance (`BUILDER-LIVE`) still requires real EC2 launches (on-demand and Spot, with interruptions), the first-boot script on Amazon Linux, Ubuntu and Debian AMIs, and pools of real build servers under load.

## Desktop app

The desktop app shows Build Runners as the web does: New Build Runner, Edit, Check Servers or Check AWS Access and Edit Details are native. The AWS secret key is never shown; leaving it empty keeps the saved one. Delete opens the page in the browser.
