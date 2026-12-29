# A2A Agents 智囊团（ThinkTank）

基于 **A2A（Agent2Agent）协议** 的多 Agent 协作对话平台。用户可在统一的 macOS 客户端中管理多个具备不同专业角色的 Agent，与单个 Agent 进行多模态流式对话，或将多个 Agent 拉入群聊，针对同一问题并行研判、分工协作与观点交锋。

完整架构设计、领域模型、接口规范与分阶段路线图见 [`docs/DESIGN.md`](docs/DESIGN.md)。

## 核心能力

- **Agent 管理**：托管 Agent 与外部远程 A2A Agent 的统一增删改查；托管 Agent 同样通过标准 A2A Server 端点暴露。
- **单聊对话**：流式响应、多轮上下文、任务中断与补充输入（`input-required`）。
- **多模态交互**：图片、文档、音频等附件上传，基于 A2A `Part` 模型传递，发送前校验目标 Agent 的模态能力。
- **记忆系统**：短期记忆（滑动窗口 + 滚动摘要压缩）与长期记忆（跨会话事实沉淀、混合检索、可视化管理）。
- **多 Agent 群聊**：广播并发、`@` 点名、主持人调度、轮流辩论等协作模式，多气泡同步流式渲染。
- **QA Harness 与治理**：内置工具调用（文件、Shell、A2A、macOS GUI 自动化）、审批、安全边界与执行证据留痕。

## 技术栈

| 维度 | 选型 |
| :--- | :--- |
| 后端语言与框架 | Go + Gin |
| Agent 协议 | `a2a-go`（A2A Server / Client） |
| LLM 编排 | CloudWeGo Eino（OpenAI 兼容协议，支持 DeepSeek / 通义千问 / 豆包等） |
| 存储 | SQLite + GORM + FTS5，附件本地磁盘存储 |
| 实时通道 | WebSocket（`gorilla/websocket` / `URLSessionWebSocketTask`） |
| 客户端 | Swift + SwiftUI（macOS 14+），Go 后端以内嵌 Sidecar 方式运行 |

## 目录结构

```text
a2a-think-tank/
├── backend/              # Go 后端（REST API、WebSocket、A2A、记忆引擎、QA Harness）
│   ├── cmd/server/       # 程序入口
│   ├── internal/         # config / domain / repository / service / a2a / llm / ws / harness 等
│   └── go.mod
├── macos-app/            # SwiftUI 原生 macOS 客户端（Swift Package）
│   ├── Sources/ThinkTankApp/
│   └── Package.swift
├── scripts/build-app.sh  # 一键编译后端 + 客户端并组装 ThinkTank.app
├── docs/DESIGN.md        # 架构设计文档
└── dist/                 # 构建产物（已忽略）
```

## 环境要求

- macOS 14 及以上
- Go 1.26+（需 `CGO_ENABLED=1`，SQLite 启用 `fts5` 构建标签）
- Xcode Command Line Tools（Swift 6）

## 构建与运行

### 一键构建 macOS 应用

```bash
./scripts/build-app.sh
open dist/ThinkTank.app
```

脚本依次完成：编译 Go Sidecar 至 `backend/bin/thinktank-server` → `swift build -c release` 编译客户端 → 组装 `dist/ThinkTank.app`。

### 单独运行后端

```bash
cd backend
CGO_ENABLED=1 go build -tags sqlite_fts5 -o bin/thinktank-server ./cmd/server
./bin/thinktank-server --port 8080 --data-dir ./data
```

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--host` | `127.0.0.1` | HTTP 监听地址 |
| `--port` | `0` | 监听端口，`0` 表示随机空闲端口 |
| `--data-dir` | `~/Library/Application Support/ThinkTank`（macOS） | SQLite 数据库、附件与 QA 沙箱目录 |
| `--debug` | `false` | 调试模式 |
| `--use-keychain` | `false`（可用 `THINKTANK_USE_KEYCHAIN=1` 开启） | macOS 下将主加密密钥托管至 Keychain，失败时回退到 `.secret.key` |

数据目录也可通过环境变量 `THINKTANK_DATA_DIR` 指定。

### 运行测试

```bash
cd backend
CGO_ENABLED=1 go test -tags sqlite_fts5 ./...
```

## 数据与配置说明

- 运行时数据默认位于 `~/Library/Application Support/ThinkTank/`，包含 `thinktank.db`、`attachments/`、`qa_sandboxes/` 与本地加密密钥 `.secret.key`（开启 `--use-keychain` 后优先使用 macOS Keychain）。
- 模型供应商、BaseURL、API Key 与模型名称在应用设置中配置；全局 `llm_api_key` 与 Agent 级密钥均经 AES-256-GCM 加密后落库，旧版明文配置可平滑读取。
- 托管 Agent 的 A2A 执行端点 `/a2a/agents/:id`（POST）需要本地鉴权令牌；`/api/v1/ws` 之外不再接受 `?token=` 查询参数，访问日志亦会剥离查询串。

## 仓库约定

以下内容已通过 [`.gitignore`](.gitignore) 排除，不应提交：

- 构建产物：`dist/`、`backend/bin/`、`macos-app/.build/`
- 运行时数据与密钥：`*.db*`、`.secret.key`、`.env*`、`*.pem`、`data/`
- 日志：`*.log`
- 本地 QA 验证沙箱：`qa_sandbox/`、`qa_sandbox_sec/`、`qa_sandbox_funccontract/`、`qa-sandbox/`（含临时二进制副本、测试数据库、生成密钥与探测证据）
- 系统文件：`.DS_Store` 等
