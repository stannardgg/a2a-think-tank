# 对话文件路径与网页链接单击直达（默认 Chrome 打开）设计文档

- **日期**：2026-12-31
- **状态**：已定稿
- **适用范围**：`a2a-think-tank` macOS 原生客户端（`macos-app`，SwiftUI + AppKit，macOS 14+）
- **后端变更**：无（完全复用现有 `/api/v1/attachments/:id/content` 与会话 `working_dir` 字段）
- **分批次执行目录（供后续智能体逐批独立执行）**：[`clickable-paths-and-links/00-INDEX.md`](./clickable-paths-and-links/00-INDEX.md)

| 批次 | 文档 | 交付物 | 独立验收门禁 |
| :--- | :--- | :--- | :--- |
| **总览** | [`00-INDEX.md`](./clickable-paths-and-links/00-INDEX.md) | 全局红线、批次依赖、接口总表与智能体执行规约 | — |
| **第 1 批** | [`batch-01-detector-and-core.md`](./clickable-paths-and-links/batch-01-detector-and-core.md) | `ThinkTankLinkCore` + `ThinkTankLinkCoreTests`、检测器、编码器与有界 `stat` 缓存 | `swift test --filter ConversationLinkDetectorTests` |
| **第 2 批** | [`batch-02-router-and-chrome.md`](./clickable-paths-and-links/batch-02-router-and-chrome.md) | `ConversationLinkPolicy`（含 `+x` 脚本与 `QASuiteView` 相对路径拦截）+ Chrome 启动器 + 拦截修饰器 | `swift test --filter ConversationLinkPolicyTests` + `swift build` |
| **第 3 批** | [`batch-03-markdown-and-cache.md`](./clickable-paths-and-links/batch-03-markdown-and-cache.md) | `AppTheme.Link`、`MessageRenderCache`、`MarkdownMessageView` / `CodeSyntaxHighlighter` / `PlainTextLinkifier` | `swift test` + `swift build` |
| **第 4 批** | [`batch-04-chat-and-qa-surfaces.md`](./clickable-paths-and-links/batch-04-chat-and-qa-surfaces.md) | `ChatView`、`HarnessViews`、`QAGovernanceCardsView`、`QASuiteView` 与 `ThinkTankApp` 挂载 | `swift test` + `swift build` |
| **第 5 批** | [`batch-05-attachments-and-verify.md`](./clickable-paths-and-links/batch-05-attachments-and-verify.md) | `AttachmentFileService`、可点击非图片附件胶囊、缓存清理与完整打包验收 | `swift test` + `./scripts/build-app.sh` |

---

## 1. 背景与目标

### 1.1 需求意图（Intent & Why）

在 `a2a-think-tank` 中，用户频繁与单聊专家、总控编排 Agent 及多 Agent 群聊协作，对话内容里充斥着大量：
- 本地文件路径（源码文件、设计文档、HTML 报告、截图、沙箱产物、目录路径及带 `:行号` 的定位路径）；
- 网页链接（官方文档、测试目标地址、本地服务 `http://127.0.0.1:PORT/...`、裸域名 `www....`）；
- 非图片类消息附件（PDF、Markdown、JSON、文本、HTML 等）。

当前客户端（`MarkdownMessageView`、`HarnessViews`、`QAGovernanceCardsView`、`ChatView`）存在以下痛点：
1. 仅标准 Markdown 超链接 `[label](url)` 可点击；纯文本 URL、行内反引号包裹的路径/网址、代码块内容、工具执行卡片与 QA 证据卡片中的路径均为纯文本，用户必须手动划词复制再切换 Finder 或浏览器。
2. 即使点击已有超链接，也未注入自定义 `openURL` 拦截器，系统会直接转交给 macOS 默认浏览器，无法保证优先使用 **Google Chrome** 打开。
3. 对话气泡中的非图片附件胶囊（`MessageFilePart`）目前为静态不可点击视图。

本设计的目标是让**对话中任意位置的本地文件路径、网页链接及非图片附件都可以单击直达**，并且**所有网页链接及本地 HTML 文件默认使用 Google Chrome 打开**，同时兼顾高帧率滚动体验、极低误识别率以及防误执行安全边界。

### 1.2 目标（Goals）

1. **全对话表面覆盖**：用户消息与 Agent 消息的正文、标题、列表、引用、表格、行内反引号代码、围栏代码块、工具执行卡片、待批准操作栏、QA 证据/发现卡片、折叠/实时压缩摘要、滚动摘要、错误横幅及非图片附件胶囊，全部支持单击直达。
2. **Chrome 优先打开策略**：所有 `http://`、`https://` 网页链接（含补全协议的 `www.` / `localhost:port`）以及本地 `.html/.htm/.xhtml` 文件，默认直接通过 **Google Chrome** 打开；若本机未安装 Chrome，自动回退到系统默认浏览器并弹出轻提示。
3. **安全且顺手的本地文件打开**：
   - 普通文件用系统默认应用直接打开；
   - 目录在 Finder 打开；
   - 本地 HTML 文件用 Google Chrome 打开；
   - 可执行脚本（含带 `+x` 的 `.py`/`.js` 等）、应用程序包与安装包等高危目标**不直接运行**，改为在 Finder 中高亮定位并弹出安全提示；
   - 按住 `⌥ Option` 单击任意本地路径，统一改为在 Finder 中定位选中。
4. **精准的相对路径解析与防误报**：结合当前会话「操作空间」（`conversation.workingDir` → `directAgent?.harnessConfig?.workingDir` → `~`）解析相对路径，并有效过滤 REST API 路由（如 `/api/v1/skills`）、MIME 类型（`application/json`）、日期（`2026/12/31`）与普通斜杠词（`A/B`、`CI/CD`）。
5. **清晰反馈与零静默失败**：路径不存在、打开失败、拦截危险协议、拦截缺少操作空间的相对路径或未安装 Chrome 回退时，均通过 Toast 反馈，并在路径不存在/拦截时提供一键「复制路径 / 复制链接」按钮。
6. **不破坏既有体验**：保留文本划词复制（`.textSelection(.enabled)`）、会话内搜索高亮（`highlightQuery`）、代码语法高亮与流畅滚动（`MessageRenderCache` 缓存与 `Equatable` 差量更新）。

### 1.3 非目标（Non-Goals）

- **不新增设置项**：不在 `SettingsView` 中增加“默认浏览器”或“打开方式”配置项（产品决策：固定默认 Chrome + 自动回退）。
- **不做 IDE 行号跳转**：不集成 VS Code / Cursor / Xcode 等特定编辑器 CLI；带 `:行号` / `:行号:列号` / `#L10-L20` 后缀的路径剥离定位后缀后直接打开对应文件。
- **不扩展至非对话管理弹窗**：不改动 `GlobalMessageSearchSheet`（避免与行级跳转按钮冲突）、`AgentProfileSheetView`、`AgentCardInspectorView`、`MemoryManagerView`、`HarnessInspectorView`、`ScheduledAgentsView` 等非对话文本的链接化；仅对复用了 `QAFindingCardView` 的 `QASuiteView` 接入链接路由与弹窗内 Toast（*设计者裁决*）。
- **不改动 Go 后端 API 与 SQLite 表结构**：不新增接口，不修改历史消息存储格式。
- **不改变系统设置跳转按钮行为**：`MacPermissionHelper` 与 `TaskNotificationService` 中直接调用 `NSWorkspace.shared.open` 打开系统设置的既有逻辑不受影响。

### 1.4 反目标（Anti-Goals）

- 禁止将大模型输出的任意 `.sh`、`.command`、`.app`、`.pkg`、`.dmg`、带 `+x` 权限的脚本（如 `.py`、`.js`、`.rb`、`.pl` 等）或无扩展名可执行二进制通过单击直接运行。
- 禁止在缺少操作空间上下文的 `QASuiteView` 中将相对路径静默回退到 `~` 直接打开（必须拦截并提示，避免命中无关文件或产生误导）。
- 禁止放行 `javascript:`、`applescript:`、`osascript:`、`smb://`、`ssh://` 等不受信任的非网页/非文件 URI 协议。
- 禁止通过拼接 Shell 命令（如 `open -a "Google Chrome" <url>`）拉起外部程序，避免命令/参数注入与子进程开销。
- 禁止在主线程对网络挂载卷（`/Volumes/...`）或大段长文本无上限地同步遍历磁盘 `stat()`，导致滚动掉帧或界面卡死。
- 禁止将普通文本中的 `/api/v1/agents`、`image/png`、`HTTP/1.1`、`2026/12/31`、`是/否` 误标成蓝色可点击路径。

---

## 2. 方案选型（Approaches Considered）

| 方案 | 核心思路 | 权衡与利弊 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. 原生 `AttributedString.link` + 统一识别管线 + `\.openURL` 路由（推荐）** | 在 `MarkdownInlineRenderer`、`CodeSyntaxHighlighter` 与新增 `PlainTextLinkifier` 中为识别到的网址和路径写入 `.link` 属性；在视图树注入 `\.openURL` 统一路由到 `ConversationLinkRouter`，利用 `NSWorkspace` 启动 Chrome 或打开/定位本地文件。 | **优点**：纯 SwiftUI/AppKit 原生方案，与现有 `Text` + `.textSelection(.enabled)` + `MessageRenderCache` 无缝融合；支持 `NSEvent.modifierFlags` 检测 `⌥` 单击；零 WebView/NSTextView 布局同步风险。<br>**缺点**：SwiftUI `Text` 不支持单条链接独立的悬浮气泡 Tooltip（可通过清晰的视觉下划线 + 手型光标 + 失败 Toast 补偿）。 | **选定** |
| **B. 替换消息正文为 `NSViewRepresentable`（`NSTextView`）** | 用 AppKit `NSTextView` 重写消息渲染器，通过 `NSTextViewDelegate` 接管点击、悬浮 Tooltip 和右键菜单。 | **优点**：可定制单链接右键菜单（如“在 Finder 中显示”“复制链接”）与原生悬浮预览。<br>**缺点**：推翻现有 `MarkdownMessageView` 的块级 SwiftUI 排版、表格、折叠代码块与 `Equatable` 缓存体系，在 `LazyVStack` 中处理动态高度和滚动锚点极易产生抖动与回归风险。 | 拒绝 |
| **C. 内嵌 `WKWebView` 渲染消息** | 将 Markdown 转为 HTML 在 WebView 中渲染，通过 JS bridge 回调原生打开逻辑。 | **优点**：前端生态成熟。<br>**缺点**：内存占用高、与原生主题/滚动/搜索定位割裂，违背当前客户端轻量原生设计。 | 拒绝 |

---

## 3. 架构总览与模块划分

全部新增与改造集中在 `macos-app/` 下，分为四个职责清晰的层次（纯逻辑拆入 `Sources/ThinkTankLinkCore/` 供 `swift test` 单测，UI 与 AppKit 执行留在 `Sources/ThinkTankApp/`）：

```text
┌─────────────────────────────────────────────────────────────────────────┐
│ 1. 识别与策略核心（Sources/ThinkTankLinkCore/）                           │
│    - ConversationLinkDetector：URL/file:///路径识别、标点与误报过滤       │
│    - ConversationLinkCodec：thinktank-file://open?... 编解码             │
│    - CachedFileExistenceChecker：有界本地 stat 缓存（跳过慢挂载卷）        │
│    - ConversationLinkPolicy：纯函数路由与安全守卫决策（可 100% 单测）     │
└───────────────────────────────────┬─────────────────────────────────────┘
                                    │ 写入 AttributedString.link + 视觉样式
┌───────────────────────────────────▼─────────────────────────────────────┐
│ 2. 渲染接入层（Sources/ThinkTankApp/）                                   │
│    - Theme.swift（AppTheme.Link 亮暗对比度色板）                         │
│    - MarkdownMessageView / MarkdownInlineRenderer / CodeSyntaxHighlighter│
│    - MessageRenderCache（缓存键纳入 workingDir；新增 plainLinkCache）     │
│    - ChatView / HarnessViews / QAGovernanceCardsView / QASuiteView       │
│    - AttachmentFileChipButton（ChatView 非图片附件胶囊单击下载并打开）    │
└───────────────────────────────────┬─────────────────────────────────────┘
                                    │ 点击触发 SwiftUI OpenURLAction
┌───────────────────────────────────▼─────────────────────────────────────┐
│ 3. 统一路由与执行层（Sources/ThinkTankApp/Core/）                         │
│    - ConversationLinkRouter：NSWorkspace 启动 Chrome / 打开或定位文件     │
│    - ConversationLinkHandlerModifier：注入 openURL + Sheet 独立 Toast    │
│    - AttachmentFileService：鉴权下载与 100 MB LRU 本地附件缓存           │
└───────────────────────────────────┬─────────────────────────────────────┘
                                    │ 结果与异常反馈
┌───────────────────────────────────▼─────────────────────────────────────┐
│ 4. 用户反馈层                                                            │
│    - 主窗口复用 ThinkTankViewModel.showToast(...)                        │
│    - QASuiteView 弹窗内独立承载 GlobalToastOverlay（不被 Sheet 遮挡）    │
│    - 路径不存在 / 协议拦截 / 相对路径拦截 -> Toast + 一键复制按钮        │
└─────────────────────────────────────────────────────────────────────────┘
```

---

## 4. 识别与链接化规则详设（`ConversationLinkDetector`）

### 4.1 基准操作空间解析（`effectiveWorkingDir`）

链接识别与路由层接收可选的 `workingDir: String?` 参数，用以区分“具备会话操作空间”和“无操作空间上下文”两类场景：

- **对话视图（`ChatView`）**：始终计算非空的 `effectiveWorkingDir: String`（传给 `MarkdownMessageView`、工具卡片、QA 卡片与摘要卡片）：
  1. 若 `conversation.workingDir` 去除空白后非空，则使用之（对 `~` 做展开）。
  2. 否则，若为单聊且 `directAgent?.harnessConfig?.workingDir` 非空，则使用之（对 `~` 做展开）。
  3. 否则，回退到当前用户主目录 `FileManager.default.homeDirectoryForCurrentUser.path`。
- **非会话审计弹窗（`QASuiteView`）**：传入 `workingDir = nil`（明确标记缺少操作空间上下文，**不回退到 `~`**）：
  - 隐式相对路径（规则 4d）跳过链接化；
  - 显式相对路径（`./...`、`../...`）或未核验的相对 `ev.artifactPath` 在单击时一律由路由层**拦截**（弹出弹窗内警告 Toast 与「复制路径」按钮，不执行打开）；
  - 后端已核验转为绝对路径的 `ev.artifactPath`、`~/...`、`file://` 与 `run.targetURL` 等网页链接不受影响，照常单击直达。

> **注意**：`ChatView` 中的 `effectiveWorkingDir` 与 `ChatView.workspaceBar` 的显示优先级保持 100% 一致，用户通过底部「操作空间」按钮切换目录后，视图刷新并自动基于新目录重新解析相对路径。

### 4.2 扫描优先级与区间互斥

对任意 `AttributedString` 执行链接化时，按以下**严格优先级**扫描；已被高优先级命中的字符区间记录到已占用掩码（occupied ranges），后续规则绝不重叠覆盖：

#### Pass 0：保留并规整既有 Markdown 链接
- `AttributedString(markdown:)` 已解析出的 `.link` 区间（如 `[文档](https://...)`、`[设计](file:///...)`、`[源码](docs/DESIGN.md)`）优先保留，但做如下规整：
  - 若 `url.scheme == nil`（Markdown 相对路径链接，如 `[设计](docs/DESIGN.md#L10)` 或 `[脚本](./build.sh)`）：将其重写为内部链接 `thinktank-file://open?raw=<encoded>&base=<encodedWorkingDir>&allowRelative=<0|1>`，确保单击时走统一本地路径路由，而不是被 SwiftUI 丢弃。
  - 若 `url.scheme` 为 `http`/`https`/`file`/`mailto`：保持原 URL。
  - 若 `url.scheme` 不在白名单内（例如 `javascript:`、`applescript:`）：保留原 URL 供点击时由路由层拦截并给出明确警告（不静默吞掉也不放行执行）。

#### Pass 1：行内代码（Inline Code）整段路径/网址直通识别
在 `MarkdownInlineRenderer` 中，对每个带有 `inlinePresentationIntent.contains(.code)` 且尚无 `.link` 的 run：
- 取出该 run 的纯文本并裁剪首尾空白（记录原始内部范围，不把首尾空格染色）。
- **为什么单独处理行内代码？**
  - macOS 常见路径包含空格（典型例子：`~/Library/Application Support/ThinkTank/thinktank.db` 或 `/Users/Admin/My Docs/report.pdf`），普通正文正则遇到空格会截断，而反引号已经天然提供了清晰边界。
  - 单个不带 `/` 的文件名在反引号中非常常见（如 `` `README.md` ``、`` `Package.swift` ``、`` `go.mod` ``）。
- 判定规则（命中即整段 linkify）：
  1. 完整匹配合法 Web URL（`https?://...`、`www....`、`localhost:\d+...`）或 `file:///...`；
  2. 以 `~/`、`./`、`../` 或受信任根路径前缀（见 4.3）开头，且不含换行符与非法控制字符：
     - **不含空白字符的单段路径**：直接整段链接化（不要求渲染期 `stat`，保证已删除路径仍可点击并提示「文件不存在 + 复制路径」）；
     - **含空格的多段路径**（*设计者裁决：防止误吞 `./scripts/build-app.sh --release && ls /tmp` 或 `/usr/bin/curl http://...` 这类命令*）：先排除含常见 Shell 运算符/参数（` && `、` || `、` | `、` ; `、` > `、` < `、` --`、` -` 接字母）或以 `/bin/`、`/sbin/`、`/usr/bin/`、`/usr/sbin/` 开头的内容，再通过缓存 `stat` 校验该完整路径（展开 `~` 并剥离可选 `:行号` 后）在本地确实存在时才整段链接化（若位于 `/Volumes/` 或 `/Network/` 则按第 7 节跳过 `stat` 并直接回落）；否则自动回落到 Pass 2~4 逐项提取其中的命令路径与 URL；
  3. 不带前导斜杠的相对路径或带已知后缀的单文件名（如 `docs/DESIGN.md:42`、`README.md`），不含空白、仅当 `workingDir != nil`、通过防误报过滤且在 `effectiveWorkingDir` 下实际存在（经缓存 `stat` 校验）。
- 若整段未命中（例如行内代码是一条完整命令 `` `cat /Users/Admin/a.txt && curl https://example.com` `` 或 `` `./run.sh staging` ``），则回落进入 Pass 2~4，在代码片段内部精准标出其中的路径和网址子串！

#### Pass 2：网页链接（Web URL）与 `file://` URL
1. **带协议 URL**：
   - `https?://[^\s<>"'`\u{3000}]+`（允许 IPv4、IPv6 `[::1]:8080`、`localhost:8080`、中文/Percent 编码路径与查询参数）。
   - `file://[^\s<>"'`\u{3000}]+`。
2. **裸 `www.` 域名**：
   - 前边界不得为字母、数字、`_`、`.`、`@`、`/`；形如 `www\.[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+(?::\d+)?(?:/[^\s<>"'`\u{3000}]*)?`。
   - 构造 `.link` 时自动补全为 `https://<matched>`。
3. **裸本地调试地址（`localhost` / `127.0.0.1` 带端口）**：
   - 前边界不得为字母、数字、`.`、`@`、`/`；形如 `(?:localhost|127\.0\.0\.1):\d{2,5}(?:/[^\s<>"'`\u{3000}]*)?`。
   - 构造 `.link` 时自动补全为 `http://<matched>`（ThinkTank 本地开发与 QA 对话高频出现）。

#### Pass 3：代码/JSON 引号内含空格路径（仅代码与工具参数/输出模式）
在围栏代码块（`CodeSyntaxHighlighter`）及工具卡片/QA 证据卡片（`PlainTextLinkifier`）中：
- 扫描双引号 `"..."` 或单引号 `'...'` 包裹的单行字符串；若去引号后的完整值以 `~/`、`./`、`../` 或受信任 macOS 根路径（如 `/Users/...`、`/Library/Application Support/...`）开头：
  - 若不含空白：直接将**引号内部的内容**标记为路径链接（不吞入引号本身）；
  - 若包含空白（*设计者裁决*）：采用与 Pass 1 相同的双门控策略（先排除 Shell 运算符/参数及 `/bin/`、`/usr/bin/` 命令前缀，再经缓存 `stat` 确认完整路径本地存在后才整段链接化；未通过则不占用区间，交由 Pass 2/4 拆解其中的独立路径与 URL，从而保证 `{"command": "./scripts/build-app.sh --release && ls /tmp"}` 不会被误判为单一路径）。

#### Pass 4：普通本地文件路径
对所有剩余未占用的区间，按以下四类规则匹配（支持尾部可选定位后缀 `(?::\d+(?::\d+)?|#L\d+(?:-L?\d+)?)`）：

| 类别 | 形态示例 | 识别条件 | 渲染时是否检查磁盘存在性 |
| :--- | :--- | :--- | :--- |
| **4a. 主目录路径** | `~/Documents/a.md`、`~/.zshrc` | 前边界为空白、行首或分隔符/标点（非字母数字）；以 `~/` 开头且后接非空路径段 | **否**（路径不存在时点击给 Toast 提示） |
| **4b. 受信任绝对路径** | `/Users/Admin/a.pdf`、`/Applications/Google Chrome.app`（不含空格时）、`/tmp/out.log:42` | 前边界非字母数字与 `/`；以受信任根前缀开头（见 4.3） | **否**（零误报 API 路由；文件已删时仍可点击看提示与复制） |
| **4c. 显式相对路径** | `./scripts/build-app.sh`、`../README.md` | 前边界非字母数字与 `.`；以 `./` 或 `../` 开头且至少包含 1 个有效路径段 | **否**（对话中点击时按 `effectiveWorkingDir` 解析，不存在则弹 Toast；`QASuiteView` 中 `workingDir == nil` 时点击一律拦截并弹复制提示） |
| **4d. 隐式工作区相对路径** | `docs/DESIGN.md`、`macos-app/Sources/ThinkTankApp/Views/ChatView.swift:42`、`backend/go.mod` | 至少包含一个 `/`（多段路径），且通过语法防误报过滤器（见 4.4）；**仅在 `workingDir != nil` 时启用** | **是**（仅在 `effectiveWorkingDir` 下经缓存 `stat` 确认存在时才链接化） |

### 4.3 受信任绝对路径根前缀（防 API 路由误报）

为彻底避免将对话中的 REST 路径（如 `/api/v1/skills`、`/a2a/agents/:id`、`/v1/chat/completions`、`/health`）误识别为本地文件，规则 4b 仅对以下真实 macOS/Unix 根前缀无条件生效：

```text
/Users/  /Volumes/  /Applications/  /Library/  /System/
/tmp/    /private/  /var/           /opt/      /etc/
/usr/    /bin/      /sbin/          /dev/      /home/  /root/
```

对于不在上述白名单内的其他 `/xxx/yyy` 形态：
- 默认**不识别**，避免误报；
- 唯一例外：在显式 `file:///...` 链接或 QA 证据卡片的专用字段 `ev.artifactPath` 中，无论根前缀为何，一律视为文件路径。

### 4.4 标点剥离、括号平衡与误报过滤

1. **中文标点硬截断**：扫描 URL 与路径时，遇到任意全角/中文标点（`，。；：！？、（）【】《》「」『』“”‘’—…`）立即终止（注：中文字符本身允许出现在文件名和 URL 路径中，如 `/Users/Admin/文档/评审.html`、`/Users/Admin/测试报告.md`，仅中文标点截断）。
2. **尾部 ASCII 标点清理**：循环剥离末尾的 `,`、`;`、`!`、`?`、`.`、`'`、`"`、`` ` ``、`<`、`>`、`:`（当 `:` 后不跟数字行号时）。
3. **成对括号/方括号平衡**：
   - 遇到尾部 `)`、`]`、`}` 时，仅当匹配串内部的对应左括号数量 **小于** 右括号数量时才剥离。
   - 效果：`(见 https://example.com/a)` → 提取 `https://example.com/a`；`https://en.wikipedia.org/wiki/Swift_(programming_language)` → 完整保留尾部的 `)`。
4. **4d 隐式相对路径防误报白名单/黑名单**：
   - 忽略首段为常见 MIME 主类型：`application/`、`text/`、`image/`、`audio/`、`video/`、`multipart/`、`font/`、`model/`；
   - 忽略纯数字斜杠（日期/版本号/比率）：`^\d+/\d+`；
   - 忽略无扩展名且短于 3 段的全大写缩写（如 `A/B`、`CI/CD`、`I/O`、`UI/UX`、`HTTP/HTTPS`、`TCP/IP`）；
   - 要求末段要么包含扩展名（`.[A-Za-z0-9]{1,12}`），要么命中常见无扩展名工程文件（`Makefile`、`Dockerfile`、`LICENSE`、`Procfile`、`Gemfile`、`Brewfile`、`Jenkinsfile`），或整串在 `effectiveWorkingDir` 下指向已存在目录。

### 4.5 内部链接编码格式（`thinktank-file://`）

对于检测出的本地文件路径（Pass 0 相对 Markdown 链接、Pass 1、Pass 3、Pass 4 及 `QAFindingCardView` 的 `ev.artifactPath`），构造如下 URL 写入 `AttributedString.link`：

```text
thinktank-file://open?raw=<URLQueryEncoded>&base=<OptionalURLQueryEncoded>&allowRelative=<0|1>&line=<OptionalInt>&col=<OptionalInt>
```

- 当 `workingDir != nil`（对话视图）时：携带 `base=<workingDir>` 与 `allowRelative=1`；
- 当 `workingDir == nil`（如 `QASuiteView`）时：省略 `base` 并置 `allowRelative=0`，显式指示路由层拦截相对路径的单击打开。
- **设计理由**：
  1. 完整保留原始路径文本（如 `./docs/DESIGN.md`、`~/Library/Application Support/...`）、上下文 `base` 与相对路径放行标记，不受 `file://` URL 对相对路径、空格、`#`、`?` 编码歧义的影响。
  2. 即使某个隔离视图意外遗漏了 `\.openURL` 拦截器，macOS LaunchServices 也不认识 `thinktank-file://`，绝不会绕过安全守卫直接执行本地文件（Fail-Safe）。
- 对于 Web URL（`https://` / `http://`）和显式 `file://` URL：保持标准 URL 写入 `.link`，确保 VoiceOver 朗读与系统辅助功能语义自然。

---

## 5. 路由与安全打开策略（`ConversationLinkRouter`）

### 5.1 统一拦截注入点与 Sheet 内 Toast 承载

新增视图修饰器 `.conversationLinkHandler(vm: ThinkTankViewModel, hostSheetToastOverlay: Bool = false)`，内部通过 `.environment(\.openURL, OpenURLAction { url in ... })` 和 `.environment(\.conversationLinkToastSink, toastSink)` 将链接点击统一路由到 `ConversationLinkRouter.shared.handle(url, toastSink: toastSink)` 并返回 `.handled`。

**关键 SwiftUI macOS 注入约束**：
1. **注入位置限定在会产生链接的视图树**：
   - `MainContentView` 根视图（`hostSheetToastOverlay: false`，覆盖整个 `ChatView` 主窗口，复用主窗口已有的 `GlobalToastOverlay`）；
   - `QASuiteView` 弹窗根视图（`hostSheetToastOverlay: true`，因其复用了 `QAFindingCardView` 并展示 `run.targetURL` / `run.summary`；无单会话上下文时 `workingDir` 传 `nil`，**相对路径单击一律拦截不直接打开**，仅放行绝对路径、`~/`、`file://` 与网页链接）。
2. **Sheet 内独立 Toast 承载**：由于主窗口的 `GlobalToastOverlay` 渲染在 macOS 模态 `.sheet` 背后，若直接调用 `vm.showToast(...)`，弹窗内点击失效路径或拦截协议时用户无法看到或点击「复制路径 / 复制链接」按钮。因此当 `hostSheetToastOverlay == true` 时，修饰器在弹窗内部维护独立的局部 `AppToast` 状态与 `GlobalToastOverlay`（不触发主窗口重复渲染），保证弹窗内反馈可见且按钮可点。

### 5.2 路由决策矩阵

`ConversationLinkRouter.handle(_ url: URL, toastSink: LinkToastSink)` 按如下确定性流程执行（全部使用 AppKit `NSWorkspace` 原生 API，不调用任何 Shell 命令；其中 `toastSink` 在主窗口桥接到 `vm.showToast(...)`，在弹窗内桥接到 Sheet 局部 Toast 承载）：

```text
收到点击 URL
 ├─ scheme ∈ {"http", "https"}
 │    └─► openInChrome(url, toastSink: toastSink)
 │
 ├─ scheme == "mailto"
 │    └─► NSWorkspace.shared.open(url)
 │
 ├─ scheme == "file"
 │    └─► handleLocalFile(rawPath: url.path, baseDir: nil, allowRelative: false, displayRaw: url.path, toastSink: toastSink)
 │
 ├─ scheme == "thinktank-file"
 │    ├─ 解析 query: raw, base, allowRelative, line, col
 │    └─► handleLocalFile(rawPath: raw, baseDir: base, allowRelative: allowRelative, displayRaw: raw, toastSink: toastSink)
 │
 └─ 其他任意 scheme（javascript / applescript / smb / ssh 等）
      └─► 拦截拒绝 + Toast(.warning, "已拦截不支持的链接协议：\(scheme)", undoTitle: "复制链接")
```

### 5.3 Google Chrome 启动器（`openInChrome`）

1. **查找 Chrome 应用 URL**（按顺序探测）：
   - `NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.google.Chrome")`
   - 若为 `nil`，检查常见固定路径 `/Applications/Google Chrome.app` 与 `~/Applications/Google Chrome.app` 是否存在。
   - （*设计者裁决*：若正式版 Chrome 均不存在，不静默寻找 Canary/Beta，而是直接回退系统默认浏览器，保证行为符合直觉。）
2. **启动并打开**：
   - 找到 Chrome 时，使用：
     ```swift
     let config = NSWorkspace.OpenConfiguration()
     config.activates = true
     NSWorkspace.shared.open([url], withApplicationAt: chromeAppURL, configuration: config)
     ```
   - 若回调返回 `error != nil`：回退至 `NSWorkspace.shared.open(url)`，并弹 Toast：`warning`，`"Google Chrome 打开失败，已改用系统默认浏览器"`。
3. **本机未安装 Chrome 时的回退**：
   - 直接调用 `NSWorkspace.shared.open(url)` 使用 macOS 系统默认浏览器打开；
   - 弹出轻提示 Toast（`.info`）：`"未检测到 Google Chrome，已使用系统默认浏览器打开"`。

### 5.4 本地路径解析与安全打开（`handleLocalFile`）

#### 步骤 1：路径解析、相对路径拦截与规范化
1. 剥离首尾空白；若仍带 `file://` 前缀（例如某些异常嵌套），转为 `URL.path`。
2. **无操作空间上下文的相对路径拦截**：
   - 若路径既不以 `/` 开头也不以 `~` 开头（即相对路径），且 `allowRelative == false`（如来自 `QASuiteView`）：
   - **立即拦截**，不回退到 `~`，不触发 `NSWorkspace`，弹出 Toast（`.warning`，停留 `4.5s`）：
     - 文案：`"当前视图缺少操作空间上下文，已拦截相对路径的直接打开：\(shortenedRaw)"`
     - 操作按钮：`undoTitle: "复制路径"`，点击将原始相对路径写入系统剪贴板并提示已复制。
   - 终止。
3. 展开 `~`：`NSString.expandingTildeInPath`。
4. 确定候选路径顺序（解决极少数文件名本身含 `:数字` 的边界）：
   - 先解析为绝对路径（若非 `/` 开头，则以 `baseDir`（若为空则取 `~`）拼接并执行 `standardizedFileURL.path`）。
   - 若完整路径直接存在 → 命中。
   - 否则，若末尾包含定位后缀（`:行号`、`:行号:列号`、`#L行号`、`#L行号-L行号`），剥离该后缀后再次检查是否存在 → 命中。
5. **不存在处理**：
   - 弹出 Toast（`.warning`，停留 `4.5s`）：
     - 文案：`"文件或目录不存在：\(shortenedPath)"`
     - 操作按钮：`undoTitle: "复制路径"`，点击将解析后的完整路径写入系统剪贴板并提示已复制。
   - 终止，不调用 `NSWorkspace`。

#### 步骤 2：`⌥ Option` 修饰键优先判定
- 检查 `NSEvent.modifierFlags.contains(.option)`：
  - 若为 `true`，直接调用 `NSWorkspace.shared.activateFileViewerSelecting([resolvedURL])` 在 Finder 中高亮选中目标并结束。

#### 步骤 3：按目标类型与安全守卫分发
读取 `URLResourceValues`（`isDirectory`, `isPackage`, `isApplication`, `isExecutable`, `isSymbolicLink`）及文件扩展名（小写）：

1. **普通目录**（`isDirectory == true && isPackage == false`）：
   - 直接在 Finder 中打开目录：`NSWorkspace.shared.open(resolvedURL)`。（*必须在步骤 3 之前判定，因为 Unix 目录默认具备 `+x` 遍历权限。*）
2. **本地网页文件**（扩展名 ∈ `{"html", "htm", "xhtml"}` 且非目录）：
   - 调用 `openInChrome(resolvedURL, toastSink: toastSink)`，与网页链接保持一致，默认在 Google Chrome 中预览。
3. **高危/可执行目标守卫（禁止直接打开/运行）**：
   满足以下**任一**条件即触发安全守卫：
   - `isApplication == true`；
   - 扩展名属于无条件高危集合（不论是否具备 `+x` 权限）：
     ```text
     app, command, tool, sh, bash, zsh, csh, fish,
     pkg, mpkg, dmg, scpt, scptd, applescript,
     workflow, action, osax, prefpane, qlgenerator, kext,
     jar, exe, bat, cmd, msi, ps1, pyz, run, out, bin
     ```
   - **任意具备可执行权限（`isExecutable == true`，即 POSIX `+x`）的常规文件**（非目录、非应用包）：涵盖带 `+x` 的 `.py`、`.pyw`、`.js`、`.mjs`、`.cjs`、`.ts`、`.rb`、`.pl`、`.php`、`.lua`、`.swift`、`.awk` 等可执行脚本文件，以及无扩展名可执行二进制（如 `backend/bin/thinktank-server`）。
   - **处理动作**：改为调用 `NSWorkspace.shared.activateFileViewerSelecting([resolvedURL])` 在 Finder 中定位选中，并弹 Toast（`.info`）：`"出于安全考虑，已在 Finder 中定位该可执行文件（未直接运行）"`。
   - *注*：**不带 `+x` 权限**的普通源码/文本文档（如权限 `0644` 的 `.py`、`.js`、`.ts`、`.swift`、`.go`、`.md`、`.txt`）不触发此守卫，继续走步骤 4 由系统默认编辑器直接打开。
4. **其他常规文件与安全文档包**（如 `.md`、`.pdf`、`.png`、`.swift`、`.go`、`.json`、`.docx`、`.xlsx`、`.pages`、`.xcodeproj` 等）：
   - 使用 `NSWorkspace.shared.open(resolvedURL, configuration: config)` 打开；
   - 若系统返回错误（例如该扩展名未关联任何默认应用），自动降级调用 `NSWorkspace.shared.activateFileViewerSelecting([resolvedURL])` 并弹 Toast（`.info`）：`"未找到默认打开方式，已在 Finder 中定位"`。

---

## 6. 全对话 UI 接入点与非图片附件设计

### 6.1 接入清单（按文件）

| 视图/模块 | 文件路径 | 改造内容 |
| :--- | :--- | :--- |
| **Markdown 正文与行内元素** | `Views/Components/MarkdownMessageView.swift` | 1. `MarkdownMessageView` 新增 `var workingDir: String? = nil`，更新 `Equatable` 实现比较 `workingDir`。<br>2. `MarkdownInlineRenderer` 接收 `workingDir: String?`，在行内代码着色之后、搜索高亮之前执行 `ConversationLinkDetector.linkify(...)`。<br>3. 标题、正文、引用、有序/无序列表、表格单元格统一透传 `workingDir`。 |
| **围栏代码块** | `Views/Components/MarkdownMessageView.swift` | `MarkdownCodeBlockView` 接收 `workingDir`，透传给 `MessageRenderCache.shared.highlightedCode(...)` → `CodeSyntaxHighlighter.highlight` / `buildPlainAttributedString`，在语法着色之后、搜索高亮之前执行 `ConversationLinkDetector.linkify(...)`。 |
| **渲染缓存** | `Core/MessageRenderCache.swift` | 1. `inlineAttributedString` 与 `highlightedCode` 的缓存 key 纳入 `workingDir`。<br>2. 新增 `linkifiedPlainText(for:workingDir:highlightQuery:)` 与 `linkifiedArtifactPath(_:workingDir:)` 缓存（供工具卡片、QA 卡片、摘要复用，避免滚动重绘重复正则扫描）。<br>3. `clearAll()` 同时清空本地文件存在性 `stat` 缓存。 |
| **消息气泡与摘要** | `Views/ChatView.swift` | 1. 计算当前会话 `effectiveWorkingDir` 并传给 `MessageBubbleView`（更新 `MessageBubbleView.==` 比较 `workingDir`）→ `MarkdownMessageView`、`ToolEventCardView`、`QAFindingCardView`、`QAGovernanceEventsView`。<br>2. `rollingSummary`、`completedSummaryCard`、`autoCompressedSummaryCard`、`errorMessage` 使用 `PlainTextLinkifier` 渲染。<br>3. 将 `expandedMessageContent` 中的非图片附件胶囊升级为可点击的 `AttachmentFileChipButton`。 |
| **工具卡片与审批栏** | `Views/HarnessViews.swift` | `ToolEventCardView` 与 `PendingApprovalRowView` 接收 `workingDir`；将 `event.summary`、`argumentsJSON`、`output`、`error` 改为 `Text(MessageRenderCache.shared.linkifiedPlainText(...))`。 |
| **QA 证据与治理卡片** | `Views/QAGovernanceCardsView.swift`、`Views/QASuiteView.swift` | 1. `QAFindingCardView` 与 `QAGovernanceEventsView` 接收 `workingDir: String? = nil`（`ChatView` 传入 `effectiveWorkingDir`，`QASuiteView` 传 `nil`）。<br>2. `QAFindingCardView`：`ev.artifactPath` 渲染为本地路径链接（`workingDir == nil` 时若为相对路径标记 `allowRelative=0` 供点击拦截）；`ev.httpRequest`、`ev.httpResponse`、`ev.reproScript`、`finding.recommendation`、`finding.description` 使用 `PlainTextLinkifier`。<br>3. `QAGovernanceEventsView`（*设计者裁决*）：**保持既有卡片布局与信息密度不变**，不新增 `targetURL` 展示行，仅对当前已展示的 `ev.stageName`、`ev.reason`、`ev.summary` 使用 `PlainTextLinkifier`。<br>4. `QASuiteView`：已展示的 `run.targetURL` 与 `run.summary` 接入 `PlainTextLinkifier(workingDir: nil)`，相对路径单击一律拦截，并挂载 `.conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)`。 |
| **全局路由注入** | `App/ThinkTankApp.swift` | 在 `MainContentView` 挂载 `.conversationLinkHandler(vm: vm)`；在 `QASuiteView` Sheet 挂载 `.conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)`；在 `vm.bind(port:authToken:)` 中同步配置 `AttachmentFileService.shared.configure(baseURL:authToken:)`。 |
| **语义链接颜色** | `Views/Components/Theme.swift` | 新增 `AppTheme.Link` 颜色令牌（亮/暗模式自适配，满足 WCAG AA 对比度）。 |

### 6.2 非图片附件胶囊单击打开（`AttachmentFileService`）

参考现有 `Core/AttachmentImageService.swift` 的架构（`Sendable` 单例 + `NSLock` 并发请求合并 + Bearer Token 鉴权），新增 `Core/AttachmentFileService.swift`：

1. **缓存目录**：`~/Library/Caches/ThinkTank/attachment-open/<attachmentID>/<sanitizedFileName>`（将文件名中的 `/`、`:`、`..`、控制字符清洗为 `_`，并保证保留原始扩展名以便系统匹配默认应用及 `.html` 识别）。
2. **下载与缓存策略**：
   - 单击附件胶囊时，优先命中本地缓存文件（校验非空文件存在）；
   - 未命中时携带 `Authorization: Bearer <authToken>` 请求 `GET /api/v1/attachments/:id/content`，通过临时文件原子落盘（`write(..., options: .atomic)`）；
   - 同一 `attachmentID` 的并发点击复用同一个 in-flight `Task`；
   - 写入后做轻量总容量修剪（上限 100 MB，按修改时间 LRU 淘汰最旧文件）；
   - `ThinkTankViewModel.clearLocalClientCache()` 同步清理该缓存目录。
3. **打开与反馈**：
   - 附件胶囊点击下载中在图标位显示微型 `RotatingArcSpinner`；
   - 下载完成后通过 `@Environment(\.openURL)` 触发 `openURL(resolvedURL)` 交由 `ConversationLinkRouter` 统一处理（因此 `.html` 附件同样用 Chrome 打开，`.pdf`/`.docx`/`.md` 用默认应用打开，`.sh` 与带 `+x` 脚本在 Finder 定位，`⌥`+单击在 Finder 定位）；
   - 若 `filePart.attachmentID == nil` 但 `filePart.uri` 为 `http(s)://` 或 `file://`，直接调用 `openURL(uri)`；
   - 若下载失败（网络/鉴权/404），通过 `@Environment(\.conversationLinkToastSink)` 弹 Toast（`.error`）：`"无法打开附件「\(name)」：\(reason)"`。

### 6.3 视觉规范与搜索高亮共存

1. **链接样式**（`AppTheme.Link`）：
   - **正文 / 表格 / 摘要 / 工具输出**：前景色使用 `AppTheme.Link.prose`（亮色模式高对比度系统蓝、暗色模式明亮柔和天蓝），配合 `.underlineStyle = .single`。
   - **行内反引号代码（Inline Code）**：保留等宽字体与胶囊底色（`AppTheme.Surface.inlineCodeBg`），前景色切换为 `AppTheme.Link.inlineCode` 并加单下划线，一眼区分“可点击路径/网址”与普通代码标识符。
   - **围栏代码块（Code Well）**：保留等宽字体与深/浅代码槽底色，链接片段叠加单下划线（网址/路径使用 `AppTheme.Link.codeWell`），保证不破坏整体代码阅读层次。
2. **与搜索高亮共存**：
   - 执行顺序固定为：`Markdown 解析 / 语法高亮` → `链接识别与着色` → `搜索关键词高亮（applySearchHighlight）`。
   - `applySearchHighlight` 仅覆盖命中词的 `backgroundColor`（`Color.yellow.opacity(0.45)`）和 `foregroundColor`（`.primary`），**绝不清除 `.link` 属性**，确保搜索结果里的路径和网址依旧可以单击直达。
3. **与划词复制共存**：
   - 所有文本容器维持现有 `.textSelection(.enabled)`，且不向 `AttributedString` 插入任何额外装饰字符（如零宽空格、图标字符），保证用户划词复制得到的文本 100% 忠实于原始消息。

---

## 7. 性能边界与缓存设计

1. **零主线程阻塞原则**：
   - 所有正则表达式编译为 `static let` 常量，只初始化一次。
   - 仅对规则 4d（隐式工作区相对路径）与含空格路径/行内单文件名执行本地 `stat()` 存在性检查，且先经过廉价正则与黑名单预筛。
   - **慢速挂载卷保护**：若 `effectiveWorkingDir` 或目标路径位于 `/Volumes/` 或 `/Network/`（可能是 SMB/NFS/外接慢盘），直接跳过渲染期 `stat()`（显式 `./`、`../`、`~/` 与绝对路径仍正常可点击并在点击时解析）。
   - **有界 Stat 缓存**：`CachedFileExistenceChecker`（受锁有界字典，最多 2048 项，TTL 5 秒，key 为规范化绝对路径），避免滚动时对同一路径反复系统调用。
2. **超大文本保护**：
   - 单段超过 `24 KB`（`24_576` UTF-8 字节）的日志或代码块（例如超长工具输出）：仅对前 `24 KB` 执行自动路径/链接扫描，避免超长单条消息拖慢主线程。
3. **流式输出（Streaming）表现**：
   - 复用 `MarkdownBlockParser` + `MessageRenderCache` 既有机制：历史已完成块全部命中 `inlineAttributedCache` / `codeHighlightCache`，流式期间仅当前正在增长的最后一个块会增量重新扫描。
4. **缓存失效**：
   - `workingDir` 纳入 `MessageRenderCache` 的 key 与 `MarkdownMessageView.==` / `MessageBubbleView.==`，用户在底部栏切换「操作空间」时自动命中新 key、即时刷新相对路径链接，无需手动清缓存。

---

## 8. 测试与验证策略

> *注：当前 `macos-app/Package.swift` 仅包含 `.executableTarget(name: "ThinkTankApp")`，第 1 批实施时将拆出轻量库 Target `ThinkTankLinkCore` 与测试 Target `ThinkTankLinkCoreTests` 纳入 `swift test` 单元测试，同时保持 `./scripts/build-app.sh` 构建产物 `macos-app/.build/release/ThinkTankApp` 完全不变。*

### 8.1 单元测试覆盖矩阵（`ConversationLinkDetector` & `ConversationLinkPolicy` 规则）

> **可测性要求（*设计者裁决*）**：`ConversationLinkDetector` 通过 `FileExistenceChecking` 协议注入存在性检查，`ConversationLinkPolicy` 通过 `FileInspecting` 协议注入文件属性检查，使所有含空格路径、隐式相对路径、Shell 命令排除、`+x` 脚本拦截与 `QASuiteView` 相对路径拦截测试均可在不依赖本机真实目录的前提下 100% 确定性运行。

1. **Web URL 识别**：
   - `https://example.com/a?b=1&c=2`、带中文路径、带括号 `https://en.wikipedia.org/wiki/Swift_(programming_language)`、被中文括号包裹 `（见https://example.com。）`、`www.github.com/org/repo`、`localhost:8080/api/health`、`127.0.0.1:5173`。
2. **本地路径识别**：
   - `~/Documents/报告.pdf`、`/Users/Admin/a.md`、`/Users/Admin/a.swift:42:10`、`/Users/Admin/a.swift#L10-L25`、`./scripts/build-app.sh`、`../README.md`；
   - 行内反引号含空格路径 `` `/Users/Admin/Library/Application Support/ThinkTank/thinktank.db` ``（mock 存在时整段链接化）；
   - 代码/JSON 引号含空格路径 `{"path": "/Users/Admin/My Folder/report.html"}`（mock 存在时整段链接化）；
   - 含空格 Shell 命令反例：`` `./scripts/build-app.sh --release && ls /tmp` ``、`` `/usr/bin/curl http://127.0.0.1:8080/health` ``、`` `./run.sh staging` ``（必须不吞入整段命令，而是分别提取 `./scripts/build-app.sh`、`/tmp`、`http://127.0.0.1:8080/health`、`./run.sh`）；
   - 隐式相对路径 `docs/DESIGN.md`（mock 存在时链接化，不存在或 `workingDir == nil` 时不链接化）。
3. **防误报测试（必须为 0 命中）**：
   - REST 路由：`/api/v1/conversations`、`/a2a/agents/:id`、`/health`；
   - MIME 类型：`application/json`、`text/plain`、`image/png`、`multipart/form-data`；
   - 日期/比率/缩写：`2026/12/31`、`100/200`、`HTTP/1.1`、`A/B`、`CI/CD`、`是/否`。
4. **Markdown 与搜索高亮共存**：
   - `[点击打开](https://example.com)` 不重复拆分；
   - `[设计文档](docs/DESIGN.md)` 正确转换为 `thinktank-file://open?...`；
   - 搜索关键词命中链接内部子串时，`.link` 属性保持完整。
5. **安全路由分类测试**：
   - `https://` / `http://` / `.html` / `.htm` → `.openInChrome`；
   - `.sh` / `.command` / `.app` / `.pkg` / `.dmg` / 无扩展名可执行文件 / **带 `+x` 的 `.py`、`.js`、`.rb` 等可执行脚本** → `.revealInFinderWithSafetyNotice`；
   - **不带 `+x` 的普通 `.py`、`.js`** 及常规 `.md` / `.pdf` / `.png` / 目录（即使目录带 `+x`）→ `.openWithSystemDefault` / `.openDirectoryInFinder`；
   - 按住 `⌥ Option` → 统一 `.revealInFinder`；
   - `allowRelative=0`（`QASuiteView` 场景）下的相对路径（`./repro.py`、`checkout_trace.zip`）→ `.blockedRelativePath`（弹窗内 Toast + 复制路径），同视图下的绝对路径与 `https://` 仍正常放行；
   - `javascript:` / `applescript:` / `smb://` → `.blockedUnsupportedScheme`；
   - 不存在的路径 → `.notFound`。

### 8.2 手工端到端验收清单（macOS 实机）

1. 在单聊与群聊正文、表格、行内反引号、代码块、工具卡片、QA 证据卡片中，分别单击 `https://`、`www.` 与本地 `.html` 路径，确认**均由 Google Chrome 打开并激活窗口**。
2. 单击本地 `.md`、`.png`、`.pdf`、不带 `+x` 的 `.py`/`.js` 与文件夹路径，确认直接由默认应用/Finder 打开。
3. 按住 `⌥ Option` 单击任意存在的文件路径，确认在 Finder 中高亮选中该文件。
4. 单击 `.sh`（如 `./scripts/build-app.sh`）、`.app` 或带 `+x` 的 `.py`/`.js` 脚本路径，确认**不会执行**，而是弹出安全提示并在 Finder 中选中。
5. 在 `QASuiteView` 治理审计弹窗中，单击已核验的绝对 `artifactPath` 与 `run.targetURL` 确认正常打开；单击相对路径确认**被拦截**并在弹窗内弹出带「复制路径」按钮的警告 Toast。
6. 单击不存在的路径（如 `/Users/Admin/does-not-exist.txt`），确认弹出警告 Toast 且点击「复制路径」可正确复制到剪贴板。
7. 切换当前对话「操作空间」目录，验证相对路径（如 `README.md`、`docs/DESIGN.md`）即时生效。
8. 单击对话中已上传的 PDF / Markdown / HTML 附件胶囊，确认下载后直接打开（HTML 进 Chrome，其余进默认应用）。
9. 在有大量链接的对话中测试划词复制、⌘F 会话内搜索高亮及快速上下滚动，确认无卡顿、复制文本无多余字符。

---

## 9. 留给实现者自行决策的细节

- `ConversationLinkDetector` 正则的具体拆分组织方式（纯 `NSRegularExpression` 或 Swift Regex）及内部数据结构命名；
- `AppTheme.Link` 在亮/暗模式下的具体 RGB 色值微调（需满足 WCAG AA 对比度）；
- Toast 文案中过长路径的中间省略策略（如超过 48 字符时保留头尾目录与文件名）。
