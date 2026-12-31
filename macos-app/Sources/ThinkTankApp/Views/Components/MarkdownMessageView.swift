import AppKit
import SwiftUI
import ThinkTankLinkCore

// MARK: - Block-Level Markdown Parser

enum MarkdownBlock: Equatable, Sendable {
    case heading(level: Int, text: String)
    case paragraph(String)
    case codeBlock(language: String?, code: String)
    case blockquote(String)
    case unorderedList([String])
    case orderedList([(Int, String)])
    case table(headers: [String], rows: [[String]])
    case thematicBreak

    static func == (lhs: MarkdownBlock, rhs: MarkdownBlock) -> Bool {
        switch (lhs, rhs) {
        case (.heading(let l1, let t1), .heading(let l2, let t2)):
            return l1 == l2 && t1 == t2
        case (.paragraph(let a), .paragraph(let b)):
            return a == b
        case (.codeBlock(let l1, let c1), .codeBlock(let l2, let c2)):
            return l1 == l2 && c1 == c2
        case (.blockquote(let a), .blockquote(let b)):
            return a == b
        case (.unorderedList(let a), .unorderedList(let b)):
            return a == b
        case (.orderedList(let a), .orderedList(let b)):
            return a.count == b.count && zip(a, b).allSatisfy { $0.0 == $1.0 && $0.1 == $1.1 }
        case (.table(let h1, let r1), .table(let h2, let r2)):
            return h1 == h2 && r1 == r2
        case (.thematicBreak, .thematicBreak):
            return true
        default:
            return false
        }
    }
}

enum MarkdownBlockParser {
    static func parse(_ raw: String) -> [MarkdownBlock] {
        let normalized = raw.replacingOccurrences(of: "\r\n", with: "\n")
        let lines = normalized.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        var blocks: [MarkdownBlock] = []
        var i = 0

        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)

            // Skip blank lines
            if trimmed.isEmpty {
                i += 1
                continue
            }

            // 1. Fenced code block (``` or ~~~)
            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                let fenceChar = trimmed.first!
                let fencePrefix = String(repeating: fenceChar, count: 3)
                let langRaw = String(trimmed.drop(while: { $0 == fenceChar })).trimmingCharacters(in: .whitespaces)
                let language = langRaw.isEmpty ? nil : langRaw
                i += 1
                var codeLines: [String] = []
                while i < lines.count {
                    let candidateTrimmed = lines[i].trimmingCharacters(in: .whitespaces)
                    if candidateTrimmed.hasPrefix(fencePrefix) &&
                        candidateTrimmed.allSatisfy({ $0 == fenceChar }) {
                        i += 1
                        break
                    }
                    codeLines.append(lines[i])
                    i += 1
                }
                blocks.append(.codeBlock(language: language, code: codeLines.joined(separator: "\n")))
                continue
            }

            // 2. Thematic break (---, ***, ___)
            if isThematicBreak(trimmed) {
                blocks.append(.thematicBreak)
                i += 1
                continue
            }

            // 3. ATX Heading (# to ####)
            if let (level, headingText) = parseHeading(trimmed) {
                blocks.append(.heading(level: level, text: headingText))
                i += 1
                continue
            }

            // 4. Pipe Table (header row + separator row)
            if i + 1 < lines.count,
               line.contains("|"),
               isTableSeparator(lines[i + 1]) {
                let headers = splitTableRow(line)
                i += 2
                var rows: [[String]] = []
                while i < lines.count {
                    let rowLine = lines[i]
                    let rowTrimmed = rowLine.trimmingCharacters(in: .whitespaces)
                    if rowTrimmed.isEmpty || !rowLine.contains("|") {
                        break
                    }
                    rows.append(splitTableRow(rowLine))
                    i += 1
                }
                if !headers.isEmpty {
                    blocks.append(.table(headers: headers, rows: rows))
                    continue
                }
            }

            // 5. Blockquote (> ...)
            if trimmed.hasPrefix(">") {
                var quoteLines: [String] = []
                while i < lines.count {
                    let qt = lines[i].trimmingCharacters(in: .whitespaces)
                    if qt.hasPrefix(">") {
                        var stripped = String(qt.dropFirst())
                        if stripped.hasPrefix(" ") {
                            stripped.removeFirst()
                        }
                        quoteLines.append(stripped)
                        i += 1
                    } else {
                        break
                    }
                }
                blocks.append(.blockquote(quoteLines.joined(separator: "\n")))
                continue
            }

            // 6. Unordered list (- , * , + )
            if let firstItem = parseUnorderedListItem(line) {
                var items = [firstItem]
                i += 1
                while i < lines.count {
                    if let nextItem = parseUnorderedListItem(lines[i]) {
                        items.append(nextItem)
                        i += 1
                    } else {
                        break
                    }
                }
                blocks.append(.unorderedList(items))
                continue
            }

            // 7. Ordered list (1. , 2. )
            if let firstOrdered = parseOrderedListItem(line) {
                var items = [firstOrdered]
                i += 1
                while i < lines.count {
                    if let nextOrdered = parseOrderedListItem(lines[i]) {
                        items.append(nextOrdered)
                        i += 1
                    } else {
                        break
                    }
                }
                blocks.append(.orderedList(items))
                continue
            }

            // 8. Paragraph (collect until blank line or start of another block)
            var paraLines: [String] = [line]
            i += 1
            while i < lines.count {
                let next = lines[i]
                let nextTrimmed = next.trimmingCharacters(in: .whitespaces)
                if nextTrimmed.isEmpty
                    || nextTrimmed.hasPrefix("```")
                    || nextTrimmed.hasPrefix("~~~")
                    || isThematicBreak(nextTrimmed)
                    || parseHeading(nextTrimmed) != nil
                    || nextTrimmed.hasPrefix(">")
                    || parseUnorderedListItem(next) != nil
                    || parseOrderedListItem(next) != nil
                    || (i + 1 < lines.count && next.contains("|") && isTableSeparator(lines[i + 1])) {
                    break
                }
                paraLines.append(next)
                i += 1
            }
            blocks.append(.paragraph(paraLines.joined(separator: "\n")))
        }

        return blocks
    }

    private static func isThematicBreak(_ trimmed: String) -> Bool {
        let stripped = trimmed.replacingOccurrences(of: " ", with: "")
        guard stripped.count >= 3, let ch = stripped.first, ch == "-" || ch == "*" || ch == "_" else {
            return false
        }
        return stripped.allSatisfy { $0 == ch }
    }

    private static func parseHeading(_ trimmed: String) -> (Int, String)? {
        var hashes = 0
        for ch in trimmed {
            if ch == "#" { hashes += 1 } else { break }
        }
        guard (1...6).contains(hashes) else { return nil }
        let rest = trimmed.dropFirst(hashes)
        guard rest.first == " " else { return nil }
        let text = rest.trimmingCharacters(in: .whitespaces)
        guard !text.isEmpty else { return nil }
        return (hashes, text)
    }

    private static func parseUnorderedListItem(_ line: String) -> String? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.count >= 2 else { return nil }
        let prefix2 = trimmed.prefix(2)
        if prefix2 == "- " || prefix2 == "* " || prefix2 == "+ " {
            return String(trimmed.dropFirst(2))
        }
        return nil
    }

    private static func parseOrderedListItem(_ line: String) -> (Int, String)? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var digits = ""
        for ch in trimmed {
            if ch.isNumber {
                digits.append(ch)
            } else {
                break
            }
        }
        guard !digits.isEmpty, let num = Int(digits) else { return nil }
        let afterDigits = trimmed.dropFirst(digits.count)
        guard afterDigits.hasPrefix(". ") else { return nil }
        return (num, String(afterDigits.dropFirst(2)))
    }

    private static func isTableSeparator(_ line: String) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.contains("-") else { return false }
        let cells = splitTableRow(trimmed)
        guard !cells.isEmpty else { return false }
        return cells.allSatisfy { cell in
            let c = cell.trimmingCharacters(in: .whitespaces)
            guard !c.isEmpty else { return false }
            let core = c.trimmingCharacters(in: CharacterSet(charactersIn: ":"))
            return core.count >= 2 && core.allSatisfy { $0 == "-" }
        }
    }

    private static func splitTableRow(_ line: String) -> [String] {
        var working = line.trimmingCharacters(in: .whitespaces)
        if working.hasPrefix("|") { working.removeFirst() }
        if working.hasSuffix("|") { working.removeLast() }
        return working.split(separator: "|", omittingEmptySubsequences: false)
            .map { $0.trimmingCharacters(in: .whitespaces) }
    }
}

// MARK: - Inline Markdown + Search Highlight Renderer

enum MarkdownInlineRenderer {
    static func attributedString(for text: String, highlightQuery: String = "", workingDir: String? = nil) -> AttributedString {
        MessageRenderCache.shared.inlineAttributedString(for: text, highlightQuery: highlightQuery, workingDir: workingDir)
    }

    static func buildAttributedStringUncached(for text: String, highlightQuery: String = "", workingDir: String? = nil) -> AttributedString {
        var result: AttributedString
        if let parsed = try? AttributedString(
            markdown: text,
            options: AttributedString.MarkdownParsingOptions(
                allowsExtendedAttributes: true,
                interpretedSyntax: .inlineOnlyPreservingWhitespace,
                failurePolicy: .returnPartiallyParsedIfPossible
            )
        ) {
            result = parsed
        } else {
            result = AttributedString(text)
        }

        // Style inline backtick code spans cleanly without mutating copyable text content.
        for run in result.runs {
            if let intent = run.inlinePresentationIntent, intent.contains(.code) {
                result[run.range].font = .system(.callout, design: .monospaced)
                result[run.range].foregroundColor = AppTheme.Surface.inlineCodeFg
                result[run.range].backgroundColor = AppTheme.Surface.inlineCodeBg
            }
        }

        // Linkify before search highlighting so .link survives highlight overlays.
        ConversationLinkDetector.linkify(
            attributed: &result,
            mode: .inlineMarkdown,
            workingDir: workingDir
        ) { attributed, range, _ in
            let isInlineCode = attributed[range].inlinePresentationIntent?.contains(.code) == true
            attributed[range].foregroundColor = isInlineCode ? AppTheme.Link.inlineCode : AppTheme.Link.prose
            attributed[range].underlineStyle = .single
        }

        let tokens = highlightQuery
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
            .filter { !$0.isEmpty }

        if !tokens.isEmpty {
            let highlightColor = Color.yellow.opacity(0.45)
            for token in tokens {
                var searchStart = result.startIndex
                while searchStart < result.endIndex,
                      let range = result[searchStart..<result.endIndex].range(
                          of: token,
                          options: [.caseInsensitive, .diacriticInsensitive]
                      ) {
                    result[range].backgroundColor = highlightColor
                    result[range].foregroundColor = .primary
                    searchStart = range.upperBound
                }
            }
        }
        return result
    }
}

// MARK: - Lightweight Cached Code & Diagnostic Log Highlighter

enum CodeSyntaxHighlighter {
    private static let keywordRegex = try? NSRegularExpression(
        pattern: #"\b(func|let|var|struct|enum|class|protocol|extension|import|return|if|else|for|while|switch|case|default|guard|defer|async|await|try|catch|throw|throws|private|public|internal|static|final|const|function|export|from|def|lambda|yield|package|type|interface|chan|go|select|SELECT|FROM|WHERE|INSERT|UPDATE|DELETE|JOIN|ORDER|GROUP|LIMIT|true|false|null|nil|None|True|False)\b"#
    )
    private static let numberOrIPRegex = try? NSRegularExpression(
        pattern: #"(?:(?:\d{1,3}\.){3}\d{1,3}(?:/\d{1,2})?|::1(?:/\d{1,3})?|\b\d+(?:\.\d+)?\b)"#
    )
    private static let hostOrFlagRegex = try? NSRegularExpression(
        pattern: #"(?:https?://[^\s"'`<>\]\)]+|\*\.[a-zA-Z0-9.-]+|\blocalhost\b|(?:^|(?<=\s))--?[a-zA-Z][a-zA-Z0-9-]*)"#
    )
    private static let labelPrefixRegex = try? NSRegularExpression(
        pattern: #"(?m)^[\t ]*([^\s:\[\]{}"'][^:\n]{0,24})(?=[：:])"#
    )
    private static let stringRegex = try? NSRegularExpression(
        pattern: #""(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'"#
    )
    private static let jsonKeyRegex = try? NSRegularExpression(
        pattern: #"("(?:\\.|[^"\\\n])*")\s*:"#
    )
    private static let commentRegex = try? NSRegularExpression(
        pattern: #"(?m)(?://[^\n]*$|(?<=^|\s)#[^\n]*$)"#
    )

    static func buildPlainAttributedString(code: String, highlightQuery: String, workingDir: String? = nil) -> AttributedString {
        var attributed = AttributedString(code)
        attributed.foregroundColor = AppTheme.Syntax.plain
        ConversationLinkDetector.linkify(
            attributed: &attributed,
            mode: .codeBlock,
            workingDir: workingDir
        ) { attr, range, _ in
            attr[range].foregroundColor = AppTheme.Link.codeWell
            attr[range].underlineStyle = .single
        }
        applySearchHighlight(to: &attributed, query: highlightQuery)
        return attributed
    }

    static func highlight(code: String, language: String?, highlightQuery: String, workingDir: String? = nil) -> AttributedString {
        var attributed = AttributedString(code)
        attributed.foregroundColor = AppTheme.Syntax.plain

        let nsText = code as NSString
        let fullRange = NSRange(location: 0, length: nsText.length)
        let lang = (language ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let isPlainOrLog = lang.isEmpty || ["text", "plaintext", "txt", "log", "output", "console"].contains(lang)
        let isKeyValueStyle = isPlainOrLog || ["yaml", "yml", "http", "ini", "toml"].contains(lang)

        // 1. Key/label prefixes in logs, YAML, and key-value diagnostic output
        if isKeyValueStyle {
            apply(labelPrefixRegex, in: code, fullRange: fullRange, captureGroup: 1, color: AppTheme.Syntax.identifier, to: &attributed)
        }

        // 2. Numbers, IPv4, CIDR, and IPv6 addresses
        apply(numberOrIPRegex, in: code, fullRange: fullRange, captureGroup: 0, color: AppTheme.Syntax.number, to: &attributed)

        // 3. URLs, wildcard domains, localhost, and CLI flags
        apply(hostOrFlagRegex, in: code, fullRange: fullRange, captureGroup: 0, color: AppTheme.Syntax.identifier, to: &attributed)

        // 4. Programming language keywords (skip for plain prose/logs to avoid false highlights)
        if !isPlainOrLog {
            apply(keywordRegex, in: code, fullRange: fullRange, captureGroup: 0, color: AppTheme.Syntax.keyword, to: &attributed)
        }

        // 5. Quoted strings
        apply(stringRegex, in: code, fullRange: fullRange, captureGroup: 0, color: AppTheme.Syntax.string, to: &attributed)

        // 6. JSON property keys take identifier tone over generic string tone
        apply(jsonKeyRegex, in: code, fullRange: fullRange, captureGroup: 1, color: AppTheme.Syntax.identifier, to: &attributed)

        // 7. Line comments (highest syntax priority)
        if !isPlainOrLog {
            apply(commentRegex, in: code, fullRange: fullRange, captureGroup: 0, color: AppTheme.Syntax.comment, to: &attributed)
        }

        // 8. Clickable URLs/paths (after syntax colors, before search highlight so .link survives).
        ConversationLinkDetector.linkify(
            attributed: &attributed,
            mode: .codeBlock,
            workingDir: workingDir
        ) { attr, range, _ in
            attr[range].foregroundColor = AppTheme.Link.codeWell
            attr[range].underlineStyle = .single
        }

        applySearchHighlight(to: &attributed, query: highlightQuery)
        return attributed
    }

    private static func apply(
        _ regex: NSRegularExpression?,
        in source: String,
        fullRange: NSRange,
        captureGroup: Int,
        color: Color,
        to attributed: inout AttributedString
    ) {
        guard let regex else { return }
        for match in regex.matches(in: source, options: [], range: fullRange) {
            guard captureGroup < match.numberOfRanges else { continue }
            let nsRange = match.range(at: captureGroup)
            guard nsRange.location != NSNotFound,
                  nsRange.length > 0,
                  let swiftRange = Range(nsRange, in: source),
                  let lower = AttributedString.Index(swiftRange.lowerBound, within: attributed),
                  let upper = AttributedString.Index(swiftRange.upperBound, within: attributed) else {
                continue
            }
            attributed[lower..<upper].foregroundColor = color
        }
    }

    private static func applySearchHighlight(to attributed: inout AttributedString, query: String) {
        let tokens = query
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
            .filter { !$0.isEmpty }
        guard !tokens.isEmpty else { return }

        let highlightColor = Color.yellow.opacity(0.45)
        for token in tokens {
            var searchStart = attributed.startIndex
            while searchStart < attributed.endIndex,
                  let range = attributed[searchStart..<attributed.endIndex].range(
                      of: token,
                      options: [.caseInsensitive, .diacriticInsensitive]
                  ) {
                attributed[range].backgroundColor = highlightColor
                attributed[range].foregroundColor = .primary
                searchStart = range.upperBound
            }
        }
    }
}

// MARK: - Plain-Text Linkifier (summaries, tool cards, QA evidence)

enum PlainTextLinkifier {
    static func buildAttributedStringUncached(
        for text: String,
        workingDir: String? = nil,
        highlightQuery: String = ""
    ) -> AttributedString {
        var attributed = AttributedString(text)
        ConversationLinkDetector.linkify(
            attributed: &attributed,
            mode: .plainText,
            workingDir: workingDir
        ) { attr, range, _ in
            attr[range].foregroundColor = AppTheme.Link.prose
            attr[range].underlineStyle = .single
        }
        applySearchHighlight(to: &attributed, query: highlightQuery)
        return attributed
    }

    /// QA evidence path link: always routes through `thinktank-file://`, regardless of root prefix.
    static func buildArtifactPathAttributedString(
        for path: String,
        workingDir: String? = nil
    ) -> AttributedString {
        var attributed = AttributedString(path)
        guard let url = ConversationLinkDetector.makeExplicitArtifactPathLink(path, workingDir: workingDir) else {
            return attributed
        }
        let fullRange = attributed.startIndex..<attributed.endIndex
        guard fullRange.lowerBound < fullRange.upperBound else { return attributed }
        attributed[fullRange].link = url
        attributed[fullRange].foregroundColor = AppTheme.Link.prose
        attributed[fullRange].underlineStyle = .single
        return attributed
    }

    private static func applySearchHighlight(to attributed: inout AttributedString, query: String) {
        let tokens = query
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
            .filter { !$0.isEmpty }
        guard !tokens.isEmpty else { return }

        let highlightColor = Color.yellow.opacity(0.45)
        for token in tokens {
            var searchStart = attributed.startIndex
            while searchStart < attributed.endIndex,
                  let range = attributed[searchStart..<attributed.endIndex].range(
                      of: token,
                      options: [.caseInsensitive, .diacriticInsensitive]
                  ) {
                attributed[range].backgroundColor = highlightColor
                attributed[range].foregroundColor = .primary
                searchStart = range.upperBound
            }
        }
    }
}

// MARK: - SwiftUI Markdown View

struct MarkdownMessageView: View, Equatable {
    let text: String
    var highlightQuery: String = ""
    var visibleBlockLimit: Int? = nil
    var cacheKey: String? = nil
    var workingDir: String? = nil

    @ScaledMetric(relativeTo: .body) private var bodyFontSize: CGFloat = 14

    nonisolated static func == (lhs: MarkdownMessageView, rhs: MarkdownMessageView) -> Bool {
        guard lhs.text.utf8.count == rhs.text.utf8.count,
              lhs.highlightQuery == rhs.highlightQuery,
              lhs.visibleBlockLimit == rhs.visibleBlockLimit,
              lhs.workingDir == rhs.workingDir else {
            return false
        }
        if let lk = lhs.cacheKey, let rk = rhs.cacheKey, lk == rk {
            return lhs.text == rhs.text
        }
        return lhs.text == rhs.text
    }

    private var blocks: [MarkdownBlock] {
        MessageRenderCache.shared.markdownBlocks(for: text, cacheKey: cacheKey)
    }

    private var displayedBlocks: [MarkdownBlock] {
        if let limit = visibleBlockLimit {
            return Array(blocks.prefix(max(1, limit)))
        }
        return blocks
    }

    var body: some View {
        let rendered = displayedBlocks
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(rendered.enumerated()), id: \.offset) { index, block in
                let prev: MarkdownBlock? = index > 0 ? rendered[index - 1] : nil
                blockView(block)
                    .padding(.top, index == 0 ? 0 : topSpacing(before: block, after: prev))
            }
        }
        .textSelection(.enabled)
    }

    /// Context-aware vertical rhythm: tighter coupling between a heading or lead-in line and its
    /// following list, and generous breathing room around code wells, tables, and new sections.
    private func topSpacing(before block: MarkdownBlock, after previous: MarkdownBlock?) -> CGFloat {
        switch block {
        case .heading(let level, _):
            return level <= 2 ? 18 : 14
        case .thematicBreak:
            return 14
        case .codeBlock, .table:
            if case .heading = previous { return 8 }
            return 12
        case .blockquote:
            if case .heading = previous { return 8 }
            return 12
        case .unorderedList, .orderedList:
            if case .heading = previous { return 6 }
            if case .paragraph(let prevText) = previous {
                let trimmed = prevText.trimmingCharacters(in: .whitespacesAndNewlines)
                if trimmed.hasSuffix("：") || trimmed.hasSuffix(":") {
                    return 6
                }
            }
            return 10
        case .paragraph:
            switch previous {
            case .heading:
                return 6
            case .codeBlock, .table, .blockquote, .thematicBreak:
                return 12
            default:
                return 10
            }
        }
    }

    @ViewBuilder
    private func blockView(_ block: MarkdownBlock) -> some View {
        switch block {
        case .heading(let level, let content):
            Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery, workingDir: workingDir))
                .font(headingFont(for: level))
                .foregroundStyle(.primary)
                .lineSpacing(3)
                .fixedSize(horizontal: false, vertical: true)

        case .paragraph(let content):
            Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery, workingDir: workingDir))
                .font(.system(size: bodyFontSize))
                .foregroundStyle(.primary)
                .lineSpacing(5.5)
                .fixedSize(horizontal: false, vertical: true)

        case .codeBlock(let language, let code):
            MarkdownCodeBlockView(language: language, code: code, highlightQuery: highlightQuery, workingDir: workingDir)

        case .blockquote(let content):
            HStack(alignment: .top, spacing: 12) {
                Capsule()
                    .fill(Color.secondary.opacity(0.38))
                    .frame(width: 2.5)
                    .accessibilityHidden(true)
                Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery, workingDir: workingDir))
                    .font(.system(size: max(12.5, bodyFontSize - 0.5)))
                    .foregroundStyle(.secondary)
                    .lineSpacing(4.5)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.vertical, 2)
            .padding(.leading, 2)

        case .unorderedList(let items):
            VStack(alignment: .leading, spacing: 8) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    HStack(alignment: .top, spacing: 10) {
                        Circle()
                            .fill(Color.secondary.opacity(0.68))
                            .frame(width: 5, height: 5)
                            .padding(.top, max(6, bodyFontSize * 0.52))
                            .accessibilityHidden(true)
                        Text(MarkdownInlineRenderer.attributedString(for: item, highlightQuery: highlightQuery, workingDir: workingDir))
                            .font(.system(size: bodyFontSize))
                            .foregroundStyle(.primary)
                            .lineSpacing(4.5)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(.leading, 4)

        case .orderedList(let items):
            VStack(alignment: .leading, spacing: 9) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, pair in
                    HStack(alignment: .firstTextBaseline, spacing: 9) {
                        Text("\(pair.0).")
                            .font(.system(size: max(12, bodyFontSize - 1), weight: .semibold).monospacedDigit())
                            .foregroundStyle(.secondary)
                            .frame(minWidth: 20, alignment: .trailing)
                        Text(MarkdownInlineRenderer.attributedString(for: pair.1, highlightQuery: highlightQuery, workingDir: workingDir))
                            .font(.system(size: bodyFontSize))
                            .foregroundStyle(.primary)
                            .lineSpacing(4.5)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }

        case .table(let headers, let rows):
            MarkdownTableView(headers: headers, rows: rows, highlightQuery: highlightQuery, workingDir: workingDir)

        case .thematicBreak:
            Rectangle()
                .fill(AppTheme.Border.hairline)
                .frame(height: 1)
        }
    }

    private func headingFont(for level: Int) -> Font {
        switch level {
        case 1: return .system(size: bodyFontSize + 4, weight: .bold)
        case 2: return .system(size: bodyFontSize + 2, weight: .semibold)
        case 3: return .system(size: bodyFontSize + 0.5, weight: .semibold)
        case 4: return .system(size: bodyFontSize, weight: .semibold)
        case 5: return .system(size: max(12, bodyFontSize - 1), weight: .semibold)
        default: return .system(size: max(11.5, bodyFontSize - 1.5), weight: .semibold)
        }
    }
}

@MainActor
private final class CodeBlockUIState: ObservableObject {
    @Published var isWrapped: Bool
    @Published var isExpanded: Bool = false
    @Published var isHovered: Bool = false

    init(defaultWrapped: Bool) {
        self.isWrapped = defaultWrapped
    }
}

private struct MarkdownCodeBlockView: View {
    let language: String?
    let code: String
    let highlightQuery: String
    let workingDir: String?

    @StateObject private var copyUI = CopyFeedbackUIState()
    @StateObject private var ui: CodeBlockUIState
    @ScaledMetric(relativeTo: .body) private var codeFontSize: CGFloat = 12.5
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let collapseLineThreshold = 26
    private static let collapsedPreviewLines = 20

    init(language: String?, code: String, highlightQuery: String, workingDir: String? = nil) {
        self.language = language
        self.code = code
        self.highlightQuery = highlightQuery
        self.workingDir = workingDir
        let normalized = (language ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let defaultWrapped = normalized.isEmpty || ["text", "plaintext", "txt", "log", "output", "console"].contains(normalized)
        _ui = StateObject(wrappedValue: CodeBlockUIState(defaultWrapped: defaultWrapped))
    }

    private var headerPresentation: (icon: String, label: String) {
        let raw = (language ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty else {
            return ("doc.plaintext", "文本")
        }
        switch raw.lowercased() {
        case "text", "plaintext", "txt":
            return ("doc.plaintext", "文本")
        case "log", "output", "console", "stderr", "stdout":
            return ("terminal", "输出")
        case "bash", "sh", "zsh", "shell":
            return ("terminal", "Shell")
        case "json", "jsonc":
            return ("curlybraces", "JSON")
        case "yaml", "yml":
            return ("list.bullet.indent", "YAML")
        case "swift":
            return ("chevron.left.forwardslash.chevron.right", "Swift")
        case "go", "golang":
            return ("chevron.left.forwardslash.chevron.right", "Go")
        case "python", "py":
            return ("chevron.left.forwardslash.chevron.right", "Python")
        case "typescript", "ts", "tsx":
            return ("chevron.left.forwardslash.chevron.right", "TypeScript")
        case "javascript", "js", "jsx":
            return ("chevron.left.forwardslash.chevron.right", "JavaScript")
        case "sql":
            return ("cylinder", "SQL")
        case "html":
            return ("chevron.left.forwardslash.chevron.right", "HTML")
        case "css", "scss":
            return ("paintbrush", "CSS")
        case "rust", "rs":
            return ("chevron.left.forwardslash.chevron.right", "Rust")
        case "diff":
            return ("plus.forwardslash.minus", "Diff")
        case "markdown", "md":
            return ("doc.richtext", "Markdown")
        default:
            return ("chevron.left.forwardslash.chevron.right", raw)
        }
    }

    private var totalLineCount: Int {
        code.reduce(into: 1) { count, ch in
            if ch == "\n" { count += 1 }
        }
    }

    private var canCollapse: Bool {
        totalLineCount > Self.collapseLineThreshold
    }

    private var displayedCode: String {
        guard canCollapse && !ui.isExpanded else { return code }
        return code.split(separator: "\n", omittingEmptySubsequences: false)
            .prefix(Self.collapsedPreviewLines)
            .joined(separator: "\n")
    }

    var body: some View {
        let header = headerPresentation
        let renderedCode = MessageRenderCache.shared.highlightedCode(
            for: displayedCode,
            language: language,
            highlightQuery: highlightQuery,
            workingDir: workingDir
        )

        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                HStack(spacing: 5) {
                    Image(systemName: header.icon)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(.secondary.opacity(0.85))
                        .accessibilityHidden(true)
                    Text(header.label)
                        .font(.system(size: 11.5, weight: .medium))
                        .foregroundStyle(.secondary)
                    if canCollapse {
                        Text("· \(totalLineCount) 行")
                            .font(.system(size: 11).monospacedDigit())
                            .foregroundStyle(.tertiary)
                    }
                }

                Spacer()

                HStack(spacing: 2) {
                    Button {
                        withAnimation(AppTheme.Motion.state(reduceMotion: reduceMotion)) {
                            ui.isWrapped.toggle()
                        }
                    } label: {
                        Image(systemName: "arrow.turn.down.left")
                            .font(.system(size: 11, weight: .medium))
                    }
                    .buttonStyle(
                        InteractiveGhostButtonStyle(
                            tint: ui.isWrapped ? .accentColor : .primary,
                            horizontalPadding: 6,
                            verticalPadding: 3,
                            isActive: ui.isWrapped,
                            activeFill: Color.accentColor.opacity(0.10)
                        )
                    )
                    .accessibilityLabel(ui.isWrapped ? "取消自动换行" : "开启自动换行")
                    .help(ui.isWrapped ? "切换为横向滚动" : "自动换行")

                    Button {
                        copyUI.triggerCopy(code)
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: copyUI.copied ? "checkmark" : "doc.on.doc")
                                .font(.system(size: 11, weight: .medium))
                                .contentTransition(.symbolEffect(.replace))
                                .symbolEffect(.bounce, value: copyUI.copied)
                            Text(copyUI.copied ? "已复制" : "复制")
                                .font(.system(size: 11.5, weight: .medium))
                        }
                    }
                    .buttonStyle(
                        InteractiveGhostButtonStyle(
                            tint: copyUI.copied ? .green : .primary,
                            horizontalPadding: 7,
                            verticalPadding: 3,
                            isActive: copyUI.copied,
                            activeFill: Color.green.opacity(0.12)
                        )
                    )
                    .accessibilityLabel(copyUI.copied ? "已复制内容" : "复制内容")
                    .help("复制此段内容")
                }
                .opacity((ui.isHovered || copyUI.copied) ? 1.0 : 0.72)
                .animation(AppTheme.Motion.hover, value: ui.isHovered)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(AppTheme.Surface.codeHeader)

            Rectangle()
                .fill(AppTheme.Border.codeWell)
                .frame(height: 0.75)

            ZStack(alignment: .bottom) {
                Group {
                    if ui.isWrapped {
                        Text(renderedCode)
                            .font(.system(size: codeFontSize, design: .monospaced))
                            .lineSpacing(4.5)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.horizontal, 14)
                            .padding(.vertical, 12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        ScrollView(.horizontal, showsIndicators: false) {
                            Text(renderedCode)
                                .font(.system(size: codeFontSize, design: .monospaced))
                                .lineSpacing(4.5)
                                .textSelection(.enabled)
                                .fixedSize(horizontal: true, vertical: true)
                                .padding(.horizontal, 14)
                                .padding(.vertical, 12)
                                .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }

                if canCollapse && !ui.isExpanded {
                    LinearGradient(
                        colors: [AppTheme.Surface.codeWell.opacity(0), AppTheme.Surface.codeWell],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .frame(height: 44)
                    .allowsHitTesting(false)
                }
            }

            if canCollapse {
                Rectangle()
                    .fill(AppTheme.Border.codeWell)
                    .frame(height: 0.75)

                Button {
                    withAnimation(AppTheme.Motion.state(reduceMotion: reduceMotion)) {
                        ui.isExpanded.toggle()
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: ui.isExpanded ? "chevron.up" : "chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                        Text(ui.isExpanded ? "收起代码" : "展开全部 \(totalLineCount) 行")
                            .font(.system(size: 11.5, weight: .medium))
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 6)
                }
                .buttonStyle(
                    InteractiveGhostButtonStyle(
                        tint: .accentColor,
                        cornerRadius: 0,
                        horizontalPadding: 0,
                        verticalPadding: 0
                    )
                )
                .background(AppTheme.Surface.codeHeader.opacity(0.65))
            }
        }
        .background(AppTheme.Surface.codeWell)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                .strokeBorder(AppTheme.Border.codeWell, lineWidth: 0.75)
        )
        .onHover { hovering in
            ui.isHovered = hovering
        }
    }
}

private struct MarkdownTableView: View {
    let headers: [String]
    let rows: [[String]]
    let highlightQuery: String
    let workingDir: String?

    @ScaledMetric(relativeTo: .body) private var cellFontSize: CGFloat = 12.5

    private var columnCount: Int {
        max(headers.count, rows.map(\.count).max() ?? 0)
    }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(0..<columnCount, id: \.self) { col in
                        let cell = col < headers.count ? headers[col] : ""
                        Text(MarkdownInlineRenderer.attributedString(for: cell, highlightQuery: highlightQuery, workingDir: workingDir))
                            .font(.system(size: cellFontSize, weight: .semibold))
                            .foregroundStyle(.primary)
                            .lineSpacing(3)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .frame(minWidth: 76, maxWidth: 260, alignment: .leading)
                    }
                }
                .background(AppTheme.Surface.codeHeader)

                ForEach(Array(rows.enumerated()), id: \.offset) { rowIdx, row in
                    Rectangle()
                        .fill(AppTheme.Border.codeWell)
                        .frame(height: 0.75)
                        .gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(0..<columnCount, id: \.self) { col in
                            let cell = col < row.count ? row[col] : ""
                            Text(MarkdownInlineRenderer.attributedString(for: cell, highlightQuery: highlightQuery, workingDir: workingDir))
                                .font(.system(size: cellFontSize))
                                .foregroundStyle(.primary)
                                .lineSpacing(3)
                                .padding(.horizontal, 12)
                                .padding(.vertical, 7)
                                .frame(minWidth: 76, maxWidth: 260, alignment: .leading)
                        }
                    }
                    .background(rowIdx.isMultiple(of: 2) ? Color.clear : Color.primary.opacity(0.02))
                }
            }
        }
        .background(AppTheme.Surface.codeWell)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                .strokeBorder(AppTheme.Border.codeWell, lineWidth: 0.75)
        )
    }
}
