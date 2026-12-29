import AppKit
import SwiftUI
import UniformTypeIdentifiers

@MainActor
final class ChatComposerUIState: ObservableObject {
    @Published var isChatAreaDropTargeted: Bool = false
    @Published var isComposerAreaDropTargeted: Bool = false
    @Published var isTextInputDropTargeted: Bool = false
    @Published var isComposerFocused: Bool = false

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
            Text(agent.name)
                .font(.headline)
                .lineLimit(1)
                .truncationMode(.tail)
                .layoutPriority(1)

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
                                }
                            )
                            .id(msg.id)
                        }
                    }
                }
                .padding(16)
            }
            .onChange(of: vm.messages.last?.contentVersion) { _, _ in
                if let lastID = vm.messages.last?.id {
                    withAnimation(.easeOut(duration: 0.15)) {
                        proxy.scrollTo(lastID, anchor: .bottom)
                    }
                }
            }
        }
    }

    private var composerBar: some View {
        VStack(spacing: 8) {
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
                } else {
                    Button {
                        Task { await vm.sendMessage() }
                    } label: {
                        Label("发送", systemImage: "paperplane.fill")
                    }
                    .buttonStyle(.borderedProminent)
                    .fixedSize()
                    .padding(.bottom, 2)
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
                .help("在 Finder 中打开当前操作空间")

                Button {
                    Task { await vm.updateConversationWorkingDir("") }
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .help("清除自定义目录，恢复默认操作空间")
            }

            Spacer(minLength: 0)
        }
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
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
    let resolvingApprovalIDs: Set<String>
    let attachmentURLProvider: (String) -> URL?
    let onApproveTool: (String) -> Void
    let onApproveSessionTool: (String) -> Void
    let onRejectTool: (String) -> Void

    private var isUser: Bool {
        message.senderType == "user"
    }

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            if isUser {
                Spacer(minLength: 80)
            } else {
                Image(systemName: agentAvatar)
                    .font(.body)
                    .foregroundStyle(.tint)
                    .frame(width: 24, height: 24)
                    .background(Color.accentColor.opacity(0.12))
                    .clipShape(Circle())
                    .padding(.top, 2)
            }

            VStack(alignment: isUser ? .trailing : .leading, spacing: 6) {
                HStack(spacing: 6) {
                    Text(isUser ? "我" : agentName)
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    if message.status == "streaming" {
                        ProgressView().controlSize(.mini)
                    } else if message.status == "canceled" {
                        Text("已停止")
                            .font(.caption2)
                            .foregroundStyle(.orange)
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
                }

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

            if !isUser { Spacer(minLength: 80) }
        }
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
        .frame(width: 560, height: 420)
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
