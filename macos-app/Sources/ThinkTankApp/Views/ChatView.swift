import AppKit
import SwiftUI
import ThinkTankLinkCore
import UniformTypeIdentifiers

@MainActor
final class ChatComposerUIState: ObservableObject {
    @Published var isChatAreaDropTargeted: Bool = false
    @Published var isComposerAreaDropTargeted: Bool = false
    @Published var isTextInputDropTargeted: Bool = false
    @Published var isComposerFocused: Bool = false
    @Published var showContextPopover: Bool = false
    @Published var showTokenUsagePopover: Bool = false
    @Published var showClearSummaryConfirm: Bool = false
    @Published var showClearContextConfirm: Bool = false
    @Published var isNearBottom: Bool = true
    @Published var hasUnreadWhileScrolledUp: Bool = false
    @Published var draftMaxContextTokens: Int = 300_000
    @Published var draftSummaryThreshold: Int = 160
    @Published var draftCharThreshold: Int = 500_000
    @Published var draftKeepRecentWindow: Int = 40
    let scrollController = ChatScrollController()
    var initialScrollTask: Task<Void, Never>?
    var activeScrollConversationID: String = ""
    var lastLoadedToken: Int = -1
    var isProgrammaticScrolling: Bool = false
    var pendingPrependAnchorID: String?
    var pendingPrependAnchor: ChatScrollController.PrependAnchor?
    var prependRestoreTask: Task<Void, Never>?
    var lastAutoTopLoadTime: Date = .distantPast
    var lastAutoBottomLoadTime: Date = .distantPast
    var lastSavedScrollTime: Date = .distantPast

    var isComposerDropTargeted: Bool {
        isComposerAreaDropTargeted || isTextInputDropTargeted
    }

    func resetDropTargets() {
        isChatAreaDropTargeted = false
        isComposerAreaDropTargeted = false
        isTextInputDropTargeted = false
    }
}

struct ChatView: View {
    private static let bottomAnchorID = "chat-bottom-anchor"

    @ObservedObject var vm: ThinkTankViewModel
    @ObservedObject var backgroundStore: ChatBackgroundStore
    let conversation: ConversationModel
    @StateObject private var composerUI = ChatComposerUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init(vm: ThinkTankViewModel, conversation: ConversationModel) {
        self._vm = ObservedObject(wrappedValue: vm)
        self._backgroundStore = ObservedObject(wrappedValue: vm.backgroundStore)
        self.conversation = conversation
    }

    private var activeBackground: ChatBackgroundConfig {
        backgroundStore.effectiveBackground(for: conversation.id)
    }

    private var canClearContext: Bool {
        !vm.isClearingContext && (
            !vm.messages.isEmpty ||
            !(conversation.rollingSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        )
    }

    private var composerQuickActions: ChatComposerQuickActions {
        ChatComposerQuickActions(
            canClearContext: canClearContext,
            activeBackgroundPreset: activeBackground.preset,
            hasCustomBackground: activeBackground.isCustomSurface || backgroundStore.hasConversationOverride(for: conversation.id),
            onClearContext: {
                composerUI.showClearContextConfirm = true
            },
            onSelectBackgroundPreset: { preset in
                vm.applyQuickBackgroundPreset(preset)
            },
            onPickBackgroundImage: {
                openBackgroundImagePicker()
            },
            onOpenBackgroundSettings: {
                vm.openBackgroundPicker()
            },
            onResetBackground: {
                vm.resetCurrentConversationBackground()
            }
        )
    }

    private var directAgent: AgentModel? {
        conversation.isGroup ? nil : vm.selectedAgent
    }

    /// Mirrors `workspaceBar` priority: conversation workingDir -> direct agent default -> user home.
    private var effectiveWorkingDir: String {
        if let custom = ConversationLinkDetector.normalizeWorkingDir(conversation.workingDir) {
            return custom
        }
        if let agentDir = ConversationLinkDetector.normalizeWorkingDir(directAgent?.harnessConfig?.workingDir) {
            return agentDir
        }
        return FileManager.default.homeDirectoryForCurrentUser.path
    }

    private var isComposerDropTargeted: Bool {
        composerUI.isComposerDropTargeted
    }

    private var composerPlaceholder: String {
        if conversation.isGroup {
            return conversation.groupMode == "mention"
                ? "输入 @成员名 向指定专家提问…（Enter 发送，Shift+Enter 换行）"
                : "向「\(conversation.title)」发消息…（支持拖拽附件，Shift+Enter 换行）"
        }
        return "给 \(directAgent?.name ?? "Agent") 发消息…（支持拖拽附件，Shift+Enter 换行）"
    }

    private var pendingApprovals: [PendingApprovalItem] {
        guard vm.isStreaming || vm.conversationHasAwaitingApproval(conversation.id),
              vm.awaitingApprovalConversationIDs.contains(conversation.id) || vm.conversationHasAwaitingApproval(conversation.id) else { return [] }
        var result: [PendingApprovalItem] = []
        var seenIDs = Set<String>()
        for msg in vm.messages {
            guard msg.status == "streaming" || msg.status == "pending" else { continue }
            for ev in msg.toolEvents {
                guard ev.status == "awaiting_approval",
                      let approvalID = ev.approvalID,
                      !approvalID.isEmpty,
                      seenIDs.insert(approvalID).inserted else {
                    continue
                }
                result.append(PendingApprovalItem(
                    approvalID: approvalID,
                    messageID: msg.id,
                    agentName: vm.agentName(for: msg.senderAgentID),
                    agentAvatar: vm.agentAvatar(for: msg.senderAgentID),
                    event: ev
                ))
            }
        }
        return result
    }

    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: 0) {
                headerBar
                Divider()
                ConversationAgentTimingBar(
                    conversation: conversation,
                    items: vm.conversationAgentTimingItems(for: conversation),
                    activeRoundSummary: vm.activeRoundSummary(for: conversation.id),
                    onTapAgentMessage: { msgID in
                        Task {
                            await vm.locateMessageInCurrentConversation(msgID, query: nil)
                        }
                    }
                )
                Divider()
                if vm.needsAPIKeySetup && !vm.dismissedAPIKeyBanner {
                    apiKeyNoticeBanner
                    Divider()
                }
                if vm.showInChatSearch {
                    VStack(spacing: 0) {
                        InChatSearchBar(vm: vm)
                        Divider()
                    }
                    .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
                }
                messageList
                    .background {
                        ChatBackgroundLayerView(
                            config: activeBackground,
                            imageProvider: { backgroundStore.image(for: $0) }
                        )
                    }
                    .clipped()
                    .contextMenu {
                        chatBoxContextMenuItems
                    }
            }
            .contentShape(Rectangle())
            .onDrop(
                of: AttachmentDropSupport.supportedUTTypes,
                delegate: AttachmentDropDelegate(isTargeted: $composerUI.isChatAreaDropTargeted) { items in
                    handleDroppedAttachments(items)
                }
            )
            .overlay {
                if composerUI.isChatAreaDropTargeted && !isComposerDropTargeted {
                    chatAreaDropOverlay
                }
            }

            if !pendingApprovals.isEmpty {
                Divider()
                PendingApprovalDockView(
                    items: pendingApprovals,
                    resolvingApprovalIDs: vm.resolvingApprovalIDs,
                    workingDir: effectiveWorkingDir,
                    onApprove: { apprID in
                        Task { await vm.respondApproval(approvalID: apprID, decision: "approve") }
                    },
                    onApproveSession: { apprID in
                        Task { await vm.respondApproval(approvalID: apprID, decision: "approve_session") }
                    },
                    onReject: { apprID in
                        Task { await vm.respondApproval(approvalID: apprID, decision: "reject") }
                    }
                )
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }

            Divider()
            composerBar
        }
        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
        .animation(AppTheme.Motion.hover, value: isComposerDropTargeted)
        .animation(AppTheme.Motion.hover, value: composerUI.isChatAreaDropTargeted)
        .animation(AppTheme.Motion.overlay(isPresented: vm.showInChatSearch, reduceMotion: reduceMotion), value: vm.showInChatSearch)
        .animation(AppTheme.Motion.overlay(isPresented: !pendingApprovals.isEmpty, reduceMotion: reduceMotion), value: pendingApprovals.map(\.id))
        .onChange(of: conversation.id) { _, newID in
            if composerUI.activeScrollConversationID != newID {
                composerUI.initialScrollTask?.cancel()
                composerUI.initialScrollTask = nil
                composerUI.prependRestoreTask?.cancel()
                composerUI.prependRestoreTask = nil
                composerUI.isProgrammaticScrolling = false
                composerUI.isNearBottom = true
            }
            composerUI.resetDropTargets()
            composerUI.hasUnreadWhileScrolledUp = false
            composerUI.pendingPrependAnchorID = nil
            composerUI.pendingPrependAnchor = nil
            composerUI.showClearContextConfirm = false
        }
        .confirmationDialog(
            "确认清理「\(conversation.title)」的上下文记录？",
            isPresented: $composerUI.showClearContextConfirm,
            titleVisibility: .visible
        ) {
            Button("确认清理上下文", role: .destructive) {
                Task { await vm.clearCurrentConversationContext() }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("将清空当前会话的全部历史对话消息、早期滚动摘要并重置 A2A 上下文，Agent 与群聊配置保持不变。此操作无法撤销。")
        }
        .sheet(isPresented: $vm.showBackgroundPicker) {
            ChatBackgroundPickerSheet(
                backgroundStore: backgroundStore,
                conversationID: conversation.id,
                conversationTitle: conversation.title
            ) {
                vm.showBackgroundPicker = false
            }
        }
    }

    @ViewBuilder
    private var chatBoxContextMenuItems: some View {
        Button(role: .destructive) {
            composerUI.showClearContextConfirm = true
        } label: {
            Label("快速清理上下文记录…", systemImage: "trash")
        }
        .disabled(!canClearContext)

        if vm.currentContextMetrics.canCompactNow && !vm.isCompactingContext {
            Button {
                Task { await vm.compactCurrentConversation() }
            } label: {
                Label("立即压缩上下文摘要", systemImage: "arrow.down.right.and.arrow.up.left")
            }
        }

        Divider()

        Menu {
            ForEach(ChatBackgroundPreset.builtInPresets) { preset in
                Button {
                    vm.applyQuickBackgroundPreset(preset)
                } label: {
                    if activeBackground.preset == preset {
                        Label(preset.displayName, systemImage: "checkmark")
                    } else {
                        Label(preset.displayName, systemImage: preset.symbolName)
                    }
                }
            }

            Divider()

            Button {
                openBackgroundImagePicker()
            } label: {
                Label("选择本地背景图片…", systemImage: "photo.on.rectangle.angled")
            }

            Button {
                vm.openBackgroundPicker()
            } label: {
                Label("自定义聊天背景…", systemImage: "slider.horizontal.3")
            }

            if activeBackground.isCustomSurface || backgroundStore.hasConversationOverride(for: conversation.id) {
                Divider()
                Button {
                    vm.resetCurrentConversationBackground()
                } label: {
                    Label("恢复默认背景", systemImage: "arrow.counterclockwise")
                }
            }
        } label: {
            Label("更改聊天背景", systemImage: "photo.artframe")
        }
    }

    private func openBackgroundImagePicker() {
        let panel = NSOpenPanel()
        panel.title = "选择聊天背景图片"
        panel.prompt = "设为背景"
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.image, .png, .jpeg, .webP, .heic]
        if panel.runModal() == .OK, let url = panel.url {
            vm.applyCustomBackgroundImage(from: url)
        }
    }

    private var apiKeyNoticeBanner: some View {
        HStack(spacing: 10) {
            Image(systemName: "key.fill")
                .font(.caption)
                .foregroundStyle(.orange)
                .accessibilityHidden(true)

            Text("尚未配置默认模型 API Key，未独立配置密钥的 Agent 发送消息将失败。")
                .font(.caption)
                .foregroundStyle(.primary)
                .lineLimit(1)

            Spacer(minLength: 6)

            Button("用本地 Mock") {
                Task { await vm.switchToMockProvider() }
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .mini))

            Button("配置 API Key") {
                vm.openSettings()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .mini))

            Button {
                vm.dismissedAPIKeyBanner = true
            } label: {
                Image(systemName: "xmark")
                    .font(.caption2.weight(.semibold))
            }
            .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary))
            .accessibilityLabel("暂时关闭 API Key 提醒")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 7)
        .background(Color.orange.opacity(0.08))
    }

    private var chatAreaDropOverlay: some View {
        ZStack {
            RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                .fill(Color.accentColor.opacity(0.06))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                        .strokeBorder(Color.accentColor, style: StrokeStyle(lineWidth: 2, dash: [7, 4]))
                )
                .padding(10)

            VStack(spacing: 6) {
                Image(systemName: "arrow.down.doc.fill")
                    .font(.title2)
                    .foregroundStyle(Color.accentColor)
                Text("松开鼠标即可添加附件到聊天框")
                    .font(.subheadline.weight(.semibold))
                Text("支持图片、PDF、文本、代码与音频文件（单文件 ≤ 20MB）")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 12)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                    .strokeBorder(Color.accentColor.opacity(0.35), lineWidth: 1)
            )
            .shadow(color: Color.black.opacity(0.08), radius: 8, y: 2)
        }
        .allowsHitTesting(false)
    }

    // MARK: - Calm, Deduplicated Conversation Header

    @ViewBuilder
    private var headerBar: some View {
        if conversation.isGroup {
            groupHeaderBar
        } else if let agent = directAgent {
            directHeaderBar(agent: agent)
        }
    }

    private func directHeaderBar(agent: AgentModel) -> some View {
        let tint = AppTheme.agentTint(for: agent.id, isOrchestrator: agent.isOrchestrator)

        return HStack(spacing: 12) {
            Button {
                vm.profileAgent = agent
            } label: {
                HStack(spacing: 9) {
                    Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                        .font(.body)
                        .foregroundStyle(tint)
                        .frame(width: 28, height: 28)
                        .background(tint.opacity(0.14), in: Circle())
                    VStack(alignment: .leading, spacing: 1) {
                        HStack(spacing: 6) {
                            Text(agent.name)
                                .font(.headline)
                                .foregroundStyle(.primary)
                                .lineLimit(1)
                            if agent.isOrchestrator {
                                StatusPill(text: "总控", color: tint)
                            }
                        }
                        if let subtitle = agentHeaderSubtitle(agent) {
                            Text(subtitle)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }
                }
            }
            .buttonStyle(
                InteractiveGhostButtonStyle(
                    tint: tint,
                    defaultForeground: .primary,
                    cornerRadius: AppTheme.Radius.md,
                    horizontalPadding: 6,
                    verticalPadding: 4
                )
            )
            .layoutPriority(1)
            .accessibilityLabel("查看 \(agent.name) 的简介与配置摘要")
            .help("点击查看 \(agent.name) 的简介")

            Spacer(minLength: 8)

            // Focused <= 3 conversation-scoped controls (global tools live in the window toolbar)
            HStack(spacing: 6) {
                Button {
                    vm.openInChatSearch()
                } label: {
                    Label("搜索", systemImage: "magnifyingglass")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("在当前会话中搜索历史消息 (⌘F)")

                if agent.isHarnessEnabled {
                    Button {
                        Task { await vm.toggleSessionAutoApprove() }
                    } label: {
                        Label(
                            vm.sessionAutoApprove ? "自动批准" : "操作需确认",
                            systemImage: vm.sessionAutoApprove ? "bolt.shield.fill" : "hand.raised.fill"
                        )
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: vm.sessionAutoApprove ? .green : .orange,
                            isEmphasized: true,
                            cornerRadius: AppTheme.Radius.sm,
                            horizontalPadding: 9,
                            verticalPadding: 5
                        )
                    )
                    .font(.caption.weight(.medium))
                    .foregroundStyle(vm.sessionAutoApprove ? Color.green : Color.orange)
                    .help(vm.sessionAutoApprove ? "当前：本会话自动批准非高危工具（点击切回需确认）" : "当前：工具写入/执行需确认（点击切换本会话自动批准）")
                }

                directOverflowMenu(agent: agent)
            }
            .controlSize(.small)
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private func agentHeaderSubtitle(_ agent: AgentModel) -> String? {
        if let badge = agent.modelBadgeText {
            return badge
        }
        if !agent.description.isEmpty {
            return agent.description
        }
        if !agent.skills.isEmpty {
            return agent.skills.map { $0.name.isEmpty ? $0.id : $0.name }.joined(separator: " · ")
        }
        return nil
    }

    private func directOverflowMenu(agent: AgentModel) -> some View {
        Menu {
            if !vm.messages.isEmpty {
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        vm.toggleCollapseAllMessages()
                    }
                } label: {
                    Label(
                        vm.areAllMessagesCollapsed ? "全部展开对话" : "全部收起对话",
                        systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                    )
                }
                if !vm.completedSummarizableAgentMessages.isEmpty {
                    Button {
                        withAnimation(.easeInOut(duration: 0.18)) {
                            vm.toggleExpandAllSummaries()
                        }
                    } label: {
                        Label(
                            vm.areAllSummariesExpanded ? "收起全部压缩摘要" : "展开全部压缩摘要",
                            systemImage: "text.quote"
                        )
                    }
                }
                Divider()
            }

            Button {
                vm.profileAgent = agent
            } label: {
                Label("查看 Agent 简介", systemImage: "person.text.rectangle")
            }

            Button {
                vm.inspectingCardAgent = agent
            } label: {
                Label("查看 A2A Agent Card", systemImage: "doc.text.magnifyingglass")
            }

            if agent.type == "remote" {
                Button {
                    Task { await vm.refreshRemoteCard(agent) }
                } label: {
                    Label("刷新远程 Card", systemImage: "arrow.clockwise")
                }
            }

            Divider()

            Button {
                vm.openBackgroundPicker()
            } label: {
                Label("自定义聊天背景…", systemImage: "photo.artframe")
            }

            Button(role: .destructive) {
                composerUI.showClearContextConfirm = true
            } label: {
                Label("清理上下文记录…", systemImage: "trash")
            }
            .disabled(!canClearContext)

            Divider()

            Button {
                vm.openEditAgent(agent)
            } label: {
                Label("编辑 Agent 配置", systemImage: "pencil")
            }
        } label: {
            Label("更多会话操作", systemImage: "ellipsis.circle")
                .labelStyle(.iconOnly)
        }
        .menuStyle(.borderedButton)
        .controlSize(.small)
        .fixedSize()
        .accessibilityLabel("更多会话操作")
        .help("更多会话操作")
    }

    private var groupHeaderBar: some View {
        let modeBinding = Binding(
            get: { conversation.groupMode },
            set: { newMode in
                Task { await vm.switchGroupMode(newMode) }
            }
        )

        return HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(conversation.title)
                    .font(.headline)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Text("\(vm.activeGroupMembers.count) 位专家 · \(vm.activeGroupMembers.map(\.name).joined(separator: " · "))")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .layoutPriority(1)

            Spacer(minLength: 8)

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Picker("协作模式", selection: modeBinding) {
                        Text("广播").tag("broadcast")
                        Text("@点名").tag("mention")
                        Text("主持人").tag("moderator")
                        Text("轮流辩论").tag("round_robin")
                    }
                    .labelsHidden()
                    .pickerStyle(.segmented)
                    .frame(width: 230)

                    Button {
                        vm.openInChatSearch()
                    } label: {
                        Label("搜索", systemImage: "magnifyingglass")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .help("在当前会话中搜索历史消息 (⌘F)")

                    groupConclusionButtons

                    groupOverflowMenu(includeModePicker: false, includeSearch: false, modeBinding: modeBinding)
                }
                .controlSize(.small)
                .fixedSize(horizontal: true, vertical: false)

                HStack(spacing: 6) {
                    Picker("协作模式", selection: modeBinding) {
                        Text("广播").tag("broadcast")
                        Text("@点名").tag("mention")
                        Text("主持人").tag("moderator")
                        Text("轮流辩论").tag("round_robin")
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .frame(width: 96)

                    Button {
                        vm.openInChatSearch()
                    } label: {
                        Label("搜索", systemImage: "magnifyingglass")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .help("在当前会话中搜索历史消息 (⌘F)")

                    Button {
                        vm.openConclusionCardPanel()
                    } label: {
                        Label("结论卡", systemImage: "doc.text.magnifyingglass")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .help("查看或生成本轮结构化结论卡")

                    Button {
                        vm.openReplay()
                    } label: {
                        Label("过程回放", systemImage: "clock.arrow.circlepath")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .help("按时间线回放本轮研讨过程")

                    groupOverflowMenu(includeModePicker: false, includeSearch: false, modeBinding: modeBinding)
                }
                .controlSize(.small)
                .fixedSize(horizontal: true, vertical: false)

                groupOverflowMenu(includeModePicker: true, includeSearch: true, modeBinding: modeBinding)
                    .fixedSize(horizontal: true, vertical: false)
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    @ViewBuilder
    private var groupConclusionButtons: some View {
        Button {
            vm.openConclusionCardPanel()
        } label: {
            Label("结论卡", systemImage: "doc.text.magnifyingglass")
        }
        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
        .help("查看或生成本轮结构化结论卡")

        Button {
            vm.openReplay()
        } label: {
            Label("过程回放", systemImage: "clock.arrow.circlepath")
        }
        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
        .help("按时间线回放本轮研讨过程")
    }

    private func groupOverflowMenu(
        includeModePicker: Bool,
        includeSearch: Bool,
        modeBinding: Binding<String>
    ) -> some View {
        Menu {
            if includeModePicker {
                Picker("协作模式", selection: modeBinding) {
                    Text("广播").tag("broadcast")
                    Text("@点名").tag("mention")
                    Text("主持人").tag("moderator")
                    Text("轮流辩论").tag("round_robin")
                }
                Divider()
            }

            if includeSearch {
                Button {
                    vm.openInChatSearch()
                } label: {
                    Label("搜索当前会话 (⌘F)", systemImage: "magnifyingglass")
                }
                Divider()
                Button {
                    vm.openConclusionCardPanel()
                } label: {
                    Label("结论卡", systemImage: "doc.text.magnifyingglass")
                }
                Button {
                    vm.openReplay()
                } label: {
                    Label("过程回放", systemImage: "clock.arrow.circlepath")
                }
            }

            if !vm.messages.isEmpty {
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        vm.toggleCollapseAllMessages()
                    }
                } label: {
                    Label(
                        vm.areAllMessagesCollapsed ? "全部展开对话" : "全部收起对话",
                        systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                    )
                }
                if !vm.completedSummarizableAgentMessages.isEmpty {
                    Button {
                        withAnimation(.easeInOut(duration: 0.18)) {
                            vm.toggleExpandAllSummaries()
                        }
                    } label: {
                        Label(
                            vm.areAllSummariesExpanded ? "收起全部压缩摘要" : "展开全部压缩摘要",
                            systemImage: "text.quote"
                        )
                    }
                }
            }

            Divider()

            Button {
                vm.openBackgroundPicker()
            } label: {
                Label("自定义聊天背景…", systemImage: "photo.artframe")
            }

            Button(role: .destructive) {
                composerUI.showClearContextConfirm = true
            } label: {
                Label("清理上下文记录…", systemImage: "trash")
            }
            .disabled(!canClearContext)

            Divider()

            Button {
                vm.openEditGroup(conversation)
            } label: {
                Label("群聊设置", systemImage: "slider.horizontal.3")
            }
        } label: {
            Label("更多群聊操作", systemImage: "ellipsis.circle")
                .labelStyle(.iconOnly)
        }
        .menuStyle(.borderedButton)
        .controlSize(.small)
        .fixedSize()
        .accessibilityLabel("更多群聊操作")
        .help("群聊模式与设置")
    }

    // MARK: - Message List with Sticky-Bottom Auto-Scroll

    private var messageList: some View {
        let convID = conversation.id
        return ScrollViewReader { proxy in
            ZStack(alignment: .bottomTrailing) {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 18) {
                        if let summary = conversation.rollingSummary, !summary.isEmpty {
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "clock.arrow.circlepath")
                                    .foregroundStyle(.secondary)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 3) {
                                    Text("早期对话摘要（短期记忆压缩）")
                                        .font(.caption.bold())
                                        .foregroundStyle(.secondary)
                                    Text(MessageRenderCache.shared.linkifiedPlainText(for: summary, workingDir: effectiveWorkingDir))
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .textSelection(.enabled)
                                }
                            }
                            .padding(10)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                        }

                        if !vm.lastRecalledMemories.isEmpty {
                            HStack(spacing: 6) {
                                Image(systemName: "sparkles")
                                    .foregroundStyle(.purple)
                                    .font(.caption)
                                    .accessibilityHidden(true)
                                Text("本次已召回 \(vm.lastRecalledMemories.count) 条长期记忆：\(vm.lastRecalledMemories.map(\.content).joined(separator: " / "))")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(2)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.purple.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                        }

                        if vm.isLoadingConversation && vm.messages.isEmpty {
                            if vm.showConversationSkeleton {
                                ChatHistorySkeletonView()
                                    .transition(.opacity)
                            } else {
                                Color.clear
                                    .frame(maxWidth: .infinity, minHeight: 160)
                            }
                        } else if vm.messages.isEmpty {
                            VStack(spacing: 10) {
                                let emptyTint = directAgent.map { AppTheme.agentTint(for: $0.id, isOrchestrator: $0.isOrchestrator) } ?? .secondary
                                Image(systemName: conversation.isGroup ? "person.3.fill" : (directAgent?.avatar ?? "brain.head.profile"))
                                    .font(.system(size: 38))
                                    .foregroundStyle(conversation.isGroup ? Color.accentColor : emptyTint)
                                    .accessibilityHidden(true)
                                Text(conversation.isGroup ? "欢迎来到「\(conversation.title)」智囊团群聊" : "开始与「\(directAgent?.name ?? "Agent")」对话")
                                    .font(.headline)
                                Text(emptyStateDescription)
                                    .font(.callout)
                                    .foregroundStyle(.secondary)
                                    .multilineTextAlignment(.center)
                                    .frame(maxWidth: 500)
                            }
                            .frame(maxWidth: .infinity)
                            .padding(.top, 80)
                            .transition(.opacity)
                        } else {
                            if vm.hasMoreOlderMessages || vm.isLoadingOlderMessages || vm.olderHistoryError != nil || vm.lastLoadedOlderCount != nil {
                                historyLoadTopBar
                            } else if vm.totalConversationMessages > 50 {
                                allLoadedHistoryBanner
                            }

                            let latestMessageID = vm.messages.last?.id
                            ForEach(vm.messages) { msg in
                                let agentTint = AppTheme.agentTint(
                                    for: msg.senderAgentID,
                                    isOrchestrator: vm.agentIsOrchestrator(for: msg.senderAgentID)
                                )
                                let msgResolvingIDs: Set<String> = msg.toolEvents.isEmpty
                                    ? []
                                    : vm.resolvingApprovalIDs
                                let msgTiming = msg.isProcessing ? vm.timingRecord(for: msg.id, in: conversation.id) : nil
                                let isWaitingForPreviousMember = conversation.isGroup
                                    && conversation.groupMode == "round_robin"
                                    && msg.senderType == "agent"
                                    && msg.status == "pending"
                                MessageBubbleView(
                                    message: msg,
                                    agentName: vm.agentName(for: msg.senderAgentID),
                                    agentAvatar: vm.agentAvatar(for: msg.senderAgentID),
                                    agentTint: agentTint,
                                    isGroupConversation: conversation.isGroup,
                                    isLatestMessage: msg.id == latestMessageID,
                                    isWaitingForPreviousMember: isWaitingForPreviousMember,
                                    usesFrostedBubbles: activeBackground.usesFrostedBubbles,
                                    taskStartedAt: msgTiming?.startedAt,
                                    isCopied: vm.copiedMessageID == msg.id,
                                    isCollapsed: vm.isMessageCollapsed(msg.id),
                                    isAutoCompressed: vm.isMessageAutoCompressed(msg),
                                    isAutoCompressBypassed: vm.isAutoCompressBypassed(msg.id),
                                    isDecoding: vm.isMessageDecoding(msg.id),
                                    decodingVisibleBlockLimit: vm.decodingVisibleBlockLimit(for: msg.id),
                                    isSummaryExpanded: vm.isMessageSummaryExpanded(msg.id),
                                    highlightQuery: vm.activeHighlightQuery,
                                    isSearchHighlighted: vm.highlightedMessageID == msg.id,
                                    workingDir: effectiveWorkingDir,
                                    resolvingApprovalIDs: msgResolvingIDs,
                                    onApproveTool: { apprID in
                                        Task { await vm.respondApproval(approvalID: apprID, decision: "approve") }
                                    },
                                    onApproveSessionTool: { apprID in
                                        Task { await vm.respondApproval(approvalID: apprID, decision: "approve_session") }
                                    },
                                    onRejectTool: { apprID in
                                        Task { await vm.respondApproval(approvalID: apprID, decision: "reject") }
                                    },
                                    onCopy: {
                                        NSPasteboard.general.clearContents()
                                        NSPasteboard.general.setString(msg.displayText, forType: .string)
                                        vm.markMessageCopied(msg.id)
                                    },
                                    onBranchFromHere: {
                                        Task { await vm.branchFromMessage(msg) }
                                    },
                                    onReply: {
                                        vm.startReply(to: msg)
                                        composerUI.isComposerFocused = true
                                    },
                                    onAvatarTap: {
                                        vm.handleAgentAvatarTap(agentID: msg.senderAgentID)
                                    },
                                    onToggleCollapse: {
                                        withAnimation(.easeInOut(duration: 0.16)) {
                                            vm.toggleMessageCollapsed(msg.id)
                                        }
                                    },
                                    onToggleAutoCompressBypass: {
                                        withAnimation(.easeInOut(duration: 0.16)) {
                                            vm.toggleBypassAutoCompress(msg.id)
                                        }
                                    },
                                    onToggleSummaryExpanded: {
                                        withAnimation(.easeInOut(duration: 0.18)) {
                                            vm.toggleMessageSummaryExpanded(msg.id)
                                        }
                                    },
                                    onFinishDecoding: {
                                        withAnimation(.easeOut(duration: 0.15)) {
                                            vm.finishDecoding(messageID: msg.id)
                                        }
                                    },
                                    onResumeCheckpoint: {
                                        Task { await vm.resumeFromCheckpoint(agentID: msg.senderAgentID) }
                                    }
                                )
                                .equatable()
                                .contextMenu {
                                    if !msg.displayText.isEmpty {
                                        Button {
                                            NSPasteboard.general.clearContents()
                                            NSPasteboard.general.setString(msg.displayText, forType: .string)
                                            vm.markMessageCopied(msg.id)
                                        } label: {
                                            Label("复制消息内容", systemImage: "doc.on.doc")
                                        }
                                    }
                                    Button {
                                        vm.startReply(to: msg)
                                        composerUI.isComposerFocused = true
                                    } label: {
                                        Label("引用回复", systemImage: "arrowshape.turn.up.left")
                                    }
                                    Button {
                                        withAnimation(.easeInOut(duration: 0.16)) {
                                            vm.toggleMessageCollapsed(msg.id)
                                        }
                                    } label: {
                                        Label(vm.isMessageCollapsed(msg.id) ? "展开此条消息" : "收起此条消息", systemImage: vm.isMessageCollapsed(msg.id) ? "chevron.down" : "chevron.up")
                                    }
                                    Divider()
                                    chatBoxContextMenuItems
                                }
                                .id(msg.id)
                            }

                            if vm.hasMoreNewerMessages {
                                historyLoadBottomBar
                            }

                            Color.clear
                                .frame(height: 1)
                                .id(Self.bottomAnchorID)
                        }
                    }
                    .padding(.horizontal, 20)
                    .padding(.vertical, 16)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                    .background(
                        ChatScrollObserver(
                            conversationID: convID,
                            controller: composerUI.scrollController,
                            onMetricsChange: { metricsConvID, metrics in
                                guard metricsConvID == conversation.id else { return }
                                handleScrollMetricsChange(metrics)
                            },
                            onUserLiveScrollStart: { metricsConvID in
                                guard metricsConvID == conversation.id else { return }
                                // User explicitly began scrolling: cancel any programmatic bottom lock immediately!
                                composerUI.initialScrollTask?.cancel()
                                composerUI.initialScrollTask = nil
                                composerUI.prependRestoreTask?.cancel()
                                composerUI.prependRestoreTask = nil
                                composerUI.isProgrammaticScrolling = false
                            },
                            onUserLiveScrollEnd: { metricsConvID, metrics in
                                guard metricsConvID == conversation.id else { return }
                                persistScrollPosition(metrics: metrics)
                            }
                        )
                        .frame(width: 0, height: 0)
                    )
                }
                .onAppear {
                    composerUI.activeScrollConversationID = convID
                    applyInitialOrRestoredScroll(proxy: proxy)
                }
                .onDisappear {
                    if composerUI.activeScrollConversationID == convID {
                        composerUI.initialScrollTask?.cancel()
                        composerUI.initialScrollTask = nil
                        composerUI.prependRestoreTask?.cancel()
                        composerUI.prependRestoreTask = nil
                        composerUI.isProgrammaticScrolling = false
                        vm.setUserBrowsingHistory(false)
                    }
                }
                .onChange(of: vm.conversationLoadToken) { _, _ in
                    if let targetID = vm.pendingScrollToMessageID {
                        scrollToTargetMessage(proxy: proxy, messageID: targetID)
                    } else {
                        applyInitialOrRestoredScroll(proxy: proxy)
                    }
                }
                .onChange(of: vm.scrollToMessageNonce) { _, _ in
                    if let targetID = vm.pendingScrollToMessageID {
                        scrollToTargetMessage(proxy: proxy, messageID: targetID)
                    }
                }
                .onChange(of: vm.historyPrependNonce) { _, _ in
                    // Pixel-accurate scroll anchoring: preserve exact distance from bottom on NSScrollView first,
                    // falling back to ScrollViewProxy anchor only if the backing NSScrollView was unavailable.
                    let savedAnchor = composerUI.pendingPrependAnchor
                    let anchorID = composerUI.pendingPrependAnchorID
                    composerUI.pendingPrependAnchor = nil
                    composerUI.pendingPrependAnchorID = nil
                    composerUI.prependRestoreTask?.cancel()

                    guard savedAnchor != nil || anchorID != nil else { return }
                    composerUI.isProgrammaticScrolling = true

                    if let savedAnchor {
                        _ = composerUI.scrollController.restorePrependAnchor(savedAnchor)
                        composerUI.prependRestoreTask = Task { @MainActor in
                            await Task.yield()
                            guard !Task.isCancelled else { return }
                            let grew = composerUI.scrollController.restorePrependAnchor(savedAnchor)
                            if !grew {
                                try? await Task.sleep(for: .milliseconds(16))
                                guard !Task.isCancelled else { return }
                                _ = composerUI.scrollController.restorePrependAnchor(savedAnchor)
                            }
                            composerUI.isProgrammaticScrolling = false
                        }
                    } else if let anchorID {
                        proxy.scrollTo(anchorID, anchor: .top)
                        composerUI.prependRestoreTask = Task { @MainActor in
                            await Task.yield()
                            guard !Task.isCancelled else { return }
                            proxy.scrollTo(anchorID, anchor: .top)
                            try? await Task.sleep(for: .milliseconds(25))
                            guard !Task.isCancelled else { return }
                            composerUI.isProgrammaticScrolling = false
                        }
                    }
                }
                .onChange(of: vm.messages.last?.id) { _, newID in
                    guard newID != nil,
                          vm.pendingScrollToMessageID == nil,
                          !vm.hasMoreNewerMessages,
                          vm.conversationLoadToken == composerUI.lastLoadedToken else { return }
                    let isUserSent = vm.messages.last?.senderType == "user"
                    if isUserSent || composerUI.isNearBottom {
                        if !composerUI.isNearBottom { composerUI.isNearBottom = true }
                        if composerUI.hasUnreadWhileScrolledUp { composerUI.hasUnreadWhileScrolledUp = false }
                        vm.setUserBrowsingHistory(false)
                        scrollToLatestMessage(proxy: proxy, animated: true)
                    } else if !composerUI.hasUnreadWhileScrolledUp {
                        composerUI.hasUnreadWhileScrolledUp = true
                    }
                }
                .onChange(of: vm.messagesRevision) { _, _ in
                    guard !vm.messages.isEmpty,
                          vm.pendingScrollToMessageID == nil,
                          !vm.hasMoreNewerMessages,
                          vm.conversationLoadToken == composerUI.lastLoadedToken else { return }
                    if composerUI.isNearBottom {
                        scrollToLatestMessage(proxy: proxy, animated: false)
                    } else if !composerUI.hasUnreadWhileScrolledUp {
                        composerUI.hasUnreadWhileScrolledUp = true
                    }
                }
                .onChange(of: vm.decodeScrollNonce) { _, _ in
                    guard !vm.messages.isEmpty,
                          vm.pendingScrollToMessageID == nil,
                          !vm.hasMoreNewerMessages,
                          vm.conversationLoadToken == composerUI.lastLoadedToken else { return }
                    if composerUI.isNearBottom {
                        scrollToLatestMessage(proxy: proxy, animated: false)
                    } else if !composerUI.hasUnreadWhileScrolledUp {
                        composerUI.hasUnreadWhileScrolledUp = true
                    }
                }

                // Floating "Jump to Latest" button when scrolled up (respecting reading freedom even while agents execute)
                let showFloatingJump = (!composerUI.isNearBottom || vm.hasMoreNewerMessages) && !vm.messages.isEmpty
                if showFloatingJump {
                    Button {
                        composerUI.isNearBottom = true
                        composerUI.hasUnreadWhileScrolledUp = false
                        vm.setUserBrowsingHistory(false)
                        if vm.hasMoreNewerMessages {
                            Task {
                                await vm.jumpToLatestMessages()
                                scrollToLatestMessage(proxy: proxy, animated: true)
                            }
                        } else {
                            scrollToLatestMessage(proxy: proxy, animated: true)
                        }
                    } label: {
                        HStack(spacing: 6) {
                            if vm.isStreaming {
                                RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .accentColor)
                            } else if composerUI.hasUnreadWhileScrolledUp || vm.hasMoreNewerMessages {
                                PulsingDotIndicator(color: .accentColor, size: 6)
                            }
                            Text(floatingJumpButtonTitle)
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.primary)
                            Image(systemName: "arrow.down")
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(.secondary)
                        }
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: .accentColor,
                            isEmphasized: vm.isStreaming || composerUI.hasUnreadWhileScrolledUp || vm.hasMoreNewerMessages,
                            elevated: true,
                            useMaterial: true,
                            horizontalPadding: 12,
                            verticalPadding: 7
                        )
                    )
                    .padding(.trailing, 18)
                    .padding(.bottom, 14)
                    .transition(
                        reduceMotion
                            ? .opacity
                            : .scale(scale: 0.92, anchor: .bottom)
                                .combined(with: .opacity)
                                .combined(with: .move(edge: .bottom))
                    )
                    .accessibilityLabel(floatingJumpButtonTitle)
                }
            }
            .overlay(alignment: .top) {
                topStatusFloatingPill
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .animation(AppTheme.Motion.surfaceCrossfade(reduceMotion: reduceMotion), value: vm.showConversationSkeleton)
            .animation(AppTheme.Motion.surfaceCrossfade(reduceMotion: reduceMotion), value: vm.messages.isEmpty)
            .animation(
                AppTheme.Motion.overlay(isPresented: (!composerUI.isNearBottom || vm.hasMoreNewerMessages) && !vm.messages.isEmpty, reduceMotion: reduceMotion),
                value: (!composerUI.isNearBottom || vm.hasMoreNewerMessages) && !vm.messages.isEmpty
            )
            .animation(
                AppTheme.Motion.overlay(isPresented: vm.isLocatingHistoryMessage || vm.isRevalidatingConversation, reduceMotion: reduceMotion),
                value: vm.isLocatingHistoryMessage || vm.isRevalidatingConversation
            )
        }
        .id(convID)
    }

    private var floatingJumpButtonTitle: String {
        if vm.hasMoreNewerMessages {
            return vm.isStreaming ? "Agent 执行中 · 回到最新对话" : "回到最新对话"
        }
        if vm.isStreaming {
            return composerUI.hasUnreadWhileScrolledUp ? "Agent 执行中 · 查看最新输出" : "Agent 执行中 · 回到底部"
        }
        return composerUI.hasUnreadWhileScrolledUp ? "回到底部 · 有新消息" : "回到底部"
    }

    @ViewBuilder
    private var topStatusFloatingPill: some View {
        if vm.isLocatingHistoryMessage {
            HStack(spacing: 7) {
                RotatingArcSpinner(size: 13, lineWidth: 1.8, tint: .accentColor)
                Text("正在加载并定位历史消息…")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.primary)
            }
            .padding(.horizontal, 13)
            .padding(.vertical, 6)
            .background(.regularMaterial, in: Capsule())
            .overlay(
                Capsule().strokeBorder(Color.accentColor.opacity(0.35), lineWidth: 1)
            )
            .shadow(color: Color.black.opacity(0.10), radius: 8, y: 3)
            .padding(.top, 10)
            .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
        } else if vm.isRevalidatingConversation && !vm.messages.isEmpty {
            HStack(spacing: 6) {
                RotatingArcSpinner(size: 11, lineWidth: 1.5, tint: .accentColor)
                Text("同步最新消息…")
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .background(.regularMaterial, in: Capsule())
            .overlay(
                Capsule().strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
            )
            .shadow(color: Color.black.opacity(0.06), radius: 4, y: 2)
            .padding(.top, 8)
            .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
        }
    }

    private var allLoadedHistoryBanner: some View {
        HStack(spacing: 10) {
            Rectangle()
                .fill(AppTheme.subtleBorder.opacity(0.75))
                .frame(maxWidth: 90, maxHeight: 0.75)
            Text("已显示全部 \(vm.messages.count) 条历史对话")
                .font(.caption2)
                .foregroundStyle(.tertiary)
            Rectangle()
                .fill(AppTheme.subtleBorder.opacity(0.75))
                .frame(maxWidth: 90, maxHeight: 0.75)
        }
        .frame(maxWidth: .infinity, minHeight: 28)
        .padding(.bottom, 4)
    }

    private var historyLoadTopBar: some View {
        let transition: AnyTransition = reduceMotion
            ? .opacity
            : .opacity.combined(with: .scale(scale: 0.96))

        return ZStack {
            if vm.isLoadingOlderMessages {
                HStack(spacing: 7) {
                    RotatingArcSpinner(size: 13, lineWidth: 1.8, tint: .accentColor)
                    Text("正在加载更早历史消息…")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.primary)
                }
                .padding(.horizontal, 13)
                .padding(.vertical, 5)
                .background(Color.accentColor.opacity(0.08), in: Capsule())
                .overlay(
                    Capsule()
                        .strokeBorder(Color.accentColor.opacity(0.32), lineWidth: 0.9)
                )
                .transition(transition)
            } else if let err = vm.olderHistoryError {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.caption2)
                        .foregroundStyle(.red)
                    Text("加载历史消息失败")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.primary)
                    Button("重试") {
                        triggerLoadOlderMessages()
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: .red,
                            isEmphasized: true,
                            horizontalPadding: 9,
                            verticalPadding: 2
                        )
                    )
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.red)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 4)
                .background(Color.red.opacity(0.08), in: Capsule())
                .overlay(
                    Capsule()
                        .strokeBorder(Color.red.opacity(0.32), lineWidth: 0.85)
                )
                .help(err)
                .transition(transition)
            } else if let loadedCount = vm.lastLoadedOlderCount {
                HStack(spacing: 6) {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.green)
                    Text("已加载 \(loadedCount) 条更早消息")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 5)
                .background(Color.green.opacity(0.09), in: Capsule())
                .overlay(
                    Capsule()
                        .strokeBorder(Color.green.opacity(0.28), lineWidth: 0.75)
                )
                .transition(transition)
            } else if vm.hasMoreOlderMessages {
                Button {
                    triggerLoadOlderMessages()
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "clock.arrow.circlepath")
                            .font(.caption2)
                        Text("加载更早历史（已显示 \(vm.messages.count) / \(max(vm.totalConversationMessages, vm.messages.count)) 条）")
                            .font(.caption)
                            .monospacedDigit()
                            .contentTransition(.numericText())
                    }
                    .foregroundStyle(.secondary)
                }
                .buttonStyle(
                    InteractivePillButtonStyle(
                        tint: .accentColor,
                        horizontalPadding: 12,
                        verticalPadding: 5
                    )
                )
                .help("向上滚动会自动加载，也可点击立即加载更早的历史对话")
                .transition(transition)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 34)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.isLoadingOlderMessages)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.olderHistoryError != nil)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.lastLoadedOlderCount)
        .padding(.bottom, 4)
    }

    private var historyLoadBottomBar: some View {
        let transition: AnyTransition = reduceMotion
            ? .opacity
            : .opacity.combined(with: .scale(scale: 0.96))

        return ZStack {
            if vm.isLoadingNewerMessages {
                HStack(spacing: 7) {
                    RotatingArcSpinner(size: 13, lineWidth: 1.8, tint: .accentColor)
                    Text("正在加载后续消息…")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.primary)
                }
                .padding(.horizontal, 13)
                .padding(.vertical, 5)
                .background(Color.accentColor.opacity(0.08), in: Capsule())
                .overlay(
                    Capsule()
                        .strokeBorder(Color.accentColor.opacity(0.32), lineWidth: 0.9)
                )
                .transition(transition)
            } else if let err = vm.newerHistoryError {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.caption2)
                        .foregroundStyle(.red)
                    Text("加载后续消息失败")
                        .font(.caption.weight(.medium))
                    Button("重试") {
                        vm.loadNewerMessages()
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: .red,
                            isEmphasized: true,
                            horizontalPadding: 9,
                            verticalPadding: 2
                        )
                    )
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.red)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 4)
                .background(Color.red.opacity(0.08), in: Capsule())
                .overlay(
                    Capsule().strokeBorder(Color.red.opacity(0.32), lineWidth: 0.85)
                )
                .help(err)
                .transition(transition)
            } else {
                HStack(spacing: 10) {
                    Button {
                        vm.loadNewerMessages()
                    } label: {
                        Label("加载后续消息", systemImage: "arrow.down.circle")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.primary)
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: .accentColor,
                            horizontalPadding: 11,
                            verticalPadding: 5
                        )
                    )

                    Button {
                        Task { await vm.jumpToLatestMessages() }
                    } label: {
                        Label("回到最新对话", systemImage: "arrow.down.to.line")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                }
                .transition(transition)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 34)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.isLoadingNewerMessages)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.newerHistoryError != nil)
        .padding(.top, 6)
    }

    private func triggerLoadOlderMessages() {
        guard vm.hasMoreOlderMessages, !vm.isLoadingOlderMessages else { return }
        composerUI.pendingPrependAnchorID = vm.messages.first?.id
        composerUI.pendingPrependAnchor = composerUI.scrollController.capturePrependAnchor()
        composerUI.lastAutoTopLoadTime = Date()
        vm.loadOlderMessages()
    }

    private func handleScrollMetricsChange(_ metrics: ChatScrollMetrics) {
        guard !composerUI.isProgrammaticScrolling else { return }

        // Hysteresis prevents bouncing near bottom edge; any upward scroll beyond 42pt immediately unlocks auto-follow!
        let nextNearBottom: Bool
        if metrics.contentHeight <= metrics.viewportHeight + 12 {
            nextNearBottom = true
        } else if metrics.distanceFromBottom > 42 {
            nextNearBottom = false
        } else if metrics.distanceFromBottom <= 28 && !metrics.isScrollingUpward {
            nextNearBottom = true
        } else {
            nextNearBottom = composerUI.isNearBottom
        }

        if nextNearBottom != composerUI.isNearBottom {
            composerUI.isNearBottom = nextNearBottom
            if nextNearBottom {
                composerUI.hasUnreadWhileScrolledUp = false
            }
            vm.setUserBrowsingHistory(!nextNearBottom)
        } else if !nextNearBottom {
            vm.setUserBrowsingHistory(true)
        }

        // Seamless automatic upward history pagination when scrolling near top edge
        if vm.hasMoreOlderMessages,
           !vm.isLoadingOlderMessages,
           vm.conversationLoadToken == composerUI.lastLoadedToken,
           metrics.contentHeight > metrics.viewportHeight + 40,
           metrics.distanceFromTop <= 220,
           Date().timeIntervalSince(composerUI.lastAutoTopLoadTime) >= 0.35 {
            triggerLoadOlderMessages()
        }

        // Seamless automatic downward pagination when browsing a deep search window
        if vm.hasMoreNewerMessages,
           !vm.isLoadingNewerMessages,
           vm.conversationLoadToken == composerUI.lastLoadedToken,
           metrics.contentHeight > metrics.viewportHeight + 40,
           metrics.distanceFromBottom <= 220,
           Date().timeIntervalSince(composerUI.lastAutoBottomLoadTime) >= 0.35 {
            composerUI.lastAutoBottomLoadTime = Date()
            vm.loadNewerMessages()
        }

        // Periodically checkpoint scroll position into ConversationCacheStore (zero @Published churn)
        let now = Date()
        if now.timeIntervalSince(composerUI.lastSavedScrollTime) >= 0.25 {
            composerUI.lastSavedScrollTime = now
            persistScrollPosition(metrics: metrics)
        }
    }

    private func persistScrollPosition(metrics: ChatScrollMetrics) {
        let wasAtBottom = metrics.distanceFromBottom <= 36 && !vm.hasMoreNewerMessages
        vm.updateCurrentScrollSnapshot(
            ConversationScrollSnapshot(
                wasAtBottom: wasAtBottom,
                distanceFromBottom: Double(metrics.distanceFromBottom)
            )
        )
    }

    private func scrollToTargetMessage(proxy: ScrollViewProxy, messageID: String) {
        composerUI.initialScrollTask?.cancel()
        let token = vm.conversationLoadToken
        composerUI.lastLoadedToken = token
        composerUI.isProgrammaticScrolling = true

        withAnimation(.easeInOut(duration: 0.22)) {
            proxy.scrollTo(messageID, anchor: .center)
        }
        composerUI.initialScrollTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, vm.conversationLoadToken == token else { return }
            withAnimation(.easeInOut(duration: 0.2)) {
                proxy.scrollTo(messageID, anchor: .center)
            }
            try? await Task.sleep(for: .milliseconds(80))
            guard !Task.isCancelled, vm.conversationLoadToken == token else { return }
            withAnimation(.easeInOut(duration: 0.18)) {
                proxy.scrollTo(messageID, anchor: .center)
            }
            composerUI.isProgrammaticScrolling = false
            if vm.pendingScrollToMessageID == messageID {
                vm.pendingScrollToMessageID = nil
            }
        }
    }

    private func scrollToLatestMessage(proxy: ScrollViewProxy, animated: Bool) {
        guard !vm.messages.isEmpty else { return }
        if composerUI.scrollController.contentOverflowsViewport() == false {
            composerUI.scrollController.clampScrollOriginIfNeeded()
            return
        }
        if animated {
            withAnimation(.easeOut(duration: 0.15)) {
                proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
            }
        } else {
            proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
        }
    }

    private func applyInitialOrRestoredScroll(proxy: ScrollViewProxy) {
        if let targetID = vm.pendingScrollToMessageID {
            scrollToTargetMessage(proxy: proxy, messageID: targetID)
            return
        }
        let savedSnapshot = vm.pendingRestoreScrollSnapshot
        vm.pendingRestoreScrollSnapshot = nil

        if let saved = savedSnapshot, !saved.wasAtBottom, saved.distanceFromBottom > 40, !vm.messages.isEmpty {
            composerUI.initialScrollTask?.cancel()
            let token = vm.conversationLoadToken
            composerUI.lastLoadedToken = token
            composerUI.isNearBottom = false
            composerUI.hasUnreadWhileScrolledUp = false
            vm.setUserBrowsingHistory(true)
            composerUI.isProgrammaticScrolling = true

            composerUI.initialScrollTask = Task { @MainActor in
                await Task.yield()
                guard !Task.isCancelled, vm.conversationLoadToken == token else { return }
                composerUI.scrollController.restoreDistanceFromBottom(CGFloat(saved.distanceFromBottom))
                try? await Task.sleep(for: .milliseconds(55))
                guard !Task.isCancelled, vm.conversationLoadToken == token else { return }
                composerUI.scrollController.restoreDistanceFromBottom(CGFloat(saved.distanceFromBottom))
                if composerUI.scrollController.contentOverflowsViewport() == false {
                    composerUI.isNearBottom = true
                    vm.setUserBrowsingHistory(false)
                }
                composerUI.isProgrammaticScrolling = false
            }
            return
        }

        scheduleInitialScrollToBottom(proxy: proxy)
    }

    private func scheduleInitialScrollToBottom(proxy: ScrollViewProxy) {
        if let targetID = vm.pendingScrollToMessageID {
            scrollToTargetMessage(proxy: proxy, messageID: targetID)
            return
        }
        composerUI.initialScrollTask?.cancel()
        let token = vm.conversationLoadToken
        composerUI.lastLoadedToken = token
        composerUI.isNearBottom = true
        composerUI.hasUnreadWhileScrolledUp = false
        vm.setUserBrowsingHistory(false)
        guard !vm.messages.isEmpty else {
            composerUI.isProgrammaticScrolling = false
            composerUI.scrollController.clampScrollOriginIfNeeded()
            return
        }

        // Defer initial scrollTo past the current layout pass so LazyVStack mounts and measures
        // fresh rows before scrolling, preventing macOS blank-viewport glitches on conversation switch.
        composerUI.isProgrammaticScrolling = true
        composerUI.initialScrollTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, vm.conversationLoadToken == token, !vm.messages.isEmpty else {
                composerUI.isProgrammaticScrolling = false
                return
            }
            if composerUI.scrollController.contentOverflowsViewport() == false {
                composerUI.scrollController.clampScrollOriginIfNeeded()
            } else {
                proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
            }

            try? await Task.sleep(for: .milliseconds(60))
            guard !Task.isCancelled, vm.conversationLoadToken == token, !vm.messages.isEmpty else {
                composerUI.isProgrammaticScrolling = false
                return
            }
            if composerUI.scrollController.contentOverflowsViewport() == false {
                composerUI.scrollController.clampScrollOriginIfNeeded()
            } else {
                proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
            }
            composerUI.isProgrammaticScrolling = false
        }
    }

    // MARK: - Composer Bar

    @ViewBuilder
    private var roundDoneConclusionBanner: some View {
        HStack(spacing: 8) {
            Image(systemName: "checkmark.seal.fill")
                .foregroundStyle(.green)
                .accessibilityHidden(true)
            Text("本轮研讨已结束")
                .font(.caption.weight(.semibold))
            Text("· 可生成结构化结论卡或回放全过程")
                .font(.caption)
                .foregroundStyle(.secondary)
            Spacer(minLength: 6)
            Button {
                Task {
                    await vm.generateConclusionCard(scope: "latest_round", runAsync: true)
                    vm.openConclusionCardPanel()
                }
            } label: {
                Label("生成结构化结论卡", systemImage: "sparkles")
            }
            .buttonStyle(InteractivePillButtonStyle(tint: .accentColor, isEmphasized: true, cornerRadius: AppTheme.Radius.sm, horizontalPadding: 9, verticalPadding: 4))
            .font(.caption.weight(.medium))
            .disabled(vm.isGeneratingConclusionCard)

            Button("过程回放") {
                vm.openReplay()
            }
            .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 8, verticalPadding: 4))
            .font(.caption.weight(.medium))

            Button("忽略") {
                vm.dismissRoundDoneBanner(for: conversation.id)
            }
            .buttonStyle(InteractiveGhostButtonStyle(tint: .secondary, horizontalPadding: 6, verticalPadding: 4))
            .font(.caption)
            .accessibilityLabel("忽略本轮结束提示")
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(Color.green.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(Color.green.opacity(0.2), lineWidth: 0.8)
        )
        .padding(.horizontal, 16)
        .padding(.top, 6)
        .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
    }

    private var composerBar: some View {
        VStack(spacing: 8) {
            if conversation.isGroup && vm.showRoundDoneBanner(for: conversation.id) {
                roundDoneConclusionBanner
            }

            if let notice = vm.contextCompressedNotice {
                HStack(spacing: 8) {
                    Image(systemName: "arrow.down.right.and.arrow.up.left")
                        .foregroundStyle(.blue)
                        .accessibilityHidden(true)
                    Text(notice)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Button("知道了") { vm.contextCompressedNotice = nil }
                        .font(.caption)
                        .buttonStyle(InteractiveGhostButtonStyle(tint: .blue, horizontalPadding: 7, verticalPadding: 3))
                        .accessibilityLabel("关闭上下文自动压缩提示")
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(Color.blue.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                .padding(.horizontal, 16)
                .padding(.top, 6)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }

            if let err = vm.errorMessage {
                InlineErrorBanner(message: err) {
                    vm.errorMessage = nil
                }
                .padding(.horizontal, 16)
                .padding(.top, 6)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }

            if conversation.isGroup && !vm.activeGroupMembers.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        Text("点名:")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        ForEach(vm.activeGroupMembers) { member in
                            let memberTint = AppTheme.agentTint(for: member.id, isOrchestrator: member.isOrchestrator)
                            Button {
                                vm.insertMention(agent: member)
                            } label: {
                                HStack(spacing: 4) {
                                    Image(systemName: member.avatar.isEmpty ? "brain.head.profile" : member.avatar)
                                        .font(.caption2)
                                        .foregroundStyle(memberTint)
                                    Text("@\(member.name)")
                                        .font(.caption)
                                        .foregroundStyle(.primary)
                                }
                            }
                            .buttonStyle(
                                InteractivePillButtonStyle(
                                    tint: memberTint,
                                    horizontalPadding: 9,
                                    verticalPadding: 4
                                )
                            )
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 1)
                }
                .padding(.top, 6)
            }

            if let replyMsg = vm.replyingToMessage {
                HStack(spacing: 8) {
                    Image(systemName: "arrowshape.turn.up.left.fill")
                        .font(.caption2)
                        .foregroundStyle(Color.accentColor)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("正在回复 \(vm.messageSenderDisplayName(replyMsg))")
                            .font(.caption.bold())
                            .foregroundStyle(Color.accentColor)
                        Text(vm.messageReplySnippet(replyMsg, maxLength: 90))
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                    Button {
                        vm.cancelReply()
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                    }
                    .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary))
                    .accessibilityLabel("取消回复")
                    .help("取消引用回复")
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 7)
                .background(Color.accentColor.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder(Color.accentColor.opacity(0.25), lineWidth: 0.75)
                )
                .padding(.horizontal, 16)
                .padding(.top, 6)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }

            if !vm.pendingAttachments.isEmpty || vm.uploadingAttachmentCount > 0 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(vm.pendingAttachments) { att in
                            pendingAttachmentChip(att)
                                .transition(reduceMotion ? .opacity : .scale(scale: 0.88).combined(with: .opacity))
                        }
                        if vm.uploadingAttachmentCount > 0 {
                            HStack(spacing: 6) {
                                RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .accentColor)
                                Text("正在添加 \(vm.uploadingAttachmentCount) 个附件…")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.accentColor.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                            .transition(reduceMotion ? .opacity : .scale(scale: 0.92).combined(with: .opacity))
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 1)
                }
                .padding(.top, 6)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }

            HStack(alignment: .bottom, spacing: 10) {
                Button {
                    openAttachmentPicker()
                } label: {
                    Image(systemName: "paperclip")
                        .font(.body.weight(.medium))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, hoverTint: .accentColor, size: 30))
                .padding(.bottom, 2)
                .accessibilityLabel("上传附件")
                .accessibilityHint("选择图片或文档附件，也可直接拖拽文件到聊天框")
                .help("选择图片或文档附件（也可直接拖拽文件到聊天框）")

                ChatComposerTextView(
                    text: $vm.draftText,
                    placeholder: composerPlaceholder,
                    isDropTargeted: $composerUI.isTextInputDropTargeted,
                    isFocused: $composerUI.isComposerFocused,
                    quickActions: composerQuickActions,
                    onDropAttachments: { items in
                        handleDroppedAttachments(items)
                    },
                    onSubmit: {
                        if !vm.isStreaming {
                            Task { await vm.sendMessage() }
                        }
                    }
                )
                .frame(minWidth: 0, maxWidth: .infinity)
                .background(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .fill(isComposerDropTargeted ? Color.accentColor.opacity(0.08) : Color(nsColor: .textBackgroundColor))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder(
                            isComposerDropTargeted
                                ? Color.accentColor
                                : (composerUI.isComposerFocused ? Color.accentColor.opacity(0.68) : Color.secondary.opacity(0.28)),
                            style: isComposerDropTargeted
                                ? StrokeStyle(lineWidth: 2, dash: [6, 3])
                                : StrokeStyle(lineWidth: composerUI.isComposerFocused ? 1.5 : 1)
                        )
                        .allowsHitTesting(false)
                )
                .shadow(
                    color: composerUI.isComposerFocused ? Color.accentColor.opacity(0.14) : .clear,
                    radius: 2.5
                )
                .animation(.easeOut(duration: 0.14), value: composerUI.isComposerFocused)

                Button {
                    if vm.isStreaming {
                        Task { await vm.stopStreaming() }
                    } else {
                        Task { await vm.sendMessage() }
                    }
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: vm.isStreaming ? "stop.circle.fill" : "paperplane.fill")
                            .contentTransition(.symbolEffect(.replace))
                        Text(vm.isStreaming ? (conversation.isGroup ? "停止全员" : "停止") : "发送")
                            .lineLimit(1)
                    }
                }
                .buttonStyle(
                    InteractiveActionButtonStyle(
                        variant: vm.isStreaming ? .destructive : .primary,
                        minWidth: 80
                    )
                )
                .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.isStreaming)
                .fixedSize()
                .padding(.bottom, 1)
                .accessibilityLabel(vm.isStreaming ? (conversation.isGroup ? "停止全员生成" : "停止生成") : "发送消息")
                .help(vm.isStreaming ? "停止生成 (⌘.)" : "发送消息 (Enter)")
                .disabled(
                    !vm.isStreaming &&
                    vm.draftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
                    vm.pendingAttachments.isEmpty
                )
            }
            .padding(.horizontal, 16)
            .padding(.top, 10)

            workspaceBar
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
        }
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.replyingToMessage?.id)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.pendingAttachments.map(\.id))
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.uploadingAttachmentCount > 0)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.contextCompressedNotice != nil)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.errorMessage != nil)
        .background(isComposerDropTargeted ? Color.accentColor.opacity(0.05) : Color.clear)
        .overlay {
            if isComposerDropTargeted {
                composerDropOverlay
            }
        }
        .contentShape(Rectangle())
        .contextMenu {
            chatBoxContextMenuItems
        }
        .onDrop(
            of: AttachmentDropSupport.supportedUTTypes,
            delegate: AttachmentDropDelegate(isTargeted: $composerUI.isComposerAreaDropTargeted) { items in
                handleDroppedAttachments(items)
            }
        )
    }

    private func pendingAttachmentChip(_ att: AttachmentModel) -> some View {
        HStack(spacing: 7) {
            if att.isImage {
                AttachmentImageView(
                    attachmentID: att.id,
                    fallbackLabel: "",
                    fixedWidth: 24,
                    fixedHeight: 24,
                    cornerRadius: AppTheme.Radius.xs,
                    contentMode: .fill,
                    showsFallbackLabel: false
                )
            } else {
                Image(systemName: att.symbolName)
                    .font(.caption)
                    .foregroundStyle(.tint)
                    .frame(width: 24, height: 24)
                    .background(Color.accentColor.opacity(0.12))
                    .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
            }

            VStack(alignment: .leading, spacing: 1) {
                Text(att.fileName)
                    .font(.caption.weight(.medium))
                    .lineLimit(1)
                    .frame(maxWidth: 160, alignment: .leading)
                Text(att.formattedSize)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }

            Button {
                vm.removePendingAttachment(att.id)
            } label: {
                Image(systemName: "xmark.circle.fill")
                    .font(.caption)
            }
            .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, isDestructive: true))
            .accessibilityLabel("移除附件 \(att.fileName)")
            .help("移除附件")
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 5)
        .background(Color.secondary.opacity(0.1), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
        )
    }

    private var composerDropOverlay: some View {
        ZStack {
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(Color.accentColor, style: StrokeStyle(lineWidth: 2, dash: [6, 4]))
                .padding(6)

            HStack(spacing: 8) {
                Image(systemName: "paperclip.badge.ellipsis")
                    .font(.body.weight(.semibold))
                    .foregroundStyle(Color.accentColor)
                Text("松开鼠标以添加附件到聊天框")
                    .font(.caption.weight(.semibold))
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 7)
            .background(.regularMaterial, in: Capsule())
            .overlay(
                Capsule()
                    .strokeBorder(Color.accentColor.opacity(0.45), lineWidth: 1)
            )
            .shadow(color: Color.black.opacity(0.08), radius: 6, y: 1)
        }
        .allowsHitTesting(false)
    }

    private var workspaceBar: some View {
        let customPath = conversation.workingDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasCustomWorkspace = !customPath.isEmpty
        let agentDefault = directAgent?.harnessConfig?.workingDir.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let defaultDisplay = agentDefault.isEmpty ? "默认 (~)" : "默认 (\(abbreviatedPath(agentDefault)))"

        return HStack(spacing: 6) {
            Button {
                openWorkspacePicker()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: hasCustomWorkspace ? "folder.fill" : "folder")
                        .font(.caption)
                        .foregroundStyle(hasCustomWorkspace ? Color.accentColor : Color.secondary)
                    Text("操作空间：\(hasCustomWorkspace ? abbreviatedPath(customPath) : defaultDisplay)")
                        .font(.caption)
                        .foregroundStyle(hasCustomWorkspace ? Color.primary : Color.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.system(size: 9))
                        .foregroundStyle(.tertiary)
                }
            }
            .buttonStyle(
                InteractivePillButtonStyle(
                    tint: .accentColor,
                    isEmphasized: hasCustomWorkspace,
                    cornerRadius: AppTheme.Radius.sm,
                    horizontalPadding: 8,
                    verticalPadding: 3
                )
            )
            .accessibilityLabel(
                hasCustomWorkspace
                    ? "更改对话操作空间，当前为 \(abbreviatedPath(customPath))"
                    : "设置对话专属操作空间，当前为 \(defaultDisplay)"
            )
            .help(
                hasCustomWorkspace
                    ? "当前对话本地操作空间：\(customPath)\n点击更换文件夹"
                    : "为当前对话指定独立的本地操作空间目录（当前使用\(defaultDisplay)）"
            )

            if hasCustomWorkspace {
                Button {
                    NSWorkspace.shared.open(URL(fileURLWithPath: customPath))
                } label: {
                    Image(systemName: "arrow.up.forward.square")
                        .font(.caption)
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, hoverTint: .accentColor))
                .accessibilityLabel("在 Finder 中打开当前操作空间")
                .help("在 Finder 中打开当前操作空间")

                Button {
                    Task { await vm.updateConversationWorkingDir("") }
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.caption)
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, isDestructive: true))
                .accessibilityLabel("清除自定义操作空间")
                .help("清除自定义目录，恢复默认操作空间")
            }

            Spacer(minLength: 8)

            conversationTokenUsagePill

            contextStrengthPill
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
    }

    private var conversationTokenUsagePill: some View {
        let usage = vm.currentConversationTokenUsage
        let tint: Color = usage.isLive ? .green : .accentColor

        return Button {
            composerUI.showTokenUsagePopover.toggle()
        } label: {
            HStack(spacing: 5) {
                if usage.isLive {
                    PulsingDotIndicator(color: .green, size: 6)
                } else {
                    Image(systemName: "chart.bar.xaxis")
                        .font(.system(size: 10))
                        .foregroundStyle(.secondary)
                }

                Text("入 \(TokenNumberFormatter.compact(usage.inputTokens))")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.blue)
                Text("·")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                Text("出 \(TokenNumberFormatter.compact(usage.outputTokens))")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.purple)
                Text("·")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                Text("总 \(TokenNumberFormatter.compact(usage.totalTokens))")
                    .font(.caption2.weight(.semibold).monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.primary)
            }
        }
        .buttonStyle(
            InteractivePillButtonStyle(
                tint: tint,
                isEmphasized: usage.isLive,
                cornerRadius: AppTheme.Radius.sm,
                horizontalPadding: 8,
                verticalPadding: 3
            )
        )
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityLabel("当前对话 Token 用量：输入 \(usage.inputTokens)，输出 \(usage.outputTokens)，总和 \(usage.totalTokens)")
        .help("当前对话累计 Token 用量\n输入：\(TokenNumberFormatter.exact(usage.inputTokens))\n输出：\(TokenNumberFormatter.exact(usage.outputTokens))\n总和：\(TokenNumberFormatter.exact(usage.totalTokens))\n点击查看明细与每日统计")
        .popover(isPresented: $composerUI.showTokenUsagePopover, arrowEdge: .top) {
            conversationTokenUsagePopover
        }
    }

    private var conversationTokenUsagePopover: some View {
        let usage = vm.currentConversationTokenUsage
        let today = vm.effectiveTodayTokenUsage
        let inputRatio: Double = usage.totalTokens > 0
            ? min(1, max(0, Double(usage.inputTokens) / Double(usage.totalTokens)))
            : 0.5

        return VStack(alignment: .leading, spacing: 12) {
            HStack {
                Label("本对话实时 Token 用量", systemImage: "chart.bar.xaxis")
                    .font(.headline)
                Spacer()
                if usage.isLive {
                    StatusPill(text: "实时统计中", color: .green)
                }
            }

            VStack(spacing: 7) {
                HStack {
                    Label("输入 Token (Input)", systemImage: "arrow.up.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.blue)
                    Spacer()
                    Text(TokenNumberFormatter.exact(usage.inputTokens))
                        .font(.callout.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.blue)
                }
                HStack {
                    Label("输出 Token (Output)", systemImage: "arrow.down.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.purple)
                    Spacer()
                    Text(TokenNumberFormatter.exact(usage.outputTokens))
                        .font(.callout.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.purple)
                }
                Divider()
                HStack {
                    Text("对话总计 (Total)")
                        .font(.caption.weight(.semibold))
                    Spacer()
                    Text(TokenNumberFormatter.exact(usage.totalTokens))
                        .font(.headline.monospacedDigit())
                }

                if usage.totalTokens > 0 {
                    GeometryReader { geo in
                        HStack(spacing: 1) {
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Color.blue.opacity(0.75))
                                .frame(width: max(3, geo.size.width * inputRatio))
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Color.purple.opacity(0.75))
                                .frame(maxWidth: .infinity)
                        }
                    }
                    .frame(height: 5)
                    .padding(.top, 2)
                }

                HStack {
                    Text("LLM 调用次数")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text(
                        usage.estimatedCalls > 0
                            ? "\(usage.callCount) 次（含 \(usage.estimatedCalls) 次估算）"
                            : "\(usage.callCount) 次（模型接口实测）"
                    )
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.secondary)
                }
            }
            .padding(10)
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

            VStack(alignment: .leading, spacing: 5) {
                HStack {
                    Text("今日全局总消耗（\(ThinkTankViewModel.localTodayKey())）")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text(TokenNumberFormatter.exact(today.totalTokens))
                        .font(.caption.bold().monospacedDigit())
                }
                HStack(spacing: 10) {
                    Text("输入 \(TokenNumberFormatter.exact(today.inputTokens))")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.blue)
                    Text("输出 \(TokenNumberFormatter.exact(today.outputTokens))")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.purple)
                    Spacer()
                    Text("\(today.callCount) 次调用")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
            }
            .padding(10)
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

            Button {
                composerUI.showTokenUsagePopover = false
                vm.openTokenUsageDashboard()
            } label: {
                Label("打开完整用量统计面板", systemImage: "chart.bar.xaxis")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small, fullWidth: true))
        }
        .padding(14)
        .frame(width: 310)
    }

    private func contextStrengthColor(_ level: ContextStrengthLevel) -> Color {
        switch level {
        case .low: return .green
        case .medium: return .orange
        case .high: return .red
        }
    }

    private func formatCompactNumber(_ n: Int) -> String {
        if n >= 1_000_000 {
            let v = Double(n) / 1_000_000.0
            return v == v.rounded() ? String(format: "%.0fM", v) : String(format: "%.1fM", v)
        }
        if n >= 1000 {
            let v = Double(n) / 1000.0
            return v == v.rounded() ? String(format: "%.0fk", v) : String(format: "%.1fk", v)
        }
        return "\(n)"
    }

    private var contextStrengthPill: some View {
        let metrics = vm.currentContextMetrics
        let tint = contextStrengthColor(metrics.level)

        return Button {
            composerUI.draftMaxContextTokens = vm.contextMaxTokens
            composerUI.draftSummaryThreshold = vm.contextSummaryThreshold
            composerUI.draftCharThreshold = vm.contextCharThreshold
            composerUI.draftKeepRecentWindow = vm.contextKeepRecentWindow
            composerUI.showClearSummaryConfirm = false
            composerUI.showContextPopover.toggle()
        } label: {
            HStack(spacing: 6) {
                Circle()
                    .fill(tint)
                    .frame(width: 6, height: 6)

                Text("上下文 \(metrics.percent)%")
                    .font(.caption.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.primary)

                ZStack(alignment: .leading) {
                    Capsule()
                        .fill(Color.secondary.opacity(0.18))
                        .frame(width: 44, height: 5)
                    Capsule()
                        .fill(tint)
                        .frame(width: max(4, 44 * metrics.clampedRatio), height: 5)
                        .animation(reduceMotion ? .linear(duration: 0.12) : .smooth(duration: 0.25), value: metrics.clampedRatio)
                        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: metrics.level)
                }

                Text("\(metrics.uncompressedMessageCount)/\(metrics.summaryThreshold)条 · ~\(formatCompactNumber(metrics.estimatedTokens)) / \(formatCompactNumber(metrics.maxContextTokens)) tok")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)

                if vm.isCompactingContext {
                    RotatingArcSpinner(size: 11, lineWidth: 1.6, tint: tint)
                } else {
                    Image(systemName: "slider.horizontal.3")
                        .font(.system(size: 10))
                        .foregroundStyle(.secondary)
                }
            }
        }
        .buttonStyle(
            InteractivePillButtonStyle(
                tint: tint,
                isEmphasized: metrics.level != .low,
                cornerRadius: AppTheme.Radius.sm,
                horizontalPadding: 8,
                verticalPadding: 3,
                fillOpacity: metrics.level == .low ? 0.08 : 0.13,
                borderOpacity: 0.32
            )
        )
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityLabel("上下文强度 \(metrics.percent)%，点击控制上下文窗口")
        .help("当前对话上下文强度：\(metrics.percent)%（\(metrics.level.label)）\n已用估算 Token：~\(formatCompactNumber(metrics.estimatedTokens)) / \(formatCompactNumber(metrics.maxContextTokens)) tok\n未压缩消息：\(metrics.uncompressedMessageCount)/\(metrics.summaryThreshold) 条，活跃字数：\(metrics.activeCharCount)/\(metrics.charThreshold) 字\n点击调整上下文窗口或手动压缩")
        .popover(isPresented: $composerUI.showContextPopover, arrowEdge: .top) {
            contextControlPopover(metrics: metrics)
        }
    }

    private func contextControlPopover(metrics: ConversationContextMetrics) -> some View {
        let tint = contextStrengthColor(metrics.level)
        let presets: [(title: String, maxTokens: Int, msg: Int, chars: Int, keep: Int)] = [
            ("紧凑 64K", 64_000, 40, 200_000, 10),
            ("均衡 128K", 128_000, 80, 400_000, 20),
            ("标准 300K", 300_000, 160, 500_000, 40),
            ("超大 500K", 500_000, 300, 1_000_000, 60)
        ]

        return VStack(alignment: .leading, spacing: 12) {
            HStack {
                Label("上下文窗口控制", systemImage: "gauge.with.needle")
                    .font(.headline)
                Spacer()
                StatusPill(text: "\(metrics.percent)% · \(metrics.level.label)", color: tint)
            }

            ProgressView(value: metrics.clampedRatio)
                .tint(tint)

            VStack(spacing: 6) {
                HStack {
                    Text("活跃未压缩消息")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text("\(metrics.uncompressedMessageCount) / \(metrics.summaryThreshold) 条")
                        .font(.caption.monospacedDigit())
                }
                HStack {
                    Text("上下文 Token 估算 / 预算")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text("~\(formatCompactNumber(metrics.estimatedTokens)) / \(formatCompactNumber(metrics.maxContextTokens)) tok")
                        .font(.caption.monospacedDigit())
                }
                HStack {
                    Text("活跃字符")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text("\(metrics.activeCharCount) / \(metrics.charThreshold) 字")
                        .font(.caption.monospacedDigit())
                }
                HStack {
                    Text("已压缩历史消息")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text(metrics.compressedMessageCount > 0 ? "\(metrics.compressedMessageCount) 条（摘要 \(metrics.summaryCharCount) 字）" : "暂无")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(metrics.compressedMessageCount > 0 ? .primary : .secondary)
                }
            }
            .padding(10)
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

            HStack(spacing: 8) {
                AsyncActionButton(
                    isLoading: vm.isCompactingContext,
                    loadingTitle: "压缩中…",
                    spinnerTint: .white,
                    isDisabled: !metrics.canCompactNow
                ) {
                    Task { await vm.compactCurrentConversation() }
                } label: {
                    Label("立即压缩上下文", systemImage: "arrow.down.right.and.arrow.up.left")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small, fullWidth: true))

                if metrics.hasRollingSummary {
                    Button(role: .destructive) {
                        composerUI.showClearSummaryConfirm = true
                    } label: {
                        Label("清空摘要", systemImage: "trash")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .small))
                    .disabled(vm.isCompactingContext)
                }
            }

            // Explicit confirmation before clearing rolling summary (F1)
            if composerUI.showClearSummaryConfirm {
                HStack(spacing: 8) {
                    Text("确认清空早期摘要？此操作不可撤销")
                        .font(.caption)
                        .foregroundStyle(.red)
                    Spacer()
                    Button("取消") {
                        composerUI.showClearSummaryConfirm = false
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .mini))
                    Button("确认清空", role: .destructive) {
                        composerUI.showClearSummaryConfirm = false
                        Task { await vm.clearCurrentRollingSummary() }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .destructive, controlSize: .mini))
                }
                .padding(8)
                .background(Color.red.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder(Color.red.opacity(0.3), lineWidth: 1)
                )
            }

            Divider()

            VStack(alignment: .leading, spacing: 8) {
                Text("窗口预算预设")
                    .font(.caption.bold())
                    .foregroundStyle(.secondary)

                HStack(spacing: 6) {
                    ForEach(presets, id: \.title) { p in
                        let isSelected = composerUI.draftMaxContextTokens == p.maxTokens &&
                            composerUI.draftSummaryThreshold == p.msg &&
                            composerUI.draftCharThreshold == p.chars &&
                            composerUI.draftKeepRecentWindow == p.keep
                        Button {
                            composerUI.draftMaxContextTokens = p.maxTokens
                            composerUI.draftSummaryThreshold = p.msg
                            composerUI.draftCharThreshold = p.chars
                            composerUI.draftKeepRecentWindow = p.keep
                        } label: {
                            Text(p.title)
                                .font(.caption.weight(isSelected ? .semibold : .regular))
                                .foregroundStyle(isSelected ? Color.accentColor : Color.primary)
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(
                            InteractivePillButtonStyle(
                                tint: .accentColor,
                                isEmphasized: isSelected,
                                cornerRadius: AppTheme.Radius.sm,
                                horizontalPadding: 6,
                                verticalPadding: 4
                            )
                        )
                    }
                }

                VStack(spacing: 6) {
                    Stepper(value: $composerUI.draftMaxContextTokens, in: 16_000...2_000_000, step: 16_000) {
                        HStack {
                            Text("上下文 Token 预算")
                                .font(.caption)
                            Spacer()
                            Text("\(composerUI.draftMaxContextTokens / 1000)k tok")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $composerUI.draftSummaryThreshold, in: 4...1000, step: 4) {
                        HStack {
                            Text("自动压缩消息阈值")
                                .font(.caption)
                            Spacer()
                            Text("\(composerUI.draftSummaryThreshold) 条")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $composerUI.draftCharThreshold, in: 2000...2_000_000, step: 4000) {
                        HStack {
                            Text("自动压缩字符预算")
                                .font(.caption)
                            Spacer()
                            Text("\(composerUI.draftCharThreshold) 字")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $composerUI.draftKeepRecentWindow, in: 2...max(2, min(400, composerUI.draftSummaryThreshold - 1)), step: 2) {
                        HStack {
                            Text("压缩后保留最近")
                                .font(.caption)
                            Spacer()
                            Text("\(min(composerUI.draftKeepRecentWindow, max(2, composerUI.draftSummaryThreshold - 1))) 条")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }
                }
                .controlSize(.small)

                HStack {
                    Text("超出阈值后自动将早期对话压缩为摘要")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Button("应用设置") {
                        let keep = min(composerUI.draftKeepRecentWindow, max(2, composerUI.draftSummaryThreshold - 1))
                        composerUI.draftKeepRecentWindow = keep
                        Task {
                            _ = await vm.saveContextPolicy(
                                maxContextTokens: composerUI.draftMaxContextTokens,
                                summaryThreshold: composerUI.draftSummaryThreshold,
                                charThreshold: composerUI.draftCharThreshold,
                                keepRecentWindow: keep
                            )
                        }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                    .disabled(
                        composerUI.draftMaxContextTokens == vm.contextMaxTokens &&
                        composerUI.draftSummaryThreshold == vm.contextSummaryThreshold &&
                        composerUI.draftCharThreshold == vm.contextCharThreshold &&
                        min(composerUI.draftKeepRecentWindow, max(2, composerUI.draftSummaryThreshold - 1)) == vm.contextKeepRecentWindow
                    )
                }
            }
        }
        .padding(14)
        .frame(width: 350)
    }

    private func abbreviatedPath(_ path: String) -> String {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        if path == home { return "~" }
        if path.hasPrefix(home + "/") {
            return "~" + path.dropFirst(home.count)
        }
        return path
    }

    private func openWorkspacePicker() {
        let panel = NSOpenPanel()
        panel.title = "选择当前对话的本地操作空间"
        panel.prompt = "选择目录"
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = true

        let existing = conversation.workingDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let fallback = directAgent?.harnessConfig?.workingDir.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let initialPath = !existing.isEmpty ? existing : fallback
        if !initialPath.isEmpty {
            let expanded = (initialPath as NSString).expandingTildeInPath
            var isDir: ObjCBool = false
            if FileManager.default.fileExists(atPath: expanded, isDirectory: &isDir), isDir.boolValue {
                panel.directoryURL = URL(fileURLWithPath: expanded)
            }
        }

        if panel.runModal() == .OK, let url = panel.url {
            Task { await vm.updateConversationWorkingDir(url.path) }
        }
    }

    private func openAttachmentPicker() {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.image, .pdf, .text, .plainText, .json, .sourceCode, .audio]
        if panel.runModal() == .OK {
            let urls = panel.urls
            Task { await vm.uploadFiles(urls) }
        }
    }

    private var emptyStateDescription: String {
        if conversation.isGroup {
            switch conversation.groupMode {
            case "mention":
                return "当前为 @点名模式，点击下方 @成员名 指定专家回答，也可直接拖拽附件到聊天框。"
            case "moderator":
                if let modName = vm.moderatorAgentName(for: conversation) {
                    return "当前由「\(modName)」担任总控主持人：发送目标后将自动匹配最相关专家并行作答，并由总控输出最终汇总。"
                }
                return "当前为主持人模式，将依据专家声明的技能自动分诊最相关的专家回答。"
            case "round_robin":
                return "当前为轮流辩论模式（最多 \(conversation.maxRounds) 轮），群成员将按序依次发言并互见前序观点。"
            default:
                return "当前为广播并发模式，发送消息后所有成员将同时并行研判并共享上下文，支持拖拽附件到聊天框。"
            }
        }
        guard let agent = directAgent else {
            return "支持拖拽文件到聊天框或点击左下角曲别针添加附件。"
        }
        if agent.isOrchestrator {
            return "总控 Agent 已就绪：发送被测服务地址、接口文档或仓库路径，总控将通过 A2A 协议调度各专家并行/分阶段执行并输出质量报告。"
        }
        if !agent.skills.isEmpty {
            let skillList = agent.skills.map { $0.name.isEmpty ? $0.id : $0.name }.joined(separator: "、")
            return "擅长能力：\(skillList)。\(agent.description)"
        }
        if agent.isHarnessEnabled {
            return "已启用本机操作能力：可直接执行终端命令、读写本地文件或操控桌面。写入与高危操作会在输入框上方弹出确认卡片。"
        }
        return "支持拖拽文件到聊天框或点击左下角曲别针添加图片或文档附件，对话会自动沉淀长期记忆。"
    }

    private func handleDroppedAttachments(_ items: [DroppedAttachment]) {
        guard !items.isEmpty else { return }
        Task { await vm.uploadDroppedAttachments(items) }
    }
}

// MARK: - Message Bubble View (Rich Markdown + Hover Actions + Stable Agent Identity Tint)

@MainActor
private final class MessageBubbleUIState: ObservableObject {
    @Published var isHovered: Bool = false
}

// MARK: - Clickable Non-Image Attachment Chip

@MainActor
private final class AttachmentChipDownloadState: ObservableObject {
    @Published var isDownloading: Bool = false
}

private struct AttachmentFileChipButton: View {
    let filePart: MessageFilePart

    @Environment(\.openURL) private var openURL
    @Environment(\.conversationLinkToastSink) private var toastSink
    @StateObject private var downloadState = AttachmentChipDownloadState()

    private var isDownloading: Bool { downloadState.isDownloading }

    private var displayName: String {
        let name = (filePart.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? "附件" : name
    }

    var body: some View {
        Button {
            handleTap()
        } label: {
            HStack(spacing: 6) {
                if isDownloading {
                    RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .secondary)
                } else {
                    Image(systemName: "doc.text.fill")
                        .foregroundStyle(.tint)
                }
                Text(displayName)
                    .font(.caption)
            }
        }
        .buttonStyle(
            InteractivePillButtonStyle(
                tint: .accentColor,
                cornerRadius: AppTheme.Radius.md,
                horizontalPadding: 10,
                verticalPadding: 6
            )
        )
        .disabled(isDownloading)
        .help("单击打开附件（按住 ⌥ 单击在 Finder 中定位）")
        .accessibilityLabel("打开附件 \(displayName)")
    }

    private func handleTap() {
        guard !isDownloading else { return }
        if let attachmentID = filePart.attachmentID, !attachmentID.isEmpty {
            downloadState.isDownloading = true
            Task { @MainActor in
                defer { downloadState.isDownloading = false }
                do {
                    let localURL = try await AttachmentFileService.shared.localFileURL(
                        for: attachmentID,
                        fileName: filePart.name
                    )
                    openURL(localURL)
                } catch {
                    toastSink.show(
                        .error,
                        "无法打开附件「\(displayName)」：\(error.localizedDescription)",
                        nil,
                        4.0,
                        nil
                    )
                }
            }
            return
        }

        if let uri = filePart.uri?.trimmingCharacters(in: .whitespacesAndNewlines),
           !uri.isEmpty,
           let url = URL(string: uri),
           let scheme = url.scheme?.lowercased(),
           scheme == "http" || scheme == "https" || scheme == "file" {
            openURL(url)
            return
        }

        toastSink.show(.warning, "该附件缺少可打开的地址", nil, 4.0, nil)
    }
}

struct MessageBubbleView: View, Equatable {
    let message: MessageModel
    let agentName: String
    let agentAvatar: String
    let agentTint: Color
    let isGroupConversation: Bool
    let isLatestMessage: Bool
    let isWaitingForPreviousMember: Bool
    let usesFrostedBubbles: Bool
    let taskStartedAt: Date?
    let isCopied: Bool
    let isCollapsed: Bool
    let isAutoCompressed: Bool
    let isAutoCompressBypassed: Bool
    let isDecoding: Bool
    let decodingVisibleBlockLimit: Int?
    let isSummaryExpanded: Bool
    let highlightQuery: String
    let isSearchHighlighted: Bool
    let workingDir: String
    let resolvingApprovalIDs: Set<String>
    let onApproveTool: (String) -> Void
    let onApproveSessionTool: (String) -> Void
    let onRejectTool: (String) -> Void
    let onCopy: () -> Void
    let onBranchFromHere: () -> Void
    let onReply: () -> Void
    let onAvatarTap: () -> Void
    let onToggleCollapse: () -> Void
    let onToggleAutoCompressBypass: () -> Void
    let onToggleSummaryExpanded: () -> Void
    let onFinishDecoding: () -> Void
    let onResumeCheckpoint: () -> Void

    /// Value-only equality lets SwiftUI skip body evaluation for unchanged historical messages
    /// while another message in the conversation is actively streaming.
    nonisolated static func == (lhs: MessageBubbleView, rhs: MessageBubbleView) -> Bool {
        lhs.message.id == rhs.message.id
            && lhs.message.contentVersion == rhs.message.contentVersion
            && lhs.message.status == rhs.message.status
            && lhs.message.errorMessage == rhs.message.errorMessage
            && lhs.message.latencyMS == rhs.message.latencyMS
            && lhs.message.displayText.utf8.count == rhs.message.displayText.utf8.count
            && lhs.message.partsJSON.utf8.count == rhs.message.partsJSON.utf8.count
            && lhs.message.displayText == rhs.message.displayText
            && lhs.message.partsJSON == rhs.message.partsJSON
            && lhs.agentName == rhs.agentName
            && lhs.agentAvatar == rhs.agentAvatar
            && lhs.isGroupConversation == rhs.isGroupConversation
            && lhs.isLatestMessage == rhs.isLatestMessage
            && lhs.isWaitingForPreviousMember == rhs.isWaitingForPreviousMember
            && lhs.usesFrostedBubbles == rhs.usesFrostedBubbles
            && lhs.taskStartedAt == rhs.taskStartedAt
            && lhs.isCopied == rhs.isCopied
            && lhs.isCollapsed == rhs.isCollapsed
            && lhs.isAutoCompressed == rhs.isAutoCompressed
            && lhs.isAutoCompressBypassed == rhs.isAutoCompressBypassed
            && lhs.isDecoding == rhs.isDecoding
            && lhs.decodingVisibleBlockLimit == rhs.decodingVisibleBlockLimit
            && lhs.isSummaryExpanded == rhs.isSummaryExpanded
            && lhs.highlightQuery == rhs.highlightQuery
            && lhs.isSearchHighlighted == rhs.isSearchHighlighted
            && lhs.workingDir == rhs.workingDir
            && lhs.resolvingApprovalIDs == rhs.resolvingApprovalIDs
    }

    @StateObject private var ui = MessageBubbleUIState()
    @StateObject private var summaryCopyUI = CopyFeedbackUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var isUser: Bool {
        message.senderType == "user"
    }

    /// Direct-chat AI replies render on an open reading canvas (no muddy gray outer box)
    /// unless a custom image/aurora wallpaper requires frosted card contrast.
    private var usesOpenCanvasStyle: Bool {
        !isUser && !isGroupConversation && !usesFrostedBubbles
    }

    private var summaryAccent: Color {
        isGroupConversation ? agentTint : Color.accentColor
    }

    private var canShowActionBar: Bool {
        !isCollapsed && !isAutoCompressed && !message.isProcessing
    }

    private var shouldShowActionBarSubtle: Bool {
        isLatestMessage && !isUser
    }

    private var actionBarOpacity: Double {
        if ui.isHovered || isCopied { return 1.0 }
        if shouldShowActionBarSubtle { return 0.62 }
        return 0.0
    }

    private var canToggleBackToSummary: Bool {
        !isUser && !isCollapsed && !isAutoCompressed && isAutoCompressBypassed && message.isProcessing
    }

    private func canShowRetainedSummaryToggle(summary: AgentMessageSummary) -> Bool {
        !isUser && !isCollapsed && !isAutoCompressed && !message.isProcessing && !isDecoding && message.status != "failed" && summary.hasSubstantiveContent
    }

    var body: some View {
        let summary = message.messageSummary

        HStack(alignment: .top, spacing: 12) {
            if isUser {
                Spacer(minLength: 56)
            } else {
                Button {
                    onAvatarTap()
                } label: {
                    Image(systemName: agentAvatar)
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(agentTint)
                        .frame(width: 28, height: 28)
                        .background(agentTint.opacity(0.12), in: Circle())
                        .overlay(
                            Circle()
                                .strokeBorder(agentTint.opacity(0.22), lineWidth: 0.75)
                        )
                }
                .buttonStyle(InteractiveAvatarButtonStyle(tint: agentTint))
                .padding(.top, 1)
                .accessibilityLabel(isGroupConversation ? "点击进入与 \(agentName) 的私聊" : "点击查看 \(agentName) 的简介")
                .help(isGroupConversation ? "点击进入与 \(agentName) 的私聊" : "点击查看 \(agentName) 的简介")
            }

            VStack(alignment: isUser ? .trailing : .leading, spacing: usesOpenCanvasStyle ? 6 : 7) {
                headerRow(summary: summary)

                if isCollapsed {
                    collapsedMessageCard(summary: summary)
                } else if isWaitingForPreviousMember {
                    waitingForPreviousMemberCard
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.98, anchor: .topLeading)))
                } else if isAutoCompressed {
                    autoCompressedSummaryCard(summary: summary)
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.98, anchor: .topLeading)))
                } else {
                    if isSummaryExpanded && canShowRetainedSummaryToggle(summary: summary) {
                        completedSummaryCard(summary: summary)
                            .transition(reduceMotion ? .opacity : .opacity.combined(with: .move(edge: .top)))
                    }
                    expandedMessageContent
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .move(edge: .top)))
                }

                // Unified action bar: gently visible on latest AI reply, hover-revealed on historical messages
                if canShowActionBar {
                    messageActionBar
                }
            }
            .frame(
                maxWidth: isUser ? AppTheme.Layout.userBubbleMaxWidth : AppTheme.Layout.bubbleMaxWidth,
                alignment: isUser ? .trailing : .leading
            )
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isAutoCompressed)
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isSummaryExpanded)

            if !isUser {
                Spacer(minLength: 36)
            }
        }
        .contentShape(Rectangle())
        .onHover { hovering in
            ui.isHovered = hovering
        }
        .accessibilityAction(named: "复制消息内容") {
            if !message.displayText.isEmpty { onCopy() }
        }
        .accessibilityAction(named: "引用回复") {
            onReply()
        }
        .accessibilityAction(named: isCollapsed ? "展开消息" : "收起消息") {
            onToggleCollapse()
        }
        .accessibilityAction(named: isGroupConversation ? "转私聊新对话" : "从此新建分支对话") {
            onBranchFromHere()
        }
    }

    private var messageActionBar: some View {
        HStack(spacing: 2) {
            if !message.displayText.isEmpty {
                Button {
                    onCopy()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: isCopied ? "checkmark" : "doc.on.doc")
                            .font(.system(size: 11, weight: .medium))
                            .symbolRenderingMode(.hierarchical)
                            .contentTransition(.symbolEffect(.replace))
                            .symbolEffect(.bounce, value: isCopied)
                        Text(isCopied ? "已复制" : "复制")
                            .font(.system(size: 11.5, weight: .medium))
                    }
                }
                .buttonStyle(
                    InteractiveGhostButtonStyle(
                        tint: isCopied ? .green : .primary,
                        horizontalPadding: 7,
                        verticalPadding: 4,
                        isActive: isCopied,
                        activeFill: Color.green.opacity(0.12)
                    )
                )
                .accessibilityLabel(isCopied ? "已复制消息内容" : "复制消息内容")
                .help("复制此消息文本")
            }

            Button {
                onReply()
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "arrow.turn.up.left")
                        .font(.system(size: 11, weight: .medium))
                        .symbolRenderingMode(.hierarchical)
                    Text("回复")
                        .font(.system(size: 11.5, weight: .medium))
                }
            }
            .buttonStyle(InteractiveGhostButtonStyle(horizontalPadding: 7, verticalPadding: 4))
            .accessibilityLabel("引用此消息进行回复")
            .help("引用此消息进行回复")

            Rectangle()
                .fill(AppTheme.Border.hairline)
                .frame(width: 1, height: 11)
                .padding(.horizontal, 3)
                .accessibilityHidden(true)

            Button {
                onBranchFromHere()
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "arrow.triangle.branch")
                        .font(.system(size: 11, weight: .medium))
                        .symbolRenderingMode(.hierarchical)
                    Text(isGroupConversation ? "转私聊" : "新建分支")
                        .font(.system(size: 11.5, weight: .medium))
                }
            }
            .buttonStyle(InteractiveGhostButtonStyle(horizontalPadding: 7, verticalPadding: 4))
            .accessibilityLabel(isGroupConversation ? "从此位置转入私聊新对话" : "从此位置新建分支对话")
            .help(isGroupConversation ? "从此位置开启与该专家的私聊新对话" : "从此位置创建新的分支对话")

            Button {
                onToggleCollapse()
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "chevron.up")
                        .font(.system(size: 10.5, weight: .semibold))
                        .symbolRenderingMode(.hierarchical)
                    Text("收起")
                        .font(.system(size: 11.5, weight: .medium))
                }
            }
            .buttonStyle(InteractiveGhostButtonStyle(horizontalPadding: 7, verticalPadding: 4))
            .accessibilityLabel("收起此条对话")
            .help("收起此条对话以减少页面长度")
        }
        .padding(.horizontal, 4)
        .padding(.vertical, 2)
        .background(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md, style: .continuous)
                .fill(ui.isHovered ? AppTheme.Surface.actionBar : Color.clear)
        )
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md, style: .continuous)
                .strokeBorder(ui.isHovered ? AppTheme.Border.hairline : Color.clear, lineWidth: 0.75)
        )
        .padding(.leading, isUser ? 0 : -4)
        .padding(.top, usesOpenCanvasStyle ? 4 : 1)
        .opacity(actionBarOpacity)
        .allowsHitTesting(ui.isHovered || isCopied || shouldShowActionBarSubtle)
        .animation(AppTheme.Motion.hover, value: ui.isHovered)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isCopied)
    }

    private func headerRow(summary: AgentMessageSummary) -> some View {
        HStack(spacing: 6) {
            Text(isUser ? "我" : agentName)
                .font(.system(size: 12.5, weight: .semibold))
                .foregroundStyle(isUser ? Color.secondary : (isGroupConversation ? agentTint : Color.primary.opacity(0.84)))

            if isWaitingForPreviousMember {
                PulsingTypingIndicator(tint: .secondary, dotSize: 4)
                StatusPill(text: "等待中", color: .secondary, icon: "clock")
            } else if message.status == "streaming" {
                RotatingArcSpinner(size: 11, lineWidth: 1.6, tint: summaryAccent)
            } else if message.status == "canceled" {
                Text("已停止")
                    .font(.caption2)
                    .foregroundStyle(.orange)
            } else if message.status == "timed_out" {
                StatusPill(text: "超时兜底 · 可继续", color: .orange, icon: "clock.badge.exclamationmark")
            } else if message.status == "failed" {
                Text("失败")
                    .font(.caption2)
                    .foregroundStyle(.red)
            } else if message.status == "input_required" {
                StatusPill(text: "需要补充信息", color: .blue)
            }

            if !isWaitingForPreviousMember, message.isProcessing, let startedAt = taskStartedAt {
                LiveMessageElapsedBadge(startedAt: startedAt, accentColor: summaryAccent)
            } else if let ms = message.latencyMS, ms > 0 {
                Text(TaskDurationFormatter.finalString(latencyMS: ms))
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.tertiary)
            }

            if isWaitingForPreviousMember {
                EmptyView()
            } else if isAutoCompressed {
                StatusPill(
                    text: "摘要压缩中",
                    color: summaryAccent,
                    icon: "arrow.down.right.and.arrow.up.left"
                )
            } else if isDecoding {
                Button {
                    onFinishDecoding()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "waveform")
                            .font(.system(size: 10, weight: .semibold))
                            .symbolEffect(.variableColor.iterative, isActive: !reduceMotion)
                        Text("解码输出中…")
                            .font(.caption.weight(.medium))
                    }
                    .foregroundStyle(summaryAccent)
                }
                .buttonStyle(
                    InteractivePillButtonStyle(
                        tint: summaryAccent,
                        isEmphasized: true,
                        horizontalPadding: 7,
                        verticalPadding: 2
                    )
                )
                .accessibilityLabel("正在将摘要解码为对话，点击立即完整展示")
                .help("正在将摘要解码为正常对话（点击立即完整展示）")
            } else if canToggleBackToSummary {
                Button {
                    onToggleAutoCompressBypass()
                } label: {
                    Label("返回摘要", systemImage: "arrow.down.right.and.arrow.up.left")
                        .font(.caption)
                }
                .buttonStyle(InteractiveGhostButtonStyle(tint: summaryAccent, defaultForeground: summaryAccent, horizontalPadding: 6, verticalPadding: 2))
                .help("返回实时压缩摘要卡片")
            } else if canShowRetainedSummaryToggle(summary: summary) {
                Button {
                    onToggleSummaryExpanded()
                } label: {
                    HStack(spacing: 3) {
                        Image(systemName: "text.quote")
                            .font(.system(size: 9, weight: .semibold))
                        Text("摘要")
                            .font(.caption2.weight(.medium))
                        Image(systemName: "chevron.down")
                            .font(.system(size: 8, weight: .semibold))
                            .rotationEffect(.degrees(isSummaryExpanded ? 180 : 0))
                    }
                    .foregroundStyle(isSummaryExpanded ? summaryAccent : Color.secondary)
                }
                .buttonStyle(
                    InteractivePillButtonStyle(
                        tint: summaryAccent,
                        isEmphasized: isSummaryExpanded,
                        horizontalPadding: 7,
                        verticalPadding: 2
                    )
                )
                .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isSummaryExpanded)
                .accessibilityLabel(isSummaryExpanded ? "收起此条消息的压缩摘要" : "展开此条消息的压缩摘要")
                .help(isSummaryExpanded ? "收起压缩摘要" : "展开查看该 Agent 的压缩摘要")
            }
        }
    }

    private func collapsedMessageCard(summary: AgentMessageSummary) -> some View {
        Button {
            onToggleCollapse()
        } label: {
            CollapsedMessageCardContent(
                previewText: message.collapsedPreviewText,
                summary: summary,
                accentTint: isUser ? .accentColor : agentTint
            )
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: isUser ? .accentColor : agentTint,
                cornerRadius: AppTheme.Radius.lg,
                baseFill: isUser ? Color.accentColor.opacity(0.10) : AppTheme.subtleFill
            )
        )
        .accessibilityLabel("已收起的对话：\(message.collapsedPreviewText)，点击展开")
        .help("点击展开此条对话")
    }

    private var waitingForPreviousMemberCard: some View {
        HStack(alignment: .center, spacing: 10) {
            PulsingTypingIndicator(tint: .secondary, dotSize: 5)

            VStack(alignment: .leading, spacing: 2) {
                Text("等待上一成员回答中")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.primary)
                Text("轮流辩论按序发言，轮到该成员后将自动展示回答")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }

            Spacer(minLength: 6)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.85)
        )
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(agentName)：等待上一成员回答中")
    }

    private func autoCompressedSummaryCard(summary: AgentMessageSummary) -> some View {
        let latestTool = message.toolEvents.last(where: { $0.status == "awaiting_approval" || $0.status == "running" }) ?? message.toolEvents.last
        let latestGovernance = message.qaGovernanceEvents.last
        let hasMetricPills = summary.totalTools > 0 || summary.governanceCount > 0 || summary.totalFindings > 0 || summary.codeBlockCount > 0 || summary.charCount > 0

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 8) {
                PulsingTypingIndicator(tint: summaryAccent, dotSize: 5)

                VStack(alignment: .leading, spacing: 1) {
                    Text(summary.hasSubstantiveContent
                         ? "处理中 · 已压缩为实时摘要"
                         : "正在思考并生成压缩摘要…")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.primary)
                    Text("该 Agent 完成后将立即解码为正常对话")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }

                Spacer(minLength: 6)

                if summary.hasSubstantiveContent {
                    Button {
                        onToggleAutoCompressBypass()
                    } label: {
                        Label("查看实时原文", systemImage: "chevron.down")
                            .font(.caption.weight(.medium))
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, tint: summaryAccent, controlSize: .small))
                    .help("临时展开查看实时输出原文与工具过程")
                }
            }

            if hasMetricPills {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        if summary.totalTools > 0 {
                            let toolText: String = {
                                var parts = ["已完成 \(summary.completedTools)/\(summary.totalTools)"]
                                if summary.runningTools > 0 { parts.append("执行中 \(summary.runningTools)") }
                                if summary.awaitingTools > 0 { parts.append("待确认 \(summary.awaitingTools)") }
                                if summary.failedTools > 0 { parts.append("异常 \(summary.failedTools)") }
                                return "工具 \(parts.joined(separator: " · "))"
                            }()
                            StatusPill(
                                text: toolText,
                                color: summary.awaitingTools > 0 ? .orange : .secondary,
                                icon: "wrench.and.screwdriver"
                            )
                        }

                        if summary.governanceCount > 0 {
                            StatusPill(
                                text: "治理阶段 \(summary.governanceCount)",
                                color: .purple,
                                icon: "shield.lefthalf.filled"
                            )
                        }

                        if summary.totalFindings > 0 {
                            StatusPill(
                                text: "确认 \(summary.confirmedFindings) · 疑似 \(summary.suspectedFindings)",
                                color: summary.confirmedFindings > 0 ? .red : .orange,
                                icon: "exclamationmark.triangle"
                            )
                        }

                        if summary.codeBlockCount > 0 {
                            StatusPill(
                                text: "\(summary.codeBlockCount) 段代码",
                                color: .indigo,
                                icon: "chevron.left.forwardslash.chevron.right"
                            )
                        }

                        if summary.charCount > 0 {
                            StatusPill(
                                text: "已生成 \(summary.charCount) 字",
                                color: summaryAccent,
                                icon: "doc.text"
                            )
                        }
                    }
                }
            }

            if summary.awaitingTools > 0 {
                HStack(spacing: 5) {
                    Image(systemName: "hand.raised.fill")
                        .font(.caption)
                    Text("有 \(summary.awaitingTools) 项操作等待批准，请在下方输入框上方确认")
                        .font(.caption.weight(.medium))
                }
                .foregroundStyle(.orange)
            }

            if let tool = latestTool {
                HStack(spacing: 6) {
                    Text("当前步骤 #\(tool.stepIndex)")
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    Text(tool.displayName)
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.primary)
                    if !tool.summary.isEmpty {
                        Text(MessageRenderCache.shared.linkifiedPlainText(for: tool.summary, workingDir: workingDir))
                            .font(.system(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            } else if let gov = latestGovernance, let stageName = gov.stageName ?? gov.summary, !stageName.isEmpty {
                HStack(spacing: 6) {
                    Text("最新阶段")
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    Text(stageName)
                        .font(.caption)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }

            if summary.keyPoints.count >= 2 {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(summary.keyPoints.prefix(3).enumerated()), id: \.offset) { _, point in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text("•")
                                .font(.caption.bold())
                                .foregroundStyle(summaryAccent)
                            Text(MessageRenderCache.shared.linkifiedPlainText(for: point, workingDir: workingDir))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                .background(AppTheme.codeSurface.opacity(0.7), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            } else if !summary.liveExcerpt.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: summary.liveExcerpt, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 7)
                    .background(AppTheme.codeSurface.opacity(0.7), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            }
        }
        .padding(12)
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
        .background(summaryAccent.opacity(0.06), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                .strokeBorder(summaryAccent.opacity(0.28), lineWidth: 1)
        )
    }

    private func completedSummaryCard(summary: AgentMessageSummary) -> some View {
        let hasMetricPills = summary.totalTools > 0 || summary.governanceCount > 0 || summary.totalFindings > 0 || summary.codeBlockCount > 0 || summary.attachmentCount > 0

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 6) {
                Image(systemName: "text.quote")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(summaryAccent)
                    .accessibilityHidden(true)

                Text("压缩摘要")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.primary)

                if let ratioLabel = summary.compressionRatioLabel {
                    Text(ratioLabel)
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                }

                Spacer(minLength: 6)

                if !summary.copyableSummaryText.isEmpty {
                    Button {
                        summaryCopyUI.triggerCopy(summary.copyableSummaryText)
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: summaryCopyUI.copied ? "checkmark" : "doc.on.doc")
                                .contentTransition(.symbolEffect(.replace))
                                .symbolEffect(.bounce, value: summaryCopyUI.copied)
                            Text(summaryCopyUI.copied ? "已复制" : "复制摘要")
                        }
                        .font(.caption2)
                    }
                    .buttonStyle(
                        InteractiveGhostButtonStyle(
                            tint: summaryCopyUI.copied ? .green : summaryAccent,
                            horizontalPadding: 6,
                            verticalPadding: 2,
                            isActive: summaryCopyUI.copied,
                            activeFill: Color.green.opacity(0.12)
                        )
                    )
                    .help("复制此条消息的压缩摘要")
                }

                Button {
                    onToggleSummaryExpanded()
                } label: {
                    Image(systemName: "chevron.up")
                        .font(.caption2.weight(.semibold))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary))
                .accessibilityLabel("收起压缩摘要")
                .help("收起压缩摘要")
            }

            if hasMetricPills {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        if summary.totalTools > 0 {
                            StatusPill(
                                text: "工具 \(summary.completedTools)/\(summary.totalTools)",
                                color: summary.failedTools > 0 ? .orange : .secondary,
                                icon: "wrench.and.screwdriver"
                            )
                        }
                        if summary.governanceCount > 0 {
                            StatusPill(
                                text: "治理阶段 \(summary.governanceCount)",
                                color: .purple,
                                icon: "shield.lefthalf.filled"
                            )
                        }
                        if summary.totalFindings > 0 {
                            StatusPill(
                                text: "确认 \(summary.confirmedFindings) · 疑似 \(summary.suspectedFindings)",
                                color: summary.confirmedFindings > 0 ? .red : .orange,
                                icon: "exclamationmark.triangle"
                            )
                        }
                        if summary.codeBlockCount > 0 {
                            let langNote = summary.codeLanguages.isEmpty ? "" : "（\(summary.codeLanguages.joined(separator: "/"))）"
                            StatusPill(
                                text: "\(summary.codeBlockCount) 段代码\(langNote)",
                                color: .indigo,
                                icon: "chevron.left.forwardslash.chevron.right"
                            )
                        }
                        if summary.attachmentCount > 0 {
                            StatusPill(
                                text: "附件 \(summary.attachmentCount)",
                                color: .accentColor,
                                icon: "paperclip"
                            )
                        }
                    }
                }
            }

            if summary.keyPoints.count > 1 {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(summary.keyPoints.enumerated()), id: \.offset) { _, point in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text("•")
                                .font(.caption.bold())
                                .foregroundStyle(summaryAccent)
                            Text(MessageRenderCache.shared.linkifiedPlainText(for: point, workingDir: workingDir))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                .textSelection(.enabled)
            } else if !summary.headline.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: summary.headline, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .textSelection(.enabled)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
        .background(summaryAccent.opacity(0.05), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(summaryAccent.opacity(0.24), lineWidth: 0.85)
        )
    }

    @ViewBuilder
    private var expandedMessageContent: some View {
        if !message.fileParts.isEmpty {
            VStack(alignment: isUser ? .trailing : .leading, spacing: 6) {
                ForEach(Array(message.fileParts.enumerated()), id: \.offset) { _, filePart in
                    if filePart.isImage, let attID = filePart.attachmentID {
                        AttachmentImageView(
                            attachmentID: attID,
                            fallbackLabel: filePart.name ?? "图片",
                            maxWidth: 280,
                            maxHeight: 220,
                            cornerRadius: AppTheme.Radius.md,
                            contentMode: .fit
                        )
                    } else {
                        AttachmentFileChipButton(filePart: filePart)
                    }
                }
            }
        }

        if !message.qaGovernanceEvents.isEmpty {
            QAGovernanceEventsView(events: message.qaGovernanceEvents, workingDir: workingDir)
        }

        if !message.toolEvents.isEmpty {
            let isActiveMsg = message.status == "streaming" || message.status == "pending"
            VStack(alignment: .leading, spacing: 8) {
                ForEach(message.toolEvents) { toolEv in
                    ToolEventCardView(
                        event: toolEv,
                        isResolving: toolEv.approvalID.map { resolvingApprovalIDs.contains($0) } ?? false,
                        isParentMessageActive: isActiveMsg,
                        showInlineApprovalActions: false,
                        workingDir: workingDir,
                        onApprove: onApproveTool,
                        onApproveSession: onApproveSessionTool,
                        onReject: onRejectTool
                    )
                }
            }
        }

        if !message.qaFindings.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(message.qaFindings) { finding in
                    QAFindingCardView(finding: finding, workingDir: workingDir)
                }
            }
        }

        if !message.displayText.isEmpty || (message.isProcessing && message.toolEvents.isEmpty && message.qaFindings.isEmpty && message.qaGovernanceEvents.isEmpty) || message.status == "failed" {
            let isEmptyProcessingState = message.displayText.isEmpty && (message.status == "pending" || message.status == "streaming")

            let contentBody = Group {
                if message.status == "failed" {
                    VStack(alignment: .leading, spacing: 10) {
                        if !message.displayText.isEmpty {
                            MarkdownMessageView(
                                text: message.displayText,
                                highlightQuery: highlightQuery,
                                visibleBlockLimit: decodingVisibleBlockLimit,
                                cacheKey: "\(message.id)#\(message.contentVersion)#\(message.displayText.utf8.count)",
                                workingDir: workingDir
                            )
                            .equatable()
                        }
                        HStack(alignment: .firstTextBaseline, spacing: 7) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundStyle(.red)
                                .accessibilityHidden(true)
                            Text(MessageRenderCache.shared.linkifiedPlainText(for: message.errorMessage ?? "执行失败", workingDir: workingDir))
                                .font(.callout)
                                .foregroundStyle(.red)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .background(
                            Color.red.opacity(0.07),
                            in: RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                                .strokeBorder(Color.red.opacity(0.24), lineWidth: 0.75)
                        )
                    }
                } else if message.displayText.isEmpty && message.status == "pending" {
                    HStack(spacing: 8) {
                        PulsingTypingIndicator(tint: .secondary, dotSize: 5)
                        Text("等待上一成员回答中")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                } else if message.displayText.isEmpty && message.status == "streaming" {
                    HStack(spacing: 8) {
                        PulsingTypingIndicator(tint: summaryAccent, dotSize: 5)
                        Text("思考中…")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                } else {
                    VStack(alignment: .leading, spacing: 10) {
                        MarkdownMessageView(
                            text: message.displayText,
                            highlightQuery: highlightQuery,
                            visibleBlockLimit: decodingVisibleBlockLimit,
                            cacheKey: "\(message.id)#\(message.contentVersion)#\(message.displayText.utf8.count)",
                            workingDir: workingDir
                        )
                        .equatable()

                        if message.status == "timed_out" {
                            HStack(spacing: 8) {
                                Label("断点已保存，输入「继续」或点击按钮恢复", systemImage: "arrow.clockwise.circle")
                                    .font(.caption)
                                    .foregroundStyle(.orange)
                                Spacer(minLength: 8)
                                Button {
                                    onResumeCheckpoint()
                                } label: {
                                    Label("继续执行", systemImage: "play.fill")
                                }
                                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, tint: .orange, controlSize: .small))
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .background(
                                Color.orange.opacity(0.08),
                                in: RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                            )
                            .overlay(
                                RoundedRectangle(cornerRadius: AppTheme.Radius.code, style: .continuous)
                                    .strokeBorder(Color.orange.opacity(0.26), lineWidth: 0.75)
                            )
                        }
                    }
                }
            }

            if usesOpenCanvasStyle && !isEmptyProcessingState {
                // Direct-chat open reading canvas: clean unboxed prose with zero gray-on-gray chrome
                contentBody
                    .padding(.top, 2)
                    .padding(.bottom, 2)
                    .background {
                        if isSearchHighlighted {
                            RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                .fill(Color.accentColor.opacity(0.06))
                                .padding(-8)
                                .searchHighlightBorder(
                                    isHighlighted: true,
                                    cornerRadius: AppTheme.Radius.card,
                                    baseBorderColor: Color.accentColor
                                )
                        }
                    }
            } else if usesOpenCanvasStyle && isEmptyProcessingState {
                // Anchored lightweight pill while waiting/thinking in open-canvas mode
                contentBody
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(
                        AppTheme.Surface.codeWell,
                        in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg, style: .continuous)
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: AppTheme.Radius.lg, style: .continuous)
                            .strokeBorder(AppTheme.Border.hairline, lineWidth: 0.75)
                    )
            } else {
                // User bubble OR elevated paper card (group chat / frosted custom wallpaper)
                let cardBorder: Color = isSearchHighlighted
                    ? Color.accentColor
                    : (isUser
                        ? Color.accentColor.opacity(0.20)
                        : (isGroupConversation ? agentTint.opacity(0.20) : AppTheme.Border.hairline))

                contentBody
                    .padding(.horizontal, isUser ? 16 : 18)
                    .padding(.vertical, isUser ? 11 : 14)
                    .background {
                        if isUser {
                            if usesFrostedBubbles {
                                RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                    .fill(.regularMaterial)
                                    .overlay(
                                        RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                            .fill(AppTheme.Surface.userBubble)
                                    )
                            } else {
                                RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                    .fill(AppTheme.Surface.userBubble)
                            }
                        } else if usesFrostedBubbles {
                            RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                .fill(.regularMaterial)
                                .overlay(
                                    RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                        .fill(AppTheme.Surface.assistantCardFrostedTint)
                                )
                                .overlay {
                                    if isGroupConversation {
                                        RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                            .fill(agentTint.opacity(0.03))
                                    }
                                }
                        } else {
                            RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                .fill(AppTheme.Surface.assistantCard)
                                .overlay {
                                    if isGroupConversation {
                                        RoundedRectangle(cornerRadius: AppTheme.Radius.card, style: .continuous)
                                            .fill(agentTint.opacity(0.025))
                                    }
                                }
                        }
                    }
                    .shadow(
                        color: isUser ? .clear : AppTheme.Border.cardShadow,
                        radius: isUser ? 0 : 6,
                        y: isUser ? 0 : 2
                    )
                    .searchHighlightBorder(
                        isHighlighted: isSearchHighlighted,
                        cornerRadius: AppTheme.Radius.card,
                        baseBorderColor: cardBorder
                    )
            }
        }
    }
}

private struct CollapsedMessageCardContent: View {
    let previewText: String
    let summary: AgentMessageSummary
    let accentTint: Color

    @Environment(\.isCardHovered) private var isHovered
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "text.alignleft")
                .font(.caption)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)

            Text(previewText)
                .font(.caption)
                .foregroundStyle(isHovered ? .primary : .secondary)
                .lineLimit(1)
                .truncationMode(.tail)

            if summary.totalTools > 0 {
                StatusPill(text: "工具 \(summary.totalTools)", color: .secondary)
            }

            if summary.totalFindings > 0 {
                StatusPill(text: "发现 \(summary.totalFindings)", color: .orange)
            }

            if summary.attachmentCount > 0 {
                StatusPill(text: "附件 \(summary.attachmentCount)", color: .accentColor)
            }

            if summary.charCount >= 100 {
                Text("\(summary.charCount)字")
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.tertiary)
            }

            HStack(spacing: 2) {
                Text("展开")
                    .font(.caption2.weight(isHovered ? .semibold : .regular))
                Image(systemName: "chevron.down")
                    .font(.caption2)
            }
            .foregroundStyle(isHovered ? accentTint : Color.secondary)
            .offset(x: (!reduceMotion && isHovered) ? 2 : 0)
            .animation(AppTheme.Motion.hover, value: isHovered)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
    }
}

// MARK: - Agent Profile & Card Inspector Sheets

struct AgentProfileSheetView: View {
    let agent: AgentModel
    let onEdit: () -> Void
    let onClose: () -> Void

    var body: some View {
        let tint = AppTheme.agentTint(for: agent.id, isOrchestrator: agent.isOrchestrator)

        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 12) {
                Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                    .font(.title2)
                    .foregroundStyle(tint)
                    .frame(width: 44, height: 44)
                    .background(tint.opacity(0.14), in: Circle())
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 4) {
                    Text(agent.name)
                        .font(.title3.bold())
                    HStack(spacing: 6) {
                        StatusPill(text: agent.isOrchestrator ? "总控编排 Agent" : "专家 Agent", color: tint)
                        StatusPill(text: agent.type == "remote" ? "远程 A2A" : "本地托管", color: .secondary)
                        if let modelBadge = agent.modelBadgeText {
                            StatusPill(text: modelBadge, color: .blue)
                        }
                    }
                }

                Spacer()

                Button("关闭", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .keyboardShortcut(.cancelAction)
            }

            Divider()

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("简介")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        Text(agent.description.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "暂无简介" : agent.description)
                            .font(.body)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }

                    if !agent.globalSkills.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("已装备全局 Skills (\(agent.globalSkills.count))")
                                .font(.caption.bold())
                                .foregroundStyle(.secondary)
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: 120), spacing: 6)], alignment: .leading, spacing: 6) {
                                ForEach(agent.globalSkills, id: \.self) { skillID in
                                    StatusPill(text: skillID, color: .accentColor)
                                }
                            }
                        }
                    }

                    if !agent.skills.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("擅长技能 (\(agent.skills.count))")
                                .font(.caption.bold())
                                .foregroundStyle(.secondary)
                            ForEach(agent.skills) { skill in
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(skill.name.isEmpty ? skill.id : skill.name)
                                        .font(.callout.weight(.semibold))
                                    if !skill.description.isEmpty {
                                        Text(skill.description)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                }
                                .padding(10)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 6) {
                        Text("能力与接入")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        Text("支持输入模态：\(agent.supportedInputModes.joined(separator: "、"))")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        if agent.isHarnessEnabled, let cfg = agent.harnessConfig {
                            let groupNames = cfg.toolGroups.map { AppLabels.harnessToolGroupLabel($0) }.joined(separator: "、")
                            Text("本机操作工具：已开启（\(cfg.policyDisplayName)，工具组：\(groupNames)）")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if !agent.endpointURL.isEmpty {
                            Text("A2A 端点：\(agent.endpointURL)")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                    }

                    if !agent.systemPrompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("系统人设")
                                .font(.caption.bold())
                                .foregroundStyle(.secondary)
                            Text(agent.systemPrompt)
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                                .padding(10)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                        }
                    }
                }
            }

            Divider()

            HStack {
                Spacer()
                Button("编辑配置", action: onEdit)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                Button("完成", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
            }
        }
        .padding(20)
        .frame(minWidth: 440, idealWidth: 520, maxWidth: 600, minHeight: 360, idealHeight: 460, maxHeight: 580)
    }
}

struct AgentCardInspectorView: View {
    let agent: AgentModel
    let onClose: () -> Void
    @StateObject private var copyUI = CopyFeedbackUIState()

    private var formattedCardJSON: String {
        AppTheme.prettyFormatJSON(agent.agentCardJSON)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("\(agent.name) — A2A Agent Card")
                    .font(.title3.bold())
                Spacer()
                Button {
                    copyUI.triggerCopy(formattedCardJSON)
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: copyUI.copied ? "checkmark" : "doc.on.doc")
                            .contentTransition(.symbolEffect(.replace))
                            .symbolEffect(.bounce, value: copyUI.copied)
                        Text(copyUI.copied ? "已复制" : "复制 JSON")
                    }
                }
                .buttonStyle(
                    InteractiveActionButtonStyle(
                        variant: .secondary,
                        tint: copyUI.copied ? .green : .accentColor,
                        controlSize: .small
                    )
                )

                Button("关闭", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .keyboardShortcut(.cancelAction)
            }
            Text("端点：\(agent.endpointURL)")
                .font(.caption)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)

            ScrollView {
                Text(formattedCardJSON)
                    .font(.system(size: 12, design: .monospaced))
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
            }
            .background(AppTheme.codeSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
            )
        }
        .padding(20)
        .frame(minWidth: 460, idealWidth: 560, maxWidth: 680, minHeight: 360, idealHeight: 440, maxHeight: 560)
    }
}
