# 第 2 批：安全路由策略引擎、Chrome 启动器与全局/弹窗拦截修饰器

- **所属系列**：对话文件路径与网页链接单击直达（总览见 [`00-INDEX.md`](./00-INDEX.md)）
- **前置依赖**：第 1 批（[`batch-01-detector-and-core.md`](./batch-01-detector-and-core.md)）已完成且单测全绿
- **执行模式**：策略引擎严格 TDD（先写单测跑红 → 实现跑绿），随后实现 AppKit 路由执行层与 SwiftUI 修饰器

---

## 1. 涉及文件清单

- **新建**：`macos-app/Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift`
- **新建（测试）**：`macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift`
- **新建**：`macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift`

---

## 2. 本批硬约束与禁止事项

1. **零 Shell 启动**：仅使用 `NSWorkspace.shared` 原生 API 启动 Chrome、打开文件或定位 Finder，禁止调用 `Process` / `open -a`。
2. **目录判定必须先于 `+x` 守卫**：macOS/Unix 上所有目录默认具备 `+x` 遍历权限（`isExecutable == true`），必须先判定 `isDirectory && !isPackage` 放行至 Finder 打开，绝不能把目录误判为可执行文件。
3. **带 `+x` 的任意脚本一律拦截**：不仅拦截 `.sh`/`.command`/`.app`/`.pkg`/`.dmg`，**任意具备 POSIX `+x`（`isExecutable == true`）的常规文件**（包括带 `+x` 的 `.py`/`.js`/`.ts`/`.rb`/`.pl` 等脚本与无扩展名二进制）一律改为 Finder 定位并提示；不带 `+x` 的 `.py`/`.js` 放行给默认编辑器。
4. **`QASuiteView` 相对路径拦截**：当 `allowRelative == false` 且路径为相对路径（非 `/`、非 `~` 开头）时，立即拦截并弹警告 Toast +「复制路径」，绝不回退到 `~`。
5. **Sheet 内独立 Toast 承载**：当 `hostSheetToastOverlay == true` 时，修饰器必须在弹窗内部维护局部 `AppToast` 状态并叠加 `GlobalToastOverlay`，绝不写入主窗口 `vm.toast`（防止被 macOS 模态 Sheet 遮挡导致无法点击「复制路径」）。

---

## 3. 接口契约

### 3.1 输入依赖（Consumes）
- 第 1 批：`ConversationLinkCodec.decode(_:) -> DecodedFileLink?`
- 既有应用层：`ThinkTankViewModel.showToast(style:message:undoTitle:durationSeconds:onUndo:)`、`AppToast`、`GlobalToastOverlay`（`Views/Components/Theme.swift`）

### 3.2 对外产出（Produces，供第 4、5 批调用）

```swift
// Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift
public struct FileInspection: Equatable, Sendable {
    public let exists: Bool
    public let isDirectory: Bool
    public let isPackage: Bool
    public let isApplication: Bool
    public let isExecutable: Bool
    public init(exists: Bool, isDirectory: Bool = false, isPackage: Bool = false, isApplication: Bool = false, isExecutable: Bool = false)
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

public enum ConversationLinkPolicy {
    public static func decide(
        url: URL,
        optionKeyHeld: Bool,
        homeDirectory: String,
        inspector: any FileInspecting
    ) -> LinkRouteDecision
}

// Sources/ThinkTankApp/Core/ConversationLinkRouter.swift
@MainActor
struct LinkToastSink {
    let show: @MainActor (
        _ style: AppToast.Style,
        _ message: String,
        _ actionTitle: String?,
        _ durationSeconds: Double,
        _ onAction: (@MainActor () async -> Void)?
    ) -> Void
}

extension EnvironmentValues {
    var conversationLinkToastSink: LinkToastSink { get set }
}

@MainActor
final class ConversationLinkRouter {
    static let shared: ConversationLinkRouter
    func handle(_ url: URL, toastSink: LinkToastSink)
    func openLocalFile(_ fileURL: URL, toastSink: LinkToastSink)
}

extension View {
    func conversationLinkHandler(
        vm: ThinkTankViewModel,
        hostSheetToastOverlay: Bool = false
    ) -> some View
}
```

---

## 4. 完整设计规则与实现细则

### 4.1 协议分发矩阵（`ConversationLinkPolicy.decide`）
```text
收到点击 URL
 ├─ scheme ∈ {"http", "https"}
 │    └─► .openInChrome(url)
 │
 ├─ scheme == "mailto"
 │    └─► .openWithSystemDefault(url)
 │
 ├─ scheme == "file"
 │    └─► decideLocalFile(rawPath: url.path, baseDir: nil, allowRelative: false, ...)
 │
 ├─ scheme == "thinktank-file"
 │    ├─ 解析 query: raw, base, allowRelative, line, col
 │    └─► decideLocalFile(rawPath: raw, baseDir: base, allowRelative: allowRelative, ...)
 │
 └─ 其他任意 scheme（javascript / applescript / osascript / smb / afp / ssh 等）
      └─► .blockedUnsupportedScheme(scheme: scheme, rawURL: url.absoluteString,
            message: "已拦截不支持的链接协议：\(scheme)")
```

### 4.2 本地文件决策顺序（`decideLocalFile`，严格按 1 → 6 顺序）

1. **首尾清理与相对路径拦截**：
   - 裁剪 `rawPath` 首尾空白；若带嵌套 `file://` 前缀转为 `URL.path`；
   - 若不以 `/` 开头也不以 `~` 开头（即相对路径）且 `allowRelative == false`（如 `QASuiteView`）：
     - 返回 `.blockedRelativePath(rawPath: rawPath, message: "当前视图缺少操作空间上下文，已拦截相对路径的直接打开：\(abbreviate(rawPath))")`。
2. **路径解析与字面冒号优先查找**：
   - 若以 `~` 开头：用传入的 `homeDirectory` 展开（不直接写死 `NSHomeDirectory()`，确保单测可控）；
   - 若为相对路径：以 `baseDir`（空时取 `homeDirectory`）拼接并执行 `URL(fileURLWithPath:).standardizedFileURL.path`；
   - **优先查字面路径**：调 `inspector.inspect(absolutePath: literalPath)`，若 `exists == true` 则命中（保护 `capture_12:30.png` 这类本身含 `:数字` 的文件名）；
   - 若字面不存在且末尾匹配定位后缀（`:\d+(?::\d+)?$` 或 `#L\d+(?:-L?\d+)?$`）：剥离后缀后再次 `inspector.inspect`；若 `exists == true` 则命中；
   - 若仍不存在：返回 `.notFound(resolvedPath: resolvedCandidate, message: "文件或目录不存在：\(abbreviate(resolvedCandidate))")`。
3. **`⌥ Option` 修饰键优先判定**：
   - 若 `optionKeyHeld == true` → 返回 `.revealInFinder(resolvedURL)`。
4. **普通目录**（必须在第 6 步之前）：
   - 若 `inspection.isDirectory && !inspection.isPackage` → 返回 `.openDirectoryInFinder(resolvedURL)`。
5. **本地网页文件**：
   - 若 `!inspection.isDirectory` 且扩展名（小写）∈ `{"html", "htm", "xhtml"}` → 返回 `.openInChrome(resolvedURL)`。
6. **高危/可执行目标守卫**：
   满足以下**任一**条件即返回 `.revealInFinderWithSafetyNotice(resolvedURL, message: "出于安全考虑，已在 Finder 中定位该可执行文件（未直接运行）")`：
   - `inspection.isApplication == true`；
   - 扩展名（小写）属于无条件高危集合（不论是否带 `+x`）：
     ```text
     app, command, tool, sh, bash, zsh, csh, fish,
     pkg, mpkg, dmg, scpt, scptd, applescript,
     workflow, action, osax, prefpane, qlgenerator, kext,
     jar, exe, bat, cmd, msi, ps1, pyz, run, out, bin
     ```
   - **任意常规文件（`!isDirectory && !isPackage`）且 `inspection.isExecutable == true`**（即 POSIX `+x`）：涵盖带 `+x` 的 `.py`、`.pyw`、`.js`、`.mjs`、`.cjs`、`.ts`、`.rb`、`.pl`、`.php`、`.lua`、`.swift`、`.awk` 等脚本以及无扩展名可执行二进制（如 `backend/bin/thinktank-server`）。
   - *注*：不带 `+x` 的普通源码文件（如 `0644` 的 `.py`/`.js`/`.swift`/`.go`）跳过本步进入第 7 步。
7. **常规文件与安全文档包**：
   - 返回 `.openWithSystemDefault(resolvedURL)`（如 `.md`、`.pdf`、`.png`、`0644` `.py`/`.js`、`.docx`、`.pages`、`.xcodeproj`）。

### 4.3 Google Chrome 启动器与 AppKit 执行细则（`ConversationLinkRouter`）

1. **Chrome 应用定位顺序**（不探测 Canary/Beta）：
   - `NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.google.Chrome")`
   - `/Applications/Google Chrome.app`（存在性检查）
   - `~/Applications/Google Chrome.app`（存在性检查）
2. **启动与回退**：
   - 找到 Chrome：
     ```swift
     let config = NSWorkspace.OpenConfiguration()
     config.activates = true
     NSWorkspace.shared.open([url], withApplicationAt: chromeAppURL, configuration: config) { _, error in ... }
     ```
     若回调 `error != nil`：在 `MainActor` 回退 `NSWorkspace.shared.open(url)` 并弹 Toast（`.warning`，`"Google Chrome 打开失败，已改用系统默认浏览器"`）。
   - 未安装 Chrome：调用 `NSWorkspace.shared.open(url)` 并弹 Toast（`.info`，`"未检测到 Google Chrome，已使用系统默认浏览器打开"`）。
3. **默认应用打开失败降级**：
   - 执行 `.openWithSystemDefault(url)`（文件 URL）时使用 `NSWorkspace.shared.open(url, configuration: config)`；若报错（例如无关联应用），自动降级调用 `NSWorkspace.shared.activateFileViewerSelecting([url])` 并弹 Toast（`.info`，`"未找到默认打开方式，已在 Finder 中定位"`）。
4. **Toast 复制动作与路径缩写**：
   - `.blockedRelativePath`、`.notFound`：停留 `4.5s`，按钮 `actionTitle: "复制路径"`，点击将路径写入 `NSPasteboard.general` 并弹 `.success` Toast `"已复制路径"`；
   - `.blockedUnsupportedScheme`：停留 `4.5s`，按钮 `actionTitle: "复制链接"`，点击将原始 URL 写入剪贴板并弹 `.success` Toast `"已复制链接"`；
   - 过长路径在 Toast 展示文案中超过 48 字符时做中间省略（保留头尾目录与文件名），复制动作始终复制完整未省略路径。
5. **Sheet 内独立 Toast 承载**：
   - `ConversationLinkHandlerModifier` 在 `hostSheetToastOverlay == false` 时将 `LinkToastSink` 桥接到 `vm.showToast(...)`；
   - 在 `hostSheetToastOverlay == true` 时在修饰器内部持有 `@StateObject private var sheetToast = SheetToastState()`，并在 `.overlay(alignment: .bottom)` 渲染 `GlobalToastOverlay`（样式、动画与主窗口一致，点击按钮后执行 `onAction` 并自动消失）。

---

## 5. 分步执行清单

- [ ] **Step 1**：编写 `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift`，使用 `MockFileInspector` 覆盖以下 7 组用例：
  1. `testWebAndLocalHTMLOpenInChrome`（`http://`、`https://`、`.html`/`.htm`/`.xhtml` 含带 `+x` 的 `.html` 全部 → `.openInChrome`）；
  2. `testDirectoryOpensInFinderEvenWithExecutableBit`（`isDirectory: true, isPackage: false, isExecutable: true` → `.openDirectoryInFinder`）；
  3. `testExecutableGuardInterceptsHighRiskAndPlusXScripts`（`.sh`/`.command`/`.app`/`.pkg`/`.dmg`/`.pyz` 无 `+x` 也拦截；`.py`/`.js`/`.ts`/`.rb`/无扩展名带 `+x` 拦截；`0644` `.py`/`.js`/`.md`/`.pdf`/`.xcodeproj` 放行 `.openWithSystemDefault`）；
  4. `testOptionClickOverridesToRevealInFinder`（`optionKeyHeld: true` 对普通文件、`.html`、`.sh` 均返回 `.revealInFinder`）；
  5. `testLineSuffixStrippingPrefersLiteralFilenameWithColon`（`/repo/capture_12:30.png` 字面命中；`/repo/ChatView.swift:42:10` 与 `#L10-L25` 剥离后命中 `/repo/ChatView.swift`）；
  6. `testRelativePathBlockedWhenAllowRelativeFalse`（`thinktank-file://open?raw=repro.py&allowRelative=0` → `.blockedRelativePath`；同参数下绝对路径 `/tmp/trace.zip` → `.openWithSystemDefault`）；
  7. `testUnsupportedSchemeAndMissingFile`（`javascript:`、`applescript:`、`smb:` → `.blockedUnsupportedScheme`；`mailto:` → `.openWithSystemDefault`；缺失路径 → `.notFound`）。
- [ ] **Step 2**：运行策略测试确认初始失败（RED）：
  ```bash
  cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkPolicyTests
  ```
- [ ] **Step 3**：实现 `macos-app/Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift`。
- [ ] **Step 4**：运行策略测试确认全绿（GREEN）。
- [ ] **Step 5**：实现 `macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift`（含 `LocalFileInspector`、Chrome 启动器、`LinkToastSink`、`@Environment(\.conversationLinkToastSink)`、`ConversationLinkHandlerModifier`）。
- [ ] **Step 6**：运行全量 `swift test` 与 `swift build` 验证。
- [ ] **Step 7**：提交本批变更。

---

## 6. 完成门禁与提交规范

```bash
cd macos-app \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox
```

预期结果：`ConversationLinkDetectorTests` 与 `ConversationLinkPolicyTests` 全部 PASS，`swift build` 退出码 0。

```bash
git add macos-app/Sources/ThinkTankLinkCore/ConversationLinkPolicy.swift macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkPolicyTests.swift macos-app/Sources/ThinkTankApp/Core/ConversationLinkRouter.swift
git commit -m "feat(macos): add safe link routing policy, Chrome launcher, and sheet Toast handler"
```
