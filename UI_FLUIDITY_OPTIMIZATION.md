# A2A Agents 智囊团 — 前端流畅度与微交互 UI 优化设计文档

> **文档状态**：设计提案（Ready for Review & Implementation）  
> **适用范围**：macOS 原生 SwiftUI 客户端（`macos-app/Sources/ThinkTankApp`，Target: macOS 14+ / Swift 6.0）  
> **关联基线**：[`docs/DESIGN.md`](DESIGN.md)  
> **核心目标**：建立系统化的桌面端微交互、动效曲线、全控件响应反馈与异步加载可视化规范，消除“界面生硬、点击/悬浮无感、历史消息加载缺乏流畅过渡”等体验短板。

---

## 1. 背景与优化目标

当前 macOS 客户端已完成多 Agent 单聊/群聊、流式渲染、历史分页缓存（L1/L2）、QA 治理、本机 Harness 审批与实时耗时统计等重度功能，底层架构也已具备 `MessageBubbleView.equatable()`、`MessageRenderCache` 与 `ChatScrollObserver` 等性能基础。

但在**微观交互质感与视觉连续性**层面，目前仍偏“功能可用但反馈静默”：大量可点击元素悬浮无高亮、按下无回弹、异步加载缺少清晰转动反馈与过渡动画。作为高频使用的桌面协作工作台（Operate Mode），本方案遵循以下 **5 条设计原则**：

| 原则 | 核心要求 | 反模式（禁止） |
| :--- | :--- | :--- |
| **1. 全控件响应（Every Target Responds）** | 界面内所有可交互元素均完整实现 **默认 / 悬浮 / 按压 / 焦点 / 加载 / 禁用** 6 种状态，且具备清晰的指针形态反馈 | `.plain` / `.borderless` 裸按钮悬浮静止、按下无缩放或底色变化 |
| **2. 零布局抖动（Zero Layout Shift）** | 悬浮、按压、图标替换、按钮进入加载态时，外层占位尺寸严格稳定，绝不挤压邻近元素或导致指针边缘反复触发 Hover 闪烁 | 悬浮直接平移命中框导致边缘抖动；“发送”切“发送中…”导致输入框宽度跳动 |
| **3. 可见且防闪烁的加载（Anti-Flicker Loading）** | 历史分页、会话冷加载、跨窗口定位、图片解码均提供语义清晰的转动图标或骨架屏，并引入**延迟显现**与**最小驻留时长** | 本地 SQLite 20ms 返回导致加载图标一帧闪屏；或空白页中间孤零零挂一个系统菊花 |
| **4. 克制的原生动效（Purposeful Native Motion）** | 依托 macOS 14+ 原生 `Spring`、`.symbolEffect`、`.contentTransition(.numericText())`，常规反馈控制在 `100–240ms`，**退出快于进入** | 炫技式弹跳、长耗时入场编排、在流式文本高频刷新上叠加隐式重排动画 |
| **5. 无障碍与帧率守卫（A11y & 120Hz Budget）** | 全面适配系统“减弱动态效果”（`accessibilityReduceMotion`），保持 60/120Hz ProMotion 流畅度与 `Equatable` 渲染短路 | 忽略减弱动态效果；鼠标悬浮触发整页历史气泡重绘；光标栈泄漏 |

---

## 2. 现有前端代码全面审计

对 `macos-app/Sources/ThinkTankApp/` 全部 **17 个 SwiftUI 视图文件** 进行静态扫描与交互路径审查，量化现状如下：

### 2.1 量化诊断指标

| 审计维度 | 当前代码统计 | 体验影响诊断 |
| :--- | :---: | :--- |
| 视图层 `Button` 总数 | **220 处** | 覆盖侧边栏、顶栏、消息区、输入栏、耗时条及 10+ 弹窗 |
| 自定义 `ButtonStyle` 实现 | **0 个** | 缺乏统一的悬浮高亮、按压缩放与加载锁定规范 |
| `.buttonStyle(.plain)` / `.borderless` | **43 处 / 7 处** | macOS 下默认 **无 Hover 底色、无 Pressed 反馈、无手型光标**，交互感接近“静态文字” |
| `.onHover` 交互监听 | **仅 1 处** | 仅 `ChatView.swift:2459` 用于显隐气泡操作栏，栏内按钮本身仍无悬浮态 |
| `NSCursor` 光标反馈 | **0 处** | 悬浮在自定义胶囊、卡片、头像、关闭图标、搜索条目上指针始终为默认箭头 |
| `.symbolEffect` / `.contentTransition` | **0 处 / 0 处** | 未利用 macOS 14+ 原生 GPU 图标替换/弹跳及数字平滑滚动能力 |
| `accessibilityReduceMotion` 适配 | **0 处** | 现有 25 处动画/过渡均未响应系统减弱动态效果偏好 |
| `ProgressView` 使用 | **45 处** | 全部为系统灰色小菊花，在彩色胶囊/毛玻璃气泡上辨识度偏弱，且缺乏最小展示时长与进出过渡 |

### 2.2 高频体验痛点热力分布

| 区域 | 对应源码位置 | 具体问题表现 |
| :--- | :--- | :--- |
| **历史消息分页加载区** | `ChatView.swift:1066-1135`<br>`ThinkTankViewModel.swift:1057-1188` | 1. 顶部 `historyLoadTopBar` 按钮为 `.plain`，无 Hover/Press 反馈；<br>2. 加载中仅硬切为 12pt 系统小菊花，本地快速返回时容易一闪而过或无感；<br>3. `historyPrependNonce` 依赖 `scrollTo(anchorID)` + `35ms` 延时，长图/代码块下偶发视野微跳；<br>4. 加载失败时错误提示只出现在底部输入栏上方，用户视线在顶部看不到，也无就地“重试”按钮。 |
| **会话冷切换 & 静默同步** | `ThinkTankApp.swift:591-599`<br>`ChatView.swift:771-779`<br>`ThinkTankViewModel.swift:680-780` | 1. 冷启动/未命中缓存时展示大面积空白 + 居中单个菊花，观感割裂；<br>2. 命中 L1/L2 缓存后后台执行 `scheduleSilentRevalidation` 时完全无可见同步指示器。 |
| **消息气泡与操作栏** | `ChatView.swift:2375-2615`<br>`MarkdownMessageView.swift:466-475`<br>`HarnessViews.swift:275-286`<br>`QAGovernanceCardsView.swift:145-160` | 1. 气泡操作栏内 `复制 / 新建分支 / 回复 / 收起` 悬浮/点击零反馈；<br>2. Agent 头像、折叠卡片、压缩摘要开关、代码块“复制代码”、工具/证据展开按钮均为裸 `.plain`；<br>3. 展开/收起图标直接硬切 `chevron.up`/`down`，缺少连贯旋转；<br>4. “回到底部”悬浮胶囊无悬浮抬升与按压回弹。 |
| **输入栏与底部状态胶囊** | `ChatView.swift:1475-1900` | 1. `操作空间`、`Finder 打开`、`清除目录`、`Token 胶囊`、`上下文强度胶囊`、`曲别针`、`附件删除 ×` 全部无 Hover/Press 反馈；<br>2. 发送 ↔ 停止按钮硬切，无图标平滑替换；<br>3. 附件芯片增删、引用回复条进出缺少过渡动画。 |
| **顶栏、搜索与实时耗时条** | `ChatView.swift:136, 412-436`<br>`MessageSearchViews.swift:55-157, 279-290`<br>`ConversationAgentTimingBar.swift:175-256` | 1. `InChatSearchBar` 展开/收起无滑入过渡，直接把消息列表硬推下去；<br>2. 会话内搜索中仅显示静态文本 `"搜索中…"`，无转动加载图标；<br>3. 耗时条内 `AgentTimingChipView` 可点击跳转，但悬浮无反馈，且计时数字无平滑滚动；<br>4. 全局搜索结果行（`GlobalSearchHitRow`）悬浮无高亮。 |
| **侧边栏、菜单栏与弹窗** | `ThinkTankApp.swift:753-795`<br>`MenuBarTaskPopoverView.swift:153-288`<br>`ChatBackgroundView.swift:133-196`<br>`AttachmentImageService.swift:136-153` | 1. 侧边栏底部“今日 Token”卡片、MenuBar 任务卡片、背景色块卡片均为静态 `.plain`；<br>2. 聊天图片附件加载时仅展示静态 `photo` 图标，无加载转圈与淡入效果；<br>3. 多个设置/表单页的异步操作按钮手写 `if isLoading { ProgressView() }`，宽度不锁定导致布局跳动。 |

---

## 3. 统一动效与交互 Token 体系

建议在 `macos-app/Sources/ThinkTankApp/Views/Components/` 新增 **`InteractionSystem.swift`**，并在 `Theme.swift` 中补齐统一的动效与交互视觉 Token，杜绝各视图各自硬编码 `0.14 / 0.15 / 0.16 / 0.22` 等散落时长。

### 3.1 动效时长与曲线规范（`AppTheme.Motion`）

| Token 名称 | 时长 & 曲线 | 适用场景 | Reduce Motion 降级策略 |
| :--- | :--- | :--- | :--- |
| `hover` | `0.12s easeOut` | 按钮/胶囊/卡片悬浮背景与描边切换 | 保留（纯色彩/透明度变化） |
| `press` | `0.09s easeOut`（按下）<br>`snappy(duration: 0.18, extraBounce: 0)`（释放） | 按钮按压反馈与松手回弹 | 移除 `scaleEffect`，保留背景加深与透明度变化 |
| `state` | `smooth(duration: 0.18)` | 图标替换、折叠箭头旋转、摘要/工具卡片展开、复制成功态 | 保留透明度/颜色切换，时长缩短为 `0.12s linear` |
| `overlayIn` | `spring(response: 0.24, dampingFraction: 0.88)` | 搜索栏滑入、待审批 Dock 弹入、回到底部胶囊出现、Toast 展示 | 降级为纯 `.opacity`（`0.14s easeOut`） |
| `overlayOut` | `0.15s easeIn` | 浮层/横幅退出（遵循**退出快于进入**原则） | 降级为纯 `.opacity`（`0.10s easeIn`） |
| `surfaceCrossfade` | `0.24s easeInOut` | 聊天背景预设切换、图片加载完成淡入、骨架屏切真实消息 | 缩短为 `0.15s easeOut` |
| `spinnerRotation` | `0.85s linear.repeatForever(autoreverses: false)` | 自定义转动加载图标连续旋转 | 切换为 `1.2s easeInOut` 低频温和呼吸脉冲 |

### 3.2 触感缩放与表面反馈分层（`AppTheme.Interaction`）

为了在 macOS 浅色模式、深色模式以及自定义图片背景（毛玻璃）下都保持清晰而克制的响应感，统一定义以下视觉层级：

```swift
enum AppThemeInteractionTokens {
    // 按压缩放梯度（视觉层缩放，外层命中框不变）
    static let iconPressScale: CGFloat = 0.93       // 20-28pt 图标按钮 / 关闭按钮
    static let pillPressScale: CGFloat = 0.965      // 状态胶囊 / 工具栏小按钮 / @点名芯片
    static let buttonPressScale: CGFloat = 0.975    // 标准主次按钮（发送、批准、保存）
    static let cardPressScale: CGFloat = 0.985      // 较大卡片（折叠消息、搜索结果行、Token 尾栏）

    // 悬浮表面增量（自适应 Light / Dark）
    static let neutralHoverFill = Color.primary.opacity(0.065)
    static let neutralPressedFill = Color.primary.opacity(0.115)
    static let neutralHoverBorder = Color.primary.opacity(0.18)

    // 最小可点击热区（防止小图标难以瞄准）
    static let minIconHitTarget: CGFloat = 24
}
```

### 3.3 安全的手型光标修饰符（`InteractiveCursorModifier`）

macOS 桌面应用中，用户对“能否点击”的第一直觉来自指针变化。直接使用 `NSCursor.pointingHand.push()` 存在一个经典隐患：**如果视图在 Hover 状态中被销毁（如点击删除附件芯片、关闭提示条、切换会话），SwiftUI 不会回调 `.onHover(false)`，会导致光标栈永久卡在手型！**

因此必须统一通过安全修饰符管理：

```swift
private struct InteractiveCursorModifier: ViewModifier {
    let enabled: Bool
    @State private var isPushed = false

    func body(content: Content) -> some View {
        content
            .onHover { hovering in
                updateCursor(shouldPush: enabled && hovering)
            }
            .onChange(of: enabled) { _, newEnabled in
                if !newEnabled { updateCursor(shouldPush: false) }
            }
            .onDisappear {
                updateCursor(shouldPush: false)
            }
    }

    private func updateCursor(shouldPush: Bool) {
        guard shouldPush != isPushed else { return }
        if shouldPush {
            NSCursor.pointingHand.push()
            isPushed = true
        } else {
            NSCursor.pop()
            isPushed = false
        }
    }
}

extension View {
    func interactiveCursor(_ enabled: Bool = true) -> some View {
        modifier(InteractiveCursorModifier(enabled: enabled))
    }
}
```

---

## 4. 全场景响应式按键与控件组件库设计

用 **6 套标准化交互组件** 统一收敛全项目 220 处按钮，确保“悬浮即有响应、单击即有手感、等待即有指示”。

### 4.1 交互状态矩阵总览

| 组件样式 | Default（默认） | Hover（悬浮） | Pressed（按压） | Loading（加载） | Disabled（禁用） |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`InteractiveGhostButtonStyle`** | 透明背景 + 次要文字/图标 | 圆角浅底（`neutralHoverFill`）+ 前景提亮至 `.primary` + 手型光标 | 底色加深至 `neutralPressedFill` + `scale(0.95)` | 图标位原地替换为 `RotatingArcSpinner`（宽度锁定） | `opacity(0.42)` + 默认光标 |
| **`InteractiveIconCircleButtonStyle`** | 透明圆形热区（≥ `24×24pt`） | 柔和圆形底色（危险操作淡红，常规淡灰）+ 前景提亮 + 手型光标 | 底色加深 + `scale(0.93)` | 居中 `RotatingArcSpinner(size: 12)` | `opacity(0.38)` |
| **`InteractivePillButtonStyle`** | 浅底 + `0.75pt` 细描边 | 底色提亮 + 描边升至 `tint.opacity(0.42)` + 手型光标（浮层胶囊附带阴影微增） | 底色再增 + `scale(0.965)` | 保留胶囊最小宽度，前导图标平滑过渡为 `RotatingArcSpinner` | `opacity(0.45)` + 去描边高亮 |
| **`InteractiveActionButtonStyle`** | 主色填充 / 描边次按钮 / 危险红色 | 亮度微增（叠加 `white.opacity(0.08)` 或 `tint.opacity(0.10)`）+ 轻微描边高光 + 手型光标 | 压暗微沉（`black.opacity(0.08)`）+ `scale(0.975)` | **隐身占位原文 + 居中 `RotatingArcSpinner` + 状态文案**，绝不抖动宽度 | `opacity(0.48)` + 禁用手型 |
| **`InteractiveCardButtonStyle`** | 卡片底色 + `0.75pt` 细边框 | 底色提亮 + 边框高亮（`accent.opacity(0.35)`）+ 尾部指示图标轻移 `2pt` + 手型光标 | `scale(0.985)` + 轻度压暗 | 卡片右上角显示迷你 `RotatingArcSpinner` | `opacity(0.5)` |
| **`InteractiveAvatarButtonStyle`** | 圆形主题淡底 + SF Symbol | 外圈浮现 `1.5pt` `agentTint.opacity(0.45)` 光环 + 内部符号 `scale(1.06)` + 手型光标 | 整体 `scale(0.93)` | — | — |

### 4.2 核心 `ButtonStyle` 参考实现（SwiftUI macOS 14+）

以最高频的 `InteractiveGhostButtonStyle` 和 `InteractivePillButtonStyle` 为例（所有样式统一注入 `@Environment(\.isEnabled)` 与 `@Environment(\.accessibilityReduceMotion)`）：

```swift
struct InteractiveGhostButtonStyle: ButtonStyle {
    var tint: Color = .primary
    var cornerRadius: CGFloat = AppTheme.Radius.sm
    var horizontalPadding: CGFloat = 6
    var verticalPadding: CGFloat = 3
    var isDestructive: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            tint: isDestructive ? .red : tint,
            cornerRadius: cornerRadius,
            horizontalPadding: horizontalPadding,
            verticalPadding: verticalPadding
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color
        let cornerRadius: CGFloat
        let horizontalPadding: CGFloat
        let verticalPadding: CGFloat

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @State private var isHovered = false

        var body: some View {
            configuration.label
                .foregroundStyle(foregroundColor)
                .padding(.horizontal, horizontalPadding)
                .padding(.vertical, verticalPadding)
                .background(
                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                        .fill(backgroundColor)
                )
                .scaleEffect((configuration.isPressed && !reduceMotion) ? 0.96 : 1.0)
                .opacity(isEnabled ? 1.0 : 0.42)
                .contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
                .onHover { hovering in
                    isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(.easeOut(duration: 0.12), value: isHovered)
                .animation(
                    reduceMotion ? .easeOut(duration: 0.08) : .snappy(duration: 0.16, extraBounce: 0),
                    value: configuration.isPressed
                )
        }

        private var foregroundColor: Color {
            if !isEnabled { return .secondary }
            if configuration.isPressed || isHovered {
                return tint == .primary ? .primary : tint
            }
            return .secondary
        }

        private var backgroundColor: Color {
            guard isEnabled else { return .clear }
            if configuration.isPressed {
                return tint == .primary ? Color.primary.opacity(0.115) : tint.opacity(0.18)
            }
            if isHovered {
                return tint == .primary ? Color.primary.opacity(0.065) : tint.opacity(0.11)
            }
            return .clear
        }
    }
}
```

### 4.3 高阶异步按钮容器（`AsyncActionButton`）

解决 `SettingsView`、`AgentFormView`、`MemoryManagerView`、`QASuiteView`、`ScheduledAgentsView`、`HarnessViews` 中多处按钮在点击异步操作时**宽度突变、无状态过渡、缺少完成反馈**的问题：

```swift
struct AsyncActionButton<LabelContent: View>: View {
    let isLoading: Bool
    var loadingTitle: String? = nil
    var succeeded: Bool = false
    var succeededTitle: String? = nil
    var spinnerTint: Color = .primary
    let action: () -> Void
    @ViewBuilder let label: () -> LabelContent

    var body: some View {
        Button(action: action) {
            ZStack {
                // 始终保留原始 Label 占位，彻底消除切换 Loading 时的水平抖动
                label()
                    .opacity(isLoading || succeeded ? 0 : 1)

                if isLoading {
                    HStack(spacing: 5) {
                        RotatingArcSpinner(size: 12, lineWidth: 1.8, tint: spinnerTint)
                        if let loadingTitle {
                            Text(loadingTitle)
                                .lineLimit(1)
                        }
                    }
                    .transition(.opacity.combined(with: .scale(scale: 0.9)))
                } else if succeeded {
                    HStack(spacing: 4) {
                        Image(systemName: "checkmark")
                            .font(.caption.weight(.bold))
                        if let succeededTitle {
                            Text(succeededTitle)
                                .lineLimit(1)
                        }
                    }
                    .transition(.opacity.combined(with: .scale(scale: 0.9)))
                }
            }
            .animation(.smooth(duration: 0.16), value: isLoading)
            .animation(.smooth(duration: 0.16), value: succeeded)
        }
        .disabled(isLoading)
    }
}
```

### 4.4 全项目按键改造映射清单

| 源码文件 | 现有按钮 / 控件 | 改造目标样式 | 新增专属微反馈 |
| :--- | :--- | :--- | :--- |
| `ChatView.swift` | 气泡操作栏（`复制 / 转私聊 / 回复 / 收起`） | `InteractiveGhostButtonStyle` | 复制图标使用 `.contentTransition(.symbolEffect(.replace))` + `.symbolEffect(.bounce, value: isCopied)` |
| `ChatView.swift` | 消息气泡 Agent 头像、单聊顶栏 Agent 入口 | `InteractiveAvatarButtonStyle` / `InteractiveGhostButtonStyle` | 悬浮外环高亮 + 图标轻度放大 `1.06×` |
| `ChatView.swift` | 历史加载顶栏按钮、回到底部悬浮胶囊、摘要开关胶囊、操作空间/Token/上下文胶囊 | `InteractivePillButtonStyle` | 悬浮描边高亮 + 按压缩放；浮层胶囊悬浮阴影加深 |
| `ChatView.swift` | 曲别针附件、移除附件 `×`、取消引用 `×`、Finder 打开、清除目录、横幅关闭 `×` | `InteractiveIconCircleButtonStyle` | 统一 ≥ `24×24pt` 圆形命中热区，删除类悬浮泛淡红 |
| `ChatView.swift` | 发送按钮 ↔ 停止生成按钮、群聊 `@点名` 芯片 | `InteractiveActionButtonStyle` / `InteractivePillButtonStyle` | 发送/停止平滑颜色与图标切换；`@点名` 点击触发微回弹 |
| `ChatView.swift` | 收起的消息卡片（`collapsedMessageCard`） | `InteractiveCardButtonStyle` | 悬浮边框高亮 + 右侧“展开”文案与箭头提亮 |
| `ConversationAgentTimingBar.swift` | 各 Agent 实时耗时芯片（`AgentTimingChipView`） | `InteractivePillButtonStyle` | 有目标消息时可悬浮高亮+手型光标；无目标消息时静默不可点 |
| `MarkdownMessageView.swift` | 代码块“复制代码”按钮 | `InteractiveGhostButtonStyle` | 悬浮高亮 + `doc.on.doc` ↔ 绿色 `checkmark` 图标替换动效 |
| `HarnessViews.swift` / `QAGovernanceCardsView.swift` | 工具卡片展开箭头、待批查看参数、QA Finding 证据展开、批准/自动允许/拒绝按钮 | `InteractiveGhostButtonStyle` + `AsyncActionButton` | 箭头使用 `rotationEffect(.degrees(isExpanded ? 180 : 0))` 连续旋转；审批中按钮锁定宽度显示转动图标 |
| `MessageSearchViews.swift` | 会话内搜索清空/关闭/全局搜索按钮、全局搜索结果行（`GlobalSearchHitRow`） | `InteractiveIconCircleButtonStyle` + `InteractiveCardButtonStyle` | 搜索结果行悬浮浅蓝/中性高亮 + 右侧浮现 `return` 跳转提示符 |
| `ThinkTankApp.swift` | 侧边栏底部“今日 Token”卡片、欢迎页 CTA、失败重试按钮 | `InteractiveCardButtonStyle` + `InteractiveActionButtonStyle` | Token 卡片悬浮时“查看详情”提亮为强调色并轻移 `2pt` |
| `MenuBarTaskPopoverView.swift` | 进行中任务卡片、最近完成记录卡片、音效开关与试听按钮 | `InteractiveCardButtonStyle` + `InteractiveIconCircleButtonStyle` | 静音/开音图标 `.symbolEffect(.replace)`；卡片悬浮高亮提示点击可直达对话 |
| `ChatBackgroundView.swift` | 聊天背景色块卡片（`ChatBackgroundSwatchView`） | `InteractiveCardButtonStyle` | 悬浮边框渐显 + 轻柔放大预览；选中勾选图标弹入 |
| `Theme.swift` | `InlineErrorBanner` 关闭按钮、`GlobalToastOverlay` 关闭/撤销按钮 | `InteractiveIconCircleButtonStyle` + `InteractivePillButtonStyle` | 关闭按钮补齐圆形 Hover 反馈 |
| `SettingsView.swift` / `AgentFormView.swift` / `MemoryManagerView.swift` / `QASuiteView.swift` / `ScheduledAgentsView.swift` / `TokenUsageView.swift` | 保存、探测连接、测试连通性、压缩/清理缓存、刷新、删除图标、头像选择网格 | `AsyncActionButton` + `InteractiveCardButtonStyle` + `InteractiveIconCircleButtonStyle` | 所有网络/磁盘异步操作按钮统一宽度锁定 + 转动加载图标 + 简要成功对勾态 |

---

## 5. 历史消息加载与全链路异步加载可视化设计

针对用户核心痛点——**“加载历史消息有转动加载图标等”**，不能只替换一个图标，而需要从 **组件外观、防闪烁时序、滚动锚定精度、错误就地恢复、多场景一致语义** 五个维度做系统升级。

### 5.1 自定义转动加载与骨架组件体系

macOS 原生 `ProgressView().controlSize(.mini)` 是 12 辐灰色固定样式，在半透明胶囊、彩色主题和毛玻璃聊天背景上辨识度偏低，且视觉偏陈旧。建议在 `InteractionSystem.swift` 中沉淀 3 个轻量级 GPU 合成组件：

#### 1) `RotatingArcSpinner`（核心转动加载图标）
- **视觉构造**：底层 `Circle().stroke(tint.opacity(0.16), lineWidth:)` 形成完整柔和轨道 + 顶层 `Circle().trim(from: 0.08, to: 0.82)` 搭配 `AngularGradient`（从透明渐变到 `tint`）与 `StrokeStyle(lineCap: .round)`，营造出类似 Apple / Linear / Raycast 的丝滑拖尾光环旋转效果。
- **性能**：使用单一 `.rotationEffect(.degrees(isSpinning ? 360 : 0))` + `.animation(.linear(duration: 0.85).repeatForever(autoreverses: false), value: isSpinning)`，完全运行在 Core Animation 渲染服务层，**零 SwiftUI Body 重建开销**，120Hz ProMotion 满帧顺滑。
- **尺寸规格**：
  - `xs (11pt, stroke 1.5pt)`：侧边栏活跃态、顶栏静默同步指示器、会话内搜索框。
  - `sm (14pt, stroke 1.8pt)`：历史消息顶部/底部加载胶囊、异步按钮内联、回到底部胶囊。
  - `md (18pt, stroke 2.2pt)`：附件图片占位加载、搜索定位浮层胶囊。
  - `lg (24pt, stroke 2.5pt)`：独立面板/空态加载。
- **无障碍降级**：当 `@Environment(\.accessibilityReduceMotion)` 为 `true` 时，停止连续旋转，改为 `opacity(0.35 ↔ 1.0)` 的 `1.1s` 温和呼吸光环。

```swift
struct RotatingArcSpinner: View {
    var size: CGFloat = 14
    var lineWidth: CGFloat = 1.8
    var tint: Color = .accentColor

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isSpinning = false
    @State private var isPulsing = false

    var body: some View {
        ZStack {
            Circle()
                .stroke(tint.opacity(0.16), lineWidth: lineWidth)

            if reduceMotion {
                Circle()
                    .trim(from: 0.0, to: 0.72)
                    .stroke(tint, style: StrokeStyle(lineWidth: lineWidth, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                    .opacity(isPulsing ? 1.0 : 0.35)
            } else {
                Circle()
                    .trim(from: 0.08, to: 0.86)
                    .stroke(
                        AngularGradient(
                            gradient: Gradient(colors: [tint.opacity(0.05), tint]),
                            center: .center,
                            startAngle: .degrees(28),
                            endAngle: .degrees(310)
                        ),
                        style: StrokeStyle(lineWidth: lineWidth, lineCap: .round)
                    )
                    .rotationEffect(.degrees(isSpinning ? 360 : 0))
            }
        }
        .frame(width: size, height: size)
        .onAppear {
            if reduceMotion {
                withAnimation(.easeInOut(duration: 1.1).repeatForever(autoreverses: true)) {
                    isPulsing = true
                }
            } else {
                withAnimation(.linear(duration: 0.85).repeatForever(autoreverses: false)) {
                    isSpinning = true
                }
            }
        }
        .onDisappear {
            isSpinning = false
            isPulsing = false
        }
        .accessibilityHidden(true)
    }
}
```

#### 2) `PulsingTypingIndicator`（Agent 思考中/排队中）
- 三枚 `5pt` 圆点以 `0.15s` 相位错开进行轻微透明度与垂直微浮（`0 ↔ -2pt`），替代气泡里生硬的灰色菊花 + “思考中…”，让“历史加载（转动环）”与“AI 生成（呼吸/脉动点）”在视觉语义上彻底区分。

#### 3) `ChatHistorySkeletonView`（会话冷加载骨架屏）
- 适用于 `isLoadingConversation && vm.messages.isEmpty`（未命中本地缓存的首次打开）。
- 渲染 4 组左右交替的模拟消息骨架（左侧带 `28pt` 圆形头像占位 + 2~3 行圆角条，右侧用户短气泡占位），叠加一道柔和斜向光泽扫过（`1.4s` 循环，Reduce Motion 下改为静态柔灰）；顶部配一枚紧凑的 `RotatingArcSpinner(size: 13)` + `"正在加载历史对话…"` 胶囊。

---

### 5.2 历史消息加载 5 大核心场景交互流

#### 场景 A：上滑 / 点击加载更早历史消息（`historyLoadTopBar`）

当前状态切换过硬且容易闪屏，重新设计为完整的 **5 态有限状态机**：

```mermaid
stateDiagram-v2
    [*] --> Idle: "hasMoreOlderMessages == true"
    Idle --> Loading: "滚动距顶 <= 220pt 或 点击胶囊"
    Loading --> LoadedBrief: "返回旧消息且满足 >= 260ms 最小驻留"
    Loading --> AllLoaded: "hasMoreBefore == false"
    Loading --> Failed: "请求异常"
    LoadedBrief --> Idle: "展示 1.1s '已加载 N 条' 后淡回"
    Failed --> Loading: "点击就地 '重试' 按钮"
    AllLoaded --> [*]
```

关键工程设计细节：

1. **固定槽位防垂直跳动**：顶部栏外层固定最小高度 `34pt`，内部用 `ZStack` + `.transition(.opacity.combined(with: .scale(scale: 0.96)))` 平滑切换以下状态：
   - **可加载态（Idle）**：`InteractivePillButtonStyle` 胶囊，含 `clock.arrow.circlepath` 图标 + `"加载更早历史（已显示 50 / 186 条）"`；悬浮时描边与背景提亮，提示可点击或继续上滑。
   - **加载中（Loading）**：胶囊边缘微亮（`accentColor.opacity(0.32)`），左侧为连续顺滑旋转的 **`RotatingArcSpinner(size: 13, tint: .accentColor)`** + `"正在加载更早历史消息…"`。
   - **刚加载完成微确认（LoadedBrief）**：短暂显示绿色对勾 `checkmark.circle.fill` + `"已加载 30 条更早消息"` 持续 `1.0s`，随后平滑切回 Idle 或 AllLoaded（如果已到顶）。
   - **加载失败（Failed）**：顶部就地显示淡红胶囊（`exclamationmark.triangle.fill` + `"加载失败"` + 内嵌“重试”微按钮），不再只把错误丢到屏幕最底部的输入栏上方。
   - **已达顶部（AllLoaded）**：柔和细分割线 + `"已显示全部 186 条历史对话"`。
2. **防 1 帧闪烁（Minimum Dwell Time Gate）**：
   - 本地 Go Sidecar + SQLite 响应通常只需 `5–25ms`，若直接 `isLoadingOlderMessages = true` → `false`，转动图标只会闪烁 1 帧，肉眼反而觉得“卡顿/闪屏”。
   - 在 `ThinkTankViewModel.loadOlderMessages()` 中使用 `ContinuousClock.now` 记录开始时刻，数据返回后计算已耗时 `elapsed`，若不足 **`260ms`** 则异步等待补足剩余时间再插入消息并关闭 `isLoadingOlderMessages`（若用户期间切换会话，`Task.isCancelled` 立即中止，绝不阻塞切会话）。
3. **像素级零跳动滚动锚定（升级 `ChatScrollController`）**：
   - 当前 `ChatView.swift:953-965` 依赖 `proxy.scrollTo(anchorID, anchor: .top)` + `35ms` 延时，顶部消息高度异步变化时容易跳动。
   - 升级方案：在插入旧消息前通过 `ChatScrollController` 记录 `savedDistanceFromBottom = controller.currentDistanceFromBottom()`（因为向下看，旧消息插在顶部时，**当前可视内容到底部的像素距离是恒定不变的**！）；数据插入 `messages.insert(contentsOf: freshOlder, at: 0)` 后，在布局提交帧立即调用 `controller.restoreDistanceFromBottom(savedDistanceFromBottom)`，再辅以一次 `await Task.yield()` 校准，实现微信/Slack 桌面端级别的“无感静默上插”。

#### 场景 B：搜索窗口向下加载后续消息（`historyLoadBottomBar`）

- 当用户通过搜索定位进入历史深处窗口（`hasMoreNewerMessages == true`）时，底部加载栏对称升级为：
  - 加载中：胶囊容器 + `RotatingArcSpinner(size: 13)` + `"正在加载后续消息…"`（同样遵守 `260ms` 最小驻留）。
  - 待触发：`InteractivePillButtonStyle` 的“加载后续消息”与主色“回到最新对话”胶囊按钮。
  - 失败态：就地红色重试胶囊。

#### 场景 C：会话冷加载 vs 缓存命中静默同步（`applySelection` & `scheduleSilentRevalidation`）

```mermaid
flowchart LR
    Click["点击侧边栏会话"] --> CacheCheck{"命中 L1/L2 缓存?"}
    CacheCheck -->|"命中 (<2ms)"| InstantShow["0ms 渲染缓存历史"]
    InstantShow --> Reval["后台 scheduleSilentRevalidation"]
    Reval -->|"耗时 <= 250ms"| DoneQuiet["静默合并完成，零打扰"]
    Reval -->|"耗时 > 250ms"| MiniBadge["顶栏/顶部轻显迷你转动胶囊: 同步最新消息…"]
    MiniBadge --> DoneFade["合并完成后平滑淡出"]

    CacheCheck -->|"未命中 (冷加载)"| DelayGate{"耗时 > 120ms?"}
    DelayGate -->|"<= 120ms 完成"| FadeIn["消息列表直接平滑淡入 (0.16s)"]
    DelayGate -->|"> 120ms"| Skeleton["展示 ChatHistorySkeletonView + 顶部转动加载提示"]
    Skeleton --> Crossfade["数据到达后交叉淡入真实消息"]
```

- 在 `ThinkTankViewModel` 新增 `@Published var isRevalidatingConversation: Bool = false`（通过 `250ms` 延迟显现门控触发），避免快请求闪图标、慢请求无反馈。
- 冷加载通过 `120ms` 延迟显现门控决定是否显示 `ChatHistorySkeletonView`，避免秒开对话时骨架屏闪一下。

#### 场景 D：搜索查询与跨分页历史消息定位（`InChatSearchBar` & `GlobalMessageSearchSheet`）

1. **会话内搜索栏（`InChatSearchBar`）**：
   - 将 `MessageSearchViews.swift:58` 的纯文本 `"搜索中…"` 升级为在输入框右侧渲染 `RotatingArcSpinner(size: 12, tint: .secondary)`，匹配计数（如 `3 / 12`）启用 `.contentTransition(.numericText())`。
2. **跨分页历史跳转定位（`locateMessageInCurrentConversation` / `jumpToSearchHit`）**：
   - 在 `ThinkTankViewModel` 新增 `@Published var isLocatingHistoryMessage: Bool = false`。
   - 当目标消息不在当前内存分页窗口，需要调用 `aroundMessageID` 拉取历史片段时，在消息区顶部居中浮现毛玻璃定位胶囊：`RotatingArcSpinner(size: 13)` + `"正在加载并定位历史消息…"`。
   - 滚动到达目标消息后，对目标气泡触发 **1.4s 柔和脉冲描边高亮（accent 边框亮度呼吸 2 次后淡出）**，让用户一眼锁定命中条目。

#### 场景 E：多模态图片附件解码与上传（`AttachmentImageView`）

- 修改 `AttachmentImageService.swift:127-167`：
  - 未命中内存缓存且异步解码中：展示固定尺寸圆角占位框（`AppTheme.subtleFill`）+ 居中 `RotatingArcSpinner(size: 16, tint: .secondary)`；若加载失败则切换为静态降级图标 + `"图片加载失败"`。
  - 解码完成赋值 `loadState.image` 时用 `withAnimation(.easeOut(duration: 0.18))` 平滑淡入，消除图片突兀闪现。
- 输入框附件上传中芯片（`ChatView.swift:1455`）：将 `ProgressView().controlSize(.mini)` 替换为 `RotatingArcSpinner(size: 12, tint: .accentColor)`，附件芯片增删绑定 `.transition(.scale(scale: 0.88).combined(with: .opacity))`。

---

## 6. 高频界面微交互与转场细节打磨

### 6.1 消息气泡与折叠/展开连贯性

| 交互场景 | 当前表现 | 优化方案 |
| :--- | :--- | :--- |
| **气泡悬浮操作栏** | 栏整体淡入，但 4 个子按钮悬浮/点击无任何变化 | 子按钮全部采用 `InteractiveGhostButtonStyle`；操作栏本身保留预留占位槽，杜绝上下晃动 |
| **消息/代码/摘要复制** | 文案切为“已复制”，图标硬切为 `checkmark` | 图标增加 `.contentTransition(.symbolEffect(.replace))` + `.symbolEffect(.bounce, value: isCopied)`，底色短暂泛淡绿 `Color.green.opacity(0.12)` 并在 `1.5s` 后平滑回落 |
| **折叠/展开箭头** | `Image(systemName: isExpanded ? "chevron.up" : "chevron.down")` 硬切换 | 统一改为固定 `Image(systemName: "chevron.down").rotationEffect(.degrees(isExpanded ? 180 : 0))`，配合 `AppTheme.Motion.state` 实现顺滑 180° 翻转（覆盖摘要胶囊、工具卡片、待批参数、QA Finding 证据） |
| **回到底部悬浮胶囊** | `.buttonStyle(.plain)` 静态出现，无悬浮反馈 | 改用 `InteractivePillButtonStyle(elevated: true)`；进出场动效升级为 `.scale(scale: 0.92, anchor: .bottom).combined(with: .opacity).combined(with: .move(edge: .bottom))`；有新消息未读时左侧蓝点增加温和脉冲光环 |
| **流式自动摘要 → 解码完成** | 卡片切换相对突兀 | 保持 `isAutoCompressed` 过渡在 `0.20s smooth`，解码中胶囊图标使用 `.symbolEffect(.variableColor.iterative)` 增强实时感 |

### 6.2 输入栏、搜索栏与实时状态指示

1. **会话内搜索栏（`InChatSearchBar`）**：
   - 在 `ChatView.swift:136` 为 `if vm.showInChatSearch` 添加 `.transition(.move(edge: .top).combined(with: .opacity))` 并在外层容器绑定 `.animation(AppTheme.Motion.overlayIn, value: vm.showInChatSearch)`，使搜索栏像原生 Safari / Xcode 搜索栏一样丝滑滑出，不再硬切。
2. **发送 ↔ 停止生成按钮**：
   - 使用统一 `InteractiveActionButtonStyle` + 固定 `minWidth: 78`；图标从 `paperplane.fill` 切换到 `stop.circle.fill` 时启用 `.contentTransition(.symbolEffect(.replace))`，背景色由 `accentColor` 平滑过渡为 `.red`。
3. **输入框聚焦光环**：
   - `ChatComposerTextView` 外框在 `composerUI.isComposerFocused` 变化时添加 `0.14s easeOut` 动画，叠加极柔和的 `2.5pt` `accentColor.opacity(0.14)` 外光晕，清晰传达输入焦点。
4. **数字与进度条平滑滚动**：
   - 实时耗时条（`ConversationAgentTimingBar`）、底部 Token 用量胶囊、上下文强度百分比、搜索结果计数器全部添加 `.contentTransition(.numericText())` + `.monospacedDigit()`。
   - 上下文强度进度条（`ChatView.swift:1857`）宽度变化增加 `.animation(.smooth(duration: 0.25), value: metrics.clampedRatio)`，颜色随阈值（绿 → 橙 → 红）平滑渐变。
5. **聊天背景平滑换肤**：
   - `ChatBackgroundLayerView` 增加 `.animation(.easeInOut(duration: 0.25), value: config)`，切换“暖纸 / 雾蓝 / 鼠尾草 / 极光 / 自定义图片”时实现柔和交叉淡入。

### 6.3 侧边栏与全局弹窗打磨

- **侧边栏活跃状态统一**：`ThinkTankApp.swift:567` 的 `ProgressView().controlSize(.mini)` 替换为 `RotatingArcSpinner(size: 12, tint: .accentColor)`；“待批”胶囊在存在未审批工具时增加极淡橙色呼吸边框，提醒用户却不刺眼。
- **侧边栏底部 Token 统计卡片**：改用 `InteractiveCardButtonStyle`，鼠标悬浮时背景微亮、“查看详情”由 `.tertiary` 提亮为 `.accentColor` 并显示微小右箭头 `chevron.right`。
- **侧边栏切换主视图**：右侧 `detailView` 在切换不同会话时，保持 L1/L2 缓存 0ms 切换速度，仅对首次出现的新内容叠加极轻的 `0.10s opacity` 过渡，消除画面生硬“咔哒”闪烁感。
- **顶部 Toolbar 与弹窗一致性**：所有 Sheet 内的操作按钮与关闭按钮统一接入标准交互样式；Toast 浮层（`GlobalToastOverlay`）进入改为 `overlayIn` 轻弹簧、退出改为 `overlayOut` 快速收起。

---

## 7. 性能守卫与 SwiftUI 避坑约束

流畅度优化最大的风险是“为了好看引入过多动画，导致长对话或流式输出时掉帧”。结合本项目既有架构，制定 **6 条硬性性能守卫**：

1. **严格隔离悬浮态，绝不破坏 `MessageBubbleView.equatable()`**
   - 每个按钮和气泡的 `isHovered` 状态必须保留在最底层局部 `@State` / `@StateObject` 内，**禁止提升到 `ThinkTankViewModel` 或 `ChatView`**，保证鼠标划过 100 条历史消息时只触发当前悬停控件的局部重绘。
2. **禁止在消息流容器上使用无作用域隐式动画**
   - 流式输出（`messagesRevision`）每秒可能触发 15~30 次文本增量更新，**流式文本本身绝不加动画**；仅对离散布尔/枚举状态（`isLoadingOlderMessages`、`showInChatSearch`、`isCollapsed`、`isNearBottom`）绑定显式 `value:` 动画。
3. **循环动画离屏必停**
   - 所有 `repeatForever` 动画（`RotatingArcSpinner`、`PulsingTypingIndicator`、骨架屏微光）必须在 `.onDisappear` 时将驱动状态归零，并在 View 移除时自动释放，杜绝后台会话空耗 GPU。
4. **避免在 `LazyVStack` 中对毛玻璃气泡做动态模糊/阴影动画**
   - 当用户开启自定义背景（`usesFrostedBubbles == true`）时，消息气泡本身已含 `.regularMaterial`，严禁在 Hover 或滚动时动态修改 `blur(radius:)` 或大半径 `shadow(radius:)`，仅允许调整边框色与低透明度填充色。
5. **`NSScrollView` 像素级补偿优先于 `ScrollViewProxy.scrollTo`**
   - 向上加载历史消息时，由 `ChatScrollController` 记录并恢复 `distanceFromBottom`，避免多次异步 `scrollTo` 造成的拉扯感与布局抖动；同时在用户主动滚轮/触控板滑动（`onUserLiveScrollStart`）时立刻取消任何编程式滚动锁。
6. **严防 `NSCursor` 栈泄漏**
   - 任何手型光标交互必须统一通过 `.interactiveCursor(_:)` 调用，禁止在业务 View 中散落裸写的 `NSCursor.pointingHand.push()/pop()`。

---

## 8. 分阶段实施路线图与验收标准

为控制风险并支持逐阶段体感验证，建议按以下 **4 个迭代阶段** 推进：

### Phase 1：交互底座与历史加载核心体验（最高优先级）
- **新增 / 改造文件**：
  - 新增 `macos-app/Sources/ThinkTankApp/Views/Components/InteractionSystem.swift`（`AppTheme.Motion` / `InteractiveCursorModifier` / 6 套 `ButtonStyle` / `AsyncActionButton` / `RotatingArcSpinner` / `PulsingTypingIndicator` / `ChatHistorySkeletonView`）
  - 改造 `macos-app/Sources/ThinkTankApp/Views/Components/Theme.swift`
  - 改造 `macos-app/Sources/ThinkTankApp/Views/Components/ChatScrollObserver.swift`（补齐 prepend 像素级高度补偿方法）
  - 改造 `macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift`（增加 `260ms` 历史分页最小驻留、`olderHistoryError` / `newerHistoryError`、`isRevalidatingConversation`、`isLocatingHistoryMessage`）
  - 改造 `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`（升级 `historyLoadTopBar`、`historyLoadBottomBar`、冷加载骨架屏、后台同步迷你胶囊）
- **验收标准（DoD）**：
  - 向上滚动至顶部或点击加载按钮，清晰呈现顺滑旋转的 `RotatingArcSpinner` 胶囊，至少稳定展示 `260ms` 无 1 帧闪烁；加载完成后视野锚定稳定，无跳屏。
  - 模拟接口失败时，顶部加载区就地展示失败胶囊与“重试”按钮。
  - 冷加载未缓存会话 > `120ms` 展现骨架屏，数据到达后平滑交叉淡入。

### Phase 2：主聊天工作台全控件微交互覆盖
- **改造文件**：
  - `macos-app/Sources/ThinkTankApp/Views/ChatView.swift`（气泡操作栏、头像、折叠卡片、悬浮回到底部胶囊、底部操作空间/Token/上下文胶囊、发送↔停止按钮、附件芯片、搜索栏滑入）
  - `macos-app/Sources/ThinkTankApp/Views/Components/ConversationAgentTimingBar.swift`
  - `macos-app/Sources/ThinkTankApp/Views/Components/MarkdownMessageView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/Components/ChatBackgroundView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/MessageSearchViews.swift`
  - `macos-app/Sources/ThinkTankApp/Views/HarnessViews.swift`
  - `macos-app/Sources/ThinkTankApp/Views/QAGovernanceCardsView.swift`
  - `macos-app/Sources/ThinkTankApp/Core/AttachmentImageService.swift`
- **验收标准（DoD）**：
  - 主聊天区任意可点击按钮/胶囊/图标/卡片在鼠标悬浮时均有明确的视觉高亮与手型光标，单击按下时均有即时按压反馈。
  - 复制操作呈现图标替换 + 轻弹确认；所有折叠卡片箭头呈 180° 平滑旋转；`InChatSearchBar` 搜索中有转动图标且进出平滑滑动。
  - 图片附件加载显示居中转动图标并平滑淡入。

### Phase 3：侧边栏、菜单栏与全部次级弹窗一致性收口
- **改造文件**：
  - `macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift`
  - `macos-app/Sources/ThinkTankApp/Views/MenuBarTaskPopoverView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/SettingsView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/AgentFormView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/GroupFormView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/MemoryManagerView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/QASuiteView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/ScheduledAgentsView.swift`
  - `macos-app/Sources/ThinkTankApp/Views/TokenUsageView.swift`
- **验收标准（DoD）**：
  - 全应用不再残留“裸 `.plain` 无悬浮反馈按钮”。
  - 所有表单提交/测试连接/刷新/清理按钮均采用 `AsyncActionButton`，加载过程零宽度跳动。

### Phase 4：全链路质感与性能回归验收清单

| 编号 | 验收项 | 通过标准 |
| :---: | :--- | :--- |
| **V1** | 全按钮 Hover / Active 覆盖率 | 主界面与所有弹窗 100% 可交互控件具备 Hover 视觉反馈 + 按下微缩放 + 正确手型光标 |
| **V2** | 光标栈安全性 | 悬浮在附件 `×`、Toast `×`、会话条目并点击删除/切换后，指针立即恢复默认箭头，无残留手型 |
| **V3** | 历史消息分页加载体感 | 连续上滑加载 5 页以上历史消息（250+ 条），每次均可见顺滑转动加载图标、无闪烁、无视野跳动 |
| **V4** | 流式输出性能预算 | 群聊 3 个 Agent 并发流式输出期间，鼠标在历史消息与按钮间快速划动无明显掉帧，CPU 占用无异常飙升 |
| **V5** | 减弱动态效果（Reduce Motion） | 开启 macOS「系统设置 → 辅助功能 → 显示 → 减弱动态效果」后，所有缩放与位移自动退化为平滑色彩/透明度反馈，转动加载变为温和呼吸态，功能与状态反馈依然清晰 |
| **V6** | 三套外观对比度 | 在浅色模式、深色模式及“自定义背景图片 + 毛玻璃气泡”三种视觉环境下，Hover 高亮、边框与转动图标均清晰可辨 |
