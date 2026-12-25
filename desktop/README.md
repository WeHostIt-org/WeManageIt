# WeManageIt Desktop

The native WeManageIt client for Windows, macOS and Linux, written in Rust
with [Slint](https://slint.dev). It is not a webview: it talks to WeManageIt
Core through the same public API as the web app and the Rust client
(`clients/rust`), and draws its own Graphite UI.

## Layout

| Path | What it is |
| --- | --- |
| `app/` | The `wemanageit-desktop` binary: the Slint UI sources (`app/ui`, compiled by `crates/ui`) and the glue in `app/src`. |
| `crates/core` | Server checks, browser sign-in (PKCE), live updates and settings. No UI. |
| `crates/platform` | The OS: the keychain, the loopback sign-in listener, opening the browser, and checking signed updates. |
| `crates/terminal` | The terminal emulator (alacritty_terminal) and the `wmi.terminal.v1` transport. |
| `crates/ui` | Compiles the Slint UI in `app/ui` (its build script); the app re-exports it. On its own so an edit to the app's Rust does not recompile the generated UI code. |
| `packaging/` | The `.desktop` entry, the Windows installer (wixl), the macOS `Info.plist` and the app's icons. |
| `ci/` | AppImage and smoke-test scripts the pipeline runs. |
| `app/src/webview.rs`, `webpage.rs` | Web pages in the window: the web view, the `wmi` scheme that passes the page's requests to Core with the session, and the event-stream bridge. |
| `tools/theme` | `go run ./desktop/tools/theme` regenerates `app/ui/theme/graphite.slint` from `web/src/graphite.css`. Every other size, color and font the UI uses is a token in `app/ui/theme/tokens.slint`, with values taken from the web app. |

## Building

You need Rust 1.82 or later. On Linux, also `libfontconfig-dev`,
`libxkbcommon-dev`, `libdbus-1-dev`, `libwebkit2gtk-4.1-dev`, `libgtk-3-dev`
and `pkg-config`. The Windows (GNU) build loads `WebView2Loader.dll` at
start: copy it from `webview2-com-sys-<version>/x64/` in the Cargo registry
beside the built `.exe` (the pipeline and the installer do this).

```bash
cd desktop
cargo run -p wemanageit-desktop
```

`--demo connect|password|wait|shell|terminal|executions|stepup|server|images|stack|compose|infra|updates|host|hardware|monitoring|kubernetes|templates|servicemap|backups|restore|status|incident|oncall|changes|approvals|fleets|vulnerabilities|software|compliance|fail2ban|account|identity|procedures|runbooks|schedules|triggers|workers|checkouts|builds|runners|gitops|syncs|promotions|delivery|connections|storage|datatables|flows|dashboards|explore|metrics|logs|traces|profiles|rules|silences|slos|cost|shares|share-users|protocols|file-connections|incident-rules|inbound|incident-reports|incidents-overview|incident-settings|status-overview|vantage|status-settings|docker-sockets|uptime-import|notify-overview|notify-events|event-types|notify-sources|notify-routes|notify-templates|notify-add-ons|notify-settings|my-notifications|channels|subscribers|deliveries|marketplace|api|registries|git|webhooks|shared-configuration|import|workspace|folders|trash|workspace-settings|apps|ai-usage|pipelines|dependencies|http-routes|versions|resources|environments|activity|ingestion|telemetry-storage|correlations|snapshots|sites|web-views|inbox|alerts|about|search|appearance|date-time|sections|light` (a page name such as `identity:3` opens that tab of a list-and-detail page) shows a page with sample data and no
server; add `--exit-after 5 --screenshot out.png` to save a screenshot and
quit, `--light` to show it in the light theme, `--text-size large` or `--text-size largest` to show it at that text size, `--show-help` to show it with Help on, `--collapsed` to show the sidebar collapsed, `--hidden-sections` to hide some sample sections, `--help-open "<item>"` to open that item's help pop-up, `--search-detail minimal|basic|standard|detailed|full` to show search results at that level, `--as-of` to show a page whose Server state is five minutes old and `--waiting` to show Waiting For The Server, and `--easy-font` to show it in Lexend Exa.

In debug builds, `--test-core http://127.0.0.1:5180 --web-page /#Registries`
signs in to a local test server with the test session `desktop-test-session`
and opens a web page in the window, without a real sign-in or the settings
file. Slint's `--screenshot` cannot see the web view; capture the screen.

`tools/exit-check.ps1` (Windows) uses the same sign-in to check that the app
exits with a web-view page open: it quits after `-After` seconds and fails
if the process is still there `-Grace` seconds later. Run it for Scripts,
Boards, Content, Code and Preview after changing how the app shuts down.

### Faster local builds

Two opt-in settings make local dev builds much faster on Windows (GNU); they
are not in a committed config, so CI and the release build are unchanged:
dependencies and the generated UI (`crates/ui`) without debug info, and
rust-lld, shipped with the toolchain, instead of ld.bfd (linking the app drops
from minutes to seconds).

```bash
GCCLD="$(rustc --print sysroot)/lib/rustlib/x86_64-pc-windows-gnu/bin/gcc-ld"
cargo --config 'profile.dev.package."*".debug=false' \
  --config 'profile.dev.package.wmi-desktop-ui.debug=false' \
  --config "target.x86_64-pc-windows-gnu.rustflags=[\"-Clink-arg=-fuse-ld=lld\", \"-Clink-arg=-B$GCCLD\"]" \
  build -p wemanageit-desktop
```

Use the same flags for `clippy` and `test`; changing them rebuilds everything
once.

### Editing .slint files without compiling

A `.slint` edit recompiles the whole generated UI (several minutes). For layout
work, build once with Slint's live preview; the running app then reloads the
`.slint` files whenever one is saved, keeping its state and demo data:

```bash
SLINT_LIVE_PREVIEW=1 cargo build -p wemanageit-desktop --features slint/live-preview
SLINT_LIVE_PREVIEW=1 target/debug/wemanageit-desktop --demo shares+open
```

The feature adds `slint-interpreter` to `Cargo.lock`; restore the lock file
afterwards (`git checkout Cargo.lock`) and use a separate `CARGO_TARGET_DIR`,
so the normal build is not rebuilt. Start-up is slower, since the UI is
interpreted. Take final screenshots from a normal build. For a quick syntax
and type check of the UI alone, `slint-viewer --check app/ui/app.slint`
(`cargo install slint-viewer`) takes seconds.

## Sign-in and secrets

The app signs in through the browser: it opens `/desktop/authorize` on the
server with a PKCE challenge and listens on `127.0.0.1` for the answer, so it
never sees the password. Sessions and API keys are kept only in the OS
keychain (Windows Credential Manager, the macOS Keychain or the Secret
Service), never in the settings file or the logs.

**Sign In With Password** is also offered for local and directory accounts:
the user name and password, then an authenticator or recovery code when the
account has one. The password and code are sent once and cleared from the
form.

## Updates

After you sign in, and once a day, the app asks the server for the newest
release it knows of (`GET /api/desktop/release`). Core passes on its release
feed's signed manifest, and the installer itself, so the app works with a
private release project whose token stays in Core. The app checks the
manifest's signature with the release key it carries and keeps a download
only if its SHA-256 matches. An MSI or AppImage installs when the app quits;
a .dmg, .deb or .rpm is opened for you to install. `updateFeed` in the
settings file reads a public latest-release API directly instead, and
`noUpdateCheck: true` turns the check off.

The release job publishes the MSI and both AppImages with each release
(`scripts/release-desktop.sh`) and names them in the manifest's `desktop`
section, with the app's own version from `Cargo.toml`. Raise that version
for the app to offer an update.

## Installers

The `desktop-*` jobs in `.gitlab-ci.yml` build everything on Linux runners:

- `desktop-linux`: `.deb`, `.rpm` and AppImage for x86_64 and arm64.
- `desktop-windows`: the `.exe`, an `.msi` and a `.zip`, cross-compiled.
- `desktop-macos`: a universal `.dmg`; manual, and needs a runner tagged `macos`.
- `desktop-smoke`: starts every demo page under Xvfb on Ubuntu 24.04.
- `desktop-check`: rustfmt, clippy and the tests.

Linux builds need glibc 2.36 or newer. Installers are not signed yet.

## Notifications

New items in your notification inbox also appear as OS notifications. The
server decides what reaches the inbox (Settings › Notifications in the web
app), so the app shows everything that arrives there. On Linux, clicking one
opens WeManageIt in the browser.

## Icons

The app's own icon comes from the web's drawings: `node scripts/icons.mjs` in `web/` renders `packaging/icons/` (PNG sizes for the Linux packages, an `.ico` for the Windows program and installer, an `.icns` for macOS) and `app/icons/app/` (the window's icon for each edition). `app/build.rs` puts the `.ico` in the Windows program with MinGW's `windres`; a release build fails without it, a dev build only warns.

The sidebar and top bar use the web app's Lucide icons, written as SVG files into `app/icons/lucide/` from `web/node_modules/lucide-react` (the same version as the web). Lucide is under the ISC licence; its licence text is `app/icons/lucide/LICENSE`. `src/nav.rs` lists which page uses which icon.

## Fonts

The UI is set in Lexend, as the web app is, with Lexend Exa for the Easier-To-Read Font. The static TTFs (Regular, Medium, SemiBold and Bold) in `app/ui/fonts/lexend/` are the Lexend project's own, from `fonts/lexend/ttf` and `fonts/exa/ttf` in github.com/googlefonts/lexend at commit 7894f02; the web's variable WOFF2 files cannot be used, as Slint reads TTF and OTF. They are under the SIL Open Font License, in `app/ui/fonts/lexend/OFL.txt`. `app.slint` imports them, which embeds them in the binary and registers them when the window starts. The wordmark's Press Start 2P is in `app/ui/fonts/` with its own licence.
