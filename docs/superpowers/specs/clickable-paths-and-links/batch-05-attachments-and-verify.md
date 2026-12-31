# 第 5 批：非图片附件单击打开、缓存清理与全量打包验收

- **所属系列**：对话文件路径与网页链接单击直达（总览见 [`00-INDEX.md`](./00-INDEX.md)）
- **前置依赖**：第 1、2、3、4 批均已完成且测试与编译通过
- **执行模式**：实现本地附件下载缓存服务与可点击附件胶囊，最后执行全量单测、`.app` 打包与端到端验收

---

## 1. 涉及文件清单

- **新建**：`macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift`
- **修改**：`macos-app/Sources/ThinkTankApp/Views/ChatView.swift`

---

## 2. 本批硬约束与禁止事项

1. **鉴权规范**：下载附件 `GET /api/v1/attachments/:id/content` 必须通过 `Authorization: Bearer <authToken>` 请求头传递鉴权令牌，禁止在 URL 查询串拼接 `?token=`。
2. **文件名清洗与防穿越**：缓存路径 `~/Library/Caches/ThinkTank/attachment-open/<attachmentID>/<sanitizedFileName>` 必须清洗文件名与 `attachmentID` 中的 `/`、`\`、`:`、`..` 与控制字符，确保落盘路径严格位于 `attachment-open` 目录内且保留原始扩展名（以便 `.html` 识别进 Chrome、`.pdf`/`.md` 匹配默认应用）。
3. **复用统一安全路由**：下载完成后的本地文件必须通过 `@Environment(\.openURL)` 触发 `openURL(localFileURL)` 走第 2 批 `ConversationLinkRouter`（自动继承 Chrome 打开 `.html`、拦截 `.sh`/带 `+x` 脚本、`⌥` 单击定位 Finder），严禁绕过路由直接 `NSWorkspace.shared.open`。
4. **不改动后端代码**：完全复用现有 `/api/v1/attachments/:id/content` 端点。

---

## 3. 接口契约

### 3.1 输入依赖（Consumes）
- 第 2 批：`@Environment(\.openURL)`、`@Environment(\.conversationLinkToastSink)`
- 既有代码：`ThinkTankViewModel.bind(port:authToken:)`、`ThinkTankViewModel.clearLocalClientCache()`、`MessageFilePart`（`name`, `mimeType`, `uri`, `attachmentID`, `isImage`）、`RotatingArcSpinner`、`InteractivePillButtonStyle`

### 3.2 对外产出（Produces）

```swift
// Sources/ThinkTankApp/Core/AttachmentFileService.swift
final class AttachmentFileService: @unchecked Sendable {
    static let shared: AttachmentFileService
    func configure(baseURL: URL, authToken: String)
    func localFileURL(for attachmentID: String, fileName: String?) async throws -> URL
    func clearCache()
}

// Views/ChatView.swift (internal / private subview)
private struct AttachmentFileChipButton: View {
    let filePart: MessageFilePart
}
```

---

## 4. 完整设计规则与实现细则

### 4.1 `AttachmentFileService`（参考 `Core/AttachmentImageService.swift` 架构）
1. **缓存目录**：`~/Library/Caches/ThinkTank/attachment-open/<sanitizedAttachmentID>/<sanitizedFileName>`。
   - 文件名清洗：去除首尾空白，将 `/`、`\`、`:`、NUL 与控制字符替换为 `_`，移除 `..` 路径段；若结果为空或仅 `.` 回退为 `"attachment"`；保留原始扩展名（如 `.pdf`、`.html`、`.md`）。
2. **下载与并发合并**：
   - 使用 `NSLock` 保护 `baseURL`、`authToken` 与 `inFlight: [String: Task<URL, Error>]`；
   - `localFileURL(for:fileName:)` 先检查目标缓存文件是否已存在且大小 > 0，命中则更新修改时间并直接返回；
   - 未命中时，若 `inFlight[attachmentID]` 已存在则 `await` 同一个 `Task`；否则发起请求 `GET <baseURL>/attachments/<attachmentID>/content`（携带 `Authorization: Bearer <authToken>`），校验 HTTP `200..<300`，使用 `Data.write(to: targetURL, options: .atomic)` 原子落盘；
   - 落盘后执行轻量容量修剪：统计 `attachment-open` 目录总大小，超过 `100 * 1024 * 1024`（100 MB）时按文件修改时间从旧到新删除，直到降至上限以下（保留刚写入的当前文件）；
   - 请求结束（无论成功失败）从 `inFlight` 移除。
3. **清理接口**：`clearCache()` 安全移除 `attachment-open` 目录（若存在）。

### 4.2 `ThinkTankViewModel.swift` 接入
1. 在 `bind(port: Int, authToken: String = "")` 中（紧邻 `AttachmentImageService.shared.configure`）：
   ```swift
   AttachmentFileService.shared.configure(baseURL: api.baseURL, authToken: authToken)
   ```
2. 在 `clearLocalClientCache()` 中（紧邻 `MessageRenderCache.shared.clearAll()`）：
   ```swift
   AttachmentFileService.shared.clearCache()
   ```

### 4.3 `ChatView.swift` 可点击非图片附件胶囊（`AttachmentFileChipButton`）
将 `MessageBubbleView.expandedMessageContent` 中非图片附件的静态 `HStack` 替换为 `AttachmentFileChipButton(filePart: filePart)`：
- **视觉与交互**：
  - 使用 `Button` + 轻量胶囊样式（参考 `InteractivePillButtonStyle` 或悬停底色），左侧为 `doc.text.fill`（下载中切换为 12pt `RotatingArcSpinner`），右侧为 `filePart.name ?? "附件"`（`.caption`）；
  - `.help("单击打开附件（按住 ⌥ 单击在 Finder 中定位）")`；
  - 下载期间禁用重复触发，防止连点；
- **点击路由**（通过 `@Environment(\.openURL) private var openURL` 与 `@Environment(\.conversationLinkToastSink) private var toastSink`，无需给 `MessageBubbleView` 新增闭包或改动 `Equatable`）：
  - 若 `filePart.attachmentID` 非空：异步调用 `AttachmentFileService.shared.localFileURL(for: attID, fileName: filePart.name)`：
    - 成功 → 在 `MainActor` 调用 `openURL(localURL)`（自动进入 `ConversationLinkRouter`）；
    - 失败 → 调用 `toastSink.show(.error, "无法打开附件「\(displayName)」：\(error.localizedDescription)", nil, 4.0, nil)`；
  - 否则若 `filePart.uri` 非空且可解析为 `http`/`https`/`file` `URL`：直接调用 `openURL(url)`；
  - 否则弹 `.warning` Toast `"该附件缺少可打开的地址"`。

---

## 5. 分步执行清单

- [ ] **Step 1**：创建 `macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift`。
- [ ] **Step 2**：更新 `macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift`（`bind` 与 `clearLocalClientCache`）。
- [ ] **Step 3**：更新 `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`（实现并替换 `AttachmentFileChipButton`）。
- [ ] **Step 4**：运行全量 Swift 单元测试与完整应用打包脚本 `./scripts/build-app.sh`。
- [ ] **Step 5**：提交本批变更。
- [ ] **Step 6**：按下方第 7 节实机验收清单逐项核对（若在无 GUI 自动化环境下执行，汇总可自动化验证项与需人工实机点验项）。

---

## 6. 完成门禁与提交规范

```bash
cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift test --disable-sandbox
./scripts/build-app.sh
```

预期结果：
- 所有 `ThinkTankLinkCoreTests`（检测器 + 策略引擎）全部 PASS；
- `./scripts/build-app.sh` 退出码 0，成功生成 `dist/ThinkTank.app`。

```bash
git add macos-app/Sources/ThinkTankApp/Core/AttachmentFileService.swift macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift macos-app/Sources/ThinkTankApp/Views/ChatView.swift
git commit -m "feat(macos): enable single-click open for non-image conversation attachments"
```

---

## 7. 全功能 macOS 实机端到端验收清单

1. **Chrome 优先**：在单聊与群聊正文、表格、行内反引号、代码块、工具卡片、QA 证据卡片中，分别单击 `https://`、`www.`、`localhost:8080` 与本地 `.html` 路径，确认均由 **Google Chrome** 打开并激活窗口。
2. **常规文件与目录**：单击本地 `.md`、`.png`、`.pdf`、**不带 `+x` 的 `.py`/`.js`** 与文件夹路径，确认直接由默认应用/Finder 打开。
3. **`⌥ Option` 定位**：按住 `⌥ Option` 单击任意存在的文件路径（含 `.html`、`.md`、附件），确认在 Finder 中高亮选中该文件。
4. **可执行安全守卫**：单击 `.sh`（如 `./scripts/build-app.sh`）、`.app` 或**带 `+x` 权限的 `.py`/`.js` 脚本**路径，确认**不会执行**，而是弹出安全提示并在 Finder 中选中。
5. **`QASuiteView` 相对路径拦截**：在治理审计弹窗中，单击已核验的绝对 `artifactPath` 与 `run.targetURL` 确认正常打开；单击相对路径确认**被拦截**并在弹窗内弹出带「复制路径」按钮的警告 Toast（不被 Sheet 遮挡）。
6. **失效路径与复制**：单击不存在的路径（如 `/Users/Admin/does-not-exist.txt`），确认弹出警告 Toast 且点击「复制路径」可正确复制到剪贴板。
7. **操作空间热切换**：切换当前对话底部「操作空间」目录，验证相对路径（如 `README.md`、`docs/DESIGN.md`）即时刷新并可直达。
8. **非图片附件直达**：单击对话中已上传的 PDF / Markdown / HTML 附件胶囊，确认下载后直接打开（HTML 进 Chrome，其余进默认应用），清空客户端缓存后本地预览缓存同步清空。
9. **交互与流畅度**：在有大量链接的对话中测试划词复制（无多余字符）、⌘F 会话内搜索高亮（高亮词下的链接仍可单击）及快速上下滚动（无卡顿）。
