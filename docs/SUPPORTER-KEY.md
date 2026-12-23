# Supporter key

WeManageIt is free, with every feature included, and has no paid editions. People who support the project can get a **supporter key** as a thank-you. It shows a **Supporter** badge with a name on **Settings → Updates & Platform → Supporter Key**.

## What it does not do

- It **unlocks nothing**. No feature, limit or message depends on it. A test in the source fails when any other part of WeManageIt starts to look at it.
- It **contacts nobody**. Core checks the key's signature with a public key that is built in. It works without internet access.
- It **does not expire** and is not tied to an installation.
- It says nothing about you but the name you asked for and the date.

## Add or remove one

An administrator pastes the key on the card and chooses **Add Key**. **Remove Key** takes the badge away. The key is stored in the database and never shown again. Both are in the audit log, without the key.

## Issue keys

For the people who run the project:

1. Make the signing key once, on a machine that is kept safe: `go run ./cmd/supporterkey new-key supporter-signing.pem`. It writes the private half to the file and prints the public half.
2. Put the public half in `internal/supporter/supporter-signing.pub` and release. Until then a build accepts no keys, and the card says so.
3. Issue a key: `go run ./cmd/supporterkey issue supporter-signing.pem "Example Games"`.

Keep the private half out of the repository. It can only make badges, so a lost one is a nuisance and no danger. A fork can set `WMI_SUPPORTER_PUBLIC_KEY` to a PEM of its own.

A key is `WMI-SUPPORTER-1.`, then the name, date and ID as base64url JSON, a dot, and an Ed25519 signature.

## API

| Method | Path | What it does |
|---|---|---|
| GET | `/api/supporter` | The badge: whether there is a key, its name and date |
| PUT | `/api/supporter` | Add a key (administrators) |
| DELETE | `/api/supporter` | Remove it (administrators) |
