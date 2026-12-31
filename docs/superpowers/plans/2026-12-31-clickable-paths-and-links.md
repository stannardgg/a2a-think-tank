# Clickable Conversation Paths & Chrome-Default Web Links Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make every web link, local file path, and non-image attachment across `a2a-think-tank` conversations single-click accessible on macOS, opening web URLs and local HTML files in Google Chrome by default while safely guarding executable files and context-free relative paths.

**Architecture:** Extract pure detection, URL encoding, existence caching, and routing policy into a testable SwiftPM library target (`ThinkTankLinkCore`) tested via `swift test`, while the `ThinkTankApp` executable adds AppKit `NSWorkspace` execution (`ConversationLinkRouter`), authenticated attachment caching (`AttachmentFileService`), SwiftUI `\.openURL` interception (with sheet-local Toast hosting for `QASuiteView`), and cached linkification across Markdown, code blocks, tool cards, QA cards, and summaries.

**Tech Stack:** Swift 6, SwiftPM, SwiftUI, AppKit (`NSWorkspace`, `NSEvent`, `NSPasteboard`), macOS 14+ (zero new external dependencies, zero Go backend changes).

**Spec:** `docs/superpowers/specs/2026-12-31-clickable-paths-and-links-design.md`

**Batch Docs (Chinese, self-contained per batch):** `docs/superpowers/specs/clickable-paths-and-links/00-INDEX.md` (`batch-01` .. `batch-05`)

## Global Constraints

- Zero Go backend API or SQLite schema changes; zero new `SettingsView` UI toggles.
- Zero shell process spawning (`Process` / `open -a`) — use AppKit `NSWorkspace` APIs exclusively.
- Preserve `macos-app/.build/release/ThinkTankApp` executable output so `./scripts/build-app.sh` continues to work unchanged.
- Never insert extra characters into `AttributedString`; keep `.textSelection(.enabled)` and `highlightQuery` search highlighting compatible with `.link` runs.
- Never call synchronous `stat()` on `/Volumes/` or `/Network/` paths during rendering; cap auto-link scanning at the first `24_576` UTF-8 bytes per text block.
- All macOS build/test commands use `CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache` and `--disable-sandbox`.

## Review Focus

1. **Directory `+x` bit vs executable script guard:** On macOS/Unix, every directory reports `isExecutable == true`; `isDirectory && !isPackage` must be classified as `.openDirectoryInFinder` *before* checking `isExecutable` so folders never trigger the executable-file safety guard. (Pinned in Task 2.)
2. **Literal filename containing `:digits` vs `:line[:col]` suffix:** A real file named `capture_12:30.png` must open directly rather than stripping `:30`; check literal existence first and strip `:line[:col]` / `#L10-L20` only when the literal path is absent. (Pinned in Task 2.)
3. **Markdown relative links & unsafe schemes surviving Pass 0:** `[设计](docs/DESIGN.md#L10)` must rewrite to `thinktank-file://open?...` honoring `allowRelative`, while `[x](javascript:alert(1))` must remain intact in Pass 0 and be blocked with a warning Toast on click. (Pinned in Task 1 & Task 2.)
4. **Search highlight overlapping a clickable link:** Applying `highlightQuery` after linkification must overlay yellow background without stripping `.link` attributes so matching URLs/paths stay clickable. (Pinned in Task 1 & Task 3.)
5. **macOS `.sheet` `openURL` & Toast isolation in `QASuiteView`:** Modal sheets do not show `MainContentView`'s `GlobalToastOverlay` above the sheet; `QASuiteView` must mount `.conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)` with `workingDir: nil`, blocking relative-path clicks with an interactive sheet-local "复制路径" Toast while still opening verified absolute `artifactPath` and `run.targetURL`. (Pinned in Task 2 & Task 4.)

---

## Phase Overview

| Phase / Task | Deliverable | Independent Gate |
| :--- | :--- | :--- |
| **Task 1** | `ThinkTankLinkCore`: SwiftPM test target + `ConversationLinkDetector` + `ConversationLinkCodec` + `CachedFileExistenceChecker` | `swift test --filter ConversationLinkDetectorTests` |
| **Task 2** | `ThinkTankLinkCore`: `ConversationLinkPolicy` (TDD) + `ThinkTankApp`: `ConversationLinkRouter` & `.conversationLinkHandler` modifier | `swift test --filter ConversationLinkPolicyTests` + `swift build` |
| **Task 3** | `AppTheme.Link` tokens + `MessageRenderCache` + `MarkdownMessageView` / `MarkdownInlineRenderer` / `CodeSyntaxHighlighter` integration | `swift test` + `swift build` |
| **Task 4** | `ChatView`, `HarnessViews`, `QAGovernanceCardsView`, `QASuiteView`, `ThinkTankApp` wiring (`workingDir`, `Equatable`, sheet Toast) | `swift test` + `swift build` |
| **Task 5** | `AttachmentFileService` + clickable `AttachmentFileChipButton` + cache cleanup wiring + full `.app` build check | `swift test` + `./scripts/build-app.sh` |

---

### Task 1: `ThinkTankLinkCore` — Detector, Codec, Existence Cache & SwiftPM Test Target (TDD)

**Files:**
- Modify: `macos-app/Package.swift`
- Create: `macos-app/Sources/ThinkTankLinkCore/FileExistenceChecking.swift`
- Create: `macos-app/Sources/ThinkTankLinkCore/ConversationLinkCodec.swift`
- Create: `macos-app/Sources/ThinkTankLinkCore/ConversationLinkDetector.swift`
- Test: `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkDetectorTests.swift`

**Interfaces:**
- Produces (all `public`, `Sendable`):
  - `public protocol FileExistenceChecking: Sendable { func fileExists(atAbsolutePath path: String) -> Bool }`
  - `public final class CachedFileExistenceChecker: FileExistenceChecking, @unchecked Sendable` (`shared`, `init(maxEntries: Int = 2048, ttlSeconds: TimeInterval = 5.0)`, `clear()`)
  - `public enum ConversationLinkKind: Equatable, Sendable { case webURL, fileURL, localPath }`
  - `public struct DecodedFileLink: Equatable, Sendable { public let rawPath: String; public let baseDir: String?; public let allowRelative: Bool; public let line: Int?; public let column: Int? }`
  - `public enum ConversationLinkCodec` with `encodeLocalPath(rawPath: String, baseDir: String?, allowRelative: Bool, line: Int? = nil, column: Int? = nil) -> URL?` and `decode(_ url: URL) -> DecodedFileLink?`
  - `public enum LinkDetectionMode: Sendable { case inlineMarkdown, codeBlock, plainText }`
  - `public struct DetectedLinkMatch: Equatable, Sendable { public let range: Range<String.Index>; public let url: URL; public let kind: ConversationLinkKind }`
  - `public enum ConversationLinkDetector`:
    - `public static let maxScanUTF8Bytes = 24_576`
    - `public static func detect(in text: String, mode: LinkDetectionMode, workingDir: String?, checker: any FileExistenceChecking = CachedFileExistenceChecker.shared) -> [DetectedLinkMatch]`
    - `public static func linkify(attributed: inout AttributedString, mode: LinkDetectionMode, workingDir: String?, checker: any FileExistenceChecking = CachedFileExistenceChecker.shared, styleLink: (inout AttributedString, Range<AttributedString.Index>, ConversationLinkKind) -> Void)`
    - `public static func makeExplicitArtifactPathLink(_ rawPath: String, workingDir: String?) -> URL?`
    - `public static func normalizeWorkingDir(_ raw: String?) -> String?`

- [ ] **Step 1: Add `ThinkTankLinkCore` library target and `ThinkTankLinkCoreTests` test target to `macos-app/Package.swift`**

Keep `products: [.executable(name: "ThinkTankApp", targets: ["ThinkTankApp"])]`, add `.target(name: "ThinkTankLinkCore", path: "Sources/ThinkTankLinkCore")`, add `"ThinkTankLinkCore"` to `ThinkTankApp`'s `dependencies`, and add `.testTarget(name: "ThinkTankLinkCoreTests", dependencies: ["ThinkTankLinkCore"], path: "Tests/ThinkTankLinkCoreTests")`.

- [ ] **Step 2: Write failing unit tests in `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkDetectorTests.swift`**

Include a `MockFileExistenceChecker` (`Set<String>` of existing absolute paths) and assert every case below:
- `testWebURLDetectionAndPunctuationTrimming`:
  - `https://example.com/a?b=1&c=2`
  - `（详见https://example.com/docs。）` → `https://example.com/docs`
  - `https://en.wikipedia.org/wiki/Swift_(programming_language)` keeps trailing `)`
  - `(见 https://example.com/a)` strips trailing `)`
  - `www.github.com/org/repo` → `https://www.github.com/org/repo`
  - `localhost:8080/api/health` & `127.0.0.1:5173` → `http://...`
- `testLocalPathDetectionAndTrustedRoots`:
  - `~/Documents/报告.pdf`, `/Users/Admin/a.md`, `/Users/Admin/a.swift:42:10`, `/Users/Admin/a.swift#L10-L25`, `./scripts/build-app.sh`, `../README.md`
  - Implicit relative path `docs/DESIGN.md` matches when mock contains `/repo/docs/DESIGN.md` with `workingDir: "/repo"`, and produces 0 matches when absent or when `workingDir: nil`.
  - Explicit relative path `./repro.py` with `workingDir: nil` encodes `allowRelative == false`.
- `testFalsePositiveSuppression`:
  - Zero matches for `/api/v1/conversations`, `/a2a/agents/:id`, `/health`, `application/json`, `text/plain`, `image/png`, `multipart/form-data`, `2026/12/31`, `100/200`, `HTTP/1.1`, `A/B`, `CI/CD`, `是/否`.
- `testInlineCodeAndQuotedSpacePathsVsShellCommands`:
  - Inline code `` `/Users/Admin/Library/Application Support/ThinkTank/thinktank.db` `` and JSON `{"path": "/Users/Admin/My Folder/report.html"}` match whole path when mock reports path exists.
  - Inline code `` `./scripts/build-app.sh --release && ls /tmp` ``, `` `/usr/bin/curl http://127.0.0.1:8080/health` ``, and `` `./run.sh staging` `` do NOT swallow the whole command; they extract `./scripts/build-app.sh`, `/tmp`, `http://127.0.0.1:8080/health`, and `./run.sh` individually.
- `testPass0MarkdownRelativeRewriteAndUnsafeSchemePreservation`:
  - Markdown `[设计](docs/DESIGN.md#L10)` rewrites to `thinktank-file://open?...` (`allowRelative == true` when `workingDir != nil`, `false` when `nil`).
  - Markdown `[x](javascript:alert(1))` keeps `javascript:alert(1)` untouched on `.link` for router blocking.
  - Applying a simulated search-highlight pass after `linkify` preserves `.link` on the matched subrange.
- `testSlowVolumeSkipsStatAnd24KBCap`:
  - With `workingDir: "/Volumes/NAS/repo"`, implicit relative path `docs/DESIGN.md` is not `stat`-checked (assert mock call count == 0).
  - Input larger than `24_576` bytes still links matches in the prefix and skips matches beyond `24_576` bytes without crashing on multi-byte UTF-8 boundaries.

- [ ] **Step 3: Run tests to verify they fail**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkDetectorTests`
Expected: FAIL (missing `ThinkTankLinkCore` types).

- [ ] **Step 4: Implement `FileExistenceChecking.swift`, `ConversationLinkCodec.swift`, and `ConversationLinkDetector.swift`**

Implement exact rules from Spec §3:
- `CachedFileExistenceChecker`: `NSLock`-guarded bounded dictionary (`maxEntries: 2048`, `ttlSeconds: 5.0`), immediately returns `false` without `stat` if path starts with `/Volumes/` or `/Network/`.
- `ConversationLinkCodec`: scheme `thinktank-file`, host `open`, query items `raw`, optional `base`, `allowRelative` (`"1"`/`"0"`), optional `line`, optional `col`.
- `ConversationLinkDetector`: all `NSRegularExpression` compiled as `static let`; Pass 0 → Pass 1 (`.inlineMarkdown` `.code` runs) → Pass 2 (URLs/`file://`) → Pass 3 (`.codeBlock`/`.plainText` single-line quoted paths) → Pass 4 (4a–4d) with non-overlapping occupied-range tracking, CJK/ASCII punctuation & balanced-paren trimming, and UTF-8 safe prefix clamping at `maxScanUTF8Bytes`.

- [ ] **Step 5: Run tests to verify they pass**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkDetectorTests`
Expected: PASS (all tests green).

- [ ] **Step 6: Commit**

```bash
git add macos-app/Package.swift macos-app/Sources/ThinkTankLinkCore macos-app/Tests/ThinkTankLinkCoreTests
git commit -m "feat(macos): add ThinkTankLinkCore detector, codec, and unit tests"
```

---

### Task 2: Routing Policy Engine (TDD) + AppKit `ConversationLinkRouter` & View Modifier

**Files:**
- Create: `macos-app/Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift`
- Test: `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift`
- Create: `macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift`

**Interfaces:**
- Consumes: `ConversationLinkCodec`, `DecodedFileLink` (Task 1), `ThinkTankViewModel.showToast`, `AppToast`, `GlobalToastOverlay`
- Produces:
  - In `ThinkTankLinkCore`:
    - `public struct FileInspection: Equatable, Sendable { public let exists: Bool; public let isDirectory: Bool; public let isPackage: Bool; public let isApplication: Bool; public let isExecutable: Bool }`
    - `public protocol FileInspecting: Sendable { func inspect(absolutePath: String) -> FileInspection }`
    - `public enum LinkRouteDecision: Equatable, Sendable`:
      - `.openInChrome(URL)`
      - `.openWithSystemDefault(URL)`
      - `.openDirectoryInFinder(URL)`
      - `.revealInFinder(URL)`
      - `.revealInFinderWithSafetyNotice(URL, message: String)`
      - `.blockedRelativePath(rawPath: String, message: String)`
      - `.blockedUnsupportedScheme(scheme: String, rawURL: String, message: String)`
      - `.notFound(resolvedPath: String, message: String)`
    - `public enum ConversationLinkPolicy`:
      - `public static func decide(url: URL, optionKeyHeld: Bool, homeDirectory: String, inspector: any FileInspecting) -> LinkRouteDecision`
  - In `ThinkTankApp`:
    - `@MainActor struct LinkToastSink` (`show(style:message:actionTitle:durationSeconds:onAction:)`) + SwiftUI `@Environment(\.conversationLinkToastSink)`
    - `@MainActor final class ConversationLinkRouter` (`shared`, `handle(_ url: URL, toastSink: LinkToastSink)`, `openLocalFile(_ fileURL: URL, toastSink: LinkToastSink)`)
    - `extension View { func conversationLinkHandler(vm: ThinkTankViewModel, hostSheetToastOverlay: Bool = false) -> some View }`

- [ ] **Step 1: Write failing unit tests in `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift`**

Include a `MockFileInspector` (`[String: FileInspection]`) and assert every case:
- `testWebAndLocalHTMLOpenInChrome`: `http://`, `https://`, and existing `.html`/`.htm`/`.xhtml` (even if `isExecutable == true`) → `.openInChrome`.
- `testDirectoryOpensInFinderEvenWithExecutableBit`: directory with `isDirectory: true, isPackage: false, isExecutable: true` → `.openDirectoryInFinder` (NEVER `.revealInFinderWithSafetyNotice`).
- `testExecutableGuardInterceptsHighRiskAndPlusXScripts`:
  - `.sh`, `.command`, `.app` (`isApplication: true`), `.pkg`, `.dmg`, `.pyz` (even with `isExecutable: false`) → `.revealInFinderWithSafetyNotice`.
  - `.py`, `.js`, `.ts`, `.rb`, and extensionless binary with `isExecutable: true` → `.revealInFinderWithSafetyNotice`.
  - `.py`, `.js`, `.md`, `.pdf`, `.xcodeproj` (`isPackage: true, isApplication: false`) with `isExecutable: false` → `.openWithSystemDefault`.
- `testOptionClickOverridesToRevealInFinder`: existing regular file or `.html` or `.sh` with `optionKeyHeld: true` → `.revealInFinder`.
- `testLineSuffixStrippingPrefersLiteralFilenameWithColon`:
  - Existing `/repo/capture_12:30.png` resolves literally to `/repo/capture_12:30.png`.
  - Non-existent `/repo/ChatView.swift:42:10` falls back to existing `/repo/ChatView.swift`.
  - Non-existent `/repo/ChatView.swift#L10-L25` falls back to existing `/repo/ChatView.swift`.
- `testRelativePathBlockedWhenAllowRelativeFalse`:
  - `thinktank-file://open?raw=repro.py&allowRelative=0` → `.blockedRelativePath` (does NOT fall back to `homeDirectory`).
  - `thinktank-file://open?raw=%2Ftmp%2Ftrace.zip&allowRelative=0` (existing absolute path) → `.openWithSystemDefault`.
- `testUnsupportedSchemeAndMissingFile`:
  - `javascript:alert(1)`, `applescript://x`, `smb://host/share` → `.blockedUnsupportedScheme`.
  - `mailto:a@b.com` → `.openWithSystemDefault`.
  - Missing `/Users/Admin/nope.txt` → `.notFound`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkPolicyTests`
Expected: FAIL (missing `ConversationLinkPolicy`).

- [ ] **Step 3: Implement `ConversationLinkPolicy.swift` in `ThinkTankLinkCore`**

Follow Spec §4.1–§4.2 order strictly: scheme whitelist → relative-path intercept (`allowRelative == false`) → `~` / `baseDir` resolution & literal-first `:line`/`#L` lookup → existence check → `optionKeyHeld` → directory (`isDirectory && !isPackage`) → local HTML → high-risk extensions / `isApplication` / any regular file `isExecutable` → system default.

- [ ] **Step 4: Run policy tests to verify they pass**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkPolicyTests`
Expected: PASS.

- [ ] **Step 5: Implement `macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift`**

Implement:
- `LocalFileInspector: FileInspecting` reading `URLResourceValues` (`isDirectory`, `isPackage`, `isApplication`, `isExecutable`).
- `ConversationLinkRouter.openInChrome(_ url: URL, toastSink:)`: lookup `NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.google.Chrome")`, then `/Applications/Google Chrome.app`, then `~/Applications/Google Chrome.app`; launch via `NSWorkspace.shared.open([url], withApplicationAt: chromeURL, configuration: config)` (`config.activates = true`); on missing Chrome or launch error, fallback to `NSWorkspace.shared.open(url)` with info/warning Toast.
- `ConversationLinkRouter.handle(_ url: URL, toastSink:)` and `openLocalFile(_ fileURL: URL, toastSink:)`: read `NSEvent.modifierFlags.contains(.option)`, execute `ConversationLinkPolicy.decide(...)`, fallback to `activateFileViewerSelecting` if `NSWorkspace.shared.open` fails with no default app, and wire "复制路径" / "复制链接" actions to `NSPasteboard.general`.
- `ConversationLinkHandlerModifier`: attaches `.environment(\.openURL, OpenURLAction { ... return .handled })` and `.environment(\.conversationLinkToastSink, toastSink)`; when `hostSheetToastOverlay == true`, holds local `@StateObject` toast state and overlays `GlobalToastOverlay` inside the sheet without touching `vm.toast`.

- [ ] **Step 6: Verify compilation and tests**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox`
Expected: Both PASS with 0 errors.

- [ ] **Step 7: Commit**

```bash
git add macos-app/Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift
git commit -m "feat(macos): add safe link routing policy, Chrome launcher, and sheet Toast handler"
```

---

### Task 3: Theme Tokens, Render Cache, Markdown & Plain-Text Linkification

**Files:**
- Modify: `macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Core/MessageRenderCache.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift`

**Interfaces:**
- Consumes: `ThinkTankLinkCore` (`ConversationLinkDetector`, `CachedFileExistenceChecker`, `LinkDetectionMode`)
- Produces:
  - `AppTheme.Link.prose`, `AppTheme.Link.inlineCode`, `AppTheme.Link.codeWell` (adaptive Light/Dark WCAG AA colors)
  - `MessageRenderCache.shared.inlineAttributedString(for: String, highlightQuery: String, workingDir: String?) -> AttributedString`
  - `MessageRenderCache.shared.highlightedCode(for: String, language: String?, highlightQuery: String, workingDir: String?) -> AttributedString`
  - `MessageRenderCache.shared.linkifiedPlainText(for: String, workingDir: String?, highlightQuery: String = "") -> AttributedString`
  - `MessageRenderCache.shared.linkifiedArtifactPath(_ path: String, workingDir: String?) -> AttributedString`
  - `MarkdownMessageView.workingDir: String?` (default `nil`, compared in `MarkdownMessageView.==`)

- [ ] **Step 1: Add `AppTheme.Link` tokens in `Theme.swift`**

Define `AppTheme.Link.prose`, `AppTheme.Link.inlineCode`, and `AppTheme.Link.codeWell` using `AppTheme.dynamicColor(light:dark:)` calibrated for contrast against canvas, paper cards, `inlineCodeBg`, and `codeWell`.

- [ ] **Step 2: Update `MessageRenderCache.swift`**

- Add `plainLinkCache = NSCache<NSString, Box<AttributedString>>()` (`countLimit = 1500`, `totalCostLimit = 8 * 1024 * 1024`).
- Incorporate normalized `workingDir ?? "<nil>"` into cache keys for `inlineAttributedString`, `highlightedCode`, `linkifiedPlainText`, and `linkifiedArtifactPath`.
- Call `CachedFileExistenceChecker.shared.clear()` inside `clearAll()`.

- [ ] **Step 3: Integrate `ConversationLinkDetector` into `MarkdownMessageView.swift`**

- `MarkdownInlineRenderer.buildAttributedStringUncached(for:highlightQuery:workingDir:)`:
  1. Parse Markdown via `AttributedString(markdown:options:)`.
  2. Style inline `.code` runs (`font`, `foregroundColor`, `backgroundColor`).
  3. Call `ConversationLinkDetector.linkify(attributed: &result, mode: .inlineMarkdown, workingDir: workingDir)` styling links inside `.code` runs with `AppTheme.Link.inlineCode` + `.underlineStyle = .single`, and non-code links with `AppTheme.Link.prose` + `.underlineStyle = .single`.
  4. Apply `highlightQuery` search highlighting *last*, setting only `backgroundColor` and `foregroundColor` (preserving `.link`).
- `CodeSyntaxHighlighter.highlight(code:language:highlightQuery:workingDir:)` & `buildPlainAttributedString(code:highlightQuery:workingDir:)`:
  - Call `ConversationLinkDetector.linkify(attributed: &attributed, mode: .codeBlock, workingDir: workingDir)` applying `AppTheme.Link.codeWell` + `.underlineStyle = .single` *before* `applySearchHighlight`.
- Add `PlainTextLinkifier` helper (called by `MessageRenderCache.linkifiedPlainText` & `linkifiedArtifactPath`) using `.plainText` mode and `AppTheme.Link.prose` + `.underlineStyle = .single`.
- Thread `workingDir: String? = nil` through `MarkdownMessageView` (including `==`), `blockView`, `MarkdownCodeBlockView`, and `MarkdownTableView`.

- [ ] **Step 4: Verify build and unit tests**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox`
Expected: PASS with 0 errors/warnings in modified files.

- [ ] **Step 5: Commit**

```bash
git add macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift macos-app/Sources/ThinkTankApp/Core/MessageRenderCache.swift macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift
git commit -m "feat(macos): integrate link detection into Markdown, code blocks, and render cache"
```

---

### Task 4: Wire All Conversation Surfaces, `QASuiteView`, and Root/Sheet Interceptors

**Files:**
- Modify: `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift`

**Interfaces:**
- Consumes: `ConversationLinkDetector.normalizeWorkingDir`, `MessageRenderCache.linkifiedPlainText` / `linkifiedArtifactPath`, `MarkdownMessageView(workingDir:)`, `.conversationLinkHandler(vm:hostSheetToastOverlay:)`
- Produces:
  - `ChatView.effectiveWorkingDir: String`
  - `MessageBubbleView.workingDir: String` (compared in `MessageBubbleView.==`)
  - `ToolEventCardView.workingDir: String? = nil`, `PendingApprovalDockView.workingDir: String? = nil`
  - `QAFindingCardView.workingDir: String? = nil`, `QAGovernanceEventsView.workingDir: String? = nil`

- [ ] **Step 1: Wire `effectiveWorkingDir` and plain-text linkification in `ChatView.swift`**

- Add computed `effectiveWorkingDir: String` matching `workspaceBar` priority (`conversation.workingDir` → `directAgent?.harnessConfig?.workingDir` → `FileManager.default.homeDirectoryForCurrentUser.path`, normalized via `ConversationLinkDetector.normalizeWorkingDir`).
- Pass `workingDir: effectiveWorkingDir` into `MessageBubbleView` (and add `&& lhs.workingDir == rhs.workingDir` in `MessageBubbleView.==`) and `PendingApprovalDockView`.
- Inside `MessageBubbleView`, pass `workingDir` to `MarkdownMessageView`, `ToolEventCardView`, `QAFindingCardView`, and `QAGovernanceEventsView`.
- Replace plain `Text(...)` with `Text(MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: effectiveWorkingDir))` for `conversation.rollingSummary`, `completedSummaryCard` (`keyPoints`, `headline`), `autoCompressedSummaryCard` (`tool.summary`, `keyPoints`, `liveExcerpt`), and `message.errorMessage`.

- [ ] **Step 2: Linkify `HarnessViews.swift`**

- Add `var workingDir: String? = nil` to `PendingApprovalDockView`, `PendingApprovalRowView`, and `ToolEventCardView`.
- Render `event.summary`, pretty-printed `event.argumentsJSON`, `event.output`, and non-approval `event.error` via `MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: workingDir)`.

- [ ] **Step 3: Linkify `QAGovernanceCardsView.swift` and `QASuiteView.swift`**

- In `QAGovernanceCardsView.swift`:
  - Add `var workingDir: String? = nil` to `QAGovernanceEventsView` and `QAFindingCardView`.
  - In `QAGovernanceEventsView`, keep existing card layout unchanged (do NOT add a `targetURL` row); linkify rendered `ev.stageName`, `ev.reason`, and `ev.summary`.
  - In `QAFindingCardView`, render `ev.artifactPath` with `Text("证据文件：") + Text(MessageRenderCache.shared.linkifiedArtifactPath(path, workingDir: workingDir))`, and linkify `ev.httpRequest`, `ev.httpResponse`, `ev.reproScript`, `finding.recommendation`, and `finding.description`.
- In `QASuiteView.swift`:
  - Linkify `run.targetURL` and `run.summary` via `MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: nil)`.
  - Keep `QAFindingCardView(finding: f)` using default `workingDir: nil` so relative paths in `QASuiteView` are blocked on click while verified absolute `artifactPath` opens directly.

- [ ] **Step 4: Mount `.conversationLinkHandler` in `ThinkTankApp.swift`**

- Attach `.conversationLinkHandler(vm: vm)` on `MainContentView`'s root view.
- Attach `.conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)` on `QASuiteView(vm: vm)` inside `.sheet(isPresented: $vm.showQASuiteManager)`.

- [ ] **Step 5: Verify build and unit tests**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add macos-app/Sources/ThinkTankApp/Views/ChatView.swift macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift
git commit -m "feat(macos): wire clickable links across chat, harness cards, and QASuiteView"
```

---

### Task 5: Non-Image Attachment Click-to-Open (`AttachmentFileService`) & Release Bundle Verification

**Files:**
- Create: `macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift`
- Modify: `macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`

**Interfaces:**
- Consumes: `@Environment(\.openURL)`, `@Environment(\.conversationLinkToastSink)` (Task 2), `ThinkTankViewModel.bind`, `ThinkTankViewModel.clearLocalClientCache`
- Produces:
  - `final class AttachmentFileService: @unchecked Sendable` (`shared`, `configure(baseURL: URL, authToken: String)`, `localFileURL(for attachmentID: String, fileName: String?) async throws -> URL`, `clearCache()`)
  - `AttachmentFileChipButton` in `ChatView.swift`

- [ ] **Step 1: Create `macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift`**

Modeled after `AttachmentImageService`:
- Cache directory: `~/Library/Caches/ThinkTank/attachment-open/<attachmentID>/<sanitizedFileName>` (strip `/`, `:`, `..`, control chars; preserve original extension; fallback name `"attachment"`).
- `NSLock`-protected `baseURL`, `authToken`, and `inFlight: [String: Task<URL, Error>]` request coalescing.
- Fetch `GET /api/v1/attachments/<id>/content` with `Authorization: Bearer <token>`, write atomically (`Data.write(to:options:.atomic)`), and prune oldest files when total directory size exceeds `100 * 1024 * 1024` bytes.
- `clearCache()` removes the `attachment-open` directory cleanly.

- [ ] **Step 2: Wire `AttachmentFileService` into `ThinkTankViewModel.swift`**

- In `bind(port:authToken:)`: call `AttachmentFileService.shared.configure(baseURL: api.baseURL, authToken: authToken)` alongside `AttachmentImageService.shared.configure(...)`.
- In `clearLocalClientCache()`: call `AttachmentFileService.shared.clearCache()` alongside `MessageRenderCache.shared.clearAll()`.

- [ ] **Step 3: Upgrade non-image attachment chips in `ChatView.swift`**

Replace the static non-image `HStack` inside `MessageBubbleView.expandedMessageContent` with `AttachmentFileChipButton`:
- Displays document icon (swaps to `RotatingArcSpinner` while downloading) + filename with interactive hover pill styling and `.help("单击打开附件（按住 ⌥ 单击在 Finder 中定位）")`.
- On click (reading `@Environment(\.openURL)` and `@Environment(\.conversationLinkToastSink)` — no extra closures needed on `MessageBubbleView`):
  - If `filePart.attachmentID` is present: download/locate via `AttachmentFileService.shared.localFileURL(for:fileName:)` and call `openURL(localFileURL)` (flows through `ConversationLinkRouter` with full Chrome/HTML/`+x`/`⌥` rules); on download error call `toastSink.show(style: .error, message: "无法打开附件「\(name)」：\(error.localizedDescription)")`.
  - Else if `filePart.uri` parses as `http`/`https`/`file` `URL`: call `openURL(url)`.

- [ ] **Step 4: Run Swift tests and full app bundle build**

Run:
```bash
cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox
./scripts/build-app.sh
```
Expected: All `ThinkTankLinkCoreTests` PASS and `dist/ThinkTank.app` builds cleanly with exit code 0.

- [ ] **Step 5: Commit**

```bash
git add macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift macos-app/Sources/ThinkTankApp/Views/ChatView.swift
git commit -m "feat(macos): enable single-click open for non-image conversation attachments"
```

---

## Final Manual Smoke Checklist (Post-Build on macOS)

1. Click `https://`, `www.`, `localhost:8080`, and local `.html` paths across prose, inline code, code blocks, tool cards, and QA cards → opens and activates **Google Chrome**.
2. Click `.md`, `.pdf`, `.png`, `0644` `.py`/`.js`, and folder paths → opens directly in default app / Finder.
3. Click `.sh`, `.app`, and `+x` `.py`/`.js` scripts → **does not execute**, reveals in Finder with safety Toast.
4. `⌥ Option` + click any existing file path → reveals in Finder.
5. In `QASuiteView`, click verified absolute `artifactPath` & `run.targetURL` → opens directly; click relative path → blocked with sheet-local warning Toast + working "复制路径" button.
6. Click missing path → warning Toast with working "复制路径" button; switch conversation 「操作空间」 → relative paths immediately re-resolve.
7. Click uploaded PDF / Markdown / HTML attachment chip → downloads and opens via the same router (HTML in Chrome).
8. Verify text selection copy, `⌘F` search highlight over links, and scrolling smoothness.
