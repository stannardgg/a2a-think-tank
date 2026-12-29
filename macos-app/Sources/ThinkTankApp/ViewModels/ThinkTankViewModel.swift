import Foundation

enum SidebarSelection: Hashable {
    case agent(String)
    case group(String)
    case branch(String)
}

@MainActor
final class ThinkTankViewModel: ObservableObject {
    @Published var agents: [AgentModel] = []
    @Published var groupConversations: [ConversationModel] = []
    @Published var branchedConversations: [ConversationModel] = []
    @Published var selection: SidebarSelection?
    @Published var currentConversation: ConversationModel?
    @Published var messages: [MessageModel] = []
    @Published var conversationLoadToken: Int = 0
    @Published var draftText: String = ""
    @Published var replyingToMessage: MessageModel?
    @Published var copiedMessageID: String?
    @Published var pendingAttachments: [AttachmentModel] = []
    @Published var uploadingAttachmentCount: Int = 0
    @Published var lastRecalledMemories: [MemoryModel] = []
    @Published var isStreaming: Bool = false
    @Published var errorMessage: String?
    @Published var contextCompressedNotice: String?

    // Context window policy & compaction state
    @Published var contextSummaryThreshold: Int = 32
    @Published var contextCharThreshold: Int = 48000
    @Published var contextKeepRecentWindow: Int = 12
    @Published var isCompactingContext: Bool = false

    // Message collapse & live-processing auto-compression state
    @Published var collapsedMessageIDs: Set<String> = []
    @Published var activeStreamingTurnMessageIDs: Set<String> = []
    @Published var bypassAutoCompressMessageIDs: Set<String> = []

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
    @Published var profileAgent: AgentModel?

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

    func bind(port: Int, authToken: String = "") {
        self.api = APIClient(port: port, authToken: authToken)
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
            branchedConversations = all.filter { !$0.isGroup && $0.title.contains(" · ") }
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
        replyingToMessage = nil
        contextCompressedNotice = nil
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
            case .branch(let branchID):
                if let found = branchedConversations.first(where: { $0.id == branchID }) {
                    conv = found
                } else {
                    await refreshGroups()
                    guard !Task.isCancelled, selection == newSelection else { return }
                    guard let found = branchedConversations.first(where: { $0.id == branchID }) else {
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
            conversationLoadToken &+= 1
            activeStreamingTurnMessageIDs = Set(loadedMessages.filter(\.isProcessing).map(\.id))
            bypassAutoCompressMessageIDs.removeAll()
            syncStreamingState()
            let autoApprove = (try? await api.getSessionHarnessMode(conversationID: conv.id)) ?? false
            guard !Task.isCancelled, selection == newSelection else { return }
            sessionAutoApprove = autoApprove
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled, selection == newSelection else { return }
            let nsErr = error as NSError
            if nsErr.domain == "ThinkTankAPI" && nsErr.code == 404 {
                currentConversation = nil
                messages = []
                activeStreamingTurnMessageIDs.removeAll()
                bypassAutoCompressMessageIDs.removeAll()
                isStreaming = false
                selection = nil
                errorMessage = "该会话不存在或已被删除"
                await refreshGroups()
            } else {
                errorMessage = "加载会话失败: \(error.localizedDescription)"
            }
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

    func openAgentProfile(agentID: String) {
        if let agent = agents.first(where: { $0.id == agentID }) {
            profileAgent = agent
        }
    }

    func openDirectChat(withAgentID agentID: String) {
        guard agents.contains(where: { $0.id == agentID }) else { return }
        select(.agent(agentID))
    }

    func handleAgentAvatarTap(agentID: String?) {
        guard let agentID, !agentID.isEmpty else { return }
        if currentConversation?.isGroup == true {
            openDirectChat(withAgentID: agentID)
        } else {
            openAgentProfile(agentID: agentID)
        }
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

    func deleteBranchedConversation(_ conv: ConversationModel) async {
        guard let api else { return }
        do {
            try await api.deleteConversation(id: conv.id)
            if selection == .branch(conv.id) {
                selection = nil
                currentConversation = nil
                messages = []
            }
            await refreshGroups()
        } catch {
            errorMessage = "删除分支对话失败: \(error.localizedDescription)"
        }
    }

    func branchFromMessage(_ message: MessageModel) async {
        guard let conv = currentConversation, let api else { return }
        do {
            let targetAgentID: String?
            if let senderID = message.senderAgentID, !senderID.isEmpty {
                targetAgentID = senderID
            } else if conv.isGroup {
                targetAgentID = conv.moderatorAgentID ?? conv.memberAgentIDs.first
            } else {
                targetAgentID = conv.memberAgentIDs.first
            }
            let branched = try await api.branchConversation(
                conversationID: conv.id,
                messageID: message.id,
                targetAgentID: targetAgentID
            )
            if !branchedConversations.contains(where: { $0.id == branched.id }) {
                branchedConversations.insert(branched, at: 0)
            }
            await applySelection(.branch(branched.id))
        } catch {
            errorMessage = "创建分支对话失败: \(error.localizedDescription)"
        }
    }

    func startReply(to message: MessageModel) {
        replyingToMessage = message
        if let conv = currentConversation, conv.isGroup,
           let agentID = message.senderAgentID,
           let member = activeGroupMembers.first(where: { $0.id == agentID }) {
            insertMention(agent: member)
        }
    }

    func cancelReply() {
        replyingToMessage = nil
    }

    func markMessageCopied(_ messageID: String) {
        copiedMessageID = messageID
        Task { [weak self] in
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            guard let self, self.copiedMessageID == messageID else { return }
            self.copiedMessageID = nil
        }
    }

    func messageReplySnippet(_ message: MessageModel, maxLength: Int = 120) -> String {
        let flat = message.displayText
            .replacingOccurrences(of: "\r\n", with: " ")
            .replacingOccurrences(of: "\n", with: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if flat.isEmpty { return "(无文本内容)" }
        if flat.count <= maxLength { return flat }
        return String(flat.prefix(maxLength)) + "…"
    }

    func messageSenderDisplayName(_ message: MessageModel) -> String {
        message.senderType == "user" ? "我" : agentName(for: message.senderAgentID)
    }

    // MARK: - Message Collapse & Processing Auto-Compression

    func isMessageCollapsed(_ messageID: String) -> Bool {
        collapsedMessageIDs.contains(messageID)
    }

    func toggleMessageCollapsed(_ messageID: String) {
        if collapsedMessageIDs.contains(messageID) {
            collapsedMessageIDs.remove(messageID)
        } else {
            collapsedMessageIDs.insert(messageID)
        }
    }

    var areAllMessagesCollapsed: Bool {
        !messages.isEmpty && messages.allSatisfy { collapsedMessageIDs.contains($0.id) }
    }

    func collapseAllMessages() {
        for msg in messages {
            collapsedMessageIDs.insert(msg.id)
        }
    }

    func expandAllMessages() {
        for msg in messages {
            collapsedMessageIDs.remove(msg.id)
        }
    }

    func toggleCollapseAllMessages() {
        if areAllMessagesCollapsed {
            expandAllMessages()
        } else {
            collapseAllMessages()
        }
    }

    func isMessageAutoCompressed(_ message: MessageModel) -> Bool {
        guard message.senderType != "user" else { return false }
        guard !collapsedMessageIDs.contains(message.id) else { return false }
        guard !bypassAutoCompressMessageIDs.contains(message.id) else { return false }
        guard message.isLongOutput else { return false }
        return message.isProcessing || (isStreaming && activeStreamingTurnMessageIDs.contains(message.id))
    }

    func isMessageInActiveStreamingTurn(_ message: MessageModel) -> Bool {
        message.isProcessing || (isStreaming && activeStreamingTurnMessageIDs.contains(message.id))
    }

    func isAutoCompressBypassed(_ messageID: String) -> Bool {
        bypassAutoCompressMessageIDs.contains(messageID)
    }

    func toggleBypassAutoCompress(_ messageID: String) {
        if bypassAutoCompressMessageIDs.contains(messageID) {
            bypassAutoCompressMessageIDs.remove(messageID)
        } else {
            bypassAutoCompressMessageIDs.insert(messageID)
        }
    }

    private func syncStreamingState() {
        let active = messages.contains { $0.isProcessing }
        isStreaming = active
        if !active {
            activeStreamingTurnMessageIDs.removeAll()
            bypassAutoCompressMessageIDs.removeAll()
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
        let rawText = draftText.trimmingCharacters(in: .whitespacesAndNewlines)
        let attIDs = pendingAttachments.map { $0.id }
        guard (!rawText.isEmpty || !attIDs.isEmpty), let conv = currentConversation, let api else { return }

        let savedReply = replyingToMessage
        let outgoingText: String
        if let replyMsg = savedReply {
            let sender = messageSenderDisplayName(replyMsg)
            let snippet = messageReplySnippet(replyMsg, maxLength: 180)
            outgoingText = "> 回复 \(sender)：\(snippet)\n\n\(rawText)"
        } else {
            outgoingText = rawText
        }

        let savedAttachments = pendingAttachments
        draftText = ""
        replyingToMessage = nil
        pendingAttachments = []
        errorMessage = nil

        do {
            let result = try await api.sendMessage(conversationID: conv.id, text: outgoingText, attachmentIDs: attIDs)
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
                if ref.message.isProcessing {
                    activeStreamingTurnMessageIDs.insert(ref.message.id)
                }
            }
            lastRecalledMemories = result.recalledMemories ?? []
            syncStreamingState()
        } catch {
            draftText = rawText
            replyingToMessage = savedReply
            pendingAttachments = savedAttachments
            errorMessage = error.localizedDescription
        }
    }

    func stopStreaming() async {
        guard let conv = currentConversation, let api else { return }
        do {
            try await api.cancelAll(conversationID: conv.id)
            activeStreamingTurnMessageIDs.removeAll()
            bypassAutoCompressMessageIDs.removeAll()
            isStreaming = false
        } catch {
            errorMessage = "停止生成失败: \(error.localizedDescription)"
        }
    }

    func handleStreamEvent(_ env: StreamEnvelope) {
        guard let convID = env.conversationID, convID == currentConversation?.id else { return }

        if env.event == "round.done" {
            syncStreamingState()
            return
        }

        if env.event == "context.compressed" {
            let count = env.data?.compressedCount ?? 0
            let before = env.data?.beforeRunes ?? 0
            let after = env.data?.afterRunes ?? 0
            let saved = max(0, before - after)
            if let conv = currentConversation {
                let updatedSummary = env.data?.summary ?? conv.rollingSummary
                let updatedUpto = env.data?.summaryUptoMsgID ?? conv.summaryUptoMsgID
                currentConversation = conv.updatingSummary(
                    rollingSummary: updatedSummary,
                    summaryUptoMsgID: updatedUpto
                )
            }
            if count > 0 && saved > 0 {
                contextCompressedNotice = "上下文过长，已自动压缩较早的 \(count) 条消息（约压缩 \(saved) 字）"
            } else if saved > 0 {
                contextCompressedNotice = "上下文过长，已自动压缩早期内容（约压缩 \(saved) 字）"
            } else {
                contextCompressedNotice = "上下文过长，已自动压缩较早对话摘要"
            }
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
            activeStreamingTurnMessageIDs.insert(msgID)
            idx = messages.count - 1
        }
        guard let messageIdx = idx else { return }

        switch env.event {
        case "message.start":
            messages[messageIdx].status = "streaming"
            activeStreamingTurnMessageIDs.insert(msgID)
            isStreaming = true
        case "message.delta":
            if let delta = env.data?.delta {
                messages[messageIdx].appendDelta(delta)
            }
            if messages[messageIdx].isProcessing {
                activeStreamingTurnMessageIDs.insert(msgID)
                isStreaming = true
            }
        case "harness.tool_event":
            if let toolEvent = env.data?.asHarnessToolEvent() {
                messages[messageIdx].upsertToolEvent(toolEvent)
            }
            if messages[messageIdx].isProcessing {
                activeStreamingTurnMessageIDs.insert(msgID)
                isStreaming = true
            }
        case "qa.finding":
            if let finding = env.data?.finding {
                messages[messageIdx].upsertQAFinding(finding)
            }
            if messages[messageIdx].isProcessing {
                activeStreamingTurnMessageIDs.insert(msgID)
                isStreaming = true
            }
        case "qa.governance":
            if let govEv = env.data?.asQAGovernanceEvent() {
                messages[messageIdx].appendQAGovernanceEvent(govEv)
                if govEv.eventType == "run_completed" || govEv.eventType == "circuit_breaker_tripped" || govEv.eventType == "scope_blocked" {
                    Task { await refreshQARuns() }
                }
            }
            if messages[messageIdx].isProcessing {
                activeStreamingTurnMessageIDs.insert(msgID)
                isStreaming = true
            }
        case "message.status":
            if let st = env.data?.status {
                messages[messageIdx].status = st
            }
            if messages[messageIdx].isProcessing {
                activeStreamingTurnMessageIDs.insert(msgID)
            }
            syncStreamingState()
        case "message.done":
            messages[messageIdx].status = env.data?.status ?? "completed"
            messages[messageIdx].latencyMS = env.data?.latencyMS
            syncStreamingState()
        case "message.error":
            messages[messageIdx].status = "failed"
            messages[messageIdx].errorMessage = env.data?.error ?? "执行失败"
            syncStreamingState()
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

    var currentContextMetrics: ConversationContextMetrics {
        ConversationContextMetrics.compute(
            messages: messages,
            conversation: currentConversation,
            draftText: draftText,
            summaryThreshold: contextSummaryThreshold,
            charThreshold: contextCharThreshold,
            keepRecentWindow: contextKeepRecentWindow
        )
    }

    func compactCurrentConversation() async {
        guard let api, let conv = currentConversation, !isCompactingContext else { return }
        isCompactingContext = true
        defer { isCompactingContext = false }
        do {
            let res = try await api.compactConversation(id: conv.id)
            if res.compressed {
                currentConversation = conv.updatingSummary(
                    rollingSummary: res.rollingSummary,
                    summaryUptoMsgID: res.summaryUptoMsgID
                )
                let saved = max(0, res.beforeRunes - res.afterRunes)
                if saved > 0 {
                    contextCompressedNotice = "已手动压缩较早的 \(res.compressedCount) 条消息（约释放 \(saved) 字上下文）"
                } else {
                    contextCompressedNotice = "已手动压缩较早的 \(res.compressedCount) 条消息并更新摘要"
                }
                await refreshGroups()
            } else {
                contextCompressedNotice = "当前未压缩消息较少（≤ 2 条），暂无需压缩"
            }
        } catch {
            errorMessage = "手动压缩上下文失败: \(error.localizedDescription)"
        }
    }

    func clearCurrentRollingSummary() async {
        guard let api, let conv = currentConversation else { return }
        do {
            let updated = try await api.clearConversationSummary(id: conv.id)
            currentConversation = updated
            contextCompressedNotice = "已清空当前会话的早期摘要，上下文统计已重置"
            await refreshGroups()
        } catch {
            errorMessage = "清空早期摘要失败: \(error.localizedDescription)"
        }
    }

    func saveContextPolicy(summaryThreshold: Int, charThreshold: Int, keepRecentWindow: Int) async {
        let clampedMsg = max(4, min(200, summaryThreshold))
        let clampedChar = max(2000, min(250000, charThreshold))
        let clampedKeep = max(2, min(keepRecentWindow, clampedMsg - 1))
        contextSummaryThreshold = clampedMsg
        contextCharThreshold = clampedChar
        contextKeepRecentWindow = clampedKeep
        guard let api else { return }
        do {
            try await api.updateContextPolicy(
                summaryThreshold: clampedMsg,
                charThreshold: clampedChar,
                keepRecentWindow: clampedKeep
            )
        } catch {
            errorMessage = "保存上下文窗口设置失败: \(error.localizedDescription)"
        }
    }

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
            if let v = s.contextSummaryThreshold, v >= 4 {
                contextSummaryThreshold = v
            }
            if let v = s.contextCharThreshold, v >= 2000 {
                contextCharThreshold = v
            }
            if let v = s.contextKeepRecentWindow, v >= 2 {
                contextKeepRecentWindow = min(v, max(2, contextSummaryThreshold - 1))
            }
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
