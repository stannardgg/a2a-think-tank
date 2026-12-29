import AppKit
import SwiftUI
import UniformTypeIdentifiers

@MainActor
final class ChatComposerUIState: ObservableObject {
    @Published var isChatAreaDropTargeted: Bool = false
    @Published var isComposerAreaDropTargeted: Bool = false
    @Published var isTextInputDropTargeted: Bool = false
    @Published var isComposerFocused: Bool = false
    @Published var showContextPopover: Bool = false
    @Published var draftSummaryThreshold: Int = 32
    @Published var draftCharThreshold: Int = 48000
    @Published var draftKeepRecentWindow: Int = 12
    var initialScrollTask: Task<Void, Never>?
    var lastLoadedToken: Int = -1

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
    let conversation: ConversationModel
    @StateObject private var composerUI = ChatComposerUIState()

    private var directAgent: AgentModel? {
        conversation.isGroup ? nil : vm.selectedAgent
    }

    private var isComposerDropTargeted: Bool {
        composerUI.isComposerDropTargeted
    }

    private var composerPlaceholder: String {
        if conversation.isGroup {
            return conversation.groupMode == "mention"
                ? "输入 @成员名 向指定专家提问…（支持拖拽附件到此处）"
                : "向「\(conversation.title)」全员发消息…（支持拖拽附件到此处）"
        }
        return "给 \(directAgent?.name ?? "Agent") 发消息…（支持拖拽附件到此处）"
    }

    private var pendingApprovals: [PendingApprovalItem] {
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
                messageList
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
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }

            Divider()
            composerBar
        }
        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
        .animation(.easeInOut(duration: 0.14), value: isComposerDropTargeted)
        .animation(.easeInOut(duration: 0.14), value: composerUI.isChatAreaDropTargeted)
        .animation(.easeInOut(duration: 0.16), value: pendingApprovals.map(\.id))
        .onChange(of: conversation.id) { _, _ in
            composerUI.resetDropTargets()
        }
    }

    private var chatAreaDropOverlay: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 12)
                .fill(Color.accentColor.opacity(0.06))
                .overlay(
                    RoundedRectangle(cornerRadius: 12)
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
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
            .overlay(
                RoundedRectangle(cornerRadius: 12)
                    .strokeBorder(Color.accentColor.opacity(0.35), lineWidth: 1)
            )
            .shadow(color: Color.black.opacity(0.08), radius: 8, y: 2)
        }
        .allowsHitTesting(false)
    }

    @ViewBuilder
    private var headerBar: some View {
        if conversation.isGroup {
            groupHeaderBar
        } else if let agent = directAgent {
            directHeaderBar(agent: agent)
        }
    }

    private func directHeaderBar(agent: AgentModel) -> some View {
        HStack(spacing: 12) {
            Button {
                vm.profileAgent = agent
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                        .font(.body)
                        .foregroundStyle(.tint)
                        .frame(width: 26, height: 26)
                        .background(Color.accentColor.opacity(0.12))
                        .clipShape(Circle())
                    Text(agent.name)
                        .font(.headline)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
            .buttonStyle(.plain)
            .layoutPriority(1)
            .accessibilityLabel("查看 \(agent.name) 的简介")
            .help("点击查看 \(agent.name) 的简介")

            Spacer(minLength: 8)

            ViewThatFits(in: .horizontal) {
                directActionButtons(agent: agent, iconOnly: false)
                    .fixedSize(horizontal: true, vertical: false)

                directActionButtonsHybrid(agent: agent)
                    .fixedSize(horizontal: true, vertical: false)

                directActionButtons(agent: agent, iconOnly: true)
                    .fixedSize(horizontal: true, vertical: false)

                directOverflowMenu(agent: agent, includeAll: true)
                    .fixedSize(horizontal: true, vertical: false)
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private func isQAGovernedAgent(_ agent: AgentModel) -> Bool {
        agent.isOrchestrator || agent.presetKey.hasPrefix("qa_")
    }

    @ViewBuilder
    private func directActionButtons(agent: AgentModel, iconOnly: Bool) -> some View {
        HStack(spacing: 6) {
            if !vm.messages.isEmpty {
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        vm.toggleCollapseAllMessages()
                    }
                } label: {
                    Label(
                        vm.areAllMessagesCollapsed ? "全部展开" : "全部收起",
                        systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                    )
                }
                .help(vm.areAllMessagesCollapsed ? "展开当前会话的全部对话" : "收起当前会话的全部对话以减少显示长度")
            }

            if isQAGovernedAgent(agent) {
                Button {
                    vm.openQASuiteManager()
                } label: {
                    Label("治理护栏", systemImage: "shield.lefthalf.filled")
                }
                .help("配置隔离阶段、证据链门禁、Scope 白名单与 5xx 熔断")
            }

            if agent.isHarnessEnabled {
                Button {
                    Task { await vm.toggleSessionAutoApprove() }
                } label: {
                    Label(
                        vm.sessionAutoApprove ? "本会话自动批准" : "本会话需确认",
                        systemImage: vm.sessionAutoApprove ? "bolt.shield.fill" : "hand.raised.fill"
                    )
                }
                .buttonStyle(.bordered)
                .tint(vm.sessionAutoApprove ? .green : .orange)
                .help(vm.sessionAutoApprove ? "当前：本会话自动批准（点击切换为需确认）" : "当前：本会话需确认（点击切换为自动批准）")

                Button {
                    vm.openHarnessInspector()
                } label: {
                    Label("本机权限", systemImage: "laptopcomputer.and.arrow.down")
                }
                .help("查看与检测本机操控权限与审计日志")
            }

            Button {
                vm.openMemoryManager()
            } label: {
                Label("记忆", systemImage: "brain")
            }
            .help("查看与管理长期记忆")

            Button {
                vm.inspectingCardAgent = agent
            } label: {
                Label("Agent Card", systemImage: "doc.text.magnifyingglass")
            }
            .help("查看 A2A Agent Card")

            if agent.type == "remote" {
                Button {
                    Task { await vm.refreshRemoteCard(agent) }
                } label: {
                    Label("刷新 Card", systemImage: "arrow.clockwise")
                }
                .help("重新拉取远程 Agent Card")
            }

            Button {
                vm.openEditAgent(agent)
            } label: {
                Label("编辑", systemImage: "pencil")
            }
            .help("编辑 Agent 配置")
        }
        .controlSize(.small)
        .modifier(OptionalIconOnlyLabelStyle(iconOnly: iconOnly))
    }

    @ViewBuilder
    private func directActionButtonsHybrid(agent: AgentModel) -> some View {
        HStack(spacing: 6) {
            if !vm.messages.isEmpty {
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        vm.toggleCollapseAllMessages()
                    }
                } label: {
                    Label(
                        vm.areAllMessagesCollapsed ? "全部展开" : "全部收起",
                        systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                    )
                }
                .help(vm.areAllMessagesCollapsed ? "展开当前会话的全部对话" : "收起当前会话的全部对话以减少显示长度")
            }

            if isQAGovernedAgent(agent) {
                Button {
                    vm.openQASuiteManager()
                } label: {
                    Label("治理护栏", systemImage: "shield.lefthalf.filled")
                }
                .help("配置隔离阶段、证据链门禁、Scope 白名单与 5xx 熔断")
            }

            if agent.isHarnessEnabled {
                Button {
                    Task { await vm.toggleSessionAutoApprove() }
                } label: {
                    Label(
                        vm.sessionAutoApprove ? "本会话自动批准" : "本会话需确认",
                        systemImage: vm.sessionAutoApprove ? "bolt.shield.fill" : "hand.raised.fill"
                    )
                }
                .buttonStyle(.bordered)
                .tint(vm.sessionAutoApprove ? .green : .orange)
                .help("快速切换本次会话是否自动批准非高危本机操作")
            }

            directOverflowMenu(agent: agent, includeAll: false)
        }
        .controlSize(.small)
    }

    @ViewBuilder
    private func directOverflowMenu(agent: AgentModel, includeAll: Bool) -> some View {
        Menu {
            if includeAll {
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
                }

                if isQAGovernedAgent(agent) {
                    Button {
                        vm.openQASuiteManager()
                    } label: {
                        Label("治理护栏", systemImage: "shield.lefthalf.filled")
                    }
                }

                if agent.isHarnessEnabled {
                    Button {
                        Task { await vm.toggleSessionAutoApprove() }
                    } label: {
                        Label(
                            vm.sessionAutoApprove ? "本会话自动批准" : "本会话需确认",
                            systemImage: vm.sessionAutoApprove ? "bolt.shield.fill" : "hand.raised.fill"
                        )
                    }
                }

                if isQAGovernedAgent(agent) || agent.isHarnessEnabled {
                    Divider()
                }
            }

            if agent.isHarnessEnabled {
                Button {
                    vm.openHarnessInspector()
                } label: {
                    Label("本机权限", systemImage: "laptopcomputer.and.arrow.down")
                }
            }

            Button {
                vm.openMemoryManager()
            } label: {
                Label("记忆", systemImage: "brain")
            }

            Button {
                vm.inspectingCardAgent = agent
            } label: {
                Label("Agent Card", systemImage: "doc.text.magnifyingglass")
            }

            if agent.type == "remote" {
                Button {
                    Task { await vm.refreshRemoteCard(agent) }
                } label: {
                    Label("刷新 Card", systemImage: "arrow.clockwise")
                }
            }

            Divider()

            Button {
                vm.openEditAgent(agent)
            } label: {
                Label("编辑", systemImage: "pencil")
            }
        } label: {
            Label("更多操作", systemImage: "ellipsis.circle")
                .labelStyle(.iconOnly)
        }
        .menuStyle(.borderedButton)
        .controlSize(.small)
        .help("更多操作")
    }

    private var groupHeaderBar: some View {
        let hasQAMember = vm.activeGroupMembers.contains(where: { isQAGovernedAgent($0) })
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
                    Picker("模式", selection: modeBinding) {
                        Text("广播").tag("broadcast")
                        Text("@点名").tag("mention")
                        Text("主持人").tag("moderator")
                        Text("轮流辩论").tag("round_robin")
                    }
                    .labelsHidden()
                    .pickerStyle(.segmented)
                    .frame(width: 230)

                    if !vm.messages.isEmpty {
                        Button {
                            withAnimation(.easeInOut(duration: 0.16)) {
                                vm.toggleCollapseAllMessages()
                            }
                        } label: {
                            Label(
                                vm.areAllMessagesCollapsed ? "全部展开" : "全部收起",
                                systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                            )
                        }
                        .help(vm.areAllMessagesCollapsed ? "展开当前群聊的全部对话" : "收起当前群聊的全部对话以减少显示长度")
                    }

                    if hasQAMember {
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理护栏", systemImage: "shield.lefthalf.filled")
                        }
                        .help("配置隔离阶段、证据链门禁、Scope 白名单与 5xx 熔断")
                    }

                    Button {
                        vm.openEditGroup(conversation)
                    } label: {
                        Label("群设置", systemImage: "slider.horizontal.3")
                    }
                }
                .controlSize(.small)
                .fixedSize(horizontal: true, vertical: false)

                HStack(spacing: 6) {
                    Picker("模式", selection: modeBinding) {
                        Text("广播").tag("broadcast")
                        Text("@点名").tag("mention")
                        Text("主持人").tag("moderator")
                        Text("轮流辩论").tag("round_robin")
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .frame(width: 96)

                    if !vm.messages.isEmpty {
                        Button {
                            withAnimation(.easeInOut(duration: 0.16)) {
                                vm.toggleCollapseAllMessages()
                            }
                        } label: {
                            Label(
                                vm.areAllMessagesCollapsed ? "全部展开" : "全部收起",
                                systemImage: vm.areAllMessagesCollapsed ? "rectangle.expand.vertical" : "rectangle.compress.vertical"
                            )
                        }
                        .help(vm.areAllMessagesCollapsed ? "展开当前群聊的全部对话" : "收起当前群聊的全部对话以减少显示长度")
                    }

                    if hasQAMember {
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理护栏", systemImage: "shield.lefthalf.filled")
                        }
                        .help("配置隔离阶段、证据链门禁、Scope 白名单与 5xx 熔断")
                    }

                    Button {
                        vm.openEditGroup(conversation)
                    } label: {
                        Label("群设置", systemImage: "slider.horizontal.3")
                    }
                }
                .controlSize(.small)
                .fixedSize(horizontal: true, vertical: false)

                Menu {
                    Picker("协作模式", selection: modeBinding) {
                        Text("广播").tag("broadcast")
                        Text("@点名").tag("mention")
                        Text("主持人").tag("moderator")
                        Text("轮流辩论").tag("round_robin")
                    }
                    Divider()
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
                    }
                    if hasQAMember {
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理护栏", systemImage: "shield.lefthalf.filled")
                        }
                    }
                    Button {
                        vm.openEditGroup(conversation)
                    } label: {
                        Label("群设置", systemImage: "slider.horizontal.3")
                    }
                } label: {
                    Label("群操作", systemImage: "ellipsis.circle")
                        .labelStyle(.iconOnly)
                }
                .menuStyle(.borderedButton)
                .controlSize(.small)
                .fixedSize(horizontal: true, vertical: false)
                .help("群模式与设置")
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private var messageList: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if let summary = conversation.rollingSummary, !summary.isEmpty {
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: "clock.arrow.circlepath")
                                .foregroundStyle(.secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("早期对话摘要（短期记忆压缩）")
                                    .font(.caption.bold())
                                    .foregroundStyle(.secondary)
                                Text(summary)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color.secondary.opacity(0.08))
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                    }

                    if !vm.lastRecalledMemories.isEmpty {
                        HStack(spacing: 6) {
                            Image(systemName: "sparkles")
                                .foregroundStyle(.purple)
                                .font(.caption)
                            Text("本次已召回 \(vm.lastRecalledMemories.count) 条长期记忆：\(vm.lastRecalledMemories.map(\.content).joined(separator: " / "))")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.purple.opacity(0.08))
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                    }

                    if vm.messages.isEmpty {
                        VStack(spacing: 10) {
                            Image(systemName: conversation.isGroup ? "person.3.fill" : (directAgent?.avatar ?? "brain.head.profile"))
                                .font(.system(size: 40))
                                .foregroundStyle(directAgent?.isOrchestrator == true ? .purple : .secondary)
                            Text(conversation.isGroup ? "欢迎来到「\(conversation.title)」智囊团群聊" : "开始与「\(directAgent?.name ?? "Agent")」对话")
                                .font(.headline)
                            Text(emptyStateDescription)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.center)
                                .frame(maxWidth: 500)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.top, 80)
                    } else {
                        ForEach(vm.messages) { msg in
                            MessageBubbleView(
                                message: msg,
                                agentName: vm.agentName(for: msg.senderAgentID),
                                agentAvatar: vm.agentAvatar(for: msg.senderAgentID),
                                isGroupConversation: conversation.isGroup,
                                isCopied: vm.copiedMessageID == msg.id,
                                isCollapsed: vm.isMessageCollapsed(msg.id),
                                isAutoCompressed: vm.isMessageAutoCompressed(msg),
                                isStreamingTurnActive: vm.isMessageInActiveStreamingTurn(msg),
                                isAutoCompressBypassed: vm.isAutoCompressBypassed(msg.id),
                                resolvingApprovalIDs: vm.resolvingApprovalIDs,
                                attachmentURLProvider: { vm.attachmentURL(for: $0) },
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
                                }
                            )
                            .id(msg.id)
                        }

                        Color.clear
                            .frame(height: 1)
                            .id(Self.bottomAnchorID)
                    }
                }
                .padding(16)
            }
            .onAppear {
                scheduleInitialScrollToBottom(proxy: proxy)
            }
            .onDisappear {
                composerUI.initialScrollTask?.cancel()
                composerUI.initialScrollTask = nil
            }
            .onChange(of: vm.conversationLoadToken) { _, _ in
                scheduleInitialScrollToBottom(proxy: proxy)
            }
            .onChange(of: vm.messages.last?.id) { _, newID in
                guard newID != nil, vm.conversationLoadToken == composerUI.lastLoadedToken else { return }
                scrollToLatestMessage(proxy: proxy, animated: true)
            }
            .onChange(of: vm.messages.last?.contentVersion) { _, _ in
                guard !vm.messages.isEmpty, vm.conversationLoadToken == composerUI.lastLoadedToken else { return }
                scrollToLatestMessage(proxy: proxy, animated: true)
            }
        }
    }

    private func scrollToLatestMessage(proxy: ScrollViewProxy, animated: Bool) {
        guard !vm.messages.isEmpty else { return }
        if animated {
            withAnimation(.easeOut(duration: 0.15)) {
                proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
            }
        } else {
            proxy.scrollTo(Self.bottomAnchorID, anchor: .bottom)
        }
    }

    private func scheduleInitialScrollToBottom(proxy: ScrollViewProxy) {
        composerUI.initialScrollTask?.cancel()
        let token = vm.conversationLoadToken
        composerUI.lastLoadedToken = token
        guard !vm.messages.isEmpty else { return }

        scrollToLatestMessage(proxy: proxy, animated: false)
        composerUI.initialScrollTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, vm.conversationLoadToken == token, !vm.messages.isEmpty else { return }
            scrollToLatestMessage(proxy: proxy, animated: false)

            try? await Task.sleep(for: .milliseconds(60))
            guard !Task.isCancelled, vm.conversationLoadToken == token, !vm.messages.isEmpty else { return }
            scrollToLatestMessage(proxy: proxy, animated: false)

            try? await Task.sleep(for: .milliseconds(160))
            guard !Task.isCancelled, vm.conversationLoadToken == token, !vm.messages.isEmpty else { return }
            scrollToLatestMessage(proxy: proxy, animated: false)
        }
    }

    private var composerBar: some View {
        VStack(spacing: 8) {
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
                        .buttonStyle(.plain)
                        .accessibilityLabel("关闭上下文自动压缩提示")
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(Color.blue.opacity(0.08))
                .clipShape(RoundedRectangle(cornerRadius: 8))
                .padding(.horizontal, 16)
                .padding(.top, 6)
            }

            if let err = vm.errorMessage {
                HStack {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.red)
                    Text(err)
                        .font(.caption)
                        .foregroundStyle(.red)
                    Spacer()
                    Button("关闭") { vm.errorMessage = nil }
                        .font(.caption)
                        .buttonStyle(.plain)
                }
                .padding(.horizontal, 16)
                .padding(.top, 6)
            }

            if conversation.isGroup && !vm.activeGroupMembers.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        Text("点名:")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                        ForEach(vm.activeGroupMembers) { member in
                            Button {
                                vm.insertMention(agent: member)
                            } label: {
                                Label("@\(member.name)", systemImage: member.avatar.isEmpty ? "brain.head.profile" : member.avatar)
                                    .font(.caption)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                        }
                    }
                    .padding(.horizontal, 16)
                }
                .padding(.top, 6)
            }

            if let replyMsg = vm.replyingToMessage {
                HStack(spacing: 8) {
                    RoundedRectangle(cornerRadius: 2)
                        .fill(Color.accentColor)
                        .frame(width: 3, height: 24)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("正在回复 \(vm.messageSenderDisplayName(replyMsg))")
                            .font(.caption2.bold())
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
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("取消回复")
                    .help("取消引用回复")
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(Color.accentColor.opacity(0.08))
                .clipShape(RoundedRectangle(cornerRadius: 8))
                .padding(.horizontal, 16)
                .padding(.top, 6)
            }

            if !vm.pendingAttachments.isEmpty || vm.uploadingAttachmentCount > 0 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(vm.pendingAttachments) { att in
                            pendingAttachmentChip(att)
                        }
                        if vm.uploadingAttachmentCount > 0 {
                            HStack(spacing: 6) {
                                ProgressView()
                                    .controlSize(.mini)
                                Text("正在添加 \(vm.uploadingAttachmentCount) 个附件…")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.accentColor.opacity(0.08))
                            .clipShape(RoundedRectangle(cornerRadius: 10))
                        }
                    }
                    .padding(.horizontal, 16)
                }
                .padding(.top, 6)
            }

            HStack(alignment: .bottom, spacing: 10) {
                Button {
                    openAttachmentPicker()
                } label: {
                    Image(systemName: "paperclip")
                        .font(.title3)
                }
                .buttonStyle(.borderless)
                .padding(.bottom, 5)
                .accessibilityLabel("上传附件")
                .accessibilityHint("选择图片或文档附件，也可直接拖拽文件到聊天框")
                .help("选择图片或文档附件（也可直接拖拽文件到聊天框）")

                ChatComposerTextView(
                    text: $vm.draftText,
                    placeholder: composerPlaceholder,
                    isDropTargeted: $composerUI.isTextInputDropTargeted,
                    isFocused: $composerUI.isComposerFocused,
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
                    RoundedRectangle(cornerRadius: 8)
                        .fill(isComposerDropTargeted ? Color.accentColor.opacity(0.08) : Color(nsColor: .textBackgroundColor))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 8)
                        .strokeBorder(
                            isComposerDropTargeted
                                ? Color.accentColor
                                : (composerUI.isComposerFocused ? Color.accentColor.opacity(0.65) : Color.secondary.opacity(0.28)),
                            style: isComposerDropTargeted
                                ? StrokeStyle(lineWidth: 2, dash: [6, 3])
                                : StrokeStyle(lineWidth: composerUI.isComposerFocused ? 1.5 : 1)
                        )
                        .allowsHitTesting(false)
                )

                if vm.isStreaming {
                    Button(role: .destructive) {
                        Task { await vm.stopStreaming() }
                    } label: {
                        Label(conversation.isGroup ? "停止全员" : "停止", systemImage: "stop.circle.fill")
                    }
                    .buttonStyle(.borderedProminent)
                    .fixedSize()
                    .padding(.bottom, 2)
                    .accessibilityLabel(conversation.isGroup ? "停止全员生成" : "停止生成")
                } else {
                    Button {
                        Task { await vm.sendMessage() }
                    } label: {
                        Label("发送", systemImage: "paperplane.fill")
                    }
                    .buttonStyle(.borderedProminent)
                    .fixedSize()
                    .padding(.bottom, 2)
                    .accessibilityLabel("发送消息")
                    .disabled(
                        vm.draftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
                        vm.pendingAttachments.isEmpty
                    )
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 10)

            workspaceBar
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
        }
        .background(isComposerDropTargeted ? Color.accentColor.opacity(0.05) : Color.clear)
        .overlay {
            if isComposerDropTargeted {
                composerDropOverlay
            }
        }
        .contentShape(Rectangle())
        .onDrop(
            of: AttachmentDropSupport.supportedUTTypes,
            delegate: AttachmentDropDelegate(isTargeted: $composerUI.isComposerAreaDropTargeted) { items in
                handleDroppedAttachments(items)
            }
        )
    }

    private func pendingAttachmentChip(_ att: AttachmentModel) -> some View {
        HStack(spacing: 7) {
            if att.isImage, let url = vm.attachmentURL(for: att.id) {
                AsyncImage(url: url) { phase in
                    switch phase {
                    case .success(let image):
                        image
                            .resizable()
                            .scaledToFill()
                    default:
                        Image(systemName: att.symbolName)
                            .font(.caption)
                            .foregroundStyle(.tint)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .background(Color.accentColor.opacity(0.12))
                    }
                }
                .frame(width: 24, height: 24)
                .clipShape(RoundedRectangle(cornerRadius: 5))
            } else {
                Image(systemName: att.symbolName)
                    .font(.caption)
                    .foregroundStyle(.tint)
                    .frame(width: 24, height: 24)
                    .background(Color.accentColor.opacity(0.12))
                    .clipShape(RoundedRectangle(cornerRadius: 5))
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
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("移除附件 \(att.fileName)")
            .help("移除附件")
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 5)
        .background(Color.secondary.opacity(0.1))
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(Color.secondary.opacity(0.18), lineWidth: 0.75)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private var composerDropOverlay: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 10)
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
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .background(
                    RoundedRectangle(cornerRadius: 6)
                        .fill(hasCustomWorkspace ? Color.accentColor.opacity(0.10) : Color.secondary.opacity(0.08))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 6)
                        .strokeBorder(hasCustomWorkspace ? Color.accentColor.opacity(0.28) : Color.secondary.opacity(0.16), lineWidth: 0.75)
                )
            }
            .buttonStyle(.plain)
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
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("在 Finder 中打开当前操作空间")
                .help("在 Finder 中打开当前操作空间")

                Button {
                    Task { await vm.updateConversationWorkingDir("") }
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("清除自定义操作空间")
                .help("清除自定义目录，恢复默认操作空间")
            }

            Spacer(minLength: 8)

            contextStrengthPill
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
    }

    private func contextStrengthColor(_ level: ContextStrengthLevel) -> Color {
        switch level {
        case .low: return .green
        case .medium: return .orange
        case .high: return .red
        }
    }

    private func formatCompactNumber(_ n: Int) -> String {
        if n >= 10000 {
            return String(format: "%.1fk", Double(n) / 1000.0)
        }
        if n >= 1000 {
            return String(format: "%.1fk", Double(n) / 1000.0)
        }
        return "\(n)"
    }

    private var contextStrengthPill: some View {
        let metrics = vm.currentContextMetrics
        let tint = contextStrengthColor(metrics.level)

        return Button {
            composerUI.draftSummaryThreshold = vm.contextSummaryThreshold
            composerUI.draftCharThreshold = vm.contextCharThreshold
            composerUI.draftKeepRecentWindow = vm.contextKeepRecentWindow
            composerUI.showContextPopover.toggle()
        } label: {
            HStack(spacing: 6) {
                Circle()
                    .fill(tint)
                    .frame(width: 6, height: 6)

                Text("上下文 \(metrics.percent)%")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.primary)

                ZStack(alignment: .leading) {
                    Capsule()
                        .fill(Color.secondary.opacity(0.18))
                        .frame(width: 44, height: 5)
                    Capsule()
                        .fill(tint)
                        .frame(width: max(4, 44 * metrics.clampedRatio), height: 5)
                }

                Text("\(metrics.uncompressedMessageCount)/\(metrics.summaryThreshold)条 · ~\(formatCompactNumber(metrics.estimatedTokens)) tok")
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)

                if vm.isCompactingContext {
                    ProgressView()
                        .controlSize(.mini)
                } else {
                    Image(systemName: "slider.horizontal.3")
                        .font(.system(size: 10))
                        .foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(
                RoundedRectangle(cornerRadius: 6)
                    .fill(tint.opacity(metrics.level == .low ? 0.08 : 0.13))
            )
            .overlay(
                RoundedRectangle(cornerRadius: 6)
                    .strokeBorder(tint.opacity(0.32), lineWidth: 0.75)
            )
        }
        .buttonStyle(.plain)
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityLabel("上下文强度 \(metrics.percent)%，点击控制上下文窗口")
        .help("当前对话上下文强度：\(metrics.percent)%（\(metrics.level.label)）\n未压缩消息：\(metrics.uncompressedMessageCount)/\(metrics.summaryThreshold) 条，活跃字数：\(metrics.activeCharCount)/\(metrics.charThreshold) 字\n点击调整上下文窗口或手动压缩")
        .popover(isPresented: $composerUI.showContextPopover, arrowEdge: .top) {
            contextControlPopover(metrics: metrics)
        }
    }

    private func contextControlPopover(metrics: ConversationContextMetrics) -> some View {
        let tint = contextStrengthColor(metrics.level)
        let presets: [(title: String, msg: Int, chars: Int, keep: Int)] = [
            ("紧凑", 16, 16000, 6),
            ("均衡", 32, 48000, 12),
            ("长窗口", 50, 100000, 18),
            ("超长", 80, 200000, 24),
        ]

        return VStack(alignment: .leading, spacing: 12) {
            HStack {
                Label("上下文窗口控制", systemImage: "gauge.with.needle")
                    .font(.headline)
                Spacer()
                Text("\(metrics.percent)% · \(metrics.level.label)")
                    .font(.caption.bold().monospacedDigit())
                    .foregroundStyle(tint)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 2)
                    .background(tint.opacity(0.14), in: Capsule())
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
                    Text("活跃字符 / 估算 Token")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text("\(metrics.activeCharCount) / \(metrics.charThreshold) 字 · ~\(metrics.estimatedTokens) tok")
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
            .background(Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))

            HStack(spacing: 8) {
                Button {
                    Task { await vm.compactCurrentConversation() }
                } label: {
                    if vm.isCompactingContext {
                        HStack(spacing: 5) {
                            ProgressView().controlSize(.mini)
                            Text("压缩中…")
                        }
                        .frame(maxWidth: .infinity)
                    } else {
                        Label("立即压缩上下文", systemImage: "arrow.down.right.and.arrow.up.left")
                            .frame(maxWidth: .infinity)
                    }
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
                .disabled(!metrics.canCompactNow || vm.isCompactingContext)

                if metrics.hasRollingSummary {
                    Button(role: .destructive) {
                        Task { await vm.clearCurrentRollingSummary() }
                    } label: {
                        Label("清空摘要", systemImage: "trash")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(vm.isCompactingContext)
                }
            }

            Divider()

            VStack(alignment: .leading, spacing: 8) {
                Text("窗口预算预设")
                    .font(.caption.bold())
                    .foregroundStyle(.secondary)

                HStack(spacing: 6) {
                    ForEach(presets, id: \.title) { p in
                        let isSelected = composerUI.draftSummaryThreshold == p.msg &&
                            composerUI.draftCharThreshold == p.chars &&
                            composerUI.draftKeepRecentWindow == p.keep
                        Button {
                            composerUI.draftSummaryThreshold = p.msg
                            composerUI.draftCharThreshold = p.chars
                            composerUI.draftKeepRecentWindow = p.keep
                        } label: {
                            Text(p.title)
                                .font(.caption)
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .tint(isSelected ? .accentColor : .secondary)
                        .controlSize(.small)
                    }
                }

                VStack(spacing: 6) {
                    Stepper(
                        value: $composerUI.draftSummaryThreshold,
                        in: 4...200,
                        step: 4
                    ) {
                        HStack {
                            Text("自动压缩消息阈值")
                                .font(.caption)
                            Spacer()
                            Text("\(composerUI.draftSummaryThreshold) 条")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(
                        value: $composerUI.draftCharThreshold,
                        in: 2000...250000,
                        step: 4000
                    ) {
                        HStack {
                            Text("自动压缩字符预算")
                                .font(.caption)
                            Spacer()
                            Text("\(composerUI.draftCharThreshold) 字")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(
                        value: $composerUI.draftKeepRecentWindow,
                        in: 2...max(2, composerUI.draftSummaryThreshold - 1),
                        step: 2
                    ) {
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
                            await vm.saveContextPolicy(
                                summaryThreshold: composerUI.draftSummaryThreshold,
                                charThreshold: composerUI.draftCharThreshold,
                                keepRecentWindow: keep
                            )
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                    .disabled(
                        composerUI.draftSummaryThreshold == vm.contextSummaryThreshold &&
                        composerUI.draftCharThreshold == vm.contextCharThreshold &&
                        min(composerUI.draftKeepRecentWindow, max(2, composerUI.draftSummaryThreshold - 1)) == vm.contextKeepRecentWindow
                    )
                }
            }
        }
        .padding(14)
        .frame(width: 340)
    }

    private func abbreviatedPath(_ path: String) -> String {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        if path == home {
            return "~"
        }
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
                    return "当前由「\(modName)」担任总控主持人：发送测试或评审目标后，将自动匹配最相关的专家并行作答，并由总控输出最终汇总裁决。"
                }
                return "当前为主持人模式，将依据专家声明的 A2A Skills 自动分诊最相关的专家回答。"
            case "round_robin":
                return "当前为轮流辩论模式，群成员将按序依次发言并互见前序观点。"
            default:
                return "当前为广播并发模式，发送消息后所有成员将同时并行研判并共享上下文，支持拖拽附件到聊天框。"
            }
        }
        guard let agent = directAgent else {
            return "支持拖拽文件到聊天框或点击左下角曲别针添加附件。"
        }
        if agent.isOrchestrator {
            return "总控 Agent 已就绪：发送被测服务地址、OpenAPI 文档、代码仓库路径或 A2A 端点，总控将自动通过 A2A 协议发现并并行/串行调度各专家 Agent 执行测试，并汇总输出质量门禁报告。"
        }
        if !agent.skills.isEmpty {
            let skillList = agent.skills.map(\.id).joined(separator: ", ")
            return "已声明 A2A Skills：\(skillList)。\(agent.description)"
        }
        if agent.isHarnessEnabled {
            return "已启用 Mac Agent Harness：可直接让我执行终端命令、读写本机文件、通过 AppleScript 控制应用或截屏操控桌面。高危与写入操作会弹出确认卡片。"
        }
        return "支持拖拽文件到聊天框或点击左下角曲别针添加图片/文档附件，对话自动沉淀长期记忆。"
    }

    private func handleDroppedAttachments(_ items: [DroppedAttachment]) {
        guard !items.isEmpty else { return }
        Task { await vm.uploadDroppedAttachments(items) }
    }
}

struct MessageBubbleView: View {
    let message: MessageModel
    let agentName: String
    let agentAvatar: String
    let isGroupConversation: Bool
    let isCopied: Bool
    let isCollapsed: Bool
    let isAutoCompressed: Bool
    let isStreamingTurnActive: Bool
    let isAutoCompressBypassed: Bool
    let resolvingApprovalIDs: Set<String>
    let attachmentURLProvider: (String) -> URL?
    let onApproveTool: (String) -> Void
    let onApproveSessionTool: (String) -> Void
    let onRejectTool: (String) -> Void
    let onCopy: () -> Void
    let onBranchFromHere: () -> Void
    let onReply: () -> Void
    let onAvatarTap: () -> Void
    let onToggleCollapse: () -> Void
    let onToggleAutoCompressBypass: () -> Void

    private var isUser: Bool {
        message.senderType == "user"
    }

    private var showActionBar: Bool {
        !isCollapsed && !isAutoCompressed && message.status != "streaming" && message.status != "pending"
    }

    private var canToggleBackToSummary: Bool {
        !isUser && !isCollapsed && !isAutoCompressed && isAutoCompressBypassed && isStreamingTurnActive && message.isLongOutput
    }

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            if isUser {
                Spacer(minLength: 80)
            } else {
                Button {
                    onAvatarTap()
                } label: {
                    Image(systemName: agentAvatar)
                        .font(.body)
                        .foregroundStyle(.tint)
                        .frame(width: 24, height: 24)
                        .background(Color.accentColor.opacity(0.12))
                        .clipShape(Circle())
                }
                .buttonStyle(.plain)
                .padding(.top, 2)
                .accessibilityLabel(isGroupConversation ? "点击进入与 \(agentName) 的私聊" : "点击查看 \(agentName) 的简介")
                .help(isGroupConversation ? "点击进入与 \(agentName) 的私聊" : "点击查看 \(agentName) 的简介")
            }

            VStack(alignment: isUser ? .trailing : .leading, spacing: 6) {
                headerRow

                if isCollapsed {
                    collapsedMessageCard
                } else if isAutoCompressed {
                    autoCompressedSummaryCard
                } else {
                    expandedMessageContent
                }

                if showActionBar {
                    HStack(spacing: 10) {
                        if !message.displayText.isEmpty {
                            Button {
                                onCopy()
                            } label: {
                                Label(isCopied ? "已复制" : "复制", systemImage: isCopied ? "checkmark" : "doc.on.doc")
                                    .font(.caption2)
                                    .foregroundStyle(isCopied ? Color.green : Color.secondary)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(isCopied ? "已复制消息内容" : "复制消息内容")
                            .help("复制此消息文本")
                        }

                        Button {
                            onBranchFromHere()
                        } label: {
                            Label(isGroupConversation ? "转私聊新对话" : "从此新建对话", systemImage: "arrow.triangle.branch")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(isGroupConversation ? "从此位置转入私聊新对话" : "从此位置新建分支对话")
                        .help(isGroupConversation ? "从此位置开启与该专家的私聊新对话" : "从此位置创建新的分支对话")

                        Button {
                            onReply()
                        } label: {
                            Label("回复", systemImage: "arrowshape.turn.up.left")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("引用此消息进行回复")
                        .help("从此消息进行回复")

                        Button {
                            onToggleCollapse()
                        } label: {
                            Label("收起", systemImage: "chevron.up")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("收起此对话消息")
                        .help("收起此条对话以减少页面长度")
                    }
                    .padding(.top, 1)
                }
            }

            if !isUser { Spacer(minLength: 80) }
        }
    }

    private var headerRow: some View {
        HStack(spacing: 6) {
            if isUser {
                collapseToggleButton
            }

            Text(isUser ? "我" : agentName)
                .font(.caption.bold())
                .foregroundStyle(.secondary)

            if message.status == "streaming" {
                ProgressView().controlSize(.mini)
            } else if message.status == "canceled" {
                Text("已停止")
                    .font(.caption2)
                    .foregroundStyle(.orange)
            } else if message.status == "failed" {
                Text("失败")
                    .font(.caption2)
                    .foregroundStyle(.red)
            } else if message.status == "input_required" {
                Text("需要你补充信息")
                    .font(.caption2.bold())
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(Color.blue.opacity(0.16))
                    .foregroundStyle(.blue)
                    .clipShape(Capsule())
            }

            if let ms = message.latencyMS, ms > 0 {
                Text("\(ms)ms")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }

            if isAutoCompressed {
                Text("摘要模式")
                    .font(.caption2.bold())
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(Color.accentColor.opacity(0.14))
                    .foregroundStyle(Color.accentColor)
                    .clipShape(Capsule())
            } else if canToggleBackToSummary {
                Button {
                    onToggleAutoCompressBypass()
                } label: {
                    Label("恢复摘要", systemImage: "arrow.down.right.and.arrow.up.left")
                        .font(.caption2)
                        .foregroundStyle(Color.accentColor)
                }
                .buttonStyle(.plain)
                .help("恢复为自动压缩摘要显示")
            }

            if !isUser {
                collapseToggleButton
            }
        }
    }

    private var collapseToggleButton: some View {
        Button {
            onToggleCollapse()
        } label: {
            HStack(spacing: 2) {
                Image(systemName: isCollapsed ? "chevron.down" : "chevron.up")
                    .font(.system(size: 9, weight: .semibold))
                Text(isCollapsed ? "展开" : "收起")
                    .font(.caption2)
            }
            .foregroundStyle(.secondary)
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .background(Color.secondary.opacity(0.08))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(isCollapsed ? "展开此条对话" : "收起此条对话")
        .help(isCollapsed ? "展开查看完整对话内容" : "收起此条对话以减少长度")
    }

    private var collapsedMessageCard: some View {
        Button {
            onToggleCollapse()
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "text.alignleft")
                    .font(.caption2)
                    .foregroundStyle(.secondary)

                Text(message.collapsedPreviewText)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.tail)

                if !message.toolEvents.isEmpty {
                    Text("工具 \(message.toolEvents.count)")
                        .font(.caption2)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Color.secondary.opacity(0.14))
                        .foregroundStyle(.secondary)
                        .clipShape(Capsule())
                }

                if !message.qaFindings.isEmpty {
                    Text("发现 \(message.qaFindings.count)")
                        .font(.caption2)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Color.orange.opacity(0.15))
                        .foregroundStyle(.orange)
                        .clipShape(Capsule())
                }

                if !message.fileParts.isEmpty {
                    Text("附件 \(message.fileParts.count)")
                        .font(.caption2)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Color.accentColor.opacity(0.14))
                        .foregroundStyle(Color.accentColor)
                        .clipShape(Capsule())
                }

                if message.displayText.count >= 100 {
                    Text("\(message.displayText.count)字")
                        .font(.caption2)
                        .foregroundStyle(.tertiary)
                }

                Image(systemName: "chevron.down")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 7)
            .background(isUser ? Color.accentColor.opacity(0.10) : Color.secondary.opacity(0.08))
            .overlay(
                RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(Color.secondary.opacity(0.18), lineWidth: 0.75)
            )
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .accessibilityLabel("已收起的对话：\(message.collapsedPreviewText)，点击展开")
        .help("点击展开此条对话")
    }

    private var autoCompressedSummaryCard: some View {
        let completedTools = message.toolEvents.filter { $0.status == "completed" }.count
        let runningTools = message.toolEvents.filter { $0.status == "running" }.count
        let awaitingTools = message.toolEvents.filter { $0.status == "awaiting_approval" }.count
        let failedTools = message.toolEvents.filter { $0.status == "failed" || $0.status == "blocked" }.count
        let confirmedFindings = message.qaFindings.filter(\.isConfirmedDefect).count
        let suspectedFindings = message.qaFindings.count - confirmedFindings
        let latestTool = message.toolEvents.last(where: { $0.status == "awaiting_approval" || $0.status == "running" }) ?? message.toolEvents.last
        let latestGovernance = message.qaGovernanceEvents.last
        let excerpt = message.processingSummaryExcerpt

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 8) {
                if message.isProcessing {
                    ProgressView().controlSize(.small)
                } else {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.green)
                }

                VStack(alignment: .leading, spacing: 1) {
                    Text(message.isProcessing
                         ? "输出较长，处理中已自动压缩为摘要"
                         : "本条已处理完成，等待本轮全部处理完后自动展开")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.primary)
                    Text("全部处理完成后将自动展示所有过程与完整内容")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }

                Spacer(minLength: 6)

                Button {
                    onToggleAutoCompressBypass()
                } label: {
                    Label("展开过程", systemImage: "chevron.down")
                        .font(.caption2.weight(.medium))
                }
                .buttonStyle(.bordered)
                .controlSize(.mini)
                .help("临时展开查看实时处理过程")
            }

            // Compact metrics pills
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    if !message.toolEvents.isEmpty {
                        let toolText: String = {
                            var parts = ["已完成 \(completedTools)/\(message.toolEvents.count)"]
                            if runningTools > 0 { parts.append("执行中 \(runningTools)") }
                            if awaitingTools > 0 { parts.append("待确认 \(awaitingTools)") }
                            if failedTools > 0 { parts.append("异常 \(failedTools)") }
                            return "工具 \(parts.joined(separator: " · "))"
                        }()
                        Label(toolText, systemImage: "wrench.and.screwdriver")
                            .font(.caption2)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(awaitingTools > 0 ? Color.orange.opacity(0.16) : Color.secondary.opacity(0.12))
                            .foregroundStyle(awaitingTools > 0 ? .orange : .secondary)
                            .clipShape(Capsule())
                    }

                    if !message.qaGovernanceEvents.isEmpty {
                        Label("治理阶段 \(message.qaGovernanceEvents.count)", systemImage: "shield.lefthalf.filled")
                            .font(.caption2)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(Color.purple.opacity(0.12))
                            .foregroundStyle(.purple)
                            .clipShape(Capsule())
                    }

                    if !message.qaFindings.isEmpty {
                        Label("确认 \(confirmedFindings) · 疑似 \(suspectedFindings)", systemImage: "exclamationmark.triangle")
                            .font(.caption2)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(confirmedFindings > 0 ? Color.red.opacity(0.14) : Color.orange.opacity(0.14))
                            .foregroundStyle(confirmedFindings > 0 ? .red : .orange)
                            .clipShape(Capsule())
                    }

                    if !message.displayText.isEmpty {
                        Label("已输出 \(message.displayText.count) 字", systemImage: "doc.text")
                            .font(.caption2)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(Color.accentColor.opacity(0.12))
                            .foregroundStyle(Color.accentColor)
                            .clipShape(Capsule())
                    }
                }
            }

            if awaitingTools > 0 {
                HStack(spacing: 5) {
                    Image(systemName: "hand.raised.fill")
                        .font(.caption2)
                    Text("有 \(awaitingTools) 项操作等待批准，请在下方输入框上方确认")
                        .font(.caption2.weight(.medium))
                }
                .foregroundStyle(.orange)
            }

            if let tool = latestTool {
                HStack(spacing: 6) {
                    Text("当前步骤 #\(tool.stepIndex)")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(tool.displayName)
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.primary)
                    if !tool.summary.isEmpty {
                        Text(tool.summary)
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            } else if let gov = latestGovernance, let stageName = gov.stageName ?? gov.summary, !stageName.isEmpty {
                HStack(spacing: 6) {
                    Text("最新阶段")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(stageName)
                        .font(.caption2)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }

            if !excerpt.isEmpty {
                Text(excerpt)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 6)
                    .background(Color(nsColor: .textBackgroundColor).opacity(0.65))
                    .clipShape(RoundedRectangle(cornerRadius: 7))
            }
        }
        .padding(11)
        .frame(maxWidth: 560, alignment: .leading)
        .background(Color.accentColor.opacity(0.06))
        .overlay(
            RoundedRectangle(cornerRadius: 12)
                .strokeBorder(Color.accentColor.opacity(0.28), lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 12))
    }

    @ViewBuilder
    private var expandedMessageContent: some View {
        if !message.fileParts.isEmpty {
            VStack(alignment: isUser ? .trailing : .leading, spacing: 6) {
                ForEach(Array(message.fileParts.enumerated()), id: \.offset) { _, filePart in
                    if filePart.isImage, let attID = filePart.attachmentID, let url = attachmentURLProvider(attID) {
                        AsyncImage(url: url) { phase in
                            switch phase {
                            case .success(let image):
                                image
                                    .resizable()
                                    .scaledToFit()
                                    .frame(maxWidth: 260, maxHeight: 200)
                                    .clipShape(RoundedRectangle(cornerRadius: 8))
                            default:
                                Label(filePart.name ?? "图片", systemImage: "photo")
                                    .font(.caption)
                                    .padding(8)
                                    .background(Color.secondary.opacity(0.1))
                                    .clipShape(RoundedRectangle(cornerRadius: 8))
                            }
                        }
                    } else {
                        HStack(spacing: 6) {
                            Image(systemName: "doc.text.fill")
                                .foregroundStyle(.tint)
                            Text(filePart.name ?? "附件")
                                .font(.caption)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.secondary.opacity(0.12))
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                    }
                }
            }
        }

        if !message.qaGovernanceEvents.isEmpty {
            QAGovernanceEventsView(events: message.qaGovernanceEvents)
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
                        attachmentURLProvider: attachmentURLProvider,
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
                    QAFindingCardView(finding: finding)
                }
            }
        }

        if !message.displayText.isEmpty || (message.status == "streaming" && message.toolEvents.isEmpty && message.qaFindings.isEmpty && message.qaGovernanceEvents.isEmpty) || message.status == "failed" {
            Group {
                if message.status == "failed" {
                    Text(message.errorMessage ?? "执行失败")
                        .foregroundStyle(.red)
                } else if message.displayText.isEmpty && message.status == "streaming" {
                    Text("思考中…")
                        .foregroundStyle(.secondary)
                } else {
                    Text(LocalizedStringKey(message.displayText))
                        .textSelection(.enabled)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .background(isUser ? Color.accentColor.opacity(0.16) : Color.secondary.opacity(0.1))
            .clipShape(RoundedRectangle(cornerRadius: 12))
        }
    }
}

struct AgentProfileSheetView: View {
    let agent: AgentModel
    let onEdit: () -> Void
    let onClose: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 12) {
                Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                    .font(.title2)
                    .foregroundStyle(.tint)
                    .frame(width: 44, height: 44)
                    .background(Color.accentColor.opacity(0.14))
                    .clipShape(Circle())
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 4) {
                    Text(agent.name)
                        .font(.title3.bold())
                    HStack(spacing: 6) {
                        Text(agent.isOrchestrator ? "总控编排 Agent" : "专家 Agent")
                            .font(.caption2.bold())
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(agent.isOrchestrator ? Color.purple.opacity(0.15) : Color.accentColor.opacity(0.14))
                            .foregroundStyle(agent.isOrchestrator ? .purple : .accentColor)
                            .clipShape(Capsule())

                        Text(agent.type == "remote" ? "远程 A2A" : "本地托管")
                            .font(.caption2)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(Color.secondary.opacity(0.14))
                            .foregroundStyle(.secondary)
                            .clipShape(Capsule())

                        if let modelBadge = agent.modelBadgeText {
                            Text(modelBadge)
                                .font(.caption2)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(Color.blue.opacity(0.12))
                                .foregroundStyle(.blue)
                                .clipShape(Capsule())
                        }
                    }
                }

                Spacer()

                Button("关闭", action: onClose)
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

                    if !agent.skills.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("擅长技能 (\(agent.skills.count))")
                                .font(.caption.bold())
                                .foregroundStyle(.secondary)
                            ForEach(agent.skills) { skill in
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(skill.name)
                                        .font(.caption.bold())
                                    if !skill.description.isEmpty {
                                        Text(skill.description)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                }
                                .padding(8)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(Color.secondary.opacity(0.08))
                                .clipShape(RoundedRectangle(cornerRadius: 8))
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
                            Text("本机操作 Harness：已开启（\(cfg.policyDisplayName)，工具组：\(cfg.toolGroups.joined(separator: ", "))）")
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
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                                .padding(10)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(Color.secondary.opacity(0.08))
                                .clipShape(RoundedRectangle(cornerRadius: 8))
                        }
                    }
                }
            }

            Divider()

            HStack {
                Spacer()
                Button("编辑配置", action: onEdit)
                    .buttonStyle(.bordered)
                Button("完成", action: onClose)
                    .buttonStyle(.borderedProminent)
            }
        }
        .padding(20)
        .frame(minWidth: 420, idealWidth: 500, maxWidth: 580, minHeight: 340, idealHeight: 440, maxHeight: 560)
    }
}

struct AgentCardInspectorView: View {
    let agent: AgentModel
    let onClose: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("\(agent.name) — A2A Agent Card")
                    .font(.title3.bold())
                Spacer()
                Button("关闭", action: onClose)
            }
            Text("端点: \(agent.endpointURL)")
                .font(.caption)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)

            ScrollView {
                Text(prettyJSON(agent.agentCardJSON))
                    .font(.system(.caption, design: .monospaced))
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
            }
            .background(Color.secondary.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: 8))
        }
        .padding(20)
        .frame(minWidth: 440, idealWidth: 540, maxWidth: 640, minHeight: 340, idealHeight: 420, maxHeight: 520)
    }

    private func prettyJSON(_ raw: String) -> String {
        guard let data = raw.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data),
              let pretty = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]),
              let str = String(data: pretty, encoding: .utf8) else {
            return raw
        }
        return str
    }
}

private struct OptionalIconOnlyLabelStyle: ViewModifier {
    let iconOnly: Bool

    @ViewBuilder
    func body(content: Content) -> some View {
        if iconOnly {
            content.labelStyle(.iconOnly)
        } else {
            content
        }
    }
}
