# Authentication and enterprise sign-in

Implemented scope: local accounts, GitHub OAuth, Google and generic OIDC, LDAP/Active Directory over verified LDAPS, scheduled directory synchronization, linked identities, TOTP, WebAuthn second factors, recovery codes, API keys, registration and administrator approval. These features have no licensing gate. Role mappings from provider groups, per-user access explanations and session management are also implemented. SAML, SCIM, NTLM, workspace-scoped mappings and passwordless first-factor passkeys are not.

## Deployment and initial configuration

1. Complete first-administrator setup using the server setup token. Keep a local administrator account available for provider outages.
2. Serve the workspace through HTTPS and set `SECURE_COOKIES=true` in the server environment. Preserve the original Host and Origin through your proxy. Back up PostgreSQL and the existing vault master key together.
3. In **Security → Authentication & SSO**, save the exact public origin, for example `https://manage.example.org`. Paths, query strings and IP addresses are not accepted. HTTP `localhost` is permitted for development only. Passkeys are bound to this hostname; changing it requires reenrollment.
4. Registration defaults to off, and administrator approval defaults to on. New self-registered or directory-provisioned accounts are viewers. Approve pending accounts in Security. Existing administrator-created accounts retain their roles.

Sensitive security changes require a browser sign-in within five minutes. If the window expires, sign out and sign in again, including the second factor. Disabling an account revokes its sessions and API keys. The last active administrator is protected from disablement.

## OAuth and OIDC

Add a provider using the GitHub, Google, generic OIDC, Keycloak, Authentik, Microsoft Entra or Okta template. Templates fill defaults; your tenant/realm, client ID and client secret still need configuration. Save the provider, copy its displayed callback URL into the provider's client registration, then enable it. The callback is exactly `PUBLIC_ORIGIN/auth/callback/PROVIDER_ID` (outside `/api`). Register a confidential web application with authorization-code support and PKCE S256; configure the issuer's exact discovery URL origin/path for generic OIDC. Google uses `https://accounts.google.com`; GitHub uses its built-in OAuth endpoints.

Self-hosted OIDC supports a custom CA certificate. TLS verification remains enabled. Client secrets and CA material are encrypted and never returned by provider listing. Existing secrets can be retained when editing. Provider kind, issuer, client ID and directory identity attribute cannot be changed in place; create another provider when changing identity namespaces.

OAuth state is bound to the initiating browser, expires after five minutes and is consumed once. OIDC checks signature, issuer, audience, expiration and nonce. PKCE binds authorization codes to the initiating request. Provider access tokens are not retained.

Behind a reverse proxy such as [Pangolin](PANGOLIN.md#running-wemanageit-behind-pangolin), the callback is always built from the configured public origin, never from `Host` or `X-Forwarded-Host`, so set the public origin to the address people use. WeManageIt never treats proxy identity headers (`Remote-User`, `Remote-Role`, `X-Forwarded-User` and the like) as authentication. A shared identity provider can sign people in to both Pangolin and WeManageIt, but WeManageIt still checks its own roles.

To connect another login method to an existing account, sign in and use **Linked login methods**. Matching email addresses or usernames never merge accounts automatically. Unknown OAuth/OIDC identities can create accounts only when registration is enabled, with the configured approval policy. Unlinking the last working primary login is rejected.

## LDAP and Active Directory

Configure an `ldaps://` server address, trusted CA if private, read-only search bind DN/password, base DN, user filter and attributes. LDAP defaults use `uid` and `entryUUID`; AD defaults use `sAMAccountName` and binary `objectGUID`. Use an immutable unique identity attribute. Search usernames are escaped before filtering, exactly one entry must match, and the supplied password is verified by binding as that entry. End-user passwords are never stored.

Enable **provision users** separately from public registration. Provisioned accounts follow the approval policy and start as viewers. Existing local accounts can explicitly link a directory login in Security and retain their role. Directory groups can grant roles through [role mappings](#role-mappings).

Manual synchronization is available on the provider. Scheduled synchronization accepts 15–1440 minutes; zero disables scheduling. The server checks schedules once per minute. The application currently supports one Core instance. A complete paged snapshot is limited to 5,000 entries. Referral responses, incomplete searches, malformed identities or transport failures abort the snapshot before account changes.

Synchronization provisions new identities, updates directory metadata, and disables directory-managed accounts that disappear from the configured search or have AD's disabled-account flag. It revokes their sessions, keys and pending sign-ins. A returning directory entry does **not** automatically re-enable a disabled account; an administrator must enable it. Explicitly linked local accounts retain local access when outside the synchronization filter. A snapshot that would remove the last active administrator is rejected. Review last-sync time and errors in the provider panel.

Only verified LDAPS is supported; cleartext LDAP, StartTLS and NTLM are not available. Narrow the filter deliberately: removing a managed user from the filter disables that account on the next successful synchronization.

## Role mappings

**Identity & access → Role mappings** grants instance roles (viewer, operator, administrator) to members of a provider's groups.

1. In the provider's settings, set where its groups come from. For OIDC and Google, this is the **groups claim** in the ID token (often `groups`). For LDAP and Active Directory, it is the **group attribute** (often `memberOf`). GitHub sign-in reports no groups.
2. Add rules. A rule names a group by the **exact value the provider reports**: a group ID, or a DN for directories. Matching is exact and case-sensitive. Prefer stable IDs over display names, which can be renamed or reused. A group *named* "Administrators" grants nothing unless a rule names it.
3. A rule that grants **administrator** needs explicit confirmation, both in the page and in the API (`allowAdmin`).

How rules apply:

- **When:** at each sign-in through the provider, and at each directory synchronization. **Test and apply** runs the saved rules now, against the groups each user last reported.
- **Highest wins:** when several rules match, the highest role applies.
- **Ownership:** each account records where its role came from: *manual* (set by an administrator), *default* (new accounts start as viewers) or *a provider's role mappings*. A mapping raises a role only above what the account has. It changes or removes only a role it granted itself, and never lowers a manual role. When no rule matches any more, a mapped role falls back to viewer.
- **Safety:** mappings never remove the last active administrator. Pending accounts stay pending: provisioning does not approve anyone.
- **Test before you apply:** enter the groups a user would report to see which rules match. The same panel lists the users whose role would change, and why. Users who have not signed in since groups were configured have no recorded groups; they are evaluated at their next sign-in.

Every applied change is audited with its reason. Rules can be removed at any time; the roles they granted are removed at the next sign-in, synchronization or apply.

## Why someone has access

**Identity & access → Users** opens a person's access:

- their role and where it comes from, in words;
- linked sign-in identities, with the groups each last reported and the rules they match;
- automation workspace memberships, direct or through a group;
- sessions, API keys (without secrets) and second factors;
- the API operations their role cannot call.

Changing the role there makes it **manual**, so role mappings never lower it. The person's API keys are lowered to the new role if they were higher. **Sign out everywhere** ends all their browser sessions except yours; it does not remove their API keys.

## Sessions

**Security → Signed-in sessions** lists the browsers signed in to your account: when each signed in and how, when it was last active (updated at most once a minute), its browser and its address. **Sign out** ends any session except the current one. Sessions still last 12 hours.

## Second factors and recovery

In Security, enroll an authenticator by entering the displayed secret into an authenticator app and confirming its six-digit code. TOTP uses 30-second steps and rejects reused codes. Passkeys require a compatible browser and authenticator with user verification (PIN/biometric/security key). They are a second step after password, directory or federated sign-in.

Save the eight one-time recovery codes outside the workspace. Each replaces a second factor after successful primary authentication. Enrolling a factor or replacing codes invalidates the previous recovery-code set. A failed second-factor attempt consumes the challenge: restart sign-in. Password changes revoke all sessions; factor changes invalidate other sessions and pending sign-ins.

### Setting up an authenticator

**Account & security → Set up authenticator** shows a **QR code** to scan with an authenticator app, drawn in the browser from the setup address (the secret never leaves the page), along with the setup key to type in and a link that opens an authenticator on the same device. Enter the app's current code to finish. Setting up needs a sign-in within the last five minutes.

### Resetting someone's second factors

When someone loses their authenticator and recovery codes, an administrator who signed in within five minutes opens **Settings → People** (people with second factors show **MFA**) and chooses **Reset second factors**, with a reason such as how they confirmed who asked. This removes the person's authenticator, passkeys and recovery codes, signs them out of every session and cancels pending sign-ins; they sign in with their password alone and set up again. The reset and its reason are recorded in Activity. Administrators change their own factors under Account & security, not here; `wmi admin reset-password <user> --remove-mfa` remains for when no administrator can sign in.

## Display names

Everyone can choose a **display name** under **Account & security → Profile**, shown in the account menu and to administrators in Settings → People. It never changes the **username**, which stays the login identity for passwords, API keys, the audit log and linked identity providers. Up to 80 characters on one line; empty shows the username. Accounts managed by LDAP or Active Directory show the name from the directory and cannot change it here. Changes are recorded in Activity.

## Password reset by email

People with a local account reset a forgotten password themselves (**Forgot your password?** on the sign-in page) once three things are set:

1. **Settings → Mail server** (administrators): SMTP host, port, security (STARTTLS, TLS, or none for a local relay), optional username and password (write-only), and the sender. **Send test message** checks it.
2. The **public address** under Authentication settings: reset links point there, never at the address a request came from.
3. The person's **email address**: under **Account & security → Email** (with their current password, after signing in within five minutes), or set by an administrator in **Settings → People**. Each address belongs to one account.

A request names a username or email address. The answer is always the same, so it does not reveal which accounts exist. When it matches an active account with a local password and an email address (not one managed by LDAP or Active Directory, nor one that signs in only through an identity provider), WeManageIt emails a link with a random single-use token, stored only as a hash. The link works **once, for 30 minutes**; asking again, using it, or changing the account's email voids earlier links. Requests are limited to five per 15 minutes from one address and three links per hour per account; confirmations to ten per 15 minutes from one address.

Setting the new password signs out **every session** of the account and cancels pending sign-ins; second factors stay, so the next sign-in still asks for one. Requests and resets are recorded in Activity. Administrators can still set a password from the command line (`wmi admin reset-password <user>`, see [CLI](CLI.md)), for accounts without email or when mail is down.

## API keys

Create a named key in Security with an expiry of 1–365 days and a role no higher than your own. Copy it once; only its hash is stored. Requests use `Authorization: Bearer wmi_...`. Mutating requests also require `X-WMI-Request: 1` and JSON content type. Effective permission is capped by both the key and account roles. Revocation and account disablement prevent subsequent requests.

API keys cannot manage authentication, users or account-security routes. Use a recent browser session for those operations. A supplied invalid Authorization header does not fall back to a browser cookie.

## Verification and deployment acceptance

Automated tests cover PostgreSQL account/session behavior, approval/disablement, TOTP replay and recovery, API-key scope/revocation, stale primary proofs after password changes, OIDC state/nonce/audience/expiry/PKCE and explicit linking, verified LDAPS binds/filter escaping and synchronization ownership. Browser tests use a virtual WebAuthn authenticator and exercise enrollment, second-factor login, recovery and administration at desktop/mobile widths.

Before production acceptance, test each configured real provider, a real AD/LDAP directory, scheduled sync and disabled/removed accounts, actual hardware/platform passkeys, proxy HTTPS/cookies, provider outages, and backup restoration. Fixture tests do not establish interoperability with every identity provider.
