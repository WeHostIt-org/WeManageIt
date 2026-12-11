# Tenants

Tenants let one WeManageIt installation serve several customers or teams, each with its own people, sign-in address, security policy and audit trail. The people who run the installation are the **platform**; everyone else belongs to one or more tenants and never sees the platform or another tenant.

Tenancy is off until you turn it on. Until then, and until you create a tenant, nothing changes: everyone signs in and works as before, as the platform's people.

This release covers who belongs to which tenant and how they sign in. A tenant's members see their tenant's overview, members, invitations, activity and security policy. Servers, stacks and the rest of WeManageIt become available inside tenants as each part is made tenant-aware in later releases. The engineering record is [TENANCY.md](TENANCY.md).

## Who Can Do What

| Who | What |
| --- | --- |
| Platform staff with the **Tenant Administration** right (administrators have it unless duties are separated) | Turn tenancy on, create, edit, suspend, resume, archive and export tenants, manage any tenant's members and invitations |
| Platform staff with the **Tenant Support Access** right | Enter a tenant for a limited time, with a reason the tenant sees |
| **Tenant Owner** | Everything about their tenant, including other owners |
| **Tenant Admin** | Members, invitations and the security policy of their tenant; not owners |
| **Operator**, **Billing**, **Viewer** (tenant roles) | Read their tenant's overview and members |

Both rights are separated from administration when duties are separated ([Permissions](PERMISSIONS.md)): grant them to whoever runs tenants. Platform staff are the people who existed before tenants, and anyone you add the usual ways; people who join through a tenant invitation belong to that tenant only.

## Turn Tenancy On

1. Open **Security & access → Tenants**.
2. Select **Turn On Tenancy**. You may be asked to confirm your sign-in.

Turning it off later stops new tenants from being created. Existing tenants and their members stay as they are.

## Create a Tenant

1. On **Tenants**, select **Create Tenant**.
2. Give it a **Name** and a **Slug**. The slug is the tenant's short name in its sign-in address, `/t/<slug>`: 3 to 40 lower-case letters, digits and single hyphens, starting with a letter. Some names are reserved, such as `admin`, `api`, `www` and `platform`. A slug never changes and is never given to another tenant, even after the tenant is archived.
3. Leave **Invite the First Owner** on to get an invitation link for the tenant's first owner. The link is shown once: copy it and send it to them privately.

## Invitations

An invitation link is for one tenant and one role, works once, and lasts 1 to 30 days (7 by default). It is not tied to an email address: anyone who has the link can use it, so send it privately and revoke it if it leaks. Whoever opens it either creates a new account, which belongs to that tenant only, or, when already signed in, adds the tenant to their own account.

- Platform staff invite from a tenant's **Invitations** tab; Tenant Owners and Tenant Admins from their own **Invitations** tab. Only owners invite owners.
- Revoke an open invitation with **Revoke**.
- Invitations to a suspended tenant cannot be used until it is resumed; archiving a tenant revokes them.

You can also add someone who already has an account: on the tenant's **Members** tab select **Add Member** and give their username. Platform staff added to a tenant stay platform staff. Someone who is already a member keeps their role; change it on the **Members** tab instead.

## Signing In

People can sign in two ways:

- **At the usual address.** After signing in, someone with one tenant goes straight to it; someone with several chooses one; platform staff go to the platform. Switch tenants at any time with the tenant name at the top of the page.
- **At the tenant's own address**, `https://<your instance>/t/<slug>`. Signing in there takes the person straight into that tenant. Someone who is not a member gets the same message as for a wrong password, so the address says nothing about who belongs where. Platform staff can use `/t/platform`.

Inside a tenant, its members see the tenant's own pages: **Overview** and **Members** for everyone, and **Invitations**, **Activity** and **Security Policy** for Tenant Owners and Tenant Admins. **Your Account** holds their password, second factor, passkeys and signed-in sessions. Someone who opens an invitation link while signed out can create an account, or choose **I Already Have an Account**, sign in, and join the tenant straight away. People who belong only to tenants cannot sign in to File Sharing's WebDAV, SFTP or FTP, which serve the platform's shares.

## Members and Roles

On the **Members** tab, change someone's role or remove them. A tenant always keeps at least one owner. Removing someone takes them out of the tenant on their next click; someone removed from their only tenant is signed out everywhere. The record of their membership is kept.

## Security Policy

Tenant Owners and Tenant Admins set their tenant's policy on its **Security Policy** tab:

- **Require a Second Factor**: members without an authenticator app or passkey can only set one up until they have.
- **Session Lifetime**: sign members out after this many hours (1 to 720). Leave it at 0 to keep the platform's.
- **Allowed Networks**: up to 50 addresses or networks, such as `203.0.113.0/24`. Members elsewhere are refused; they can still switch to another of their tenants. Your own address must be on the list when you save it.

The policy applies to every member from their next request.

## Suspend and Resume

Suspend a tenant (for example, an unpaid invoice) from its page with **Suspend**, giving a reason its members will see. From the next click of every open session the tenant is read-only: members can look but not change anything, and its servers and running work keep going. **Resume** makes it active again.

## Archive

Archive closes a tenant for good: nobody can enter it, its invitations are revoked, support access ends and its members leave it. Nothing is deleted. Choose how long its data is kept (30 to 3650 days, 90 by default) and type the tenant's slug to confirm. Archiving needs a recent sign-in in the browser.

## Export

**Export** downloads a JSON file with the tenant, its members, invitations (never their links), security policy, support access and activity.

## Support Access

To help a tenant, platform staff with the Tenant Support Access right select **Support Access** on the tenant's page, choose **Viewer** or **Admin**, how long (15 minutes to 8 hours) and give a reason, then **Enter Tenant**. A banner shows while you are inside, with **End Support Access**. The tenant's owners and admins see who entered, why and until when in their **Activity**. Support access is not held to the tenant's network list or session lifetime; it is recorded instead. It cannot create invitations, and it works only after **Enter Tenant**, so the tenant always sees when it was used.

## Activity

Every change to a tenant is recorded twice: in the platform's audit trail and in the tenant's own **Activity**, which its Owners and Admins read. A tenant's Activity never names another tenant.

## From the Command Line

Platform staff can list, create, suspend, resume, invite to and export tenants with `wmi tenant` and an API key ([CLI](CLI.md)). API keys act in the platform only.

## API

Every action is in the API ([API.md](API.md), `GET /api/openapi.json`): `/api/tenants…` for platform staff, `/api/tenant…` for a tenant's own pages, and `/api/tenancy/…` for choosing a tenant and accepting invitations. API keys send no tenant; inside the platform, the `X-WMI-Tenant` header names a tenant for one request and is accepted only for tenants the person may enter.
