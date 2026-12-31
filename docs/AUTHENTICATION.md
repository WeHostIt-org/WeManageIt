# Authentication and enterprise sign-in

Sign-in supports local accounts, GitHub OAuth, Google and generic OIDC, LDAP/Active Directory over verified LDAPS, scheduled directory synchronization, linked identities, TOTP, WebAuthn second factors, recovery codes, API keys, registration and administrator approval. These features have no licensing gate. Provider policy (ordering, email-domain routing, tenants, provisioning, SSO enforcement), provider testing, health and credential rotation, provider migration, invitations, role mappings to instance and workspace roles, per-user access explanations, the access inspector and session management are also implemented. Session assurance, factor policies, step-up, passwordless passkeys, provider logout, temporary elevation, emergency access and security alerts are implemented too, as are SAML 2.0, SCIM provisioning, service accounts and trusted token issuers ([Permissions](PERMISSIONS.md#service-accounts)). NTLM, cleartext LDAP and StartTLS are not.

## Deployment and initial configuration

1. Complete first-administrator setup using the server setup token. Keep a local administrator account available for provider outages.
2. Serve the workspace through HTTPS and set `SECURE_COOKIES=true` in the server environment. Preserve the original Host and Origin through your proxy. Back up PostgreSQL and the existing vault master key together.
3. In **Security & Access → Identity & Access → Providers → Sign-In Settings**, save the exact public origin, for example `https://manage.example.org`. Paths, query strings and IP addresses are not accepted. HTTP `localhost` is permitted for development only. Passkeys are bound to this hostname; changing it requires reenrollment.
4. [Sign-up](#sign-up) defaults to _through identity providers only_ (and no provider allows it until you turn it on), and administrator approval defaults to on. New self-registered or directory-provisioned accounts are viewers. Approve or decline them under **Identity & Access → Users → Waiting for Approval**. Existing administrator-created accounts retain their roles.

Sensitive security changes need a browser sign-in within five minutes, or an in-app confirmation (see [step-up](#factor-policy-and-step-up)). Disabling an account revokes its sessions and API keys. The last active administrator is protected from disablement.

## OAuth and OIDC

Add a provider using the GitHub, Google, generic OIDC, Keycloak, Authentik, Microsoft Entra or Okta template. Templates fill defaults; your tenant/realm, client ID and client secret still need configuration. Save the provider, copy its displayed callback URL into the provider's client registration, then enable it. The callback is exactly `PUBLIC_ORIGIN/auth/callback/PROVIDER_ID` (outside `/api`). Register a confidential web application with authorization-code support and PKCE S256; configure the issuer's exact discovery URL origin/path for generic OIDC. Google uses `https://accounts.google.com`; GitHub uses its built-in OAuth endpoints.

Self-hosted OIDC supports a custom CA certificate. TLS verification remains enabled. Client secrets and CA material are encrypted and never returned by provider listing. Existing secrets can be retained when editing. Provider kind, issuer, client ID and directory identity attribute cannot be changed in place; create another provider when changing identity namespaces.

OAuth state is bound to the initiating browser, expires after five minutes and is consumed once. OIDC checks signature, issuer, audience, expiration and nonce. PKCE binds authorization codes to the initiating request. Provider access tokens are not retained.

Behind a reverse proxy such as [Pangolin](PANGOLIN.md#running-wemanageit-behind-pangolin), the callback is always built from the configured public origin, never from `Host` or `X-Forwarded-Host`, so set the public origin to the address people use. WeManageIt never treats proxy identity headers (`Remote-User`, `Remote-Role`, `X-Forwarded-User` and the like) as authentication. A shared identity provider can sign people in to both Pangolin and WeManageIt, but WeManageIt still checks its own roles. List the proxy under **Trusted proxies** in sign-in settings (or set `TRUSTED_PROXIES`, such as `private,cloudflare`) so sign-in limits and the audit trail see each client, not the proxy; see [Security 5](security/05-auth-limits.md).

To connect another login method to an existing account, sign in and use **Linked Login Methods** under **Settings → Your Account → Sign-In and Security**; it offers **Link** only for providers the account has not linked yet, since each provider links once. Matching email addresses or usernames never merge accounts automatically.

After the provider, linking returns to **Settings → Your Account → Sign-In and Security** and says what happened: linked; already linked to this account; linked to another account; this account already has a different sign-in at that provider (unlink it first); the session ended or the attempt took too long; the provider's settings changed or it was turned off meanwhile; the tenant is not allowed; or the provider did not complete the sign-in. Refusals are recorded in the provider's health and the audit log (`auth.sso`). The address only carries a code and the provider's ID, and is cleaned up once shown.

Linking always asks the provider to show its login (`prompt=login` and `max_age=0` for OIDC, `ForceAuthn` for SAML; GitHub offers an account choice), so a browser still signed in to the provider as someone else does not link that person's account. The link is tied to the session that started it by the session's ID, so it still completes when the session token is rotated during the round trip (for example because the account's access changed).

**A sign-in linked to another account** most often means the provider signed in someone else: the page says "This Acme SSO account is already linked to another WeManageIt user (<username>). Sign out of Acme SSO and sign in as yourself, then link again." Only when that other account is also yours does moving make sense. It is offered only if the account is empty (no password, no other sign-in, no second factors, no API keys, not an administrator, not managed by a directory or SCIM, owning nothing and in no workspace) **and** the provider confirmed a login during this link (its `auth_time`, or SAML's AuthnInstant, is after the link started). **Move the sign-in here** then moves it to your account in one confirmed step: that account's sessions end, provider-given grants are withdrawn, and with **Retire** (on by default) it is disabled with its history kept. It needs a sign-in within the last five minutes and stays offered for 15 minutes. Accounts with their own data or a password are never merged: sign in as that account to unlink it, or ask an administrator. Administrators can do the same move with `POST /api/authentication/identities/move`, from an empty automatic account only. Moves are audited as `auth.identity.move`, and the account that gains the sign-in is notified.

**A sign-in held by a deleted, offboarded or disabled account** (for example a duplicate created at your first SSO sign-in that an administrator then deleted) ends with its own message: the sign-in belongs to that account, which was deleted, offboarded or is disabled, and an administrator can release it under **Identity & Access → Users → (that account) → Linked Sign-Ins** (see [Releasing a linked sign-in](#releasing-a-linked-sign-in)); then link it again. Administrators get a button that opens that account. If a sign-in through this provider created the deleted account, it holds nothing else and the provider confirmed a fresh login, **Move this sign-in to my account** is offered instead, with the same rules and step-up as above; the deleted account stays deleted. A deleted account that had its own password is never emptied this way, because deleting clears the password: only an administrator's release frees it. Accounts are known to have been created at a sign-in from this version on; older deleted accounts need a release.

The provider's return is a cross-site navigation, so it carries only the SameSite=Lax state cookie; the Strict session cookie is not sent with it and is not needed, because the sign-in flow records which session started the link. The page that loads afterwards sends the session cookie with its own requests, so you stay signed in. Unknown OAuth/OIDC identities can create accounts only when [sign-up](#sign-up) through that provider is allowed, or with an invitation, under the configured approval policy. Unlinking the last working primary login is rejected.

## SAML 2.0

SAML identity providers (Shibboleth, ADFS, Entra ID, Okta, Keycloak and others) are added like other providers, with the **SAML 2.0** template. Set the public address first: the service provider's identity is made from it.

1. Give the identity provider's **metadata**: its URL (fetched again every day, and on **Refresh metadata**) or the XML. The identity provider entity ID comes from it.
2. Save, then give the identity provider WeManageIt's **service provider metadata**, `https://<public address>/auth/saml/<id>/metadata`: its entity ID, its assertion consumer service `…/auth/saml/<id>/acs` (HTTP-POST) and its signing certificate. WeManageIt makes its own key and certificate for each provider (valid five years); assertions encrypted to it are decrypted.
3. Optionally name the **groups attribute** for role mappings, and a **subject attribute** to use as the stable subject instead of the NameID (prefer a persistent NameID or an immutable ID attribute; never an email address).

Validation uses the maintained crewjam/saml library: the response or assertion must be signed by a certificate in the metadata; the issuer, audience (the service provider entity ID), destination (the ACS), InResponseTo (a request this browser started), NotBefore/NotOnOrAfter and subject confirmation are checked. Beyond that:

- **Replay**: each assertion ID is accepted once, remembered until its NotOnOrAfter.
- **IdP-initiated sign-in is off**: a response must answer a request WeManageIt sent.
- **Browser binding**: the identity provider posts across sites, which carries no SameSite cookies, so the ACS validates and holds the result for five minutes and redirects to a same-site finish step that checks the sign-in cookie of the browser that started it.
- **Certificate rotation**: the identity provider publishes its new signing certificate in its metadata beside the old one, WeManageIt picks it up on the next daily fetch (or **Refresh metadata**), and the provider page warns 30 days before a signing certificate expires.

After validation, a SAML sign-in is like any other provider sign-in: tenant restrictions (from an attribute), invitations and provisioning, [SCIM](#scim-provisioning) linking, [role mappings](#role-mappings) with claim conditions on attributes, SSO enforcement, and [assurance](#factor-policy-and-step-up): the AuthnContextClassRef is treated as `acr` and AuthnInstant as `auth_time`, trusted only as the provider's trust policy says. Attributes are available under their names and friendly names. **Test sign-in** works the same way.

## LDAP and Active Directory

Configure an `ldaps://` server address, trusted CA if private, read-only search bind DN/password, base DN, user filter and attributes. LDAP defaults use `uid` and `entryUUID`; AD defaults use `sAMAccountName` and binary `objectGUID`. Use an immutable unique identity attribute. Search usernames are escaped before filtering, exactly one entry must match, and the supplied password is verified by binding as that entry. End-user passwords are never stored.

Enable **provision users** separately from public registration. Provisioned accounts follow the approval policy and start as viewers. Existing local accounts can explicitly link a directory login in Security and retain their role. Directory groups can grant roles through [role mappings](#role-mappings).

Manual synchronization is available on the provider. Scheduled synchronization accepts 15–1440 minutes; zero disables scheduling. The active Core checks schedules once per minute; with [Core replicas](HIGH-AVAILABILITY.md), standbys do not run it. A complete paged snapshot is limited to 5,000 entries. Referral responses, incomplete searches, malformed identities or transport failures abort the snapshot before account changes.

Synchronization provisions new identities, updates directory metadata, and disables directory-managed accounts that disappear from the configured search or have AD's disabled-account flag. It revokes their sessions, keys and pending sign-ins. A returning directory entry does **not** automatically re-enable a disabled account; an administrator must enable it. Explicitly linked local accounts retain local access when outside the synchronization filter. A snapshot that would remove the last active administrator is rejected. Review last-sync time and errors in the provider panel.

Only verified LDAPS is supported; cleartext LDAP, StartTLS and NTLM are not available. Narrow the filter deliberately: removing a managed user from the filter disables that account on the next successful synchronization.

## Provider policy

Each provider has a page under **Identity & Access → Providers**, with **Health & Diagnostics**, **Connection**, **Who Can Use WeManageIt**, **Sign-In Policy**, **Credentials** and **Migration**. Its **Connection** tab holds the issuer, client and directory search settings. **Add Identity Provider** starts from a template (OpenID Connect, Microsoft Entra ID, Google, Keycloak, Authentik, Okta, GitHub, SAML 2.0, LDAP or Active Directory).

**Sign-In Button.** An icon, a sort order and an optional default provider, which is offered first. Several providers of the same type (two Entra ID tenants, two Keycloak realms) sit side by side; each keeps its own identity namespace, so the same subject at two providers is two identities. **Email domains** route people who type their work address on the sign-in page to the right provider. Routing only suggests a provider; it is never evidence of who someone is, and a domain can be routed to one enabled provider only.

**Who It Admits.**

- **New accounts:** **Allow self-signup through this provider** (on first sign-in, just-in-time), or without it _only with an invitation_ or _never_ (existing accounts only). The instance's [sign-up mode](#sign-up) must also allow sign-up through providers; the page says what applies now, such as "People need an invitation: the instance does not allow sign-up through providers". Directories keep their own provisioning setting.
- **Approval:** follow the global setting, always wait, or activate immediately. Accounts from an invitation are active.
- **Tenants:** for OIDC and Google, name the claim that carries the tenant or organization (`tid` for Entra ID, `hd` for Google Workspace) and list the allowed values. Other tenants are refused before any account is created.

New accounts start as viewers, or with their invitation's access; role mappings may then grant more.

**Account Names.** A new account's username comes from the provider's claims: the **username claim** if you set one, then `preferred_username`, the email address (its local part, such as `kyle`, or the whole address when the local part is shorter than three characters), `name` and `nickname`. SAML providers also try the usual attributes (`uid` after `preferred_username`, `mail` after `email`, and `displayName` and `cn` after `name`). GitHub uses the login; LDAP and Active Directory use their username attribute. Names are fitted to the username rules (3–64 characters, control characters removed, whitespace collapsed). A name another account already holds, compared without regard to case, gets the first free suffix: `kyle`, then `kyle-2`, `kyle-3`. Only when no claim gives a usable name is the account called `<type>-` followed by 16 characters, as all accounts were before.

The **email claim** (default `email`, and `mail` for SAML) fills the account's email, unless the provider marks it unverified (`email_verified` is `false`) or another account already uses the address. An invitation's address takes precedence. The display name comes from `name`, or `given_name` and `family_name`, or SAML's `displayName`, `cn`, or `givenName` and `sn`. None of this links accounts: a matching username or email never adopts or merges an existing account. Identities are linked only by the exact subject (or a [SCIM](#scim-provisioning) identity claim).

**Update display name and email at each sign-in** (off by default) refreshes both from the claims whenever someone signs in. Usernames never change at sign-in. Addresses another account uses, unverified addresses, and accounts a directory or SCIM connector manages are left alone. Changes are recorded in Activity as `user.profile.sync`, and a changed address voids pending password-reset links.

**Rename From Last Sign-In** renames accounts that still carry the generated `<type>-…` name, using the claims each one reported at its last sign-in (stored sealed). **Preview renames** lists the new names, with suffixes where taken, and the accounts that cannot be renamed yet (no claims recorded, or no usable claim). **Rename** applies the whole list in one transaction and also fills an empty email or display name. Each rename is recorded in Activity as `user.rename` with the old and new names. Only names that are exactly the generated name for that account are changed; usernames set by hand, by SCIM or by a directory are never touched. API keys, sessions and linked identities belong to the account, not its name, so they keep working; earlier audit entries keep the old name.

**Change Username** on an account's page (**Identity & Access → Users → (the account) → Account**) gives any account another username. It suggests the name without its number, such as `kyle` for `kyle-2`. When a deleted account still holds that name, which is usual after an account was recreated, the deleted account gives it up and becomes `kyle-deleted`; a name any other account holds is refused. The person signs in with the new username, and also uses it for SFTP, WebDAV and other protocol sign-ins. Their sessions, access, linked sign-ins and API keys stay, and open terminals end. What they own, saved, run or approved follows the new name, so their automations keep working, while Activity keeps the old name for what already happened and records the change as `user.rename`. Accounts a SCIM connector manages are renamed at the identity provider. Changing an administrator's username needs a super administrator. If a Teleport connection matches people by username, change the name in Teleport too.

**Guests.** With **Guests** on (not for directories), new sign-ins become guest accounts that use only the apps admitting this provider's guests; see [Apps: Guests](APPS.md#guests).

**Share Users.** With the policy flag `shareUsers` (`PUT /api/authentication/providers/{id}` with `policy.shareUsers: true`; not with Guests), new sign-ins become [Share Users](FILE-SHARING.md#share-users): accounts that reach only the file shares granted to them, on the File Share page. A directory with it provisions Share Users when they sign in themselves, never by sync.

**Required For.** People who hold the listed roles, or belong to the listed automation workspaces, must sign in with this provider. Their password and any other linked provider are refused, so a weaker login method cannot bypass the policy. **Emergency accounts** are exempt. Saving a policy that requires the provider for administrators is refused unless an active administrator is linked to it or marked as an emergency account, so a policy cannot lock everyone out.

**What Mappings May Grant.** A **ceiling** caps every rule of the provider (rules above it are refused, and a lowered ceiling caps existing ones). **Refuse sign-in when no rule grants access** makes the provider no-access by default. **Group evidence stays valid** for a number of hours (default 168, at most 2,160); see [Freshness](#freshness). **Credential expiry** records when the client secret or bind password expires, when the provider tells you; a warning appears 30 days before.

## Sign-up

Who may create an account without an invitation is decided in two places, and both must agree:

1. **Sign-In Settings → Who can create an account without an invitation** (instance-wide): _through identity providers only_, _direct sign-up only_ (the sign-in page's form with a password), _both_, or _invitations only_.
2. Each provider's **Allow self-signup through this provider** (Sign-In Policy → Who It Admits). For example, with _through identity providers only_, Authentik with self-signup on and Keycloak with it off: Authentik users can sign up at their first sign-in; Keycloak users need an invitation.

Sign-In Settings list the effective result for every provider. The sign-in page shows only paths that are allowed: **Create an account** appears only with direct sign-up, and providers that admit new people are named ("New here? Continue with Authentik to create your account"; on the sign-up form, **Sign up with Authentik**).

- **Invitations** work in every mode, except at providers set to _never_.
- **People who already have an account** sign in as before in every mode; sign-up modes only decide who may create one.
- **Directories** provision through their own setting, and **guests** providers admit guests of apps; neither counts as sign-up.
- **Approval** (instance-wide, or per provider) applies to every new account, whichever path created it.

Before sign-up modes there was one **registration** switch that opened both the form and every provider left on _follow the registration setting_. Upgrading keeps each instance behaving exactly as before: registration on becomes _both_, off becomes _through identity providers only_ (providers set to first sign-in kept admitting people), and providers that followed the switch become _on first sign-in_ (registration was on) or _only with an invitation_ (it was off). The API keeps `registration` as direct sign-up: saving it without `signupMode` turns direct sign-up on or off and leaves sign-up through providers as it is. A provider saved through the API with an empty provisioning value still follows direct sign-up.

## Testing, health and credential rotation

**Check connection** runs discovery and checks the endpoints, the callback address, client credentials or the directory bind, and the CA certificate's expiry, without signing anyone in. **Test sign-in** works before the provider is enabled. For OIDC, Google and GitHub it opens the provider; for directories it asks for a username and password. The result, under **Last Test**, shows the subject and claims **redacted** (identifiers that mappings use are shown; personal values such as names and emails are masked), the groups, whether the group list was complete, the tenant, what the role mappings would grant, and the username and email a new account would get, with the claims they come from and whether the name is taken (so a suffix would be added). A test never creates an account or a session.

Each provider records its last successful and last failed sign-in with the reason. **Needs Attention** lists credential and certificate expiry, a provider enabled without a successful test or sign-in, the latest failure and directory sync errors.

**Credentials** rotates secrets without an outage:

1. **Stage** a new client secret or bind password, and optionally a new CA certificate. The live credentials stay in use.
2. **Test** a sign-in with the staged credentials.
3. **Promote** them. Promotion is refused until a test with the staged credentials has passed since they were staged. The previous credentials are kept, so **Restore previous** undoes it. Promotion and restore end sign-ins in progress.

## Provider migration

**Migration** moves people from one provider to another, for example to a new tenant. List each person with the **exact subject** the new provider reports for them: emails and names are never matched, and the old provider's subjects are never reinterpreted. **Preview** reports conflicts: someone not linked to the source, a subject or person already linked at the target, or a duplicate. **Migrate** is all or nothing. It adds the new identities (the old ones stay until removed) and can move the roles and workspace grants the old provider gave. Every migration can be **rolled back**, which removes the identities it added and returns role ownership.

## SCIM provisioning

Identity providers such as Microsoft Entra ID and Okta create, update, deactivate and group accounts through SCIM 2.0 (RFC 7643, 7644). Under **Identity & Access → Provisioning**, make a connector and give the provider:

- the **tenant URL** `https://<your WeManageIt>/scim/v2`;
- the connector's **secret token** (`wmis_…`, shown once; **New token** replaces it at once).

Each connector has its own token and sees only the accounts and groups it created:

- **Users**: `userName` (3–64 characters), `externalId`, `displayName`, `name` and a primary email are kept; extension attributes such as the enterprise user's department are accepted and ignored. Creating a user whose `userName` already exists here, or whose `externalId` the connector already used, answers 409: SCIM never adopts an existing account by name or email. New accounts are viewers; roles come from groups and role mappings.
- **Filters and paging**: `attribute eq "value"` on `userName`, `externalId`, `id`, `emails.value` and `displayName` (users) or `displayName`, `externalId` and `id` (groups); `startIndex` and `count` (up to 200). Groups honour `excludedAttributes=members`.
- **PUT and PATCH** apply in one transaction: an operation WeManageIt cannot apply rejects the whole request and changes nothing. PATCH accepts case-insensitive `op` values and booleans sent as strings, as Entra ID sends them.
- **Deactivation and deletion** go through the same steps as an administrator ([offboarding](#offboarding)): the connector's **Suspend** setting suspends the account and ends its sessions (reactivating lifts only a suspension SCIM made, never one an administrator made), and **Offboard** runs the full offboarding (sessions, keys, grants, memberships, queued work), after which SCIM can never reactivate the account. Deleting also stops the connector managing it; the account and its history stay. The last active administrator is never deprovisioned.
- **Groups** become [instance groups](PERMISSIONS.md#groups) (source `scim:<connector>`). Members must be accounts the connector provisioned. The connector adds and removes only the memberships it owns; people added by hand or by role mappings stay through any PUT or PATCH. An administrator can give a SCIM group a role, permissions and role templates; its name stays with the provider. Deleting a group in the provider removes it with its permissions.
- **Signing in**: set the connector's sign-in provider and **identity claim**, the claim that carries the SCIM `externalId` (for Entra ID, `oid`). At an account's first sign-in through that provider, the account is linked by that exact value; without an identity claim nothing is linked automatically, and nothing is ever matched by name or email.
- **Compare** lists the accounts by status, and drift: accounts suspended or reactivated here against what the provider last sent, and members added to its groups outside SCIM.
- `ServiceProviderConfig`, `ResourceTypes` and `Schemas` describe what is supported; bulk operations, sorting, ETags and password changes are not.

Every SCIM change is audited with the actor `scim:<connector>`; refused tokens are recorded as failed authentication.

## Invitations

**Identity & Access → Invitations** invites one person with access chosen in advance: viewer or operator (administrator is never granted by invitation), roles in automation workspaces, and optionally an **account expiry** some days after acceptance, for contractors. An invitation is valid for 1–30 days. The link (`PUBLIC_ORIGIN/?invite=…`) is shown once; only its hash is stored. An invitation bound to a provider is accepted by signing in with that provider, which proves the identity, and works even when the provider is invitation-only. An unbound invitation can also be accepted by choosing a local username and password. Invitations can be revoked; each is used once.

Expired accounts cannot sign in or use API keys. Within a minute they are disabled, and their sessions and keys are removed; an administrator can enable them again.

## Account lifecycle

An account is **pending** (waiting for approval), **active**, **suspended**, **disabled** or **deleted**:

- **Suspend** is a reversible hold, such as for leave: sessions, pending sign-ins and live terminals end, and the account cannot sign in or use its API keys, but its role, memberships and keys stay for when it is reactivated.
- **Disable** also removes its API keys.
- AI keys and OAuth clients ([MCP](MCP.md)) stop working while an account is suspended, disabled or expired, and are revoked when it is deleted. They reach only `/api/mcp`, and making one or approving one needs a recent sign-in.
- **Delete** leaves a tombstone. Personal data, credentials, sessions and memberships go, but the username, linked sign-ins and history stay, so the same provider subject can never sign in to a fresh account. An administrator can give the username to another account with [Change Username](#provider-policy). An account that still owns automation or configuration is offboarded first, so its work is handed over. An administrator can release a deleted account's sign-in on purpose, so it can be linked to the person's other account.

Every change can carry a reason, kept with the account and in Activity. **Identity & Access → Users** lists accounts with their state, last activity (updated at most once a minute, from browser sessions and API keys), expiry and owner, and filters by state.

**Owners.** Each account can have an **owner**: the person accountable for it, such as a manager or the contact for a contractor. Owners can open the access explanation of the accounts they own, read-only, and review them. They change nothing else; only administrators do. The account's page also shows its history: the latest audit events about it or by it.

**Lifecycle** lists the accounts that need a decision: dormant ones (not seen for 30–365 days), accounts expiring within 14 days, accounts waiting for approval, suspended ones, and non-administrator accounts nobody is accountable for.

### Releasing a linked sign-in

A deleted, offboarded or disabled account keeps its linked sign-ins, so they never create or reach an account by themselves. When the person needs that sign-in on another account, open the account under **Identity & Access → Users** (deleted accounts are listed too, or follow the button the person's refused link shows administrators) and choose **Release Linked Sign-In** under **Linked Sign-Ins**. The page shows each sign-in's **subject**, the provider's ID for the person. Releasing:

- needs an administrator (a super administrator for another administrator's account), a sign-in or step-up within the last five minutes, a reason, and the provider's name and the subject typed exactly;
- is refused for active, pending and suspended accounts; to take a sign-in away from an active account, offboard that one sign-in (see [Offboarding](#offboarding));
- removes the link and the grants it gave, and ends the account's sessions; the account, its username and history stay;
- is audited as `auth.identity.release` with the reason and subject, and sent as an **Account security** alert.

A released subject is remembered until it is linked again. It **never creates an account at sign-in by itself**, whatever the sign-up mode or the provider's provisioning: signing in with it says so (`?auth=released`) and creates nothing. It is used only where someone chooses: linked from an account under **Settings → Your Account → Sign-In and Security** (the usual next step), or by accepting an invitation with it. Either forgets the release. The API is `POST /api/authentication/users/{id}/identities/{provider}/release` with `reason`, `confirmProvider` and `confirmSubject`.

## Access reviews

**Identity & Access → Access Reviews** asks people to confirm who should keep access. A review covers active and suspended accounts, optionally only one role, workspace or provider, and is due in 1–90 days. Each account is reviewed by its **owner**, or by the administrator who started the review when it has none; nobody reviews their own access. Owners find their part under **Settings → Your Account → Sign-In and Security → Access Reviews and People You Own**.

Reviewers **retain** or **revoke** each account, with an optional note. Decisions take effect only when an administrator **closes** the review: revoked accounts are then suspended (with the review named as the reason) and their sessions and terminals end. Undecided accounts keep their access. A review that **repeats** every 7–366 days starts its next round when it closes. Every decision and closure is audited.

## Offboarding

Select accounts in **Users** and choose **Offboard** to remove access in one reviewed step. The preview shows, for each account, what ends: sessions, API keys, pending sign-ins, live terminals, workspace memberships, open invitations they created and temporary elevations; their queued and running jobs; and everything they **own** (schedules, Git repositories, procedures, webhooks, GitOps syncs, builds and other configuration, found through every owner column in the database).

- **Transfer what they own** to another active account. Offboarding is refused while something would be left without an owner.
- **Jobs** are cancelled, or left to finish.
- A **reason** is required and kept with the record.

Offboarding is all or nothing: if any account is blocked (owned items without a new owner, yourself, or the last active administrator), nothing changes. Offboarded accounts are disabled and marked as offboarded. Their linked sign-ins stay attached, so a provider or a directory sync cannot recreate or reactivate them; reactivating one is a deliberate step, confirmed separately.

**Scope** can instead be a single linked sign-in: that provider identity is removed with the role and workspace grants it gave, and sessions end, while the account and its other sign-ins stay. If the person signs in through that provider again, they arrive as a new account, never back into the old one.

Requests already in progress fail at their next check, because every request re-reads the account.

## Role mappings

### Who can use WeManageIt

Each provider has a **Who Can Use WeManageIt** tab: a guided view of its role mappings for the common case, one SSO group or role to one level of access.

- **Where groups and roles come from**: the claim that lists them: `groups`, `roles`, or another claim. The page says whether recent sign-ins reported it, and how to make the provider send it when they did not. Authentik sends `groups` with its default profile scope; roles need a scope mapping (Customization → Property Mappings) that returns, for example, `{"roles": [...]}`, added to the provider's scopes and requested under Connection. Keycloak needs a Group Membership or User Realm Role mapper; Entra ID sends group object IDs, not names. Other list claims seen at sign-in (such as `roles` while groups come from `groups`) can be matched too.
- **Rules**: _SSO group or role → WeManageIt access_, where access is an instance role (viewer, operator, administrator), a workspace role, or membership of an instance group. Values are suggested from what the last 200 sign-ins and the last test reported, with how many people reported each, so they can be picked rather than typed. While typing, the page warns when a recent sign-in reported the value in a different case (matching is case-sensitive; one click uses the reported spelling), when the provider reports IDs and the value looks like a display name, and when no recent sign-in reported it.
- **Administrator** rules need a second administrator to approve them, as below; the page says so before the rule is added. When you are the only administrator, map the group to **operator** instead and keep your own administrator account: rules raise roles, never lower one set by hand.
- **Only people matching a rule can sign in** is the provider's _refuse sign-in when no rule grants access_ setting.
- **Try it** picks one of the 20 most recent sign-ins (its recorded groups and claims) or takes typed groups, and shows the access the rules give, which rules matched, and whether the sign-in would be refused.
- **Group lists to check** explains incomplete group lists in plain words: the provider left the groups claim out, or sent a link instead of the list because there were too many groups. Access is then left as it was rather than guessed; make the provider send the claim at every sign-in, limited to the groups the application needs.

Rules that deny, or combine several conditions, are listed as a count and managed under **Identity & Access → Role Mappings**, which works as described below.

### Rules

**Identity & Access → Role Mappings** grants access to people from what a provider reports about them: the **instance role** (viewer, operator, administrator), **roles in automation workspaces** (viewer, admin) and **membership of instance groups**, which carry their own role, permissions and role templates (see [Permissions](PERMISSIONS.md#groups)).

1. In the provider's settings, set where its groups come from. For OIDC and Google, this is the **groups claim** in the ID token (often `groups`). For LDAP and Active Directory, it is the **group attribute** (often `memberOf`); for Active Directory, **Include nested groups** also counts membership through other groups. GitHub sign-in reports no groups.
2. Add rules. A rule names a group by the **exact value the provider reports**: a group ID, or a DN for directories. Matching is exact and case-sensitive. Prefer stable IDs over display names, which can be renamed or reused. A group _named_ "Administrators" grants nothing unless a rule names it.
3. For OIDC and Google, a rule can also, or instead, require **claim conditions**: a claim _equals one of_ some values, a list claim _contains one of_ them, or a claim _is present_. Dots reach nested claims (`org.department`), up to five levels. Conditions are declarative: there is no mapping code. A claim of the wrong type fails the rule, and the test panel says why.
4. A rule can **deny** instead of grant.

Precedence is fixed:

- **Deny wins:** if a deny rule matches, the provider grants nothing and the sign-in is refused. What it had granted is removed.
- **Highest wins:** otherwise each target gets the highest role its matching rules grant, capped at the provider's ceiling.
- **No access by default** (optional per provider): when no rule grants anything, the sign-in is refused.

Administrator grants are guarded twice. A rule that grants administrator, or adds people to a group that grants administrator, needs explicit confirmation (`allowAdmin`), and it stays **awaiting approval**, granting nothing, until **another** administrator approves it. Its author cannot.

How rules apply:

- **When:** at each sign-in through the provider, and at each directory synchronization. **Test and apply** runs the saved rules now, against the groups and claims each person last reported.
- **Ownership:** each account records where its role came from: _manual_ (set by an administrator), _default_ (new accounts start as viewers) or _a provider's role mappings_. A mapping raises a role only above what the account has. It changes or removes only a role it granted itself, and never lowers a manual role. When no rule matches any more, a mapped role falls back to viewer. Workspace and group memberships work the same way: a mapping adds, changes and removes only memberships it created, and never touches one added by hand, by invitation or by SCIM.
- **Incomplete evidence:** a configured groups claim that is missing, malformed, or replaced by an overage pointer (Entra ID's `_claim_names` when someone is in too many groups), or a nested-group lookup that failed, is **incomplete**. It is never taken to mean "no groups": access is left as it was, and the person's page says so.
- **Safety:** mappings never remove the last active administrator. Pending accounts stay pending: provisioning does not approve anyone. API keys are lowered with the role.
- **Test before you apply:** test with groups and claims you enter, or with **a person's last sign-in**, which uses what the provider really reported (shown redacted). The result shows the matched rules, what they grant, claim problems and rules whose workspace was deleted, and lists everyone whose access would change, with roles and workspace memberships added and removed. Nothing changes until you apply.
- **History:** every change to a provider's rules is kept as a version, with who made it and why. **Restore this version** brings an earlier rule set back; restored administrator rules need approval again.

Every applied change is audited with its reason.

### Freshness

Provider-granted access lasts only as long as the provider keeps confirming it. When a person's group evidence from a provider is older than the provider allows (one week by default), the roles and workspace memberships that provider granted are withdrawn within a minute, until the next sign-in or synchronization confirms them again. This is recorded as **stale evidence**, distinct from a verified removal, so access granted by a provider that stopped answering cannot last indefinitely. Manual grants are unaffected.

## Who can access

For servers, stacks and the other resource kinds, **Groups & Permissions** has its own answer: `GET /api/iam/access` lists everyone with a level on one resource and where it comes from ([Permissions](PERMISSIONS.md#who-can-do-what)).

**Identity & Access → Who Can Access** answers the reverse question to a person's access: who can perform an operation (search by what it does or its API path), or who can reach an automation workspace, and why: a manual role, the default role, a provider's role mappings, a workspace membership or group, an invitation, or instance administration. It also lists accounts whose role would allow it but whose status or expiry blocks them, and how many of each person's API keys can call it. It uses the same decision the server enforces on every HTTP, WebSocket, CLI and API-key request, and notes operations that need a browser session (API keys refused).

## Roles from plugins

Installed [plugins](PLUGINS.md) that align identities add their own tab under **Identity & Access**, such as the [Pangolin plugin](PANGOLIN.md)'s **Pangolin roles**. A plugin may grant only viewer or operator, never administrator; the grant's role source names the plugin and its binding, and the plugin revokes only what it granted.

## Why someone has access

**Identity & Access → Users** opens a person's access:

- their role and where it comes from, in words;
- linked sign-in identities, with the groups each last reported and the rules they match;
- automation workspace memberships, direct or through a group;
- sessions, API keys (without secrets) and second factors;
- the API operations their role cannot call;
- the account itself: state and reason, email, owner, creation, last activity, expiry, recent access reviews and history.

Changing the role there makes it **manual**, so role mappings never lower it. The person's API keys are lowered to the new role if they were higher. **Sign Out Everywhere** ends all their browser sessions except yours; it does not remove their API keys.

## Sessions

Every session records **how it was proven**: a password, an authenticator code, a passkey, a recovery code, single sign-on, and, when a provider's trust policy accepts it, the provider's own second factor. From that it has an **assurance**: one factor, a second factor, or phishing-resistant (a passkey, or a provider's phishing-resistant method).

**Settings → Your Account → Sign-In and Security → Signed-In Sessions** lists the browsers signed in to your account: when each signed in and how, how strongly, when it was last active (updated at most once a minute), its browser and its address. **Sign out** ends any session except the current one. **Identity & Access → Sessions** shows every session of every account to administrators, who can end any of them.

**Identity & Access → Security Policy → Sessions** sets how long sessions last (1–720 hours, 12 by default) and, optionally, signs people out after 5–1,440 minutes of inactivity. A provider can set a shorter limit for its sessions (**Sign in again after**), for providers that cannot send logouts.

When someone's access changes (a role change, a mapping, an elevation starting or ending), each of their sessions gets a **new token** at its next request, so a token captured before the change stops working; the previous token is honoured for one more minute for requests already in flight. Signing out with either token in that minute ends the session under both. Every request re-reads the account, so revoked roles, suspension and offboarding apply at once.

**Provider logout.** OIDC providers that support back-channel logout can sign people out of WeManageIt: register `PUBLIC_ORIGIN/auth/backchannel/PROVIDER_ID` as the provider's back-channel logout URL. A signed logout token for a session ID ends that session; one for a subject ends all of that person's sessions from the provider. Tokens are verified like ID tokens, must carry the logout event, no nonce and a fresh issue time, and are accepted once.

## Factor policy and step-up

**Identity & Access → Security Policy → Factors** can require **a second factor** or **a passkey** for each role. A session below its role's requirement can still manage its own account security, but nothing else, until the person confirms with the required factor (a dialog offers it) or sets one up first. A provider's own second factor counts only when its sign-in policy trusts it: list the `acr` or `amr` values that mean a second factor, and those that mean a phishing-resistant one, and optionally how recent the provider sign-in must be (`auth_time`). Missing or untrusted claims count as one factor, never as MFA.

**Step-up.** Account-security changes, role and policy changes, privileged grants and the operations listed under **Security Policy → Step-Up** need a fresh confirmation. A sign-in within the last five minutes still counts. Otherwise WeManageIt asks you to confirm it's you, in the app, with an authenticator code or a passkey (or your password, when you have no second factor yet). The confirmation produces a **proof bound to that one request** on your session, valid for five minutes and used once; the session also gets a new token. By default destructive restores and backup deletion are listed; **Use recommended** restores that list. Step-up applies to browser sessions; API keys keep their own scope. **Test My Second Factor** under **Settings → Your Account → Sign-In and Security** runs the same confirmation on its own.

## Passwordless passkeys

When **Security Policy → Allow passwordless sign-in** is on, a passkey registered with **Also sign in with this passkey alone** can sign in without a password: **Sign in with a passkey** on the sign-in page. Such passkeys are discoverable credentials with user verification (a PIN or biometric), so they prove two factors and count as phishing-resistant. Other passkeys stay second factors. Provider enforcement still applies, and recovery is unchanged: recovery codes replace a second factor after a password sign-in, and an administrator can reset second factors.

## Temporary elevation

People can ask for a higher role for a limited time under **Settings → Your Account → Sign-In and Security → Temporary Access**: the role, how long (up to the policy maximum, 240 minutes by default) and why. Administrators get an identity alert and decide under **Identity & Access → Elevation**. Nobody approves their own request, each approver counts once, and administrator elevation needs **two approvers** while the policy says so. The requester then **starts** it, confirming it's them; their sessions get the role from their next request until it expires, or until they or an administrator end it. Everything they do meanwhile is listed with the request. When it ends, their sessions get new tokens with the base role and terminals they opened close; queued and running jobs keep the authority they were started with. Unstarted requests lapse after a day (approved) or a week (pending).

## Emergency access

An **emergency account** is an active administrator with a local password and a second factor, marked on its page. Provider enforcement never blocks it, so it works when an identity provider is down; every sign-in raises a **critical** identity alert. Requiring a provider for administrators is refused unless an emergency account or a linked administrator exists, and unmarking the last emergency account is refused while it would lock administrators out. Test the account's second factor at least every 90 days (**Test My Second Factor**); the security summary flags accounts that have not been tested. Provider outages never turn authentication requirements off.

## Security alerts and summary

**Security & Access** opens on the **Security Overview**: a line for each part of the instance's security (sign-in and people, vulnerabilities, compliance, detections, Cases, firewall, file integrity, secret scanning and secrets) that says how it stands now and links to its page. It lists only the pages you can open, and each line covers what you may read. A part that is off, or has nothing to report from, says so and never counts as good.

Account-security events become **Account security** alerts in the existing alert pipeline: a new authenticator or passkey, a removed factor, new recovery codes, a linked sign-in, a role change, a sign-in from a browser and address the account has not used for 90 days or after several failed passwords, emergency access, and elevation requests and decisions. In the app only administrators and the person concerned see them; alert destinations can select the type like any other.

**Identity & Access → Security Policy** opens with **Findings**: administrators without a second factor, too many administrators, administrators granted by mappings or dormant for 90 days, people who cannot meet the factor policy yet, failing providers, unused API keys, missing or untested emergency accounts and recent suspicious sign-ins. **Policy History** keeps the before and after of security policy, provider policy and manual role changes, with who made them, for 30–3,650 days.

## Second factors and recovery

In **Settings → Your Account → Sign-In and Security**, enroll an authenticator by entering the displayed secret into an authenticator app and confirming its six-digit code. TOTP uses 30-second steps and rejects reused codes. Passkeys require a compatible browser and authenticator with user verification (PIN/biometric/security key). They are a second step after password, directory or federated sign-in, or, when registered for it, a [passwordless sign-in](#passwordless-passkeys) on their own.

Save the eight one-time recovery codes outside the workspace. Each replaces a second factor after successful primary authentication. Enrolling a factor or replacing codes invalidates the previous recovery-code set. A failed second-factor attempt consumes the challenge: restart sign-in. Password changes revoke all sessions; factor changes invalidate other sessions and pending sign-ins.

### Setting up an authenticator

**Settings → Your Account → Sign-In and Security → Set Up Authenticator** shows a **QR code** to scan with an authenticator app, drawn in the browser from the setup address (the secret never leaves the page), along with the setup key to type in and a link that opens an authenticator on the same device. Enter the app's current code to finish. Setting up needs a sign-in within the last five minutes.

### Resetting someone's second factors

When someone loses their authenticator and recovery codes, an administrator who signed in within five minutes opens **Settings → People & Access → People** (people with second factors show **MFA**) and chooses **Reset Second Factors**, with a reason such as how they confirmed who asked. This removes the person's authenticator, passkeys and recovery codes, signs them out of every session and cancels pending sign-ins; they sign in with their password alone and set up again. The reset and its reason are recorded in Activity. Administrators change their own factors under **Settings → Your Account → Sign-In and Security**, not here; `wmi admin reset-password <user> --remove-mfa` remains for when no administrator can sign in.

## Display names

Everyone can choose a **display name** under **Settings → Your Account → Sign-In and Security → Name**, shown in the account menu and to administrators in Settings → People & Access → People. It never changes the **username**, which stays the login identity for passwords, API keys, the audit log and linked identity providers. Up to 80 characters on one line; empty shows the username. Accounts managed by LDAP or Active Directory show the name from the directory and cannot change it here. Changes are recorded in Activity.

## Password reset by email

People with a local account reset a forgotten password themselves (**Forgot your password?** on the sign-in page) once three things are set:

1. **Settings → Notifications → Mail Server** (administrators): SMTP host, port, security (STARTTLS, TLS, or none for a local relay), optional username and password (write-only), and the sender. **Send Test Message** checks it.
2. The **public address** under **Identity & Access → Providers → Sign-In Settings**: reset links point there, never at the address a request came from.
3. The person's **email address**: under **Settings → Your Account → Sign-In and Security → Email** (with their current password, after signing in within five minutes), or set by an administrator in **Settings → People & Access → People**. Each address belongs to one account.

A request names a username or email address. The answer is always the same, so it does not reveal which accounts exist. When it matches an active account with a local password and an email address (not one managed by LDAP or Active Directory, nor one that signs in only through an identity provider), WeManageIt emails a link with a random single-use token, stored only as a hash. The link works **once, for 30 minutes**; asking again, using it, or changing the account's email voids earlier links. Requests are limited to five per 15 minutes from one address and three links per hour per account; confirmations to ten per 15 minutes from one address.

Setting the new password signs out **every session** of the account and cancels pending sign-ins; second factors stay, so the next sign-in still asks for one. Requests and resets are recorded in Activity. Administrators can still set a password from the command line (`wmi admin reset-password <user>`, see [CLI](CLI.md)), for accounts without email or when mail is down.

## API keys

Programs that act for many people, such as a chat bot, connect with one click as [connected apps](CONNECTED-APPS.md) instead of with keys. A connected app can also [sign people in to another program](CONNECTED-APPS.md#sign-people-in-to-another-app) with their account here.

Automation that should not belong to a person uses a [service account](PERMISSIONS.md#service-accounts), its keys with rotation, or a [trusted token issuer](PERMISSIONS.md#trusted-token-issuers) such as GitHub Actions and GitLab CI.

Create a named key under **Settings → Your Account → Sign-In and Security → API Keys** with an expiry of 1–365 days and a role no higher than your own. Copy it once; only its hash is stored. Requests use `Authorization: Bearer wmi_...`. Mutating requests also require `X-WMI-Request: 1` and JSON content type. Effective permission is capped by both the key and account roles. Revocation and account disablement prevent subsequent requests. A key records how strongly the session that created it was proven: when the [factor policy](#factor-policy-and-step-up) requires a second factor or a passkey for the key's role, it can only be created from a session that meets it, and keys created before the policy stop working for that role until replaced.

API keys cannot manage authentication, users or account-security routes, except groups and roles with a key that [manages access](PERMISSIONS.md#keys-that-manage-access). Use a recent browser session for those operations. A supplied invalid Authorization header does not fall back to a browser cookie.

## Verification and deployment acceptance

Automated tests cover PostgreSQL account/session behavior, approval/disablement, TOTP replay and recovery, API-key scope/revocation, stale primary proofs after password changes, OIDC state/nonce/audience/expiry/PKCE and explicit linking, verified LDAPS binds/filter escaping and synchronization ownership. Browser tests use a virtual WebAuthn authenticator and exercise enrollment, second-factor login, recovery and administration at desktop/mobile widths.

Before production acceptance, test each configured real provider, a real AD/LDAP directory, scheduled sync and disabled/removed accounts, actual hardware/platform passkeys, proxy HTTPS/cookies, provider outages, and backup restoration. Fixture tests do not establish interoperability with every identity provider.
