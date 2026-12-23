# Security Policy

## Report A Vulnerability

Please do not open a public issue for a security problem.

Open a **confidential issue**: on the project's issue page choose **New Issue** and tick **This issue is confidential**. Only you and the maintainers can read it.

Tell us:

- what an attacker can do, and what they need for it (an account, a role, access to the network);
- the version (`wmi version`), the edition and how it is installed;
- the steps to repeat it, on an installation of your own;
- whether anyone else knows.

Leave out real passwords, tokens and other people's data.

## What Happens Then

WeManageIt is looked after by its community, best effort. We aim for these, and cannot promise them:

| Step | Aim |
|---|---|
| We confirm that we have the report | 5 days |
| We say whether we can repeat it and how serious it is | 14 days |
| A release fixes a serious problem | 30 days |
| We publish what it was | 14 days after the fix |

You get the credit in the release notes if you want it. There is no bug bounty.

If a problem is already being used against people, say so first. We then publish a way to protect yourself before the fix is ready.

## Supported Versions

The newest release gets security fixes. The last release of the major version before it gets serious ones for 3 months. [Support](docs/SUPPORT.md) has the whole table.

## What Is In Scope

Core, the web app, the agents, the runner and workers, the command line, the desktop app, the installer and packages, and the official images.

These are known and not vulnerabilities by themselves:

- An administrator can run code on the servers they manage. That is what the product does. A way for someone who is **not** an administrator to do it is a vulnerability.
- The agent's options, such as host shells, give Core what they say they give. A way around an option that is **off** is a vulnerability.
- A scanner's finding without a way to use it. Please check first that the code in question is reached.

Test only installations that are yours.

## How Releases Are Protected

Images are signed, and the signatures are in the registry beside them. Each image has a software bill of materials and build provenance. The release job also signs the installer and the checksums of the packages, but keeps those files and their signatures as artifacts of its pipeline: they are not attached to releases yet. [Releases](docs/RELEASES.md#check-a-release) shows how to check each of them. Past reviews are in [docs/security](docs/security/README.md).
