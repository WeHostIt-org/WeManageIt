# JWT

JWT signs, verifies and decodes JSON Web Tokens. Use it to call APIs that want a signed token (service accounts, appliance APIs, webhooks you send), or to check a token that came in on a [Webhook](webhook.md).

Its key is a **JWT Key** Credential (see [Credentials](../CREDENTIALS.md#credential-types)). Core opens the Credential for the run's user, who needs use access to it. The secret or private key never reaches the node's parameters, its items, expressions or logs, and the run hides it in its records. Each node run's use of the Credential is audited once.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| JWT Key (`credential`) | A JWT Key Credential. Required to sign and verify; not used to decode. | none |
| Operation (`operation`) | `sign`, `verify`, or `decode` (read without verifying). | `sign` |
| Claims (`claims`) | With `sign`: the token's own claims, as a JSON object. Expressions work in its values, such as `{"role": "{{ $json.role }}"}`. | none |
| Issuer (iss) (`issuer`) | With `sign`: the token's issuer. With `verify`: the issuer the token must have. | empty |
| Subject (sub) (`subject`) | With `sign`: the token's subject. | empty |
| Audience (aud) (`audience`) | With `sign`: the token's audience. With `verify`: an audience the token must be for. | empty |
| Expires in (seconds) (`expiresIn`) | With `sign`: sets `exp` this long from now; `0` leaves it out. Up to ten years. | `3600` |
| Add issued at (iat) (`issuedAt`) | With `sign`. | on |
| Add a unique ID (jti) (`jwtId`) | With `sign`: a new random UUID in each token. | off |
| Put the token in (`tokenField`) | With `sign`: the field for the token. | `token` |
| Token (`token`) | With `verify` and `decode`: the token. A leading `Bearer ` is ignored. | `{{ $json.token }}` |
| Clock leeway (seconds) (`leeway`) | With `verify`: how far `exp`, `nbf` and `iat` may be off. | `60` |
| Require an expiry (`requireExpiry`) | With `verify`: a token without `exp` is invalid. | off |
| When a token is invalid (`onInvalid`) | With `verify`: `error` fails the node; `output` passes the item on with `valid: false` and `error`. | `error` |
| Put the claims in (`outputField`) | With `verify` and `decode`. | `payload` |
| Include the header (`includeHeader`) | With `verify` and `decode`: add the token's header as `header`. | off |

## The JWT Key Credential

| Field | What It Holds |
|---|---|
| Algorithm | `HS256`, `HS384`, `HS512`, `RS256`, `RS384`, `RS512`, `PS256`, `PS384`, `PS512`, `ES256`, `ES384`, `ES512` or `EdDSA`. |
| Secret | For HS algorithms: at least 32 bytes. |
| Private key | For RS, PS, ES and EdDSA: a PEM private key (PKCS #8, PKCS #1 or SEC 1), to sign. |
| Public key | For RS, PS, ES and EdDSA: a PEM public key or certificate, to verify. Empty uses the private key's. A Credential with only a public key can verify but not sign. |
| Key ID | Sent as `kid` in the header of the tokens it signs. |

A JWT Key is never sent in a request: HTTP Request refuses it.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: each input item, paired with it, with:
  - `sign`: the token in **Put the token in**.
  - `verify`: `valid: true` and the claims, or with **When a token is invalid** `output`, `valid: false` and `error`.
  - `decode`: `verified: false` and the claims.

## Security

- A token is verified with the Credential's algorithm only. A token signed with another algorithm, or with `none`, is invalid, so a token cannot choose a weaker check.
- An ES key must be on its algorithm's curve (P-256, P-384 or P-521).
- **Decode** checks nothing. Use it only to read a token you will verify elsewhere, or for display.

## Example

To call an API with a short-lived token, add a JWT node with **Claims** `{"scope": "inventory.read"}`, **Issuer** `wmi`, **Audience** `https://api.example.com` and **Expires in** `300`. Then add [HTTP Request](http-request.md) with the header `Authorization: Bearer {{ $json.token }}`.

## Limits and Errors

- A missing Credential, or one of another type, fails the node, as does a key that does not fit its algorithm.
- Each output item is at most 1 MiB, and a node outputs at most 10,000 items.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
