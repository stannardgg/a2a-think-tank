import Foundation

public enum LinkDetectionMode: Sendable {
    case inlineMarkdown
    case codeBlock
    case plainText
}

public struct DetectedLinkMatch: Equatable, Sendable {
    public let range: Range<String.Index>
    public let url: URL
    public let kind: ConversationLinkKind

    public init(range: Range<String.Index>, url: URL, kind: ConversationLinkKind) {
        self.range = range
        self.url = url
        self.kind = kind
    }
}

/// Pure, deterministic link detection over conversation text.
/// Scans Pass 0 (existing markdown links) -> Pass 1 (inline code) -> Pass 2 (URLs) -> Pass 3 (quoted paths) -> Pass 4 (local paths).
public enum ConversationLinkDetector {
    public static let maxScanUTF8Bytes = 24_576

    // MARK: - Public API

    public static func normalizeWorkingDir(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        var path = (trimmed as NSString).expandingTildeInPath
        while path.count > 1 && path.hasSuffix("/") {
            path.removeLast()
        }
        guard !path.isEmpty else { return nil }
        return path
    }

    public static func makeExplicitArtifactPathLink(_ rawPath: String, workingDir: String?) -> URL? {
        let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let dir = normalizeWorkingDir(workingDir)
        let (_, line, column) = parseLocationSuffix(trimmed)
        return ConversationLinkCodec.encodeLocalPath(
            rawPath: trimmed,
            baseDir: dir,
            allowRelative: dir != nil,
            line: line,
            column: column
        )
    }

    public static func detect(
        in text: String,
        mode: LinkDetectionMode,
        workingDir: String?,
        checker: any FileExistenceChecking = CachedFileExistenceChecker.shared
    ) -> [DetectedLinkMatch] {
        guard !text.isEmpty else { return [] }
        let dir = normalizeWorkingDir(workingDir)
        let scanText = scanPrefix(of: text)
        let ns = scanText as NSString
        let full = NSRange(location: 0, length: ns.length)

        var occupied: [NSRange] = []
        var rawMatches: [RawLinkMatch] = []

        if mode == .inlineMarkdown {
            for match in backtickCodeRegex.matches(in: scanText, range: full) {
                let contentRange = match.range(at: 1)
                let trimmedRange = trimWhitespaceRange(ns, contentRange)
                guard trimmedRange.length > 0 else { continue }
                let trimmed = ns.substring(with: trimmedRange)
                if let link = matchInlineCodeSpan(trimmed, normalizedWorkingDir: dir, checker: checker) {
                    occupied.append(trimmedRange)
                    rawMatches.append(RawLinkMatch(range: trimmedRange, url: link.url, kind: link.kind))
                }
            }
        }

        let auto = runAutomaticPasses(
            text: scanText,
            mode: mode,
            normalizedWorkingDir: dir,
            checker: checker,
            occupiedInitial: occupied
        )
        rawMatches.append(contentsOf: auto)
        rawMatches.sort { $0.range.location < $1.range.location }

        return rawMatches.compactMap { match in
            guard let range = Range(match.range, in: text) else { return nil }
            return DetectedLinkMatch(range: range, url: match.url, kind: match.kind)
        }
    }

    public static func linkify(
        attributed: inout AttributedString,
        mode: LinkDetectionMode,
        workingDir: String?,
        checker: any FileExistenceChecking = CachedFileExistenceChecker.shared,
        styleLink: (inout AttributedString, Range<AttributedString.Index>, ConversationLinkKind) -> Void
    ) {
        let normalizedDir = normalizeWorkingDir(workingDir)
        let plain = String(attributed.characters)
        guard !plain.isEmpty else { return }
        let scanText = scanPrefix(of: plain)
        let scanUTF16Length = (scanText as NSString).length

        var occupied: [NSRange] = []

        // Pass 0: normalize existing markdown links without dropping any characters.
        let existingLinkRuns: [(range: Range<AttributedString.Index>, url: URL)] = attributed.runs.compactMap { run in
            guard let link = run.link else { return nil }
            return (run.range, link)
        }
        for linkRun in existingLinkRuns {
            let charStart = attributed.characters.distance(from: attributed.startIndex, to: linkRun.range.lowerBound)
            let charEnd = attributed.characters.distance(from: attributed.startIndex, to: linkRun.range.upperBound)
            let nsRange = utf16NSRange(in: plain, characterStart: charStart, characterEnd: charEnd)

            var kind: ConversationLinkKind
            if linkRun.url.scheme == nil {
                // Markdown relative link such as [设计](docs/DESIGN.md#L10): rewrite into internal fail-safe link.
                if let rewritten = ConversationLinkCodec.encodeLocalPath(
                    rawPath: linkRun.url.relativeString,
                    baseDir: normalizedDir,
                    allowRelative: normalizedDir != nil
                ) {
                    attributed[linkRun.range].link = rewritten
                }
                kind = .localPath
            } else if linkRun.url.scheme?.lowercased() == "file" {
                kind = .fileURL
            } else {
                // http/https/mailto keep as-is; unsafe schemes (javascript:, applescript:) also stay intact
                // so the router can intercept them with an explicit warning when clicked.
                kind = .webURL
            }
            styleLink(&attributed, linkRun.range, kind)
            if nsRange.location < scanUTF16Length {
                occupied.append(NSIntersectionRange(nsRange, NSRange(location: 0, length: scanUTF16Length)))
            }
        }

        // Pass 1: inline code spans (real AttributedString .code runs).
        if mode == .inlineMarkdown {
            let codeRuns: [(range: Range<AttributedString.Index>, intent: InlinePresentationIntent?)] = attributed.runs.compactMap { run in
                guard let intent = run.inlinePresentationIntent, intent.contains(.code) else { return nil }
                return (run.range, intent)
            }
            for codeRun in codeRuns {
                // Re-check link state at execution time: Pass 0 may have linked this run.
                if attributed[codeRun.range].link != nil { continue }
                let runText = String(attributed[codeRun.range].characters)
                guard let trimmedStart = runText.firstIndex(where: { !$0.isWhitespace }),
                      let trimmedLast = runText.lastIndex(where: { !$0.isWhitespace }) else {
                    continue
                }
                let trimmedEnd = runText.index(after: trimmedLast)
                let leadingChars = runText.distance(from: runText.startIndex, to: trimmedStart)
                let runCharacterLength = runText.count
                let trailingChars = runText.distance(from: trimmedEnd, to: runText.endIndex)
                let trimmedText = String(runText[trimmedStart..<trimmedEnd])

                guard let link = matchInlineCodeSpan(trimmedText, normalizedWorkingDir: normalizedDir, checker: checker) else {
                    continue
                }
                let lower = attributed.characters.index(codeRun.range.lowerBound, offsetBy: leadingChars)
                let upper = attributed.characters.index(codeRun.range.lowerBound, offsetBy: runCharacterLength - trailingChars)
                let attrRange = lower..<upper
                attributed[attrRange].link = link.url
                styleLink(&attributed, attrRange, link.kind)

                let runCharStart = attributed.characters.distance(from: attributed.startIndex, to: codeRun.range.lowerBound)
                let nsRange = utf16NSRange(
                    in: plain,
                    characterStart: runCharStart + leadingChars,
                    characterEnd: runCharStart + runCharacterLength - trailingChars
                )
                if nsRange.location < scanUTF16Length {
                    occupied.append(NSIntersectionRange(nsRange, NSRange(location: 0, length: scanUTF16Length)))
                }
            }
        }

        // Passes 2-4 over the remaining, unoccupied text within the 24 KB scan window.
        let autoMatches = runAutomaticPasses(
            text: scanText,
            mode: mode,
            normalizedWorkingDir: normalizedDir,
            checker: checker,
            occupiedInitial: occupied
        )
        for match in autoMatches {
            guard let stringRange = Range(match.range, in: plain) else { continue }
            let charStart = plain.distance(from: plain.startIndex, to: stringRange.lowerBound)
            let charEnd = plain.distance(from: plain.startIndex, to: stringRange.upperBound)
            let lower = attributed.characters.index(attributed.startIndex, offsetBy: charStart)
            let upper = attributed.characters.index(attributed.startIndex, offsetBy: charEnd)
            let attrRange = lower..<upper
            attributed[attrRange].link = match.url
            styleLink(&attributed, attrRange, match.kind)
        }
    }

    // MARK: - Internal types

    private struct RawLinkMatch {
        let range: NSRange
        let url: URL
        let kind: ConversationLinkKind
    }

    private struct SpanLink {
        let url: URL
        let kind: ConversationLinkKind
    }

    // MARK: - Constants

    private static let chinesePunctuation = "，。；：！？、（）【】《》「」『』“”‘’—…"
    private static let urlForbidden = "\\s<>\"'`\\u3000" + chinesePunctuation
    private static let pathForbidden = urlForbidden + #"()\[\]{},;?!*=|\\"#
    private static let urlChars = "[^" + urlForbidden + "]"
    private static let pathChars = "[^" + pathForbidden + "]"

    private static let trustedRoots = [
        "/Users/", "/Volumes/", "/Applications/", "/Library/", "/System/",
        "/tmp/", "/private/", "/var/", "/opt/", "/etc/",
        "/usr/", "/bin/", "/sbin/", "/dev/", "/home/", "/root/"
    ]
    private static let bareTrustedRoots = trustedRoots.map { String($0.dropLast()) }

    private static let mimeMainTypes: Set<String> = [
        "application", "text", "image", "audio", "video", "multipart", "font", "model"
    ]

    private static let extensionlessProjectFiles: Set<String> = [
        "Makefile", "Dockerfile", "LICENSE", "Procfile", "Gemfile", "Brewfile", "Jenkinsfile"
    ]

    private static let knownInlineExtensions: Set<String> = [
        "md", "markdown", "mdx", "txt", "json", "jsonl", "yaml", "yml", "toml", "xml", "plist",
        "csv", "tsv", "log", "ini", "cfg", "conf", "env", "lock",
        "swift", "go", "mod", "sum", "py", "pyw", "js", "mjs", "cjs", "ts", "tsx", "jsx",
        "rb", "php", "java", "kt", "kts", "c", "h", "cc", "cpp", "hpp", "cs", "rs",
        "sh", "bash", "zsh", "fish", "bat", "ps1",
        "html", "htm", "xhtml", "css", "scss", "sass", "less", "vue", "sql", "sqlite", "db",
        "pdf", "png", "jpg", "jpeg", "gif", "webp", "svg", "ico", "icns",
        "doc", "docx", "xls", "xlsx", "ppt", "pptx", "pages", "numbers", "key",
        "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "dmg", "pkg", "app",
        "xcodeproj", "xcworkspace", "pbxproj", "gradle", "patch", "diff", "repo",
        "trace", "profile", "har", "map"
    ]

    // MARK: - Compiled regular expressions

    private static let protocolURLRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9])https?://" + urlChars + "+"
    )
    private static let fileURLRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9])file://" + urlChars + "+"
    )
    private static let bareWWWRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9_.@/])www\\.[A-Za-z0-9-]+(?:\\.[A-Za-z0-9-]+)+(?::\\d+)?(?:/" + urlChars + "*)?"
    )
    private static let bareLocalhostRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9.@/])(?:localhost|127\\.0\\.0\\.1):\\d{2,5}(?:/" + urlChars + "*)?"
    )

    private static let fullProtocolURLRegex = try! NSRegularExpression(pattern: "^https?://[^\\s]+$")
    private static let fullFileURLRegex = try! NSRegularExpression(pattern: "^file://[^\\s]+$")
    private static let fullWWWRegex = try! NSRegularExpression(
        pattern: "^www\\.[A-Za-z0-9-]+(?:\\.[A-Za-z0-9-]+)+(?::\\d+)?(?:/[^\\s]*)?$"
    )
    private static let fullLocalhostRegex = try! NSRegularExpression(
        pattern: "^(?:localhost|127\\.0\\.0\\.1):\\d{2,5}(?:/[^\\s]*)?$"
    )

    private static let quotedStringRegex = try! NSRegularExpression(
        pattern: "\"([^\"\\r\\n]+)\"|'([^'\\r\\n]+)'"
    )
    private static let backtickCodeRegex = try! NSRegularExpression(
        pattern: "`([^`\\n]+)`"
    )
    private static let suffixRegex = try! NSRegularExpression(
        pattern: "(?::(\\d+)(?::(\\d+))?|#L(\\d+)(?:-L?(\\d+))?)$"
    )

    private static let path4aRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9])~/" + pathChars + "+"
    )
    private static let path4bRegex: NSRegularExpression = {
        let slashed = trustedRoots.map {
            NSRegularExpression.escapedPattern(for: $0) + pathChars + "*"
        }
        let bare = bareTrustedRoots.map {
            NSRegularExpression.escapedPattern(for: $0) + "(?![A-Za-z0-9_-])"
        }
        let pattern = "(?<![A-Za-z0-9/])(?:" + (slashed + bare).joined(separator: "|") + ")"
        return try! NSRegularExpression(pattern: pattern)
    }()
    private static let path4cRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9.])(?:\\./|\\.\\./)" + pathChars + "+"
    )
    private static let path4dRegex = try! NSRegularExpression(
        pattern: "(?<![A-Za-z0-9_./-])" + pathChars + "+"
    )

    // MARK: - Scan prefix (24 KB UTF-8 safe clamp)

    private static func scanPrefix(of text: String) -> String {
        guard text.utf8.count > maxScanUTF8Bytes else { return text }
        var bytes = 0
        var endIndex = text.startIndex
        var index = text.startIndex
        while index < text.endIndex {
            let next = text.index(after: index)
            let length = text[index..<next].utf8.count
            if bytes + length > maxScanUTF8Bytes { break }
            bytes += length
            endIndex = next
            index = next
        }
        return String(text[..<endIndex])
    }

    // MARK: - Pass 1 (inline code span / single filename)

    private static func matchInlineCodeSpan(
        _ trimmed: String,
        normalizedWorkingDir: String?,
        checker: any FileExistenceChecking
    ) -> SpanLink? {
        guard !trimmed.isEmpty else { return nil }

        // 1. Whole-span web URL / file URL.
        if matchesFull(fullProtocolURLRegex, trimmed) || matchesFull(fullWWWRegex, trimmed) || matchesFull(fullLocalhostRegex, trimmed) {
            if let url = makeWebURL(trimmed) {
                return SpanLink(url: url, kind: .webURL)
            }
        }
        if matchesFull(fullFileURLRegex, trimmed) {
            if let url = URL(string: trimmed, encodingInvalidCharacters: true) {
                return SpanLink(url: url, kind: .fileURL)
            }
        }

        // 2. Explicit path start.
        let hasNewlineOrControl = trimmed.rangeOfCharacter(from: .newlines) != nil
            || trimmed.rangeOfCharacter(from: .controlCharacters) != nil
        guard !hasNewlineOrControl else { return nil }

        if isExplicitPathStart(trimmed) {
            let hasWhitespace = trimmed.rangeOfCharacter(from: .whitespaces) != nil
            if !hasWhitespace {
                return makeLocalLink(rawPath: trimmed, workingDir: normalizedWorkingDir).map { SpanLink(url: $0, kind: .localPath) }
            }
            // Double gate for spaced paths: must not look like a shell command AND must exist on disk.
            guard !looksLikeShellCommand(trimmed) else { return nil }
            guard existsForSpacedPath(trimmed, workingDir: normalizedWorkingDir, checker: checker) else { return nil }
            return makeLocalLink(rawPath: trimmed, workingDir: normalizedWorkingDir).map { SpanLink(url: $0, kind: .localPath) }
        }

        // 3. Implicit relative path or single known filename inside inline code.
        guard let dir = normalizedWorkingDir else { return nil }
        guard trimmed.rangeOfCharacter(from: .whitespacesAndNewlines) == nil else { return nil }
        let base = parseLocationSuffix(trimmed).path
        guard !base.isEmpty else { return nil }

        if base.contains("/") {
            guard passesImplicitRelativeFilter(base) else { return nil }
        } else {
            guard isKnownSingleFileName(base) else { return nil }
        }
        guard !isSlowMount(dir) else { return nil }
        let absolutePath = joinedStandardPath(base, relativeTo: dir)
        guard !isSlowMount(absolutePath) else { return nil }
        guard checker.fileExists(atAbsolutePath: absolutePath) else { return nil }
        return makeLocalLink(rawPath: trimmed, workingDir: dir).map { SpanLink(url: $0, kind: .localPath) }
    }

    // MARK: - Passes 2-4

    private static func runAutomaticPasses(
        text: String,
        mode: LinkDetectionMode,
        normalizedWorkingDir: String?,
        checker: any FileExistenceChecking,
        occupiedInitial: [NSRange]
    ) -> [RawLinkMatch] {
        let ns = text as NSString
        let full = NSRange(location: 0, length: ns.length)
        guard full.length > 0 else { return [] }

        var occupied = occupiedInitial
        var results: [RawLinkMatch] = []

        func isOccupied(_ range: NSRange) -> Bool {
            occupied.contains { NSIntersectionRange($0, range).length > 0 }
        }

        @discardableResult
        func add(_ range: NSRange, url: URL, kind: ConversationLinkKind) -> Bool {
            guard range.length > 0, !isOccupied(range) else { return false }
            occupied.append(range)
            results.append(RawLinkMatch(range: range, url: url, kind: kind))
            return true
        }

        // Pass 2.1: protocol URLs.
        for match in protocolURLRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard let url = makeWebURL(raw) else { continue }
            add(range, url: url, kind: .webURL)
        }

        // Pass 2.1b: file:// URLs.
        for match in fileURLRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard let url = URL(string: raw, encodingInvalidCharacters: true) else { continue }
            add(range, url: url, kind: .fileURL)
        }

        // Pass 2.2: bare www. domains.
        for match in bareWWWRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard let url = makeWebURL(raw) else { continue }
            add(range, url: url, kind: .webURL)
        }

        // Pass 2.3: bare localhost / 127.0.0.1 dev addresses.
        for match in bareLocalhostRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard let url = makeWebURL(raw) else { continue }
            add(range, url: url, kind: .webURL)
        }

        // Pass 3: quoted paths in code blocks and plain text (tool arguments, JSON, etc.).
        if mode == .codeBlock || mode == .plainText {
            for match in quotedStringRegex.matches(in: text, range: full) {
                let innerRange: NSRange
                if match.range(at: 1).location != NSNotFound {
                    innerRange = match.range(at: 1)
                } else if match.range(at: 2).location != NSNotFound {
                    innerRange = match.range(at: 2)
                } else {
                    continue
                }
                let trimmedRange = trimWhitespaceRange(ns, innerRange)
                guard trimmedRange.length > 0, !isOccupied(trimmedRange) else { continue }
                let value = ns.substring(with: trimmedRange)
                guard isExplicitPathStart(value) else { continue }

                let hasWhitespace = value.rangeOfCharacter(from: .whitespacesAndNewlines) != nil
                if !hasWhitespace {
                    if let url = makeLocalLink(rawPath: value, workingDir: normalizedWorkingDir) {
                        add(trimmedRange, url: url, kind: .localPath)
                    }
                } else {
                    guard !looksLikeShellCommand(value) else { continue }
                    guard existsForSpacedPath(value, workingDir: normalizedWorkingDir, checker: checker) else { continue }
                    if let url = makeLocalLink(rawPath: value, workingDir: normalizedWorkingDir) {
                        add(trimmedRange, url: url, kind: .localPath)
                    }
                }
            }
        }

        // Pass 4a: home directory paths (~/...).
        for match in path4aRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard raw.hasPrefix("~/"), raw.count > 2 else { continue }
            guard let url = makeLocalLink(rawPath: raw, workingDir: normalizedWorkingDir) else { continue }
            add(range, url: url, kind: .localPath)
        }

        // Pass 4b: trusted absolute paths.
        for match in path4bRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            guard hasTrustedRootPrefix(raw) else { continue }
            guard let url = makeLocalLink(rawPath: raw, workingDir: normalizedWorkingDir) else { continue }
            add(range, url: url, kind: .localPath)
        }

        // Pass 4c: explicit relative paths (./..., ../...).
        for match in path4cRegex.matches(in: text, range: full) {
            let range = trimRange(ns, match.range)
            guard range.length > 0, !isOccupied(range) else { continue }
            let raw = ns.substring(with: range)
            let isDotRelative = raw.hasPrefix("./") || raw.hasPrefix("../")
            guard isDotRelative, raw.count > (raw.hasPrefix("../") ? 3 : 2) else { continue }
            guard let url = makeLocalLink(rawPath: raw, workingDir: normalizedWorkingDir) else { continue }
            add(range, url: url, kind: .localPath)
        }

        // Pass 4d: implicit workspace-relative paths (requires workingDir + existence check).
        if let dir = normalizedWorkingDir, !isSlowMount(dir) {
            for match in path4dRegex.matches(in: text, range: full) {
                let range = trimRange(ns, match.range)
                guard range.length > 0, !isOccupied(range) else { continue }
                let raw = ns.substring(with: range)
                guard raw.contains("/"),
                      !raw.hasPrefix("/"),
                      !raw.hasPrefix("."),
                      !raw.hasPrefix("-"),
                      !raw.hasPrefix("~") else { continue }

                let (base, line, column) = parseLocationSuffix(raw)
                guard !base.isEmpty, base.contains("/") else { continue }
                guard passesImplicitRelativeFilter(base) else { continue }

                let absolutePath = joinedStandardPath(base, relativeTo: dir)
                guard !isSlowMount(absolutePath) else { continue }
                guard checker.fileExists(atAbsolutePath: absolutePath) else { continue }

                let linkURL = ConversationLinkCodec.encodeLocalPath(
                    rawPath: raw,
                    baseDir: dir,
                    allowRelative: true,
                    line: line,
                    column: column
                )
                guard let linkURL else { continue }
                add(range, url: linkURL, kind: .localPath)
            }
        }

        results.sort { $0.range.location < $1.range.location }
        return results
    }

    // MARK: - Classification helpers

    private static func isExplicitPathStart(_ value: String) -> Bool {
        value.hasPrefix("~/") || value.hasPrefix("./") || value.hasPrefix("../") || hasTrustedRootPrefix(value)
    }

    private static func hasTrustedRootPrefix(_ value: String) -> Bool {
        for root in trustedRoots where value.hasPrefix(root) {
            return true
        }
        for root in bareTrustedRoots where value == root || value.hasPrefix(root + "/") {
            return true
        }
        return false
    }

    private static func isSlowMount(_ path: String) -> Bool {
        path.hasPrefix("/Volumes/") || path.hasPrefix("/Network/")
    }

    private static func looksLikeShellCommand(_ value: String) -> Bool {
        let tokens = [" && ", " || ", " | ", " ; ", " > ", " < ", " --"]
        for token in tokens where value.contains(token) {
            return true
        }
        if value.range(of: " -[A-Za-z]", options: .regularExpression) != nil {
            return true
        }
        for prefix in ["/bin/", "/sbin/", "/usr/bin/", "/usr/sbin/"] where value.hasPrefix(prefix) {
            return true
        }
        return false
    }

    private static func isKnownSingleFileName(_ base: String) -> Bool {
        if extensionlessProjectFiles.contains(base) { return true }
        let ext = (base as NSString).pathExtension.lowercased()
        return !ext.isEmpty && knownInlineExtensions.contains(ext)
    }

    private static func passesImplicitRelativeFilter(_ candidate: String) -> Bool {
        guard candidate.contains("/"),
              !candidate.hasPrefix("/"),
              !candidate.hasPrefix("."),
              !candidate.hasPrefix("-"),
              !candidate.hasPrefix("~") else { return false }

        let segments = candidate.split(separator: "/", omittingEmptySubsequences: false)
        guard segments.count >= 2 else { return false }

        let first = String(segments[0]).lowercased()
        if mimeMainTypes.contains(first) { return false }

        // Pure numeric slashes such as dates, versions or ratios: 2026/12/31, 100/200.
        if candidate.range(of: "^\\d+/\\d+", options: .regularExpression) != nil { return false }

        // Short all-uppercase abbreviations without a meaningful lowercase extension: A/B, CI/CD, HTTP/1.1.
        let hasLowercase = candidate.rangeOfCharacter(from: .lowercaseLetters) != nil
        if !hasLowercase && segments.count < 3 {
            let lastSegment = String(segments[segments.count - 1])
            let ext = (lastSegment as NSString).pathExtension
            let hasLowercaseExtension = !ext.isEmpty && ext.rangeOfCharacter(from: .lowercaseLetters) != nil
            if !hasLowercaseExtension { return false }
        }
        return true
    }

    private static func existsForSpacedPath(
        _ raw: String,
        workingDir: String?,
        checker: any FileExistenceChecking
    ) -> Bool {
        let base = parseLocationSuffix(raw).path
        guard !base.isEmpty else { return false }
        let absolutePath: String
        if base.hasPrefix("~/") || base == "~" {
            absolutePath = URL(fileURLWithPath: (base as NSString).expandingTildeInPath).standardizedFileURL.path
        } else if base.hasPrefix("/") {
            absolutePath = URL(fileURLWithPath: base).standardizedFileURL.path
        } else if let dir = workingDir {
            absolutePath = joinedStandardPath(base, relativeTo: dir)
        } else {
            return false
        }
        guard !isSlowMount(absolutePath) else { return false }
        return checker.fileExists(atAbsolutePath: absolutePath)
    }

    private static func joinedStandardPath(_ relativePath: String, relativeTo directory: String) -> String {
        let joined = (directory as NSString).appendingPathComponent(relativePath)
        return URL(fileURLWithPath: joined).standardizedFileURL.path
    }

    private static func parseLocationSuffix(_ raw: String) -> (path: String, line: Int?, column: Int?) {
        let ns = raw as NSString
        let full = NSRange(location: 0, length: ns.length)
        guard let match = suffixRegex.firstMatch(in: raw, range: full) else {
            return (raw, nil, nil)
        }
        let path = ns.substring(to: match.range.location)
        var line: Int?
        var column: Int?
        if match.range(at: 1).location != NSNotFound {
            line = Int(ns.substring(with: match.range(at: 1)))
        }
        if match.range(at: 2).location != NSNotFound {
            column = Int(ns.substring(with: match.range(at: 2)))
        }
        if match.range(at: 3).location != NSNotFound {
            line = Int(ns.substring(with: match.range(at: 3)))
        }
        return (path, line, column)
    }

    private static func makeLocalLink(rawPath: String, workingDir: String?) -> URL? {
        let (_, line, column) = parseLocationSuffix(rawPath)
        return ConversationLinkCodec.encodeLocalPath(
            rawPath: rawPath,
            baseDir: workingDir,
            allowRelative: workingDir != nil,
            line: line,
            column: column
        )
    }

    private static func makeWebURL(_ raw: String) -> URL? {
        let candidate: String
        if raw.hasPrefix("www.") {
            candidate = "https://" + raw
        } else if raw.hasPrefix("localhost:") || raw.hasPrefix("127.0.0.1:") {
            candidate = "http://" + raw
        } else {
            candidate = raw
        }
        guard let url = URL(string: candidate, encodingInvalidCharacters: true),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https" else {
            return nil
        }
        return url
    }

    private static func matchesFull(_ regex: NSRegularExpression, _ value: String) -> Bool {
        let ns = value as NSString
        return regex.firstMatch(in: value, range: NSRange(location: 0, length: ns.length)) != nil
    }

    // MARK: - Range helpers

    private static func utf16NSRange(in text: String, characterStart: Int, characterEnd: Int) -> NSRange {
        let lower = text.index(text.startIndex, offsetBy: characterStart)
        let upper = text.index(text.startIndex, offsetBy: characterEnd)
        return NSRange(lower..<upper, in: text)
    }

    private static func isWhitespaceUnit(_ unit: unichar) -> Bool {
        unit == 32 || unit == 9 || unit == 10 || unit == 13 || unit == 0x00A0 || unit == 0x3000
    }

    private static func trimWhitespaceRange(_ ns: NSString, _ range: NSRange) -> NSRange {
        var location = range.location
        var length = range.length
        while length > 0 && isWhitespaceUnit(ns.character(at: location)) {
            location += 1
            length -= 1
        }
        while length > 0 && isWhitespaceUnit(ns.character(at: location + length - 1)) {
            length -= 1
        }
        return NSRange(location: location, length: length)
    }

    /// Strips trailing ASCII punctuation and unbalanced closing brackets, and trims CJK punctuation
    /// that slipped into the match (defensive: regex char classes already exclude them).
    private static func trimRange(_ ns: NSString, _ range: NSRange) -> NSRange {
        let location = range.location
        var length = range.length

        while length > 0 {
            let last = ns.character(at: location + length - 1)
            // Trailing ASCII punctuation: , ; ! ? . ' " ` < > :
            if last == 44 || last == 59 || last == 33 || last == 63 || last == 46
                || last == 39 || last == 34 || last == 96 || last == 60 || last == 62 || last == 58 {
                length -= 1
                continue
            }
            // Balanced brackets: only strip a closing bracket when there are more closers than openers.
            if last == 41 || last == 93 || last == 125 {
                let openUnit: unichar = last == 41 ? 40 : (last == 93 ? 91 : 123)
                var openCount = 0
                var closeCount = 0
                let end = location + length
                var idx = location
                while idx < end {
                    let unit = ns.character(at: idx)
                    if unit == openUnit { openCount += 1 } else if unit == last { closeCount += 1 }
                    idx += 1
                }
                if openCount < closeCount {
                    length -= 1
                    continue
                }
            }
            break
        }
        return NSRange(location: location, length: length)
    }
}
