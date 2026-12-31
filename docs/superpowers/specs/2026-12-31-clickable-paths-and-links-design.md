# 对话文件路径与网页链接单击直达（默认 Chrome 打开）设计规范

- **日期**：2026-12-31
- **状态**：已定稿
- **范围**：`a2a-think-tank` macOS 原生客户端（`macos-app`，Swift 6 / SwiftUI / AppKit，macOS 14+）
- **后端变更**：无（复用 `GET /api/v1/attachments/:id/content` 与会话 `working_dir`）
- **执行计划**：[2026-12-31-clickable-paths-and-links.md](../plans/2026-12-31-clickable-paths-and-links.md)

---

## 1. 目标、非目标与硬约束

### 目标
1. **全对话覆盖**：对话内用户与 Agent 消息的正文、标题、列表、引用、表格、行内反引号、围栏代码块、工具卡片、待批准操作栏、QA 证据/治理卡片、摘要卡片、错误横幅及非图片附件胶囊，全部支持单击直达。
2. **Chrome 优先**：所有 `http`/`https` 网址及本地 `.html`/`.htm`/`.xhtml` 文件默认用 **Google Chrome** 打开；未安装时回退系统默认浏览器并弹出轻提示。
3. **安全本地打开**：普通文件用默认应用打开，目录进 Finder，`⌥ Option`+单击统一在 Finder 定位；高危扩展名及**任意带 POSIX `+x` 权限的常规文件**（含带 `+x` 的 `.py`/`.js` 等脚本）禁止直接执行，一律改为 Finder 定位并提示。
4. **精准相对路径与零静默失败**：对话内按会话「操作空间」解析相对路径；`QASuiteView` 缺少操作空间上下文时拦截相对路径单击打开；所有拦截/不存在/失败均弹出 Toast（附一键复制按钮）。

### 非目标
- 不新增 `SettingsView` 浏览器/打开方式配置项（固定 Chrome 默认 + 自动回退）。
- 不做 IDE 行号跳转（剥离 `:line:col` / `#L...` 后直接打开文件）。
- 不改造非对话管理弹窗（`GlobalMessageSearchSheet`、`AgentProfileSheetView`、`AgentCardInspectorView`、`MemoryManagerView`、`HarnessInspectorView`、`ScheduledAgentsView`），不改变 `QAGovernanceEventsView` 既有卡片布局。
- 不改动 Go 后端 API、SQLite 表结构，也不影响 `MacPermissionHelper` / `TaskNotificationService` 的系统设置跳转。

### 硬约束
- 仅使用 AppKit `NSWorkspace` 原生 API，不调用 Shell 命令拉起浏览器或应用。
- 不向 `AttributedString` 插入额外字符；保留 `.textSelection(.enabled)` 与搜索高亮（`highlightQuery`）下的可点击性。
- 禁止在主线程对 `/Volumes/`、`/Network/` 执行渲染期 `stat()`；单段超 24 KB 仅扫描前 24 KB。

---

## 2. 方案选型

| 方案 | 结论 | 理由 |
| :--- | :--- | :--- |
| **A. 原生 `AttributedString.link` + `ConversationLinkDetector` + SwiftUI `\.openURL` 路由** | **选定** | 与现有 `MarkdownMessageView` / `MessageRenderCache` / `Equatable` 差量渲染无缝融合，原生支持 `NSEvent.modifierFlags` 检测 `⌥` 单击，零布局回归风险。 |
| **B. `NSTextView`（`NSViewRepresentable`）重写渲染器** | 拒绝 | 推翻现有块级 SwiftUI 排版与折叠代码块，在 `LazyVStack` 中易引发高度抖动。 |
| **C. 内嵌 `WKWebView`** | 拒绝 | 内存占用高且与原生主题/滚动锚点割裂。 |

---

## 3. 识别与编码规范（`ConversationLinkDetector`）

### 3.1 `workingDir: String?` 上下文规则
- **`ChatView`**：始终传入非空 `effectiveWorkingDir`（优先级：`conversation.workingDir` → 单聊 `directAgent?.harnessConfig?.workingDir` → 用户主目录 `~`，展开 `~`）。
- **`QASuiteView`**：传入 `workingDir = nil`（不回退 `~`，禁止隐式相对路径链接化，且点击显式相对路径/未核验相对 `ev.artifactPath` 一律拦截）。

### 3.2 扫描优先级（区间互斥，已占用区间不可覆盖）
1. **Pass 0（既有 Markdown 链接）**：保留 `AttributedString(markdown:)` 生成的 `.link`。若 `url.scheme == nil`（相对链接如 `[设计](docs/DESIGN.md#L10)`），改写为内部链接 `thinktank-file://open?...`；白名单外协议保留原 URL 交由路由层点击时拦截。
2. **Pass 1（行内反引号整段识别，仅 `MarkdownInlineRenderer`）**：对无 `.link` 的 `.code` run（裁首尾空白）：
   - 整段匹配合法 Web URL 或 `file://` → 整段链接化；
   - 以 `~/`、`./`、`../` 或受信任根前缀开头且无换行：
     - **无空格**：直接整段链接化（不 `stat`，失效路径仍可点看提示）；
     - **含空格**（如 `~/Library/Application Support/ThinkTank/thinktank.db`）：先排除 Shell 运算符/参数（` && `、` || `、` | `、` ; `、` > `、` < `、` --`、` -`+字母）及 `/bin/`、`/sbin/`、`/usr/bin/`、`/usr/sbin/` 前缀，再经缓存 `stat` 确认存在（非 `/Volumes/`、`/Network/`）才整段链接化，否则回落 Pass 2–4 拆解；
   - 无前导斜杠、无空格的相对路径或带扩展名文件名（如 `README.md`、`docs/DESIGN.md:42`）：仅当 `workingDir != nil`、通过防误报过滤且缓存 `stat` 存在时整段链接化。
3. **Pass 2（Web URL 与 `file://`）**：
   - `https?://[^\s<>"'`\u{3000}]+`、`file://[^\s<>"'`\u{3000}]+`；
   - 裸 `www.<host>.<tld>...`（前边界非字母数字/`_`/`.`/`@`/`/`）→ 补全 `https://`；
   - 裸 `(localhost|127\.0\.0\.1):\d{2,5}(/...)` → 补全 `http://`。
4. **Pass 3（代码/JSON 引号内路径，仅代码块与工具/QA 卡片）**：扫描单行 `"..."` / `'...'` 内部值（不吞引号），以 `~/`、`./`、`../` 或受信任根开头；无空格直接链接化，含空格执行与 Pass 1 相同的双门控（排除 Shell 命令 + 缓存 `stat`）。
5. **Pass 4（普通本地路径，可选尾部 `:line` / `:line:col` / `#L10-L20`）**：
   - **4a `~/...`**：直接链接化（不 `stat`）。
   - **4b 受信任绝对路径**：直接链接化（不 `stat`），限以下根前缀防 `/api/v1/...` 误报：
     `/Users/` `/Volumes/` `/Applications/` `/Library/` `/System/` `/tmp/` `/private/` `/var/` `/opt/` `/etc/` `/usr/` `/bin/` `/sbin/` `/dev/` `/home/` `/root/`
   - **4c 显式相对路径（`./...`、`../...`）**：至少含 1 个有效路径段，直接链接化（`workingDir == nil` 时标记 `allowRelative=0` 供点击拦截）。
   - **4d 隐式工作区相对路径（多段 `<seg>/<seg>`）**：仅当 `workingDir != nil`、通过误报黑名单且缓存 `stat` 确认存在时链接化。

### 3.3 边界裁剪与误报过滤
- **中文标点硬截断**：遇 `，。；：！？、（）【】《》「」『』“”‘’—…` 立即终止（允许中文文件名）。
- **尾部 ASCII 标点清理**：剥离末尾 `,` `;` `!` `?` `.` `'` `"` `` ` `` `<` `>` 及不跟数字行号的 `:`。
- **括号平衡**：仅当尾部 `)` `]` `}` 数量大于串内对应左括号时才剥离（保留 Wikipedia 风格 `Swift_(programming_language)`）。
- **4d 误报过滤**：拒绝 MIME 前缀（`application/` `text/` `image/` `audio/` `video/` `multipart/` `font/` `model/`）、纯数字斜杠（`^\d+/\d+`）、无扩展名短全大写缩写（`A/B` `CI/CD` `HTTP/HTTPS` `TCP/IP`）；要求末段含扩展名（`.[A-Za-z0-9]{1,12}`）、命中常见工程文件名（`Makefile` `Dockerfile` `LICENSE` `Procfile` `Gemfile` `Brewfile` `Jenkinsfile`）或指向已存在目录。

### 3.4 内部链接协议
本地检测路径统一编码为（Fail-Safe，不被 LaunchServices 绕过执行）：
```text
thinktank-file://open?raw=<encoded>&base=<optionalEncoded>&allowRelative=<0|1>&line=<optional>&col=<optional>
```
Web URL 与显式 `file://` 保持标准 URL。

---

## 4. 路由与安全守卫（`ConversationLinkRouter`）

### 4.1 协议分发
| Scheme | 处理动作 |
| :--- | :--- |
| `http` / `https` | `openInChrome`（探测 `com.google.Chrome` → `/Applications/Google Chrome.app` → `~/Applications/Google Chrome.app`；失败或未安装回退 `NSWorkspace.shared.open` 并弹提示 Toast） |
| `mailto` | `NSWorkspace.shared.open` |
| `file` | `handleLocalFile(rawPath: url.path, baseDir: nil, allowRelative: false)` |
| `thinktank-file` | 解析 `raw` / `base` / `allowRelative` → `handleLocalFile` |
| 其他协议（如 `javascript:` `applescript:` `smb:`） | 拦截拒绝 + Toast（`.warning`，按钮「复制链接」） |

### 4.2 本地文件处理顺序（严格按序）
1. **相对路径上下文拦截**：若路径不以 `/` 或 `~` 开头且 `allowRelative == false`（如 `QASuiteView`），立即拦截 + Toast（`.warning`，按钮「复制路径」）。
2. **路径解析与存在性校验**：展开 `~`，相对路径拼接 `baseDir`（空时取 `~`）并 `standardizedFileURL`；**先查字面路径存在性**，不存在时再剥离尾部 `:line[:col]` / `#L...` 重查；仍不存在则弹 Toast（`.warning`，按钮「复制路径」）。
3. **`⌥ Option` 修饰键**：`NSEvent.modifierFlags.contains(.option)` 为真 → `NSWorkspace.shared.activateFileViewerSelecting([resolvedURL])`。
4. **普通目录**（`isDirectory && !isPackage`）：`NSWorkspace.shared.open(resolvedURL)`。（*必须在步骤 6 前判断，避免目录 `+x` 误触可执行守卫。*）
5. **本地 HTML**（`.html`/`.htm`/`.xhtml` 且非目录）：`openInChrome(resolvedURL)`。
6. **可执行/高危文件守卫（禁止直接运行）**：满足以下任一条件改为 `activateFileViewerSelecting([resolvedURL])` + Toast（`.info`，`"出于安全考虑，已在 Finder 中定位该可执行文件（未直接运行）"`）：
   - `isApplication == true`；
   - 扩展名 ∈ `{app, command, tool, sh, bash, zsh, csh, fish, pkg, mpkg, dmg, scpt, scptd, applescript, workflow, action, osax, prefpane, qlgenerator, kext, jar, exe, bat, cmd, msi, ps1, pyz, run, out, bin}`；
   - **任意常规文件（非目录、非包）且 `isExecutable == true`（POSIX `+x`）**：涵盖带 `+x` 的 `.py`/`.pyw`/`.js`/`.mjs`/`.cjs`/`.ts`/`.rb`/`.pl`/`.php`/`.lua`/`.swift`/`.awk` 等脚本及无扩展名二进制。不带 `+x` 的源码文件（如 `0644` 的 `.py`/`.js`）放行至步骤 7。
7. **常规文件与文档包**：`NSWorkspace.shared.open(resolvedURL)`；若无关联应用报错，降级 `activateFileViewerSelecting` + Toast（`.info`）。

---

## 5. UI 接入、视觉与附件服务

1. **拦截器与 Sheet Toast**：`.conversationLinkHandler(vm:hostSheetToastOverlay:)` 挂载于 `MainContentView`（`hostSheetToastOverlay: false`）与 `QASuiteView`（`hostSheetToastOverlay: true`，在弹窗内独立承载 `GlobalToastOverlay`，避免被模态窗口遮挡）。
2. **对话视图全覆盖**：`MarkdownMessageView`（含 `Equatable` 比较 `workingDir`）、`MarkdownInlineRenderer`、`CodeSyntaxHighlighter`、`MessageRenderCache`（key 纳入 `workingDir`，新增 `linkifiedPlainText` 缓存）、`ChatView`（`MessageBubbleView.==` 纳入 `workingDir`，摘要与错误横幅链接化）、`HarnessViews`（`ToolEventCardView`、`PendingApprovalRowView`）、`QAGovernanceCardsView`（`ev.artifactPath` 强制作为本地路径链接；`QAGovernanceEventsView` 仅链接化既有 `stageName`/`reason`/`summary`）、`QASuiteView`（`run.targetURL`/`run.summary` 传 `workingDir: nil`）。
3. **视觉与高亮顺序**：`AppTheme.Link` 提供 `prose` / `inlineCode` / `codeWell` 亮暗适配令牌 + `.single` 下划线；执行顺序为 `Markdown/语法高亮 → 链接化 → applySearchHighlight`（保留 `.link`）。
4. **非图片附件（`AttachmentFileService`）**：鉴权拉取 `GET /api/v1/attachments/:id/content`，原子写入 `~/Library/Caches/ThinkTank/attachment-open/<id>/<sanitizedName>`（并发 coalescing、100 MB LRU、`clearLocalClientCache()` 同步清理），下载后交给 `ConversationLinkRouter.openLocalFile`；无 `attachmentID` 时若 `uri` 为 `http(s)://`/`file://` 直接走路由。

---

## 6. 性能与测试不变式

- 正则全部 `static let` 预编译；`FileExistenceChecking` 协议支持单测注入 mock，生产实现带 2048 项 / 5 秒 TTL 缓存且跳过 `/Volumes/`、`/Network/`。
- 通过 `macos-app/Package.swift` 拆出轻量 `ThinkTankLinkCore` 库 Target 与 `ThinkTankLinkCoreTests` 测试 Target，保持 `./scripts/build-app.sh` 产物路径 `macos-app/.build/release/ThinkTankApp` 不变。
