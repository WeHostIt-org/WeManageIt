# Secret

Gives the reference that names a secret in Shared Configuration, or asks for its rotation. No Flow gets a value from this step.

| Setting | What it does |
| --- | --- |
| Operation | **Reference** answers `name` and `reference`, such as `$var:APP_DB_PASSWORD`. Write the reference where a later step expects a value. **Rotate** asks for a rotation. |
| Secret | The secret's name in Shared Configuration. |
| Reason | For Rotate. It is written to the audit log. |

## Rotate

The secret needs a rotation policy that is turned on. The policy decides what happens:

- A policy that waits for approval, which is the default, makes the rotation wait. An administrator other than the person the Flow runs as approves it under Approvals.
- A policy set to automatic starts it at once, unless the settings ask for a second administrator.

The answer has `runId`, `name` and `state` (`awaiting_approval` or `running`). The step does not wait for the rotation to finish.

## Rights

Reference needs the person the Flow runs as to be an administrator, or to have the Use, Bind or Manage right over the secret. Rotate needs an administrator or the Manage right.

See also [Secrets](../SECRETS.md#rotate-a-secret).
