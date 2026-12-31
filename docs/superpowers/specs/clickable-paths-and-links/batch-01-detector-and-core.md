# 第 1 批：核心识别引擎、内部编码协议与 SwiftPM 单测基础设施

- **所属系列**：对话文件路径与网页链接单击直达（总览见 [`00-INDEX.md`](./00-INDEX.md)）
- **前置依赖**：无（首个执行批次）
- **执行模式**：TDD（先写单测跑红 → 实现代码跑绿 → 提交）

---

## 1. 涉及文件清单

- **修改**：`macos-app/Package.swift`
- **新建**：`macos-app/Sources/ThinkTankLinkCore/FileExistenceChecking.swift`
- **新建**：`macos-app/Sources/ThinkTankLinkCore/ConversationLinkCodec.swift`
- **新建**：`macos-app/Sources/ThinkTankLinkCore/ConversationLinkDetector.swift`
- **新建（测试）**：`macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkDetectorTests.swift`

---

## 2. 本批硬约束与禁止事项

1. **保持可执行产物不变**：`macos-app/Package.swift` 必须保留 `products: [.executable(name: "ThinkTankApp", targets: ["ThinkTankApp"])]`，确保 `./scripts/build-app.sh` 所需的 `macos-app/.build/release/ThinkTankApp` 路径与入口不变。
2. **零外部依赖、零 UI 耦合**：`ThinkTankLinkCore` 仅依赖 `Foundation`（可读写 `AttributedString` 的 `Foundation` 作用域），不得依赖 `SwiftUI` 视图层或业务 ViewModel。
3. **预编译正则**：所有 `NSRegularExpression` 必须编译为 `static let` 常量，不得在调用路径中重复编译。
4. **慢盘与超大文本保护**：
   - `CachedFileExistenceChecker` 对 `/Volumes/` 或 `/Network/` 开头的路径直接返回 `false`（禁止同步 `stat()` 阻塞主线程）；
   - 单段超过 `24_576` UTF-8 字节时，仅在 UTF-8 安全字符边界内扫描前 `24_576` 字节，禁止越界崩溃或全量扫描超长日志。
5. **零额外字符插入**：`linkify` 仅给已有文本区间附加 `.link` 与样式回调，严禁修改或插入任何字符（保证复制原文 100% 一致）。

---

## 3. 接口契约

### 3.1 输入依赖（Consumes）
- 仅 `Foundation` 标准库（Swift 6 / macOS 14+）。

### 3.2 对外产出（Produces，供第 2、3、4 批直接调用）

```swift
// FileExistenceChecking.swift
public protocol FileExistenceChecking: Sendable {
    func fileExists(atAbsolutePath path: String) -> Bool
}

public final class CachedFileExistenceChecker: FileExistenceChecking, @unchecked Sendable {
    public static let shared: CachedFileExistenceChecker
    public init(maxEntries: Int = 2048, ttlSeconds: TimeInterval = 5.0)
    public func fileExists(atAbsolutePath path: String) -> Bool
    public func clear()
}

// ConversationLinkCodec.swift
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
}

public enum ConversationLinkCodec {
    public static let scheme = "thinktank-file"
    public static let host = "open"
    public static func encodeLocalPath(
        rawPath: String,
        baseDir: String?,
        allowRelative: Bool,
        line: Int? = nil,
        column: Int? = nil
    ) -> URL?
    public static func decode(_ url: URL) -> DecodedFileLink?
}

// ConversationLinkDetector.swift
public enum LinkDetectionMode: Sendable {
    case inlineMarkdown
    case codeBlock
    case plainText
}

public struct DetectedLinkMatch: Equatable, Sendable {
    public let range: Range<String.Index>
    public let url: URL
    public let kind: ConversationLinkKind
}

public enum ConversationLinkDetector {
    public static let maxScanUTF8Bytes = 24_576
    public static func normalizeWorkingDir(_ raw: String?) -> String?
    public static func makeExplicitArtifactPathLink(_ rawPath: String, workingDir: String?) -> URL?
    public static func detect(
        in text: String,
        mode: LinkDetectionMode,
        workingDir: String?,
        checker: any FileExistenceChecking = CachedFileExistenceChecker.shared
    ) -> [DetectedLinkMatch]
    public static func linkify(
        attributed: inout AttributedString,
        mode: LinkDetectionMode,
        workingDir: String?,
        checker: any FileExistenceChecking = CachedFileExistenceChecker.shared,
        styleLink: (inout AttributedString, Range<AttributedString.Index>, ConversationLinkKind) -> Void
    )
}
```

---

## 4. 完整设计规则与实现细则

### 4.1 基准目录规整（`normalizeWorkingDir`）
- 输入 `nil` 或裁剪空白后为空字符串 → 返回 `nil`（表示无操作空间上下文，如 `QASuiteView`）。
- 输入非空路径 → 展开前导 `~`（`NSString.expandingTildeInPath`）并标准化去尾斜杠（根 `/` 除外）。

### 4.2 内部协议编码格式（`ConversationLinkCodec`）
- 统一构造为：
  ```text
  thinktank-file://open?raw=<URLQueryEncoded>&base=<OptionalURLQueryEncoded>&allowRelative=<0|1>&line=<OptionalInt>&col=<OptionalInt>
  ```
- 规则：
  - 当 `workingDir != nil` 时，传 `base = workingDir` 且 `allowRelative = true`（编码为 `"1"`）；
  - 当 `workingDir == nil` 时，省略 `base` 且 `allowRelative = false`（编码为 `"0"`）；
  - `makeExplicitArtifactPathLink(_ rawPath: String, workingDir: String?)` 用于 QA 证据卡片的 `ev.artifactPath`：无论根前缀为何，一律编码为 `thinktank-file://open?...`（若 `rawPath` 裁剪空白后为空返回 `nil`）。
- Web URL（`https://` / `http://`）和显式 `file://` URL 保持标准 URL，不使用 `thinktank-file://`。

### 4.3 扫描优先级与区间互斥（Pass 0 → Pass 4）

对 `AttributedString` 按以下**严格顺序**扫描；已命中的区间记录到 occupied ranges，后续 Pass 绝不重叠覆盖：

#### Pass 0：保留并规整既有 Markdown 链接（在 `linkify` 中执行）
- 遍历 `attributed.runs` 中已有 `run.link != nil` 的区间并标记为已占用：
  - 若 `url.scheme == nil`（Markdown 相对路径链接，如 `[设计](docs/DESIGN.md#L10)`、`[脚本](./build.sh)`）：将其重写为 `ConversationLinkCodec.encodeLocalPath(rawPath: url.relativeString, baseDir: normalizedWorkingDir, allowRelative: normalizedWorkingDir != nil)`，避免 SwiftUI 丢弃无 scheme 链接；
  - 若 `url.scheme` 为 `http` / `https` / `file` / `mailto`：保留原 URL；
  - 若 `url.scheme` 不在白名单内（如 `javascript:`、`applescript:`）：**原样保留** `.link`，交由第 2 批路由层点击时拦截并警告（不可静默清除）；
  - 对既有有效链接按种类调用 `styleLink`。

#### Pass 1：行内反引号代码整段路径/网址识别（仅 `mode == .inlineMarkdown`）
对每个带有 `inlinePresentationIntent?.contains(.code) == true` 且尚无 `.link` 的 run，裁剪首尾空白（记录内部精确范围，不把首尾空格染色）：
1. 整段完全匹配合法 Web URL（`https?://...`、`www....`、`localhost:\d+...`、`127.0.0.1:\d+...`）或 `file:///...` → 整段链接化；
2. 整段不含换行符与非法控制字符，且以 `~/`、`./`、`../` 或受信任根前缀（见 4.4）开头：
   - **不含空白字符的单段路径**：直接整段链接化（不做渲染期 `stat`，已删除路径点击仍可提示+复制）；
   - **含空格的多段路径**（例如 `~/Library/Application Support/ThinkTank/thinktank.db` 或 `/Users/Admin/My Docs/report.pdf`）：**双门控防误吞命令**：
     - 门控 A（语法排除 Shell 命令）：若包含 ` && `、` || `、` | `、` ; `、` > `、` < `、` --`、` -` 后接英文字母，或以 `/bin/`、`/sbin/`、`/usr/bin/`、`/usr/sbin/` 开头 → 判定为命令而非单一路径，放弃整段匹配；
     - 门控 B（缓存存在性校验）：展开 `~`（或拼接 `workingDir`）、剥离可选尾部 `:line[:col]` / `#L...` 后，若未落入 `/Volumes/` 或 `/Network/` 且 `checker.fileExists(atAbsolutePath:)` 为 `true` → 整段链接化；否则放弃整段匹配，回落至 Pass 2–4 逐项提取其中的路径与 URL；
3. 不带前导斜杠、不含空白的相对路径或带已知后缀的单文件名（如 `docs/DESIGN.md:42`、`README.md`、`Package.swift`、`go.mod`）：仅当 `normalizedWorkingDir != nil`、通过防误报过滤（见 4.5）且 `checker.fileExists` 确认存在时整段链接化。
- 若整段未命中（如 `` `./scripts/build-app.sh --release && ls /tmp` ``、`` `./run.sh staging` ``、`` `cat /Users/Admin/a.txt && curl https://example.com` ``），不标记占用，交由 Pass 2–4 提取内部子串。

#### Pass 2：网页链接（Web URL）与 `file://` URL
1. **带协议 URL**：
   - `https?://[^\s<>"'`\u{3000}]+`（支持 IPv4、IPv6 `[::1]:8080`、`localhost:8080`、中文与 Percent 编码路径及查询串）；
   - `file://[^\s<>"'`\u{3000}]+`。
2. **裸 `www.` 域名**：
   - 前边界不得为字母、数字、`_`、`.`、`@`、`/`；
   - 模式：`www\.[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+(?::\d+)?(?:/[^\s<>"'`\u{3000}]*)?`；
   - 自动补全 `https://` 构造 URL。
3. **裸本地调试地址**：
   - 前边界不得为字母、数字、`.`、`@`、`/`；
   - 模式：`(?:localhost|127\.0\.0\.1):\d{2,5}(?:/[^\s<>"'`\u{3000}]*)?`；
   - 自动补全 `http://` 构造 URL。

#### Pass 3：代码/JSON 引号内路径（仅 `mode == .codeBlock || mode == .plainText`）
- 扫描单行双引号 `"..."` 或单引号 `'...'` 字符串内部内容（绝不吞入引号本身）；
- 若引号内完整值以 `~/`、`./`、`../` 或受信任根前缀开头：
  - 不含空白：直接将引号内部区间标记为本地路径链接；
  - 包含空白：执行与 Pass 1 完全相同的**双门控**（排除 Shell 运算符/参数及 `/bin/`、`/sbin/`、`/usr/bin/`、`/usr/sbin/` 前缀 + `checker.fileExists` 校验），通过才整段标记；未通过则不占用区间，交由 Pass 2/4 拆解（保证 `{"command": "./scripts/build-app.sh --release && ls /tmp"}` 不会被吞成单一路径）。

#### Pass 4：普通本地文件路径
对所有剩余未占用区间扫描（支持尾部可选定位后缀 `(?::(\d+)(?::(\d+))?|#L(\d+)(?:-L?\d+)?)` 并提取 `line`/`col`）：
- **4a. 主目录路径（`~/...`）**：前边界非字母数字；以 `~/` 开头且后接非空路径段；不 `stat`。
- **4b. 受信任绝对路径**：前边界非字母数字与 `/`；以 4.4 白名单根前缀开头；不 `stat`。
- **4c. 显式相对路径（`./...`、`../...`）**：前边界非字母数字与 `.`；至少包含 1 个有效路径段；不 `stat`（`workingDir == nil` 时 `allowRelative = false`）。
- **4d. 隐式工作区相对路径**：至少含一个 `/`（多段路径），**仅在 `normalizedWorkingDir != nil` 时启用**；先通过 4.5 语法防误报过滤，再经 `checker.fileExists` 确认拼接后的绝对路径存在才链接化。

### 4.4 受信任绝对路径根前缀（16 个，防 REST API 路由误报）
```text
/Users/  /Volumes/  /Applications/  /Library/  /System/
/tmp/    /private/  /var/           /opt/      /etc/
/usr/    /bin/      /sbin/          /dev/      /home/  /root/
```
不在此列表内的 `/api/v1/...`、`/a2a/agents/:id`、`/v1/chat/completions`、`/health` 默认全部忽略。

### 4.5 标点剥离、括号平衡与 4d 误报过滤
1. **中文标点硬截断**：遇 `，。；：！？、（）【】《》「」『』“”‘’—…` 立即终止（中文文字如 `/Users/Admin/文档/评审.html` 正常允许）。
2. **尾部 ASCII 标点清理**：循环剥离末尾 `,` `;` `!` `?` `.` `'` `"` `` ` `` `<` `>` 及不跟数字行号的 `:`。
3. **括号平衡**：遇到尾部 `)`、`]`、`}` 时，仅当匹配串内对应左括号计数 `<` 右括号计数时才剥离（保留 `https://en.wikipedia.org/wiki/Swift_(programming_language)`，剥离 `(见 https://example.com/a)` 末尾的 `)`）。
4. **4d 误报过滤**：
   - 忽略首段属于 MIME 主类型：`application/`、`text/`、`image/`、`audio/`、`video/`、`multipart/`、`font/`、`model/`；
   - 忽略纯数字斜杠（日期/版本号/比率）：`^\d+/\d+`；
   - 忽略无扩展名且短于 3 段的全大写缩写（`A/B`、`CI/CD`、`I/O`、`UI/UX`、`HTTP/HTTPS`、`TCP/IP`）；
   - 要求末段含扩展名（`.[A-Za-z0-9]{1,12}`）、命中常见无扩展名工程文件（`Makefile`、`Dockerfile`、`LICENSE`、`Procfile`、`Gemfile`、`Brewfile`、`Jenkinsfile`），或整串指向 `checker` 确认存在的目录/文件。

### 4.6 有界 `stat` 缓存（`CachedFileExistenceChecker`）
- 内部用 `NSLock` 保护 `[String: (exists: Bool, expiresAt: Date)]`，容量上限 `maxEntries = 2048`（超限时清理过期项或淘汰最旧项），默认 `ttlSeconds = 5.0`。
- 若 `path.hasPrefix("/Volumes/") || path.hasPrefix("/Network/")`：直接返回 `false`，不调用 `FileManager.default.fileExists`。

---

## 5. 分步执行清单

- [ ] **Step 1**：更新 `macos-app/Package.swift`，增加 `ThinkTankLinkCore` 库 Target、`ThinkTankApp` 对其的依赖，以及 `ThinkTankLinkCoreTests` 测试 Target。
- [ ] **Step 2**：编写 `macos-app/Tests/ThinkTankLinkCoreTests/ConversationLinkDetectorTests.swift`，使用 `MockFileExistenceChecker` 覆盖以下 6 组用例：
  1. `testWebURLDetectionAndPunctuationTrimming`（带参数、中文路径、Wikipedia 括号、中文括号包裹、`www.`、`localhost:8080`、`127.0.0.1:5173`）；
  2. `testLocalPathDetectionAndTrustedRoots`（`~/`、`/Users/...`、`:42:10`、`#L10-L25`、`./`、`../`、4d 存在/不存在、`workingDir == nil` 时 `./repro.py` 编码 `allowRelative == false` 且 4d 不匹配）；
  3. `testFalsePositiveSuppression`（`/api/v1/conversations`、`/a2a/agents/:id`、`/health`、`application/json`、`text/plain`、`image/png`、`multipart/form-data`、`2026/12/31`、`100/200`、`HTTP/1.1`、`A/B`、`CI/CD`、`是/否` 全部 0 命中）；
  4. `testInlineCodeAndQuotedSpacePathsVsShellCommands`（`` `/Users/Admin/Library/Application Support/ThinkTank/thinktank.db` ``、`{"path": "/Users/Admin/My Folder/report.html"}` 存在时整段链接化；`` `./scripts/build-app.sh --release && ls /tmp` ``、`` `/usr/bin/curl http://127.0.0.1:8080/health` ``、`` `./run.sh staging` `` 不吞整段，而是分别提取子路径与 URL）；
  5. `testPass0MarkdownRelativeRewriteAndUnsafeSchemePreservation`（`[设计](docs/DESIGN.md#L10)` 改写为 `thinktank-file://open?...`；`[x](javascript:alert(1))` 保留原 `.link`；`linkify` 后模拟搜索高亮覆盖背景色/前景色仍保留 `.link`）；
  6. `testSlowVolumeSkipsStatAnd24KBCap`（`/Volumes/NAS/repo` 下 4d 不触发 `stat` 调用计数为 0；超过 `24_576` 字节文本含中文多字节字符安全截断，前段正常链接、后段跳过）。
- [ ] **Step 3**：运行测试确认初始失败（RED）：
  ```bash
  cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkDetectorTests
  ```
- [ ] **Step 4**：实现 `FileExistenceChecking.swift`、`ConversationLinkCodec.swift`、`ConversationLinkDetector.swift`。
- [ ] **Step 5**：运行测试确认全绿（GREEN），并验证 `ThinkTankApp` 主工程仍可正常编译。
- [ ] **Step 6**：提交本批变更。

---

## 6. 完成门禁与提交规范

```bash
cd macos-app \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox --filter ConversationLinkDetectorTests \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox
```

预期结果：所有 `ConversationLinkDetectorTests` 用例 PASS，`swift build` 退出码 0。

```bash
git add macos-app/Package.swift macos-app/Sources/ThinkTankLinkCore macos-app/Tests/ThinkTankLinkCoreTests
git commit -m "feat(macos): add ThinkTankLinkCore detector, codec, and unit tests"
```
