# Common errors

WeManageIt shows a common error as one plain sentence with what to do next. **How to Fix This** opens the matching part of
this page. **Full Error** shows the original text, unchanged, and **Copy** copies it for a search or a bug report. An error
that is not on this page shows its own first line, with the rest under **Full Error**.

You see these summaries in Backups (the Overview, a policy's runs and a repository's last sync), Service Logs (warnings
and errors) and the connection tests of plugins. The API returns them as `explained` beside the original error: a stable `code`, the `summary`, the `fix` and the
`section` of this page.

## Permission Denied

The program reached the file, folder or service, and was refused.

1. Open **Full Error** and find the path or resource it names.
2. For a file or folder, check its owner and mode on the server, and that the agent or container mounts it writable.
3. For storage or an API, check what the key or role may do. A read-only key cannot write a backup.

## Network Unreachable

Nothing answered at the address, or a firewall refused the connection.

1. Check that the server is on and the service is running.
2. Check the address and the port in the connection's settings.
3. Test from the machine that connects: Core for most connections, the server for backups and Compose stacks.
4. Check the firewalls between them.

## Repository Locked

Another operation holds the repository. Backups, integrity checks and clean-ups lock a backup repository while they run, and
Git locks a checkout while it changes it.

1. Look for a running operation on the repository and wait for it to end.
2. If nothing is running, the lock was left by a program that stopped early. The summary says how old the lock is.
3. For a backup repository, run `restic unlock` against it. It removes stale locks only.
4. For a Git checkout, delete the `index.lock` file that the full error names.

## Authentication Failed

The other side answered and refused the sign-in.

1. Check the saved user name, password, key or token. Tokens expire and are often replaced without notice.
2. For SSH, check that the public key is in the account's `authorized_keys`.
3. For a backup repository, the password must be the one it was created with. It cannot be reset.
4. Save the new value, then test the connection.

## Host Name Not Found

DNS has no address for the name.

1. Check the name for typing errors.
2. Look it up on the machine that connects. A container can use other DNS servers than its host.

## Certificate Not Trusted

The server answered with a certificate that is expired, for another name, or signed by an unknown authority.

1. Renew the certificate if it has expired.
2. Connect with a name that the certificate lists.
3. For your own authority, add its certificate to the connection.

## Disk Full

The disk that the operation writes to has no space left, or a quota is used up. Free space or enlarge the disk, then try
again. A backup needs space in the repository and in the server's cache folder.

## Timed Out

The operation started and did not finish in time. Try again when the server is less busy. If it keeps happening, raise the
time limit of the policy, Procedure step or connection.
