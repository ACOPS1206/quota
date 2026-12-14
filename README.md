# quota_ v3.3 — responsive Web TUI and unified read API

Based on quota-go-v2, preserving the native Go TUI, comparison chart and 7-day retention.
Go 1.23+, Windows 10/11, macOS/Linux (stty on Unix). No external Go dependencies, CodexBar or direct vendor HTTP calls.

```
go build -o quota_ .
./quota_ --demo
./quota_
```

## Data sources
- Claude Code: collects the structured `usage_report` from
  `claude -p /usage --output-format stream-json --verbose`, without a model request.
  Requires a CLI version that emits that report (verified with 2.1.332).
  CLI authentication stays inside Claude Code; quota never reads credentials or parses
  localized usage text. CLI stderr and raw output are not logged or cached.
  The statusLine (`rate_limits`) remains an optional fallback: merge
  `{"statusLine":{"type":"command","command":"/absolute/path/to/quota_ claude-hook"}}`.
  If an existing status line is present, preserve it with a wrapper that tees the input.
  The hook stores only normalized quota data, not original stdin. Windows can be
  independently absent; expired windows are dropped by Claude Code. A partial hook
  snapshot does not imply that `/usage` has no data for the missing window.
  On lookup failure, the last observation is marked CACHED (with a diagnostic),
  or STALE after 15 minutes or a reported reset. Its timestamp is never refreshed.
  See the official [statusLine data and update behavior](https://code.claude.com/docs/en/statusline#available-data).
- Codex: `codex app-server`, `account/rateLimits/read`.
- Antigravity: `agy usage --json` (v1.5.22+).
The official CLIs may contact vendor servers. This is not an offline real-time quota monitor.
No API key is requested. Missing or stale values are not fabricated. Local token totals
formerly supplied by CodexBar are no longer collected. `--no-tokens` is a compatibility no-op.
Antigravity count-only credits are not plotted as percentages. Choose its model group with
3 then g; mean is shown only for equal known durations and overlapping 5-minute observations
from all three. Mean is descriptive, not pooled remaining capacity.

## Keys
1 toggles 5h, 2 toggles 7d, 3/g cycles AGY model groups, d toggles Classic/Dashboard,
t range 1h/6h/24h/7d, v used/left,
left/right or h/l pan by a quarter of the chosen span, 0 live, r refresh,
e capture the last displayed graph (ANSI, TXT, text-cell SVG, CSV, JSON), q quit.
The historical view stays fixed during refresh. Export writes a unique directory
in the working directory, permissions 0700/0600 on Unix; Windows uses inherited directory ACLs; only visible time-range observations
are exported, with no interpolation in CSV/JSON.

The export uses the exact graph lines from the last terminal render, not a new
plot or newer snapshot. `graph.ansi` preserves the original SGR colors and
characters (`cat graph.ansi` on Unix; `Get-Content -Raw -Encoding UTF8 graph.ansi` in PowerShell/Windows Terminal); `graph.txt` strips only SGR styling;
`graph.svg` renders those same text cells in a Catppuccin Mocha background,
using the original explicit foreground colors (xterm-256 colors use the
standard palette). The SVG is not an OS-level pixel screenshot: its font,
default colors and cell dimensions may differ from your terminal emulator.
No fonts are bundled. CSV/JSON are still available for data analysis.
Demo exports are explicitly separated by the `quota-demo-export-` directory
prefix and `demo: true` in JSON. No graph visible means no export.

History: new `native-history.json` under the previous `quota-tui` config directory;
old history.json is unchanged to prevent mixing different model/quota scopes.
`--history PATH` overrides the location; empty disables saving. Avoid simultaneous
instances sharing a history file. The Claude hook uses QUOTA_HOME (default ~/.local/state/quota_).
Separate accounts should use separate paths for both files. Data is retained at most
7 days in the graph; not retroactively retrieved. `--once` prints one snapshot.
`--interval 120s` changes the refresh interval.

Tests: `go test ./...`, `go vet ./...`. Actual signed-in CLIs, Windows and macOS not available
in the test environment; provider schemas are tested using synthetic JSON. No
Nerd Font dependency is introduced in this revision; the existing TUI layout is preserved.

## Windows / Linux / macOS builds

The same source builds for amd64 and arm64 on all three operating systems.
Windows uses native Console API virtual-terminal input/output, restores console
modes and code pages on exit, and uses LockFileEx for hook-cache synchronization.
Windows Terminal is recommended. PowerShell example:

    .\quota_windows_amd64.exe --demo
    .\quota_windows_amd64.exe

For Claude Code, merge a statusLine property into the existing settings.json.
For example, if the executable is placed in C:\Tools, the JSON value is:

    {"statusLine":{"type":"command","command":"C:/Tools/quota_windows_amd64.exe claude-hook"}}

Keep existing settings, and use the correct executable path. If the path contains
spaces, quote it within the command according to the shell used by Claude Code.
Codex and agy must be installed, signed in and visible on PATH in the same OS.
Windows .cmd/.bat launchers are supported on a best-effort basis; actual npm
wrapper processes and timeout behavior have not been tested on Windows.
If a provider is missing, it is marked unavailable/error rather than fabricated.
Separate Windows and WSL CLI installations and login sessions are not automatically
combined. WSL users should run the Linux binary inside WSL.

Linux example:

    chmod +x quota_linux_amd64
    ./quota_linux_amd64 --demo
    ./quota_linux_amd64

Use arm64 for ARM64 computers. On Linux/macOS the interactive terminal needs
/dev/tty and stty. Windows needs a VT-capable native console.
Default history path still follows os.UserConfigDir. The hook cache retains the
existing ~/.local/state/quota_ path on all platforms; QUOTA_HOME overrides it.
Windows file permissions are determined by the user's ACLs, not Unix chmod bits.

## Desktop API client

Run quota_ on macOS, Linux or Windows without any local provider CLI or login:

    ./quota_ --api http://192.168.219.101:8787

For faster polling, add --interval 10s (minimum 5s; default 60s). For a
single snapshot, add --once. The existing native TUI and capture keys work
with the server's normalized quota and seven-day history. The client only
GETs /v1/quota and /v1/history?range=3&end=0, never writes to the server or
the local history file. Failed requests retain the last snapshot as STALE.
It does not remotely trigger vendor refreshes. Demo servers remain marked DEMO.

For authenticated remote access, use HTTPS and set QUOTA_WEB_TOKEN in the
client environment. HTTP without a token is allowed for private IPs or
localhost; HTTP with a token is only allowed on loopback. Redirects are not
followed. Run the server in web mode first; it remains responsible for
local CLI collection. Normal local mode is unchanged.

## Mobile

A native iPhone client is available in [ios/](ios/README.md), with portrait and landscape support, Classic/Dashboard, period toggles, and local or authenticated HTTPS API connections. The iOS client workflow produces an unsigned IPA artifact. No Android APK is included. To view your live data on other devices, SSH into a
computer running the signed-in CLIs and run quota_ remotely (e.g. via an
existing VPN). A future mobile companion could read normalized quota data
from a private authenticated endpoint, without transferring provider credentials.
A native Android/Termux port is experimental and depends on CLI availability
on Android; desktop ARM64 Linux binaries are not claimed to be Android builds.

## v3.2 verification

Linux amd64: unit tests, go vet, interactive PTY demo, graph pan and export.
Linux arm64, Windows amd64/arm64 and macOS amd64/arm64: cross-compilation passed.
Windows amd64 test executable also compiled; not executed. No live provider
accounts, real Windows terminal, or macOS runtime available for testing.
All binaries are unsigned development builds.

## Web TUI (v3.3)

    go build -o quota_ .
    ./quota_ web --demo
    ./quota_ web

Open http://127.0.0.1:8787. The browser renders character cells and colors
from the Go collector/graph engine, without a Node build, CDN, images,
canvas or SVG UI. Narrow viewports stack provider panels above the graph;
wide viewports switch to two columns. Rotation and resize keep the selected
time viewport. Small screens may scroll. Use keyboard or text touch controls
for quota-period toggles, Antigravity group, history range, used/remaining,
history pan and ANSI capture. [1] toggles 5h (original uppercase C/X/A/M sample labels and dotted segments),
[2] toggles 7d (colored dotted lines without letter markers). Both are enabled by default.
At overlapping cells, 5h observation labels remain visible over weekly dots.
Colliding sample labels alternate in their original provider colors instead of
being replaced by +. Coincident dotted segments alternate colors too. A single
character cell still represents only one series at a time; history and export
observations are unchanged.
[3] or g cycles Antigravity model groups. Both periods use exact window
durations and separate means, with no lines across gaps longer than five
minutes. Native terminal and Web use the same period toggles and graph engine.
Press d to switch Classic (compact, no boxes) and Dashboard. The desktop
starts in Classic; use --style dashboard to change the initial layout.
The browser starts in Dashboard. The frame API accepts style=classic or dashboard.
Classic restores quota-go-v2's fixed provider/status columns, Session/Weekly
labels, 32-cell bars at desktop widths, compact colored graph legend, ten
plot rows at 120x30, relative live axis (-1h ... now), and original ANSI
216/121/111 provider colors. Dashboard uses the same chart styling with
responsive height. Pan retains absolute timestamps. The newer period toggles,
marker-free weekly dots and collision rotation remain available.
The browser polls frames every 5 seconds after each completed request, retries
failed requests, and refreshes immediately on returning to the tab or reconnecting.
Browsers may suspend background tabs. The status line distinguishes the last
frame update from the next server collection. The [r] command updates the frame;
collection uses its own interval (default 60 seconds). Claude's five_hour and
seven_day slots remain visible after a first valid observation even when one is
absent; missing values are shown as -- (null in the API), never estimated.
Claude Code is queried through `/usage` at each collection; statusLine supplies a fallback.

For consistent Nerd Font glyphs on mobile, supply a licensed local WOFF2:

    ./quota_ web --font /path/to/JetBrainsMonoNerdFontMono.woff2

No font file is bundled. Without one, the browser uses a local font or fallback.

### Private network / reverse proxy

Default listener: 127.0.0.1:8787. By default, a non-loopback bind requires
QUOTA_WEB_TOKEN with at least 16 characters. Use a VPN or HTTPS.
For a local HTTPS reverse proxy:

    export QUOTA_WEB_TOKEN="$(openssl rand -hex 32)"
    ./quota_ web --listen 127.0.0.1:8787

Configure the proxy to forward Authorization and serve HTTPS.
Browser Basic auth: username quota, password QUOTA_WEB_TOKEN.
API clients: Authorization: Bearer <token>.
Direct TLS: supply both --tls-cert and --tls-key.
Do not expose unencrypted HTTP to the public internet.

For a trusted LAN only, explicitly opt out of authentication:

    ./quota_ web --listen 192.168.219.101:8787 --no-auth

Replace the example IP with your machine’s LAN address and open that IP in the
browser. Unset QUOTA_WEB_TOKEN first if it is configured. This mode requires an
explicit RFC 1918 IPv4 bind (10/8, 172.16/12, or 192.168/16); wildcard, public,
loopback, hostname and IPv6 binds are rejected. HTTP requests must use the
bound IP as Host and originate from a private IPv4 TCP peer. Forwarding headers
are ignored. This is not a same-subnet firewall: use a firewall to restrict
clients to your trusted LAN. All read endpoints and historical usage are visible
without a password. Never port-forward, publicly proxy, or expose this mode via
DMZ; NAT or private reverse proxies can hide an external client’s actual IP.
Without --no-auth, the existing authentication policy remains unchanged.

### Unified read API

- GET /v1/quota and /v1/providers: normalized quota windows, observation
  timestamps, resets and states.
- GET /v1/history?range=0&end=0: series with observed used percentages.
  Range 0/1/2/3 = 1h/6h/24h/7d; end=0 is live.
- GET /v1/frame?cols=42&rows=40&periods=3&group=0&range=0&mode=remaining&end=0:
  colored character runs, separate graph capture, viewport and layout.
  periods is a bitmask (1=5h, 2=7d, 3=both/default, 0=none); group selects
  Antigravity group. Legacy provider/window queries without periods still work.
- GET /v1/health: service status.

All endpoints share the selected access policy. Read only. Remote ingestion, SSE,
native Android builds are not implemented yet. The iPhone client reads the existing frame API. The server collects
from locally signed-in CLIs. Do not use multiple writers for the same history
file. Demo does not save data. Web mode is not a remote command shell.

### v3.3 verification

12 Go tests passed, go vet passed, localhost HTTP demo exercised at narrow
and wide sizes. Actual browser/font rendering, real vendor credentials,
Windows/macOS v3.3 runtime and native iOS app have not been tested.
