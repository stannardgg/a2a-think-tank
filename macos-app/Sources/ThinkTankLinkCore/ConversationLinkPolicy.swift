import Foundation

public struct FileInspection: Equatable, Sendable {
    public let exists: Bool
    public let isDirectory: Bool
    public let isPackage: Bool
    public let isApplication: Bool
    public let isExecutable: Bool

    public init(
        exists: Bool,
        isDirectory: Bool = false,
        isPackage: Bool = false,
        isApplication: Bool = false,
        isExecutable: Bool = false
    ) {
        self.exists = exists
        self.isDirectory = isDirectory
        self.isPackage = isPackage
        self.isApplication = isApplication
        self.isExecutable = isExecutable
    }
}

public protocol FileInspecting: Sendable {
    func inspect(absolutePath: String) -> FileInspection
}

public enum LinkRouteDecision: Equatable, Sendable {
    case openInChrome(URL)
    case openWithSystemDefault(URL)
    case openDirectoryInFinder(URL)
    case revealInFinder(URL)
    case revealInFinderWithSafetyNotice(URL, message: String)
    case blockedRelativePath(rawPath: String, message: String)
    case blockedUnsupportedScheme(scheme: String, rawURL: String, message: String)
    case notFound(resolvedPath: String, message: String)
}

/// Pure routing policy: maps a clicked URL to a deterministic, safety-guarded decision.
public enum ConversationLinkPolicy {
    public static let safetyNoticeMessage = "出于安全考虑，已在 Finder 中定位该可执行文件（未直接运行）"

    private static let localHTMLExtensions: Set<String> = ["html", "htm", "xhtml"]

    private static let highRiskExtensions: Set<String> = [
        "app", "command", "tool", "sh", "bash", "zsh", "csh", "fish",
        "pkg", "mpkg", "dmg", "scpt", "scptd", "applescript",
        "workflow", "action", "osax", "prefpane", "qlgenerator", "kext",
        "jar", "exe", "bat", "cmd", "msi", "ps1", "pyz", "run", "out", "bin"
    ]

    private static let trailingLocationSuffixRegex = try! NSRegularExpression(
        pattern: "(?::\\d+(?::\\d+)?|#L\\d+(?:-L?\\d+)?)$"
    )

    public static func decide(
        url: URL,
        optionKeyHeld: Bool,
        homeDirectory: String,
        inspector: any FileInspecting
    ) -> LinkRouteDecision {
        guard let rawScheme = url.scheme, !rawScheme.isEmpty else {
            return .blockedUnsupportedScheme(
                scheme: "",
                rawURL: url.absoluteString,
                message: "已拦截不支持的链接协议："
            )
        }
        let scheme = rawScheme.lowercased()

        switch scheme {
        case "http", "https":
            return .openInChrome(url)
        case "mailto":
            return .openWithSystemDefault(url)
        case "file":
            return decideLocalFile(
                rawPath: url.path,
                baseDir: nil,
                allowRelative: false,
                optionKeyHeld: optionKeyHeld,
                homeDirectory: homeDirectory,
                inspector: inspector
            )
        case ConversationLinkCodec.scheme:
            guard let decoded = ConversationLinkCodec.decode(url) else {
                return .blockedUnsupportedScheme(
                    scheme: scheme,
                    rawURL: url.absoluteString,
                    message: "已拦截不支持的链接协议：\(scheme)"
                )
            }
            return decideLocalFile(
                rawPath: decoded.rawPath,
                baseDir: decoded.baseDir,
                allowRelative: decoded.allowRelative,
                optionKeyHeld: optionKeyHeld,
                homeDirectory: homeDirectory,
                inspector: inspector
            )
        default:
            return .blockedUnsupportedScheme(
                scheme: scheme,
                rawURL: url.absoluteString,
                message: "已拦截不支持的链接协议：\(scheme)"
            )
        }
    }

    // MARK: - Local file decision

    private static func decideLocalFile(
        rawPath inputPath: String,
        baseDir: String?,
        allowRelative: Bool,
        optionKeyHeld: Bool,
        homeDirectory: String,
        inspector: any FileInspecting
    ) -> LinkRouteDecision {
        // Step 1: trim & unwrap nested file:// prefixes.
        var rawPath = inputPath.trimmingCharacters(in: .whitespacesAndNewlines)
        if rawPath.lowercased().hasPrefix("file://"), let nested = URL(string: rawPath), nested.scheme?.lowercased() == "file" {
            rawPath = nested.path
        }

        // Relative path without workspace context (e.g. QASuiteView): block, never fall back to ~.
        let isAbsolute = rawPath.hasPrefix("/")
        let isTilde = rawPath.hasPrefix("~")
        if !isAbsolute && !isTilde && !allowRelative {
            return .blockedRelativePath(
                rawPath: rawPath,
                message: "当前视图缺少操作空间上下文，已拦截相对路径的直接打开：\(abbreviate(rawPath))"
            )
        }

        // Step 2: resolve and look up literal path first (protects filenames such as capture_12:30.png).
        let literalPath = resolvePath(rawPath, baseDir: baseDir, homeDirectory: homeDirectory)
        var resolvedPath = literalPath
        var inspection = inspector.inspect(absolutePath: literalPath)
        if !inspection.exists, let stripped = strippingLocationSuffix(literalPath) {
            let strippedInspection = inspector.inspect(absolutePath: stripped)
            if strippedInspection.exists {
                resolvedPath = stripped
                inspection = strippedInspection
            }
        }

        guard inspection.exists else {
            return .notFound(
                resolvedPath: resolvedPath,
                message: "文件或目录不存在：\(abbreviate(resolvedPath))"
            )
        }

        let resolvedURL = URL(fileURLWithPath: resolvedPath)

        // Step 3: Option-click always reveals in Finder.
        if optionKeyHeld {
            return .revealInFinder(resolvedURL)
        }

        // Step 4: Plain directories open in Finder (Unix directories carry the +x traversal bit,
        // so this MUST be checked before the executable guard).
        if inspection.isDirectory && !inspection.isPackage {
            return .openDirectoryInFinder(resolvedURL)
        }

        let ext = (resolvedPath as NSString).pathExtension.lowercased()

        // Step 5: Local HTML files open in Chrome.
        if !inspection.isDirectory && localHTMLExtensions.contains(ext) {
            return .openInChrome(resolvedURL)
        }

        // Step 6: High-risk / executable guard.
        if inspection.isApplication
            || highRiskExtensions.contains(ext)
            || (!inspection.isDirectory && !inspection.isPackage && inspection.isExecutable) {
            return .revealInFinderWithSafetyNotice(resolvedURL, message: safetyNoticeMessage)
        }

        // Step 7: Ordinary files and safe document packages open with the system default app.
        return .openWithSystemDefault(resolvedURL)
    }

    private static func resolvePath(_ rawPath: String, baseDir: String?, homeDirectory: String) -> String {
        if rawPath == "~" {
            return standardize(homeDirectory)
        }
        if rawPath.hasPrefix("~/") {
            let expanded = homeDirectory + String(rawPath.dropFirst(1))
            return standardize(expanded)
        }
        if rawPath.hasPrefix("/") {
            return standardize(rawPath)
        }
        let base: String
        if let baseDir, !baseDir.isEmpty {
            base = baseDir
        } else {
            base = homeDirectory
        }
        let joined = (base as NSString).appendingPathComponent(rawPath)
        return standardize(joined)
    }

    private static func standardize(_ path: String) -> String {
        URL(fileURLWithPath: path).standardizedFileURL.path
    }

    private static func strippingLocationSuffix(_ path: String) -> String? {
        let ns = path as NSString
        let full = NSRange(location: 0, length: ns.length)
        guard let match = trailingLocationSuffixRegex.firstMatch(in: path, range: full),
              match.range.location > 0 else {
            return nil
        }
        return ns.substring(to: match.range.location)
    }

    private static func abbreviate(_ path: String, limit: Int = 48) -> String {
        guard path.count > limit else { return path }
        let head = path.prefix(22)
        let tail = path.suffix(20)
        return "\(head)…\(tail)"
    }
}
