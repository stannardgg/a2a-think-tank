# 对话文件路径与网页链接单击直达 — 分批次执行总览（00-INDEX）

- **母版设计文档**：[`../2026-12-31-clickable-paths-and-links-design.md`](../2026-12-31-clickable-paths-and-links-design.md)
- **适用范围**：`a2a-think-tank` macOS 原生客户端（`macos-app`，Swift 6 / SwiftUI / AppKit，macOS 14+）
- **后端变更**：无（不改动 Go 后端接口与 SQLite 表结构）
- **使用说明**：本目录将完整设计文档按**依赖顺序与独立可验边界**拆分为 5 个自包含批次文档。后续智能体**每次只需读取本总览 + 当前批次文档**即可直接编码、测试、验证与提交，无需一次性装载其余批次的细节。

---

## 1. 全局硬约束（所有批次共同遵守）

1. **零后端与零设置项变更**：不改动 Go 后端 API 或 SQLite 表结构；不在 `SettingsView` 新增默认浏览器或打开方式配置项（固定 Chrome 优先 + 自动回退系统默认浏览器）。
2. **纯原生 AppKit，零 Shell 拉起**：浏览器与文件打开仅使用 `NSWorkspace` 原生 API，禁止调用 `Process` 或拼接 `open -a` Shell 命令。
3. **产物路径不变**：拆分 SwiftPM `ThinkTankLinkCore` 库后，必须保证 `macos-app/.build/release/ThinkTankApp` 产物名称与路径不变，`./scripts/build-app.sh` 无需修改即可直接打出 `dist/ThinkTank.app`。
4. **安全红线**：
   - 任何高危扩展名（`.sh`/`.command`/`.app`/`.pkg`/`.dmg` 等）、应用包，以及**任意具备 POSIX `+x`（`isExecutable == true`）的常规文件**（含带 `+x` 的 `.py`/`.js`/`.ts`/`.rb` 等脚本及无扩展名二进制）一律改为 Finder 定位，禁止直接运行；
   - `QASuiteView` 缺少操作空间上下文，相对路径单击一律拦截并弹复制提示，禁止静默回退 `~` 打开；
   - `javascript:`、`applescript:`、`smb://`、`ssh://` 等非白名单协议一律拦截并弹复制提示。
5. **性能与体验红线**：
   - 不向 `AttributedString` 插入额外可见/不可见字符，保持 `.textSelection(.enabled)` 划词复制 100% 忠实原文；
   - 搜索高亮（`highlightQuery`）必须在链接化之后执行，且不得清除 `.link` 属性；
   - 禁止在主线程对 `/Volumes/`、`/Network/` 执行渲染期 `stat()`；单段超 `24_576` UTF-8 字节仅扫描前 `24_576` 字节。
6. **统一编译/测试命令前缀**：所有 macOS `swift test` / `swift build` 命令均附带 `CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache` 与 `--disable-sandbox`。

---

## 2. 批次依赖图与执行顺序

```text
第 1 批：核心识别引擎 + 编码协议 + 有界 stat 缓存 + SwiftPM 单测基础设施
   │   （batch-01-detector-and-core.md）
   ▼
第 2 批：安全路由策略引擎（TDD）+ Chrome 启动器 + 全局/Sheet 拦截修饰器
   │   （batch-02-router-and-chrome.md）
   ▼
第 3 批：语义链接色板 + MessageRenderCache + Markdown / 代码块 / 纯文本链接化
   │   （batch-03-markdown-and-cache.md）
   ▼
第 4 批：ChatView / HarnessViews / QAGovernanceCardsView / QASuiteView / ThinkTankApp 接入
   │   （batch-04-chat-and-qa-surfaces.md）
   ▼
第 5 批：AttachmentFileService + 非图片附件胶囊单击打开 + 缓存清理 + 完整打包验收
       （batch-05-attachments-and-verify.md）
```

---

## 3. 批次清单与验收门禁

| 批次 | 文档 | 核心交付物 | 涉及文件数 | 完成门禁（必须全绿才可进入下一批） |
| :--- | :--- | :--- | :---: | :--- |
| **第 1 批** | [`batch-01-detector-and-core.md`](./batch-01-detector-and-core.md) | `ThinkTankLinkCore` 库与单测 Target、`FileExistenceChecking`、`CachedFileExistenceChecker`、`ConversationLinkCodec`、`ConversationLinkDetector`（Pass 0–4 全量规则与防误报） | 新建 4 / 改 1 | `swift test --disable-sandbox --filter ConversationLinkDetectorTests` 全通过 |
| **第 2 批** | [`batch-02-router-and-chrome.md`](./batch-02-router-and-chrome.md) | `ConversationLinkPolicy`（目录先于 `+x`、全量 `+x` 脚本拦截、`QASuiteView` 相对路径拦截、冒号文件名优先）+ `ConversationLinkRouter`（Chrome 启动器、`⌥` 定位、Sheet Toast 承载） | 新建 3 | `swift test --disable-sandbox --filter ConversationLinkPolicyTests` 全通过 + `swift build --disable-sandbox` 0 错误 |
| **第 3 批** | [`batch-03-markdown-and-cache.md`](./batch-03-markdown-and-cache.md) | `AppTheme.Link`、`MessageRenderCache`（key 含 `workingDir` + `plainLinkCache`）、`MarkdownMessageView` / `MarkdownInlineRenderer` / `CodeSyntaxHighlighter` / `PlainTextLinkifier` | 改 3 | `swift test --disable-sandbox` + `swift build --disable-sandbox` 全通过 |
| **第 4 批** | [`batch-04-chat-and-qa-surfaces.md`](./batch-04-chat-and-qa-surfaces.md) | `ChatView`（`effectiveWorkingDir` + `MessageBubbleView.==` + 摘要/错误）、`HarnessViews`、`QAGovernanceCardsView`、`QASuiteView`（`workingDir: nil` + 弹窗 Toast）、`ThinkTankApp` | 改 5 | `swift test --disable-sandbox` + `swift build --disable-sandbox` 全通过 |
| **第 5 批** | [`batch-05-attachments-and-verify.md`](./batch-05-attachments-and-verify.md) | `AttachmentFileService`（Bearer 下载 + 100 MB LRU 缓存）、`ThinkTankViewModel` 生命周期绑定与缓存清理、`ChatView` `AttachmentFileChipButton`、全量打包与实机验收清单 | 新建 1 / 改 2 | `swift test --disable-sandbox` + `./scripts/build-app.sh` 成功产出 `dist/ThinkTank.app` |

---

## 4. 智能体执行规约（每批通用）

1. **只做本批范围**：严格按当前批次文档的「涉及文件清单」和「接口契约」实施，不提前改动后续批次文件，也不擅自修改前序批次已通过测试的公共接口签名。
2. **先测试再实现（第 1、2 批）**：遵循 TDD，先按批次文档写全测试并确认失败，再编写实现并跑绿。
3. **跨批交接核对**：每批完成后必须执行该批文档末尾的**完成门禁命令**，确认退出码为 0 后按指定范围 `git commit`，再向协调者/用户回报：改动文件列表、实跑验证输出及遗留风险。
4. **五项高风险审查重点（已分配到对应批次单测/门禁）**：
   - Unix 目录默认带 `+x` 权限，必须在 `+x` 可执行守卫**之前**放行普通目录（第 2 批单测）；
   - 文件名本身含 `:数字`（如 `capture_12:30.png`）优先字面匹配，不存在时才剥离 `:line[:col]` / `#L...`（第 2 批单测）；
   - Markdown 相对链接改写与 `javascript:` 等危险协议保留至路由层拦截（第 1、2 批单测）；
   - 搜索高亮覆盖链接子串时必须保留 `.link` 属性（第 1、3 批）；
   - `QASuiteView` 模态弹窗内 Toast 独立渲染且相对路径单击拦截（第 2、4 批）。
