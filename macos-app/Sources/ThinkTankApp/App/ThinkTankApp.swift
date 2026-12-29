import AppKit
import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate {
    var onTerminate: (() -> Void)?

    func applicationWillTerminate(_ notification: Notification) {
        onTerminate?()
    }
}

@main
struct ThinkTankApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var sidecar = SidecarManager()
    @StateObject private var wsClient = WebSocketClient()
    @StateObject private var vm = ThinkTankViewModel()

    var body: some Scene {
        WindowGroup("A2A Agents 智囊团") {
            MainContentView(sidecar: sidecar, wsClient: wsClient, vm: vm)
                .frame(minWidth: 780, minHeight: 560)
                .onAppear {
                    let manager = sidecar
                    appDelegate.onTerminate = {
                        Task { @MainActor in
                            manager.stop()
                        }
                    }
                    let viewModel = vm
                    wsClient.onEvent = { env in
                        viewModel.handleStreamEvent(env)
                    }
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
    }
}

struct MainContentView: View {
    @ObservedObject var sidecar: SidecarManager
    @ObservedObject var wsClient: WebSocketClient
    @ObservedObject var vm: ThinkTankViewModel

    var body: some View {
        NavigationSplitView {
            sidebarView
                .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 340)
        } detail: {
            detailView
                .toolbar {
                    ToolbarItemGroup(placement: .primaryAction) {
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理中心", systemImage: "shield.lefthalf.filled")
                        }
                        .help("QA 专家套件、环境隔离、证据链门禁、Scope 白名单与 5xx 熔断")

                        Button {
                            vm.openHarnessInspector()
                        } label: {
                            Label("本机控制", systemImage: "laptopcomputer.and.arrow.down")
                        }
                        .help("Mac Harness 权限检测、内置工具与操作审计")

                        Button {
                            vm.openMemoryManager()
                        } label: {
                            Label("记忆管理", systemImage: "brain")
                        }
                        .help("查看与管理长期记忆")

                        Button {
                            vm.showSettings = true
                        } label: {
                            Label("模型设置", systemImage: "gearshape")
                        }
                        .help("配置模型供应商与 API Key")
                    }
                }
        }
        .sheet(isPresented: $vm.showAgentForm) {
            AgentFormView(
                agent: vm.editingAgent,
                onDiscover: { url, auth in
                    try await vm.discoverRemoteAgent(endpointURL: url, authHeader: auth)
                },
                onCancel: { vm.showAgentForm = false },
                onSave: { submission in
                    Task {
                        await vm.saveAgent(submission)
                    }
                }
            )
        }
        .sheet(isPresented: $vm.showGroupForm) {
            GroupFormView(
                group: vm.editingGroup,
                allAgents: vm.agents,
                onCancel: { vm.showGroupForm = false },
                onSave: { id, title, mode, moderatorAgentID, maxRounds, memberIDs in
                    Task {
                        await vm.saveGroup(id: id, title: title, groupMode: mode, moderatorAgentID: moderatorAgentID, maxRounds: maxRounds, memberIDs: memberIDs)
                    }
                }
            )
        }
        .sheet(isPresented: $vm.showSettings) {
            SettingsView(vm: vm)
        }
        .sheet(isPresented: $vm.showMemoryManager) {
            MemoryManagerView(vm: vm)
        }
        .sheet(isPresented: $vm.showHarnessInspector) {
            HarnessInspectorView(vm: vm)
        }
        .sheet(isPresented: $vm.showQASuiteManager) {
            QASuiteView(vm: vm)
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
    }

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
                            HStack(spacing: 10) {
                                Image(systemName: "person.3.fill")
                                    .foregroundStyle(.tint)
                                    .frame(width: 22)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(group.title)
                                        .font(.body.weight(.medium))
                                        .lineLimit(1)
                                    Text("\(group.memberAgentIDs.count) 位专家 · \(groupModeLabel(group.groupMode))")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                            .tag(SidebarSelection.group(group.id))
                            .contextMenu {
                                Button("编辑群聊") { vm.openEditGroup(group) }
                                Divider()
                                Button("删除群聊", role: .destructive) {
                                    Task { await vm.deleteGroup(group) }
                                }
                            }
                        }
                    }
                }

                if !vm.branchedConversations.isEmpty {
                    Section("分支对话") {
                        ForEach(vm.branchedConversations) { branch in
                            HStack(spacing: 10) {
                                Image(systemName: "arrow.triangle.branch")
                                    .foregroundStyle(.tint)
                                    .frame(width: 22)
                                    .accessibilityHidden(true)
                                Text(branch.title)
                                    .font(.body)
                                    .lineLimit(1)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                            .tag(SidebarSelection.branch(branch.id))
                            .contextMenu {
                                Button("删除分支对话", role: .destructive) {
                                    Task { await vm.deleteBranchedConversation(branch) }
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
                        Text("点击 + 创建专家或导入测试 Agent 套件")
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
                            Label("新建自定义 Agent", systemImage: "plus.circle")
                        }
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("测试总控与治理中心（隔离/证据/熔断）…", systemImage: "shield.lefthalf.filled")
                        }
                        Button {
                            Task { await vm.createMacOperatorPreset() }
                        } label: {
                            Label("一键创建 Mac 操作助手（Harness）", systemImage: "laptopcomputer")
                        }
                    } label: {
                        Label("新建 Agent", systemImage: "plus")
                    }
                    .accessibilityLabel("新建 Agent 或导入测试套件")
                    .help("新建 Agent、管理测试 Agent 套件或创建 Mac 操作助手")

                    Button {
                        vm.openCreateGroup()
                    } label: {
                        Label("新建群聊", systemImage: "person.3.sequence.fill")
                    }
                    .accessibilityLabel("新建群聊")
                    .help("创建多 Agent 群聊")
                    .disabled(vm.agents.isEmpty)
                }
            }

            Divider()
            HStack(spacing: 6) {
                Circle()
                    .fill(statusDotColor)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
                Text(statusSummary)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer()
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("后端连接状态：\(statusSummary)")
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
        }
    }

    @ViewBuilder
    private var detailView: some View {
        if let conv = vm.currentConversation {
            ChatView(vm: vm, conversation: conv)
        } else {
            VStack(spacing: 16) {
                Image(systemName: "bubble.left.and.bubble.right.fill")
                    .font(.system(size: 48))
                    .foregroundStyle(.tint)
                Text("欢迎使用 A2A Agents 智囊团")
                    .font(.title2.bold())
                Text("在左侧创建专家 Agent 或组建多 Agent 群聊，即可开始标准 A2A 协议流式协作。")
                    .foregroundStyle(.secondary)
                VStack(spacing: 10) {
                    HStack(spacing: 10) {
                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("测试总控与专家套件", systemImage: "point.3.connected.trianglepath.dotted")
                        }
                        .buttonStyle(.borderedProminent)

                        Button {
                            Task { await vm.createMacOperatorPreset() }
                        } label: {
                            Label("Mac 操作助手", systemImage: "laptopcomputer")
                        }
                        .buttonStyle(.bordered)

                        Button {
                            vm.openCreateAgent()
                        } label: {
                            Label("新建 Agent", systemImage: "plus.circle.fill")
                        }
                        .buttonStyle(.bordered)
                    }

                    HStack(spacing: 10) {
                        if !vm.agents.isEmpty {
                            Button {
                                vm.openCreateGroup()
                            } label: {
                                Label("创建群聊", systemImage: "person.3.fill")
                            }
                        }

                        Button {
                            vm.openQASuiteManager()
                        } label: {
                            Label("治理中心", systemImage: "shield.lefthalf.filled")
                        }
                        .help("QA 专家套件、环境隔离、证据链门禁、Scope 白名单与 5xx 熔断")

                        Button {
                            vm.openHarnessInspector()
                        } label: {
                            Label("本机权限检测", systemImage: "checkmark.shield")
                        }

                        Button {
                            vm.showSettings = true
                        } label: {
                            Label("配置模型", systemImage: "gearshape")
                        }
                    }
                }
                .padding(.horizontal, 20)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    @ViewBuilder
    private func sidebarAgentRow(_ agent: AgentModel) -> some View {
        HStack(spacing: 10) {
            Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                .foregroundStyle(agent.isOrchestrator ? .purple : .accentColor)
                .frame(width: 22)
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
                            .background(Color.purple.opacity(0.16))
                            .foregroundStyle(.purple)
                            .clipShape(Capsule())
                    } else if agent.isHarnessEnabled {
                        Image(systemName: agent.hasA2AToolsEnabled ? "antenna.radiowaves.left.and.right" : "laptopcomputer")
                            .font(.caption2)
                            .foregroundStyle(.green)
                            .help(agent.hasA2AToolsEnabled ? "已启用 A2A + Harness 能力" : "已启用本机操作 Harness")
                    }
                }
                if !agent.skills.isEmpty {
                    Text(agent.skills.map(\.id).joined(separator: " · "))
                        .font(.system(.caption2, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                } else if let badge = agent.modelBadgeText {
                    Text(badge)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                } else if !agent.description.isEmpty {
                    Text(agent.description)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .tag(SidebarSelection.agent(agent.id))
        .contextMenu {
            Button("编辑 Agent") { vm.openEditAgent(agent) }
            Button("查看 Agent Card") { vm.inspectingCardAgent = agent }
            Divider()
            Button("删除", role: .destructive) {
                Task { await vm.deleteAgent(agent) }
            }
        }
    }

    private func groupModeLabel(_ mode: String) -> String {
        switch mode {
        case "mention": return "@点名"
        case "moderator": return "主持人"
        case "round_robin": return "轮流辩论"
        default: return "广播"
        }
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
            return wsClient.isConnected ? "Go 后端 :\(port) · WS 已连" : "Go 后端 :\(port)"
        case .starting:
            return "正在启动 Go 后端…"
        case .stopped:
            return "后端未启动"
        case .failed(let msg):
            return msg
        }
    }
}
