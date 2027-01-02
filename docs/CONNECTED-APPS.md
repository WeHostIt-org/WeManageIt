# Connected apps

A connected app is an outside program that people let act as them in WeManageIt with one click, such as a chat bot that creates and updates tasks in [Work](WORK.md). An administrator registers the app once. After that, each person approves it for themselves in the browser. Nobody copies a key, and the app never sees a password.

A connected app can also only [sign people in](#sign-people-in-to-another-app) to a program of its own, with their WeManageIt account.

Use a connected app when a program acts for many people. For your own scripts, use an [API key](AUTHENTICATION.md#api-keys). For automation that belongs to nobody, use a [service account](PERMISSIONS.md#service-accounts). AI clients connect through [MCP](MCP.md), which has its own approvals.

## Register an app

Administrators register apps on **Security & Access → Identity & Access → Connected Apps**. Choose **New Connected App** and fill in:

| Field | What it is |
| --- | --- |
| **What it is for** | **Act as people in WeManageIt**, or [**Sign people in to the app**](#sign-people-in-to-another-app). It cannot be changed later. |
| **Name** and **Description** | What people see when the app asks to connect. |
| **Return address** | The one address the browser goes back to after the answer. It must be `https` (or `http` on `localhost`, for development) without a query or fragment, and the app must send exactly the same one. |
| **Access** | The most the app may ask for, as [scopes](#what-an-app-may-do) such as `work:read` and `work:write`. |

You then get the **App ID** and the **App secret** to enter in the app's own settings. The secret is shown once and only its hash is stored.

Later you can:

- **Edit** the app. A new return address of an app that signs people in asks everyone again. Access you remove is gone from every connection at once. Access you add reaches a person only when they connect again.
- Turn the app off in **Edit**. Its connections stop working until you turn it on again.
- **New Secret**: the old one stops working at once, and people stay connected.
- **Disconnect Everyone**: people must connect again.
- **Delete** the app, which also ends every connection.

These changes need a recent sign-in and are in the [audit trail](AUDIT.md).

## Connect and disconnect

Start from the app, for example with its connect command. The approval page names the app, what it asks to do, the account you are signed in with and where your browser goes next. Choose **Allow** only if you started this yourself. If your sign-in is older than five minutes, you confirm it's you first.

Your connections are under **Settings → Your Account → Sign-In and Security → Connected Apps**, with when each was last used. **Disconnect** ends one at once.

A connection also ends when:

- it is not used for 90 days;
- your password is changed or reset, your second factors are reset, or an administrator signs you out everywhere;
- your account is disabled, offboarded or expires;
- a code or refresh token is used twice, which means that someone has a copy.

## What an app may do

An app acts as the person who approved it, inside three limits. All of them apply to every request.

1. **Scopes.** The app reaches only the parts of the API it was registered for and the person approved. A scope is `<group>:read` or `<group>:write`; `GET /api/auth/scopes` lists them. Wildcards, and scopes that must be named explicitly such as revealing secrets, cannot be given to an app.
2. **The viewer role.** Whatever the person's own role is, the app has viewer access, and [resource permissions](PERMISSIONS.md#resource-permissions) do not raise it. What it may change comes from the parts of WeManageIt that keep their own access rules. In Work, those are the project's rules and its lead. So an administrator can use the app only in projects where they are the lead or a rule includes them.
3. **Never account security.** Sign-in settings, users, keys and `/api/me/…` are closed to apps, as they are to API keys.

An app also cannot make anything that would go on working after it is disconnected: webhooks, calendar addresses, public links and keys are refused even inside its scopes.

If the [factor policy](AUTHENTICATION.md#factor-policy-and-step-up) requires a second factor of viewers, the person must have used one when they approved the app. Connections made before such a policy stop working until the person connects again.

Connected apps act on the platform only. They are not available inside [tenants](TENANTS.md).

## Sign people in to another app

WeManageIt can be the sign-in of your other apps: anything that takes **OpenID Connect**, such as WeStreamIt, Grafana or a wiki. People use the account, the second factor and the sign-in policy they have here.

1. Set WeManageIt's public address under **Settings**, **Authentication**. It is a name, not an IP address. Apps know WeManageIt by it, so changing it later breaks their sign-in until they get the new one.
2. Register the app with **What it is for** set to **Sign people in to the app**. The return address is the one the app shows as its redirect or callback address.
3. Choose what it is told besides the name and username: the **Email address** and the **Names of their groups**.
4. Enter the **Issuer** (`https://wemanageit.example.org/oauth/apps`), the App ID and the App secret in the app.

A person is asked once for each app, and goes straight through after that. Disconnecting it under **Connected Apps** in their settings asks again. It does not sign them out of the app: that is up to the app.

**Who gets in.** Every active person of the platform can sign in. Which of them may do something is up to the app, for example by their groups. Guests, Share Users, service accounts and people inside tenants cannot sign in to apps. An app that takes groups should give nothing to people who have none.

**Second factors.** If the [factor policy](AUTHENTICATION.md#factor-policy-and-step-up) wants a second factor for someone's role, they need it to sign in to an app too, also while they have that role only for a short time. A group can be powerful in an app without its people having such a role here: then require the factor of viewers too, or let the app look at `amr`.

**Groups with power elsewhere.** WeManageIt does not know what a group means in an app. Whoever may change its members decides who has that power there: the group's managers, administrators and SCIM. Before you delete or rename such a group, take it out of the app, because a new group can take the free name.

**When someone leaves.** An app reads all this only when someone signs in. Suspending a person or taking them out of a group here does not end their session in the app, so end it there too.

**What the app never gets.** It has no access to the API, whatever it asks for. What it is told is what you chose, also when the app asks for less or more.

| Claim | What it is |
| --- | --- |
| `sub` | The account's ID. It stays the same when someone is renamed: apps should know people by it. |
| `name`, `preferred_username` | The name to show, and the username |
| `email`, `email_verified` | The address. `email_verified` is `true` only when an administrator entered it, an invitation was made for it, or the sign-in provider said that it checked it. It is `false` for addresses from SCIM, and for older ones until an administrator saves them again. **An app must not match accounts by such an address.** |
| `groups` | The names of the groups they are in, without Everyone. Renaming a group changes what apps see. |
| `auth_time` | When they signed in to WeManageIt |
| `amr` | How: `pwd` (password), `otp` (code), `hwk` (passkey), and `mfa` when it was more than a password |

For developers: the configuration is at `<issuer>/.well-known/openid-configuration`. It is the authorization code flow, always with PKCE (`S256`) and a `state`. ID tokens are signed with RS256 and are valid for five minutes, like the access token, which only opens `userinfo`. There are no refresh tokens. `prompt=consent` and `prompt=select_account` show the page again; `none` and `login` are refused. With `max_age`, a sign-in that is older is refused, and the person signs in to WeManageIt again. The sign-ins are in the [audit trail](AUDIT.md) as `auth.connected-app.sign-in`.

If the key that signs ID tokens may be known to others, replace it with `POST /api/iam/connected-app-signing-key`. The old key is withdrawn at once, so nothing signed with it is accepted by an app that reads the keys again. Someone who is signing in at that moment starts again. An app that keeps the keys for some time may accept the old one until then: restart it if the key is known to others.

## For app developers

WeManageIt offers the OAuth 2.0 authorization code flow with PKCE, for apps that can keep a secret on their server.

Send the person's browser to:

```text
https://wemanageit.example.org/oauth/apps/authorize
  ?response_type=code
  &client_id=APP_ID
  &redirect_uri=https://app.example.org/callback
  &scope=work:read work:write
  &state=RANDOM_VALUE
  &code_challenge=BASE64URL_SHA256_OF_THE_VERIFIER
  &code_challenge_method=S256
```

`state` is required (at most 500 characters); check it when the browser returns. Without `scope`, the app asks for everything it is registered for. The browser comes back with `code` and `state`, or with `error=access_denied`. A request that fails a check is explained on WeManageIt's own page and never goes back to the app.

Exchange the code within two minutes, from your server:

```sh
curl --fail-with-body "$WMI_URL/oauth/apps/token" \
  --user "$APP_ID:$APP_SECRET" \
  --data-urlencode grant_type=authorization_code \
  --data-urlencode "code=$CODE" \
  --data-urlencode redirect_uri=https://app.example.org/callback \
  --data-urlencode "code_verifier=$VERIFIER"
```

The answer has `access_token`, `expires_in` (an hour), `refresh_token` and `scope`. `client_id` and `client_secret` may be form fields instead of Basic authentication.

- Send the access token as `Authorization: Bearer wmiu_…`. Changes also need `X-WMI-Request: 1`, as for every client of the [API](API-INTEGRATION.md).
- Renew with `grant_type=refresh_token` and `refresh_token`. **Every refresh token works once**: save the new one before you use the new access token, and never renew the same connection twice at the same time. Using one again ends the connection.
- `invalid_grant` means that the connection is over: ask the person to connect again. `invalid_client` (401) means that the app's ID or secret is wrong, or that the app is off.
- `POST /oauth/apps/revoke` with `token` ends the connection a token belongs to. Call it when a person disconnects in your app.
- Store tokens encrypted. WeManageIt keeps only hashes, so it cannot show them again.

Token requests are limited to 120 a minute from one address, and each connection counts towards the API key limit in [Performance](PERFORMANCE.md).
