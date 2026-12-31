# 第 4 批：全对话视图、`HarnessViews`、`QAGovernanceCardsView`、`QASuiteView` 与路由挂载

- **所属系列**：对话文件路径与网页链接单击直达（总览见 [`00-INDEX.md`](./00-INDEX.md)）
- **前置依赖**：第 1、2、3 批均已完成且测试与编译通过
- **执行模式**：按视图逐个接入，确保 `Equatable` 差量渲染、布局不变与弹窗 Toast 隔离

---

## 1. 涉及文件清单

- **修改**：`macos-app/Sources/ThinkTankApp/Views/ChatView.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift`

---

## 2. 本批硬约束与禁止事项

1. **禁止改动非目标弹窗**：不改动 `GlobalMessageSearchSheet`（避免与行级跳转 `Button` 冲突）、`AgentProfileSheetView`、`AgentCardInspectorView`、`MemoryManagerView`、`HarnessInspectorView`、`ScheduledAgentsView`、`SettingsView`。
2. **禁止改变 `QAGovernanceEventsView` 卡片布局**：不新增 `targetURL` 展示行，仅对当前已展示的 `ev.stageName`、`ev.reason`、`ev.summary` 接入链接化。
3. **`MessageBubbleView.==` 必须纳入 `workingDir`**：否则用户在底部「操作空间」栏切换目录时，历史消息气泡会被 SwiftUI 跳过重绘导致相对路径仍指向旧目录。
4. **`QASuiteView` 严格传 `workingDir: nil` 且开启弹窗内 Toast**：
   - 绝对不可把 `QASuiteView` 回退到 `~`；
   - 必须传 `hostSheetToastOverlay: true`，确保点击相对路径或失效路径时，弹窗内可见并可点击「复制路径」按钮。
5. **不改附件胶囊**：非图片附件胶囊单击打开留到第 5 批单独实现，本批不改动 `expandedMessageContent` 中的 `fileParts` 分支。

---

## 3. 接口契约

### 3.1 输入依赖（Consumes）
- 第 1 批：`ConversationLinkDetector.normalizeWorkingDir(_:)`
- 第 2 批：`View.conversationLinkHandler(vm:hostSheetToastOverlay:)`
- 第 3 批：
  - `MarkdownMessageView(text:highlightQuery:visibleBlockLimit:cacheKey:workingDir:)`
  - `MessageRenderCache.shared.linkifiedPlainText(for:workingDir:highlightQuery:)`
  - `MessageRenderCache.shared.linkifiedArtifactPath(_:workingDir:)`

### 3.2 对外产出（Produces）
- `ChatView.effectiveWorkingDir: String`
- `MessageBubbleView.workingDir: String`（纳入 `MessageBubbleView.==`）
- `PendingApprovalDockView.workingDir: String? = nil`
- `ToolEventCardView.workingDir: String? = nil`
- `QAGovernanceEventsView.workingDir: String? = nil`
- `QAFindingCardView.workingDir: String? = nil`

---

## 4. 完整设计规则与实现细则

### 4.1 `ChatView.swift`
1. **计算 `effectiveWorkingDir: String`**（与现有 `workspaceBar` 优先级 100% 一致）：
   ```swift
   private var effectiveWorkingDir: String {
       if let custom = ConversationLinkDetector.normalizeWorkingDir(conversation.workingDir) {
           return custom
       }
       if let agentDir = ConversationLinkDetector.normalizeWorkingDir(directAgent?.harnessConfig?.workingDir) {
           return agentDir
       }
       return FileManager.default.homeDirectoryForCurrentUser.path
   }
   ```
2. **向下透传**：
   - `PendingApprovalDockView(..., workingDir: effectiveWorkingDir)`
   - `MessageBubbleView(..., workingDir: effectiveWorkingDir)`（在 `MessageBubbleView.==` 中加入 `&& lhs.workingDir == rhs.workingDir`）
   - `MessageBubbleView` 内传给：`MarkdownMessageView(..., workingDir: workingDir)`、`ToolEventCardView(..., workingDir: workingDir)`、`QAFindingCardView(..., workingDir: workingDir)`、`QAGovernanceEventsView(..., workingDir: workingDir)`。
3. **摘要与错误横幅链接化**（均使用 `MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: effectiveWorkingDir)`，保持原有 `.font` / `.foregroundStyle` / `.textSelection(.enabled)`）：
   - `conversation.rollingSummary`（早期对话摘要）；
   - `completedSummaryCard` 中的 `summary.keyPoints` 与 `summary.headline`；
   - `autoCompressedSummaryCard` 中的 `tool.summary`、`summary.keyPoints` 与 `summary.liveExcerpt`；
   - `expandedMessageContent` 中 `message.status == "failed"` 的 `message.errorMessage`。

### 4.2 `HarnessViews.swift`
1. `PendingApprovalDockView`、`PendingApprovalRowView`、`ToolEventCardView` 新增 `var workingDir: String? = nil`。
2. 使用 `Text(MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: workingDir))` 替换以下纯文本展示（保留原有等宽字体与 `.textSelection(.enabled)`）：
   - `PendingApprovalRowView`：`item.event.summary`、展开的 `AppTheme.prettyFormatJSON(item.event.argumentsJSON)`；
   - `ToolEventCardView`：`event.summary`、展开的 `AppTheme.prettyFormatJSON(event.argumentsJSON)`、`event.output`、非审批态 `event.error`。

### 4.3 `QAGovernanceCardsView.swift`
1. `QAGovernanceEventsView` 新增 `var workingDir: String? = nil`：
   - **保持卡片既有结构不变**，不新增 `targetURL` 行；
   - 将 `ev.stageName`、`ev.reason`、`ev.summary` 改为 `Text(MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: workingDir))`。
2. `QAFindingCardView` 新增 `var workingDir: String? = nil`：
   - `ev.artifactPath`：改为 `(Text("证据文件：") + Text(MessageRenderCache.shared.linkifiedArtifactPath(path, workingDir: workingDir)))`，保持等宽 11.5pt 与 `.textSelection(.enabled)`；
   - `finding.description`、`finding.recommendation`、`ev.httpRequest`、`ev.httpResponse`、`ev.reproScript`：使用 `MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: workingDir)`（保留各自 `lineLimit` 与样式）。

### 4.4 `QASuiteView.swift`
1. `runAuditCard(_ run:)` 中已展示的 `run.targetURL` 与 `run.summary` 改为使用 `MessageRenderCache.shared.linkifiedPlainText(for: ..., workingDir: nil)`。
2. `QAFindingCardView(finding: f)` 维持默认 `workingDir: nil`（相对路径自动编码 `allowRelative=0` 供点击拦截；后端已核验转为绝对路径的 `ev.artifactPath` 正常打开）。

### 4.5 `ThinkTankApp.swift`
1. 在 `MainContentView` 的根 `body`（`NavigationSplitView` 外层，`.overlay` / `.sheet` 所在链上）挂载 `.conversationLinkHandler(vm: vm)`（默认 `hostSheetToastOverlay: false`）。
2. 在 `.sheet(isPresented: $vm.showQASuiteManager)` 内为 `QASuiteView(vm: vm)` 挂载 `.conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)`。

---

## 5. 分步执行清单

- [ ] **Step 1**：改造 `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`（`effectiveWorkingDir`、`MessageBubbleView.workingDir` 与 `==`、摘要与错误横幅链接化）。
- [ ] **Step 2**：改造 `macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift`（`PendingApprovalDockView`、`PendingApprovalRowView`、`ToolEventCardView`）。
- [ ] **Step 3**：改造 `macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift`（`QAGovernanceEventsView` 仅链接化既有字段、`QAFindingCardView` 强制 `ev.artifactPath` 链接并链接化证据文本）。
- [ ] **Step 4**：改造 `macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift`（`run.targetURL`、`run.summary` 传 `workingDir: nil`）。
- [ ] **Step 5**：改造 `macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift`（主窗口与 `QASuiteView` Sheet 挂载 `.conversationLinkHandler`）。
- [ ] **Step 6**：运行全量 `swift test` 与 `swift build` 验证。
- [ ] **Step 7**：提交本批变更。

---

## 6. 完成门禁与提交规范

```bash
cd macos-app \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox \
  && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox
```

预期结果：所有单测 PASS，`swift build` 退出码 0。

```bash
git add macos-app/Sources/ThinkTankApp/Views/ChatView.swift macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift
git commit -m "feat(macos): wire clickable links across chat, harness cards, and QASuiteView"
```
