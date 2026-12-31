import Foundation
import SwiftUI
import Testing
@testable import ThinkTankLinkCore

// MARK: - Test Doubles

final class MockFileExistenceChecker: FileExistenceChecking, @unchecked Sendable {
    private let lock = NSLock()
    private let existingPaths: Set<String>
    private var calls: [String] = []

    init(existingPaths: Set<String> = []) {
        self.existingPaths = existingPaths
    }

    var callCount: Int {
        lock.lock(); defer { lock.unlock() }
        return calls.count
    }

    var requestedPaths: [String] {
        lock.lock(); defer { lock.unlock() }
        return calls
    }

    func fileExists(atAbsolutePath path: String) -> Bool {
        lock.lock()
        calls.append(path)
        lock.unlock()
        return existingPaths.contains(path)
    }
}

// MARK: - Helpers

private func matchedTexts(_ matches: [DetectedLinkMatch], in text: String) -> [String] {
    matches.map { String(text[$0.range]) }
}

private func markdownAttributed(_ source: String) -> AttributedString {
    (try? AttributedString(
        markdown: source,
        options: AttributedString.MarkdownParsingOptions(
            allowsExtendedAttributes: true,
            interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible
        )
    )) ?? AttributedString(source)
}

private func allLinks(in attributed: AttributedString) -> [(range: Range<AttributedString.Index>, url: URL)] {
    attributed.runs.compactMap { run in
        guard let link = run.link else { return nil }
        return (run.range, link)
    }
}

@Suite("ConversationLinkDetectorTests")
struct ConversationLinkDetectorTests {

    // MARK: 1. Web URL detection

    @Test
    func testWebURLDetectionAndPunctuationTrimming() {
        let checker = MockFileExistenceChecker()
        let dir = "/repo"

        do {
            let text = "访问 https://example.com/a?b=1&c=2 即可"
            let matches = ConversationLinkDetector.detect(in: text, mode: .inlineMarkdown, workingDir: dir, checker: checker)
            #expect(matches.count == 1)
            #expect(matchedTexts(matches, in: text) == ["https://example.com/a?b=1&c=2"])
            #expect(matches.first?.url.absoluteString == "https://example.com/a?b=1&c=2")
            #expect(matches.first?.kind == .webURL)
        }

        do {
            let text = "（详见https://example.com/docs。）"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == ["https://example.com/docs"])
        }

        do {
            let text = "https://en.wikipedia.org/wiki/Swift_(programming_language)"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == [text])
        }

        do {
            let text = "(见 https://example.com/a)"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == ["https://example.com/a"])
        }

        do {
            let text = "仓库见 www.github.com/org/repo。"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == ["www.github.com/org/repo"])
            #expect(matches.first?.url.absoluteString == "https://www.github.com/org/repo")
        }

        do {
            let text = "打开 localhost:8080/api/health 检查"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == ["localhost:8080/api/health"])
            #expect(matches.first?.url.absoluteString == "http://localhost:8080/api/health")
        }

        do {
            let text = "Vite 运行在 127.0.0.1:5173"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: checker)
            #expect(matchedTexts(matches, in: text) == ["127.0.0.1:5173"])
            #expect(matches.first?.url.absoluteString == "http://127.0.0.1:5173")
        }
    }

    // MARK: 2. Local paths & trusted roots

    @Test
    func testLocalPathDetectionAndTrustedRoots() {
        let dir = "/repo"
        let mock = MockFileExistenceChecker(existingPaths: [
            "/repo/docs/DESIGN.md",
            "/repo/README.md"
        ])

        do {
            let text = "报告在 ~/Documents/报告.pdf"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["~/Documents/报告.pdf"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "~/Documents/报告.pdf")
            #expect(decoded?.baseDir == dir)
            #expect(decoded?.allowRelative == true)
            #expect(matches[0].kind == .localPath)
        }

        do {
            let text = "文件 /Users/Admin/a.md"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["/Users/Admin/a.md"])
            #expect(ConversationLinkCodec.decode(matches[0].url)?.rawPath == "/Users/Admin/a.md")
        }

        do {
            let text = "定位 /Users/Admin/a.swift:42:10"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["/Users/Admin/a.swift:42:10"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "/Users/Admin/a.swift:42:10")
            #expect(decoded?.line == 42)
            #expect(decoded?.column == 10)
        }

        do {
            let text = "范围 /Users/Admin/a.swift#L10-L25 内"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["/Users/Admin/a.swift#L10-L25"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "/Users/Admin/a.swift#L10-L25")
            #expect(decoded?.line == 10)
        }

        do {
            let text = "运行 ./scripts/build-app.sh 并阅读 ../README.md"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["./scripts/build-app.sh", "../README.md"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "./scripts/build-app.sh")
            #expect(decoded?.allowRelative == true)
            #expect(decoded?.baseDir == dir)
        }

        // 4d implicit relative path: exists in mock under workingDir -> linked
        do {
            let text = "请修改 docs/DESIGN.md 并同步 README.md"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["docs/DESIGN.md"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "docs/DESIGN.md")
            #expect(decoded?.allowRelative == true)
            #expect(decoded?.baseDir == dir)

            // Absent in mock -> zero matches
            let emptyMatches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: dir, checker: MockFileExistenceChecker())
            #expect(emptyMatches.isEmpty)

            // No workingDir context -> 4d disabled
            let noContext = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: nil, checker: mock)
            #expect(noContext.isEmpty)
        }

        // Explicit relative path without workingDir -> allowRelative == false
        do {
            let text = "运行 ./repro.py"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: nil, checker: mock)
            #expect(matchedTexts(matches, in: text) == ["./repro.py"])
            let decoded = ConversationLinkCodec.decode(matches[0].url)
            #expect(decoded?.rawPath == "./repro.py")
            #expect(decoded?.allowRelative == false)
            #expect(decoded?.baseDir == nil)
        }
    }

    // MARK: 3. False positive suppression

    @Test
    func testFalsePositiveSuppression() {
        let samples = [
            "/api/v1/conversations",
            "/a2a/agents/:id",
            "/health",
            "application/json",
            "text/plain",
            "image/png",
            "multipart/form-data",
            "2026/12/31",
            "100/200",
            "HTTP/1.1",
            "A/B",
            "CI/CD",
            "是/否"
        ]
        let checker = MockFileExistenceChecker()
        for sample in samples {
            let text = "示例 \(sample) 结束"
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: "/repo", checker: checker)
            #expect(matches.isEmpty, "Unexpected match for \(sample): \(matchedTexts(matches, in: text))")
            let codeMatches = ConversationLinkDetector.detect(in: "示例 \(sample) 结束", mode: .codeBlock, workingDir: "/repo", checker: checker)
            #expect(codeMatches.isEmpty, "Unexpected codeBlock match for \(sample)")
        }
    }

    // MARK: 4. Inline code & quoted space paths vs shell commands

    @Test
    func testInlineCodeAndQuotedSpacePathsVsShellCommands() {
        let spacedDB = "/Users/Admin/Library/Application Support/ThinkTank/thinktank.db"
        let spacedHTML = "/Users/Admin/My Folder/report.html"
        let enoughPaths = MockFileExistenceChecker(existingPaths: [spacedDB, spacedHTML])

        do {
            let text = "数据库位于 `\(spacedDB)` 中"
            let matches = ConversationLinkDetector.detect(in: text, mode: .inlineMarkdown, workingDir: "/Users/Admin", checker: enoughPaths)
            #expect(matchedTexts(matches, in: text) == [spacedDB])
            #expect(ConversationLinkCodec.decode(matches[0].url)?.rawPath == spacedDB)
        }

        do {
            let text = #"{"path": "/Users/Admin/My Folder/report.html"}"#
            let matches = ConversationLinkDetector.detect(in: text, mode: .plainText, workingDir: "/Users/Admin", checker: enoughPaths)
            #expect(matchedTexts(matches, in: text) == [spacedHTML])
            #expect(ConversationLinkCodec.decode(matches[0].url)?.rawPath == spacedHTML)
        }

        do {
            let text = "执行 `./scripts/build-app.sh --release && ls /tmp` 即可"
            let matches = ConversationLinkDetector.detect(in: text, mode: .inlineMarkdown, workingDir: "/repo", checker: MockFileExistenceChecker())
            let texts = Set(matchedTexts(matches, in: text))
            #expect(texts.contains("./scripts/build-app.sh"))
            #expect(texts.contains("/tmp"))
            #expect(!texts.contains { $0.contains("&&") || $0.contains(" ") })
        }

        do {
            let text = "诊断 `/usr/bin/curl http://127.0.0.1:8080/health` 返回"
            let matches = ConversationLinkDetector.detect(in: text, mode: .inlineMarkdown, workingDir: "/repo", checker: MockFileExistenceChecker())
            let texts = matchedTexts(matches, in: text)
            #expect(texts.contains("http://127.0.0.1:8080/health"))
            #expect(!texts.contains { $0.contains("curl") && $0.contains("http") })
            #expect(!texts.contains { $0.contains(" ") })
            let urlMatch = matches.first { $0.kind == .webURL }
            #expect(urlMatch?.url.absoluteString == "http://127.0.0.1:8080/health")
        }

        do {
            let text = "脚本 `./run.sh staging` 启动"
            let matches = ConversationLinkDetector.detect(in: text, mode: .inlineMarkdown, workingDir: "/repo", checker: MockFileExistenceChecker())
            #expect(matchedTexts(matches, in: text) == ["./run.sh"])
        }

        do {
            let text = #"{"command": "./scripts/build-app.sh --release && ls /tmp"}"#
            let matches = ConversationLinkDetector.detect(in: text, mode: .codeBlock, workingDir: "/repo", checker: MockFileExistenceChecker())
            let texts = Set(matchedTexts(matches, in: text))
            #expect(texts.contains("./scripts/build-app.sh"))
            #expect(texts.contains("/tmp"))
            #expect(!texts.contains { $0.contains("&&") })
        }
    }

    // MARK: 5. Pass 0 markdown relative rewrite, unsafe scheme preservation, highlight coexistence

    @Test
    func testPass0MarkdownRelativeRewriteAndUnsafeSchemePreservation() {
        do {
            var attributed = markdownAttributed("[设计](docs/DESIGN.md#L10)")
            ConversationLinkDetector.linkify(
                attributed: &attributed,
                mode: .inlineMarkdown,
                workingDir: "/repo",
                checker: MockFileExistenceChecker()
            ) { attr, range, _ in
                attr[range].underlineStyle = .single
            }
            let links = allLinks(in: attributed)
            #expect(links.count == 1)
            let url = links[0].url
            #expect(url.scheme == "thinktank-file")
            #expect(url.host == "open")
            let decoded = ConversationLinkCodec.decode(url)
            #expect(decoded?.rawPath == "docs/DESIGN.md#L10")
            #expect(decoded?.baseDir == "/repo")
            #expect(decoded?.allowRelative == true)
        }

        do {
            var attributed = markdownAttributed("[设计](docs/DESIGN.md#L10)")
            ConversationLinkDetector.linkify(
                attributed: &attributed,
                mode: .inlineMarkdown,
                workingDir: nil,
                checker: MockFileExistenceChecker()
            ) { _, _, _ in }
            let url = allLinks(in: attributed).first?.url
            #expect(url != nil)
            guard let url else { return }
            let decoded = ConversationLinkCodec.decode(url)
            #expect(decoded?.allowRelative == false)
            #expect(decoded?.baseDir == nil)
            #expect(decoded?.rawPath == "docs/DESIGN.md#L10")
        }

        do {
            var attributed = markdownAttributed("[x](javascript:alert(1))")
            ConversationLinkDetector.linkify(
                attributed: &attributed,
                mode: .inlineMarkdown,
                workingDir: "/repo",
                checker: MockFileExistenceChecker()
            ) { _, _, _ in }
            let links = allLinks(in: attributed)
            #expect(links.count == 1)
            #expect(links[0].url.scheme == "javascript")
            #expect(links[0].url.absoluteString.contains("javascript:alert(1)"))
        }

        // Search highlight overlay must preserve .link on the matched subrange.
        do {
            var attributed = markdownAttributed("见 [设计](docs/DESIGN.md) 与 https://example.com/docs")
            let checker = MockFileExistenceChecker(existingPaths: ["/repo/docs/DESIGN.md"])
            ConversationLinkDetector.linkify(
                attributed: &attributed,
                mode: .inlineMarkdown,
                workingDir: "/repo",
                checker: checker
            ) { _, _, _ in }
            let linksBefore = allLinks(in: attributed)
            #expect(linksBefore.count == 2)
            let webLink = linksBefore.first { $0.url.scheme == "https" }
            #expect(webLink != nil)
            guard let range = attributed.range(of: "example"), let webLink else {
                Issue.record("Expected to find highlight token and web link")
                return
            }
            // Simulate applySearchHighlight: only background/foreground colors are written.
            attributed[range].backgroundColor = .yellow
            attributed[range].foregroundColor = .primary
            #expect(attributed[range].link == webLink.url)
        }
    }

    // MARK: 6. Slow volume stat skip & 24 KB cap

    @Test
    func testSlowVolumeSkipsStatAnd24KBCap() {
        do {
            let mock = MockFileExistenceChecker(existingPaths: ["/Volumes/NAS/repo/docs/DESIGN.md"])
            let text = "请查看 docs/DESIGN.md"
            let matches = ConversationLinkDetector.detect(
                in: text,
                mode: .plainText,
                workingDir: "/Volumes/NAS/repo",
                checker: mock
            )
            #expect(matches.isEmpty)
            #expect(mock.callCount == 0)
        }

        do {
            let filler = String(repeating: "中", count: 10_000) // 30,000 UTF-8 bytes of multi-byte characters
            let text = "查看 /Users/Admin/early.md " + filler + " /tmp/late.log"
            #expect(text.utf8.count > ConversationLinkDetector.maxScanUTF8Bytes)
            let matches = ConversationLinkDetector.detect(
                in: text,
                mode: .plainText,
                workingDir: "/repo",
                checker: MockFileExistenceChecker()
            )
            let texts = matchedTexts(matches, in: text)
            #expect(texts.contains("/Users/Admin/early.md"))
            #expect(!texts.contains("/tmp/late.log"))
            #expect(!texts.isEmpty)
        }
    }
}
