# TLS and environment security

Core can serve HTTPS itself, without a reverse proxy, and each Docker environment can refuse risky container settings. Both are administrator features.

## Serving HTTPS

Core still serves plain HTTP by default, which is right behind an HTTPS reverse proxy (set `SECURE_COOKIES=true` there). To serve HTTPS directly, start Core with:

| Variable | Meaning |
| --- | --- |
| `TLS=on` | Serve HTTPS on `LISTEN_ADDR`. Setting `TLS_CERT_FILE` turns it on too. |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | Read the certificate (server certificate first, then intermediates) and key from these files. Replaced files are picked up within 30 seconds, so certbot or cert-manager can renew them. A file that cannot be read keeps the previous certificate and is reported in Settings. |
| `TLS_HOSTNAMES` | Comma-separated hostnames and IP addresses for the first generated certificate. Defaults to the machine's hostname, `localhost`, `127.0.0.1` and `::1`. |
| `LOCAL_ADDR` | A plain HTTP listener for health checks and Actions on the same machine (default `127.0.0.1:8081`). It must be a loopback address and refuses connections from anywhere else. |
| `HTTP_REDIRECT_ADDR` | Optional plain HTTP listener, such as `0.0.0.0:80`, that redirects to HTTPS. |
| `TLS_HSTS=true` | Send `Strict-Transport-Security` for a year. Turn it on only with a certificate browsers trust. |

With TLS on, `SECURE_COOKIES` defaults to `true`, HTTPS uses TLS 1.2 or later with HTTP/2, and Actions call Core back on `LOCAL_ADDR` unless `ACTIONS_API_URL` says otherwise. The Docker image's health check tries port 8080 and then 8081, so it works in both modes.

## Certificates

Settings → **HTTPS certificate** shows where the certificate comes from, the names it is valid for, its issuer, expiry and SHA-256 fingerprint, with warnings when it expires within 14 days, does not cover a configured hostname, or is not trusted by browsers. A certificate expiring within 14 days also appears in the operations overview's attention queue.

Without certificate files, the certificate is one of:

- **Generated.** On first start, Core creates a local certificate authority (*WeManageIt local CA*, ECDSA P-256, ten years) and issues a server certificate from it. **Generate a new certificate** issues another for the hostnames and validity (1–825 days) you choose. The authority is kept, so trusting it once on each device (**Download authority**, `GET /api/tls/authority`) removes browser warnings for every certificate it issues. Generated certificates renew themselves 30 days before they expire.
- **Custom.** **Upload a certificate** takes a PEM certificate chain and its unencrypted PEM key (RSA of at least 2048 bits, ECDSA or Ed25519). The key must match, the chain must be in order, and the certificate must be valid now. Generating again later returns to the local authority.

Changes apply to new connections at once, without a restart. Private keys are stored encrypted with Core's master key and are never returned by the API. Uploads and generation are audited; a stale version answers 409.

## Environment security restrictions

On Environments, the shield button on a Docker environment opens its **security restrictions** (`PUT /api/environments/{id}/security`). Each one refuses something on that environment for everyone, administrators included:

| Restriction | Refuses |
| --- | --- |
| Bind mounts | Host paths mounted into containers (Docker `Binds` with a host path, `bind` mounts, Compose short-syntax paths starting with `/`, `.` or `~`, and long-syntax `type: bind`). Named volumes stay allowed. |
| Privileged containers | `--privileged` and Compose `privileged: true`. |
| Host namespaces | The host's network, PID, IPC, UTS or user namespace. |
| Host devices | Device mappings, device cgroup rules, GPUs and other device requests. |
| Added capabilities | `--cap-add`, security options (such as unconfined seccomp or AppArmor profiles) and sysctls. |
| Terminals and commands | Container and server terminals, and one-off container commands. |

Where they apply:

- **Containers:** the editor's create and replace answer 403 with the reason. Every container created through Core's Docker client is checked again when it is created, which covers queued executions, Procedures, Resource Syncs, moves and plugin deployments (such as Pangolin connectors).
- **Compose:** a deployment checks every Compose file it uses (the definition, extra files or host files), with the stack's env file and bound variables substituted, and fails before Compose runs. Each file is checked on its own, so an override cannot hide a setting in another file.
- **Terminals:** opening a terminal or running a command answers 403.

Existing containers keep running. Replacing one whose configuration breaks a restriction is refused until the restriction is lifted or the setting removed. Restrictions apply to Docker environments only; changing them is recorded in Activity.

Limits: Compose `extends` and `include` targets outside the checked files are not read, and variables that Compose would take from Core's own process environment are treated as unset.
