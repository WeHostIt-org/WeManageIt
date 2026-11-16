# 20. Sign-in and session hardening

Fixes from the November 2026 security review for authentication and sessions: M-6, M-7, L-1, L-3, L-4 and L-22.

## Directory passwords (M-6)

**What was wrong**
- Linking a directory (LDAP/AD) identity checks a directory password, but it had no rate limit and no failure counter.
- A wrong password answered 403, while the right password for an identity already linked elsewhere answered 409. Any signed-in user could use that difference to guess other people's directory passwords.
- Directory sign-in was limited per address only.

**What changed** (`internal/modules/auth/directory.go`)
- Directory sign-in and linking count failures like local passwords do (see L-1 below), under `directory:<provider>:<name>`.
- Linking is also limited to 10 attempts an hour per account.
- Linking answers the same 403 for a wrong password and for an identity already linked.

## Personal API keys outliving a recovery (M-7)

**What was wrong:** changing or resetting a password, an administrator's second-factor reset, and an administrator's "sign out everywhere" all ended sessions but left personal API keys. A key minted from a stolen session kept working for up to a year.

**What changed:** each of those now deletes the account's personal API keys (`source=''`). Service-account and federated keys are untouched. "Sign out everywhere" reports how many keys it ended (`apiKeys` in the response).

**Deferred:** an email notice when a key is created.

## Lockout of a known name (L-1)

**What was wrong:** five failures for a name, from anywhere, locked password sign-in for it everywhere, even with the right password. About one guess every 15 minutes kept `admin` out indefinitely.

**What changed** (`limits.go`, `auth.go`)
- **Per name and network:** five failures for a name from one address bucket (an IPv4 address, or an IPv6 /64) lock that name from that network, as before.
- **Per name everywhere:** 50 failures in a row across networks lock the name everywhere. Guessing from many networks is still stopped, but one stray guesser no longer locks the owner out.
- An unknown name behaves the same as a known one.

## Current-password checks (L-3)

`/api/me/password` and `/api/me/email` now count wrong current passwords per account, and lock after five (`checkCurrentPassword`). A briefly held session can no longer be used to guess the password.

## Password hashing for requests without sign-in (L-4)

- Registration, accepting an invitation and confirming a reset link first make a cheap check that the link exists, or that registration is open.
- Hashing then runs through a small pool (half the CPUs, at least two). A request that waits more than 5 seconds for it gets 503.

## Cookies without Secure (L-22)

With `TLS=off` and `SECURE_COOKIES` unset, Core now logs a warning at startup, because cookies are then sent without `Secure` or the `__Host-` prefix. Behind an HTTPS reverse proxy, set `SECURE_COOKIES=true`; on plain HTTP, set `SECURE_COOKIES=false` to silence it. The default is unchanged, so plain-HTTP installs keep working.

## Not changed

**L-2 (email verification):** verifying addresses before use needs a confirmation-link flow, and it is left for a separate change.

## Tests

- `TestSignInLimitsBehindProxyAndPerAccount` (updated for per-network locks)
- `TestPasswordChangeRevokesKeysAndCurrentPasswordLocks`
