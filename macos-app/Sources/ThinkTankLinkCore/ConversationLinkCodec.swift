import Foundation

public enum ConversationLinkKind: Equatable, Sendable {
    case webURL
    case fileURL
    case localPath
}

public struct DecodedFileLink: Equatable, Sendable {
    public let rawPath: String
    public let baseDir: String?
    public let allowRelative: Bool
    public let line: Int?
    public let column: Int?

    public init(
        rawPath: String,
        baseDir: String?,
        allowRelative: Bool,
        line: Int? = nil,
        column: Int? = nil
    ) {
        self.rawPath = rawPath
        self.baseDir = baseDir
        self.allowRelative = allowRelative
        self.line = line
        self.column = column
    }
}

/// Encodes local paths into the fail-safe `thinktank-file://open?...` internal scheme.
public enum ConversationLinkCodec {
    public static let scheme = "thinktank-file"
    public static let host = "open"

    public static func encodeLocalPath(
        rawPath: String,
        baseDir: String?,
        allowRelative: Bool,
        line: Int? = nil,
        column: Int? = nil
    ) -> URL? {
        var components = URLComponents()
        components.scheme = scheme
        components.host = host

        var items: [URLQueryItem] = [URLQueryItem(name: "raw", value: rawPath)]
        if allowRelative, let baseDir, !baseDir.isEmpty {
            items.append(URLQueryItem(name: "base", value: baseDir))
        }
        items.append(URLQueryItem(name: "allowRelative", value: allowRelative ? "1" : "0"))
        if let line {
            items.append(URLQueryItem(name: "line", value: String(line)))
        }
        if let column {
            items.append(URLQueryItem(name: "col", value: String(column)))
        }
        components.queryItems = items
        return components.url
    }

    public static func decode(_ url: URL) -> DecodedFileLink? {
        guard url.scheme == scheme,
              url.host == host,
              let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let items = components.queryItems else {
            return nil
        }

        var raw: String?
        var base: String?
        var allowRelative = false
        var line: Int?
        var column: Int?

        for item in items {
            switch item.name {
            case "raw":
                raw = item.value
            case "base":
                base = item.value
            case "allowRelative":
                let value = item.value?.lowercased()
                allowRelative = value == "1" || value == "true"
            case "line":
                line = item.value.flatMap(Int.init)
            case "col":
                column = item.value.flatMap(Int.init)
            default:
                break
            }
        }

        guard let raw else { return nil }
        return DecodedFileLink(
            rawPath: raw,
            baseDir: base,
            allowRelative: allowRelative,
            line: line,
            column: column
        )
    }
}
