# quota_ for iPhone

A native SwiftUI read-only client for quota's existing frame API. No embedded
browser, no provider credentials, and no external runtime libraries.

## Build

Requires Xcode 16 or newer and iOS 17 or newer.

Open `ios/Quota.xcodeproj` in Xcode, choose your iPhone and configure signing
in the Quota target. Alternatively build without signing:

    xcodebuild -project ios/Quota.xcodeproj -scheme Quota -configuration Release -destination 'generic/platform=iOS' -derivedDataPath build/ios CODE_SIGNING_ALLOWED=NO build

The GitHub Actions iOS client workflow packages an unsigned IPA as an artifact.
An unsigned IPA needs signing (Xcode or a sideloading tool) before installation.
No release or signing credentials are required by the workflow.

## Connect

On a trusted LAN or VPN, start the collector on the server's own private IPv4:

    ./quota_ web --listen 192.168.219.111:8787 --no-auth

Use your actual server address. In the app, enter the base URL
`http://192.168.219.111:8787` and allow local network access when prompted.
Do not publicly expose this listener. For an authenticated deployment, use an
HTTPS URL with a trusted certificate and enter QUOTA_WEB_TOKEN in the app.
The optional token is saved in device-only Keychain; HTTP never sends a token.
Redirects are rejected. Public addresses require HTTPS. The app reads
/v1/frame only, so it needs no local AI command-line clients.

Portrait stacks the Dashboard panels; landscape requests the existing
two-column frame when the available width permits. Classic is intentionally
stacked at either orientation. The original server graph cells and colors
are rendered with native monospaced text. Unsupported private-use Nerd Font
icons are replaced with a one-cell asterisk. Very short viewports scroll,
with controls outside the scrollable frame. Landscape graph and provider panel
bottom borders align on an updated server. Controls and status use the same
monospaced font size as the frame. Full screen hides both bars, requests hidden
system overlays, and restores automatic lock on exit or backgrounding. An
offline indicator remains visible over cached data. Use the horizontal command row
to reach all commands (including server settings and share).

- 1/2: toggle five-hour and seven-day series independently
- 3: select AGY group
- d: Classic / Dashboard
- f: full-screen display (tap the frame to exit; auto-lock is disabled only while active)
- t/v: time range and used/remaining
- arrows / 0: pan / live
- r: refresh now
- e: share the current graph as plain text
- s: server settings

The foreground client polls every five seconds after each request, updates
on rotation and resumes on returning to the app. The last displayed frame
is retained on network errors; the collector itself still uses its own
interval. Background collection, widgets and notifications are not included.

Device and simulator runtime verification requires macOS/Xcode.
