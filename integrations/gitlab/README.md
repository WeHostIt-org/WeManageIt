# WeManageIt components for GitLab CI

Each component adds one job that uses the `wmi` command from your Core's image. The job signs in with its own OIDC token, which it trades for a key that lasts minutes: no key is stored in GitLab.

## Set up the sign-in

1. In WeManageIt, create a service account with the least role the jobs need, and add your GitLab as a token issuer with a rule for the project, its branches and environments ([CI/CD workload federation](../../docs/PERMISSIONS.md#cicd-workload-federation)). Its audience is Core's address, exactly as in `url`.
2. Let runners pull Core's image, or mirror it to a registry they can read.
3. Include a component:

```yaml
include:
  - component: $CI_SERVER_FQDN/example/wemanageit/deploy@0.2.0
    inputs:
      url: https://wmi.example.com
      image: registry.example.com/wemanageit:1.42.0
      stack: shop
```

Until the components are published in your catalog, copy a file from `templates/` into a project and use `include: project` with `inputs`.

Add `rules` or `environment` by naming the job again in your `.gitlab-ci.yml`:

```yaml
wemanageit-deploy:
  environment: production
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
```

## Inputs of every component

| Input | Default | |
|---|---|---|
| `url` | required | Core's address |
| `image` | required | Your Core's image, of the same release as Core |
| `stage` | `test` or `deploy` | The pipeline stage |
| `job-name` | `wemanageit-` and the component's name | The job's name |
| `minutes` | 15 | Minutes the key lasts, at most 60 and at most what the issuer allows |

Inputs reach the scripts as variables, never as part of a command, so a branch name or title cannot run anything or add an option. Do not put secrets into inputs: use WeManageIt's own [Credentials](../../docs/CREDENTIALS.md) and Shared Configuration.

## Components

### policy-check

Checks Compose files against the [deploy policies](../../docs/DEPLOY-POLICIES.md) that would apply, and fails when one is broken.

| Input | Default | |
|---|---|---|
| `files` | `compose.yaml` | Compose files, separated by commas |
| `name` | | The stack's name, for exceptions that name it |
| `server` | | The server it would run on |
| `policy` | | A policy file in the repository, or one policy's ID |
| `fail-on` | `approve` | `warn`, `approve` or `block` |

### deploy

Deploys a saved stack and waits for the result. Freezes, approvals and policies apply; a refused deploy fails the job with the reason.

| Input | Default | |
|---|---|---|
| `stack` | required | The stack, by name or ID |
| `services` | all | Only these services, separated by commas |

### run

Runs a Flow, an Action or a Procedure and waits for the result.

| Input | Default | |
|---|---|---|
| `kind` | `flow` | `flow`, `action` or `procedure` |
| `name` | required | Its name, `workspace/name` or ID |
| `arguments` | `{}` | Arguments of a Flow or Action, as a JSON object |

### wait

Waits for an execution that was queued earlier, such as a rollout started with `wmi stacks deploy --detach`.

| Input | Default | |
|---|---|---|
| `execution` | required | The execution's ID |

### change

Shows a change under way on the [Change Calendar](../../docs/CHANGE-CALENDAR.md), so others see it before they deploy to the same place. It only warns and holds nothing. It needs an administrator or the **Change management** right. Name at least one stack or server.

| Input | Default | |
|---|---|---|
| `title` | project and branch | What the calendar shows |
| `description` | the pipeline's address | What is changing and where to look |
| `duration` | 30 | Minutes it lasts from now, 1 to 1440 |
| `stacks` | | Stacks it touches, separated by commas |
| `servers` | | Servers it touches, separated by commas |

### restore-test

Restores a snapshot into a temporary folder on a server, reads every file back and removes it. Run it from a pipeline schedule. It needs an administrator.

| Input | Default | |
|---|---|---|
| `repository` | required | The backup repository, by name or ID |
| `snapshot` | `latest` | The snapshot |
| `server` | the one browsing would use | The server whose agent restores it |
| `path` | everything | Only this path of the snapshot |
