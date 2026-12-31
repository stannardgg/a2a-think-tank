# 第 3 批：语义链接色板、渲染缓存与 Markdown / 代码块 / 纯文本链接化

- **所属系列**：对话文件路径与网页链接单击直达（总览见 [`00-INDEX.md`](./00-INDEX.md)）
- **前置依赖**：第 1 批、第 2 批已完成且全量测试与编译通过
- **执行模式**：按接口接入渲染与缓存层，保持既有调用方默认参数兼容

---

## 1. 涉及文件清单

- **修改**：`macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Core/MessageRenderCache.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift`

---

## 2. 本批硬约束与禁止事项

1. **严格管线顺序（保留 `.link`）**：
   - `MarkdownInlineRenderer`：`AttributedString(markdown:)` → 行内 `.code` 样式 → `ConversationLinkDetector.linkify` → `highlightQuery` 搜索高亮；
   - `CodeSyntaxHighlighter`：语法着色 → `ConversationLinkDetector.linkify` → `applySearchHighlight`；
   - 搜索高亮只允许覆写 `backgroundColor`（`Color.yellow.opacity(0.45)`）和 `foregroundColor`（`.primary`），**严禁清除 `.link` 属性**。
2. **缓存一致性**：`MessageRenderCache` 的 `inlineAttributedString`、`highlightedCode`、新增 `linkifiedPlainText` 与 `linkifiedArtifactPath` 的缓存 key 必须包含 `workingDir ?? "<nil>"`，`MarkdownMessageView.==` 必须比较 `workingDir`，确保切换对话「操作空间」后即时刷新相对路径链接。
3. **划词复制零污染**：不向任何 `AttributedString` 插入额外字符（如零宽空格、emoji 或箭头符号），保持 `.textSelection(.enabled)` 复制结果与原文逐字一致。
4. **向后兼容默认参数**：`MarkdownMessageView.workingDir` 默认值为 `nil`，`MessageRenderCache` 新增参数均提供合理默认值或配套重载，确保尚未改造的第 4 批视图在本批结束时可直接 `swift build` 编译通过。

---

## 3. 接口契约

### 3.1 输入依赖（Consumes）
- 第 1 批（`import ThinkTankLinkCore`）：
  - `ConversationLinkDetector.linkify(attributed:mode:workingDir:checker:styleLink:)`
  - `ConversationLinkDetector.makeExplicitArtifactPathLink(_:workingDir:)`
  - `ConversationLinkDetector.normalizeWorkingDir(_:)`
  - `CachedFileExistenceChecker.shared.clear()`
  - `LinkDetectionMode`、`ConversationLinkKind`

### 3.2 对外产出（Produces，供第 4 批调用）

```swift
// Theme.swift
extension AppTheme {
    enum Link {
        static let prose: Color       // 正文、表格、摘要、工具输出链接色（亮/暗 WCAG AA）
        static let inlineCode: Color  // 行内反引号胶囊内链接色（亮/暗 WCAG AA）
        static let codeWell: Color    // 围栏代码块内链接色（亮/暗 WCAG AA）
    }
}

// MessageRenderCache.swift
extension MessageRenderCache {
    func inlineAttributedString(for text: String, highlightQuery: String, workingDir: String? = nil) -> AttributedString
    func highlightedCode(for code: String, language: String?, highlightQuery: String, workingDir: String? = nil) -> AttributedString
    func linkifiedPlainText(for text: String, workingDir: String? = nil, highlightQuery: String = "") -> AttributedString
    func linkifiedArtifactPath(_ path: String, workingDir: String? = nil) -> AttributedString
}

// MarkdownMessageView.swift
struct MarkdownMessageView: View, Equatable {
    let text: String
    var highlightQuery: String = ""
    var visibleBlockLimit: Int? = nil
    var cacheKey: String? = nil
    var workingDir: String? = nil
}

enum PlainTextLinkifier {
    static func buildAttributedStringUncached(
        for text: String,
        workingDir: String? = nil,
        highlightQuery: String = ""
    ) -> AttributedString

    static func buildArtifactPathAttributedString(
        for path: String,
        workingDir: String? = nil
    ) -> AttributedString
}
```

---

## 4. 完整设计规则与实现细则

### 4.1 视觉规范（`AppTheme.Link`）
- 使用 `AppTheme.dynamicColor(light:dark:)` 定义三个语义令牌，满足 WCAG AA（≥ 4.5:1）对比度：
  - `AppTheme.Link.prose`：亮色模式高对比度系统蓝、暗色模式明亮柔和天蓝，在开放画布、纸面卡片与用户气泡上均清晰可读；
  - `AppTheme.Link.inlineCode`：在 `AppTheme.Surface.inlineCodeBg` 胶囊底色上清晰区分“可点击路径/网址”与普通 `inlineCodeFg` 标识符；
  - `AppTheme.Link.codeWell`：在 `AppTheme.Surface.codeWell` 槽底色上清晰可读，不破坏整体语法层次。
- 链接样式统一附加 `.underlineStyle = .single`：
  - `MarkdownInlineRenderer` 中：若目标范围位于 `inlinePresentationIntent?.contains(.code) == true` 的 run 内，保留等宽字体与 `inlineCodeBg`，前景色设为 `AppTheme.Link.inlineCode` + `.underlineStyle = .single`；普通正文区间前景色设为 `AppTheme.Link.prose` + `.underlineStyle = .single`。
  - `CodeSyntaxHighlighter` 中：链接区间前景色设为 `AppTheme.Link.codeWell` + `.underlineStyle = .single`（无论 `highlight` 还是超过 24 KB 回退的 `buildPlainAttributedString`，均执行前 24 KB 链接化）。
  - `PlainTextLinkifier` 中：链接区间前景色设为 `AppTheme.Link.prose` + `.underlineStyle = .single`。

### 4.2 缓存键与失效策略（`MessageRenderCache`）
1. 新增 `plainLinkCache = NSCache<NSString, Box<AttributedString>>()`（`countLimit = 1500`，`totalCostLimit = 8 * 1024 * 1024`）。
2. 将 `let dirKey = ConversationLinkDetector.normalizeWorkingDir(workingDir) ?? "<nil>"` 纳入：
   - `inlineAttributedString`：`extra: "\(highlightQuery)|\(dirKey)"`
   - `highlightedCode`：`extra: "\(langKey)|\(highlightQuery)|\(dirKey)"`
   - `linkifiedPlainText`：`extra: "\(highlightQuery)|\(dirKey)"`（超过 `24_576` 字节时不入缓存，直接走 `PlainTextLinkifier.buildAttributedStringUncached`，其内部由 `ConversationLinkDetector` 自动将扫描限定在前 24 KB）
   - `linkifiedArtifactPath`：`prefix: "ap"`，`extra: dirKey`
3. 在 `MessageRenderCache.clearAll()` 中同步调用 `plainLinkCache.removeAllObjects()` 和 `CachedFileExistenceChecker.shared.clear()`。

### 4.3 `MarkdownMessageView` 透传与 `Equatable`
1. `MarkdownMessageView` 新增 `var workingDir: String? = nil`，在 `nonisolated static func ==` 中新增 `lhs.workingDir == rhs.workingDir`。
2. `blockView` 中以下 6 种块统一传 `workingDir`：
   - `.heading`、`.paragraph`、`.blockquote`、`.unorderedList`、`.orderedList` → `MarkdownInlineRenderer.attributedString(for: ..., highlightQuery: highlightQuery, workingDir: workingDir)`；
   - `.codeBlock` → `MarkdownCodeBlockView(language: ..., code: ..., highlightQuery: highlightQuery, workingDir: workingDir)`；
   - `.table` → `MarkdownTableView(headers: ..., rows: ..., highlightQuery: highlightQuery, workingDir: workingDir)`（表头与数据单元格均透传）。

---

## 5. 分步执行清单

- [ ] **Step 1**：在 `macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift` 中新增 `AppTheme.Link`（`prose` / `inlineCode` / `codeWell`）。
- [ ] **Step 2**：更新 `macos-app/Sources/ThinkTankApp/Core/MessageRenderCache.swift`（`import ThinkTankLinkCore`，纳入 `workingDir` 缓存键，新增 `plainLinkCache`、`linkifiedPlainText`、`linkifiedArtifactPath`，在 `clearAll()` 中清空 `plainLinkCache` 与 `CachedFileExistenceChecker.shared`）。
- [ ] **Step 3**：更新 `macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift`（`import ThinkTankLinkCore`，接入 `MarkdownInlineRenderer`、`CodeSyntaxHighlighter`、新增 `PlainTextLinkifier`，将 `workingDir` 透传至全部块视图并更新 `MarkdownMessageView.==`）。
- [ ] **Step 4**：运行全量 `swift test` 与 `swift build` 验证零编译错误与回归。
- [ ] **Step 5**：提交本批变更。

---

## 6. 完成门禁与提交规范

```bash
cd macos-app \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox
```

预期结果：所有单测 PASS，`swift build` 退出码 0。

```bash
git add macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift macos-app/Sources/ThinkTankApp/Core/MessageRenderCache.swift macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift
git commit -m "feat(macos): integrate link detection into Markdown, code blocks, and render cache"
```
