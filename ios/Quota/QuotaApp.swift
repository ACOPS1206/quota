import SwiftUI
import UIKit

@main
struct QuotaApp: App {
    var body: some Scene {
        WindowGroup {
            QuotaScreen()
                .preferredColorScheme(.dark)
        }
    }
}

private let terminalBackground = Color(red: 30.0/255, green: 30.0/255, blue: 46.0/255)
private let terminalForeground = Color(red: 205.0/255, green: 214.0/255, blue: 244.0/255)
private let terminalAccent = Color(red: 203.0/255, green: 166.0/255, blue: 247.0/255)

private extension Color {
    init(terminalHex hex: String) {
        guard hex.count == 7, hex.first == "#",
              let rgb = UInt32(hex.dropFirst(), radix: 16) else {
            self = terminalForeground
            return
        }
        self.init(red: Double((rgb >> 16) & 255)/255,
                  green: Double((rgb >> 8) & 255)/255,
                  blue: Double(rgb & 255)/255)
    }
}

private struct PollKey: Hashable {
    let connection: Connection?
    let query: FrameQuery
    let generation: Int
    let active: Bool
}

struct QuotaScreen: View {
    @Environment(\.scenePhase) private var scenePhase
    @AppStorage("quota.server") private var server = ""
    @AppStorage("quota.classic") private var classic = false
    @State private var connection: Connection?
    @State private var frame: QuotaFrame?
    @State private var periods = 3
    @State private var group = 0
    @State private var range = 0
    @State private var remaining = true
    @State private var end: Int64 = 0
    @State private var refresh = 0
    @State private var updated: Date?
    @State private var failure: String?
    @State private var showSettings = false
    @State private var loaded = false
    @State private var fullScreen = false

    private let spans: [Int64] = [3600, 21600, 86400, 604800]
    private let rangeNames = ["1h", "6h", "24h", "7d"]

    var body: some View {
        GeometryReader { geometry in
            // Geometry rather than device orientation: works with rotation,
            // safe-area insets, smaller iPhones and larger displays.
            let landscape = geometry.size.width > geometry.size.height
            let availableWidth = max(1, geometry.size.width - 16)
            // Fit the standard 27-row dashboard in landscape, including its
            // bottom border. Full screen gives the frame the controls' space.
            // The same font size is used in the frame and command/status bars.
            let chromeHeight: CGFloat = fullScreen ? 0 : 64
            let frameHeight = max(1, geometry.size.height - chromeHeight - 16)
            let reference = UIFont.monospacedSystemFont(ofSize: 10, weight: .regular)
            let fitSize = (frameHeight / 27 - 2) * 10 / reference.lineHeight
            let fontSize: CGFloat = landscape
                ? max(8, min(fullScreen ? 12 : 10, fitSize))
                : max(9, min(13, availableWidth / 33))
            let font = UIFont.monospacedSystemFont(ofSize: fontSize, weight: .regular)
            let cellWidth = ("0" as NSString).size(withAttributes: [.font: font]).width
            let lineHeight = ceil(font.lineHeight) + 1
            let cols = max(32, min(180, Int(availableWidth / max(1, cellWidth))))
            // The server uses the cols/rows ratio to choose its two-column
            // Dashboard. Account for the current chrome instead of reserving
            // command-bar space when it is hidden.
            let measuredRows = max(16, min(100, Int(frameHeight / lineHeight)))
            let rows = landscape ? min(measuredRows, max(16, cols / 2)) : measuredRows
            let query = FrameQuery(cols: cols, rows: rows, periods: periods,
                                   group: group, range: range, remaining: remaining,
                                   end: end, classic: classic)
            let key = PollKey(connection: connection, query: query,
                              generation: refresh, active: scenePhase == .active)
            VStack(spacing: 0) {
                if let frame {
                    ScrollView([.vertical, .horizontal]) {
                        TerminalFrame(lines: frame.lines, fontSize: fontSize, lineHeight: lineHeight)
                            .padding(8)
                            .frame(minWidth: geometry.size.width, alignment: .topLeading)
                    }
                    .defaultScrollAnchor(.topLeading)
                    .overlay(alignment: .topTrailing) {
                        if fullScreen && failure != nil {
                            Text("OFFLINE / cached")
                                .font(.system(size: fontSize, design: .monospaced))
                                .foregroundStyle(.orange)
                                .padding(4)
                                .background(terminalBackground)
                        }
                    }
                } else {
                    VStack(alignment: .leading, spacing: 14) {
                        Text("quota_").font(.system(size: 24, weight: .bold, design: .monospaced))
                        Text(connection == nil ? "NO SERVER CONFIGURED" : "CONNECTING...")
                            .foregroundStyle(terminalAccent)
                        Text(failure ?? "Read-only quota API client.")
                            .foregroundStyle(terminalForeground.opacity(0.8))
                        Button("[ configure server ]") { showSettings = true }
                            .tint(terminalAccent)
                    }
                    .font(.system(size: 13, design: .monospaced))
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                    .padding(20)
                }
                if !fullScreen {
                    controls(fontSize: fontSize)
                    statusLine(fontSize: fontSize, lineHeight: lineHeight)
                }
            }
            .contentShape(Rectangle())
            .simultaneousGesture(TapGesture().onEnded {
                if fullScreen { fullScreen = false }
            }, including: fullScreen ? .all : .none)
            .accessibilityAction(named: Text("Exit full screen")) {
                fullScreen = false
            }
            .task(id: key) { await poll(key) }
        }
        .background(terminalBackground.ignoresSafeArea())
        .foregroundStyle(terminalForeground)
        .statusBarHidden(fullScreen)
        .persistentSystemOverlays(fullScreen ? .hidden : .automatic)
        .onChange(of: fullScreen) { _, _ in updateIdleTimer() }
        .onChange(of: scenePhase) { _, _ in updateIdleTimer() }
        .onChange(of: showSettings) { _, _ in updateIdleTimer() }
        .onDisappear { UIApplication.shared.isIdleTimerDisabled = false }
        .onAppear {
            updateIdleTimer()
            guard !loaded else { return }
            loaded = true
            if !server.isEmpty {
                do {
                    connection = try Connection(address: server, token: Credentials.read(server))
                } catch {
                    failure = error.localizedDescription
                }
            }
            if connection == nil { showSettings = true }
        }
        .sheet(isPresented: $showSettings) {
            SettingsScreen(address: server, token: connection?.token ?? "") { newConnection in
                let normalized = newConnection.url.absoluteString
                try Credentials.save(newConnection.token, for: normalized)
                if server != normalized && !server.isEmpty {
                    // Remove the previous server's token only after saving the new one.
                    try? Credentials.save("", for: server)
                }
                server = normalized
                connection = newConnection
                frame = nil
                updated = nil
                failure = nil
                group = 0
                end = 0
                refresh &+= 1
            }
            .preferredColorScheme(.dark)
        }
    }

    // Keep the display awake only during an active foreground full-screen
    // session. Restore the system auto-lock behavior when leaving it.
    private func updateIdleTimer() {
        UIApplication.shared.isIdleTimerDisabled =
            fullScreen && scenePhase == .active && !showSettings
    }

    private func controls(fontSize: CGFloat) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 5) {
                command("1 · 5h", fontSize: fontSize, selected: periods & 1 != 0) { periods ^= 1 }
                command("2 · 7d", fontSize: fontSize, selected: periods & 2 != 0) { periods ^= 2 }
                command("3 AGY", fontSize: fontSize) {
                    if let frame, frame.groups > 0 { group = (frame.group + 1) % frame.groups }
                }
                command("d " + (classic ? "Classic" : "Dashboard"), fontSize: fontSize) { classic.toggle() }
                if frame != nil {
                    command("f Full", fontSize: fontSize) { fullScreen = true }
                        .accessibilityHint("Hides controls and keeps the display awake. Tap the frame to exit.")
                }
                command("t " + rangeNames[range], fontSize: fontSize) { range = (range + 1) % 4; end = 0 }
                command("v " + (remaining ? "LEFT" : "USED"), fontSize: fontSize) { remaining.toggle() }
                command("←", fontSize: fontSize) { pan(-1) }
                command("→", fontSize: fontSize) { pan(1) }
                command("0 Live", fontSize: fontSize, selected: end == 0) { end = 0 }
                command("r Update", fontSize: fontSize) { refresh &+= 1 }
                if let frame, !frame.graph.isEmpty {
                    ShareLink(item: frame.graphText) {
                        controlLabel("e Share", fontSize: fontSize, selected: false)
                    }.buttonStyle(.plain)
                }
                command("s Server", fontSize: fontSize) { showSettings = true }
            }
            .padding(.horizontal, 8)
        }
        .frame(height: 44)
        .background(terminalBackground)
        .environment(\.dynamicTypeSize, .medium)
    }

    private func controlLabel(_ title: String, fontSize: CGFloat, selected: Bool) -> some View {
        Text("[" + title + "]")
            .font(.system(size: fontSize, weight: .regular, design: .monospaced))
            .foregroundStyle(selected ? terminalBackground : terminalAccent)
            .padding(.horizontal, 3)
            .padding(.vertical, 2)
            .background(selected ? terminalAccent : Color.clear)
            // Preserve a usable tap target without a giant colored rectangle.
            .frame(minHeight: 44)
            .contentShape(Rectangle())
    }

    private func command(_ title: String, fontSize: CGFloat, selected: Bool = false,
                         action: @escaping () -> Void) -> some View {
        Button(action: action) { controlLabel(title, fontSize: fontSize, selected: selected) }
            .buttonStyle(.plain)
            .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func statusLine(fontSize: CGFloat, lineHeight: CGFloat) -> some View {
        HStack(spacing: 6) {
            Text(failure != nil ? "OFFLINE" : frame?.demo == true ? "DEMO" : end == 0 ? "LIVE" : "HISTORY")
                .foregroundStyle(failure == nil ? terminalAccent : .orange)
            if let frame {
                Text(frame.layout.uppercased())
                if frame.collecting { Text("collecting…") }
                else if frame.nextRefresh > 0 {
                    Text("next " + Date(timeIntervalSince1970: Double(frame.nextRefresh)).formatted(date: .omitted, time: .shortened))
                }
            }
            if let failure { Text(failure).lineLimit(1) }
            Spacer(minLength: 0)
            if let updated { Text(updated.formatted(date: .omitted, time: .standard)) }
            Text("5s")
        }
        .font(.system(size: fontSize, design: .monospaced))
        .foregroundStyle(terminalForeground.opacity(0.7))
        .lineLimit(1)
        .padding(.horizontal, 8)
        .frame(height: lineHeight + 4)
        .environment(\.dynamicTypeSize, .medium)
        .accessibilityLabel(failure ?? "Quota connection status")
    }

    private func pan(_ direction: Int64) {
        let now = Int64(Date().timeIntervalSince1970)
        let span = spans[range]
        let base = frame?.live == false ? (frame?.end ?? end) : (end == 0 ? now : end)
        let target = max(now - 604800 + span, min(now, base + direction * span / 4))
        end = target >= now ? 0 : target
    }

    @MainActor
    private func poll(_ key: PollKey) async {
        guard key.active, let connection = key.connection else { return }
        while !Task.isCancelled {
            do {
                let newFrame = try await QuotaAPI.frame(connection: connection, query: key.query)
                try Task.checkCancellation()
                guard self.connection == connection else { return }
                frame = newFrame
                failure = nil
                updated = Date()
            } catch {
                guard !Task.isCancelled, self.connection == connection else { return }
                // Preserve the last complete frame when the server goes offline.
                failure = error.localizedDescription
            }
            do { try await Task.sleep(for: .seconds(5)) } catch { return }
        }
    }
}

private struct TerminalFrame: View {
    let lines: [[CellRun]]
    let fontSize: CGFloat
    let lineHeight: CGFloat

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(lines.indices, id: \.self) { i in
                Text(attributed(lines[i]))
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .frame(height: lineHeight, alignment: .topLeading)
                    .accessibilityLabel(lines[i].map(\.visibleText).joined())
            }
        }
        .fixedSize(horizontal: true, vertical: false)
        .environment(\.dynamicTypeSize, .medium)
        .textSelection(.disabled)
    }

    private func attributed(_ runs: [CellRun]) -> AttributedString {
        var line = AttributedString()
        for run in runs {
            var segment = AttributedString(run.visibleText)
            segment.font = .system(size: fontSize, weight: run.bold ? .bold : .regular, design: .monospaced)
            segment.foregroundColor = Color(terminalHex: run.color)
            line += segment
        }
        return line
    }
}

private struct SettingsScreen: View {
    @Environment(\.dismiss) private var dismiss
    @State var address: String
    @State var token: String
    let onSave: (Connection) throws -> Void
    @State private var error: String?

    init(address: String, token: String, onSave: @escaping (Connection) throws -> Void) {
        _address = State(initialValue: address)
        _token = State(initialValue: token)
        self.onSave = onSave
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Quota server") {
                    TextField("http://192.168.219.111:8787", text: $address)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    SecureField("Bearer token (optional)", text: $token)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
                Section {
                    Text("Use the exact private IPv4 address for trusted LAN or VPN access. Use HTTPS for token authentication. Tokens are stored in Keychain; no provider credentials are required.")
                    if let error { Text(error).foregroundStyle(.orange) }
                }
            }
            .navigationTitle("quota_ / server")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        do {
                            let connection = try Connection(address: address, token: token)
                            try onSave(connection)
                            dismiss()
                        } catch {
                            self.error = error.localizedDescription
                        }
                    }
                }
            }
        }
    }
}
