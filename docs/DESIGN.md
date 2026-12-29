# A2A Agents 智囊团 — 项目设计文档

> **文档状态**：选型已锁定（Ready for Phase 0）  
> **文档用途**：本项目全生命周期的架构蓝图与分阶段开发基线，后续所有阶段开发均以本文档为准。

---

## 1. 项目概述

### 1.1 项目定位
构建一个基于 **A2A（Agent2Agent）协议** 的多 Agent 协作对话平台（“Agents 智囊团”）。用户可以在统一界面中管理多个具备不同专业角色与能力的 Agent，既能与单个 Agent 开展多模态深度对话，也能将多个 Agent 拉入群聊，针对同一问题实现并行研判、分工协作或观点交锋。

### 1.2 核心能力范围

| 维度 | 核心能力 |
| :--- | :--- |
| **Agent 管理** | 支持 Agent 的增删改查（CRUD），同时兼容**平台托管 Agent** 与 **外部远程 A2A Agent** |
| **单聊对话** | 左侧选择任意 Agent 发起独立会话，支持流式响应、多轮上下文记忆、任务中断与补充输入（`input-required`） |
| **多模态交互** | 支持上传图片、文档、音频等附件，基于 A2A `Part` 模型传递，并在发送前校验目标 Agent 的模态能力 |
| **短期与长期记忆** | 短期记忆（滑动窗口 + 滚动摘要压缩）保障长对话不失忆；长期记忆（跨会话事实/偏好沉淀 + 检索召回 + 可视化管理）让智囊团越用越懂你 |
| **多 Agent 群聊** | 支持创建群聊、管理群成员，提供广播并发、`@` 点名、主持人调度、轮流辩论等协作模式，前端多气泡同步流式渲染 |

### 1.3 非目标范围（当前规划暂不做）
- 多租户复杂 RBAC 权限体系与计费结算系统（初期面向单用户 / 小团队自托管场景）。
- Agent 内部工具市场的复杂编排 IDE（托管 Agent 聚焦 Prompt、模型参数与基础能力配置，复杂编排可由外部远程 A2A Agent 接入）。

---

## 2. 系统架构设计

### 2.1 核心架构原则
1. **一切皆 A2A Agent**：平台内部不区分“普通聊天机器人”和“A2A Agent”。托管 Agent 在平台内部同样通过标准 A2A Server 协议暴露端点，平台 BFF 统一通过 A2A Client 与托管 Agent、远程 Agent 通信。
2. **协议与实现解耦**：LLM 供应商、数据库、文件存储、消息推送均通过 Go `interface` 抽象，确保技术选型可插拔、低成本替换。
3. **以平台为群聊事实源**：由于 A2A 协议本身面向点对点交互，群聊的成员关系、共享历史上下文、发言轮次与并发调度均由平台编排层统一维护。

### 2.2 系统分层架构

```mermaid
flowchart TD
    UI["客户端 UI (Web SPA 或 macOS SwiftUI 原生端)"]
    BFF["Go 后端 BFF 与编排层 (Web 服务或 macOS 内嵌 Sidecar)"]
    
    subgraph Core["后端核心模块"]
        AgentMgr["Agent 管理与发现服务"]
        ConvMgr["会话与消息服务"]
        MemorySvc["记忆引擎 (短期摘要 / 长期召回与提炼)"]
        GroupEngine["群聊调度引擎 (Fan-out / 路由 / 防循环)"]
        FileSvc["附件与多模态服务"]
        StreamHub["实时流式推送中心"]
    end

    A2AClient["A2A Client 层 (统一协议适配)"]
    
    subgraph Hosted["平台托管 A2A Server (内置进程)"]
        HostedRouter["动态 A2A 路由 (/a2a/agents/:id)"]
        LLMRuntime["LLM 执行引擎 (接口抽象)"]
    end

    RemoteAgent["外部远程 A2A Agent (Python / Go / 第三方服务)"]

    DB[("关系型数据库 + 向量/全文索引")]
    Storage[("文件存储 (本地磁盘 / 对象存储)")]

    UI -->|"REST API + 实时流 (HTTP/UDS)"| BFF
    BFF --> Core
    AgentMgr --> DB
    ConvMgr --> DB
    MemorySvc --> DB
    FileSvc --> Storage
    GroupEngine --> A2AClient
    ConvMgr --> A2AClient
    A2AClient -->|"A2A 协议"| HostedRouter
    A2AClient -->|"A2A 协议"| RemoteAgent
    HostedRouter --> LLMRuntime
    A2AClient --> StreamHub
    StreamHub -->|"流式事件"| UI
```

### 2.3 核心业务时序

#### 场景 A：单聊 + 多模态附件流式对话
```mermaid
sequenceDiagram
    actor User as 用户
    participant Web as 前端
    participant BFF as Go 后端
    participant File as 文件服务
    participant Client as A2A Client
    participant Agent as 目标 A2A Agent

    opt 包含附件
        User->>Web: 选择图片/文档
        Web->>BFF: POST /api/v1/attachments
        BFF->>File: 保存文件并生成元数据
        File-->>Web: 返回 attachment_id 与预览地址
    end

    User->>Web: 输入文本并发送
    Web->>BFF: POST /api/v1/conversations/:id/messages
    BFF->>BFF: 校验目标 Agent Card 的 inputModes
    BFF->>BFF: 持久化用户消息 & 组装 A2A Parts
    BFF->>Client: 调用 message/stream (携带 contextId)
    Client->>Agent: 发送 A2A 流式请求

    loop 流式事件到达
        Agent-->>Client: TaskStatusUpdate / TaskArtifactUpdate
        Client-->>BFF: 转发事件
        BFF-->>Web: 推送 delta 片段
        Web-->>User: 实时渲染回复
    end

    Agent-->>Client: 状态变为 completed / input-required
    BFF->>BFF: 落库完整回复与 Task 状态
    BFF-->>Web: 推送 message.done
```

#### 场景 B：群聊并发扇出（广播模式示例）
```mermaid
sequenceDiagram
    actor User as 用户
    participant Web as 前端
    participant BFF as 群聊调度引擎
    participant A1 as Agent A (架构师)
    participant A2 as Agent B (产品经理)

    User->>Web: 在群聊发送需求与附件
    Web->>BFF: POST /api/v1/conversations/:id/messages
    BFF->>BFF: 读取最近 N 条群历史 & 确定本次响应成员 [A1, A2]
    BFF-->>Web: 返回本次响应的占位消息列表 (含各自 message_id)

    par 并发调用 A1
        BFF->>A1: A2A message/stream (附带群聊共享上下文)
        A1-->>BFF: 流式片段 (agent_id=A1)
        BFF-->>Web: 推送 delta (agent_id=A1)
    and 并发调用 A2
        BFF->>A2: A2A message/stream (附带群聊共享上下文)
        A2-->>BFF: 流式片段 (agent_id=A2)
        BFF-->>Web: 推送 delta (agent_id=A2)
    end

    BFF->>BFF: 汇总落库各成员回复（单个失败不影响其他成员）
    BFF-->>Web: 推送整轮调度结束事件
```

---

## 3. 领域模型与数据设计

### 3.1 实体关系图

```mermaid
erDiagram
    AGENTS ||--o{ CONVERSATION_MEMBERS : "joins"
    AGENTS ||--o{ MEMORIES : "owns"
    CONVERSATIONS ||--o{ CONVERSATION_MEMBERS : "has"
    CONVERSATIONS ||--o{ MESSAGES : "contains"
    MESSAGES ||--o{ ATTACHMENTS : "references"
    MESSAGES ||--o| TASK_RUNS : "tracks"

    AGENTS {
        string id PK
        string type "hosted | remote"
        string name
        string avatar
        string description
        string endpoint_url
        string auth_config_encrypted
        string system_prompt
        string model_provider
        string model_name
        json model_params
        json agent_card_json
        string status "active | disabled | unreachable"
        datetime created_at
        datetime updated_at
    }

    CONVERSATIONS {
        string id PK
        string type "direct | group"
        string title
        string group_mode "broadcast | mention | moderator | round_robin"
        string moderator_agent_id "nullable"
        json group_policy "max_rounds, context_window, timeout_sec"
        text rolling_summary "短期记忆: 早期对话滚动摘要"
        string summary_upto_msg_id "已压缩到的最后一条消息ID"
        datetime created_at
        datetime updated_at
    }

    CONVERSATION_MEMBERS {
        string id PK
        string conversation_id FK
        string agent_id FK
        string a2a_context_id
        int sort_order
        datetime joined_at
    }

    MESSAGES {
        string id PK
        string conversation_id FK
        string sender_type "user | agent | system"
        string sender_agent_id "nullable"
        json parts_json "A2A TextPart/FilePart/DataPart 数组"
        string status "pending | streaming | input_required | completed | failed | canceled"
        string error_message
        datetime created_at
    }

    ATTACHMENTS {
        string id PK
        string message_id "nullable until bound"
        string file_name
        string mime_type
        int64 size_bytes
        string storage_key
        string sha256
        datetime created_at
    }

    TASK_RUNS {
        string id PK
        string message_id FK
        string agent_id FK
        string a2a_task_id
        string a2a_context_id
        string status
        int latency_ms
        json usage_json
        datetime started_at
        datetime finished_at
    }

    MEMORIES {
        string id PK
        string scope "global | agent | group"
        string agent_id "nullable"
        string conversation_id "nullable"
        string category "fact | preference | decision | experience"
        text content
        float importance "0.0 - 1.0"
        string source_message_id "nullable"
        string embedding_ref "向量存储ID或内联向量"
        datetime last_accessed_at
        datetime created_at
        datetime updated_at
    }
```

### 3.2 关键字段设计说明
- **`agents.type`**：
  - `hosted`：平台托管，使用 `system_prompt`、`model_provider`、`model_name`、`model_params` 驱动，自动挂载本地 A2A 端点并实时生成 `agent_card_json`。
  - `remote`：外部接入，填写 `endpoint_url`（以及可选的加密鉴权凭证 `auth_config_encrypted`），平台拉取其 `/.well-known/agent.json` 缓存在 `agent_card_json` 中。
- **`conversation_members.a2a_context_id`**：
  - 每个会话里的每个 Agent 独立维护一个 `a2a_context_id`，确保不同会话之间上下文完全隔离。
- **`messages.parts_json`**：
  - 直接对齐 A2A 协议的 `Part` 结构，例如：
    ```json
    [
      { "kind": "text", "text": "请帮我评审这份架构图中的单点风险" },
      { "kind": "file", "file": { "name": "arch.png", "mimeType": "image/png", "uri": "attachment://att_123" } }
    ]
    ```
  - 内部存储使用逻辑标识 `attachment://att_123`，在真正发送给远程 Agent 时由后端动态转换为带过期时间的签名 URL 或内联 base64（依配置与文件大小而定）。

---

## 4. 核心功能模块详细设计

### 4.1 Agent 增删改查（CRUD）与协议适配
- **新增托管 Agent**：
  - 表单项：名称、头像、简介、System Prompt、模型配置（Provider / Model / Temperature）、支持的输入模态（纯文本 / 图片 / 文档）。
  - 创建后自动分配内部端点 `/a2a/agents/{id}` 与标准 Agent Card 端点 `/a2a/agents/{id}/.well-known/agent.json`。
- **新增远程 Agent**：
  - 输入远程 A2A Base URL 及鉴权信息（无鉴权 / Bearer Token / API Key Header）。
  - 点击“探测连接”时，后端自动拉取 `/.well-known/agent.json`，解析展示名称、技能（Skills）、支持模态（`defaultInputModes` / `defaultOutputModes`）及是否支持流式（`capabilities.streaming`）。
- **编辑与删除**：
  - 托管 Agent 允许修改全部字段，保存后立即生效。
  - 远程 Agent 仅允许修改本地备注名、头像、鉴权凭证和启用状态，支持一键“重新拉取 Agent Card”。
  - 删除采用**软删除**，保证历史会话记录仍可正常查看已删除 Agent 的头像与历史发言。

### 4.2 单聊与任务生命周期管理
- **发送消息**：创建用户消息记录 + 创建一条 `status=streaming` 的 Agent 占位消息，调用 A2A `message/stream`（若目标 Agent 不支持流式，则自动降级调用 `message/send`）。
- **停止生成**：前端点击停止按钮，调用后端取消接口 → 后端向目标 Agent 发送 A2A `tasks/cancel` 并取消当前 Go `context.Context`，将消息状态置为 `canceled`。
- **多轮补充输入（`input-required`）**：当 Agent 返回 `input-required` 状态时，前端在对应消息气泡下高亮提示“该 Agent 需要你补充信息”，用户下一条输入自动沿用同一 `taskId` 与 `contextId` 继续推进任务。

### 4.3 多模态附件处理
- **两步上传机制**：先通过独立上传接口把文件落盘/入对象存储，拿到 `attachment_id`，发送消息时仅提交 `attachment_id` 列表，避免大文件阻塞消息接口。
- **模态前置校验**：发送前检查目标 Agent（或群聊各成员）的 `agent_card_json.defaultInputModes`。
  - 单聊不兼容：前端直接提示“当前 Agent 不支持该类型附件”。
  - 群聊部分兼容：可选择“仅发送给支持该模态的 Agent”或“自动跳过附件仅发文本给不支持的 Agent”。
- **远程传输策略**：
  - 文件小于阈值（如 2MB）且目标支持 inline 时，可直接编码为 A2A `FileWithBytes`。
  - 文件较大时，提供短期有效的签名下载 URI（`FileWithUri`）；若平台仅运行在内网而远程 Agent 在公网，则回退为 `FileWithBytes` 或在发送前给出明确告警。

### 4.4 群聊调度引擎（核心模块）
群聊调度器抽象为统一接口 `GroupScheduler`，内置四种策略：

| 模式 | 调度逻辑 | 适用场景 |
| :--- | :--- | :--- |
| **`broadcast`（广播）** | 使用并发协程同时向群内所有启用 Agent 扇出请求，各自流式推送到前端独立气泡 | 头脑风暴、多视角并发评审 |
| **`mention`（`@` 点名）** | 解析消息中的 `@AgentName`，仅触发被点名的 Agent；未点名时不触发或按默认策略提示 | 日常按需呼叫特定专家 |
| **`moderator`（主持人）** | 先将消息发给指定的“主持人 Agent”，由其输出结构化决策（选择哪些成员发言、按并发还是顺序），再由调度器分发 | 复杂问题自动分诊与汇总 |
| **`round_robin`（轮流/辩论）** | 按成员顺序依次串行调用，后一位 Agent 的上下文包含前一位刚产出的回复，支持配置最大轮次及最终总结 Agent | 方案辩论、串联流水线评审 |

**群聊上下文同步机制**：
- 每次调用群内某个 Agent 时，后端提取该群最近 $N$ 条（可配置，默认 20 条）消息，构造统一的群聊上下文摘要/消息序列（明确标注 `[用户]`、`[架构师 Agent]`、`[法务 Agent]`），保证每个 Agent 都知道“群里刚才谁说了什么”。

**安全与防失控机制**：
- 每个 Agent 独立超时控制（默认 120s），单个 Agent 超时或报错仅标记其自身气泡为 `failed`，不中断同组其他 Agent。
- 轮流/主持人模式强制校验 `max_rounds` 上限（默认 ≤ 5 轮），严防死循环与 Token 失控。
- 支持一键取消当前轮次所有正在运行中的 A2A Tasks。

### 4.5 短期记忆与长期记忆系统（Memory Engine）

为了避免长对话超 Token 窗口以及跨会话失忆，系统内置分层记忆架构：

#### 1. 短期记忆（Short-Term / Working Memory）
- **作用范围**：当前单聊或群聊会话。
- **核心机制（滑动窗口 + 滚动摘要）**：
  - 保留最近 $K$ 条（如 12~20 条）完整原始消息，确保近期细节不丢失。
  - 当未压缩的历史消息数或估算 Token 数超过阈值时，后台异步触发摘要任务，将旧消息合并压缩到 `conversations.rolling_summary` 并推进 `summary_upto_msg_id`。
  - 实际拼装上下文顺序：`System Prompt` → `召回的长期记忆` → `rolling_summary（早期对话摘要）` → `最近 K 条原始消息`。

#### 2. 长期记忆（Long-Term Memory）
- **作用范围与隔离级别**：
  - **`global`（用户全局记忆）**：用户身份、技术偏好、长期项目背景，智囊团全员可按配置读取。
  - **`agent`（Agent 专属记忆）**：单个专家在历史交流中沉淀的专业偏好、决策风格与领域经验，仅该 Agent 可见。
  - **`group`（群组共享记忆）**：某专项智囊团群聊达成的共识与阶段性结论。
- **写入流程（异步提炼 + 去重合并）**：
  - 每轮对话完成后，后台异步运行 `MemoryExtractor`，判断对话中是否出现值得长期保留的事实/偏好/决策。
  - 写入前先检索相似已有记忆：若重复则跳过；若内容更新（如“数据库从 MySQL 改为 PostgreSQL”）则执行**覆盖/合并更新**，避免记忆自相矛盾。
- **召回流程（混合检索）**：
  - 发送消息前，基于当前用户输入执行 Top-K 检索（支持**向量语义检索 + 关键词全文检索**，并结合 `importance` 与 `last_accessed_at` 做时间衰减重排）。
  - 召回结果通过清晰的系统上下文块注入给托管 Agent（或在远程 A2A Agent 调用时作为前置背景信息传入）。
- **人工可控（记忆管理 UI）**：
  - 提供专门的“记忆管理”面板，允许用户按范围（全局 / 指定 Agent / 群组）查看、搜索、手动新增、编辑与删除记忆条目，并在消息气泡上支持查看“本次回复引用了哪些长期记忆”。

---

## 5. 接口与事件规范

### 5.1 REST API 概览（`/api/v1`）

| 模块 | 方法与路径 | 说明 |
| :--- | :--- | :--- |
| **Agent** | `GET /agents` | 获取 Agent 列表（支持按 type/status 筛选） |
| | `POST /agents` | 创建托管 Agent 或接入远程 Agent |
| | `POST /agents/discover` | 探测远程 URL 并返回解析后的 Agent Card 预览 |
| | `GET /agents/:id` | 获取 Agent 详情与完整 Card |
| | `PUT /agents/:id` | 更新 Agent 配置 |
| | `DELETE /agents/:id` | 软删除 Agent |
| | `POST /agents/:id/refresh-card` | 重新拉取远程 Agent Card |
| **会话** | `GET /conversations` | 获取单聊与群聊列表（按最后活跃时间倒序） |
| | `POST /conversations` | 创建单聊或群聊 |
| | `PATCH /conversations/:id` | 修改标题、群聊模式、成员增减 |
| | `DELETE /conversations/:id` | 删除会话 |
| **消息** | `GET /conversations/:id/messages` | 分页拉取历史消息 |
| | `POST /conversations/:id/messages` | 发送消息（含文本、附件 ID、`@` 列表），触发单聊或群聊调度 |
| | `POST /tasks/:taskRunId/cancel` | 取消单个正在执行的 Agent 任务 |
| | `POST /conversations/:id/cancel-all` | 取消当前会话所有运行中的任务 |
| **附件** | `POST /attachments` | 上传多模态附件（`multipart/form-data`） |
| | `GET /attachments/:id/content` | 下载/预览附件（支持签名鉴权） |
| **记忆** | `GET /memories` | 按 `scope` / `agent_id` / 关键词检索长期记忆 |
| | `POST /memories` | 手动新增一条长期记忆 |
| | `PUT /memories/:id` | 编辑记忆内容或权重 |
| | `DELETE /memories/:id` | 删除指定长期记忆 |
| **实时通信** | `WS /ws`（或 `/conversations/:id/ws`） | 建立 WebSocket 长连接，支持多会话事件订阅、实时流式推送与心跳保活 |

### 5.2 实时流式事件协议（统一 Envelope）
无论最终选用 SSE 还是 WebSocket，前端与后端统一采用以下事件结构，确保群聊中多个 Agent 的流式输出互不串台：

```json
{
  "event": "message.delta",
  "conversation_id": "conv_01",
  "message_id": "msg_99",
  "agent_id": "agent_arch",
  "task_run_id": "run_42",
  "timestamp": 1766799600000,
  "data": {
    "part_index": 0,
    "kind": "text",
    "delta": "从高可用角度看，这里存在两个单点..."
  }
}
```

标准事件类型：
- `message.start`：某 Agent 开始生成（前端渲染对应 Agent 的流式气泡）
- `message.delta`：增量文本片段
- `message.artifact`：Agent 产出的文件/结构化 Artifact
- `message.status`：状态变更（如 `working` → `input_required`）
- `message.done`：该 Agent 本次回复完成（附带耗时与 Token 用量）
- `message.error`：该 Agent 执行失败（附带可读错误信息）
- `round.done`：群聊本轮所有调度结束

---

## 6. 前端页面与交互设计

### 6.1 布局结构
采用经典桌面端左右分栏布局（响应式适配窄屏）：
- **左侧栏（约 280px）**：
  - 顶部：搜索框 + 快捷操作按钮（`+ 新建 Agent`、`+ 创建群聊`）。
  - Tab 切换或分组折叠：**单聊 / 智囊团成员列表**（展示头像、名称、托管/远程徽标、在线状态点）与 **群聊列表**（展示群头像组合、成员数、当前模式标签）。
  - 悬浮/右键菜单：编辑 Agent、查看 Agent Card、删除。
- **右侧主区（自适应）**：
  - **顶栏**：当前对话对象/群名称；群聊时展示成员头像条、快速切换发言模式下拉框（广播 / `@` / 主持人 / 轮流）、群设置抽屉入口；单聊时展示目标 Agent 支持的模态图标与“查看 Card”入口。
  - **消息区**：
    - 支持 Markdown、代码高亮、图片灯箱预览、文档附件卡片。
    - 群聊中多个 Agent 并发回复时，各自拥有独立带头像和角色名的气泡，并独立显示“思考中 / 生成中 / 已停止 / 失败重试”状态。
  - **输入区**：
    - 支持点击/拖拽/粘贴上传附件，展示缩略图与移除按钮。
    - 群聊中输入 `@` 弹出成员自动补全列表。
    - 发送中按钮切换为“停止生成”。

---

## 7. 技术选型决策清单（已锁定）

以下技术栈已由项目负责人确认锁定，作为 Phase 0 及后续各阶段的统一开发基线：

| 序号 | 技术维度 | 锁定方案 | 关键说明 |
| :--- | :--- | :--- | :--- |
| **1** | **Go Web 框架** | **Gin** | 提供 REST API、静态附件服务、WebSocket 升级与托管 Agent 动态路由 |
| **2** | **A2A Go SDK** | **`a2a-go`** (`github.com/a2aproject/a2a-go`) | 官方 SDK，统一实现 `a2asrv`（托管 Agent）与 `a2aclient`（单聊/群聊/远程调用） |
| **3** | **托管 Agent LLM 编排层** | **CloudWeGo Eino** (`eino` + `eino-ext`) | 负责托管 Agent 的对话编排、多模态输入转换与模型调用 |
| **4** | **默认大模型供应商** | **国内模型（OpenAI 兼容协议）** | 默认支持 DeepSeek / 通义千问（Qwen-VL 多模态）/ 豆包（Ark），通过 BaseURL + API Key + Model 灵活配置，同时支持扩展多 Provider |
| **5** | **数据库与访问层** | **SQLite + GORM** | 数据存储于 `~/Library/Application Support/ThinkTank/thinktank.db`，零外部依赖 |
| **6** | **附件文件存储** | **本地磁盘目录** | 存储于 `~/Library/Application Support/ThinkTank/attachments/`，按日期/SHA256 分目录管理 |
| **7** | **客户端形态与 UI 技术栈** | **macOS 原生 `Swift + SwiftUI` + Go Sidecar** | SwiftUI 负责原生 UI 与进程托管，Go 编译为独立二进制随 `.app` 打包，启动时监听本地随机空闲端口 |
| **8** | **实时流式通道** | **WebSocket**（`gorilla/websocket` / `coder/websocket` + Swift `URLSessionWebSocketTask`） | 全双工长连接，支持群聊多 Agent 并发流式推送、停止指令与状态同步 |
| **9** | **长期记忆检索引擎** | **SQLite + `sqlite-vec` + `FTS5`** | 单库实现关系存储 + 向量语义检索 + 关键词全文检索，完美契合 macOS 单机 `.app` 打包 |

---

## 8. 项目目录结构规划

```text
a2a-think-tank/
├── docs/
│   └── DESIGN.md                 # 本设计文档
├── backend/                      # Go 后端服务（同时作为 macOS Sidecar 二进制源码）
│   ├── cmd/server/main.go        # 程序入口（支持 --port 0 随机端口与优雅退出）
│   ├── internal/
│   │   ├── config/               # 配置加载（数据目录、模型默认配置）
│   │   ├── domain/               # 核心实体模型与 Repository/Provider 接口定义
│   │   ├── repository/           # SQLite + GORM + FTS5 / sqlite-vec 实现
│   │   ├── storage/              # 本地磁盘附件存储实现
│   │   ├── llm/                  # CloudWeGo Eino + 国内模型(OpenAI 兼容) 适配层
│   │   ├── a2a/
│   │   │   ├── client/           # a2a-go Client 封装
│   │   │   └── hosted/           # 托管 Agent 的动态 a2a-go Server 实现
│   │   ├── service/
│   │   │   ├── agent_service.go  # Agent CRUD 与远程 Card 发现
│   │   │   ├── chat_service.go   # 单聊与任务生命周期管理
│   │   │   ├── memory_service.go # 短期滚动摘要 + 长期记忆提炼/混合检索
│   │   │   ├── group_scheduler.go# 群聊调度引擎（4种模式）
│   │   │   └── file_service.go   # 附件管理与模态校验
│   │   ├── ws/                   # WebSocket Hub（多会话广播、心跳、断线清理）
│   │   └── transport/http/       # Gin 路由、Handler、中间件
│   └── go.mod
├── macos-app/                    # Swift + SwiftUI 原生 macOS 客户端
│   ├── Package.swift             # Swift Package（或 Xcode 工程）
│   └── Sources/ThinkTankApp/
│       ├── App/                  # App 入口与生命周期管理
│       ├── Core/
│       │   ├── SidecarManager.swift   # 启动/监控/优雅关闭 Go 二进制
│       │   ├── APIClient.swift        # REST API 客户端
│       │   └── WebSocketClient.swift  # URLSessionWebSocketTask 流式客户端
│       ├── Models/               # Codable 数据模型（与后端契约对齐）
│       ├── ViewModels/           # 会话、Agent、记忆状态管理
│       └── Views/
│           ├── Sidebar/          # 左侧 Agent/群聊列表与管理表单
│           ├── Chat/             # 右侧聊天窗、多气泡流式渲染、输入框、@选择器
│           ├── Memory/           # 长期记忆管理面板
│           └── Settings/         # 模型供应商与 API Key（Keychain）设置
└── scripts/
    └── build-app.sh              # 一键编译 Go 二进制 + SwiftUI 并组装 ThinkTank.app
```

---

## 9. 分阶段开发路线图与验收标准

后续开发严格按以下阶段推进，**上一阶段通过验收后再进入下一阶段**。

### Phase 0：选型锁定与工程初始化
- **目标**：敲定第 7 章技术选型，搭好前后端骨架与核心抽象接口。
- **关键任务**：
  1. 在本文档中补全第 7 章最终选型结论。
  2. 初始化 `backend/` 与 `frontend/` 工程，配置热重载、环境变量与统一日志。
  3. 建表迁移脚本（`agents`、`conversations`、`conversation_members`、`messages`、`attachments`、`task_runs`）。
  4. 定义核心 Go `interface`（`AgentRepo`、`Storage`、`LLMProvider`、`A2AClient`）。
- **验收标准（DoD）**：前后端均能本地一键启动，健康检查接口返回 200，数据库自动完成迁移。

### Phase 1（MVP）：托管 Agent 管理 + 单聊流式对话
- **目标**：跑通“创建托管 Agent → 暴露标准 A2A 端点 → 左侧选择对话 → 右侧流式聊天”完整闭环。
- **关键任务**：
  1. 实现托管 Agent 的 CRUD 接口与前端管理表单。
  2. 实现托管 Agent 动态 A2A Server（`/a2a/agents/:id/.well-known/agent.json` 与 `message/stream`）。
  3. 实现单聊会话管理、多轮 `contextId` 持久化、流式转发与停止生成（`tasks/cancel`）。
  4. 完成左右分栏基础聊天 UI 与 Markdown 渲染。
- **验收标准（DoD）**：
  - 可在页面新建至少 2 个不同人设的托管 Agent，刷新后数据持久化。
  - 访问 `/a2a/agents/{id}/.well-known/agent.json` 可返回合法的 A2A Agent Card。
  - 左侧切换 Agent 聊天上下文互不干扰，回复实时流式输出且支持中途点击停止。

### Phase 2：多模态附件 + 短期/长期记忆引擎
- **目标**：支持上传图片/文档等多模态附件，并打通短期滚动摘要与长期记忆的自动提炼、召回与人工管理。
- **关键任务**：
  1. 实现附件上传、落盘/对象存储、预览与下载接口。
  2. 实现 A2A `FilePart` 组装、发送前 `inputModes` 校验及托管 Agent 多模态输入转换。
  3. 实现短期记忆滑动窗口与异步滚动摘要（`rolling_summary`）。
  4. 实现长期记忆异步提炼（去重/冲突更新）、混合检索召回注入，以及前端“记忆管理”面板（CRUD）。
  5. 客户端输入框支持点击/拖拽/粘贴上传、缩略图预览与气泡内图片灯箱。
- **验收标准（DoD）**：
  - 上传一张架构图或截图并提问，支持视觉的 Agent 能准确描述图片内容；向仅支持纯文本的 Agent 发图时有明确拦截提示。
  - 同一会话超过 30 轮对话后自动触发摘要压缩，早期关键约束依然被准确记住且不超上下文长度。
  - 在会话 A 告知偏好后，新建会话 B 提问时 Agent 能召回该长期记忆；在记忆管理面板修改或删除后即时生效。

### Phase 3：群聊引擎（广播模式 + `@` 点名模式）
- **目标**：实现多 Agent 群聊，支持并发接收消息、各自流式回复与共享群聊上下文。
- **关键任务**：
  1. 实现群聊创建、成员增删、群配置修改接口与前端建群弹窗。
  2. 实现群聊共享历史上下文构造器。
  3. 实现 `broadcast`（并发扇出）与 `mention`（`@` 点名）两种调度策略及单点失败隔离。
  4. 前端实现群聊多气泡并发流式渲染、输入 `@` 自动补全、一键取消全员生成。
- **验收标准（DoD）**：
  - 拉 3 个不同角色 Agent 进群，发送一条消息后 3 个气泡同时开始流式输出，互不串字。
  - 其中 1 个 Agent 故意配置错误模型导致失败时，其余 2 个 Agent 仍正常完成回复。
  - 第二轮提问“你同意刚才架构师的观点吗”，其他 Agent 能准确引用上一轮架构师的发言。

### Phase 4：远程 A2A Agent 接入 + 高级群聊 + 协议完善
- **目标**：释放 A2A 跨系统互联能力，完善高级协作模式与稳定性。
- **关键任务**：
  1. 实现远程 Agent 探测（拉取远程 Agent Card）、鉴权凭证加密存储与 Card 刷新。
  2. 支持本地托管 Agent 与外部远程 Agent（如 Python 编写的 A2A Server）混编在同一群聊中协作。
  3. 实现 `moderator`（主持人自动分诊）与 `round_robin`（轮流辩论 + 最大轮次防死循环）。
  4. 完善 `input-required` 多轮补充交互 UI 与基础可观测性（任务耗时、状态追踪）。
- **验收标准（DoD）**：
  - 成功接入至少 1 个独立进程（或不同语言）运行的外部 A2A Server，并能与托管 Agent 同群对话。
  - 主持人模式能自动挑选最相关的 1~2 位专家回答；轮流模式达到最大轮次后自动停止并汇总。

---

## 10. 安全与稳定性考量

1. **SSRF 防护**：添加远程 A2A Agent URL 时，校验协议（仅允许 `http/https`），生产环境需支持配置内网 IP 黑/白名单。
2. **敏感信息保护**：远程 Agent 的 API Key/Token 以及托管 Agent 的模型密钥在数据库中加密存储，接口返回时一律脱敏。
3. **附件安全**：限制单文件大小上限（默认 20MB）与允许的 MIME 白名单，下载接口设置 `Content-Disposition` 防止 XSS。
4. **并发与资源防泄漏**：所有流式连接监听客户端断开信号（`r.Context().Done()`），及时释放 goroutine 与下游 A2A 任务。
