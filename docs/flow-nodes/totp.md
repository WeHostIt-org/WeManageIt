# TOTP

TOTP makes or checks a time-based one-time password (RFC 6238) from a **TOTP Secret** Credential. Use it to sign in to an appliance or service that asks for a second factor, or to check a code someone typed into a [Form](form.md).

The secret stays in Core: it never reaches the node's parameters, its items, expressions or logs, and the run hides it in its records. Each node run's use of the Credential is audited once.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| TOTP Secret (`credential`) | Required. A TOTP Secret Credential. | none |
| Operation (`operation`) | `generate` (make the current code) or `verify` (check a code). | `generate` |
| Code (`code`) | With `verify`: the code to check. Spaces are ignored. | `{{ $json.code }}` |
| Steps either side (`window`) | With `verify`: how many periods before and after now a code may come from, for clocks that drift; 0 to 5. | `1` |
| Put the result in (`outputField`) | The field for the result. | `totp` |

## The TOTP Secret Credential

| Field | What It Holds | Default |
|---|---|---|
| Secret | The Base32 setup key, as an authenticator app takes it. Spaces, dashes and lower case are fine. | none |
| Algorithm | `SHA1`, `SHA256` or `SHA512`. | `SHA1` |
| Digits | `6` or `8`. | `6` |
| Period (seconds) | 1 to 600. | `30` |
| Label | Such as the account it is for; it is added to generated codes. | empty |

A TOTP Secret is never sent in a request: HTTP Request refuses it.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: each input item, paired with it, with:
  - `generate`: `{"code": "492039", "secondsRemaining": 17, "expiresAt": "2026-11-06T18:00:30Z", "label": "…"}`.
  - `verify`: `{"valid": true}` or `{"valid": false}`. Every step in the window is compared, in constant time.

The generated code is in the run's data, as any value a node gives is. It is good only for its period.

## Limits and Errors

- A secret that is not Base32 fails the node.
- Each output item is at most 1 MiB, and a node outputs at most 10,000 items.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
