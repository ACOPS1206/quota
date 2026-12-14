import Foundation
import Security

struct CellRun: Decodable {
    let text: String
    let color: String
    let bold: Bool

    enum CodingKeys: String, CodingKey {
        case text = "Text", color = "Color", bold = "Bold"
    }

    // Server Nerd Font icons use the private-use areas. iOS has no Nerd Font
    // by default. Substitute exactly one character cell for each such glyph.
    var visibleText: String {
        String(String.UnicodeScalarView(text.unicodeScalars.map { scalar in
            let n = scalar.value
            if (0xE000...0xF8FF).contains(n) ||
                (0xF0000...0xFFFFD).contains(n) ||
                (0x100000...0x10FFFD).contains(n) {
                return Unicode.Scalar(0x2A)!
            }
            return scalar
        }))
    }
}

struct QuotaFrame: Decodable {
    let lines: [[CellRun]]
    let graph: [[CellRun]]
    let layout: String
    let style: String?
    let group: Int
    let groups: Int
    let end: Int64
    let live: Bool
    let demo: Bool
    let collecting: Bool
    let nextRefresh: Int64

    enum CodingKeys: String, CodingKey {
        case lines, graph, layout, style, group, groups, end, live, demo, collecting
        case nextRefresh = "next_refresh"
    }

    // Go encodes an empty slice of text runs as null, not [].
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        lines = try c.decode([[CellRun]?].self, forKey: .lines).map { $0 ?? [] }
        graph = try c.decode([[CellRun]?].self, forKey: .graph).map { $0 ?? [] }
        layout = try c.decode(String.self, forKey: .layout)
        style = try c.decodeIfPresent(String.self, forKey: .style)
        group = try c.decode(Int.self, forKey: .group)
        groups = try c.decode(Int.self, forKey: .groups)
        end = try c.decode(Int64.self, forKey: .end)
        live = try c.decode(Bool.self, forKey: .live)
        demo = try c.decode(Bool.self, forKey: .demo)
        collecting = try c.decode(Bool.self, forKey: .collecting)
        nextRefresh = try c.decode(Int64.self, forKey: .nextRefresh)
    }

    var graphText: String {
        graph.map { $0.map(\.visibleText).joined() }.joined(separator: "\n")
    }
}

enum ClientError: LocalizedError {
    case invalidAddress, insecureAddress, insecureToken, credentials(OSStatus)
    case badResponse, http(Int), oversized

    var errorDescription: String? {
        switch self {
        case .invalidAddress: return "Enter a valid HTTP or HTTPS server URL without credentials or query."
        case .insecureAddress: return "HTTP is limited to private IPv4 addresses. Use HTTPS elsewhere."
        case .insecureToken: return "HTTPS is required when a token is configured."
        case .credentials(let status): return "Keychain operation failed (\(status))."
        case .badResponse: return "Invalid quota frame. Update your quota server."
        case .http(let status): return status == 401 ? "Authentication failed (401)." : "Server returned HTTP \(status)."
        case .oversized: return "Server response exceeds 4 MiB."
        }
    }
}

struct Connection: Hashable {
    let url: URL
    let token: String

    init(address: String, token: String) throws {
        let address = address.trimmingCharacters(in: .whitespacesAndNewlines)
        guard token.unicodeScalars.allSatisfy({ (33...126).contains($0.value) }) else {
            throw ClientError.invalidAddress
        }
        guard let u = URLComponents(string: address),
              let scheme = u.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let host = u.host, !host.isEmpty, u.user == nil, u.password == nil,
              u.query == nil, u.fragment == nil,
              u.port.map({ (1...65535).contains($0) }) ?? true,
              let url = u.url else { throw ClientError.invalidAddress }
        if scheme == "http" {
            guard token.isEmpty else { throw ClientError.insecureToken }
            guard Self.isPrivateIPv4(host) else { throw ClientError.insecureAddress }
        }
        self.url = url
        self.token = token
    }

    static func isPrivateIPv4(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return false }
        let numbers = parts.compactMap { part -> Int? in
            guard let n = Int(part), (0...255).contains(n), String(n) == part else { return nil }
            return n
        }
        guard numbers.count == 4 else { return false }
        return numbers[0] == 10 ||
            (numbers[0] == 172 && (16...31).contains(numbers[1])) ||
            (numbers[0] == 192 && numbers[1] == 168)
    }
}

enum Credentials {
    private static let service = "dev.acops.quota.ios.server"
    private static func query(_ address: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: address]
    }

    static func read(_ address: String) -> String {
        var q = query(address)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &result) == errSecSuccess,
              let data = result as? Data else { return "" }
        return String(data: data, encoding: .utf8) ?? ""
    }

    static func save(_ token: String, for address: String) throws {
        let q = query(address)
        if token.isEmpty {
            let status = SecItemDelete(q as CFDictionary)
            guard status == errSecSuccess || status == errSecItemNotFound else {
                throw ClientError.credentials(status)
            }
            return
        }
        let data = Data(token.utf8)
        let status = SecItemUpdate(q as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        if status == errSecSuccess { return }
        guard status == errSecItemNotFound else { throw ClientError.credentials(status) }
        var item = q
        item[kSecValueData as String] = data
        item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        let added = SecItemAdd(item as CFDictionary, nil)
        guard added == errSecSuccess else { throw ClientError.credentials(added) }
    }
}

struct FrameQuery: Hashable {
    let cols: Int
    let rows: Int
    let periods: Int
    let group: Int
    let range: Int
    let remaining: Bool
    let end: Int64
    let classic: Bool
}

private final class NoRedirect: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

enum QuotaAPI {
    private static let session: URLSession = {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 10
        configuration.timeoutIntervalForResource = 15
        configuration.requestCachePolicy = .reloadIgnoringLocalCacheData
        configuration.httpCookieStorage = nil
        configuration.urlCredentialStorage = nil
        return URLSession(configuration: configuration, delegate: NoRedirect(), delegateQueue: nil)
    }()

    static func frame(connection: Connection, query: FrameQuery) async throws -> QuotaFrame {
        guard var u = URLComponents(url: connection.url.appendingPathComponent("v1/frame"),
                                    resolvingAgainstBaseURL: false) else {
            throw ClientError.invalidAddress
        }
        u.queryItems = [
            URLQueryItem(name: "cols", value: String(query.cols)),
            URLQueryItem(name: "rows", value: String(query.rows)),
            URLQueryItem(name: "periods", value: String(query.periods)),
            URLQueryItem(name: "group", value: String(query.group)),
            URLQueryItem(name: "range", value: String(query.range)),
            URLQueryItem(name: "mode", value: query.remaining ? "remaining" : "used"),
            URLQueryItem(name: "end", value: String(query.end)),
            URLQueryItem(name: "style", value: query.classic ? "classic" : "dashboard")
        ]
        guard let url = u.url else { throw ClientError.invalidAddress }
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if !connection.token.isEmpty {
            request.setValue("Bearer " + connection.token, forHTTPHeaderField: "Authorization")
        }
        let (bytes, response) = try await session.bytes(for: request)
        guard let http = response as? HTTPURLResponse else { throw ClientError.badResponse }
        guard http.statusCode == 200 else { throw ClientError.http(http.statusCode) }
        let limit = 4 * 1024 * 1024
        guard http.expectedContentLength <= Int64(limit) else { throw ClientError.oversized }
        var data = Data()
        for try await byte in bytes {
            guard data.count < limit else { throw ClientError.oversized }
            data.append(byte)
        }
        do {
            let frame = try JSONDecoder().decode(QuotaFrame.self, from: data)
            guard !frame.lines.isEmpty, frame.lines.count <= 300, frame.graph.count <= 300,
                  (0...10000).contains(frame.groups), (0...10000).contains(frame.group),
                  (frame.lines + frame.graph).allSatisfy({ $0.reduce(0) { $0 + $1.text.count } <= 220 }) else {
                throw ClientError.badResponse
            }
            return frame
        } catch {
            throw ClientError.badResponse
        }
    }
}
