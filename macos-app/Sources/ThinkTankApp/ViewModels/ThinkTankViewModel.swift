import Foundation

enum SidebarSelection: Hashable {
    case agent(String)
    case group(String)
    case branch(String)
}

enum SidebarActivityState: Equatable {
    case idle
    case streaming
    case awaitingApproval
}

struct ConversationDraft {
    var text: String
    var attachments: [AttachmentModel]
    var replyingTo: MessageModel?

    var isEmpty: Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && attachments.isEmpty && replyingTo == nil
    }
}

@MainActor
final class ThinkTankViewModel: ObservableObject {
    @Published var agents: [AgentModel] = []
    @Published var groupConversations: [ConversationModel] = []
    @Published var branchedConversations: [ConversationModel] = []
    @Published var selection: SidebarSelection?
    @Published var currentConversation: ConversationModel?
    @Published var messages: [MessageModel] = []
    @Published var isLoadingConversation: Bool = false
    @Published var conversationLoadToken: Int = 0
    @Published var hasMoreOlderMessages: Bool = false
    @Published var hasMoreNewerMessages: Bool = false
    @Published var isLoadingOlderMessages: Bool = false
    @Published var isLoadingNewerMessages: Bool = false
    @Published var totalConversationMessages: Int = 0
    @Published var historyPrependNonce: Int = 0
    @Published var pendingRestoreScrollSnapshot: ConversationScrollSnapshot?
    @Published var draftText: String = ""
    @Published var replyingToMessage: MessageModel?
    @Published var copiedMessageID: String?
    @Published var pendingAttachments: [AttachmentModel] = []
    @Published var uploadingAttachmentCount: Int = 0
    @Published var lastRecalledMemories: [MemoryModel] = []
    @Published var isStreaming: Bool = false
    @Published var streamingConversationIDs: Set<String> = []
    @Published var awaitingApprovalConversationIDs: Set<String> = []
    @Published var errorMessage: String?
    @Published var sheetErrorMessage: String?
    @Published var contextCompressedNotice: String?
    @Published var toast: AppToast?

    // Context window policy & compaction state
    @Published var contextSummaryThreshold: Int = 32
    @Published var contextCharThreshold: Int = 48000
    @Published var contextKeepRecentWindow: Int = 12
    @Published var isCompactingContext: Bool = false

    // Message collapse, per-agent live summary compression & decode reveal state
    @Published var collapsedMessageIDs: Set<String> = []
    @Published var bypassAutoCompressMessageIDs: Set<String> = []
    @Published var expandedSummaryMessageIDs: Set<String> = []
    @Published var decodingVisibleBlocksByMessageID: [String: Int] = [:]
    @Published var decodeScrollNonce: Int = 0

    // Global & in-conversation message search state
    @Published var showGlobalSearch: Bool = false
    @Published var globalSearchQuery: String = ""
    @Published var globalSearchResults: [MessageSearchHitModel] = []
    @Published var globalSearchTotal: Int = 0
    @Published var isGlobalSearching: Bool = false

    @Published var showInChatSearch: Bool = false
    @Published var inChatSearchQuery: String = ""
    @Published var inChatSearchHits: [MessageSearchHitModel] = []
    @Published var inChatSearchTotal: Int = 0
    @Published var currentInChatMatchIndex: Int = 0
    @Published var isInChatSearching: Bool = false

    // Message scroll-to-locate & highlight state
    @Published var pendingScrollToMessageID: String?
    @Published var scrollToMessageNonce: Int = 0
    @Published var highlightedMessageID: String?
    @Published var activeHighlightQuery: String = ""

    // Modal sheet states & async in-flight indicators
    @Published var showAgentForm: Bool = false
    @Published var editingAgent: AgentModel?
    @Published var isSavingAgent: Bool = false
    @Published var showGroupForm: Bool = false
    @Published var editingGroup: ConversationModel?
    @Published var isSavingGroup: Bool = false
    @Published var showSettings: Bool = false
    @Published var isSavingSettings: Bool = false
    @Published var showMemoryManager: Bool = false
    @Published var isLoadingMemories: Bool = false
    @Published var isSavingMemory: Bool = false
    @Published var showHarnessInspector: Bool = false
    @Published var isCreatingMacOperator: Bool = false
    @Published var showQASuiteManager: Bool = false
    @Published var showTokenUsageSheet: Bool = false
    @Published var inspectingCardAgent: AgentModel?
    @Published var profileAgent: AgentModel?

    // Real-time token usage statistics (per-conversation & daily consumption)
    @Published var tokenUsageOverview: TokenUsageOverviewModel = .empty()
    @Published var conversationUsageByID: [String: ConversationTokenStatsModel] = [:]
    @Published var liveTokenCallsByID: [String: LiveTokenCallModel] = [:]
    @Published var recentTokenRecords: [TokenUsageRecordModel] = []
    @Published var tokenUsageDays: Int = 30
    @Published var isLoadingTokenUsage: Bool = false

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
    @Published var hasLoadedSettings: Bool = false
    @Published var dismissedAPIKeyBanner: Bool = false

    private var api: APIClient?
    private let conversationCache = ConversationCacheStore()
    private let initialPageSize: Int = 50
    private let historyPageSize: Int = 50
    private var selectionLoadTask: Task<Void, Never>?
    private var revalidateTask: Task<Void, Never>?
    private var loadOlderTask: Task<Void, Never>?
    private var loadNewerTask: Task<Void, Never>?
    private var prefetchTask: Task<Void, Never>?
    private var globalSearchTask: Task<Void, Never>?
    private var inChatSearchTask: Task<Void, Never>?
    private var highlightClearTask: Task<Void, Never>?
    private var toastDismissTask: Task<Void, Never>?
    private var decodeTasksByMessageID: [String: Task<Void, Never>] = [:]
    private var toastUndoHandler: (@MainActor () async -> Void)?
    private var allConversationsByID: [String: ConversationModel] = [:]
    private var directConversationIDByAgentID: [String: String] = [:]
    private var draftsByConversationID: [String: ConversationDraft] = [:]

    // Coalesced streaming delta & live token usage batching to keep UI scrolling 60-120fps during execution
    private struct PendingDeltaChunk {
        let conversationID: String
        let messageID: String
        let agentID: String?
        var text: String
    }
    private var pendingDeltasByKey: [String: PendingDeltaChunk] = [:]
    private var pendingLiveTokenCalls: [String: LiveTokenCallModel] = [:]
    private var deltaFlushTask: Task<Void, Never>?
    private var isUserBrowsingHistory: Bool = false

    // Cached base context metrics to avoid rescanning all messages on every composer keystroke
    private var cachedMetricsSignature: String = ""
    private var cachedBaseMetrics: ConversationContextMetrics?

    var needsAPIKeySetup: Bool {
        hasLoadedSettings && llmProvider != "mock" && !hasAPIKey
    }

    func showToast(
        style: AppToast.Style,
        message: String,
        undoTitle: String? = nil,
        durationSeconds: Double = 3.5,
        onUndo: (@MainActor () async -> Void)? = nil
    ) {
        toastDismissTask?.cancel()
        toastUndoHandler = onUndo
        let item = AppToast(style: style, message: message, undoTitle: undoTitle)
        toast = item
        toastDismissTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(durationSeconds))
            guard !Task.isCancelled, let self, self.toast?.id == item.id else { return }
            self.toast = nil
            self.toastUndoHandler = nil
        }
    }

    func dismissToast() {
        toastDismissTask?.cancel()
        toast = nil
        toastUndoHandler = nil
    }

    func triggerToastUndo() {
        guard let handler = toastUndoHandler else { return }
        dismissToast()
        Task {
            await handler()
        }
    }

    func sidebarActivity(for item: SidebarSelection) -> SidebarActivityState {
        let convID: String?
        switch item {
        case .group(let id), .branch(let id):
            convID = id
        case .agent(let agentID):
            convID = directConversationIDByAgentID[agentID]
        }
        guard let convID else { return .idle }
        if awaitingApprovalConversationIDs.contains(convID) {
            return .awaitingApproval
        }
        if streamingConversationIDs.contains(convID) {
            return .streaming
        }
        return .idle
    }

    func hasUnsavedDraft(for item: SidebarSelection) -> Bool {
        let convID: String?
        switch item {
        case .group(let id), .branch(let id):
            convID = id
        case .agent(let agentID):
            convID = directConversationIDByAgentID[agentID]
        }
        guard let convID, convID != currentConversation?.id,
              let draft = draftsByConversationID[convID] else { return false }
        return !draft.isEmpty
    }

    func agentIsOrchestrator(for id: String?) -> Bool {
        guard let id else { return false }
        return agents.first(where: { $0.id == id })?.isOrchestrator ?? false
    }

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
        await refreshTokenUsageOverview()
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
        scheduleBackgroundPrefetch()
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
            allConversationsByID = Dictionary(uniqueKeysWithValues: all.map { ($0.id, $0) })
            groupConversations = all.filter(\.isGroup)
            branchedConversations = all.filter { !$0.isGroup && $0.title.contains(" · ") }
            for conv in all where !conv.isGroup && !conv.title.contains(" · ") {
                if let agentID = conv.memberAgentIDs.first {
                    directConversationIDByAgentID[agentID] = conv.id
                }
            }
        } catch {
            errorMessage = "加载群聊列表失败: \(error.localizedDescription)"
            showToast(style: .error, message: "加载群聊列表失败: \(error.localizedDescription)")
        }
    }

    private func persistCurrentDraft() {
        guard let prevConvID = currentConversation?.id else { return }
        let draft = ConversationDraft(
            text: draftText,
            attachments: pendingAttachments,
            replyingTo: replyingToMessage
        )
        if draft.isEmpty {
            draftsByConversationID.removeValue(forKey: prevConvID)
        } else {
            draftsByConversationID[prevConvID] = draft
        }
    }

    private func restoreDraft(for conversationID: String) {
        if let saved = draftsByConversationID[conversationID] {
            draftText = saved.text
            pendingAttachments = saved.attachments
            replyingToMessage = saved.replyingTo
        } else {
            draftText = ""
            pendingAttachments = []
            replyingToMessage = nil
        }
    }

    func setUserBrowsingHistory(_ browsing: Bool) {
        guard isUserBrowsingHistory != browsing else { return }
        isUserBrowsingHistory = browsing
        if !browsing {
            flushPendingDeltas(onlyForConversationID: currentConversation?.id)
        }
    }

    func updateCurrentScrollSnapshot(_ snapshot: ConversationScrollSnapshot) {
        guard let convID = currentConversation?.id else { return }
        conversationCache.updateScrollSnapshot(for: convID, snapshot: snapshot)
    }

    func handleWebSocketReconnected() {
        conversationCache.markAllNeedsRevalidation()
        if let conv = currentConversation {
            scheduleSilentRevalidation(for: conv)
        }
    }

    private func persistCurrentConversationToCache(persistToDisk: Bool = true) {
        guard let conv = currentConversation else { return }
        let existing = conversationCache.memoryEntry(for: conv.id)
        let entry = ConversationCacheEntry(
            conversation: conv,
            messages: messages,
            latestTailMessages: hasMoreNewerMessages ? (existing?.latestTailMessages) : nil,
            totalMessageCount: max(totalConversationMessages, messages.count),
            hasMoreBefore: hasMoreOlderMessages,
            hasMoreAfter: hasMoreNewerMessages,
            sessionAutoApprove: sessionAutoApprove,
            scrollSnapshot: existing?.scrollSnapshot ?? ConversationScrollSnapshot(),
            lastSyncedAt: existing?.lastSyncedAt ?? Date(),
            lastAccessedAt: Date(),
            needsRevalidation: existing?.needsRevalidation ?? false
        )
        conversationCache.upsert(entry, protecting: conv.id, persistToDisk: persistToDisk)
    }

    private func scheduleBackgroundPrefetch() {
        prefetchTask?.cancel()
        guard let api else { return }
        let activeID = currentConversation?.id
        var candidates: [ConversationModel] = []
        var seen = Set<String>()
        for conv in groupConversations + branchedConversations {
            if conv.id != activeID && seen.insert(conv.id).inserted {
                candidates.append(conv)
            }
        }
        for conv in allConversationsByID.values where !conv.isGroup && conv.id != activeID {
            if seen.insert(conv.id).inserted {
                candidates.append(conv)
            }
        }
        let targets = Array(candidates.prefix(6))
        guard !targets.isEmpty else { return }

        prefetchTask = Task { [weak self] in
            // Short pause so initial conversation paint & layout finish first.
            try? await Task.sleep(for: .milliseconds(350))
            guard !Task.isCancelled, let self else { return }
            for conv in targets {
                guard !Task.isCancelled else { return }
                if self.conversationCache.memoryEntry(for: conv.id) != nil {
                    continue
                }
                if let page = try? await api.listMessagesPage(
                    conversationID: conv.id,
                    limit: self.initialPageSize,
                    latest: true
                ) {
                    guard !Task.isCancelled else { return }
                    if self.conversationCache.memoryEntry(for: conv.id) == nil {
                        let entry = ConversationCacheEntry(
                            conversation: conv,
                            messages: page.items,
                            latestTailMessages: nil,
                            totalMessageCount: max(page.total, page.items.count),
                            hasMoreBefore: page.hasMoreBefore,
                            hasMoreAfter: page.hasMoreAfter,
                            sessionAutoApprove: false,
                            scrollSnapshot: ConversationScrollSnapshot(),
                            lastSyncedAt: Date(),
                            lastAccessedAt: Date(),
                            needsRevalidation: false
                        )
                        self.conversationCache.upsert(
                            entry,
                            protecting: self.currentConversation?.id,
                            persistToDisk: true
                        )
                    }
                }
                try? await Task.sleep(for: .milliseconds(80))
            }
        }
    }

    private func knownConversationID(for selection: SidebarSelection) -> String? {
        switch selection {
        case .group(let id), .branch(let id):
            return id
        case .agent(let agentID):
            return directConversationIDByAgentID[agentID]
        }
    }

    private func applyCachedEntry(
        _ cached: ConversationCacheEntry,
        targetMessageID: String?,
        highlightQuery: String?
    ) {
        cancelAllDecodeTasks()
        currentConversation = cached.conversation
        allConversationsByID[cached.conversation.id] = cached.conversation
        restoreDraft(for: cached.conversation.id)
        messages = cached.messages
        hasMoreOlderMessages = cached.hasMoreBefore
        hasMoreNewerMessages = cached.hasMoreAfter
        totalConversationMessages = max(cached.totalMessageCount, cached.messages.count)
        sessionAutoApprove = cached.sessionAutoApprove
        bypassAutoCompressMessageIDs.removeAll()
        isLoadingConversation = false
        isLoadingOlderMessages = false
        isLoadingNewerMessages = false

        if let targetID = targetMessageID {
            pendingRestoreScrollSnapshot = nil
            collapsedMessageIDs.remove(targetID)
            bypassAutoCompressMessageIDs.insert(targetID)
            pendingScrollToMessageID = targetID
            scrollToMessageNonce &+= 1
            if let q = highlightQuery, !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                activeHighlightQuery = q
            }
            flashHighlight(messageID: targetID)
        } else {
            pendingRestoreScrollSnapshot = cached.scrollSnapshot
        }
        conversationLoadToken &+= 1
        syncStreamingState()
    }

    private func scheduleSilentRevalidation(for conv: ConversationModel) {
        revalidateTask?.cancel()
        guard let api else { return }
        let targetConvID = conv.id
        revalidateTask = Task { [weak self] in
            guard let self, !Task.isCancelled else { return }
            do {
                let isDetached = self.hasMoreNewerMessages
                let autoApproveTask = Task { (try? await api.getSessionHarnessMode(conversationID: targetConvID)) }
                let page: MessageListResponse
                if !isDetached, let lastID = self.messages.last?.id,
                   let cached = self.conversationCache.memoryEntry(for: targetConvID),
                   !cached.needsRevalidation {
                    page = try await api.listMessagesPage(
                        conversationID: targetConvID,
                        limit: self.initialPageSize,
                        afterID: lastID
                    )
                } else {
                    page = try await api.listMessagesPage(
                        conversationID: targetConvID,
                        limit: self.initialPageSize,
                        latest: true
                    )
                }
                let autoApprove = await autoApproveTask.value
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }

                self.flushPendingDeltas(onlyForConversationID: targetConvID)

                if let autoApprove {
                    self.sessionAutoApprove = autoApprove
                    self.conversationCache.updateSessionAutoApprove(for: targetConvID, autoApprove: autoApprove)
                }

                if isDetached {
                    // User is reading a deep historical search window: update latestTailMessages in cache only!
                    if var cached = self.conversationCache.memoryEntry(for: targetConvID) {
                        cached.latestTailMessages = ConversationCacheStore.mergeTailSync(
                            existing: cached.latestTailMessages ?? [],
                            fetchedTail: page.items
                        )
                        cached.totalMessageCount = max(page.total, cached.totalMessageCount)
                        cached.lastSyncedAt = Date()
                        cached.needsRevalidation = false
                        self.conversationCache.upsert(cached, protecting: targetConvID, persistToDisk: true)
                    }
                    self.totalConversationMessages = max(page.total, self.totalConversationMessages)
                    return
                }

                let merged = ConversationCacheStore.mergeTailSync(existing: self.messages, fetchedTail: page.items)
                if merged != self.messages {
                    self.messages = merged
                }
                let olderExists = page.hasMoreBefore && (self.messages.count < page.total)
                if self.messages.count < page.total {
                    self.hasMoreOlderMessages = true
                } else {
                    self.hasMoreOlderMessages = olderExists
                }
                self.totalConversationMessages = max(page.total, self.messages.count)
                self.syncStreamingState()

                let existingScroll = self.conversationCache.memoryEntry(for: targetConvID)?.scrollSnapshot ?? ConversationScrollSnapshot()
                let updatedEntry = ConversationCacheEntry(
                    conversation: conv,
                    messages: self.messages,
                    latestTailMessages: nil,
                    totalMessageCount: self.totalConversationMessages,
                    hasMoreBefore: self.hasMoreOlderMessages,
                    hasMoreAfter: false,
                    sessionAutoApprove: self.sessionAutoApprove,
                    scrollSnapshot: existingScroll,
                    lastSyncedAt: Date(),
                    lastAccessedAt: Date(),
                    needsRevalidation: false
                )
                self.conversationCache.upsert(updatedEntry, protecting: targetConvID, persistToDisk: true)
            } catch is CancellationError {
                return
            } catch {
                // Silent revalidation failure should never disrupt already-displayed cached history.
                let nsErr = error as NSError
                if nsErr.domain == "ThinkTankAPI" && nsErr.code == 404,
                   self.currentConversation?.id == targetConvID {
                    self.conversationCache.remove(conversationID: targetConvID)
                    self.cancelAllDecodeTasks()
                    self.currentConversation = nil
                    self.messages = []
                    self.selection = nil
                    self.errorMessage = "该会话不存在或已被删除"
                    self.showToast(style: .error, message: "该会话不存在或已被删除")
                    await self.refreshGroups()
                }
            }
        }
    }

    func select(_ newSelection: SidebarSelection?) {
        selection = newSelection
        selectionLoadTask?.cancel()
        selectionLoadTask = Task { [weak self] in
            await self?.applySelection(newSelection)
        }
    }

    func applySelection(
        _ newSelection: SidebarSelection?,
        targetMessageID: String? = nil,
        highlightQuery: String? = nil
    ) async {
        // Flush any buffered streaming deltas and persist current conversation state to cache before switching.
        flushPendingDeltas()
        let previousConvID = currentConversation?.id
        persistCurrentDraft()
        persistCurrentConversationToCache(persistToDisk: true)
        if let previousConvID {
            conversationCache.trimBackgroundConversation(previousConvID)
        }

        revalidateTask?.cancel()
        loadOlderTask?.cancel()
        loadNewerTask?.cancel()
        isLoadingOlderMessages = false
        isLoadingNewerMessages = false
        isUserBrowsingHistory = false

        selection = newSelection
        contextCompressedNotice = nil
        lastRecalledMemories = []
        errorMessage = nil

        if targetMessageID == nil {
            pendingScrollToMessageID = nil
            closeInChatSearch(clearHighlight: true)
        }

        guard let newSelection, let api else {
            cancelAllDecodeTasks()
            currentConversation = nil
            messages = []
            hasMoreOlderMessages = false
            hasMoreNewerMessages = false
            totalConversationMessages = 0
            pendingRestoreScrollSnapshot = nil
            draftText = ""
            pendingAttachments = []
            replyingToMessage = nil
            isLoadingConversation = false
            return
        }

        // Fast path 1: Instant L1 RAM cache hit (0ms synchronous, zero spinner flicker!).
        if let knownID = knownConversationID(for: newSelection),
           var cached = conversationCache.memoryEntry(for: knownID) {
            if let latestMeta = allConversationsByID[knownID] {
                cached.conversation = latestMeta
            }
            if let targetID = targetMessageID {
                if cached.messages.contains(where: { $0.id == targetID }) {
                    applyCachedEntry(cached, targetMessageID: targetID, highlightQuery: highlightQuery)
                    if conversationCache.isStale(cached) {
                        scheduleSilentRevalidation(for: cached.conversation)
                    }
                    return
                }
                // Target message is outside cached window: display cached conversation header right away, then fetch around-window.
                currentConversation = cached.conversation
                restoreDraft(for: cached.conversation.id)
            } else {
                // If user previously left this conversation while in a detached search window, restore live tail smoothly.
                if cached.isDetachedHistoryWindow, let tail = cached.latestTailMessages, !tail.isEmpty {
                    cached.messages = tail
                    cached.latestTailMessages = nil
                    cached.hasMoreAfter = false
                    cached.hasMoreBefore = cached.totalMessageCount > tail.count
                }
                applyCachedEntry(cached, targetMessageID: nil, highlightQuery: nil)
                if conversationCache.isStale(cached) || !streamingConversationIDs.contains(knownID) {
                    scheduleSilentRevalidation(for: cached.conversation)
                }
                return
            }
        }

        // Fast path 2: L2 disk cache hydration (< 2ms) before hitting backend.
        if targetMessageID == nil,
           let knownID = knownConversationID(for: newSelection),
           var diskEntry = await conversationCache.loadEntry(for: knownID) {
            guard !Task.isCancelled, selection == newSelection else { return }
            if let latestMeta = allConversationsByID[knownID] {
                diskEntry.conversation = latestMeta
            }
            applyCachedEntry(diskEntry, targetMessageID: nil, highlightQuery: nil)
            scheduleSilentRevalidation(for: diskEntry.conversation)
            return
        }

        isLoadingConversation = true
        defer { isLoadingConversation = false }

        do {
            let conv: ConversationModel
            switch newSelection {
            case .agent(let agentID):
                if let knownID = directConversationIDByAgentID[agentID],
                   let existing = allConversationsByID[knownID] {
                    conv = existing
                } else {
                    conv = try await api.getOrCreateDirectConversation(agentID: agentID)
                    directConversationIDByAgentID[agentID] = conv.id
                }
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

            // Re-check cache after resolving direct conversation ID (first time clicking an agent whose direct ID wasn't mapped yet).
            if targetMessageID == nil,
               let cached = await conversationCache.loadEntry(for: conv.id) {
                guard !Task.isCancelled, selection == newSelection else { return }
                var hydrated = cached
                hydrated.conversation = conv
                applyCachedEntry(hydrated, targetMessageID: nil, highlightQuery: nil)
                scheduleSilentRevalidation(for: conv)
                return
            }

            currentConversation = conv
            allConversationsByID[conv.id] = conv
            restoreDraft(for: conv.id)

            let autoApproveTask = Task { (try? await api.getSessionHarnessMode(conversationID: conv.id)) ?? false }
            let page: MessageListResponse
            var savedTailForDetached: [MessageModel]? = nil
            if let targetID = targetMessageID {
                let latestPage = try await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, latest: true)
                if latestPage.items.contains(where: { $0.id == targetID }) {
                    page = latestPage
                } else {
                    savedTailForDetached = latestPage.items
                    if let aroundPage = try? await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, aroundMessageID: targetID),
                       !aroundPage.items.isEmpty {
                        page = aroundPage
                    } else {
                        page = latestPage
                        savedTailForDetached = nil
                    }
                }
            } else {
                page = try await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, latest: true)
            }
            let autoApprove = await autoApproveTask.value
            guard !Task.isCancelled, selection == newSelection else { return }

            cancelAllDecodeTasks()
            messages = page.items
            hasMoreOlderMessages = page.hasMoreBefore
            hasMoreNewerMessages = page.hasMoreAfter
            totalConversationMessages = max(page.total, page.items.count)
            sessionAutoApprove = autoApprove
            bypassAutoCompressMessageIDs.removeAll()

            if let targetID = targetMessageID {
                pendingRestoreScrollSnapshot = nil
                collapsedMessageIDs.remove(targetID)
                bypassAutoCompressMessageIDs.insert(targetID)
                pendingScrollToMessageID = targetID
                scrollToMessageNonce &+= 1
                if let q = highlightQuery, !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    activeHighlightQuery = q
                }
                flashHighlight(messageID: targetID)
            } else {
                pendingRestoreScrollSnapshot = ConversationScrollSnapshot(wasAtBottom: true)
            }

            conversationLoadToken &+= 1
            syncStreamingState()

            let entry = ConversationCacheEntry(
                conversation: conv,
                messages: page.items,
                latestTailMessages: page.hasMoreAfter ? savedTailForDetached : nil,
                totalMessageCount: totalConversationMessages,
                hasMoreBefore: page.hasMoreBefore,
                hasMoreAfter: page.hasMoreAfter,
                sessionAutoApprove: autoApprove,
                scrollSnapshot: ConversationScrollSnapshot(wasAtBottom: targetMessageID == nil),
                lastSyncedAt: Date(),
                lastAccessedAt: Date(),
                needsRevalidation: false
            )
            conversationCache.upsert(entry, protecting: conv.id, persistToDisk: true)
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled, selection == newSelection else { return }
            let nsErr = error as NSError
            if nsErr.domain == "ThinkTankAPI" && nsErr.code == 404 {
                if let staleID = knownConversationID(for: newSelection) {
                    conversationCache.remove(conversationID: staleID)
                }
                cancelAllDecodeTasks()
                currentConversation = nil
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                totalConversationMessages = 0
                bypassAutoCompressMessageIDs.removeAll()
                isStreaming = false
                selection = nil
                errorMessage = "该会话不存在或已被删除"
                showToast(style: .error, message: "该会话不存在或已被删除")
                await refreshGroups()
            } else {
                errorMessage = "加载会话失败: \(error.localizedDescription)"
                showToast(style: .error, message: "加载会话失败: \(error.localizedDescription)")
            }
        }
    }

    // MARK: - Seamless Cursor-Based History Loading

    func loadOlderMessages() {
        guard let conv = currentConversation,
              let api,
              hasMoreOlderMessages,
              !isLoadingOlderMessages,
              let oldestID = messages.first?.id else {
            return
        }
        let targetConvID = conv.id
        isLoadingOlderMessages = true
        loadOlderTask?.cancel()
        loadOlderTask = Task { [weak self] in
            defer {
                if let self, self.currentConversation?.id == targetConvID {
                    self.isLoadingOlderMessages = false
                }
            }
            guard let self else { return }
            do {
                let page = try await api.listMessagesPage(
                    conversationID: targetConvID,
                    limit: self.historyPageSize,
                    beforeID: oldestID
                )
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                let existingIDs = Set(self.messages.map(\.id))
                let freshOlder = page.items.filter { !existingIDs.contains($0.id) }
                if !freshOlder.isEmpty {
                    self.messages.insert(contentsOf: freshOlder, at: 0)
                    self.historyPrependNonce &+= 1
                }
                self.hasMoreOlderMessages = page.hasMoreBefore && !freshOlder.isEmpty
                self.totalConversationMessages = max(page.total, self.messages.count)
                self.persistCurrentConversationToCache(persistToDisk: false)
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                self.errorMessage = "加载更早历史消息失败: \(error.localizedDescription)"
            }
        }
    }

    func loadNewerMessages() {
        guard let conv = currentConversation,
              let api,
              hasMoreNewerMessages,
              !isLoadingNewerMessages,
              let newestID = messages.last?.id else {
            return
        }
        let targetConvID = conv.id
        isLoadingNewerMessages = true
        loadNewerTask?.cancel()
        loadNewerTask = Task { [weak self] in
            defer {
                if let self, self.currentConversation?.id == targetConvID {
                    self.isLoadingNewerMessages = false
                }
            }
            guard let self else { return }
            do {
                let page = try await api.listMessagesPage(
                    conversationID: targetConvID,
                    limit: self.historyPageSize,
                    afterID: newestID
                )
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                let existingIDs = Set(self.messages.map(\.id))
                let freshNewer = page.items.filter { !existingIDs.contains($0.id) }
                if !freshNewer.isEmpty {
                    self.messages.append(contentsOf: freshNewer)
                }
                self.hasMoreNewerMessages = page.hasMoreAfter && !freshNewer.isEmpty
                self.totalConversationMessages = max(page.total, self.messages.count)
                if !self.hasMoreNewerMessages,
                   let cachedTail = self.conversationCache.memoryEntry(for: targetConvID)?.latestTailMessages,
                   !cachedTail.isEmpty {
                    self.messages = ConversationCacheStore.mergeTailSync(existing: self.messages, fetchedTail: cachedTail)
                }
                self.syncStreamingState()
                self.persistCurrentConversationToCache(persistToDisk: false)
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                self.errorMessage = "加载后续消息失败: \(error.localizedDescription)"
            }
        }
    }

    func jumpToLatestMessages() async {
        guard let conv = currentConversation else { return }
        flushPendingDeltas(onlyForConversationID: conv.id)
        guard hasMoreNewerMessages else { return }

        if let cached = conversationCache.memoryEntry(for: conv.id),
           let tail = cached.latestTailMessages, !tail.isEmpty {
            messages = tail
            hasMoreNewerMessages = false
            hasMoreOlderMessages = cached.totalMessageCount > tail.count
            totalConversationMessages = max(cached.totalMessageCount, tail.count)
            pendingRestoreScrollSnapshot = ConversationScrollSnapshot(wasAtBottom: true)
            conversationLoadToken &+= 1
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
            scheduleSilentRevalidation(for: conv)
            return
        }

        guard let api else { return }
        isLoadingNewerMessages = true
        defer { isLoadingNewerMessages = false }
        do {
            let page = try await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, latest: true)
            guard currentConversation?.id == conv.id else { return }
            messages = page.items
            hasMoreOlderMessages = page.hasMoreBefore
            hasMoreNewerMessages = false
            totalConversationMessages = max(page.total, page.items.count)
            pendingRestoreScrollSnapshot = ConversationScrollSnapshot(wasAtBottom: true)
            conversationLoadToken &+= 1
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
        } catch {
            errorMessage = "返回最新对话失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Agent CRUD

    func openCreateAgent() {
        sheetErrorMessage = nil
        editingAgent = nil
        showAgentForm = true
    }

    func openEditAgent(_ agent: AgentModel) {
        sheetErrorMessage = nil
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

    @discardableResult
    func saveAgent(_ sub: AgentFormSubmission) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingAgent = true
        sheetErrorMessage = nil
        defer { isSavingAgent = false }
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
            showToast(style: .success, message: sub.editingID == nil ? "已创建 Agent「\(saved.name)」" : "已保存 Agent「\(saved.name)」")
            return true
        } catch {
            sheetErrorMessage = "保存 Agent 失败: \(error.localizedDescription)"
            return false
        }
    }

    func deleteAgent(_ agent: AgentModel) async {
        guard let api else { return }
        do {
            try await api.deleteAgent(id: agent.id)
            if let convID = directConversationIDByAgentID.removeValue(forKey: agent.id) {
                conversationCache.remove(conversationID: convID)
                allConversationsByID.removeValue(forKey: convID)
                draftsByConversationID.removeValue(forKey: convID)
                streamingConversationIDs.remove(convID)
                awaitingApprovalConversationIDs.remove(convID)
            }
            if selection == .agent(agent.id) {
                selection = nil
                currentConversation = nil
                messages = []
                draftText = ""
                pendingAttachments = []
                replyingToMessage = nil
            }
            await refreshAgents()
            if selection == nil, let first = agents.first {
                await applySelection(.agent(first.id))
            }
            showToast(style: .info, message: "已删除 Agent「\(agent.name)」")
        } catch {
            errorMessage = "删除 Agent 失败: \(error.localizedDescription)"
            showToast(style: .error, message: "删除 Agent 失败: \(error.localizedDescription)")
        }
    }

    // MARK: - Group CRUD

    func openCreateGroup() {
        sheetErrorMessage = nil
        editingGroup = nil
        showGroupForm = true
    }

    func openEditGroup(_ group: ConversationModel) {
        sheetErrorMessage = nil
        editingGroup = group
        showGroupForm = true
    }

    @discardableResult
    func saveGroup(id: String?, title: String, groupMode: String, moderatorAgentID: String?, maxRounds: Int, memberIDs: [String]) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingGroup = true
        sheetErrorMessage = nil
        defer { isSavingGroup = false }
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
            showToast(style: .success, message: id == nil ? "已创建群聊「\(saved.title)」" : "已更新群聊「\(saved.title)」")
            return true
        } catch {
            sheetErrorMessage = "保存群聊失败: \(error.localizedDescription)"
            return false
        }
    }

    func switchGroupMode(_ newMode: String) async {
        guard let conv = currentConversation, conv.isGroup, let api else { return }
        do {
            let updated = try await api.updateGroup(id: conv.id, groupMode: newMode)
            currentConversation = updated
            allConversationsByID[updated.id] = updated
            conversationCache.updateConversationMetadata(updated)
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
            allConversationsByID[updated.id] = updated
            conversationCache.updateConversationMetadata(updated)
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
            conversationCache.remove(conversationID: group.id)
            allConversationsByID.removeValue(forKey: group.id)
            draftsByConversationID.removeValue(forKey: group.id)
            streamingConversationIDs.remove(group.id)
            awaitingApprovalConversationIDs.remove(group.id)
            if selection == .group(group.id) {
                selection = nil
                currentConversation = nil
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                totalConversationMessages = 0
                draftText = ""
                pendingAttachments = []
                replyingToMessage = nil
            }
            await refreshGroups()
            showToast(style: .info, message: "已删除群聊「\(group.title)」")
        } catch {
            errorMessage = "删除群聊失败: \(error.localizedDescription)"
            showToast(style: .error, message: "删除群聊失败: \(error.localizedDescription)")
        }
    }

    func deleteBranchedConversation(_ conv: ConversationModel) async {
        guard let api else { return }
        do {
            try await api.deleteConversation(id: conv.id)
            conversationCache.remove(conversationID: conv.id)
            allConversationsByID.removeValue(forKey: conv.id)
            draftsByConversationID.removeValue(forKey: conv.id)
            streamingConversationIDs.remove(conv.id)
            awaitingApprovalConversationIDs.remove(conv.id)
            if selection == .branch(conv.id) {
                selection = nil
                currentConversation = nil
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                totalConversationMessages = 0
                draftText = ""
                pendingAttachments = []
                replyingToMessage = nil
            }
            await refreshGroups()
            showToast(style: .info, message: "已删除分支对话「\(conv.title)」")
        } catch {
            errorMessage = "删除分支对话失败: \(error.localizedDescription)"
            showToast(style: .error, message: "删除分支对话失败: \(error.localizedDescription)")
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

    /// Every agent message is automatically compressed into a live summary card while processing,
    /// and immediately decodes into normal dialogue once that individual agent completes.
    func isMessageAutoCompressed(_ message: MessageModel) -> Bool {
        guard message.senderType != "user" else { return false }
        guard !collapsedMessageIDs.contains(message.id) else { return false }
        guard !bypassAutoCompressMessageIDs.contains(message.id) else { return false }
        return message.isProcessing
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

    func isMessageDecoding(_ messageID: String) -> Bool {
        decodingVisibleBlocksByMessageID[messageID] != nil
    }

    func decodingVisibleBlockLimit(for messageID: String) -> Int? {
        decodingVisibleBlocksByMessageID[messageID]
    }

    func isMessageSummaryExpanded(_ messageID: String) -> Bool {
        expandedSummaryMessageIDs.contains(messageID)
    }

    func toggleMessageSummaryExpanded(_ messageID: String) {
        if expandedSummaryMessageIDs.contains(messageID) {
            expandedSummaryMessageIDs.remove(messageID)
        } else {
            expandedSummaryMessageIDs.insert(messageID)
        }
    }

    var completedSummarizableAgentMessages: [MessageModel] {
        messages.filter { msg in
            msg.senderType != "user" && !msg.isProcessing && msg.status != "failed" && msg.messageSummary.hasSubstantiveContent
        }
    }

    var areAllSummariesExpanded: Bool {
        let targets = completedSummarizableAgentMessages
        return !targets.isEmpty && targets.allSatisfy { expandedSummaryMessageIDs.contains($0.id) }
    }

    func toggleExpandAllSummaries() {
        let targets = completedSummarizableAgentMessages
        guard !targets.isEmpty else { return }
        if areAllSummariesExpanded {
            for msg in targets {
                expandedSummaryMessageIDs.remove(msg.id)
            }
        } else {
            for msg in targets {
                expandedSummaryMessageIDs.insert(msg.id)
            }
        }
    }

    func startDecodeReveal(for message: MessageModel) {
        let msgID = message.id
        decodeTasksByMessageID[msgID]?.cancel()
        decodeTasksByMessageID.removeValue(forKey: msgID)

        let totalBlocks = max(1, MarkdownBlockParser.parse(message.displayText).count)
        decodingVisibleBlocksByMessageID[msgID] = 1
        decodeScrollNonce &+= 1

        decodeTasksByMessageID[msgID] = Task { [weak self] in
            defer {
                if let self {
                    self.decodeTasksByMessageID.removeValue(forKey: msgID)
                }
            }
            if totalBlocks <= 1 {
                try? await Task.sleep(for: .milliseconds(220))
                guard !Task.isCancelled, let self else { return }
                self.decodingVisibleBlocksByMessageID.removeValue(forKey: msgID)
                self.decodeScrollNonce &+= 1
                return
            }

            // Reveal blocks progressively within ~260–540ms so decoding feels crisp and never slows reading.
            let maxSteps = 8
            let stepSize = max(1, (totalBlocks + maxSteps - 1) / maxSteps)
            let totalSteps = max(1, (totalBlocks + stepSize - 1) / stepSize)
            let stepDelayMS = min(70, max(35, 480 / totalSteps))

            var visible = 1
            while visible < totalBlocks {
                try? await Task.sleep(for: .milliseconds(stepDelayMS))
                guard !Task.isCancelled, let self else { return }
                visible = min(totalBlocks, visible + stepSize)
                self.decodingVisibleBlocksByMessageID[msgID] = visible
                self.decodeScrollNonce &+= 1
            }

            try? await Task.sleep(for: .milliseconds(80))
            guard !Task.isCancelled, let self else { return }
            self.decodingVisibleBlocksByMessageID.removeValue(forKey: msgID)
            self.decodeScrollNonce &+= 1
        }
    }

    func finishDecoding(messageID: String) {
        decodeTasksByMessageID[messageID]?.cancel()
        decodeTasksByMessageID.removeValue(forKey: messageID)
        if decodingVisibleBlocksByMessageID.removeValue(forKey: messageID) != nil {
            decodeScrollNonce &+= 1
        }
    }

    private func cancelAllDecodeTasks() {
        for task in decodeTasksByMessageID.values {
            task.cancel()
        }
        decodeTasksByMessageID.removeAll()
        decodingVisibleBlocksByMessageID.removeAll()
    }

    private func syncStreamingState() {
        let active = messages.contains { $0.isProcessing }
        let hasAwaiting = messages.contains { msg in
            msg.isProcessing && msg.toolEvents.contains(where: { $0.status == "awaiting_approval" })
        }
        isStreaming = active
        if let convID = currentConversation?.id {
            if active {
                streamingConversationIDs.insert(convID)
            } else {
                streamingConversationIDs.remove(convID)
            }
            if hasAwaiting {
                awaitingApprovalConversationIDs.insert(convID)
            } else {
                awaitingApprovalConversationIDs.remove(convID)
            }
        }
        if !active {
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
        draftsByConversationID.removeValue(forKey: conv.id)
        errorMessage = nil

        do {
            if hasMoreNewerMessages {
                await jumpToLatestMessages()
            }
            flushPendingDeltas(onlyForConversationID: conv.id)
            let result = try await api.sendMessage(conversationID: conv.id, text: outgoingText, attachmentIDs: attIDs)
            // Guard against WebSocket events arriving before the HTTP response:
            // insert userMessage ahead of any already-created agent message and skip duplicates.
            let agentIDs = Set(result.agentMessages.map(\.message.id))
            var addedCount = 0
            if !messages.contains(where: { $0.id == result.userMessage.id }) {
                if let earliestAgentIdx = messages.firstIndex(where: { agentIDs.contains($0.id) }) {
                    messages.insert(result.userMessage, at: earliestAgentIdx)
                } else {
                    messages.append(result.userMessage)
                }
                addedCount += 1
            }
            for ref in result.agentMessages {
                if !messages.contains(where: { $0.id == ref.message.id }) {
                    messages.append(ref.message)
                    addedCount += 1
                }
            }
            totalConversationMessages = max(totalConversationMessages + addedCount, messages.count)
            lastRecalledMemories = result.recalledMemories ?? []
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
        } catch {
            draftText = rawText
            replyingToMessage = savedReply
            pendingAttachments = savedAttachments
            errorMessage = error.localizedDescription
        }
    }

    func stopStreaming() async {
        guard let conv = currentConversation, let api else { return }
        flushPendingDeltas(onlyForConversationID: conv.id)
        do {
            try await api.cancelAll(conversationID: conv.id)
            var toDecode: [MessageModel] = []
            for idx in messages.indices where messages[idx].isProcessing {
                let wasAutoCompressed = isMessageAutoCompressed(messages[idx])
                messages[idx].status = "canceled"
                messages[idx].cancelActiveToolEvents()
                bypassAutoCompressMessageIDs.remove(messages[idx].id)
                if !isUserBrowsingHistory && wasAutoCompressed && messages[idx].messageSummary.hasSubstantiveContent {
                    toDecode.append(messages[idx])
                }
            }
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
            for msg in toDecode {
                startDecodeReveal(for: msg)
            }
        } catch {
            errorMessage = "停止生成失败: \(error.localizedDescription)"
        }
    }

    private func scheduleDeltaFlush() {
        guard deltaFlushTask == nil else { return }
        // Adaptive cadence: ~20fps while watching live output at bottom, ~6fps while scrolling history
        // so historical reading remains butter-smooth even under heavy multi-agent streaming.
        let delayMS = isUserBrowsingHistory ? 160 : 50
        deltaFlushTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMS))
            guard !Task.isCancelled, let self else { return }
            self.deltaFlushTask = nil
            self.flushPendingDeltas()
        }
    }

    private func flushPendingDeltas(onlyForConversationID filterConvID: String? = nil) {
        if filterConvID == nil {
            deltaFlushTask?.cancel()
            deltaFlushTask = nil
        }

        // Flush coalesced live token call stats in a single @Published batch.
        if filterConvID == nil && !pendingLiveTokenCalls.isEmpty {
            let batched = pendingLiveTokenCalls
            pendingLiveTokenCalls.removeAll(keepingCapacity: true)
            var next = liveTokenCallsByID
            for (k, v) in batched {
                next[k] = v
            }
            liveTokenCallsByID = next
        }

        guard !pendingDeltasByKey.isEmpty else { return }

        var activeChunks: [PendingDeltaChunk] = []
        var backgroundChunks: [PendingDeltaChunk] = []
        let activeConvID = currentConversation?.id
        let isActiveDetached = hasMoreNewerMessages

        for (key, chunk) in pendingDeltasByKey {
            if let filterConvID, chunk.conversationID != filterConvID {
                continue
            }
            pendingDeltasByKey.removeValue(forKey: key)
            if chunk.conversationID == activeConvID && !isActiveDetached {
                activeChunks.append(chunk)
            } else {
                backgroundChunks.append(chunk)
            }
        }

        // 1. Background (or detached-history) deltas go straight into ConversationCache with ZERO SwiftUI re-render!
        for chunk in backgroundChunks {
            conversationCache.applyBackgroundDelta(
                conversationID: chunk.conversationID,
                messageID: chunk.messageID,
                agentID: chunk.agentID,
                delta: chunk.text
            )
        }

        // 2. Active conversation deltas apply in a SINGLE array mutation (1 SwiftUI diff pass).
        if !activeChunks.isEmpty, let activeConvID {
            var updated = messages
            var anyProcessing = false
            for chunk in activeChunks {
                if let idx = updated.firstIndex(where: { $0.id == chunk.messageID }) {
                    updated[idx].appendDelta(chunk.text)
                    if updated[idx].isProcessing {
                        anyProcessing = true
                    }
                } else {
                    var dynamicMsg = MessageModel(
                        id: chunk.messageID,
                        conversationID: activeConvID,
                        senderType: "agent",
                        senderAgentID: chunk.agentID,
                        status: "streaming"
                    )
                    dynamicMsg.appendDelta(chunk.text)
                    updated.append(dynamicMsg)
                    anyProcessing = true
                }
            }
            messages = updated
            totalConversationMessages = max(totalConversationMessages, updated.count)
            if anyProcessing && !isStreaming {
                isStreaming = true
            }
            persistCurrentConversationToCache(persistToDisk: false)
        }
    }

    func handleStreamEvent(_ env: StreamEnvelope) {
        // Real-time token usage events update globally across ALL conversations & daily totals.
        if env.event == "token.usage" {
            handleCommittedTokenUsageEvent(env)
            return
        }
        if env.event == "token.usage_live" {
            handleLiveTokenUsageEvent(env)
            return
        }

        guard let convID = env.conversationID else { return }

        // Fast path for high-frequency text deltas: buffer & coalesce so @MainActor stays silky smooth!
        if env.event == "message.delta", let msgID = env.messageID, let delta = env.data?.delta, !delta.isEmpty {
            if !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
            let key = "\(convID)|\(msgID)"
            if var existing = pendingDeltasByKey[key] {
                existing.text += delta
                pendingDeltasByKey[key] = existing
            } else {
                pendingDeltasByKey[key] = PendingDeltaChunk(
                    conversationID: convID,
                    messageID: msgID,
                    agentID: env.agentID,
                    text: delta
                )
            }
            scheduleDeltaFlush()
            return
        }

        // Flush any buffered deltas for this conversation before processing structural/terminal events
        // so text ordering is 100% lossless and deterministic.
        flushPendingDeltas(onlyForConversationID: convID)

        // Track background activity across ALL conversations so sidebar badges stay live
        switch env.event {
        case "round.done":
            streamingConversationIDs.remove(convID)
            awaitingApprovalConversationIDs.remove(convID)
            clearLiveTokenCalls(conversationID: convID)
        case "message.start", "message.delta", "qa.finding", "qa.governance":
            if !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
        case "harness.tool_event":
            let st = env.data?.status ?? ""
            if (st == "running" || st == "awaiting_approval") && !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
            if st == "awaiting_approval" {
                awaitingApprovalConversationIDs.insert(convID)
                let toolLabel = env.data?.displayName ?? env.data?.toolName ?? "本机操作"
                AccessibilityAnnouncer.announce("工具 \(toolLabel) 等待您的批准确认")
            } else if convID != currentConversation?.id,
                      !st.isEmpty,
                      st != "awaiting_approval" {
                awaitingApprovalConversationIDs.remove(convID)
            }
        case "message.done", "message.error":
            if let msgID = env.messageID, !msgID.isEmpty {
                clearLiveTokenCalls(messageID: msgID)
            }
            if convID != currentConversation?.id {
                awaitingApprovalConversationIDs.remove(convID)
            }
        default:
            break
        }

        // Non-active conversation OR active conversation currently viewing a detached deep-history window:
        // update directly in ConversationCache so live execution stays 100% lossless without disturbing reading!
        if convID != currentConversation?.id || hasMoreNewerMessages {
            conversationCache.applyBackgroundStreamEvent(env, activeStreamingConvIDs: streamingConversationIDs)
            if convID == currentConversation?.id && hasMoreNewerMessages {
                isStreaming = streamingConversationIDs.contains(convID)
            }
            return
        }

        if env.event == "round.done" {
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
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
                let updatedConv = conv.updatingSummary(
                    rollingSummary: updatedSummary,
                    summaryUptoMsgID: updatedUpto
                )
                currentConversation = updatedConv
                allConversationsByID[updatedConv.id] = updatedConv
                conversationCache.updateConversationMetadata(updatedConv)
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
            totalConversationMessages = max(totalConversationMessages + 1, messages.count)
            idx = messages.count - 1
        }
        guard let messageIdx = idx else { return }

        switch env.event {
        case "message.start":
            finishDecoding(messageID: msgID)
            messages[messageIdx].status = "streaming"
            isStreaming = true
            persistCurrentConversationToCache(persistToDisk: false)
        case "message.delta":
            if let delta = env.data?.delta {
                messages[messageIdx].appendDelta(delta)
            }
            if messages[messageIdx].isProcessing {
                isStreaming = true
            }
            persistCurrentConversationToCache(persistToDisk: false)
        case "harness.tool_event":
            if let toolEvent = env.data?.asHarnessToolEvent() {
                messages[messageIdx].upsertToolEvent(toolEvent)
            }
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: false)
        case "qa.finding":
            if let finding = env.data?.finding {
                messages[messageIdx].upsertQAFinding(finding)
            }
            if messages[messageIdx].isProcessing {
                isStreaming = true
            }
            persistCurrentConversationToCache(persistToDisk: false)
        case "qa.governance":
            if let govEv = env.data?.asQAGovernanceEvent() {
                messages[messageIdx].appendQAGovernanceEvent(govEv)
                if govEv.eventType == "run_completed" || govEv.eventType == "circuit_breaker_tripped" || govEv.eventType == "scope_blocked" {
                    Task { await refreshQARuns() }
                }
            }
            if messages[messageIdx].isProcessing {
                isStreaming = true
            }
            persistCurrentConversationToCache(persistToDisk: false)
        case "message.status":
            let wasProcessing = messages[messageIdx].isProcessing
            let wasAutoCompressed = isMessageAutoCompressed(messages[messageIdx])
            if let st = env.data?.status {
                messages[messageIdx].status = st
            }
            let nowFinished = !messages[messageIdx].isProcessing
            if nowFinished {
                bypassAutoCompressMessageIDs.remove(msgID)
            }
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: nowFinished)
            if !isUserBrowsingHistory && wasProcessing && nowFinished && wasAutoCompressed && messages[messageIdx].status != "failed" && messages[messageIdx].messageSummary.hasSubstantiveContent {
                startDecodeReveal(for: messages[messageIdx])
            }
        case "message.done":
            let wasProcessing = messages[messageIdx].isProcessing
            let wasAutoCompressed = isMessageAutoCompressed(messages[messageIdx])
            let finalStatus = env.data?.status ?? "completed"
            messages[messageIdx].status = finalStatus
            messages[messageIdx].latencyMS = env.data?.latencyMS
            bypassAutoCompressMessageIDs.remove(msgID)
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
            if !isUserBrowsingHistory && wasProcessing && wasAutoCompressed && finalStatus != "failed" && messages[messageIdx].messageSummary.hasSubstantiveContent {
                startDecodeReveal(for: messages[messageIdx])
            }
        case "message.error":
            finishDecoding(messageID: msgID)
            messages[messageIdx].status = "failed"
            messages[messageIdx].errorMessage = env.data?.error ?? "执行失败"
            bypassAutoCompressMessageIDs.remove(msgID)
            syncStreamingState()
            persistCurrentConversationToCache(persistToDisk: true)
        default:
            break
        }
    }

    // MARK: - QA Suite Presets (总控 + 6 位专家)

    func openQASuiteManager() {
        sheetErrorMessage = nil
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
            sheetErrorMessage = "读取 QA 治理护栏配置失败: \(error.localizedDescription)"
        }
    }

    func saveQAGuardrails(_ policy: QAGuardrailPolicyModel) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingGuardrails = true
        sheetErrorMessage = nil
        defer { isSavingGuardrails = false }
        do {
            qaGuardrails = try await api.updateQAGuardrails(policy)
            errorMessage = nil
            showToast(style: .success, message: "治理护栏策略已保存并生效")
            return true
        } catch {
            sheetErrorMessage = "保存 QA 治理护栏失败: \(error.localizedDescription)"
            return false
        }
    }

    func checkQAScope(url: String) async {
        guard let api else {
            sheetErrorMessage = "后端尚未连接"
            return
        }
        sheetErrorMessage = nil
        do {
            scopeCheckResult = try await api.checkQAScope(url: url)
        } catch {
            sheetErrorMessage = "校验 Scope 白名单失败: \(error.localizedDescription)"
        }
    }

    func refreshQARuns() async {
        guard let api else { return }
        isLoadingQARuns = true
        defer { isLoadingQARuns = false }
        do {
            qaRuns = try await api.listQARuns(conversationID: nil, limit: 30)
        } catch {
            sheetErrorMessage = "加载 QA 运行与审计记录失败: \(error.localizedDescription)"
        }
    }

    func abortQARun(id: String) async {
        guard let api else { return }
        sheetErrorMessage = nil
        do {
            try await api.abortQARun(id: id)
            await refreshQARuns()
            errorMessage = nil
            showToast(style: .info, message: "已对运行 \(id) 发送紧急熔断指令")
        } catch {
            sheetErrorMessage = "触发紧急熔断失败: \(error.localizedDescription)"
        }
    }

    func refreshQAPresets() async {
        guard let api else { return }
        do {
            qaPresets = try await api.listQAPresets()
        } catch {
            sheetErrorMessage = "加载测试 Agent 套件目录失败: \(error.localizedDescription)"
        }
    }

    func isQAPresetInstalled(_ preset: QAPresetItem) -> Bool {
        agents.contains {
            (!($0.presetKey.isEmpty) && $0.presetKey == preset.presetKey) ||
            $0.name.caseInsensitiveCompare(preset.name) == .orderedSame
        }
    }

    @discardableResult
    func ensureQASuite(includeOptional: Bool = true, createGroup: Bool = true, presetKeys: [String]? = nil) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isProvisioningQASuite = true
        sheetErrorMessage = nil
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
            let addedCount = res.createdIDs.count
            showToast(
                style: .success,
                message: addedCount > 0 ? "已成功补齐 \(addedCount) 位测试专家 Agent" : "测试专家套件已全部就绪"
            )
            return true
        } catch {
            sheetErrorMessage = "配置测试 Agent 套件失败: \(error.localizedDescription)"
            return false
        }
    }

    // MARK: - Harness (Laptop Operation)

    @discardableResult
    func createMacOperatorPreset() async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            showToast(style: .error, message: "后端尚未连接，请稍后重试")
            return false
        }
        isCreatingMacOperator = true
        sheetErrorMessage = nil
        defer { isCreatingMacOperator = false }
        do {
            let created = try await api.createMacOperatorPreset()
            await refreshAgents()
            await applySelection(.agent(created.id))
            errorMessage = nil
            showToast(style: .success, message: "已就绪「\(created.name)」")
            return true
        } catch {
            sheetErrorMessage = "创建 Mac 操作助手失败: \(error.localizedDescription)"
            showToast(style: .error, message: "创建 Mac 操作助手失败: \(error.localizedDescription)")
            return false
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
        sheetErrorMessage = nil
        showHarnessInspector = true
        Task { await refreshHarnessInspector() }
    }

    func refreshHarnessInspector() async {
        guard let api else { return }
        do {
            harnessStatus = try await api.fetchHarnessStatus()
            toolExecutions = try await api.listToolExecutions(conversationID: nil, limit: 80)
        } catch {
            sheetErrorMessage = "刷新本机控制状态失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Long-Term Memory Management

    func openMemoryManager() {
        sheetErrorMessage = nil
        showMemoryManager = true
        Task { await refreshMemories() }
    }

    func refreshMemories() async {
        guard let api else { return }
        isLoadingMemories = true
        defer { isLoadingMemories = false }
        do {
            let scope = memoryFilterScope.isEmpty ? nil : memoryFilterScope
            let agentFilter = (memoryFilterScope == "agent") ? selectedAgentID : nil
            memories = try await api.listMemories(scope: scope, agentID: agentFilter, query: memorySearchQuery)
        } catch {
            sheetErrorMessage = "加载长期记忆失败: \(error.localizedDescription)"
        }
    }

    @discardableResult
    func addMemory(scope: String, category: String, content: String, importance: Double) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingMemory = true
        sheetErrorMessage = nil
        defer { isSavingMemory = false }
        let agentID = (scope == "agent") ? selectedAgentID : nil
        do {
            _ = try await api.createMemory(scope: scope, agentID: agentID, category: category, content: content, importance: importance)
            await refreshMemories()
            showToast(style: .success, message: "已添加长期记忆")
            return true
        } catch {
            sheetErrorMessage = "新增记忆失败: \(error.localizedDescription)"
            return false
        }
    }

    func deleteMemory(_ mem: MemoryModel) async {
        guard let api else { return }
        sheetErrorMessage = nil
        do {
            try await api.deleteMemory(id: mem.id)
            await refreshMemories()
            showToast(
                style: .info,
                message: "已删除一条长期记忆",
                undoTitle: "撤销",
                durationSeconds: 5.0
            ) { [weak self] in
                guard let self, let api = self.api else { return }
                if let _ = try? await api.createMemory(
                    scope: mem.scope,
                    agentID: mem.agentID,
                    category: mem.category,
                    content: mem.content,
                    importance: mem.importance
                ) {
                    await self.refreshMemories()
                    self.showToast(style: .success, message: "已恢复该条长期记忆")
                }
            }
        } catch {
            sheetErrorMessage = "删除记忆失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Settings

    var currentContextMetrics: ConversationContextMetrics {
        let lastVersion = messages.last?.contentVersion ?? 0
        let sig = "\(currentConversation?.id ?? "")|\(messages.count)|\(lastVersion)|\(currentConversation?.summaryUptoMsgID ?? "")|\(currentConversation?.rollingSummary?.count ?? 0)|\(contextSummaryThreshold)|\(contextCharThreshold)|\(contextKeepRecentWindow)"
        let base: ConversationContextMetrics
        if sig == cachedMetricsSignature, let cached = cachedBaseMetrics {
            base = cached
        } else {
            let computed = ConversationContextMetrics.compute(
                messages: messages,
                conversation: currentConversation,
                draftText: "",
                summaryThreshold: contextSummaryThreshold,
                charThreshold: contextCharThreshold,
                keepRecentWindow: contextKeepRecentWindow
            )
            cachedMetricsSignature = sig
            cachedBaseMetrics = computed
            base = computed
        }

        let trimmedDraft = draftText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedDraft.isEmpty else { return base }

        var dCJK = 0
        var dOther = 0
        for scalar in trimmedDraft.unicodeScalars {
            let v = scalar.value
            if (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3000...0x303F).contains(v) || (0xFF00...0xFFEF).contains(v) {
                dCJK += 1
            } else {
                dOther += 1
            }
        }
        let draftTokens = Int((Double(dCJK) * 0.65 + Double(dOther) * 0.25).rounded())
        return ConversationContextMetrics(
            totalMessageCount: base.totalMessageCount,
            uncompressedMessageCount: base.uncompressedMessageCount,
            compressedMessageCount: base.compressedMessageCount,
            activeCharCount: base.activeCharCount,
            summaryCharCount: base.summaryCharCount,
            draftCharCount: trimmedDraft.count,
            estimatedTokens: base.estimatedTokens + draftTokens,
            summaryThreshold: base.summaryThreshold,
            charThreshold: base.charThreshold,
            keepRecentWindow: base.keepRecentWindow,
            hasRollingSummary: base.hasRollingSummary
        )
    }

    func compactCurrentConversation() async {
        guard let api, let conv = currentConversation, !isCompactingContext else { return }
        isCompactingContext = true
        defer { isCompactingContext = false }
        do {
            let res = try await api.compactConversation(id: conv.id)
            if res.compressed {
                let updatedConv = conv.updatingSummary(
                    rollingSummary: res.rollingSummary,
                    summaryUptoMsgID: res.summaryUptoMsgID
                )
                currentConversation = updatedConv
                allConversationsByID[updatedConv.id] = updatedConv
                conversationCache.updateConversationMetadata(updatedConv)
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
            allConversationsByID[updated.id] = updated
            conversationCache.updateConversationMetadata(updated)
            contextCompressedNotice = "已清空当前会话的早期摘要，上下文统计已重置"
            await refreshGroups()
        } catch {
            errorMessage = "清空早期摘要失败: \(error.localizedDescription)"
        }
    }

    @discardableResult
    func saveContextPolicy(summaryThreshold: Int, charThreshold: Int, keepRecentWindow: Int) async -> Bool {
        let clampedMsg = max(4, min(200, summaryThreshold))
        let clampedChar = max(2000, min(250000, charThreshold))
        let clampedKeep = max(2, min(keepRecentWindow, clampedMsg - 1))
        contextSummaryThreshold = clampedMsg
        contextCharThreshold = clampedChar
        contextKeepRecentWindow = clampedKeep
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        sheetErrorMessage = nil
        do {
            try await api.updateContextPolicy(
                summaryThreshold: clampedMsg,
                charThreshold: clampedChar,
                keepRecentWindow: clampedKeep
            )
            showToast(style: .success, message: "上下文窗口策略已更新")
            return true
        } catch {
            errorMessage = "保存上下文窗口设置失败: \(error.localizedDescription)"
            sheetErrorMessage = "保存上下文窗口设置失败: \(error.localizedDescription)"
            return false
        }
    }

    func openSettings() {
        sheetErrorMessage = nil
        showSettings = true
    }

    func switchToMockProvider() async {
        llmProvider = "mock"
        llmBaseURL = ""
        llmModel = ""
        llmAPIKeyInput = ""
        _ = await saveSettings(closeSheet: false)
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
            hasLoadedSettings = true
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
            sheetErrorMessage = "读取设置失败: \(error.localizedDescription)"
        }
    }

    @discardableResult
    func saveSettings(closeSheet: Bool = true) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingSettings = true
        sheetErrorMessage = nil
        defer { isSavingSettings = false }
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
            hasLoadedSettings = true
            if closeSheet {
                showSettings = false
            }
            showToast(style: .success, message: "全局模型设置已保存")
            return true
        } catch {
            sheetErrorMessage = "保存设置失败: \(error.localizedDescription)"
            return false
        }
    }

    // MARK: - Message Search (Global & In-Conversation)

    func openGlobalSearch() {
        sheetErrorMessage = nil
        showGlobalSearch = true
        if !globalSearchQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            scheduleGlobalSearch(globalSearchQuery, immediate: true)
        }
    }

    func closeGlobalSearch() {
        showGlobalSearch = false
        globalSearchTask?.cancel()
    }

    func scheduleGlobalSearch(_ query: String, immediate: Bool = false) {
        globalSearchQuery = query
        globalSearchTask?.cancel()
        sheetErrorMessage = nil
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            globalSearchResults = []
            globalSearchTotal = 0
            isGlobalSearching = false
            return
        }
        isGlobalSearching = true
        globalSearchTask = Task { [weak self] in
            if !immediate {
                try? await Task.sleep(for: .milliseconds(240))
            }
            guard !Task.isCancelled, let self, let api = self.api else { return }
            do {
                let resp = try await api.searchMessages(query: trimmed, conversationID: nil, limit: 60, offset: 0)
                guard !Task.isCancelled else { return }
                self.globalSearchResults = resp.items
                self.globalSearchTotal = resp.total
                self.isGlobalSearching = false
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled else { return }
                self.isGlobalSearching = false
                self.sheetErrorMessage = "搜索历史消息失败: \(error.localizedDescription)"
            }
        }
    }

    func openInChatSearch() {
        guard currentConversation != nil else { return }
        showInChatSearch = true
        if !inChatSearchQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            scheduleInChatSearch(inChatSearchQuery, immediate: true)
        }
    }

    func closeInChatSearch(clearHighlight: Bool = true) {
        showInChatSearch = false
        inChatSearchTask?.cancel()
        inChatSearchHits = []
        inChatSearchTotal = 0
        currentInChatMatchIndex = 0
        isInChatSearching = false
        if clearHighlight {
            inChatSearchQuery = ""
            activeHighlightQuery = ""
        }
    }

    func scheduleInChatSearch(_ query: String, immediate: Bool = false) {
        inChatSearchQuery = query
        inChatSearchTask?.cancel()
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let convID = currentConversation?.id else {
            inChatSearchHits = []
            inChatSearchTotal = 0
            currentInChatMatchIndex = 0
            isInChatSearching = false
            activeHighlightQuery = ""
            return
        }
        activeHighlightQuery = trimmed
        isInChatSearching = true
        inChatSearchTask = Task { [weak self] in
            if !immediate {
                try? await Task.sleep(for: .milliseconds(220))
            }
            guard !Task.isCancelled, let self, let api = self.api else { return }
            do {
                let resp = try await api.searchMessages(query: trimmed, conversationID: convID, limit: 200, offset: 0)
                guard !Task.isCancelled, self.currentConversation?.id == convID else { return }
                // Present matches chronologically (oldest -> newest) so Next moves down and Previous moves up,
                // starting at the latest match.
                let ordered = Array(resp.items.reversed())
                self.inChatSearchHits = ordered
                self.inChatSearchTotal = resp.total
                self.isInChatSearching = false
                if !ordered.isEmpty {
                    self.currentInChatMatchIndex = ordered.count - 1
                    await self.locateMessageInCurrentConversation(ordered[self.currentInChatMatchIndex].messageID, query: trimmed)
                } else {
                    self.currentInChatMatchIndex = 0
                }
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled else { return }
                self.isInChatSearching = false
            }
        }
    }

    func navigateInChatMatch(delta: Int) {
        guard !inChatSearchHits.isEmpty else { return }
        let count = inChatSearchHits.count
        let nextIndex = (currentInChatMatchIndex + delta % count + count) % count
        currentInChatMatchIndex = nextIndex
        let hit = inChatSearchHits[nextIndex]
        Task {
            await locateMessageInCurrentConversation(hit.messageID, query: inChatSearchQuery)
        }
    }

    func jumpToSearchHit(_ hit: MessageSearchHitModel, query: String) {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        showGlobalSearch = false
        Task {
            if currentConversation?.id == hit.conversationID {
                await locateMessageInCurrentConversation(hit.messageID, query: trimmed)
                return
            }
            if allConversationsByID[hit.conversationID] == nil {
                await refreshGroups()
            }
            let targetSelection = resolveSidebarSelection(forConversationID: hit.conversationID, type: hit.conversationType)
            if let targetSelection {
                selectionLoadTask?.cancel()
                selectionLoadTask = Task {
                    await self.applySelection(targetSelection, targetMessageID: hit.messageID, highlightQuery: trimmed)
                }
            } else if let api {
                // Fallback: load conversation directly even if not in sidebar list
                do {
                    let all = try await api.listConversations()
                    allConversationsByID = Dictionary(uniqueKeysWithValues: all.map { ($0.id, $0) })
                    if let conv = allConversationsByID[hit.conversationID] {
                        currentConversation = conv
                        let latestPage = try await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, latest: true)
                        var activePage = latestPage
                        var savedTail: [MessageModel]? = nil
                        if !latestPage.items.contains(where: { $0.id == hit.messageID }),
                           let aroundPage = try? await api.listMessagesPage(conversationID: conv.id, limit: initialPageSize, aroundMessageID: hit.messageID),
                           !aroundPage.items.isEmpty {
                            savedTail = latestPage.items
                            activePage = aroundPage
                        }
                        cancelAllDecodeTasks()
                        messages = activePage.items
                        hasMoreOlderMessages = activePage.hasMoreBefore
                        hasMoreNewerMessages = activePage.hasMoreAfter
                        totalConversationMessages = max(activePage.total, activePage.items.count)
                        collapsedMessageIDs.remove(hit.messageID)
                        bypassAutoCompressMessageIDs.insert(hit.messageID)
                        pendingRestoreScrollSnapshot = nil
                        pendingScrollToMessageID = hit.messageID
                        scrollToMessageNonce &+= 1
                        if !trimmed.isEmpty {
                            activeHighlightQuery = trimmed
                        }
                        conversationLoadToken &+= 1
                        flashHighlight(messageID: hit.messageID)

                        let entry = ConversationCacheEntry(
                            conversation: conv,
                            messages: activePage.items,
                            latestTailMessages: activePage.hasMoreAfter ? savedTail : nil,
                            totalMessageCount: totalConversationMessages,
                            hasMoreBefore: activePage.hasMoreBefore,
                            hasMoreAfter: activePage.hasMoreAfter,
                            sessionAutoApprove: sessionAutoApprove,
                            scrollSnapshot: ConversationScrollSnapshot(wasAtBottom: false),
                            lastSyncedAt: Date(),
                            lastAccessedAt: Date(),
                            needsRevalidation: false
                        )
                        conversationCache.upsert(entry, protecting: conv.id, persistToDisk: true)
                    }
                } catch {
                    errorMessage = "定位历史消息失败: \(error.localizedDescription)"
                }
            }
        }
    }

    func locateMessageInCurrentConversation(_ messageID: String, query: String?) async {
        guard let conv = currentConversation, let api else { return }
        let convID = conv.id
        if !messages.contains(where: { $0.id == messageID }) {
            let existingTail: [MessageModel]? = hasMoreNewerMessages
                ? conversationCache.memoryEntry(for: convID)?.latestTailMessages
                : messages
            if let aroundPage = try? await api.listMessagesPage(conversationID: convID, limit: initialPageSize, aroundMessageID: messageID),
               !aroundPage.items.isEmpty {
                messages = aroundPage.items
                hasMoreOlderMessages = aroundPage.hasMoreBefore
                hasMoreNewerMessages = aroundPage.hasMoreAfter
                totalConversationMessages = max(aroundPage.total, aroundPage.items.count)
                let entry = ConversationCacheEntry(
                    conversation: conv,
                    messages: aroundPage.items,
                    latestTailMessages: aroundPage.hasMoreAfter ? existingTail : nil,
                    totalMessageCount: totalConversationMessages,
                    hasMoreBefore: aroundPage.hasMoreBefore,
                    hasMoreAfter: aroundPage.hasMoreAfter,
                    sessionAutoApprove: sessionAutoApprove,
                    scrollSnapshot: ConversationScrollSnapshot(wasAtBottom: false),
                    lastSyncedAt: Date(),
                    lastAccessedAt: Date(),
                    needsRevalidation: false
                )
                conversationCache.upsert(entry, protecting: convID, persistToDisk: false)
            }
        }
        collapsedMessageIDs.remove(messageID)
        bypassAutoCompressMessageIDs.insert(messageID)
        finishDecoding(messageID: messageID)
        if let q = query, !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            activeHighlightQuery = q.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        pendingRestoreScrollSnapshot = nil
        pendingScrollToMessageID = messageID
        scrollToMessageNonce &+= 1
        flashHighlight(messageID: messageID)
    }

    func flashHighlight(messageID: String) {
        highlightClearTask?.cancel()
        highlightedMessageID = messageID
        highlightClearTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(1800))
            guard !Task.isCancelled else { return }
            if self?.highlightedMessageID == messageID {
                self?.highlightedMessageID = nil
            }
        }
    }

    private func resolveSidebarSelection(forConversationID convID: String, type: String) -> SidebarSelection? {
        if type == "group" {
            return .group(convID)
        }
        if branchedConversations.contains(where: { $0.id == convID }) {
            return .branch(convID)
        }
        if let conv = allConversationsByID[convID], let firstAgentID = conv.memberAgentIDs.first {
            return .agent(firstAgentID)
        }
        return nil
    }

    // MARK: - Real-Time Token Usage Statistics

    func openTokenUsageDashboard() {
        sheetErrorMessage = nil
        showTokenUsageSheet = true
        Task {
            await refreshTokenUsageOverview(days: tokenUsageDays)
            await refreshRecentTokenRecords()
        }
    }

    func refreshTokenUsageOverview(days: Int? = nil) async {
        guard let api else { return }
        let targetDays = days ?? tokenUsageDays
        tokenUsageDays = targetDays
        isLoadingTokenUsage = true
        defer { isLoadingTokenUsage = false }
        do {
            let overview = try await api.fetchTokenUsageOverview(days: targetDays)
            tokenUsageOverview = overview
            var map: [String: ConversationTokenStatsModel] = [:]
            for item in overview.conversations {
                map[item.conversationID] = item
            }
            conversationUsageByID = map
        } catch {
            // Keep UI quiet on background refresh; show error only if dashboard sheet is open.
            if showTokenUsageSheet {
                sheetErrorMessage = "加载 Token 用量统计失败: \(error.localizedDescription)"
            }
        }
    }

    func refreshRecentTokenRecords(conversationID: String? = nil, limit: Int = 80) async {
        guard let api else { return }
        do {
            recentTokenRecords = try await api.listTokenUsageRecords(conversationID: conversationID, limit: limit)
        } catch {
            if showTokenUsageSheet {
                sheetErrorMessage = "加载 Token 调用明细失败: \(error.localizedDescription)"
            }
        }
    }

    func conversationTitle(for conversationID: String) -> String {
        if let title = conversationUsageByID[conversationID]?.conversationTitle, !title.isEmpty {
            return title
        }
        if let conv = allConversationsByID[conversationID], !conv.title.isEmpty {
            return conv.title
        }
        return conversationID.isEmpty ? "系统后台任务" : conversationID
    }

    func jumpToConversation(conversationID: String, type: String) {
        showTokenUsageSheet = false
        Task {
            if allConversationsByID[conversationID] == nil {
                await refreshGroups()
            }
            if let target = resolveSidebarSelection(forConversationID: conversationID, type: type) {
                select(target)
            }
        }
    }

    func effectiveConversationUsage(for conversationID: String) -> EffectiveTokenUsage {
        let committed = conversationUsageByID[conversationID]
        var liveIn: Int64 = 0
        var liveOut: Int64 = 0
        var hasLive = false
        for call in liveTokenCallsByID.values where call.conversationID == conversationID {
            liveIn += call.inputTokens
            liveOut += call.outputTokens
            hasLive = true
        }
        let baseIn = committed?.inputTokens ?? 0
        let baseOut = committed?.outputTokens ?? 0
        let baseTotal = committed?.totalTokens ?? 0
        let totalIn = baseIn + liveIn
        let totalOut = baseOut + liveOut
        let total = max(baseTotal + liveIn + liveOut, totalIn + totalOut)
        return EffectiveTokenUsage(
            inputTokens: totalIn,
            outputTokens: totalOut,
            totalTokens: total,
            callCount: committed?.callCount ?? 0,
            estimatedCalls: committed?.estimatedCalls ?? 0,
            isLive: hasLive,
            liveInputDelta: liveIn,
            liveOutputDelta: liveOut
        )
    }

    var currentConversationTokenUsage: EffectiveTokenUsage {
        guard let convID = currentConversation?.id else {
            return EffectiveTokenUsage(inputTokens: 0, outputTokens: 0, totalTokens: 0, callCount: 0, estimatedCalls: 0, isLive: false, liveInputDelta: 0, liveOutputDelta: 0)
        }
        return effectiveConversationUsage(for: convID)
    }

    var effectiveTodayTokenUsage: EffectiveTokenUsage {
        let todayKey = Self.localTodayKey()
        let committed: DailyTokenStatsModel
        if tokenUsageOverview.today.date == todayKey {
            committed = tokenUsageOverview.today
        } else {
            committed = DailyTokenStatsModel(date: todayKey, inputTokens: 0, outputTokens: 0, totalTokens: 0, callCount: 0, estimatedCalls: 0)
        }
        var liveIn: Int64 = 0
        var liveOut: Int64 = 0
        var hasLive = false
        for call in liveTokenCallsByID.values {
            liveIn += call.inputTokens
            liveOut += call.outputTokens
            hasLive = true
        }
        let totalIn = committed.inputTokens + liveIn
        let totalOut = committed.outputTokens + liveOut
        let total = max(committed.totalTokens + liveIn + liveOut, totalIn + totalOut)
        return EffectiveTokenUsage(
            inputTokens: totalIn,
            outputTokens: totalOut,
            totalTokens: total,
            callCount: committed.callCount,
            estimatedCalls: committed.estimatedCalls,
            isLive: hasLive,
            liveInputDelta: liveIn,
            liveOutputDelta: liveOut
        )
    }

    var effectiveAllTimeTokenUsage: EffectiveTokenUsage {
        let committed = tokenUsageOverview.allTime
        var liveIn: Int64 = 0
        var liveOut: Int64 = 0
        var hasLive = false
        for call in liveTokenCallsByID.values {
            liveIn += call.inputTokens
            liveOut += call.outputTokens
            hasLive = true
        }
        let totalIn = committed.inputTokens + liveIn
        let totalOut = committed.outputTokens + liveOut
        let total = max(committed.totalTokens + liveIn + liveOut, totalIn + totalOut)
        return EffectiveTokenUsage(
            inputTokens: totalIn,
            outputTokens: totalOut,
            totalTokens: total,
            callCount: committed.callCount,
            estimatedCalls: committed.estimatedCalls,
            isLive: hasLive,
            liveInputDelta: liveIn,
            liveOutputDelta: liveOut
        )
    }

    private func handleLiveTokenUsageEvent(_ env: StreamEnvelope) {
        guard let data = env.data else { return }
        let callID = data.callID ?? env.messageID ?? UUID().uuidString
        guard !callID.isEmpty else { return }
        let inTok = max(0, data.liveInputTokens ?? 0)
        let outTok = max(0, data.liveOutputTokens ?? 0)
        let totTok = max(inTok + outTok, data.liveTotalTokens ?? 0)
        guard totTok > 0 else { return }
        pendingLiveTokenCalls[callID] = LiveTokenCallModel(
            callID: callID,
            conversationID: env.conversationID ?? "",
            messageID: env.messageID ?? "",
            inputTokens: inTok,
            outputTokens: outTok,
            totalTokens: totTok,
            estimated: data.estimated ?? true
        )
        scheduleDeltaFlush()
    }

    private func handleCommittedTokenUsageEvent(_ env: StreamEnvelope) {
        guard let data = env.data else { return }
        if let callID = data.callID, !callID.isEmpty {
            liveTokenCallsByID.removeValue(forKey: callID)
        } else if let msgID = env.messageID, !msgID.isEmpty {
            clearLiveTokenCalls(messageID: msgID)
        }

        if let convStats = data.conversationUsage, !convStats.conversationID.isEmpty {
            var enriched = convStats
            if enriched.conversationTitle.isEmpty, let existing = allConversationsByID[convStats.conversationID] {
                enriched.conversationTitle = existing.title
                enriched.conversationType = existing.type
            }
            conversationUsageByID[enriched.conversationID] = enriched

            var updatedList = tokenUsageOverview.conversations
            if let idx = updatedList.firstIndex(where: { $0.conversationID == enriched.conversationID }) {
                updatedList[idx] = enriched
            } else {
                updatedList.append(enriched)
            }
            updatedList.sort {
                if $0.totalTokens != $1.totalTokens {
                    return $0.totalTokens > $1.totalTokens
                }
                return ($0.lastUsedAt ?? "") > ($1.lastUsedAt ?? "")
            }
            tokenUsageOverview.conversations = updatedList
        }

        if let todayStats = data.todayUsage {
            tokenUsageOverview.today = todayStats
            var updatedDaily = tokenUsageOverview.daily
            if let idx = updatedDaily.firstIndex(where: { $0.date == todayStats.date }) {
                updatedDaily[idx] = todayStats
            } else {
                updatedDaily.insert(todayStats, at: 0)
                updatedDaily.sort { $0.date > $1.date }
            }
            tokenUsageOverview.daily = updatedDaily
        }

        if let allTime = data.allTimeUsage {
            tokenUsageOverview.allTime = allTime
        }

        // Prepend into live recent records list for immediate visibility in the Calls tab.
        let deltaTotal = data.deltaTotalTokens ?? ((data.deltaInputTokens ?? 0) + (data.deltaOutputTokens ?? 0))
        if deltaTotal > 0 {
            let recID = data.recordID ?? "tok_\(UUID().uuidString.prefix(8))"
            if !recentTokenRecords.contains(where: { $0.id == recID }) {
                let isoFormatter = ISO8601DateFormatter()
                let rec = TokenUsageRecordModel(
                    id: recID,
                    conversationID: env.conversationID ?? "",
                    messageID: env.messageID,
                    taskRunID: env.taskRunID,
                    agentID: env.agentID,
                    source: data.source ?? "chat",
                    provider: data.provider,
                    model: data.model,
                    inputTokens: data.deltaInputTokens ?? 0,
                    outputTokens: data.deltaOutputTokens ?? 0,
                    totalTokens: deltaTotal,
                    estimated: data.estimated ?? false,
                    dayKey: data.dayKey ?? Self.localTodayKey(),
                    createdAt: isoFormatter.string(from: Date())
                )
                recentTokenRecords.insert(rec, at: 0)
                if recentTokenRecords.count > 100 {
                    recentTokenRecords = Array(recentTokenRecords.prefix(100))
                }
            }
        }
    }

    private func clearLiveTokenCalls(messageID: String) {
        liveTokenCallsByID = liveTokenCallsByID.filter { $0.value.messageID != messageID }
    }

    private func clearLiveTokenCalls(conversationID: String) {
        liveTokenCallsByID = liveTokenCallsByID.filter { $0.value.conversationID != conversationID }
    }

    static func localTodayKey() -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = .current
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter.string(from: Date())
    }
}
