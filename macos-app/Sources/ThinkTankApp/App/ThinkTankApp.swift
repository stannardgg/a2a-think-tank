import AppKit
import SwiftUI

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    var onTerminate: (() -> Void)?
    var openMainWindow: (() -> Void)?
    let menuBarController = MenuBarStatusController()
    private var reopenObserver: NSObjectProtocol?

    func applicationWillFinishLaunching(_ notification: Notification) {
        reopenObserver = NotificationCenter.default.addObserver(
            forName: .thinkTankRequestOpenMainWindow,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.openMainWindow?()
            }
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag {
            openMainWindow?()
        }
        return true
    }

    func applicationWillTerminate(_ notification: Notification) {
        menuBarController.stop()
        onTerminate?()
    }
}

extension Notification.Name {
    static let thinkTankRequestOpenMainWindow = Notification.Name("ThinkTank.RequestOpenMainWindow")
}

@main
struct ThinkTankApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @Environment(\.openWindow) private var openWindow
    @StateObject private var sidecar = SidecarManager()
    @StateObject private var wsClient = WebSocketClient()
    @StateObject private var vm = ThinkTankViewModel()

    var body: some Scene {
        WindowGroup("A2A Agents 智囊团", id: "main") {
            MainContentView(sidecar: sidecar, wsClient: wsClient, vm: vm)
                .frame(minWidth: 780, minHeight: 560)
                .onAppear {
                    let manager = sidecar
                    appDelegate.openMainWindow = {
                        openWindow(id: "main")
                        NSApp.activate(ignoringOtherApps: true)
                    }
                    appDelegate.onTerminate = {
                        // Must be synchronous: async work scheduled here may never run before exit,
                        // which would orphan the Go sidecar process after Cmd+Q.
                        manager.stop()
                    }
                    let viewModel = vm
                    wsClient.onEvent = { env in
                        viewModel.handleStreamEvent(env)
                    }
                    wsClient.onReconnect = {
                        viewModel.handleWebSocketReconnected()
                    }
                    wsClient.onResync = { convID in
                        viewModel.handleWebSocketResync(conversationID: convID)
                    }
                    appDelegate.menuBarController.start(vm: vm, sidecar: sidecar, wsClient: wsClient)
                    sidecar.start()
                }
                .onChange(of: sidecar.port) { _, newPort in
                    if let port = newPort {
                        let token = sidecar.authToken
                        wsClient.connect(port: port, authToken: token)
                        vm.bind(port: port, authToken: token)
                    }
                }
        }
        .defaultSize(width: 1120, height: 740)
        .commands {
            CommandGroup(replacing: .newItem) {
                Button("打开主窗口") {
                    openWindow(id: "main")
                    NSApp.activate(ignoringOtherApps: true)
                }
                .keyboardShortcut("0", modifiers: .command)

                Button("新建 Agent") {
                    vm.openCreateAgent()
                }
                .keyboardShortcut("n", modifiers: .command)

                Button("新建群聊") {
                    vm.openCreateGroup()
                }
                .keyboardShortcut("n", modifiers: [.command, .shift])
                .disabled(vm.agents.isEmpty)

                Button("Agent 市场") {
                    vm.openAgentCatalog()
                }
                .keyboardShortcut("m", modifiers: [.command, .shift])
            }

            CommandGroup(after: .textEditing) {
                Button("在当前会话中搜索") {
                    vm.openInChatSearch()
                }
                .keyboardShortcut("f", modifiers: .command)
                .disabled(vm.currentConversation == nil)

                Button("全局搜索历史消息") {
                    vm.openGlobalSearch()
                }
                .keyboardShortcut("k", modifiers: .command)

                Divider()

                Button("停止当前生成") {
                    Task { await vm.stopStreaming() }
                }
                .keyboardShortcut(".", modifiers: .command)
                .disabled(!vm.isStreaming)

                Divider()

                Button("自定义聊天背景…") {
                    vm.openBackgroundPicker()
                }
                .disabled(vm.currentConversation == nil)
            }
        }

        Settings {
            SettingsView(vm: vm, isStandaloneWindow: true)
        }
    }
}

private enum PendingDeleteTarget: Identifiable {
    case agent(AgentModel)
    case group(ConversationModel)
    case branch(ConversationModel)

    var id: String {
        switch self {
        case .agent(let a): return "agent-\(a.id)"
        case .group(let g): return "group-\(g.id)"
        case .branch(let b): return "branch-\(b.id)"
        }
    }

    var title: String {
        switch self {
        case .agent(let a): return "确定删除 Agent「\(a.name)」？"
        case .group(let g): return "确定删除群聊「\(g.title)」？"
        case .branch(let b): return "确定删除分支对话「\(b.title)」？"
        }
    }

    var warningMessage: String {
        switch self {
        case .agent:
            return "删除后将永久移除该 Agent 的人设指令、技能声明、独立 API 配置及其单聊记录，无法撤销。"
        case .group:
            return "删除后将永久移除该群聊及其全部历史对话消息，无法撤销。"
        case .branch:
            return "删除后将永久移除该分支对话中的全部消息，原会话不受影响，无法撤销。"
        }
    }
}

@MainActor
private final class MainContentUIState: ObservableObject {
    @Published var pendingDelete: PendingDeleteTarget?
}

struct MainContentView: View {
    @ObservedObject var sidecar: SidecarManager
    @ObservedObject var wsClient: WebSocketClient
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = MainContentUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        NavigationSplitView {
            sidebarView
                .navigationSplitViewColumnWidth(min: 228, ideal: 268, max: 340)
        } detail: {
            detailView
                .toolbar {
                    ToolbarItemGroup(placement: .primaryAction) {
                        Button {
                            vm.openGlobalSearch()
                        } label: {
                            Label("搜索历史", systemImage: "magnifyingglass")
                        }
                        .help("全局搜索历史会话消息 (⌘K)")

                        Button {
                            vm.openAgentCatalog()
                        } label: {
                            Label("Agent 市场", systemImage: "storefront")
                        }
                        .help("浏览远程 A2A Agent 目录并一键接入 (⌘⇧M)")

                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理中心", systemImage: "shield.lefthalf.filled")
                        }
                        .help("QA 专家套件、环境隔离、证据链门禁、Scope 白名单与 5xx 熔断")

                        Button {
                            vm.openScheduledAgentsManager()
                        } label: {
                            Label("定时 Agent", systemImage: "clock.arrow.circlepath")
                        }
                        .help("管理定时 Agent（含定时清理沙箱缓存计划与执行记录）")

                        Button {
                            vm.openHarnessInspector()
                        } label: {
                            Label("本机控制", systemImage: "laptopcomputer.and.arrow.down")
                        }
                        .help("Mac Harness 权限检测、内置工具与操作审计")

                        Button {
                            vm.openTokenUsageDashboard()
                        } label: {
                            Label("Token 用量", systemImage: "chart.bar.xaxis")
                        }
                        .help("实时查看各对话与每日 Token 消耗统计")

                        Button {
                            vm.openMemoryManager()
                        } label: {
                            Label("记忆管理", systemImage: "brain")
                        }
                        .help("查看与管理长期记忆")

                        Button {
                            vm.openSettings()
                        } label: {
                            Label("全局设置", systemImage: "gearshape")
                        }
                        .help("配置模型供应商、API Key、上下文策略与缓存清理 (⌘,)")
                    }
                }
        }
        .overlay(alignment: .bottom) {
            if let toast = vm.toast {
                GlobalToastOverlay(
                    toast: toast,
                    onUndo: toast.undoTitle != nil ? { vm.triggerToastUndo() } : nil,
                    onDismiss: { vm.dismissToast() }
                )
                .padding(.bottom, 18)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
                .zIndex(50)
            }
        }
        .animation(AppTheme.Motion.overlay(isPresented: vm.toast != nil, reduceMotion: reduceMotion), value: vm.toast?.id)
        .confirmationDialog(
            ui.pendingDelete?.title ?? "",
            isPresented: Binding(
                get: { ui.pendingDelete != nil },
                set: { if !$0 { ui.pendingDelete = nil } }
            ),
            titleVisibility: .visible,
            presenting: ui.pendingDelete
        ) { target in
            Button("确认删除", role: .destructive) {
                ui.pendingDelete = nil
                Task {
                    switch target {
                    case .agent(let a): await vm.deleteAgent(a)
                    case .group(let g): await vm.deleteGroup(g)
                    case .branch(let b): await vm.deleteBranchedConversation(b)
                    }
                }
            }
            Button("取消", role: .cancel) {
                ui.pendingDelete = nil
            }
        } message: { target in
            Text(target.warningMessage)
        }
        .sheet(isPresented: $vm.showAgentForm) {
            AgentFormView(
                agent: vm.editingAgent,
                availableGlobalSkills: vm.globalSkills,
                onRefreshGlobalSkills: {
                    Task { await vm.refreshGlobalSkills(forceRescan: true) }
                },
                isSaving: vm.isSavingAgent,
                errorMessage: vm.sheetErrorMessage,
                onDismissError: { vm.sheetErrorMessage = nil },
                onDiscover: { url, auth in
                    try await vm.discoverRemoteAgent(endpointURL: url, authHeader: auth)
                },
                onCancel: { vm.showAgentForm = false },
                onSave: { submission in
                    Task {
                        await vm.saveAgent(submission)
                    }
                },
                onOpenCatalog: {
                    vm.openAgentCatalogFromForm()
                },
                onLoadCatalogSources: {
                    await vm.refreshCatalogSources()
                    return vm.catalogSources
                },
                onPublishToCatalog: { submission in
                    try await vm.publishAgentToCatalog(
                        agentID: submission.agentID,
                        sourceID: submission.sourceID,
                        slug: submission.slug,
                        category: submission.category,
                        tags: submission.tags,
                        vendor: submission.vendor,
                        trustLevel: submission.trustLevel
                    )
                }
            )
        }
        .sheet(isPresented: $vm.showGroupForm) {
            GroupFormView(
                group: vm.editingGroup,
                allAgents: vm.agents,
                isSaving: vm.isSavingGroup,
                errorMessage: vm.sheetErrorMessage,
                onDismissError: { vm.sheetErrorMessage = nil },
                onCancel: { vm.showGroupForm = false },
                onSave: { id, title, mode, moderatorAgentID, maxRounds, autoGenerateConclusionCard, memberIDs in
                    Task {
                        await vm.saveGroup(
                            id: id,
                            title: title,
                            groupMode: mode,
                            moderatorAgentID: moderatorAgentID,
                            maxRounds: maxRounds,
                            memberIDs: memberIDs,
                            autoGenerateConclusionCard: autoGenerateConclusionCard
                        )
                    }
                }
            )
        }
        .sheet(isPresented: $vm.showSettings) {
            SettingsView(vm: vm, isStandaloneWindow: false)
        }
        .sheet(isPresented: $vm.showGlobalSearch) {
            GlobalMessageSearchSheet(vm: vm)
        }
        .sheet(isPresented: $vm.showMemoryManager) {
            MemoryManagerView(vm: vm)
        }
        .sheet(isPresented: $vm.showConclusionCardPanel) {
            ConclusionCardPanelView(vm: vm)
        }
        .sheet(isPresented: $vm.showReplaySheet) {
            ConversationReplayView(vm: vm)
        }
        .sheet(isPresented: $vm.showHarnessInspector) {
            HarnessInspectorView(vm: vm)
        }
        .sheet(isPresented: $vm.showQASuiteManager) {
            QASuiteView(vm: vm)
                .conversationLinkHandler(vm: vm, hostSheetToastOverlay: true)
        }
        .sheet(isPresented: $vm.showScheduledAgentsSheet) {
            ScheduledAgentsView(vm: vm)
        }
        .sheet(isPresented: $vm.showTokenUsageSheet) {
            TokenUsageDashboardView(vm: vm)
        }
        .sheet(isPresented: $vm.showAgentCatalog) {
            RemoteAgentCatalogView(vm: vm)
        }
        .sheet(item: $vm.inspectingCardAgent) { agent in
            AgentCardInspectorView(agent: agent) {
                vm.inspectingCardAgent = nil
            }
        }
        .sheet(item: $vm.profileAgent) { agent in
            AgentProfileSheetView(
                agent: agent,
                onEdit: {
                    vm.profileAgent = nil
                    vm.openEditAgent(agent)
                },
                onClose: {
                    vm.profileAgent = nil
                }
            )
        }
        .conversationLinkHandler(vm: vm)
    }

    // MARK: - Sidebar

    private var sidebarView: some View {
        VStack(spacing: 0) {
            List(selection: Binding(
                get: { vm.selection },
                set: { newSel in
                    vm.select(newSel)
                }
            )) {
                Section("智囊团群聊") {
                    if vm.groupConversations.isEmpty {
                        Text("点击顶部群聊图标创建多 Agent 群")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else {
                        ForEach(vm.groupConversations) { group in
                            let itemSel = SidebarSelection.group(group.id)
                            HStack(spacing: 10) {
                                Image(systemName: "person.3.fill")
                                    .foregroundStyle(.tint)
                                    .frame(width: 22)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(group.title)
                                        .font(.body.weight(.medium))
                                        .lineLimit(1)
                                    Text("\(group.memberAgentIDs.count) 位专家 · \(AppLabels.groupModeLabel(group.groupMode))")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                                Spacer(minLength: 4)
                                sidebarActivityIndicator(for: itemSel)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                            .tag(itemSel)
                            .contextMenu {
                                Button("编辑群聊") { vm.openEditGroup(group) }
                                Divider()
                                Button("删除群聊", role: .destructive) {
                                    ui.pendingDelete = .group(group)
                                }
                            }
                        }
                    }
                }

                if !vm.branchedConversations.isEmpty {
                    Section("分支对话") {
                        ForEach(vm.branchedConversations) { branch in
                            let itemSel = SidebarSelection.branch(branch.id)
                            HStack(spacing: 10) {
                                Image(systemName: "arrow.triangle.branch")
                                    .foregroundStyle(.tint)
                                    .frame(width: 22)
                                    .accessibilityHidden(true)
                                Text(branch.title)
                                    .font(.body)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                sidebarActivityIndicator(for: itemSel)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                            .tag(itemSel)
                            .contextMenu {
                                Button("删除分支对话", role: .destructive) {
                                    ui.pendingDelete = .branch(branch)
                                }
                            }
                        }
                    }
                }

                if !vm.orchestratorAgents.isEmpty {
                    Section("总控编排 Agent") {
                        ForEach(vm.orchestratorAgents) { agent in
                            sidebarAgentRow(agent)
                        }
                    }
                }

                Section("专家 Agent（单聊）") {
                    if vm.specialistAgents.isEmpty {
                        Text("点击 + 创建专家或导入测试套件")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else {
                        ForEach(vm.specialistAgents) { agent in
                            sidebarAgentRow(agent)
                        }
                    }
                }
            }
            .listStyle(.sidebar)
            .navigationTitle("智囊团")
            .toolbar {
                ToolbarItemGroup {
                    Menu {
                        Button {
                            vm.openCreateAgent()
                        } label: {
                            Label("新建自定义 Agent (⌘N)", systemImage: "plus.circle")
                        }
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("导入测试专家套件…", systemImage: "shield.lefthalf.filled")
                        }
                        Button {
                            Task { await vm.createMacOperatorPreset() }
                        } label: {
                            Label("一键创建 Mac 操作助手", systemImage: "laptopcomputer")
                        }
                        Button {
                            Task { _ = await vm.ensureSandboxCleanerScheduledAgent() }
                        } label: {
                            Label("一键创建沙箱清理定时 Agent", systemImage: "clock.arrow.circlepath")
                        }
                    } label: {
                        Label("新建 Agent", systemImage: "plus")
                    }
                    .accessibilityLabel("新建 Agent 或导入测试套件")
                    .help("新建 Agent、导入测试套件或创建 Mac 操作助手")

                    Button {
                        vm.openCreateGroup()
                    } label: {
                        Label("新建群聊", systemImage: "person.3.sequence.fill")
                    }
                    .accessibilityLabel("新建群聊")
                    .help("创建多 Agent 群聊 (⌘⇧N)")
                    .disabled(vm.agents.isEmpty)
                }
            }

            Divider()
            sidebarCatalogEntry
            Divider()
            sidebarDailyTokenFooter
            Divider()
            HStack(spacing: 6) {
                Circle()
                    .fill(statusDotColor)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
                Text(statusSummary)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer()
                if case .failed = sidecar.state {
                    Button("重试") {
                        sidecar.start()
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, defaultForeground: .accentColor, horizontalPadding: 6, verticalPadding: 2))
                    .font(.caption.weight(.medium))
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("后端连接状态：\(statusSummary)")
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
        }
    }

    @ViewBuilder
    private func sidebarActivityIndicator(for item: SidebarSelection) -> some View {
        switch vm.sidebarActivity(for: item) {
        case .awaitingApproval:
            SidebarAwaitingApprovalBadge()

        case .streaming:
            RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .accentColor)
                .accessibilityLabel("后台生成中")

        case .idle:
            if vm.hasUnsavedDraft(for: item) {
                Text("草稿")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(AppTheme.subtleFill, in: Capsule())
            }
        }
    }

    @ViewBuilder
    private var detailView: some View {
        ZStack {
            if let conv = vm.currentConversation {
                ChatView(vm: vm, conversation: conv)
                    .transition(.opacity)
            } else if vm.isLoadingConversation {
                if vm.showConversationSkeleton {
                    ScrollView {
                        ChatHistorySkeletonView()
                            .padding(16)
                    }
                    .transition(.opacity)
                } else {
                    Color.clear
                }
            } else {
                welcomeEmptyView
                    .transition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .animation(.easeOut(duration: 0.10), value: vm.currentConversation?.id)
        .animation(AppTheme.Motion.surfaceCrossfade(reduceMotion: reduceMotion), value: vm.showConversationSkeleton)
    }

    private var welcomeEmptyView: some View {
        VStack(spacing: 22) {
            if vm.needsAPIKeySetup {
                HStack(spacing: 12) {
                    Image(systemName: "key.fill")
                        .font(.title3)
                        .foregroundStyle(.orange)
                        .accessibilityHidden(true)

                    VStack(alignment: .leading, spacing: 2) {
                        Text("尚未配置默认模型 API Key")
                            .font(.callout.weight(.semibold))
                        Text("当前默认供应商为 \(LLMProviderPreset.find(vm.llmProvider)?.displayName ?? vm.llmProvider)，发送消息前请先填写 API Key，或切换为离线 Mock 体验。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    Spacer(minLength: 8)

                    Button("先用 Mock 体验") {
                        Task { await vm.switchToMockProvider() }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                    Button("配置 API Key") {
                        vm.openSettings()
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                }
                .padding(14)
                .frame(maxWidth: 640)
                .background(Color.orange.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                        .strokeBorder(Color.orange.opacity(0.32), lineWidth: 1)
                )
            }

            VStack(spacing: 12) {
                Image(systemName: "bubble.left.and.bubble.right.fill")
                    .font(.system(size: 44))
                    .foregroundStyle(.tint)
                    .accessibilityHidden(true)

                Text("A2A Agents 智囊团")
                    .font(.title2.bold())

                Text("在左侧选择专家或群聊，或通过下方快捷入口快速搭建多 Agent 协作环境。")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 460)
            }

            // Strictly <= 3 visible decisions (no duplicated toolbar buttons)
            HStack(spacing: 12) {
                Button {
                    vm.openQASuiteManager()
                } label: {
                    Label("测试总控与专家套件", systemImage: "point.3.connected.trianglepath.dotted")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .large))

                Button {
                    vm.openCreateAgent()
                } label: {
                    Label("新建自定义 Agent", systemImage: "plus.circle")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .large))

                if !vm.agents.isEmpty {
                    Button {
                        vm.openCreateGroup()
                    } label: {
                        Label("组建多 Agent 群聊", systemImage: "person.3.fill")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .large))
                } else {
                    AsyncActionButton(
                        isLoading: vm.isCreatingMacOperator,
                        loadingTitle: "创建中…",
                        spinnerTint: .accentColor
                    ) {
                        Task { await vm.createMacOperatorPreset() }
                    } label: {
                        Label("创建 Mac 操作助手", systemImage: "laptopcomputer")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .large))
                }
            }

            Text("快捷键：⌘K 全局搜索 · ⌘N 新建 Agent · ⌘⇧M Agent 市场 · ⌘, 全局设置")
                .font(.caption)
                .foregroundStyle(.tertiary)
        }
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder
    private func sidebarAgentRow(_ agent: AgentModel) -> some View {
        let tint = AppTheme.agentTint(for: agent.id, isOrchestrator: agent.isOrchestrator)
        let itemSel = SidebarSelection.agent(agent.id)

        HStack(spacing: 10) {
            Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                .foregroundStyle(tint)
                .frame(width: 22)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 4) {
                    Text(agent.name)
                        .font(.body.weight(.medium))
                        .lineLimit(1)
                    if agent.isOrchestrator {
                        Text("总控")
                            .font(.caption2.bold())
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(tint.opacity(0.16), in: Capsule())
                            .foregroundStyle(tint)
                    } else if vm.hasActiveScheduledTask(forAgentID: agent.id) {
                        Text("定时")
                            .font(.caption2.bold())
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.teal.opacity(0.16), in: Capsule())
                            .foregroundStyle(.teal)
                            .help("该 Agent 已绑定运行中的定时任务")
                    } else if agent.isHarnessEnabled {
                        Image(systemName: agent.hasA2AToolsEnabled ? "antenna.radiowaves.left.and.right" : "laptopcomputer")
                            .font(.caption2)
                            .foregroundStyle(.green)
                            .help(agent.hasA2AToolsEnabled ? "已启用 A2A + 本机工具能力" : "已启用本机操作工具")
                    }
                }
                if !agent.skills.isEmpty {
                    Text(agent.skills.map { $0.name.isEmpty ? $0.id : $0.name }.joined(separator: " · "))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                } else if let badge = agent.modelBadgeText {
                    Text(badge)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                } else if !agent.description.isEmpty {
                    Text(agent.description)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 4)
            sidebarActivityIndicator(for: itemSel)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .tag(itemSel)
        .contextMenu {
            Button("编辑 Agent") { vm.openEditAgent(agent) }
            Button("查看 Agent Card") { vm.inspectingCardAgent = agent }
            Divider()
            Button("删除", role: .destructive) {
                ui.pendingDelete = .agent(agent)
            }
        }
    }

    private var sidebarCatalogEntry: some View {
        Button {
            vm.openAgentCatalog()
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "storefront.fill")
                    .font(.callout)
                    .foregroundStyle(.tint)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 1) {
                    Text("Agent 市场")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.primary)
                    Text("发现并一键接入远程 A2A Agent")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                Text("⌘⇧M")
                    .font(.caption2.monospaced())
                    .foregroundStyle(.tertiary)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .contentShape(Rectangle())
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: .accentColor,
                cornerRadius: AppTheme.Radius.md,
                drawsChrome: false
            )
        )
        .help("打开 Agent 市场：浏览目录、探活、一键接入与发布 (⌘⇧M)")
        .accessibilityLabel("打开 Agent 市场")
    }

    private var sidebarDailyTokenFooter: some View {
        let today = vm.effectiveTodayTokenUsage
        return Button {
            vm.openTokenUsageDashboard()
        } label: {
            SidebarDailyTokenFooterContent(today: today)
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: .accentColor,
                cornerRadius: AppTheme.Radius.md,
                drawsChrome: false
            )
        )
        .padding(.horizontal, 6)
        .padding(.vertical, 3)
        .help("今日累计消耗：总 \(TokenNumberFormatter.exact(today.totalTokens))（输入 \(TokenNumberFormatter.exact(today.inputTokens)) / 输出 \(TokenNumberFormatter.exact(today.outputTokens))）\n点击打开完整 Token 用量统计面板")
    }

    private var statusDotColor: Color {
        switch sidecar.state {
        case .running: return wsClient.isConnected ? .green : .orange
        case .starting: return .yellow
        case .stopped: return .gray
        case .failed: return .red
        }
    }

    private var statusSummary: String {
        switch sidecar.state {
        case .running(let port, _):
            return wsClient.isConnected ? "后端 :\(port) · 实时已连接" : "后端 :\(port) · 重连中"
        case .starting:
            return "正在启动本地服务…"
        case .stopped:
            return "本地服务未启动"
        case .failed(let msg):
            return msg
        }
    }
}

@MainActor
private final class BreathingBadgeState: ObservableObject {
    @Published var breathing: Bool = false
}

private struct SidebarAwaitingApprovalBadge: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var state = BreathingBadgeState()

    var body: some View {
        HStack(spacing: 3) {
            Image(systemName: "hand.raised.fill")
                .font(.system(size: 9))
            Text("待批")
                .font(.caption2.bold())
        }
        .padding(.horizontal, 5)
        .padding(.vertical, 2)
        .background(Color.orange.opacity(0.16), in: Capsule())
        .overlay(
            Capsule()
                .strokeBorder(Color.orange.opacity(state.breathing ? 0.65 : 0.22), lineWidth: 1)
        )
        .foregroundStyle(.orange)
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true)) {
                state.breathing = true
            }
        }
        .onDisappear {
            state.breathing = false
        }
        .accessibilityLabel("有待批准的工具操作")
    }
}

private struct SidebarDailyTokenFooterContent: View {
    let today: EffectiveTokenUsage
    @Environment(\.isCardHovered) private var isHovered
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 5) {
                Image(systemName: "chart.bar.xaxis")
                    .font(.caption2)
                    .foregroundStyle(.tint)
                Text("今日 Token")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.primary)
                if today.isLive {
                    PulsingDotIndicator(color: .green, size: 6)
                }
                Spacer()
                Text(TokenNumberFormatter.exact(today.totalTokens))
                    .font(.caption.bold().monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.primary)
            }
            HStack(spacing: 8) {
                Text("入 \(TokenNumberFormatter.compact(today.inputTokens))")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.blue)
                Text("出 \(TokenNumberFormatter.compact(today.outputTokens))")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.purple)
                Spacer()
                HStack(spacing: 2) {
                    Text("查看详情")
                        .font(.caption2.weight(isHovered ? .medium : .regular))
                    Image(systemName: "chevron.right")
                        .font(.system(size: 8, weight: .semibold))
                        .opacity(isHovered ? 1 : 0.45)
                }
                .foregroundStyle(isHovered ? Color.accentColor : Color.secondary.opacity(0.65))
                .offset(x: (!reduceMotion && isHovered) ? 2 : 0)
                .animation(AppTheme.Motion.hover, value: isHovered)
            }
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 5)
        .contentShape(Rectangle())
    }
}
