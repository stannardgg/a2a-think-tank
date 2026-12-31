import Foundation
import Testing
@testable import ThinkTankLinkCore

// MARK: - Test Doubles

final class MockFileInspector: FileInspecting, @unchecked Sendable {
    private let lock = NSLock()
    private let files: [String: FileInspection]
    private var calls: [String] = []

    init(_ files: [String: FileInspection] = [:]) {
        self.files = files
    }

    var requestedPaths: [String] {
        lock.lock(); defer { lock.unlock() }
        return calls
    }

    func inspect(absolutePath: String) -> FileInspection {
        lock.lock()
        calls.append(absolutePath)
        lock.unlock()
        return files[absolutePath] ?? FileInspection(exists: false)
    }
}

// MARK: - Helpers

private let homeDirectory = "/Users/Admin"

private func localLink(_ rawPath: String, baseDir: String? = nil, allowRelative: Bool = false, line: Int? = nil, column: Int? = nil) -> URL {
    ConversationLinkCodec.encodeLocalPath(
        rawPath: rawPath,
        baseDir: baseDir,
        allowRelative: allowRelative,
        line: line,
        column: column
    )!
}

private func decideLocal(
    _ rawPath: String,
    baseDir: String? = nil,
    allowRelative: Bool = false,
    option: Bool = false,
    inspector: MockFileInspector
) -> LinkRouteDecision {
    ConversationLinkPolicy.decide(
        url: localLink(rawPath, baseDir: baseDir, allowRelative: allowRelative),
        optionKeyHeld: option,
        homeDirectory: homeDirectory,
        inspector: inspector
    )
}

private func expectRevealWithSafety(_ decision: LinkRouteDecision, _ expectedURL: URL, label: String) {
    guard case .revealInFinderWithSafetyNotice(let url, let message) = decision else {
        Issue.record("\(label): expected revealInFinderWithSafetyNotice, got \(decision)")
        return
    }
    #expect(url == expectedURL, "\(label): unexpected URL")
    #expect(!message.isEmpty, "\(label): safety notice message must not be empty")
}

private func expectBlockedRelative(_ decision: LinkRouteDecision, rawPath: String) {
    guard case .blockedRelativePath(let gotRaw, let message) = decision else {
        Issue.record("Expected blockedRelativePath, got \(decision)")
        return
    }
    #expect(gotRaw == rawPath)
    #expect(message.contains(rawPath))
}

@Suite("ConversationLinkPolicyTests")
struct ConversationLinkPolicyTests {

    // MARK: 1. Web + local HTML -> Chrome

    @Test
    func testWebAndLocalHTMLOpenInChrome() {
        let inspector = MockFileInspector([
            "/repo/index.html": FileInspection(exists: true),
            "/repo/legacy.htm": FileInspection(exists: true),
            "/repo/page.xhtml": FileInspection(exists: true, isExecutable: true),
            "/repo/run.html": FileInspection(exists: true, isExecutable: true)
        ])

        for raw in ["http://example.com/a", "https://example.com/a?b=1"] {
            let url = URL(string: raw)!
            let decision = ConversationLinkPolicy.decide(url: url, optionKeyHeld: false, homeDirectory: homeDirectory, inspector: inspector)
            #expect(decision == .openInChrome(url))
        }

        for path in ["/repo/index.html", "/repo/legacy.htm", "/repo/page.xhtml", "/repo/run.html"] {
            let expected = URL(fileURLWithPath: path)
            let decision = decideLocal(path, inspector: inspector)
            #expect(decision == .openInChrome(expected), "\(path) should open in Chrome")
        }
    }

    // MARK: 2. Directory opens in Finder even with +x traversal bit

    @Test
    func testDirectoryOpensInFinderEvenWithExecutableBit() {
        let inspector = MockFileInspector([
            "/repo/docs": FileInspection(exists: true, isDirectory: true, isPackage: false, isExecutable: true)
        ])
        let decision = decideLocal("/repo/docs", inspector: inspector)
        #expect(decision == .openDirectoryInFinder(URL(fileURLWithPath: "/repo/docs")))
    }

    // MARK: 3. Executable guard

    @Test
    func testExecutableGuardInterceptsHighRiskAndPlusXScripts() {
        let inspector = MockFileInspector([
            "/repo/build.sh": FileInspection(exists: true, isExecutable: false),
            "/repo/run.command": FileInspection(exists: true),
            "/repo/Tool.app": FileInspection(exists: true, isDirectory: true, isPackage: true, isApplication: true),
            "/repo/install.pkg": FileInspection(exists: true),
            "/repo/disk.dmg": FileInspection(exists: true),
            "/repo/bundle.pyz": FileInspection(exists: true, isExecutable: false),
            "/repo/tool.py": FileInspection(exists: true, isExecutable: true),
            "/repo/tool.js": FileInspection(exists: true, isExecutable: true),
            "/repo/tool.ts": FileInspection(exists: true, isExecutable: true),
            "/repo/tool.rb": FileInspection(exists: true, isExecutable: true),
            "/repo/thinktank-server": FileInspection(exists: true, isExecutable: true),
            "/repo/plain.py": FileInspection(exists: true, isExecutable: false),
            "/repo/plain.js": FileInspection(exists: true, isExecutable: false),
            "/repo/README.md": FileInspection(exists: true, isExecutable: false),
            "/repo/report.pdf": FileInspection(exists: true, isExecutable: false),
            "/repo/App.xcodeproj": FileInspection(exists: true, isDirectory: true, isPackage: true, isApplication: false, isExecutable: false)
        ])

        for path in [
            "/repo/build.sh", "/repo/run.command", "/repo/Tool.app",
            "/repo/install.pkg", "/repo/disk.dmg", "/repo/bundle.pyz"
        ] {
            let decision = decideLocal(path, inspector: inspector)
            expectRevealWithSafety(decision, URL(fileURLWithPath: path), label: path)
        }

        for path in [
            "/repo/tool.py", "/repo/tool.js", "/repo/tool.ts", "/repo/tool.rb", "/repo/thinktank-server"
        ] {
            let decision = decideLocal(path, inspector: inspector)
            expectRevealWithSafety(decision, URL(fileURLWithPath: path), label: path)
        }

        for path in [
            "/repo/plain.py", "/repo/plain.js", "/repo/README.md", "/repo/report.pdf", "/repo/App.xcodeproj"
        ] {
            let decision = decideLocal(path, inspector: inspector)
            #expect(decision == .openWithSystemDefault(URL(fileURLWithPath: path)), "\(path) should open with default app")
        }
    }

    // MARK: 4. Option-click override

    @Test
    func testOptionClickOverridesToRevealInFinder() {
        let inspector = MockFileInspector([
            "/repo/notes.md": FileInspection(exists: true),
            "/repo/index.html": FileInspection(exists: true),
            "/repo/build.sh": FileInspection(exists: true)
        ])
        for path in ["/repo/notes.md", "/repo/index.html", "/repo/build.sh"] {
            let decision = decideLocal(path, option: true, inspector: inspector)
            #expect(decision == .revealInFinder(URL(fileURLWithPath: path)), "\(path) option-click should reveal")
        }
    }

    // MARK: 5. Literal colon filename first, then strip line suffix

    @Test
    func testLineSuffixStrippingPrefersLiteralFilenameWithColon() {
        let inspector = MockFileInspector([
            "/repo/capture_12:30.png": FileInspection(exists: true),
            "/repo/ChatView.swift": FileInspection(exists: true)
        ])

        let literal = decideLocal("/repo/capture_12:30.png", inspector: inspector)
        #expect(literal == .openWithSystemDefault(URL(fileURLWithPath: "/repo/capture_12:30.png")))

        let lineCol = decideLocal("/repo/ChatView.swift:42:10", inspector: inspector)
        #expect(lineCol == .openWithSystemDefault(URL(fileURLWithPath: "/repo/ChatView.swift")))

        let lineRange = decideLocal("/repo/ChatView.swift#L10-L25", inspector: inspector)
        #expect(lineRange == .openWithSystemDefault(URL(fileURLWithPath: "/repo/ChatView.swift")))
    }

    // MARK: 6. Relative path blocked when allowRelative == false

    @Test
    func testRelativePathBlockedWhenAllowRelativeFalse() {
        // Even if a same-named file exists in the home directory, QASuiteView-style links must not fall back to ~.
        let inspector = MockFileInspector([
            "/Users/Admin/repro.py": FileInspection(exists: true, isExecutable: false),
            "/tmp/trace.zip": FileInspection(exists: true),
            "/repo/repro.py": FileInspection(exists: true)
        ])

        let blocked = decideLocal("repro.py", baseDir: nil, allowRelative: false, inspector: inspector)
        expectBlockedRelative(blocked, rawPath: "repro.py")
        #expect(inspector.requestedPaths.isEmpty)

        let absolute = decideLocal("/tmp/trace.zip", baseDir: nil, allowRelative: false, inspector: inspector)
        #expect(absolute == .openWithSystemDefault(URL(fileURLWithPath: "/tmp/trace.zip")))

        // With a valid working-dir context, relative paths resolve against baseDir.
        let resolved = decideLocal("repro.py", baseDir: "/repo", allowRelative: true, inspector: inspector)
        #expect(resolved == .openWithSystemDefault(URL(fileURLWithPath: "/repo/repro.py")))
    }

    // MARK: 7. Unsupported schemes, mailto, missing files

    @Test
    func testUnsupportedSchemeAndMissingFile() {
        let inspector = MockFileInspector()

        for raw in ["javascript:alert(1)", "applescript://x", "smb://host/share"] {
            let url = URL(string: raw)!
            let decision = ConversationLinkPolicy.decide(url: url, optionKeyHeld: false, homeDirectory: homeDirectory, inspector: inspector)
            guard case .blockedUnsupportedScheme(let scheme, let rawURL, let message) = decision else {
                Issue.record("Expected blockedUnsupportedScheme for \(raw), got \(decision)")
                continue
            }
            #expect(scheme == url.scheme?.lowercased())
            #expect(rawURL == url.absoluteString)
            #expect(message.contains(scheme))
        }

        let mailto = URL(string: "mailto:a@b.com")!
        let mailDecision = ConversationLinkPolicy.decide(url: mailto, optionKeyHeld: false, homeDirectory: homeDirectory, inspector: inspector)
        #expect(mailDecision == .openWithSystemDefault(mailto))

        let missing = decideLocal("/Users/Admin/nope.txt", inspector: inspector)
        guard case .notFound(let resolvedPath, let message) = missing else {
            Issue.record("Expected notFound, got \(missing)")
            return
        }
        #expect(resolvedPath == "/Users/Admin/nope.txt")
        #expect(message.contains("/Users/Admin/nope.txt"))
    }
}
