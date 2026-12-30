# Connected apps

A connected app is an outside program that people let act as them in WeManageIt with one click, such as a chat bot that creates and updates tasks in [Work](WORK.md). An administrator registers the app once. After that, each person approves it for themselves in the browser. Nobody copies a key, and the app never sees a password.

Use a connected app when a program acts for many people. For your own scripts, use an [API key](AUTHENTICATION.md#api-keys). For automation that belongs to nobody, use a [service account](PERMISSIONS.md#service-accounts). AI clients connect through [MCP](MCP.md), which has its own approvals.

## Register an app

Administrators register apps on **Security & Access → Identity & Access → Connected Apps**. Choose **New Connected App** and fill in:

| Field | What it is |
| --- | --- |
| **Name** and **Description** | What people see when the app asks to connect. |
| **Return address** | The one address the browser goes back to after the answer. It must be `https` (or `http` on `localhost`, for development) without a query or fragment, and the app must send exactly the same one. |
| **Access** | The most the app may ask for, as [scopes](#what-an-app-may-do) such as `work:read` and `work:write`. |

You then get the **App ID** and the **App secret** to enter in the app's own settings. The secret is shown once and only its hash is stored.

Later you can:

- **Edit** the app. Access you remove is gone from every connection at once. Access you add reaches a person only when they connect again.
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
