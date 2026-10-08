# SAST triage

This is a review of the GitLab SAST report (Semgrep 1.174, analyzer 6.27) from 2026-10-08. Every finding was checked against the code. None is an exploitable vulnerability. Two were hardened anyway. The rest are listed with the reason they are safe, so they can be dismissed as false positives in GitLab's vulnerability report.

## Changes made

- **Webhook target guards** (`internal/modules/webhooks/deliveries.go`). The query that locks a webhook's target built its table name with `fmt.Sprintf`. The name was already checked against four fixed tables, so this was not injectable. The query is now picked from a map of four fixed SQL strings, so no identifier is interpolated at all.
- **Release tool file modes** (`cmd/release`). The output directory is now created `0750` and its files `0640`.
- **SAST scope** (`.gitlab-ci.yml`). `SAST_EXCLUDED_PATHS` now also excludes code that is never built into an image:
  - `*_test.go` files;
  - `web/tests` (browser tests);
  - `web/scripts` (the build-time theme checker);
  - `internal/terminal/dockertest` (a test helper).

  About half the report's findings were in these files.

## Findings by rule

### SQL injection (gosec G202, CWE-89)

The rule flags any string concatenation inside a query call. In every production case, the concatenated parts are constants, and all request data is passed as `$n` parameters to pgx:

| Pattern | Where | Why it is safe |
|---|---|---|
| `` `SELECT `+columns+` FROM … WHERE id=$1` `` | git, procedures, schedules, webhooks, registries, gitops, jobs, automation | `columns`/`repoColumns`/`syncColumns` are package constants. |
| `` `DELETE FROM `+table+` WHERE user_id=$1` `` | `internal/cli/admin.go`, `internal/modules/auth/directory.go` | `table` iterates over a fixed list in the same function. |
| `catalog+…+filter+… ORDER BY `+order+direction` | `internal/modules/resources/resources.go` | `catalog` and `filter` are constants. `order` comes from a fixed map keyed by the sort that `containers.Paging` checks against a whitelist. `direction` is ` ASC` or ` DESC`. `kind` is checked against `Kinds`. Search text is a parameter, escaped for `LIKE`. |
| `` `… WHERE `+where `` | `registries.open`, `automation.all` | Only called with constant clauses (`id=$1`, `address=$2 AND `+scoped, `WHERE a.enabled`, …). |
| Plain parameterized statements | `actions.go`, `accounts.go`, `agents/module.go`, `monitoring.go`, `directory.go` and others | No concatenation into the SQL at all. The rule matched string building elsewhere in the call's arguments, for example a message value. |

The test files flagged under this rule build `CREATE SCHEMA` names from a constant prefix and a random ID. They are now excluded from the scan.

### OS command injection (gosec G204, CWE-78)

| Where | Why it is safe |
|---|---|
| `internal/modules/actions/actions.go` | Runs the Deno binary set by the operator's `DENO_BIN`, with fixed flags and the script in a private directory. Running administrators' TypeScript is the Actions feature. |
| `internal/agent/checkouts.go` | Runs a checkout's on-clone, on-pull or run script with `sh -c`. Only administrators can define these scripts, and the agent must be started with `-checkouts`. Running them is the feature. |
| `internal/terminal/shell_unix.go` | Opens a host shell. This needs the agent's `-terminal` flag and an administrator, and the request arrives over the signed agent protocol. Core validates the shell path. A host shell is already full command execution, so the chosen binary adds nothing. |

The other G204 findings are in tests and test helpers.

### Server-side request forgery (gosec G107, njsscan, CWE-918)

| Where | Why it is safe |
|---|---|
| `internal/modules/auth/providers.go` | The request goes to the constant `https://api.github.com/user`. |
| `web/src/lib/api.ts` | A browser `fetch` to `"/api" + path` on the page's own origin, with `credentials: "same-origin"`. It is not server-side. |
| `cmd/release/main.go` | A CI tool that posts to `CI_API_V4_URL`, which GitLab sets. It is not part of the product. |

### Decompression bombs (gosec G110, CWE-409)

Both archive readers (`internal/agent/checkouts.go`, `internal/imagebuild/extract.go`) are limited:

- each file is copied through `io.LimitReader(header.Size)`;
- the running total is capped at 2 GiB;
- the number of entries is capped;
- writes go through `os.Root`, so links cannot escape the target directory.

### Path traversal from variables (gosec G304, CWE-22)

| Where | Why it is safe |
|---|---|
| `internal/platform/database.go` | Reads `DATABASE_PASSWORD_FILE`, which the operator sets. |
| `internal/platform/secrets.go` | Reads `DATA_DIR/master.key`, created `0600` in a `0700` directory. |
| `internal/hoststats`, `internal/hostinfo` | Fixed `/proc` and `pci.ids` paths under the agent's configured root. |
| `cmd/release/main.go` | Reads the directory given on its own command line in CI. |

### File permissions (gosec G301/G302, CWE-732)

- `cmd/openapi` and `cmd/clients` write generated source files to the repository, which should be `0644`.
- `cmd/release` is tightened as described above.
- The other G301/G302 findings are in tests.

### SHA-1 (gosec G505, CWE-327)

`internal/modules/auth/factors.go` uses HMAC-SHA-1 for TOTP codes. RFC 6238 specifies it, and authenticator apps expect it. HMAC-SHA-1 is not affected by SHA-1 collision attacks. Passwords use bcrypt, and sessions and API keys are stored as SHA-256 digests.

### Build-time script (`web/scripts/themes.mjs`)

It reads theme files from the repository and builds a regular expression from their token names when `npm run build` runs. It never handles user input and is not part of the image. It is now excluded from the scan.
