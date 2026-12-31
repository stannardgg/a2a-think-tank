import AppKit
import SwiftUI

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
    static func attributedString(for text: String, highlightQuery: String = "") -> AttributedString {
        MessageRenderCache.shared.inlineAttributedString(for: text, highlightQuery: highlightQuery)
    }

    static func buildAttributedStringUncached(for text: String, highlightQuery: String = "") -> AttributedString {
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

// MARK: - SwiftUI Markdown View

struct MarkdownMessageView: View, Equatable {
    let text: String
    var highlightQuery: String = ""
    var visibleBlockLimit: Int? = nil
    var cacheKey: String? = nil

    nonisolated static func == (lhs: MarkdownMessageView, rhs: MarkdownMessageView) -> Bool {
        guard lhs.text.utf8.count == rhs.text.utf8.count,
              lhs.highlightQuery == rhs.highlightQuery,
              lhs.visibleBlockLimit == rhs.visibleBlockLimit else {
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
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(displayedBlocks.enumerated()), id: \.offset) { index, block in
                blockView(block, isFirst: index == 0)
            }
        }
        .textSelection(.enabled)
    }

    @ViewBuilder
    private func blockView(_ block: MarkdownBlock, isFirst: Bool) -> some View {
        switch block {
        case .heading(let level, let content):
            Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery))
                .font(headingFont(for: level))
                .foregroundStyle(.primary)
                .padding(.top, isFirst ? 0 : 6)
                .padding(.bottom, 1)

        case .paragraph(let content):
            Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery))
                .font(.body)
                .foregroundStyle(.primary)
                .lineSpacing(3)
                .fixedSize(horizontal: false, vertical: true)

        case .codeBlock(let language, let code):
            MarkdownCodeBlockView(language: language, code: code, highlightQuery: highlightQuery)

        case .blockquote(let content):
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "quote.opening")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .padding(.top, 3)
                    .accessibilityHidden(true)
                Text(MarkdownInlineRenderer.attributedString(for: content, highlightQuery: highlightQuery))
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .lineSpacing(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
            )

        case .unorderedList(let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Text("•")
                            .font(.body.weight(.semibold))
                            .foregroundStyle(.secondary)
                        Text(MarkdownInlineRenderer.attributedString(for: item, highlightQuery: highlightQuery))
                            .font(.body)
                            .lineSpacing(2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            .padding(.leading, 2)

        case .orderedList(let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, pair in
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Text("\(pair.0).")
                            .font(.callout.monospacedDigit().weight(.medium))
                            .foregroundStyle(.secondary)
                            .frame(minWidth: 18, alignment: .trailing)
                        Text(MarkdownInlineRenderer.attributedString(for: pair.1, highlightQuery: highlightQuery))
                            .font(.body)
                            .lineSpacing(2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }

        case .table(let headers, let rows):
            MarkdownTableView(headers: headers, rows: rows, highlightQuery: highlightQuery)

        case .thematicBreak:
            Divider()
                .padding(.vertical, 4)
        }
    }

    private func headingFont(for level: Int) -> Font {
        switch level {
        case 1: return .title3.bold()
        case 2: return .headline.bold()
        case 3: return .subheadline.bold()
        case 4: return .callout.bold()
        case 5: return .footnote.bold()
        default: return .caption.bold()
        }
    }
}

private struct MarkdownCodeBlockView: View {
    let language: String?
    let code: String
    let highlightQuery: String
    @StateObject private var copyUI = CopyFeedbackUIState()

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text((language?.isEmpty == false) ? language! : "code")
                    .font(.system(.caption, design: .monospaced).weight(.medium))
                    .foregroundStyle(.secondary)
                Spacer()
                Button {
                    copyUI.triggerCopy(code)
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: copyUI.copied ? "checkmark" : "doc.on.doc")
                            .contentTransition(.symbolEffect(.replace))
                            .symbolEffect(.bounce, value: copyUI.copied)
                        Text(copyUI.copied ? "已复制" : "复制代码")
                    }
                    .font(.caption)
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
                .accessibilityLabel(copyUI.copied ? "已复制代码块" : "复制代码块")
                .help("复制此代码块")
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(Color.secondary.opacity(0.10))

            Divider()

            ScrollView(.horizontal, showsIndicators: true) {
                Group {
                    if !highlightQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(SearchTextHighlighter.highlightedAttributedString(code, query: highlightQuery))
                    } else {
                        Text(code)
                    }
                }
                .font(.system(size: 12, design: .monospaced))
                .foregroundStyle(.primary)
                .lineSpacing(3)
                .textSelection(.enabled)
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .background(AppTheme.codeSurface)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.85)
        )
    }
}

private struct MarkdownTableView: View {
    let headers: [String]
    let rows: [[String]]
    let highlightQuery: String

    private var columnCount: Int {
        max(headers.count, rows.map(\.count).max() ?? 0)
    }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: true) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(0..<columnCount, id: \.self) { col in
                        let cell = col < headers.count ? headers[col] : ""
                        Text(MarkdownInlineRenderer.attributedString(for: cell, highlightQuery: highlightQuery))
                            .font(.caption.bold())
                            .foregroundStyle(.primary)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 7)
                            .frame(minWidth: 72, maxWidth: 260, alignment: .leading)
                    }
                }
                .background(Color.secondary.opacity(0.12))

                ForEach(Array(rows.enumerated()), id: \.offset) { rowIdx, row in
                    Divider()
                        .gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(0..<columnCount, id: \.self) { col in
                            let cell = col < row.count ? row[col] : ""
                            Text(MarkdownInlineRenderer.attributedString(for: cell, highlightQuery: highlightQuery))
                                .font(.caption)
                                .foregroundStyle(.primary)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .frame(minWidth: 72, maxWidth: 260, alignment: .leading)
                        }
                    }
                    .background(rowIdx.isMultiple(of: 2) ? Color.clear : Color.secondary.opacity(0.04))
                }
            }
        }
        .background(AppTheme.codeSurface.opacity(0.8))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.85)
        )
    }
}
