# Keeping Vaultwarden beside WeManageIt

WeManageIt is not a password manager and does not replace Vaultwarden. There is no vault for people's passwords, no browser extension, no mobile autofill and no sharing of logins between people. Keep Vaultwarden, or whichever password manager you use.

## What WeManageIt does store

| Kind of secret | Where | Who reads it |
|---|---|---|
| Keys and tokens that automation uses | [Credentials](CREDENTIALS.md) | The step that uses one, only towards the hosts it allows. Nobody is shown the value again |
| Values that Stacks and scripts share | [Shared values](SHARED-CONFIGURATION.md) | The Stacks and scripts that refer to them |
| Passwords of repositories, registries and connections | With each of them | Core, when it connects |

They are encrypted with Core's vault key. They are for machines. A password a person types belongs in a password manager.

## Look after Vaultwarden from here

1. Run it as a [Stack](STACKS.md) and let [image updates](IMAGE-UPDATES.md) tell you about new versions.
2. Back up its data directory with a [backup policy](BACKUP-POLICIES.md) and test the restore. Stop the container during the backup, or use a backup hook that copies its database safely.
3. Watch it with a [monitor](STATUS.md), and its certificate with it.
4. Put WeManageIt's own recovery secrets in it: the vault key's copy and the backup repositories' passwords. Keep a copy outside too, since you need them when neither runs ([Disaster recovery](DISASTER-RECOVERY.md)).
