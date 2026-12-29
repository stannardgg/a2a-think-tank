import Foundation

enum SidebarSelection: Hashable {
    case agent(String)
    case group(String)
}

@MainActor
final class ThinkTankViewModel: ObservableObject {
    @Published var agents: [AgentModel] = []
    @Published var groupConversations: [ConversationModel] = []
    @Published var selection: SidebarSelection?
    @Published var currentConversation: ConversationModel?
    @Published var messages: [MessageModel] = []
    @Published var draftText: String = ""
    @Published var pendingAttachments: [AttachmentModel] = []
    @Published var uploadingAttachmentCount: Int = 0
    @Published var lastRecalledMemories: [MemoryModel] = []
    @Published var isStreaming: Bool = false
    @Published var errorMessage: String?

    // Modal sheet states
    @Published var showAgentForm: Bool = false
    @Published var editingAgent: AgentModel?
    @Published var showGroupForm: Bool = false
    @Published var editingGroup: ConversationModel?
    @Published var showSettings: Bool = false
    @Published var showMemoryManager: Bool = false
    @Published var showHarnessInspector: Bool = false
    @Published var showQASuiteManager: Bool = false
    @Published var inspectingCardAgent: AgentModel?

    // QA presets suite & governance state
    @Published var qaPresets: [QAPresetItem] = []
    @Published var isProvisioningQASuite: Bool = false
    @Published var qaGuardrails: QAGuardrailPolicyModel = .defaultPolicy
    @Published var qaRuns: [QARunRecordModel] = []
    @Published var isSavingGuardrails: Bool = false
    @Published var isLoadingQARuns: Bool = false
    @Published var scopeCheckResult: ScopeCheckResponse?

    // Harness state
    @Published var harnessStatus: HarnessStatusResponse?
    @Published var toolExecutions: [ToolExecutionModel] = []
    @Published var sessionAutoApprove: Bool = false
    @Published var resolvingApprovalIDs: Set<String> = []

    // Long-term memory management state
    @Published var memories: [MemoryModel] = []
    @Published var memoryFilterScope: String = ""
    @Published var memorySearchQuery: String = ""

    // Settings state
    @Published var llmProvider: String = "deepseek"
    @Published var llmBaseURL: String = "https://api.deepseek.com/v1"
    @Published var llmModel: String = "deepseek-chat"
    @Published var llmAPIKeyInput: String = ""
    @Published var hasAPIKey: Bool = false

    private var api: APIClient?
    private var selectionLoadTask: Task<Void, Never>?

    var selectedAgentID: String? {
        if case .agent(let id) = selection { return id }
        return nil
    }

    var selectedAgent: AgentModel? {
        guard let id = selectedAgentID else { return nil }
        return agents.first { $0.id == id }
    }

    var orchestratorAgents: [AgentModel] {
        agents.filter(\.isOrchestrator)
    }

    var specialistAgents: [AgentModel] {
        agents.filter { !$0.isOrchestrator }
    }

    var activeGroupMembers: [AgentModel] {
        guard let conv = currentConversation, conv.isGroup else { return [] }
        let ids = conv.memberAgentIDs
        return ids.compactMap { id in agents.first { $0.id == id } }
    }

    func moderatorAgentName(for conv: ConversationModel) -> String? {
        guard let modID = conv.moderatorAgentID, !modID.isEmpty else { return nil }
        return agents.first(where: { $0.id == modID })?.name
    }

    func agentName(for id: String?) -> String {
        guard let id else { return "Agent" }
        return agents.first(where: { $0.id == id })?.name ?? id
    }

    func agentAvatar(for id: String?) -> String {
        guard let id, let av = agents.first(where: { $0.id == id })?.avatar, !av.isEmpty else {
            return "brain.head.profile"
        }
        return av
    }

    func attachmentURL(for id: String) -> URL? {
        api?.attachmentContentURL(id: id)
    }

    func bind(port: Int) {
        self.api = APIClient(port: port)
        Task {
            await loadInitialData()
        }
    }

    func loadInitialData() async {
        await refreshAgents()
        await refreshGroups()
        await loadSettings()
        if let existingSelection = selection {
            if currentConversation == nil {
                await applySelection(existingSelection)
            }
        } else {
            if let orch = orchestratorAgents.first {
                await applySelection(.agent(orch.id))
            } else if let firstGroup = groupConversations.first {
                await applySelection(.group(firstGroup.id))
            } else if let firstAgent = agents.first {
                await applySelection(.agent(firstAgent.id))
            }
        }
    }

    func refreshAgents() async {
        guard let api else { return }
        do {
            agents = try await api.listAgents()
        } catch {
            errorMessage = "加载 Agent 列表失败: \(error.localizedDescription)"
        }
    }

    func refreshGroups() async {
        guard let api else { return }
        do {
            let all = try await api.listConversations()
            groupConversations = all.filter(\.isGroup)
        } catch {
            errorMessage = "加载群聊列表失败: \(error.localizedDescription)"
        }
    }

    func select(_ newSelection: SidebarSelection?) {
        selection = newSelection
        selectionLoadTask?.cancel()
        selectionLoadTask = Task { [weak self] in
            await self?.applySelection(newSelection)
        }
    }

    func applySelection(_ newSelection: SidebarSelection?) async {
        selection = newSelection
        pendingAttachments = []
        lastRecalledMemories = []
        errorMessage = nil

        guard let newSelection, let api else {
            currentConversation = nil
            messages = []
            return
        }

        do {
            let conv: ConversationModel
            switch newSelection {
            case .agent(let agentID):
                conv = try await api.getOrCreateDirectConversation(agentID: agentID)
            case .group(let groupID):
                if let found = groupConversations.first(where: { $0.id == groupID }) {
                    conv = found
                } else {
                    await refreshGroups()
                    guard !Task.isCancelled, selection == newSelection else { return }
                    guard let found = groupConversations.first(where: { $0.id == groupID }) else {
                        currentConversation = nil
                        messages = []
                        return
                    }
                    conv = found
                }
            }
            guard !Task.isCancelled, selection == newSelection else { return }
            currentConversation = conv
            let loadedMessages = try await api.listMessages(conversationID: conv.id)
            guard !Task.isCancelled, selection == newSelection else { return }
            messages = loadedMessages
            isStreaming = loadedMessages.contains { $0.status == "streaming" }
            let autoApprove = (try? await api.getSessionHarnessMode(conversationID: conv.id)) ?? false
            guard !Task.isCancelled, selection == newSelection else { return }
            sessionAutoApprove = autoApprove
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled, selection == newSelection else { return }
            errorMessage = "加载会话失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Agent CRUD

    func openCreateAgent() {
        editingAgent = nil
        showAgentForm = true
    }

    func openEditAgent(_ agent: AgentModel) {
        editingAgent = agent
        showAgentForm = true
    }

    func discoverRemoteAgent(endpointURL: String, authHeader: String) async throws -> DiscoverAgentResponse {
        guard let api else { throw URLError(.cannotConnectToHost) }
        return try await api.discoverRemoteAgent(endpointURL: endpointURL, authHeader: authHeader)
    }

    func refreshRemoteCard(_ agent: AgentModel) async {
        guard let api else { return }
        do {
            _ = try await api.refreshRemoteCard(id: agent.id)
            await refreshAgents()
            errorMessage = nil
        } catch {
            errorMessage = "刷新远程 Agent Card 失败: \(error.localizedDescription)"
        }
    }

    func saveAgent(_ sub: AgentFormSubmission) async {
        guard let api else { return }
        do {
            let saved: AgentModel
            if let id = sub.editingID {
                saved = try await api.updateAgent(
                    id: id,
                    role: sub.role,
                    name: sub.name,
                    avatar: sub.avatar,
                    description: sub.description,
                    systemPrompt: sub.systemPrompt,
                    modelProvider: sub.modelProvider,
                    modelBaseURL: sub.modelBaseURL,
                    modelAPIKey: sub.modelAPIKey,
                    clearModelAPIKey: sub.clearModelAPIKey,
                    modelName: sub.modelName,
                    harnessConfig: sub.harnessConfig,
                    skills: sub.skills,
                    authHeader: sub.authHeader,
                    inputModes: sub.inputModes
                )
            } else {
                saved = try await api.createAgent(
                    type: sub.agentType,
                    role: sub.role,
                    name: sub.name,
                    avatar: sub.avatar,
                    description: sub.description,
                    systemPrompt: sub.systemPrompt,
                    modelProvider: sub.modelProvider,
                    modelBaseURL: sub.modelBaseURL,
                    modelAPIKey: sub.modelAPIKey,
                    modelName: sub.modelName,
                    harnessConfig: sub.harnessConfig,
                    skills: sub.skills,
                    endpointURL: sub.endpointURL,
                    authHeader: sub.authHeader,
                    inputModes: sub.inputModes
                )
            }
            showAgentForm = false
            await refreshAgents()
            await applySelection(.agent(saved.id))
        } catch {
            errorMessage = "保存 Agent 失败: \(error.localizedDescription)"
        }
    }

    func deleteAgent(_ agent: AgentModel) async {
        guard let api else { return }
        do {
            try await api.deleteAgent(id: agent.id)
            if selection == .agent(agent.id) {
                selection = nil
                currentConversation = nil
                messages = []
            }
            await refreshAgents()
            if selection == nil, let first = agents.first {
                await applySelection(.agent(first.id))
            }
        } catch {
            errorMessage = "删除 Agent 失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Group CRUD

    func openCreateGroup() {
        editingGroup = nil
        showGroupForm = true
    }

    func openEditGroup(_ group: ConversationModel) {
        editingGroup = group
        showGroupForm = true
    }

    func saveGroup(id: String?, title: String, groupMode: String, moderatorAgentID: String?, maxRounds: Int, memberIDs: [String]) async {
        guard let api else { return }
        do {
            let saved: ConversationModel
            if let id {
                saved = try await api.updateGroup(id: id, title: title, groupMode: groupMode, moderatorAgentID: moderatorAgentID ?? "", maxRounds: maxRounds, memberIDs: memberIDs)
            } else {
                saved = try await api.createGroup(title: title, groupMode: groupMode, moderatorAgentID: moderatorAgentID, maxRounds: maxRounds, memberIDs: memberIDs)
            }
            showGroupForm = false
            await refreshGroups()
            await applySelection(.group(saved.id))
        } catch {
            errorMessage = "保存群聊失败: \(error.localizedDescription)"
        }
    }

    func switchGroupMode(_ newMode: String) async {
        guard let conv = currentConversation, conv.isGroup, let api else { return }
        do {
            let updated = try await api.updateGroup(id: conv.id, groupMode: newMode)
            currentConversation = updated
            await refreshGroups()
        } catch {
            errorMessage = "切换群聊模式失败: \(error.localizedDescription)"
        }
    }

    func updateConversationWorkingDir(_ workingDir: String) async {
        guard let conv = currentConversation, let api else { return }
        let targetConvID = conv.id
        do {
            let updated = try await api.updateConversationWorkingDir(id: targetConvID, workingDir: workingDir)
            if currentConversation?.id == targetConvID {
                currentConversation = updated
            }
            if updated.isGroup {
                if let idx = groupConversations.firstIndex(where: { $0.id == updated.id }) {
                    groupConversations[idx] = updated
                } else {
                    await refreshGroups()
                }
            }
            errorMessage = nil
        } catch {
            errorMessage = "设置对话操作空间失败: \(error.localizedDescription)"
        }
    }

    func deleteGroup(_ group: ConversationModel) async {
        guard let api else { return }
        do {
            try await api.deleteConversation(id: group.id)
            if selection == .group(group.id) {
                selection = nil
                currentConversation = nil
                messages = []
            }
            await refreshGroups()
        } catch {
            errorMessage = "删除群聊失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Attachments & Messaging

    func uploadFiles(_ urls: [URL]) async {
        let items = urls.map { DroppedAttachment.fileURL($0, deleteAfterUpload: false) }
        await uploadDroppedAttachments(items)
    }

    func uploadDroppedAttachments(_ items: [DroppedAttachment]) async {
        guard let api, !items.isEmpty else { return }
        let targetConversationID = currentConversation?.id
        errorMessage = nil
        uploadingAttachmentCount += items.count
        var failures: [String] = []

        for item in items {
            defer { uploadingAttachmentCount = max(0, uploadingAttachmentCount - 1) }
            switch item {
            case .fileURL(let url, let deleteAfterUpload):
                let accessing = url.startAccessingSecurityScopedResource()
                defer {
                    if accessing { url.stopAccessingSecurityScopedResource() }
                    if deleteAfterUpload {
                        let parentDir = url.deletingLastPathComponent()
                        try? FileManager.default.removeItem(at: url)
                        if parentDir.lastPathComponent.hasPrefix("ThinkTankDrops-") {
                            let remaining = (try? FileManager.default.contentsOfDirectory(atPath: parentDir.path)) ?? []
                            if remaining.isEmpty {
                                try? FileManager.default.removeItem(at: parentDir)
                            }
                        }
                    }
                }
                do {
                    let att = try await api.uploadAttachment(fileURL: url)
                    if currentConversation?.id == targetConversationID {
                        pendingAttachments.append(att)
                    }
                } catch {
                    failures.append(error.localizedDescription)
                }
            case .data(let data, let fileName, let mimeType):
                do {
                    let att = try await api.uploadAttachment(data: data, fileName: fileName, mimeType: mimeType)
                    if currentConversation?.id == targetConversationID {
                        pendingAttachments.append(att)
                    }
                } catch {
                    failures.append(error.localizedDescription)
                }
            }
        }

        if !failures.isEmpty && currentConversation?.id == targetConversationID {
            errorMessage = "上传附件失败: \(failures.joined(separator: "；"))"
        }
    }

    func removePendingAttachment(_ id: String) {
        pendingAttachments.removeAll { $0.id == id }
    }

    func insertMention(agent: AgentModel) {
        let token = "@\(agent.name) "
        if !draftText.contains(token) {
            if !draftText.isEmpty && !draftText.hasSuffix(" ") {
                draftText += " "
            }
            draftText += token
        }
    }

    func sendMessage() async {
        let text = draftText.trimmingCharacters(in: .whitespacesAndNewlines)
        let attIDs = pendingAttachments.map { $0.id }
        guard (!text.isEmpty || !attIDs.isEmpty), let conv = currentConversation, let api else { return }

        let savedAttachments = pendingAttachments
        draftText = ""
        pendingAttachments = []
        errorMessage = nil

        do {
            let result = try await api.sendMessage(conversationID: conv.id, text: text, attachmentIDs: attIDs)
            // Guard against WebSocket events arriving before the HTTP response:
            // insert userMessage ahead of any already-created agent message and skip duplicates.
            let agentIDs = Set(result.agentMessages.map(\.message.id))
            if !messages.contains(where: { $0.id == result.userMessage.id }) {
                if let earliestAgentIdx = messages.firstIndex(where: { agentIDs.contains($0.id) }) {
                    messages.insert(result.userMessage, at: earliestAgentIdx)
                } else {
                    messages.append(result.userMessage)
                }
            }
            for ref in result.agentMessages {
                if !messages.contains(where: { $0.id == ref.message.id }) {
                    messages.append(ref.message)
                }
            }
            lastRecalledMemories = result.recalledMemories ?? []
            isStreaming = messages.contains { $0.status == "streaming" }
        } catch {
            draftText = text
            pendingAttachments = savedAttachments
            errorMessage = error.localizedDescription
        }
    }

    func stopStreaming() async {
        guard let conv = currentConversation, let api else { return }
        do {
            try await api.cancelAll(conversationID: conv.id)
            isStreaming = false
        } catch {
            errorMessage = "停止生成失败: \(error.localizedDescription)"
        }
    }

    func handleStreamEvent(_ env: StreamEnvelope) {
        guard let convID = env.conversationID, convID == currentConversation?.id else { return }

        if env.event == "round.done" {
            isStreaming = messages.contains { $0.status == "streaming" }
            return
        }

        guard let msgID = env.messageID else { return }

        var idx = messages.firstIndex(where: { $0.id == msgID })
        if idx == nil && (env.event == "message.start" || env.event == "message.delta" || env.event == "harness.tool_event" || env.event == "qa.finding" || env.event == "qa.governance") {
            let dynamicMsg = MessageModel(
                id: msgID,
                conversationID: convID,
                senderType: "agent",
                senderAgentID: env.agentID,
                status: "streaming"
            )
            messages.append(dynamicMsg)
            idx = messages.count - 1
        }
        guard let messageIdx = idx else { return }

        switch env.event {
        case "message.start":
            messages[messageIdx].status = "streaming"
            isStreaming = true
        case "message.delta":
            if let delta = env.data?.delta {
                messages[messageIdx].appendDelta(delta)
            }
        case "harness.tool_event":
            if let toolEvent = env.data?.asHarnessToolEvent() {
                messages[messageIdx].upsertToolEvent(toolEvent)
            }
        case "qa.finding":
            if let finding = env.data?.finding {
                messages[messageIdx].upsertQAFinding(finding)
            }
        case "qa.governance":
            if let govEv = env.data?.asQAGovernanceEvent() {
                messages[messageIdx].appendQAGovernanceEvent(govEv)
                if govEv.eventType == "run_completed" || govEv.eventType == "circuit_breaker_tripped" || govEv.eventType == "scope_blocked" {
                    Task { await refreshQARuns() }
                }
            }
        case "message.status":
            if let st = env.data?.status {
                messages[messageIdx].status = st
            }
        case "message.done":
            messages[messageIdx].status = env.data?.status ?? "completed"
            messages[messageIdx].latencyMS = env.data?.latencyMS
            isStreaming = messages.contains { $0.status == "streaming" }
        case "message.error":
            messages[messageIdx].status = "failed"
            messages[messageIdx].errorMessage = env.data?.error ?? "执行失败"
            isStreaming = messages.contains { $0.status == "streaming" }
        default:
            break
        }
    }

    // MARK: - QA Suite Presets (总控 + 6 位专家)

    func openQASuiteManager() {
        showQASuiteManager = true
        Task {
            await refreshQAPresets()
            await loadQAGuardrails()
            await refreshQARuns()
        }
    }

    func loadQAGuardrails() async {
        guard let api else { return }
        do {
            qaGuardrails = try await api.getQAGuardrails()
        } catch {
            errorMessage = "读取 QA 治理护栏配置失败: \(error.localizedDescription)"
        }
    }

    func saveQAGuardrails(_ policy: QAGuardrailPolicyModel) async -> Bool {
        guard let api else { return false }
        isSavingGuardrails = true
        defer { isSavingGuardrails = false }
        do {
            qaGuardrails = try await api.updateQAGuardrails(policy)
            errorMessage = nil
            return true
        } catch {
            errorMessage = "保存 QA 治理护栏失败: \(error.localizedDescription)"
            return false
        }
    }

    func checkQAScope(url: String) async {
        guard let api else { return }
        do {
            scopeCheckResult = try await api.checkQAScope(url: url)
        } catch {
            errorMessage = "校验 Scope 白名单失败: \(error.localizedDescription)"
        }
    }

    func refreshQARuns() async {
        guard let api else { return }
        isLoadingQARuns = true
        defer { isLoadingQARuns = false }
        do {
            qaRuns = try await api.listQARuns(conversationID: nil, limit: 30)
        } catch {
            errorMessage = "加载 QA 运行与审计记录失败: \(error.localizedDescription)"
        }
    }

    func abortQARun(id: String) async {
        guard let api else { return }
        do {
            try await api.abortQARun(id: id)
            await refreshQARuns()
            errorMessage = nil
        } catch {
            errorMessage = "触发紧急熔断失败: \(error.localizedDescription)"
        }
    }

    func refreshQAPresets() async {
        guard let api else { return }
        do {
            qaPresets = try await api.listQAPresets()
        } catch {
            errorMessage = "加载测试 Agent 套件目录失败: \(error.localizedDescription)"
        }
    }

    func isQAPresetInstalled(_ preset: QAPresetItem) -> Bool {
        agents.contains {
            (!($0.presetKey.isEmpty) && $0.presetKey == preset.presetKey) ||
            $0.name.caseInsensitiveCompare(preset.name) == .orderedSame
        }
    }

    func ensureQASuite(includeOptional: Bool = true, createGroup: Bool = true, presetKeys: [String]? = nil) async {
        guard let api else { return }
        isProvisioningQASuite = true
        defer { isProvisioningQASuite = false }
        do {
            let res = try await api.ensureQASuite(
                includeOptional: includeOptional,
                createGroup: createGroup,
                presetKeys: presetKeys
            )
            await refreshAgents()
            await refreshGroups()
            if let orch = res.orchestrator {
                await applySelection(.agent(orch.id))
            } else if let firstSpec = res.specialists.first {
                await applySelection(.agent(firstSpec.id))
            }
            errorMessage = nil
        } catch {
            errorMessage = "配置测试 Agent 套件失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Harness (Laptop Operation)

    func createMacOperatorPreset() async {
        guard let api else { return }
        do {
            let created = try await api.createMacOperatorPreset()
            await refreshAgents()
            await applySelection(.agent(created.id))
            errorMessage = nil
        } catch {
            errorMessage = "创建 Mac 操作助手失败: \(error.localizedDescription)"
        }
    }

    func respondApproval(approvalID: String, decision: String, reason: String = "") async {
        guard let api else { return }
        resolvingApprovalIDs.insert(approvalID)
        defer { resolvingApprovalIDs.remove(approvalID) }
        do {
            try await api.respondHarnessApproval(id: approvalID, decision: decision, reason: reason)
            if decision == "approve_session" {
                sessionAutoApprove = true
            }
            errorMessage = nil
        } catch {
            errorMessage = "提交操作确认失败: \(error.localizedDescription)"
        }
    }

    func toggleSessionAutoApprove() async {
        guard let api, let convID = currentConversation?.id else { return }
        let target = !sessionAutoApprove
        do {
            sessionAutoApprove = try await api.setSessionHarnessMode(conversationID: convID, autoApprove: target)
        } catch {
            errorMessage = "切换会话自动允许模式失败: \(error.localizedDescription)"
        }
    }

    func openHarnessInspector() {
        showHarnessInspector = true
        Task { await refreshHarnessInspector() }
    }

    func refreshHarnessInspector() async {
        guard let api else { return }
        do {
            harnessStatus = try await api.fetchHarnessStatus()
            toolExecutions = try await api.listToolExecutions(conversationID: nil, limit: 80)
        } catch {
            errorMessage = "刷新本机控制状态失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Long-Term Memory Management

    func openMemoryManager() {
        showMemoryManager = true
        Task { await refreshMemories() }
    }

    func refreshMemories() async {
        guard let api else { return }
        do {
            let scope = memoryFilterScope.isEmpty ? nil : memoryFilterScope
            let agentFilter = (memoryFilterScope == "agent") ? selectedAgentID : nil
            memories = try await api.listMemories(scope: scope, agentID: agentFilter, query: memorySearchQuery)
        } catch {
            errorMessage = "加载长期记忆失败: \(error.localizedDescription)"
        }
    }

    func addMemory(scope: String, category: String, content: String, importance: Double) async {
        guard let api else { return }
        let agentID = (scope == "agent") ? selectedAgentID : nil
        do {
            _ = try await api.createMemory(scope: scope, agentID: agentID, category: category, content: content, importance: importance)
            await refreshMemories()
        } catch {
            errorMessage = "新增记忆失败: \(error.localizedDescription)"
        }
    }

    func deleteMemory(_ mem: MemoryModel) async {
        guard let api else { return }
        do {
            try await api.deleteMemory(id: mem.id)
            await refreshMemories()
        } catch {
            errorMessage = "删除记忆失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Settings

    func loadSettings() async {
        guard let api else { return }
        do {
            let s = try await api.getSettings()
            let provider = s.llmProvider.isEmpty ? "deepseek" : s.llmProvider
            let preset = LLMProviderPreset.find(provider)
            llmProvider = provider
            llmBaseURL = s.llmBaseURL.isEmpty ? (preset?.defaultBaseURL ?? "") : s.llmBaseURL
            llmModel = s.llmModel.isEmpty ? (preset?.defaultModel ?? "") : s.llmModel
            hasAPIKey = s.hasAPIKey
            llmAPIKeyInput = ""
        } catch {
            errorMessage = "读取设置失败: \(error.localizedDescription)"
        }
    }

    func saveSettings() async {
        guard let api else { return }
        do {
            try await api.updateSettings(
                provider: llmProvider,
                baseURL: llmBaseURL,
                model: llmModel,
                apiKey: llmAPIKeyInput
            )
            if !llmAPIKeyInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                hasAPIKey = true
            }
            llmAPIKeyInput = ""
            showSettings = false
        } catch {
            errorMessage = "保存设置失败: \(error.localizedDescription)"
        }
    }
}
