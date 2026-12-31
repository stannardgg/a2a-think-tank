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
    @Published var agents: [AgentModel] = [] {
        didSet {
            agentsByID = Dictionary(agents.map { ($0.id, $0) }, uniquingKeysWith: { _, latest in latest })
        }
    }
    private var agentsByID: [String: AgentModel] = [:]
    @Published var groupConversations: [ConversationModel] = []
    @Published var branchedConversations: [ConversationModel] = []
    @Published var selection: SidebarSelection?
    @Published var currentConversation: ConversationModel?
    @Published var messages: [MessageModel] = []
    /// Monotonic revision bumped on any visible change to `messages` (any message, not just the last).
    /// Used by auto-scroll and context-metrics caches so parallel group streams stay correct.
    @Published private(set) var messagesRevision: Int = 0
    @Published var isLoadingConversation: Bool = false
    @Published var showConversationSkeleton: Bool = false
    @Published var isRevalidatingConversation: Bool = false
    @Published var isLocatingHistoryMessage: Bool = false
    @Published var conversationLoadToken: Int = 0
    @Published var hasMoreOlderMessages: Bool = false
    @Published var hasMoreNewerMessages: Bool = false
    @Published var isLoadingOlderMessages: Bool = false
    @Published var isLoadingNewerMessages: Bool = false
    @Published var olderHistoryError: String?
    @Published var newerHistoryError: String?
    @Published var lastLoadedOlderCount: Int?
    @Published var totalConversationMessages: Int = 0
    @Published var historyPrependNonce: Int = 0
    var pendingRestoreScrollSnapshot: ConversationScrollSnapshot?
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

    // Context window policy & compaction state (300K token baseline)
    @Published var contextMaxTokens: Int = 300_000
    @Published var contextSummaryThreshold: Int = 160
    @Published var contextCharThreshold: Int = 500_000
    @Published var contextKeepRecentWindow: Int = 40
    @Published var agentWaitTimeoutSec: Int = 7200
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

    // Conclusion card workspace & process replay state
    @Published var conclusionCardsByConvID: [String: [ConclusionCardModel]] = [:]
    @Published var activeConclusionCard: ConclusionCardModel?
    @Published var showConclusionCardPanel: Bool = false
    @Published var showReplaySheet: Bool = false
    @Published var replayTimeline: ReplayTimelineModel?
    @Published var replayCardFilterID: String?
    @Published var isLoadingConclusionCards: Bool = false
    @Published var isGeneratingConclusionCard: Bool = false
    @Published var isUpdatingConclusionCard: Bool = false
    @Published var isExportingConclusionCard: Bool = false
    @Published var isPromotingConclusionCard: Bool = false
    @Published var isLoadingReplay: Bool = false
    @Published var roundDoneBannerByConvID: [String: Bool] = [:]
    @Published var locatedToolExecutionID: String?
    @Published var harnessInspectorInitialTab: Int?

    // Remote agent catalog marketplace state
    @Published var showAgentCatalog: Bool = false
    @Published var showCatalogSourcesSheet: Bool = false
    @Published var catalogInstallEntry: CatalogEntryModel?
    @Published var catalogSources: [CatalogSourceModel] = []
    @Published var catalogEntries: [CatalogEntryModel] = []
    @Published var catalogFilter: CatalogFilter = CatalogFilter()
    @Published var catalogSearchQuery: String = "" {
        didSet {
            guard oldValue != catalogSearchQuery else { return }
            syncCatalogFilterFromControls()
            scheduleCatalogSearchDebounce()
        }
    }
    @Published var catalogCategory: String = CatalogFilter.allValue {
        didSet { syncCatalogFilterFromControls() }
    }
    @Published var catalogTrustFilter: String = CatalogFilter.allValue {
        didSet { syncCatalogFilterFromControls() }
    }
    @Published var catalogHealthFilter: String = CatalogFilter.allValue {
        didSet { syncCatalogFilterFromControls() }
    }
    @Published var catalogSourceFilter: String = CatalogFilter.allValue {
        didSet { syncCatalogFilterFromControls() }
    }
    @Published var isLoadingCatalogEntries: Bool = false
    @Published var isLoadingCatalogSources: Bool = false
    @Published var isSyncingCatalogSourceID: String? = nil
    @Published var probingCatalogEntryIDs: Set<String> = []
    @Published var refreshingCatalogAgentIDs: Set<String> = []
    @Published var installingCatalogEntryIDs: Set<String> = []
    @Published var isQuickConnectingCatalog: Bool = false
    @Published var catalogErrorMessage: String? = nil
    @Published var catalogProbeResults: [String: CatalogProbeResult] = [:]
    @Published var catalogLastSyncMessage: String? = nil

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
    @Published var showScheduledAgentsSheet: Bool = false
    @Published var showTokenUsageSheet: Bool = false
    @Published var showBackgroundPicker: Bool = false
    @Published var isClearingContext: Bool = false
    @Published var inspectingCardAgent: AgentModel?
    @Published var profileAgent: AgentModel?

    // Chat background customization & system task notifications
    let backgroundStore = ChatBackgroundStore()
    let notificationService = TaskNotificationService()

    // Real-time per-agent task processing times & global progress monitor
    @Published var taskTimingsByConversationID: [String: [AgentTaskTimingRecord]] = [:]
    @Published var latestCompletionFlash: TaskCompletionSummary?
    var onGlobalTaskProgressDidChange: (@MainActor () -> Void)?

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
    @Published var isCheckingQAScope: Bool = false
    @Published var abortingQARunIDs: Set<String> = []
    @Published var scopeCheckResult: ScopeCheckResponse?

    // Harness state
    @Published var harnessStatus: HarnessStatusResponse?
    @Published var toolExecutions: [ToolExecutionModel] = []
    @Published var isLoadingHarnessInspector: Bool = false
    @Published var sessionAutoApprove: Bool = false
    @Published var resolvingApprovalIDs: Set<String> = []

    // Global Skills state
    @Published var globalSkills: [GlobalSkillModel] = []
    @Published var globalSkillsDir: String = ""
    @Published var defaultGlobalSkillsDir: String = ""
    @Published var antigravitySkillsDir: String = ""
    @Published var antigravitySkillsAvailable: Bool = false
    @Published var isLoadingGlobalSkills: Bool = false
    @Published var isSyncingGlobalSkills: Bool = false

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

    // Storage GC & client cache state
    @Published var storageGCStatus: StorageGCStatusModel?
    @Published var storageGCPolicy: StorageGCPolicyModel = .defaultPolicy
    @Published var localClientCacheStats: LocalClientCacheStats?
    @Published var isLoadingStorageGC: Bool = false
    @Published var isSavingStorageGCPolicy: Bool = false
    @Published var isRunningStorageGC: Bool = false
    @Published var lastStorageGCMessage: String?
    @Published var lastStorageGCIsError: Bool = false

    // Scheduled agents (定时 Agent) state
    @Published var scheduledAgentTasks: [ScheduledAgentTaskModel] = []
    @Published var scheduledAgentRuns: [ScheduledAgentRunModel] = []
    @Published var runningScheduledTaskIDs: Set<String> = []
    @Published var isLoadingScheduledAgents: Bool = false
    @Published var isSavingScheduledTask: Bool = false

    private var api: APIClient?
    private let conversationCache = ConversationCacheStore()
    private let initialPageSize: Int = 50
    private let historyPageSize: Int = 50
    private var selectionLoadTask: Task<Void, Never>?
    private var revalidateTask: Task<Void, Never>?
    private var revalidationIndicatorTask: Task<Void, Never>?
    private var skeletonDelayTask: Task<Void, Never>?
    private var olderLoadedBannerTask: Task<Void, Never>?
    private var loadOlderTask: Task<Void, Never>?
    private var loadNewerTask: Task<Void, Never>?
    private var prefetchTask: Task<Void, Never>?
    private var globalSearchTask: Task<Void, Never>?
    private var inChatSearchTask: Task<Void, Never>?
    private var highlightClearTask: Task<Void, Never>?
    private var toastDismissTask: Task<Void, Never>?
    private var completionFlashClearTask: Task<Void, Never>?
    private var runsHydrationTask: Task<Void, Never>?
    private var decodeTasksByMessageID: [String: Task<Void, Never>] = [:]
    private var catalogAutoProbedEntryIDs: Set<String> = []
    private var catalogSearchDebounceTask: Task<Void, Never>?
    private var catalogLoadGeneration: Int = 0
    private var toastUndoHandler: (@MainActor () async -> Void)?
    private var allConversationsByID: [String: ConversationModel] = [:]
    private var directConversationIDByAgentID: [String: String] = [:]
    private var draftsByConversationID: [String: ConversationDraft] = [:]
    private var activeRoundIDByConversationID: [String: String] = [:]
    private var notifiedRoundIDs: Set<String> = []
    private var notifiedApprovalKeys: Set<String> = []
    private var notifiedApprovalOrder: [String] = []
    private var hasConfiguredNotificationHooks: Bool = false

    // Coalesced streaming delta & live token usage batching to keep UI scrolling 60-120fps during execution
    private struct PendingDeltaChunk {
        let conversationID: String
        let messageID: String
        let agentID: String?
        var text: String
    }
    private var pendingDeltasByKey: [String: PendingDeltaChunk] = [:]
    private var pendingLiveTokenCalls: [String: LiveTokenCallModel] = [:]
    private var pendingLiveTokenUpdatedAt: [String: Date] = [:]
    private let staleLiveTokenCallTTL: TimeInterval = 120
    private var bufferedDeltaCharsByMessageID: [String: Int] = [:]
    private var lastDeltaCharsPublishByMessageID: [String: Date] = [:]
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
        if awaitingApprovalConversationIDs.contains(convID) || conversationHasAwaitingApproval(convID) {
            return .awaitingApproval
        }
        if streamingConversationIDs.contains(convID) {
            return .streaming
        }
        return .idle
    }

    /// Derives pending-approval state from task timings so the sidebar badge cannot drift if a
    /// WebSocket approval event was missed.
    func conversationHasAwaitingApproval(_ convID: String) -> Bool {
        guard let records = taskTimingsByConversationID[convID] else { return false }
        return records.contains { $0.status == .awaitingApproval }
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
        return agentsByID[id]?.isOrchestrator ?? false
    }

    var selectedAgentID: String? {
        if case .agent(let id) = selection { return id }
        return nil
    }

    var selectedAgent: AgentModel? {
        guard let id = selectedAgentID else { return nil }
        return agentsByID[id]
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
        return ids.compactMap { agentsByID[$0] }
    }

    func moderatorAgentName(for conv: ConversationModel) -> String? {
        guard let modID = conv.moderatorAgentID, !modID.isEmpty else { return nil }
        return agentsByID[modID]?.name
    }

    func agentName(for id: String?) -> String {
        guard let id else { return "Agent" }
        return agentsByID[id]?.name ?? id
    }

    func agentAvatar(for id: String?) -> String {
        guard let id, let av = agentsByID[id]?.avatar, !av.isEmpty else {
            return "brain.head.profile"
        }
        return av
    }

    func bind(port: Int, authToken: String = "") {
        self.api = APIClient(port: port, authToken: authToken)
        if let api {
            AttachmentImageService.shared.configure(baseURL: api.baseURL, authToken: authToken)
            AttachmentFileService.shared.configure(baseURL: api.baseURL, authToken: authToken)
        }
        configureNotificationHooksIfNeeded()
        Task {
            await loadInitialData()
        }
    }

    func configureNotificationHooksIfNeeded() {
        guard !hasConfiguredNotificationHooks else { return }
        hasConfiguredNotificationHooks = true
        notificationService.prepareNotifications()
        notificationService.onOpenConversation = { [weak self] convID, convType in
            self?.jumpToConversation(conversationID: convID, type: convType)
        }
        notificationService.onCompletionVisualFallback = { [weak self] summary in
            guard let self else { return }
            let isOtherConv = self.currentConversation?.id != summary.conversationID
            let lacksSystemBanner = !self.notificationService.isRunningInAppBundle || self.notificationService.authorizationStatus == .denied
            guard isOtherConv || lacksSystemBanner else { return }
            self.showToast(
                style: summary.succeeded ? .success : .error,
                message: "\(summary.headlineTitle)（\(summary.subtitleText)）",
                undoTitle: isOtherConv ? "查看" : nil,
                durationSeconds: 5.0
            ) { [weak self] in
                self?.jumpToConversation(conversationID: summary.conversationID, type: summary.conversationType)
            }
        }
        notificationService.onApprovalVisualFallback = { [weak self] notice in
            guard let self else { return }
            let isOtherConv = self.currentConversation?.id != notice.conversationID
            let isShowingOverlaySheet = self.showSettings || self.showHarnessInspector || self.showQASuiteManager || self.showMemoryManager || self.showScheduledAgentsSheet || self.showTokenUsageSheet || self.showAgentCatalog
            guard isOtherConv || isShowingOverlaySheet else { return }
            let convLabel = notice.conversationTitle.isEmpty ? "对话任务" : notice.conversationTitle
            self.showToast(
                style: .warning,
                message: "等待操作确认 · \(notice.agentName)（\(convLabel)）请求执行「\(notice.toolDisplayName)」",
                undoTitle: isOtherConv ? "前往确认" : nil,
                durationSeconds: 6.0
            ) { [weak self] in
                self?.jumpToConversation(conversationID: notice.conversationID, type: notice.conversationType)
            }
        }
    }

    func loadInitialData() async {
        await refreshAgents()
        await refreshGroups()
        await loadSettings()
        await refreshGlobalSkills()
        await refreshTokenUsageOverview()
        await refreshScheduledAgents()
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
        // Every conversation that was actively running while the socket was down must be re-synced.
        var targets = streamingConversationIDs
        targets.formUnion(awaitingApprovalConversationIDs)
        // Task timings survive missed WebSocket events; include any conversation still marked active there.
        for (convID, records) in taskTimingsByConversationID {
            if records.contains(where: { $0.status == .pending || $0.status == .running || $0.status == .awaitingApproval }) {
                targets.insert(convID)
            }
        }
        if let currentID = currentConversation?.id {
            targets.remove(currentID)
        }
        for convID in targets {
            resyncBackgroundConversationTail(convID)
        }
    }

    /// Handles a per-conversation resync signal (sequence gap or server `resync_required`).
    func handleWebSocketResync(conversationID: String) {
        if let conv = currentConversation, conv.id == conversationID {
            conversationCache.markNeedsRevalidation(conversationID: conversationID)
            scheduleSilentRevalidation(for: conv)
            if showConclusionCardPanel {
                Task { await loadConclusionCards(conversationID: conversationID) }
            }
            return
        }
        conversationCache.markNeedsRevalidation(conversationID: conversationID)
        resyncBackgroundConversationTail(conversationID)
    }

    /// Re-fetches the latest message window for a non-active conversation and merges it into its cache entry.
    private func resyncBackgroundConversationTail(_ convID: String) {
        guard let api, conversationCache.memoryEntry(for: convID) != nil else { return }
        let pageSize = initialPageSize
        Task { [weak self] in
            guard let self else { return }
            do {
                let page = try await api.listMessagesPage(conversationID: convID, limit: pageSize, latest: true)
                // Skip if the user switched to this conversation meanwhile; the active path handles it.
                guard !Task.isCancelled, self.currentConversation?.id != convID,
                      var entry = self.conversationCache.memoryEntry(for: convID) else { return }
                let previousMessages = entry.isDetachedHistoryWindow ? (entry.latestTailMessages ?? []) : entry.messages
                let mergedMessages = ConversationCacheStore.mergeTailSync(
                    existing: previousMessages,
                    fetchedTail: page.items
                )
                if entry.isDetachedHistoryWindow {
                    entry.latestTailMessages = mergedMessages
                } else {
                    entry.messages = mergedMessages
                }
                entry.totalMessageCount = max(page.total, entry.totalMessageCount)
                entry.lastSyncedAt = Date()
                entry.needsRevalidation = false
                self.conversationCache.upsert(entry, protecting: self.currentConversation?.id, persistToDisk: true)
                self.notifyNewlyDiscoveredApprovals(
                    conversationID: convID,
                    previousMessages: previousMessages,
                    mergedMessages: mergedMessages
                )
            } catch {
                // Silent failure: the entry stays marked for revalidation on the next load.
            }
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
        skeletonDelayTask?.cancel()
        olderLoadedBannerTask?.cancel()
        isLoadingConversation = false
        showConversationSkeleton = false
        isLocatingHistoryMessage = false
        isLoadingOlderMessages = false
        isLoadingNewerMessages = false
        olderHistoryError = nil
        newerHistoryError = nil
        lastLoadedOlderCount = nil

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
        scheduleTaskRunsHydration(for: cached.conversation.id)
    }

    private func scheduleSilentRevalidation(for conv: ConversationModel) {
        revalidateTask?.cancel()
        revalidationIndicatorTask?.cancel()
        isRevalidatingConversation = false
        guard let api else { return }
        let targetConvID = conv.id
        revalidationIndicatorTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let self, self.currentConversation?.id == targetConvID else { return }
            self.isRevalidatingConversation = true
        }
        revalidateTask = Task { [weak self] in
            defer {
                if let self {
                    self.revalidationIndicatorTask?.cancel()
                    self.revalidationIndicatorTask = nil
                    if self.currentConversation?.id == targetConvID {
                        self.isRevalidatingConversation = false
                    }
                }
            }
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
                        let previousTail = cached.latestTailMessages ?? []
                        let mergedTail = ConversationCacheStore.mergeTailSync(
                            existing: previousTail,
                            fetchedTail: page.items
                        )
                        cached.latestTailMessages = mergedTail
                        cached.totalMessageCount = max(page.total, cached.totalMessageCount)
                        cached.lastSyncedAt = Date()
                        cached.needsRevalidation = false
                        self.conversationCache.upsert(cached, protecting: targetConvID, persistToDisk: true)
                        if !previousTail.isEmpty || self.streamingConversationIDs.contains(targetConvID) {
                            self.notifyNewlyDiscoveredApprovals(
                                conversationID: targetConvID,
                                previousMessages: previousTail,
                                mergedMessages: mergedTail
                            )
                        }
                    }
                    self.totalConversationMessages = max(page.total, self.totalConversationMessages)
                    return
                }

                let previousMessages = self.messages
                let merged = ConversationCacheStore.mergeTailSync(existing: previousMessages, fetchedTail: page.items)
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
                if !previousMessages.isEmpty || self.streamingConversationIDs.contains(targetConvID) {
                    self.notifyNewlyDiscoveredApprovals(
                        conversationID: targetConvID,
                        previousMessages: previousMessages,
                        mergedMessages: merged
                    )
                }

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
        revalidationIndicatorTask?.cancel()
        skeletonDelayTask?.cancel()
        olderLoadedBannerTask?.cancel()
        loadOlderTask?.cancel()
        loadNewerTask?.cancel()
        isRevalidatingConversation = false
        showConversationSkeleton = false
        isLocatingHistoryMessage = false
        isLoadingOlderMessages = false
        isLoadingNewerMessages = false
        olderHistoryError = nil
        newerHistoryError = nil
        lastLoadedOlderCount = nil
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
        if targetMessageID != nil && currentConversation != nil {
            isLocatingHistoryMessage = true
        }
        skeletonDelayTask?.cancel()
        skeletonDelayTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, let self, self.isLoadingConversation, self.messages.isEmpty else { return }
            self.showConversationSkeleton = true
        }
        defer {
            skeletonDelayTask?.cancel()
            skeletonDelayTask = nil
            showConversationSkeleton = false
            isLoadingConversation = false
            isLocatingHistoryMessage = false
        }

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

            if currentConversation?.id != conv.id {
                cancelAllDecodeTasks()
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                olderHistoryError = nil
                newerHistoryError = nil
                lastLoadedOlderCount = nil
                olderLoadedBannerTask?.cancel()
                totalConversationMessages = 0
                bypassAutoCompressMessageIDs.removeAll()
                pendingRestoreScrollSnapshot = nil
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
            scheduleTaskRunsHydration(for: conv.id)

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
                olderHistoryError = nil
                newerHistoryError = nil
                lastLoadedOlderCount = nil
                olderLoadedBannerTask?.cancel()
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
        olderHistoryError = nil
        olderLoadedBannerTask?.cancel()
        olderLoadedBannerTask = nil
        lastLoadedOlderCount = nil
        isLoadingOlderMessages = true
        loadOlderTask?.cancel()
        let startedAt = ContinuousClock.now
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
                let elapsed = startedAt.duration(to: ContinuousClock.now)
                if elapsed < .milliseconds(260) {
                    try? await Task.sleep(for: .milliseconds(260) - elapsed)
                }
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                let existingIDs = Set(self.messages.map(\.id))
                let freshOlder = page.items.filter { !existingIDs.contains($0.id) }
                if !freshOlder.isEmpty {
                    self.messages.insert(contentsOf: freshOlder, at: 0)
                    self.historyPrependNonce &+= 1
                    self.lastLoadedOlderCount = freshOlder.count
                    self.olderLoadedBannerTask?.cancel()
                    self.olderLoadedBannerTask = Task { [weak self] in
                        try? await Task.sleep(for: .milliseconds(1100))
                        guard !Task.isCancelled, let self, self.currentConversation?.id == targetConvID else { return }
                        self.lastLoadedOlderCount = nil
                    }
                }
                self.hasMoreOlderMessages = page.hasMoreBefore && !freshOlder.isEmpty
                self.totalConversationMessages = max(page.total, self.messages.count)
                self.persistCurrentConversationToCache(persistToDisk: false)
            } catch is CancellationError {
                return
            } catch {
                let elapsed = startedAt.duration(to: ContinuousClock.now)
                if elapsed < .milliseconds(200) {
                    try? await Task.sleep(for: .milliseconds(200) - elapsed)
                }
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                self.olderHistoryError = error.localizedDescription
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
        newerHistoryError = nil
        isLoadingNewerMessages = true
        loadNewerTask?.cancel()
        let startedAt = ContinuousClock.now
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
                let elapsed = startedAt.duration(to: ContinuousClock.now)
                if elapsed < .milliseconds(260) {
                    try? await Task.sleep(for: .milliseconds(260) - elapsed)
                }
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
                let elapsed = startedAt.duration(to: ContinuousClock.now)
                if elapsed < .milliseconds(200) {
                    try? await Task.sleep(for: .milliseconds(200) - elapsed)
                }
                guard !Task.isCancelled, self.currentConversation?.id == targetConvID else { return }
                self.newerHistoryError = error.localizedDescription
            }
        }
    }

    func jumpToLatestMessages() async {
        guard let conv = currentConversation else { return }
        flushPendingDeltas(onlyForConversationID: conv.id)
        guard hasMoreNewerMessages else { return }
        olderHistoryError = nil
        newerHistoryError = nil
        lastLoadedOlderCount = nil
        olderLoadedBannerTask?.cancel()
        olderLoadedBannerTask = nil

        if let cached = conversationCache.memoryEntry(for: conv.id),
           let tail = cached.latestTailMessages, !tail.isEmpty {
            messages = tail
            hasMoreNewerMessages = false
            hasMoreOlderMessages = cached.totalMessageCount > tail.count
            totalConversationMessages = max(cached.totalMessageCount, tail.count)
            pendingRestoreScrollSnapshot = ConversationScrollSnapshot(wasAtBottom: true)
            conversationLoadToken &+= 1
            syncStreamingState()
            scheduleTaskRunsHydration(for: conv.id)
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
            scheduleTaskRunsHydration(for: conv.id)
            persistCurrentConversationToCache(persistToDisk: true)
        } catch {
            if currentConversation?.id == conv.id {
                errorMessage = "返回最新对话失败: \(error.localizedDescription)"
            }
        }
    }

    // MARK: - Remote Agent Catalog

    var filteredCatalogEntries: [CatalogEntryModel] {
        catalogFilter.filtered(catalogEntries)
    }

    var catalogCategories: [CatalogCategoryCount] {
        CatalogFilter.categories(from: catalogEntries)
    }

    var catalogHealthCounts: [String: Int] {
        CatalogFilter.healthCounts(from: catalogEntries)
    }

    var hasActiveCatalogFilter: Bool { !catalogFilter.isDefault }

    /// The current group conversation, when installing can attach the new Agent to it.
    var catalogTargetGroup: ConversationModel? {
        guard let conv = currentConversation, conv.isGroup else { return nil }
        return conv
    }

    private func syncCatalogFilterFromControls() {
        var next = catalogFilter
        next.query = catalogSearchQuery
        next.category = catalogCategory
        next.trustLevel = catalogTrustFilter
        next.health = catalogHealthFilter
        next.sourceID = catalogSourceFilter
        if next != catalogFilter {
            catalogFilter = next
        }
    }

    private func scheduleCatalogSearchDebounce() {
        catalogSearchDebounceTask?.cancel()
        guard showAgentCatalog else { return }
        catalogSearchDebounceTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(320))
            guard !Task.isCancelled, let self else { return }
            await self.loadCatalogEntries()
        }
    }

    func resetCatalogFilters() {
        catalogSearchQuery = ""
        catalogCategory = CatalogFilter.allValue
        catalogTrustFilter = CatalogFilter.allValue
        catalogHealthFilter = CatalogFilter.allValue
        catalogSourceFilter = CatalogFilter.allValue
    }

    func openAgentCatalog() {
        catalogErrorMessage = nil
        showAgentCatalog = true
        Task { await refreshCatalog() }
    }

    func openAgentCatalogFromForm() {
        showAgentForm = false
        openAgentCatalog()
    }

    func closeAgentCatalog() {
        showAgentCatalog = false
        catalogInstallEntry = nil
    }

    func openCatalogInstallSheet(for entry: CatalogEntryModel) {
        catalogErrorMessage = nil
        catalogInstallEntry = entry
    }

    func closeCatalogInstallSheet() {
        catalogInstallEntry = nil
    }

    func refreshCatalog() async {
        await refreshCatalogSources()
        await loadCatalogEntries()
    }

    func refreshCatalogSources() async {
        guard let api else { return }
        isLoadingCatalogSources = true
        defer { isLoadingCatalogSources = false }
        do {
            catalogSources = try await api.listCatalogSources()
        } catch {
            catalogErrorMessage = "加载目录源失败：\(error.localizedDescription)"
        }
    }

    func loadCatalogEntries(query: String? = nil) async {
        guard let api else { return }
        let q = (query ?? catalogSearchQuery).trimmingCharacters(in: .whitespacesAndNewlines)
        catalogLoadGeneration += 1
        let generation = catalogLoadGeneration
        isLoadingCatalogEntries = true
        defer {
            if generation == catalogLoadGeneration { isLoadingCatalogEntries = false }
        }
        do {
            let items = try await api.listCatalogEntries(q: q)
            guard generation == catalogLoadGeneration else { return }
            catalogEntries = items
            if catalogErrorMessage != nil { catalogErrorMessage = nil }
            autoProbeUnknownCatalogEntries()
        } catch {
            guard generation == catalogLoadGeneration else { return }
            catalogErrorMessage = "加载 Agent 目录失败：\(error.localizedDescription)"
        }
    }

    /// Silently probes entries that have never been checked so cards show real health/latency.
    private func autoProbeUnknownCatalogEntries() {
        let unknown = catalogEntries
            .filter { ($0.healthStatus.isEmpty || $0.healthStatus == "unknown") && !catalogAutoProbedEntryIDs.contains($0.id) }
            .prefix(8)
            .map { $0 }
        guard !unknown.isEmpty else { return }
        for entry in unknown {
            catalogAutoProbedEntryIDs.insert(entry.id)
            Task { [weak self] in
                _ = await self?.probeCatalogEntry(entry, silent: true)
            }
        }
    }

    private func updateCatalogEntry(_ updated: CatalogEntryModel) {
        guard let idx = catalogEntries.firstIndex(where: { $0.id == updated.id }) else { return }
        catalogEntries[idx] = updated
    }

    @discardableResult
    func probeCatalogEntry(_ entry: CatalogEntryModel, authHeader: String = "", silent: Bool = false) async -> CatalogProbeResult? {
        guard let api else { return nil }
        if probingCatalogEntryIDs.contains(entry.id) { return catalogProbeResults[entry.id] }
        probingCatalogEntryIDs.insert(entry.id)
        defer { probingCatalogEntryIDs.remove(entry.id) }
        do {
            let res = try await api.probeCatalogEntry(entryID: entry.id, authHeader: authHeader.trimmingCharacters(in: .whitespacesAndNewlines))
            catalogProbeResults[entry.id] = res
            // Apply onto the latest cached entry so concurrent installs are not clobbered.
            let latest = catalogEntries.first(where: { $0.id == entry.id }) ?? entry
            updateCatalogEntry(latest.applyingProbe(res))
            if !silent {
                showToast(
                    style: res.healthy ? .success : .warning,
                    message: "「\(entry.name)」\(res.summaryText)",
                    durationSeconds: 2.6
                )
            }
            return res
        } catch {
            if !silent {
                let msg = "探活「\(entry.name)」失败：\(error.localizedDescription)"
                catalogErrorMessage = msg
                showToast(style: .error, message: msg)
            }
            return nil
        }
    }

    @discardableResult
    func installCatalogEntry(
        _ entry: CatalogEntryModel,
        authHeader: String = "",
        customName: String = "",
        duplicatePolicy: String = "reuse",
        addToConversationID: String? = nil
    ) async -> CatalogInstallResponse? {
        guard let api else {
            catalogErrorMessage = "后端尚未连接，请稍后重试"
            return nil
        }
        guard !installingCatalogEntryIDs.contains(entry.id) else { return nil }
        installingCatalogEntryIDs.insert(entry.id)
        catalogErrorMessage = nil
        defer { installingCatalogEntryIDs.remove(entry.id) }
        do {
            let res = try await api.installCatalogEntry(
                entryID: entry.id,
                authHeader: authHeader.trimmingCharacters(in: .whitespacesAndNewlines),
                customName: customName.trimmingCharacters(in: .whitespacesAndNewlines),
                duplicatePolicy: duplicatePolicy,
                addToConversationID: addToConversationID ?? ""
            )
            await handleCatalogInstallSuccess(res, fallbackEntryID: entry.id)
            return res
        } catch {
            let msg = "一键接入「\(entry.name)」失败：\(error.localizedDescription)"
            catalogErrorMessage = msg
            showToast(style: .error, message: msg)
            return nil
        }
    }

    @discardableResult
    func quickConnectCatalog(
        endpointURL: String,
        authHeader: String = "",
        customName: String = "",
        duplicatePolicy: String = "reuse",
        addToConversationID: String? = nil
    ) async -> CatalogInstallResponse? {
        let url = endpointURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !url.isEmpty else {
            catalogErrorMessage = "请输入远程 A2A 端点 URL"
            return nil
        }
        guard let api else {
            catalogErrorMessage = "后端尚未连接，请稍后重试"
            return nil
        }
        guard !isQuickConnectingCatalog else { return nil }
        isQuickConnectingCatalog = true
        catalogErrorMessage = nil
        defer { isQuickConnectingCatalog = false }
        do {
            let res = try await api.quickConnectCatalog(
                endpointURL: url,
                authHeader: authHeader.trimmingCharacters(in: .whitespacesAndNewlines),
                customName: customName.trimmingCharacters(in: .whitespacesAndNewlines),
                duplicatePolicy: duplicatePolicy,
                addToConversationID: addToConversationID ?? ""
            )
            await handleCatalogInstallSuccess(res, fallbackEntryID: nil)
            return res
        } catch {
            let msg = "快速接入失败：\(error.localizedDescription)"
            catalogErrorMessage = msg
            showToast(style: .error, message: msg)
            return nil
        }
    }

    private func handleCatalogInstallSuccess(_ res: CatalogInstallResponse, fallbackEntryID: String?) async {
        let agentID = res.resolvedAgentID
        let name = res.resolvedAgentName
        await refreshAgents()
        if let entryID = res.entry?.id ?? fallbackEntryID, !agentID.isEmpty,
           let idx = catalogEntries.firstIndex(where: { $0.id == entryID }),
           !catalogEntries[idx].isInstalled {
            catalogEntries[idx] = catalogEntries[idx].applyingInstalled(agentID: agentID)
        }
        if let convID = res.addedToConversationID, !convID.isEmpty {
            await refreshGroups()
            if currentConversation?.id == convID, let updated = allConversationsByID[convID] {
                currentConversation = updated
                conversationCache.updateConversationMetadata(updated)
            }
            let convTitle = allConversationsByID[convID]?.title ?? "群聊"
            showToast(
                style: .success,
                message: res.reused
                    ? "「\(name)」已在本地，已加入群聊「\(convTitle)」"
                    : "已接入「\(name)」并加入群聊「\(convTitle)」"
            )
        } else {
            let jumpToChat: @MainActor () async -> Void = { [weak self] in
                self?.openDirectChatFromCatalog(agentID: agentID)
            }
            showToast(
                style: .success,
                message: res.reused
                    ? "「\(name)」已在本地，已复用现有 Agent"
                    : "已接入「\(name)」，可在左侧开始对话",
                undoTitle: agentID.isEmpty ? nil : "去对话",
                onUndo: agentID.isEmpty ? nil : jumpToChat
            )
        }
    }

    func refreshCatalogInstalledAgent(_ entry: CatalogEntryModel) async {
        guard let api else { return }
        guard let agentID = entry.installedAgentID, !agentID.isEmpty else { return }
        guard !refreshingCatalogAgentIDs.contains(entry.id) else { return }
        refreshingCatalogAgentIDs.insert(entry.id)
        defer { refreshingCatalogAgentIDs.remove(entry.id) }
        do {
            _ = try await api.refreshRemoteCard(id: agentID)
            await refreshAgents()
            let probe = await probeCatalogEntry(entry, silent: true)
            if probe == nil {
                await loadCatalogEntries()
            }
            showToast(style: .success, message: "已更新「\(entry.name)」的远程 AgentCard")
        } catch {
            let msg = "更新「\(entry.name)」卡片失败：\(error.localizedDescription)"
            catalogErrorMessage = msg
            showToast(style: .error, message: msg)
        }
    }

    func createCatalogSource(
        name: String,
        url: String,
        authHeader: String = "",
        trustLevel: String = "community",
        syncIntervalMinutes: Int = 60
    ) async -> Bool {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedURL = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty else {
            catalogErrorMessage = "请输入目录源名称"
            return false
        }
        guard !trimmedURL.isEmpty else {
            catalogErrorMessage = "请输入 Manifest v1 清单 URL"
            return false
        }
        guard let api else {
            catalogErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        catalogErrorMessage = nil
        do {
            let created = try await api.createCatalogSource(
                name: trimmedName,
                url: trimmedURL,
                authHeader: authHeader.trimmingCharacters(in: .whitespacesAndNewlines),
                trustLevel: trustLevel,
                syncIntervalMinutes: max(5, syncIntervalMinutes),
                syncNow: true
            )
            catalogLastSyncMessage = "已添加目录源「\(created.name)」，当前共 \(created.entryCount) 个条目"
            showToast(style: .success, message: "已添加目录源「\(created.name)」并完成同步")
            await refreshCatalog()
            return true
        } catch {
            catalogErrorMessage = "添加目录源失败：\(error.localizedDescription)"
            return false
        }
    }

    func deleteCatalogSource(_ source: CatalogSourceModel) async {
        guard let api else { return }
        do {
            try await api.deleteCatalogSource(id: source.id)
            if catalogSourceFilter == source.id {
                catalogSourceFilter = CatalogFilter.allValue
            }
            await refreshCatalog()
            showToast(style: .info, message: "已删除目录源「\(source.name)」")
        } catch {
            let msg = "删除目录源失败：\(error.localizedDescription)"
            catalogErrorMessage = msg
            showToast(style: .error, message: msg)
        }
    }

    @discardableResult
    func syncCatalogSource(_ source: CatalogSourceModel) async -> CatalogSyncResultModel? {
        guard let api else { return nil }
        guard isSyncingCatalogSourceID == nil else { return nil }
        isSyncingCatalogSourceID = source.id
        defer { isSyncingCatalogSourceID = nil }
        do {
            let res = try await api.syncCatalogSource(id: source.id)
            catalogLastSyncMessage = "「\(source.name)」同步完成：新增/更新 \(res.synced) 个，共 \(res.entryCount) 个条目"
            showToast(style: .success, message: "「\(source.name)」同步完成，共 \(res.entryCount) 个条目")
            await refreshCatalog()
            return res
        } catch {
            let msg = "同步「\(source.name)」失败：\(error.localizedDescription)"
            catalogErrorMessage = msg
            showToast(style: .error, message: msg)
            await refreshCatalogSources()
            return nil
        }
    }

    func publishAgentToCatalog(
        agentID: String,
        sourceID: String,
        slug: String,
        category: String,
        tags: [String],
        vendor: String,
        trustLevel: String
    ) async throws -> CatalogPublishResponse {
        guard let api else { throw URLError(.cannotConnectToHost) }
        let res = try await api.publishAgentToCatalog(
            agentID: agentID,
            sourceID: sourceID,
            slug: slug.trimmingCharacters(in: .whitespacesAndNewlines),
            category: category.trimmingCharacters(in: .whitespacesAndNewlines),
            tags: tags,
            vendor: vendor.trimmingCharacters(in: .whitespacesAndNewlines),
            trustLevel: trustLevel
        )
        showToast(
            style: .success,
            message: "已发布「\(res.entry?.name ?? "Agent")」到目录「\(res.manifest?.catalogName ?? "默认源")」"
        )
        await loadCatalogEntries()
        return res
    }

    func openDirectChatFromCatalog(agentID: String) {
        showAgentCatalog = false
        catalogInstallEntry = nil
        guard !agentID.isEmpty else { return }
        if agents.contains(where: { $0.id == agentID }) {
            select(.agent(agentID))
        } else {
            Task {
                await refreshAgents()
                if agents.contains(where: { $0.id == agentID }) {
                    select(.agent(agentID))
                }
            }
        }
    }

    // MARK: - Agent CRUD

    func openCreateAgent() {
        sheetErrorMessage = nil
        editingAgent = nil
        showAgentForm = true
        if globalSkills.isEmpty {
            Task { await refreshGlobalSkills() }
        }
    }

    func openEditAgent(_ agent: AgentModel) {
        sheetErrorMessage = nil
        editingAgent = agent
        showAgentForm = true
        if globalSkills.isEmpty {
            Task { await refreshGlobalSkills() }
        }
    }

    func openAgentProfile(agentID: String) {
        if let agent = agentsByID[agentID] {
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
                    globalSkills: sub.globalSkills,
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
                    globalSkills: sub.globalSkills,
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
                clearTimingsForConversation(convID)
                backgroundStore.removeConversationOverride(for: convID)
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
    func saveGroup(id: String?, title: String, groupMode: String, moderatorAgentID: String?, maxRounds: Int, memberIDs: [String], autoGenerateConclusionCard: Bool? = nil) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingGroup = true
        sheetErrorMessage = nil
        defer { isSavingGroup = false }
        do {
            let saved: ConversationModel
            let existingAuto = editingGroup?.autoGenerateConclusionCard
            let desiredAuto = autoGenerateConclusionCard ?? existingAuto
            if let id {
                saved = try await api.updateGroup(
                    id: id,
                    title: title,
                    groupMode: groupMode,
                    moderatorAgentID: moderatorAgentID ?? "",
                    maxRounds: maxRounds,
                    memberIDs: memberIDs,
                    autoGenerateConclusionCard: desiredAuto
                )
            } else {
                saved = try await api.createGroup(
                    title: title,
                    groupMode: groupMode,
                    moderatorAgentID: moderatorAgentID,
                    maxRounds: maxRounds,
                    memberIDs: memberIDs,
                    autoGenerateConclusionCard: desiredAuto
                )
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
        let targetConvID = conv.id
        do {
            let updated = try await api.updateGroup(id: conv.id, groupMode: newMode)
            if currentConversation?.id == targetConvID {
                currentConversation = updated
            }
            allConversationsByID[updated.id] = updated
            conversationCache.updateConversationMetadata(updated)
            await refreshGroups()
        } catch {
            if currentConversation?.id == targetConvID {
                errorMessage = "切换群聊模式失败: \(error.localizedDescription)"
            }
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
            clearTimingsForConversation(group.id)
            backgroundStore.removeConversationOverride(for: group.id)
            if selection == .group(group.id) {
                selection = nil
                currentConversation = nil
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                olderHistoryError = nil
                newerHistoryError = nil
                lastLoadedOlderCount = nil
                olderLoadedBannerTask?.cancel()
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
            clearTimingsForConversation(conv.id)
            backgroundStore.removeConversationOverride(for: conv.id)
            if selection == .branch(conv.id) {
                selection = nil
                currentConversation = nil
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                olderHistoryError = nil
                newerHistoryError = nil
                lastLoadedOlderCount = nil
                olderLoadedBannerTask?.cancel()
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
            // Only auto-navigate if the user is still viewing the source conversation.
            guard currentConversation?.id == conv.id else { return }
            await applySelection(.branch(branched.id))
        } catch {
            if currentConversation?.id == conv.id {
                errorMessage = "创建分支对话失败: \(error.localizedDescription)"
            }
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

        let text = message.displayText
        let cacheKey = "\(message.id)#\(message.contentVersion)#\(text.utf8.count)"
        let totalBlocks = max(1, MessageRenderCache.shared.markdownBlocks(for: text, cacheKey: cacheKey).count)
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
        let maxConcurrent = 3
        var cursor = 0
        while cursor < items.count {
            let end = min(cursor + maxConcurrent, items.count)
            let batch = Array(items[cursor..<end])
            cursor = end
            let results = await withTaskGroup(of: (AttachmentModel?, String?).self) { group -> [(AttachmentModel?, String?)] in
                for item in batch {
                    group.addTask { await Self.performUpload(item, api: api) }
                }
                var collected: [(AttachmentModel?, String?)] = []
                for await result in group {
                    collected.append(result)
                }
                return collected
            }
            for (attachment, failure) in results {
                uploadingAttachmentCount = max(0, uploadingAttachmentCount - 1)
                if let attachment, currentConversation?.id == targetConversationID {
                    pendingAttachments.append(attachment)
                }
                if let failure {
                    failures.append(failure)
                }
            }
        }

        if !failures.isEmpty && currentConversation?.id == targetConversationID {
            errorMessage = "上传附件失败: \(failures.joined(separator: "；"))"
        }
    }

    /// Performs a single attachment upload off the main actor (called at most 3 at a time).
    nonisolated private static func performUpload(
        _ item: DroppedAttachment,
        api: APIClient
    ) async -> (AttachmentModel?, String?) {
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
                return (try await api.uploadAttachment(fileURL: url), nil)
            } catch {
                return (nil, error.localizedDescription)
            }
        case .data(let data, let fileName, let mimeType):
            do {
                return (try await api.uploadAttachment(data: data, fileName: fileName, mimeType: mimeType), nil)
            } catch {
                return (nil, error.localizedDescription)
            }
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

    func resumeFromCheckpoint(agentID: String? = nil) async {
        guard let conv = currentConversation else { return }
        guard !isStreaming else { return }
        var text = "继续"
        if conv.isGroup, let aid = agentID, !aid.isEmpty {
            let name = agentName(for: aid)
            if !name.isEmpty && name != aid {
                text = "@\(name) 继续"
            }
        }
        draftText = text
        await sendMessage()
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
        let targetConvID = conv.id
        draftText = ""
        replyingToMessage = nil
        pendingAttachments = []
        draftsByConversationID.removeValue(forKey: conv.id)
        roundDoneBannerByConvID.removeValue(forKey: conv.id)
        errorMessage = nil

        do {
            if hasMoreNewerMessages {
                await jumpToLatestMessages()
            }
            flushPendingDeltas(onlyForConversationID: conv.id)
            let result = try await api.sendMessage(conversationID: conv.id, text: outgoingText, attachmentIDs: attIDs)
            recordTasksEnqueued(conversation: conv, refs: result.agentMessages)
            if currentConversation?.id == targetConvID {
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
            } else {
                // User switched conversations while the request was in flight: update the cache entry
                // of the original conversation instead of the newly selected one.
                mergeSendResultIntoCache(
                    conversationID: targetConvID,
                    userMessage: result.userMessage,
                    agentMessages: result.agentMessages.map(\.message)
                )
            }
        } catch {
            if currentConversation?.id == targetConvID {
                draftText = rawText
                replyingToMessage = savedReply
                pendingAttachments = savedAttachments
                errorMessage = error.localizedDescription
            } else {
                draftsByConversationID[targetConvID] = ConversationDraft(
                    text: rawText,
                    attachments: savedAttachments,
                    replyingTo: savedReply
                )
            }
        }
    }

    private func mergeSendResultIntoCache(conversationID: String, userMessage: MessageModel, agentMessages: [MessageModel]) {
        guard var entry = conversationCache.memoryEntry(for: conversationID) else { return }
        let incoming = [userMessage] + agentMessages
        if entry.isDetachedHistoryWindow {
            entry.latestTailMessages = ConversationCacheStore.mergeTailSync(
                existing: entry.latestTailMessages ?? [],
                fetchedTail: incoming
            )
        } else {
            entry.messages = ConversationCacheStore.mergeTailSync(existing: entry.messages, fetchedTail: incoming)
        }
        entry.totalMessageCount = max(entry.totalMessageCount, entry.messages.count)
        entry.lastSyncedAt = Date()
        conversationCache.upsert(entry, protecting: currentConversation?.id, persistToDisk: true)
    }

    func stopStreaming() async {
        guard let conv = currentConversation else { return }
        await stopStreaming(conversationID: conv.id)
    }

    func stopStreaming(conversationID targetConvID: String) async {
        guard let api else { return }
        flushPendingDeltas(onlyForConversationID: targetConvID)
        do {
            try await api.cancelAll(conversationID: targetConvID)
            markConversationTasksCanceled(conversationID: targetConvID)
            streamingConversationIDs.remove(targetConvID)
            awaitingApprovalConversationIDs.remove(targetConvID)
            clearLiveTokenCalls(conversationID: targetConvID)
            if currentConversation?.id == targetConvID {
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
                messagesRevision &+= 1
                persistCurrentConversationToCache(persistToDisk: true)
                for msg in toDecode {
                    startDecodeReveal(for: msg)
                }
            }
            notifyGlobalTaskProgressChanged()
        } catch {
            if currentConversation?.id == targetConvID {
                errorMessage = "停止生成失败: \(error.localizedDescription)"
            }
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
        if !pendingLiveTokenCalls.isEmpty {
            let now = Date()
            var moved: [String: LiveTokenCallModel] = [:]
            for (callID, call) in pendingLiveTokenCalls {
                if let filterConvID, call.conversationID != filterConvID {
                    continue
                }
                let updatedAt = pendingLiveTokenUpdatedAt[callID] ?? now
                if filterConvID == nil && now.timeIntervalSince(updatedAt) > staleLiveTokenCallTTL {
                    // Drop stale uncommitted calls so the live overlay never leaks indefinitely.
                    pendingLiveTokenCalls.removeValue(forKey: callID)
                    pendingLiveTokenUpdatedAt.removeValue(forKey: callID)
                    continue
                }
                pendingLiveTokenCalls.removeValue(forKey: callID)
                pendingLiveTokenUpdatedAt.removeValue(forKey: callID)
                moved[callID] = call
            }
            if !moved.isEmpty {
                var next = liveTokenCallsByID
                for (k, v) in moved {
                    next[k] = v
                }
                liveTokenCallsByID = next
            }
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
            recordTaskDeltaChars(
                conversationID: chunk.conversationID,
                messageID: chunk.messageID,
                agentID: chunk.agentID,
                addedChars: chunk.text.count
            )
        }

        // 2. Active conversation deltas apply in a SINGLE array mutation (1 SwiftUI diff pass).
        if !activeChunks.isEmpty, let activeConvID {
            var updated = messages
            var anyProcessing = false
            for chunk in activeChunks {
                recordTaskDeltaChars(
                    conversationID: chunk.conversationID,
                    messageID: chunk.messageID,
                    agentID: chunk.agentID,
                    addedChars: chunk.text.count
                )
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
            messagesRevision &+= 1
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
        if env.event == "scheduler.run_completed" {
            handleScheduledAgentRunCompleted(env)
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
        if convID == currentConversation?.id && !hasMoreNewerMessages {
            messagesRevision &+= 1
        }

        // Track background activity & real-time agent processing timings across ALL conversations
        switch env.event {
        case "round.done":
            streamingConversationIDs.remove(convID)
            awaitingApprovalConversationIDs.remove(convID)
            clearLiveTokenCalls(conversationID: convID)
            if env.data?.canGenerateConclusionCard == true && !(env.data?.canceled ?? false) {
                roundDoneBannerByConvID[convID] = true
            } else if env.data?.canceled == true {
                roundDoneBannerByConvID.removeValue(forKey: convID)
            }
            recordRoundDone(conversationID: convID, canceled: env.data?.canceled ?? false)
        case "conclusion_card.generating", "conclusion_card.ready", "conclusion_card.failed":
            handleConclusionCardEvent(env, conversationID: convID)
        case "message.start":
            if !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
            if let msgID = env.messageID, !msgID.isEmpty {
                let startedDate: Date
                if let startedMS = env.data?.startedAtMS, startedMS > 0 {
                    startedDate = Date(timeIntervalSince1970: Double(startedMS) / 1000.0)
                } else {
                    startedDate = Date()
                }
                recordTaskStart(
                    conversationID: convID,
                    messageID: msgID,
                    agentID: env.agentID,
                    taskRunID: env.taskRunID,
                    startedAt: startedDate
                )
            }
        case "message.delta", "qa.finding":
            if !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
        case "qa.governance":
            if !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
            if let msgID = env.messageID, !msgID.isEmpty, let gov = env.data?.asQAGovernanceEvent() {
                recordTaskGovernanceEvent(conversationID: convID, messageID: msgID, agentID: env.agentID, event: gov)
            }
        case "harness.tool_event":
            let st = env.data?.status ?? ""
            if (st == "running" || st == "awaiting_approval") && !streamingConversationIDs.contains(convID) {
                streamingConversationIDs.insert(convID)
            }
            if let msgID = env.messageID, !msgID.isEmpty, let toolEv = env.data?.asHarnessToolEvent() {
                recordTaskToolEvent(conversationID: convID, messageID: msgID, agentID: env.agentID, event: toolEv)
            }
            if st == "awaiting_approval" {
                awaitingApprovalConversationIDs.insert(convID)
                let rawDisplay = (env.data?.displayName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let rawTool = (env.data?.toolName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let toolLabel = !rawDisplay.isEmpty ? rawDisplay : (!rawTool.isEmpty ? rawTool : "本机操作")
                let fallbackKey = [env.data?.executionID, env.data?.toolCallID]
                    .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                    .first(where: { !$0.isEmpty })
                emitApprovalRequiredNotification(
                    approvalID: env.data?.approvalID,
                    fallbackKey: fallbackKey,
                    conversationID: convID,
                    agentID: env.agentID,
                    toolDisplayName: toolLabel
                )
            } else if !st.isEmpty, st != "awaiting_approval" {
                if let resolvedApprovalID = env.data?.approvalID, !resolvedApprovalID.isEmpty {
                    notificationService.dismissApprovalNotification(approvalID: resolvedApprovalID)
                }
                if convID != currentConversation?.id && !conversationHasAwaitingApproval(convID) {
                    awaitingApprovalConversationIDs.remove(convID)
                }
            }
        case "message.status":
            if let msgID = env.messageID, !msgID.isEmpty, let st = env.data?.status {
                let parsed = AgentTaskStatus.fromBackendStatus(st)
                if parsed == .pending {
                    recordTaskPending(
                        conversationID: convID,
                        messageID: msgID,
                        agentID: env.agentID,
                        taskRunID: env.taskRunID
                    )
                } else {
                    recordTaskStatusUpdate(conversationID: convID, messageID: msgID, status: parsed)
                }
            }
        case "message.done":
            if let msgID = env.messageID, !msgID.isEmpty {
                clearLiveTokenCalls(messageID: msgID)
                let finalStatus = AgentTaskStatus.fromBackendStatus(env.data?.status ?? "completed")
                recordTaskFinished(
                    conversationID: convID,
                    messageID: msgID,
                    agentID: env.agentID,
                    status: finalStatus,
                    latencyMS: env.data?.latencyMS,
                    errorMessage: nil
                )
            }
            if convID != currentConversation?.id {
                awaitingApprovalConversationIDs.remove(convID)
            }
        case "message.error":
            if let msgID = env.messageID, !msgID.isEmpty {
                clearLiveTokenCalls(messageID: msgID)
                recordTaskFinished(
                    conversationID: convID,
                    messageID: msgID,
                    agentID: env.agentID,
                    status: .failed,
                    latencyMS: env.data?.latencyMS,
                    errorMessage: env.data?.error ?? "执行失败"
                )
            }
            if convID != currentConversation?.id {
                awaitingApprovalConversationIDs.remove(convID)
            }
        case "context.cleared":
            clearTimingsForConversation(convID)
            streamingConversationIDs.remove(convID)
            awaitingApprovalConversationIDs.remove(convID)
            clearLiveTokenCalls(conversationID: convID)
            if convID != currentConversation?.id {
                conversationCache.remove(conversationID: convID)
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
        let isPendingStatusEvent = env.event == "message.status" && env.data?.status == "pending"
        if idx == nil && (env.event == "message.start" || env.event == "message.delta" || env.event == "harness.tool_event" || env.event == "qa.finding" || env.event == "qa.governance" || isPendingStatusEvent) {
            let dynamicMsg = MessageModel(
                id: msgID,
                conversationID: convID,
                senderType: "agent",
                senderAgentID: env.agentID,
                status: isPendingStatusEvent ? "pending" : "streaming"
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
            if let ms = env.data?.latencyMS, ms > 0 {
                messages[messageIdx].latencyMS = ms
            }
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
        isCheckingQAScope = true
        defer { isCheckingQAScope = false }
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
        abortingQARunIDs.insert(id)
        defer { abortingQARunIDs.remove(id) }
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
        let targetConvID = currentConversation?.id
        resolvingApprovalIDs.insert(approvalID)
        defer { resolvingApprovalIDs.remove(approvalID) }
        do {
            try await api.respondHarnessApproval(id: approvalID, decision: decision, reason: reason)
            notificationService.dismissApprovalNotification(approvalID: approvalID)
            if decision == "approve_session" {
                if let targetConvID, currentConversation?.id == targetConvID {
                    sessionAutoApprove = true
                }
                if let targetConvID {
                    conversationCache.updateSessionAutoApprove(for: targetConvID, autoApprove: true)
                }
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
            let updated = try await api.setSessionHarnessMode(conversationID: convID, autoApprove: target)
            conversationCache.updateSessionAutoApprove(for: convID, autoApprove: updated)
            if currentConversation?.id == convID {
                sessionAutoApprove = updated
            }
        } catch {
            if currentConversation?.id == convID {
                errorMessage = "切换会话自动允许模式失败: \(error.localizedDescription)"
            }
        }
    }

    func openHarnessInspector() {
        sheetErrorMessage = nil
        showHarnessInspector = true
        Task { await refreshHarnessInspector() }
    }

    func refreshHarnessInspector() async {
        guard let api else { return }
        isLoadingHarnessInspector = true
        defer { isLoadingHarnessInspector = false }
        do {
            harnessStatus = try await api.fetchHarnessStatus()
            var items = try await api.listToolExecutions(conversationID: nil, limit: 80)
            if let located = locatedToolExecutionID, !located.isEmpty, !items.contains(where: { $0.id == located }) {
                let scopedConvID = currentConversation?.id
                let scoped = try? await api.listToolExecutions(conversationID: scopedConvID, limit: 200)
                if let found = scoped?.first(where: { $0.id == located }) {
                    items.insert(found, at: 0)
                }
            }
            toolExecutions = items
        } catch {
            sheetErrorMessage = "刷新本机控制状态失败: \(error.localizedDescription)"
        }
    }

    // MARK: - Conclusion Cards & Process Replay

    func conclusionCards(for conversationID: String) -> [ConclusionCardModel] {
        conclusionCardsByConvID[conversationID] ?? []
    }

    func latestConclusionCard(for conversationID: String) -> ConclusionCardModel? {
        let cards = conclusionCards(for: conversationID)
        return cards.first(where: { $0.isCompleted }) ?? cards.first
    }

    func showRoundDoneBanner(for conversationID: String) -> Bool {
        roundDoneBannerByConvID[conversationID] == true && !streamingConversationIDs.contains(conversationID)
    }

    func dismissRoundDoneBanner(for conversationID: String) {
        roundDoneBannerByConvID.removeValue(forKey: conversationID)
    }

    func openConclusionCardPanel(conversationID: String? = nil) {
        guard api != nil else {
            showToast(style: .warning, message: "后端尚未连接，请稍后重试")
            return
        }
        let convID = conversationID ?? currentConversation?.id
        guard let convID, !convID.isEmpty else { return }
        sheetErrorMessage = nil
        let cached = conclusionCards(for: convID)
        if let current = activeConclusionCard,
           (current.conversationID.isEmpty || current.conversationID == convID),
           cached.isEmpty || cached.contains(where: { $0.id == current.id }) {
            // Keep the explicitly selected card (e.g. version switch or replay jump).
        } else {
            activeConclusionCard = cached.first(where: { $0.isCompleted }) ?? cached.first
        }
        roundDoneBannerByConvID.removeValue(forKey: convID)
        showConclusionCardPanel = true
        Task { await loadConclusionCards(conversationID: convID) }
    }

    func closeConclusionCardPanel() {
        showConclusionCardPanel = false
        sheetErrorMessage = nil
    }

    func selectConclusionCard(_ card: ConclusionCardModel) {
        activeConclusionCard = card
    }

    func loadConclusionCards(conversationID: String? = nil, limit: Int = 50) async {
        guard let api else { return }
        guard let convID = conversationID ?? currentConversation?.id, !convID.isEmpty else { return }
        isLoadingConclusionCards = true
        defer { isLoadingConclusionCards = false }
        do {
            let cards = try await api.listConclusionCards(conversationID: convID, limit: limit)
            conclusionCardsByConvID[convID] = cards
            guard convID == currentConversation?.id else { return }
            if let active = activeConclusionCard, let refreshed = cards.first(where: { $0.id == active.id }) {
                activeConclusionCard = refreshed
            } else if activeConclusionCard == nil || !cards.contains(where: { $0.id == activeConclusionCard?.id }) {
                activeConclusionCard = cards.first(where: { $0.isCompleted }) ?? cards.first
            }
        } catch {
            sheetErrorMessage = "加载结论卡失败: \(error.localizedDescription)"
        }
    }

    /// Generates a new conclusion card for the current conversation.
    /// With `runAsync` the card is created in `generating` state and finalized via WebSocket events.
    func generateConclusionCard(
        scope: String = "latest_round",
        fromMsgID: String? = nil,
        toMsgID: String? = nil,
        runAsync: Bool = true
    ) async {
        guard let api else {
            showToast(style: .warning, message: "后端尚未连接，请稍后重试")
            return
        }
        guard let convID = currentConversation?.id, !convID.isEmpty else {
            showToast(style: .warning, message: "请先选择一个会话")
            return
        }
        guard !isGeneratingConclusionCard else { return }
        isGeneratingConclusionCard = true
        sheetErrorMessage = nil
        roundDoneBannerByConvID.removeValue(forKey: convID)
        defer { isGeneratingConclusionCard = false }
        do {
            let card = try await api.generateConclusionCard(
                conversationID: convID,
                scope: scope,
                fromMsgID: fromMsgID,
                toMsgID: toMsgID,
                runAsync: runAsync
            )
            upsertConclusionCard(card, for: convID)
            if convID == currentConversation?.id {
                activeConclusionCard = card
                if card.isCompleted {
                    showToast(style: .success, message: "已生成结论卡 V\(card.version)")
                } else if card.isFailed {
                    let msg = card.errorMessage?.isEmpty == false ? (card.errorMessage ?? "") : "请稍后重试"
                    showToast(style: .error, message: "结论卡生成失败：\(msg)")
                } else {
                    showToast(style: .info, message: "正在生成结论卡…")
                }
            }
        } catch {
            let message = "生成结论卡失败: \(error.localizedDescription)"
            if convID == currentConversation?.id {
                sheetErrorMessage = message
                showToast(style: .error, message: "生成结论卡失败")
            }
        }
    }

    private func upsertConclusionCard(_ card: ConclusionCardModel, for convID: String) {
        var list = conclusionCardsByConvID[convID] ?? []
        if let idx = list.firstIndex(where: { $0.id == card.id }) {
            list[idx] = card
        } else {
            list.insert(card, at: 0)
        }
        conclusionCardsByConvID[convID] = list
    }

    private func findConclusionCardContext(cardID: String) -> (convID: String, card: ConclusionCardModel)? {
        if let active = activeConclusionCard, active.id == cardID {
            let convID = active.conversationID.isEmpty ? (currentConversation?.id ?? "") : active.conversationID
            return (convID, active)
        }
        for (convID, list) in conclusionCardsByConvID {
            if let card = list.first(where: { $0.id == cardID }) {
                return (convID, card)
            }
        }
        return nil
    }

    private func updateCardInStore(cardID: String, convID: String, mutate: (inout ConclusionCardModel) -> Void) {
        if var active = activeConclusionCard, active.id == cardID {
            mutate(&active)
            activeConclusionCard = active
        }
        if !convID.isEmpty, var list = conclusionCardsByConvID[convID], let idx = list.firstIndex(where: { $0.id == cardID }) {
            mutate(&list[idx])
            conclusionCardsByConvID[convID] = list
        }
    }

    private func fetchAndUpsertConclusionCard(cardID: String, fallbackConvID: String) async {
        guard let api, !cardID.isEmpty else { return }
        do {
            let card = try await api.getConclusionCard(cardID: cardID)
            let convID = card.conversationID.isEmpty ? fallbackConvID : card.conversationID
            upsertConclusionCard(card, for: convID)
            if convID == currentConversation?.id, showConclusionCardPanel {
                if activeConclusionCard == nil || activeConclusionCard?.id == cardID {
                    activeConclusionCard = card
                }
            }
        } catch {
            if fallbackConvID == currentConversation?.id, showConclusionCardPanel {
                sheetErrorMessage = "刷新结论卡失败: \(error.localizedDescription)"
            }
        }
    }

    /// Handles `conclusion_card.generating / ready / failed` WebSocket events.
    private func handleConclusionCardEvent(_ env: StreamEnvelope, conversationID convID: String) {
        let cardID = env.data?.cardID ?? ""
        let summary = env.data?.summary ?? ""
        switch env.event {
        case "conclusion_card.generating":
            if !cardID.isEmpty, var list = conclusionCardsByConvID[convID], let idx = list.firstIndex(where: { $0.id == cardID }) {
                list[idx].status = ConclusionCardModel.Status.generating
                conclusionCardsByConvID[convID] = list
            }
            roundDoneBannerByConvID.removeValue(forKey: convID)
            if !cardID.isEmpty {
                Task { [weak self] in
                    await self?.fetchAndUpsertConclusionCard(cardID: cardID, fallbackConvID: convID)
                }
            }
        case "conclusion_card.ready":
            roundDoneBannerByConvID.removeValue(forKey: convID)
            Task { [weak self] in
                guard let self else { return }
                if !cardID.isEmpty {
                    await self.fetchAndUpsertConclusionCard(cardID: cardID, fallbackConvID: convID)
                } else {
                    await self.loadConclusionCards(conversationID: convID)
                }
                if convID == self.currentConversation?.id {
                    self.showToast(style: .success, message: "结论卡已生成，可随时查看")
                }
            }
        case "conclusion_card.failed":
            Task { [weak self] in
                guard let self else { return }
                if !cardID.isEmpty {
                    await self.fetchAndUpsertConclusionCard(cardID: cardID, fallbackConvID: convID)
                }
                if convID == self.currentConversation?.id {
                    let message = summary.isEmpty ? "结论卡生成失败" : "结论卡生成失败：\(summary)"
                    self.sheetErrorMessage = message
                    self.showToast(style: .error, message: "结论卡生成失败")
                }
            }
        default:
            break
        }
    }

    /// Optimistically toggles an action item status and rolls back with a toast on failure.
    @discardableResult
    func updateActionItemStatus(cardID: String, itemID: String, status: ActionItemModel.Status) async -> Bool {
        guard let api else { return false }
        guard let ctx = findConclusionCardContext(cardID: cardID) else { return false }
        guard let idx = ctx.card.actionItems.firstIndex(where: { $0.id == itemID }) else { return false }
        let previousStatus = ctx.card.actionItems[idx].status
        if previousStatus == status.rawValue { return true }

        var optimisticItems = ctx.card.actionItems
        optimisticItems[idx].status = status.rawValue
        updateCardInStore(cardID: cardID, convID: ctx.convID) { card in
            card.actionItems = optimisticItems
        }
        isUpdatingConclusionCard = true
        defer { isUpdatingConclusionCard = false }

        do {
            let updated = try await api.updateConclusionCard(cardID: cardID, actionItems: optimisticItems)
            upsertConclusionCard(updated, for: ctx.convID)
            if activeConclusionCard?.id == cardID {
                activeConclusionCard = updated
            }
            showToast(style: .success, message: "行动项已标记为「\(status.label)」")
            return true
        } catch {
            var restored = optimisticItems
            if let ridx = restored.firstIndex(where: { $0.id == itemID }) {
                restored[ridx].status = previousStatus
            }
            updateCardInStore(cardID: cardID, convID: ctx.convID) { card in
                card.actionItems = restored
            }
            let message = "更新行动项失败，已恢复原状态: \(error.localizedDescription)"
            sheetErrorMessage = message
            showToast(style: .error, message: "更新行动项失败，已恢复原状态")
            return false
        }
    }

    @discardableResult
    func toggleActionItemDone(cardID: String, item: ActionItemModel) async -> Bool {
        await updateActionItemStatus(cardID: cardID, itemID: item.id, status: item.isDone ? .todo : .done)
    }

    /// Optimistically updates a hypothesis status and rolls back with a toast on failure.
    @discardableResult
    func updateHypothesisStatus(cardID: String, hypothesisID: String, status: HypothesisItemModel.Status) async -> Bool {
        guard let api else { return false }
        guard let ctx = findConclusionCardContext(cardID: cardID) else { return false }
        guard let idx = ctx.card.hypotheses.firstIndex(where: { $0.id == hypothesisID }) else { return false }
        let previousStatus = ctx.card.hypotheses[idx].status
        if previousStatus == status.rawValue { return true }

        var optimisticItems = ctx.card.hypotheses
        optimisticItems[idx].status = status.rawValue
        updateCardInStore(cardID: cardID, convID: ctx.convID) { card in
            card.hypotheses = optimisticItems
        }
        isUpdatingConclusionCard = true
        defer { isUpdatingConclusionCard = false }

        do {
            let updated = try await api.updateConclusionCard(cardID: cardID, hypotheses: optimisticItems)
            upsertConclusionCard(updated, for: ctx.convID)
            if activeConclusionCard?.id == cardID {
                activeConclusionCard = updated
            }
            showToast(style: .success, message: "假设已标记为「\(status.label)」")
            return true
        } catch {
            var restored = optimisticItems
            if let ridx = restored.firstIndex(where: { $0.id == hypothesisID }) {
                restored[ridx].status = previousStatus
            }
            updateCardInStore(cardID: cardID, convID: ctx.convID) { card in
                card.hypotheses = restored
            }
            let message = "更新假设状态失败，已恢复原状态: \(error.localizedDescription)"
            sheetErrorMessage = message
            showToast(style: .error, message: "更新假设状态失败，已恢复原状态")
            return false
        }
    }

    /// Persists selected card items into long-term memory; returns the number of memories created.
    @discardableResult
    func promoteConclusionCardToMemories(
        cardID: String,
        conclusionIDs: [String]? = nil,
        actionItemIDs: [String]? = nil,
        hypothesisIDs: [String]? = nil,
        includeExecutiveSummary: Bool = false
    ) async -> Int {
        guard let api else {
            showToast(style: .warning, message: "后端尚未连接，请稍后重试")
            return 0
        }
        guard !isPromotingConclusionCard else { return 0 }
        isPromotingConclusionCard = true
        sheetErrorMessage = nil
        defer { isPromotingConclusionCard = false }
        do {
            let created = try await api.promoteConclusionCardMemories(
                cardID: cardID,
                conclusionIDs: conclusionIDs,
                actionItemIDs: actionItemIDs,
                hypothesisIDs: hypothesisIDs,
                includeExecutiveSummary: includeExecutiveSummary
            )
            showToast(style: .success, message: "已写入 \(created.count) 条长期记忆")
            return created.count
        } catch {
            let message = "写入长期记忆失败: \(error.localizedDescription)"
            sheetErrorMessage = message
            showToast(style: .error, message: "写入长期记忆失败")
            return 0
        }
    }

    /// Downloads the export payload; file persistence via NSSavePanel is handled by the view layer.
    func fetchConclusionCardExport(cardID: String, format: String) async -> ConclusionCardExportFile? {
        guard let api else {
            showToast(style: .warning, message: "后端尚未连接，请稍后重试")
            return nil
        }
        isExportingConclusionCard = true
        sheetErrorMessage = nil
        defer { isExportingConclusionCard = false }
        do {
            return try await api.exportConclusionCard(cardID: cardID, format: format)
        } catch {
            let message = "导出结论卡失败: \(error.localizedDescription)"
            sheetErrorMessage = message
            showToast(style: .error, message: "导出结论卡失败")
            return nil
        }
    }

    func openReplay(cardID: String? = nil) {
        guard let convID = currentConversation?.id, !convID.isEmpty else { return }
        sheetErrorMessage = nil
        replayCardFilterID = cardID
        replayTimeline = nil
        showReplaySheet = true
        roundDoneBannerByConvID.removeValue(forKey: convID)
        Task { await loadReplayTimeline(conversationID: convID, cardID: cardID) }
    }

    func closeReplay() {
        showReplaySheet = false
        replayTimeline = nil
        replayCardFilterID = nil
        sheetErrorMessage = nil
    }

    func loadReplayTimeline(conversationID: String? = nil, cardID: String? = nil) async {
        guard let api else { return }
        guard let convID = conversationID ?? currentConversation?.id, !convID.isEmpty else { return }
        isLoadingReplay = true
        defer { isLoadingReplay = false }
        do {
            let timeline = try await api.fetchConversationReplay(
                conversationID: convID,
                cardID: cardID ?? replayCardFilterID
            )
            if currentConversation?.id == convID || conversationID != nil {
                replayTimeline = timeline
            }
        } catch {
            sheetErrorMessage = "加载过程回放失败: \(error.localizedDescription)"
        }
    }

    func refreshReplay() async {
        guard let convID = currentConversation?.id else { return }
        await loadReplayTimeline(conversationID: convID, cardID: replayCardFilterID)
    }

    /// Closes the replay sheet and scrolls the main conversation to a specific message.
    func jumpToMessageFromReplay(_ messageID: String, query: String? = nil) async {
        let convID = currentConversation?.id
        showReplaySheet = false
        try? await Task.sleep(for: .milliseconds(260))
        guard currentConversation?.id == convID else { return }
        await locateMessageInCurrentConversation(messageID, query: query)
    }

    /// Closes the replay sheet and focuses a tool execution in the Harness inspector audit log.
    func jumpToToolExecutionFromReplay(_ executionID: String) {
        guard !executionID.isEmpty else { return }
        showReplaySheet = false
        locatedToolExecutionID = executionID
        harnessInspectorInitialTab = 1
        Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(260))
            self?.openHarnessInspector()
        }
    }

    /// Closes the replay sheet and opens the conclusion card panel, optionally selecting a card.
    func jumpToConclusionCardFromReplay(cardID: String?) {
        let convID = currentConversation?.id
        showReplaySheet = false
        Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(260))
            guard let self, self.currentConversation?.id == convID else { return }
            if let cardID, let convID,
               let card = self.conclusionCards(for: convID).first(where: { $0.id == cardID }) {
                self.activeConclusionCard = card
            }
            self.openConclusionCardPanel(conversationID: convID)
        }
    }

    /// Jumps from a citation badge to the grounded source.
    /// Message citations scroll & highlight the original quote; tool citations open the Harness inspector.
    func jumpToCitation(_ citation: CitationRefModel) async {
        guard let convID = currentConversation?.id else { return }
        let messageID = citation.messageID ?? ""
        if citation.verified, citation.sourceType == CitationRefModel.SourceType.message, !messageID.isEmpty {
            showConclusionCardPanel = false
            showReplaySheet = false
            try? await Task.sleep(for: .milliseconds(260))
            guard currentConversation?.id == convID else { return }
            await locateMessageInCurrentConversation(messageID, query: citation.quote)
            return
        }
        if citation.verified, citation.sourceType == CitationRefModel.SourceType.toolExecution, let execID = citation.toolExecutionID, !execID.isEmpty {
            showConclusionCardPanel = false
            showReplaySheet = false
            locatedToolExecutionID = execID
            harnessInspectorInitialTab = 1
            openHarnessInspector()
            return
        }
        if citation.verified, !messageID.isEmpty {
            showConclusionCardPanel = false
            showReplaySheet = false
            try? await Task.sleep(for: .milliseconds(260))
            guard currentConversation?.id == convID else { return }
            await locateMessageInCurrentConversation(messageID, query: citation.quote)
            return
        }
        if !citation.verified {
            showToast(style: .warning, message: "该引用未通过服务端核验，无法定位原文")
        } else {
            showToast(style: .info, message: "该引用暂不支持直接跳转定位")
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
        let sig = "\(currentConversation?.id ?? "")|\(messages.count)|\(messagesRevision)|\(currentConversation?.summaryUptoMsgID ?? "")|\(currentConversation?.rollingSummary?.count ?? 0)|\(contextSummaryThreshold)|\(contextCharThreshold)|\(contextKeepRecentWindow)|\(contextMaxTokens)"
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
                keepRecentWindow: contextKeepRecentWindow,
                maxContextTokens: contextMaxTokens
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
            maxContextTokens: base.maxContextTokens,
            summaryThreshold: base.summaryThreshold,
            charThreshold: base.charThreshold,
            keepRecentWindow: base.keepRecentWindow,
            hasRollingSummary: base.hasRollingSummary
        )
    }

    func compactCurrentConversation() async {
        guard let api, let conv = currentConversation, !isCompactingContext else { return }
        let targetConvID = conv.id
        isCompactingContext = true
        defer { isCompactingContext = false }
        do {
            let res = try await api.compactConversation(id: conv.id)
            if res.compressed {
                let updatedConv = conv.updatingSummary(
                    rollingSummary: res.rollingSummary,
                    summaryUptoMsgID: res.summaryUptoMsgID
                )
                allConversationsByID[updatedConv.id] = updatedConv
                conversationCache.updateConversationMetadata(updatedConv)
                guard currentConversation?.id == targetConvID else { return }
                currentConversation = updatedConv
                let saved = max(0, res.beforeRunes - res.afterRunes)
                if saved > 0 {
                    contextCompressedNotice = "已手动压缩较早的 \(res.compressedCount) 条消息（约释放 \(saved) 字上下文）"
                } else {
                    contextCompressedNotice = "已手动压缩较早的 \(res.compressedCount) 条消息并更新摘要"
                }
                await refreshGroups()
            } else if currentConversation?.id == targetConvID {
                contextCompressedNotice = "当前未压缩消息较少（≤ 2 条），暂无需压缩"
            }
        } catch {
            if currentConversation?.id == targetConvID {
                errorMessage = "手动压缩上下文失败: \(error.localizedDescription)"
            }
        }
    }

    func clearCurrentRollingSummary() async {
        guard let api, let conv = currentConversation else { return }
        let targetConvID = conv.id
        do {
            let updated = try await api.clearConversationSummary(id: conv.id)
            allConversationsByID[updated.id] = updated
            conversationCache.updateConversationMetadata(updated)
            guard currentConversation?.id == targetConvID else { return }
            currentConversation = updated
            contextCompressedNotice = "已清空当前会话的早期摘要，上下文统计已重置"
            await refreshGroups()
        } catch {
            if currentConversation?.id == targetConvID {
                errorMessage = "清空早期摘要失败: \(error.localizedDescription)"
            }
        }
    }

    func clearCurrentConversationContext() async {
        guard let api, let conv = currentConversation, !isClearingContext else { return }
        isClearingContext = true
        defer { isClearingContext = false }
        let targetConvID = conv.id
        flushPendingDeltas(onlyForConversationID: targetConvID)
        do {
            let updated = try await api.clearConversationMessages(id: targetConvID)
            clearTimingsForConversation(targetConvID)
            streamingConversationIDs.remove(targetConvID)
            awaitingApprovalConversationIDs.remove(targetConvID)
            clearLiveTokenCalls(conversationID: targetConvID)
            conversationCache.remove(conversationID: targetConvID)

            allConversationsByID[updated.id] = updated
            if currentConversation?.id == targetConvID {
                cancelAllDecodeTasks()
                MessageRenderCache.shared.clearAll()
                currentConversation = updated
                messages = []
                hasMoreOlderMessages = false
                hasMoreNewerMessages = false
                olderHistoryError = nil
                newerHistoryError = nil
                lastLoadedOlderCount = nil
                olderLoadedBannerTask?.cancel()
                totalConversationMessages = 0
                replyingToMessage = nil
                lastRecalledMemories = []
                contextCompressedNotice = nil
                errorMessage = nil
                collapsedMessageIDs.removeAll()
                expandedSummaryMessageIDs.removeAll()
                bypassAutoCompressMessageIDs.removeAll()
                closeInChatSearch(clearHighlight: true)
                conversationLoadToken &+= 1
                syncStreamingState()
                persistCurrentConversationToCache(persistToDisk: true)
            }
            await refreshGroups()
            showToast(style: .success, message: "已快速清理会话的上下文与对话记录")
        } catch {
            if currentConversation?.id == targetConvID {
                errorMessage = "清理上下文记录失败: \(error.localizedDescription)"
            }
            showToast(style: .error, message: "清理上下文记录失败: \(error.localizedDescription)")
        }
    }

    // MARK: - Chat Background Quick Actions

    func openBackgroundPicker() {
        showBackgroundPicker = true
    }

    func applyQuickBackgroundPreset(_ preset: ChatBackgroundPreset) {
        let convID = currentConversation?.id
        backgroundStore.setPreset(preset, for: convID, applyGlobally: false)
        showToast(style: .success, message: "已切换聊天背景：\(preset.displayName)", durationSeconds: 2.2)
    }

    func applyCustomBackgroundImage(from url: URL) {
        let convID = currentConversation?.id
        do {
            _ = try backgroundStore.applyCustomImage(from: url, for: convID, applyGlobally: false)
            showToast(style: .success, message: "已应用自定义聊天背景图片", durationSeconds: 2.5)
        } catch {
            errorMessage = error.localizedDescription
            showToast(style: .error, message: error.localizedDescription)
        }
    }

    func resetCurrentConversationBackground() {
        let convID = currentConversation?.id
        backgroundStore.resetBackground(for: convID, resetGlobal: false)
        showToast(style: .info, message: "已恢复默认聊天背景", durationSeconds: 2.2)
    }

    @discardableResult
    func saveContextPolicy(maxContextTokens: Int? = nil, summaryThreshold: Int, charThreshold: Int, keepRecentWindow: Int, agentWaitTimeoutSec: Int? = nil) async -> Bool {
        let clampedMax = max(16_000, min(2_000_000, maxContextTokens ?? contextMaxTokens))
        let clampedMsg = max(4, min(1000, summaryThreshold))
        let clampedChar = max(2000, min(2_000_000, charThreshold))
        let clampedKeep = max(2, min(min(400, clampedMsg - 1), keepRecentWindow))
        contextMaxTokens = clampedMax
        contextSummaryThreshold = clampedMsg
        contextCharThreshold = clampedChar
        contextKeepRecentWindow = clampedKeep
        var effectiveTimeout: Int?
        if let rawTimeout = agentWaitTimeoutSec {
            let clamped = max(60, min(86400, rawTimeout))
            self.agentWaitTimeoutSec = clamped
            effectiveTimeout = clamped
        }
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        sheetErrorMessage = nil
        do {
            try await api.updateContextPolicy(
                maxContextTokens: clampedMax,
                summaryThreshold: clampedMsg,
                charThreshold: clampedChar,
                keepRecentWindow: clampedKeep,
                agentWaitTimeoutSec: effectiveTimeout
            )
            showToast(style: .success, message: "上下文与等待策略已更新")
            return true
        } catch {
            errorMessage = "保存上下文窗口设置失败: \(error.localizedDescription)"
            sheetErrorMessage = "保存上下文窗口设置失败: \(error.localizedDescription)"
            return false
        }
    }

    func openSettings() {
        sheetErrorMessage = nil
        lastStorageGCMessage = nil
        showSettings = true
    }

    // MARK: - Storage GC Policy & Cache Management

    func loadStorageGCStatus() async {
        isLoadingStorageGC = true
        defer { isLoadingStorageGC = false }
        localClientCacheStats = await conversationCache.clientCacheStats()
        guard let api else { return }
        do {
            let status = try await api.getStorageGCStatus()
            storageGCStatus = status
            storageGCPolicy = status.policy
        } catch {
            sheetErrorMessage = "读取缓存与清理状态失败: \(error.localizedDescription)"
        }
    }

    @discardableResult
    func saveStorageGCPolicy(_ policy: StorageGCPolicyModel) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingStorageGCPolicy = true
        sheetErrorMessage = nil
        defer { isSavingStorageGCPolicy = false }
        do {
            let updated = try await api.updateStorageGCPolicy(policy)
            storageGCPolicy = updated
            await loadStorageGCStatus()
            lastStorageGCIsError = false
            lastStorageGCMessage = updated.enabled
                ? "清理策略已生效：每 \(Self.formatIntervalMinutes(updated.intervalMinutes)) 巡检一次"
                : "清理策略已保存（已暂停后台自动清理）"
            showToast(style: .success, message: "缓存清理策略已保存")
            return true
        } catch {
            lastStorageGCIsError = true
            lastStorageGCMessage = "保存清理策略失败: \(error.localizedDescription)"
            sheetErrorMessage = lastStorageGCMessage
            return false
        }
    }

    @discardableResult
    func runStorageGC(request: StorageGCRunRequestModel) async -> StorageGCStatsModel? {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return nil
        }
        isRunningStorageGC = true
        sheetErrorMessage = nil
        defer { isRunningStorageGC = false }
        do {
            let resp = try await api.runStorageGC(request)
            let stats = resp.stats
            await loadStorageGCStatus()
            let freedText = ByteCountFormatter.string(fromByteCount: stats.bytesFreed, countStyle: .file)
            let summary: String
            if stats.totalItemsRemoved == 0 && stats.emptyDirsRemoved == 0 {
                summary = request.forceAll
                    ? "清理完成：当前没有可释放的沙箱或冗余附件（运行中的 QA 沙箱已自动保护）"
                    : "清理完成：当前没有超过保留期的沙箱或冗余附件"
            } else {
                var parts: [String] = []
                if stats.sandboxDirsRemoved > 0 { parts.append("沙箱 \(stats.sandboxDirsRemoved) 个") }
                if stats.unboundAttachments > 0 { parts.append("未绑定附件 \(stats.unboundAttachments) 个") }
                if stats.deletedConversationAttachments > 0 { parts.append("已删会话附件 \(stats.deletedConversationAttachments) 个") }
                if stats.orphanTempFilesRemoved > 0 { parts.append("临时残片 \(stats.orphanTempFilesRemoved) 个") }
                if stats.emptyDirsRemoved > 0 { parts.append("空目录 \(stats.emptyDirsRemoved) 个") }
                summary = "已清理 \(parts.joined(separator: "、"))，释放 \(freedText)"
            }
            lastStorageGCIsError = false
            lastStorageGCMessage = summary
            showToast(style: .success, message: summary)
            return stats
        } catch {
            lastStorageGCIsError = true
            lastStorageGCMessage = "手动清理失败: \(error.localizedDescription)"
            sheetErrorMessage = lastStorageGCMessage
            return nil
        }
    }

    func clearLocalClientCache() async {
        let activeID = currentConversation?.id
        let result = await conversationCache.clearAll(keepingConversationID: activeID)
        MessageRenderCache.shared.clearAll()
        AttachmentFileService.shared.clearCache()
        localClientCacheStats = await conversationCache.clientCacheStats()
        let freedText = ByteCountFormatter.string(fromByteCount: result.bytesFreed, countStyle: .file)
        let msg = result.removedFiles > 0
            ? "已清空客户端本地缓存（删除 \(result.removedFiles) 个对话快照并重置内存渲染缓存，释放 \(freedText)）"
            : "已重置客户端内存与渲染缓存（磁盘无残留快照）"
        lastStorageGCIsError = false
        lastStorageGCMessage = msg
        showToast(style: .success, message: "客户端本地缓存已清空")
    }

    private static func formatIntervalMinutes(_ minutes: Int) -> String {
        if minutes >= 60 && minutes % 60 == 0 {
            return "\(minutes / 60) 小时"
        }
        return "\(minutes) 分钟"
    }

    // MARK: - Scheduled Agents (定时 Agent)

    func hasActiveScheduledTask(forAgentID agentID: String) -> Bool {
        scheduledAgentTasks.contains { $0.agentID == agentID && $0.enabled }
    }

    var builtInSandboxCleanupTask: ScheduledAgentTaskModel? {
        scheduledAgentTasks.first(where: { $0.presetKey == "builtin_sandbox_cache_cleanup" || $0.isSandboxCleanup })
    }

    func openScheduledAgentsManager() {
        sheetErrorMessage = nil
        showScheduledAgentsSheet = true
        Task {
            await refreshScheduledAgents()
            await refreshScheduledAgentRuns()
        }
    }

    func refreshScheduledAgents() async {
        guard let api else { return }
        isLoadingScheduledAgents = true
        defer { isLoadingScheduledAgents = false }
        do {
            let resp = try await api.listScheduledAgentTasks()
            scheduledAgentTasks = resp.items
            runningScheduledTaskIDs = Set(resp.runningIDs)
        } catch {
            if showScheduledAgentsSheet {
                sheetErrorMessage = "加载定时 Agent 列表失败: \(error.localizedDescription)"
            }
        }
    }

    func refreshScheduledAgentRuns(taskID: String? = nil) async {
        guard let api else { return }
        do {
            scheduledAgentRuns = try await api.listScheduledAgentRuns(taskID: taskID, limit: 50)
        } catch {
            if showScheduledAgentsSheet {
                sheetErrorMessage = "加载定时任务执行记录失败: \(error.localizedDescription)"
            }
        }
    }

    @discardableResult
    func ensureSandboxCleanerScheduledAgent() async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingScheduledTask = true
        sheetErrorMessage = nil
        defer { isSavingScheduledTask = false }
        do {
            let res = try await api.ensureSandboxCleanerScheduledAgent()
            await refreshAgents()
            await refreshGroups()
            await refreshScheduledAgents()
            let msg: String
            if res.createdAgent || res.createdTask {
                msg = "已就绪「沙箱清理定时 Agent」与定时清理任务"
            } else {
                msg = "「沙箱清理定时 Agent」已存在并运行中"
            }
            showToast(style: .success, message: msg)
            return true
        } catch {
            sheetErrorMessage = "创建沙箱清理定时 Agent 失败: \(error.localizedDescription)"
            return false
        }
    }

    @discardableResult
    func createScheduledAgentTask(_ req: CreateScheduledAgentTaskRequestModel) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingScheduledTask = true
        sheetErrorMessage = nil
        defer { isSavingScheduledTask = false }
        do {
            _ = try await api.createScheduledAgentTask(req)
            await refreshScheduledAgents()
            showToast(style: .success, message: "定时任务「\(req.name)」已创建")
            return true
        } catch {
            sheetErrorMessage = "创建定时任务失败: \(error.localizedDescription)"
            return false
        }
    }

    @discardableResult
    func updateScheduledAgentTask(id: String, _ req: UpdateScheduledAgentTaskRequestModel) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isSavingScheduledTask = true
        sheetErrorMessage = nil
        defer { isSavingScheduledTask = false }
        do {
            let updated = try await api.updateScheduledAgentTask(id: id, req)
            if let idx = scheduledAgentTasks.firstIndex(where: { $0.id == updated.id }) {
                scheduledAgentTasks[idx] = updated
            } else {
                await refreshScheduledAgents()
            }
            showToast(style: .success, message: "定时任务「\(updated.name)」配置已更新")
            return true
        } catch {
            sheetErrorMessage = "更新定时任务失败: \(error.localizedDescription)"
            return false
        }
    }

    func toggleScheduledAgentTask(_ task: ScheduledAgentTaskModel, enabled: Bool) async {
        _ = await updateScheduledAgentTask(
            id: task.id,
            UpdateScheduledAgentTaskRequestModel(enabled: enabled)
        )
    }

    func deleteScheduledAgentTask(_ task: ScheduledAgentTaskModel) async {
        guard let api else { return }
        sheetErrorMessage = nil
        do {
            try await api.deleteScheduledAgentTask(id: task.id)
            scheduledAgentTasks.removeAll { $0.id == task.id }
            scheduledAgentRuns.removeAll { $0.taskID == task.id }
            showToast(style: .info, message: "已删除定时任务「\(task.name)」")
        } catch {
            sheetErrorMessage = "删除定时任务失败: \(error.localizedDescription)"
        }
    }

    @discardableResult
    func runScheduledAgentTaskNow(_ task: ScheduledAgentTaskModel) async -> ScheduledAgentRunModel? {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return nil
        }
        runningScheduledTaskIDs.insert(task.id)
        sheetErrorMessage = nil
        defer { runningScheduledTaskIDs.remove(task.id) }
        do {
            let resp = try await api.runScheduledAgentTaskNow(id: task.id)
            if let idx = scheduledAgentTasks.firstIndex(where: { $0.id == resp.task.id }) {
                scheduledAgentTasks[idx] = resp.task
            } else {
                scheduledAgentTasks.append(resp.task)
            }
            if !scheduledAgentRuns.contains(where: { $0.id == resp.run.id }) {
                scheduledAgentRuns.insert(resp.run, at: 0)
            }
            if resp.task.isSandboxCleanup {
                await loadStorageGCStatus()
            }
            showToast(
                style: resp.run.status == "failed" ? .error : .success,
                message: resp.run.summary.isEmpty ? "定时任务执行完成" : resp.run.summary
            )
            return resp.run
        } catch {
            sheetErrorMessage = "立即执行定时任务失败: \(error.localizedDescription)"
            return nil
        }
    }

    private func handleScheduledAgentRunCompleted(_ env: StreamEnvelope) {
        if let updatedTask = env.data?.scheduledTask {
            runningScheduledTaskIDs.remove(updatedTask.id)
            if let idx = scheduledAgentTasks.firstIndex(where: { $0.id == updatedTask.id }) {
                scheduledAgentTasks[idx] = updatedTask
            } else {
                scheduledAgentTasks.append(updatedTask)
            }
        }
        if let newRun = env.data?.scheduledRun {
            if !scheduledAgentRuns.contains(where: { $0.id == newRun.id }) {
                scheduledAgentRuns.insert(newRun, at: 0)
                if scheduledAgentRuns.count > 80 {
                    scheduledAgentRuns = Array(scheduledAgentRuns.prefix(80))
                }
            }
        }
        if let postedMsg = env.data?.scheduledMessage {
            if currentConversation?.id == postedMsg.conversationID && !hasMoreNewerMessages {
                if !messages.contains(where: { $0.id == postedMsg.id }) {
                    messages.append(postedMsg)
                    totalConversationMessages = max(totalConversationMessages + 1, messages.count)
                    persistCurrentConversationToCache(persistToDisk: true)
                }
            } else {
                conversationCache.appendBackgroundCompletedMessage(postedMsg)
            }
        }
        if showSettings {
            Task { await loadStorageGCStatus() }
        }
    }

    func switchToMockProvider() async {
        llmProvider = "mock"
        llmBaseURL = ""
        llmModel = ""
        llmAPIKeyInput = ""
        _ = await saveSettings(closeSheet: false)
    }

    // MARK: - Global Skills

    func refreshGlobalSkills(forceRescan: Bool = false) async {
        guard let api else { return }
        isLoadingGlobalSkills = true
        defer { isLoadingGlobalSkills = false }
        do {
            let resp = forceRescan ? try await api.refreshGlobalSkills() : try await api.listGlobalSkills()
            applyGlobalSkillsResponse(
                skillsDir: resp.skillsDir,
                defaultDir: resp.defaultSkillsDir,
                agDir: resp.antigravitySkillsDir,
                agAvailable: resp.antigravityAvailable,
                items: resp.items
            )
            if forceRescan {
                showToast(style: .success, message: "已刷新全局 Skills（共 \(resp.count) 个）")
            }
        } catch {
            if forceRescan {
                sheetErrorMessage = "刷新全局 Skills 失败: \(error.localizedDescription)"
            }
        }
    }

    func fetchGlobalSkillDetail(id: String) async throws -> GlobalSkillDetailModel {
        guard let api else { throw URLError(.cannotConnectToHost) }
        return try await api.getGlobalSkillDetail(id: id)
    }

    @discardableResult
    func updateGlobalSkillsDir(_ skillsDir: String) async -> Bool {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return false
        }
        isLoadingGlobalSkills = true
        sheetErrorMessage = nil
        defer { isLoadingGlobalSkills = false }
        do {
            let resp = try await api.updateGlobalSkillsDir(skillsDir)
            applyGlobalSkillsResponse(
                skillsDir: resp.skillsDir,
                defaultDir: resp.defaultSkillsDir,
                agDir: resp.antigravitySkillsDir,
                agAvailable: resp.antigravityAvailable,
                items: resp.items
            )
            showToast(style: .success, message: "已更新全局 Skills 目录（扫描到 \(resp.count) 个技能）")
            return true
        } catch {
            sheetErrorMessage = "更新全局 Skills 目录失败: \(error.localizedDescription)"
            return false
        }
    }

    @discardableResult
    func syncGlobalSkillsFromAntigravity(overwrite: Bool = false, exclude: [String] = ["design-taste-frontend"]) async -> GlobalSkillsSyncResultModel? {
        guard let api else {
            sheetErrorMessage = "后端尚未连接，请稍后重试"
            return nil
        }
        isSyncingGlobalSkills = true
        sheetErrorMessage = nil
        defer { isSyncingGlobalSkills = false }
        do {
            let resp = try await api.syncGlobalSkills(sourceDir: "", overwrite: overwrite, exclude: exclude)
            applyGlobalSkillsResponse(
                skillsDir: resp.skillsDir,
                defaultDir: resp.defaultSkillsDir,
                agDir: resp.antigravitySkillsDir,
                agAvailable: resp.antigravityAvailable,
                items: resp.items
            )
            let importedCount = resp.result.imported.count
            let skippedCount = resp.result.skipped.count
            showToast(
                style: .success,
                message: "同步完成：新增 \(importedCount) 个，跳过已存在 \(skippedCount) 个（当前共 \(resp.count) 个）"
            )
            return resp.result
        } catch {
            sheetErrorMessage = "从 Antigravity 同步 Skills 失败: \(error.localizedDescription)"
            return nil
        }
    }

    private func applyGlobalSkillsResponse(
        skillsDir: String,
        defaultDir: String,
        agDir: String,
        agAvailable: Bool,
        items: [GlobalSkillModel]
    ) {
        globalSkillsDir = skillsDir
        defaultGlobalSkillsDir = defaultDir
        antigravitySkillsDir = agDir
        antigravitySkillsAvailable = agAvailable
        globalSkills = items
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
            if let v = s.contextMaxTokens, v >= 16_000 {
                contextMaxTokens = min(2_000_000, v)
            }
            if let v = s.contextSummaryThreshold, v >= 4 {
                contextSummaryThreshold = v
            }
            if let v = s.contextCharThreshold, v >= 2000 {
                contextCharThreshold = v
            }
            if let v = s.contextKeepRecentWindow, v >= 2 {
                contextKeepRecentWindow = min(v, max(2, contextSummaryThreshold - 1))
            }
            if let v = s.agentWaitTimeoutSec, v >= 60 {
                agentWaitTimeoutSec = v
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
                apiKey: llmAPIKeyInput,
                contextMaxTokens: contextMaxTokens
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
            isLocatingHistoryMessage = true
            let startedAt = ContinuousClock.now
            defer {
                if self.currentConversation?.id == convID {
                    self.isLocatingHistoryMessage = false
                }
            }
            let existingTail: [MessageModel]? = hasMoreNewerMessages
                ? conversationCache.memoryEntry(for: convID)?.latestTailMessages
                : messages
            if let aroundPage = try? await api.listMessagesPage(conversationID: convID, limit: initialPageSize, aroundMessageID: messageID),
               !aroundPage.items.isEmpty {
                let elapsed = startedAt.duration(to: ContinuousClock.now)
                if elapsed < .milliseconds(200) {
                    try? await Task.sleep(for: .milliseconds(200) - elapsed)
                }
                guard currentConversation?.id == convID else { return }
                messages = aroundPage.items
                hasMoreOlderMessages = aroundPage.hasMoreBefore
                hasMoreNewerMessages = aroundPage.hasMoreAfter
                olderHistoryError = nil
                newerHistoryError = nil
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
        guard currentConversation?.id == convID else { return }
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
            try? await Task.sleep(for: .milliseconds(1600))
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
        pendingLiveTokenUpdatedAt[callID] = Date()
        scheduleDeltaFlush()
    }

    private func handleCommittedTokenUsageEvent(_ env: StreamEnvelope) {
        guard let data = env.data else { return }
        if let callID = data.callID, !callID.isEmpty {
            pendingLiveTokenCalls.removeValue(forKey: callID)
            pendingLiveTokenUpdatedAt.removeValue(forKey: callID)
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
                    createdAt: Self.iso8601Formatter.string(from: Date())
                )
                recentTokenRecords.insert(rec, at: 0)
                if recentTokenRecords.count > 100 {
                    recentTokenRecords = Array(recentTokenRecords.prefix(100))
                }
            }
        }
    }

    private func clearLiveTokenCalls(messageID: String) {
        pendingLiveTokenCalls = pendingLiveTokenCalls.filter { $0.value.messageID != messageID }
        pendingLiveTokenUpdatedAt = pendingLiveTokenUpdatedAt.filter { callID, _ in
            pendingLiveTokenCalls[callID] != nil
        }
        liveTokenCallsByID = liveTokenCallsByID.filter { $0.value.messageID != messageID }
    }

    private func clearLiveTokenCalls(conversationID: String) {
        pendingLiveTokenCalls = pendingLiveTokenCalls.filter { $0.value.conversationID != conversationID }
        pendingLiveTokenUpdatedAt = pendingLiveTokenUpdatedAt.filter { callID, _ in
            pendingLiveTokenCalls[callID] != nil
        }
        liveTokenCallsByID = liveTokenCallsByID.filter { $0.value.conversationID != conversationID }
    }

    private static let iso8601Formatter = ISO8601DateFormatter()
    private static let localDayFormatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = .current
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }()

    static func localTodayKey() -> String {
        localDayFormatter.string(from: Date())
    }

    // MARK: - Real-Time Per-Agent Processing Timings, Global Progress & Completion Alerts

    func conversationTypeString(for conversationID: String) -> String {
        if currentConversation?.id == conversationID, let conv = currentConversation {
            return conv.type
        }
        if let conv = allConversationsByID[conversationID] {
            return conv.type
        }
        if let stats = conversationUsageByID[conversationID], !stats.conversationType.isEmpty {
            return stats.conversationType
        }
        return "direct"
    }

    private func isGroupConversation(_ conversationID: String) -> Bool {
        conversationTypeString(for: conversationID) == "group"
    }

    private func currentOrNewRoundID(for conversationID: String) -> String {
        if let existing = activeRoundIDByConversationID[conversationID], !existing.isEmpty {
            return existing
        }
        let fresh = "round_\(UUID().uuidString.prefix(10))"
        activeRoundIDByConversationID[conversationID] = fresh
        return fresh
    }

    func scheduleTaskRunsHydration(for conversationID: String) {
        guard let api else { return }
        runsHydrationTask?.cancel()
        runsHydrationTask = Task { [weak self] in
            guard let self else { return }
            guard let runs = try? await api.listTaskRuns(conversationID: conversationID, limit: 60) else { return }
            guard !Task.isCancelled else { return }
            self.mergeHistoricalTaskRuns(conversationID: conversationID, runs: runs)
        }
    }

    private func mergeHistoricalTaskRuns(conversationID: String, runs: [TaskRunModel]) {
        guard !runs.isEmpty else { return }
        let convTitle = conversationTitle(for: conversationID)
        let convType = conversationTypeString(for: conversationID)
        var list = taskTimingsByConversationID[conversationID] ?? []
        var byMsgID: [String: Int] = [:]
        for (i, item) in list.enumerated() {
            byMsgID[item.messageID] = i
        }

        var latencyByMsgID: [String: Int64] = [:]
        // Backend returns runs sorted started_at DESC; iterate reversed so list stays chronological ASC.
        for run in runs.reversed() {
            guard !run.messageID.isEmpty, !run.agentID.isEmpty else { continue }
            if run.latencyMS > 0 {
                latencyByMsgID[run.messageID] = run.latencyMS
            }
            let status = AgentTaskStatus.fromBackendStatus(run.status)
            let started = TaskDurationFormatter.parseISODate(run.startedAt) ?? Date()
            let finished = TaskDurationFormatter.parseISODate(run.finishedAt)
                ?? (status.isActive ? nil : started.addingTimeInterval(Double(max(0, run.latencyMS)) / 1000.0))

            if let existingIdx = byMsgID[run.messageID] {
                // Never overwrite an actively ticking live record with stale historical snapshot.
                if list[existingIdx].status.isActive {
                    continue
                }
                if list[existingIdx].reportedLatencyMS == nil && run.latencyMS > 0 {
                    list[existingIdx].reportedLatencyMS = run.latencyMS
                }
                if list[existingIdx].finishedAt == nil {
                    list[existingIdx].finishedAt = finished
                }
                continue
            }

            let record = AgentTaskTimingRecord(
                id: run.messageID,
                conversationID: conversationID,
                conversationTitle: convTitle,
                conversationType: convType,
                messageID: run.messageID,
                taskRunID: run.id,
                agentID: run.agentID,
                agentName: agentName(for: run.agentID),
                agentAvatar: agentAvatar(for: run.agentID),
                roundID: "hist_\(run.id)",
                startedAt: started,
                finishedAt: finished,
                reportedLatencyMS: run.latencyMS > 0 ? run.latencyMS : nil,
                status: status,
                currentActivity: nil,
                outputChars: 0,
                toolStepCount: 0,
                completedToolSteps: 0,
                errorMessage: nil
            )
            byMsgID[run.messageID] = list.count
            list.append(record)
        }

        if list.count > 120 {
            list = Array(list.suffix(120))
        }
        if taskTimingsByConversationID[conversationID] != list {
            taskTimingsByConversationID[conversationID] = list
        }

        // Backfill missing latencyMS on already-loaded messages of the active conversation.
        if currentConversation?.id == conversationID && !latencyByMsgID.isEmpty {
            var updatedMsgs = messages
            var changed = false
            for idx in updatedMsgs.indices {
                if updatedMsgs[idx].latencyMS == nil,
                   let ms = latencyByMsgID[updatedMsgs[idx].id], ms > 0 {
                    updatedMsgs[idx].latencyMS = ms
                    changed = true
                }
            }
            if changed {
                messages = updatedMsgs
            }
        }
    }

    private func recordTasksEnqueued(conversation: ConversationModel, refs: [AgentRunRef]) {
        guard !refs.isEmpty else { return }
        let convID = conversation.id
        let roundID = currentOrNewRoundID(for: convID)
        let now = Date()
        var list = taskTimingsByConversationID[convID] ?? []

        for ref in refs {
            let msg = ref.message
            let agentID = msg.senderAgentID ?? ""
            guard !msg.id.isEmpty, !agentID.isEmpty else { continue }
            if let idx = list.firstIndex(where: { $0.messageID == msg.id }) {
                if list[idx].taskRunID == nil {
                    list[idx].taskRunID = ref.taskRunID
                }
                list[idx].roundID = roundID
            } else {
                let initialStatus: AgentTaskStatus = (msg.status == "streaming") ? .running : .pending
                let waitingLabel = (conversation.isGroup && conversation.groupMode == "round_robin")
                    ? "等待上一成员回答中"
                    : "排队等待…"
                list.append(AgentTaskTimingRecord(
                    id: msg.id,
                    conversationID: convID,
                    conversationTitle: conversation.title,
                    conversationType: conversation.type,
                    messageID: msg.id,
                    taskRunID: ref.taskRunID,
                    agentID: agentID,
                    agentName: agentName(for: agentID),
                    agentAvatar: agentAvatar(for: agentID),
                    roundID: roundID,
                    startedAt: now,
                    finishedAt: nil,
                    reportedLatencyMS: nil,
                    status: initialStatus,
                    currentActivity: initialStatus == .pending ? waitingLabel : "思考中…",
                    outputChars: 0,
                    toolStepCount: 0,
                    completedToolSteps: 0,
                    errorMessage: nil
                ))
            }
        }
        taskTimingsByConversationID[convID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskStart(
        conversationID: String,
        messageID: String,
        agentID: String?,
        taskRunID: String?,
        startedAt: Date
    ) {
        let resolvedAgentID = agentID ?? ""
        let roundID = currentOrNewRoundID(for: conversationID)
        var list = taskTimingsByConversationID[conversationID] ?? []
        let now = Date()
        // Clamp clock skew if backend timestamp differs slightly.
        let safeStart = abs(now.timeIntervalSince(startedAt)) < 600 ? startedAt : now

        if let idx = list.firstIndex(where: { $0.messageID == messageID }) {
            list[idx].status = .running
            list[idx].startedAt = safeStart
            list[idx].finishedAt = nil
            list[idx].reportedLatencyMS = nil
            list[idx].currentActivity = "思考中…"
            if let taskRunID, !taskRunID.isEmpty {
                list[idx].taskRunID = taskRunID
            }
            if !resolvedAgentID.isEmpty {
                list[idx].agentName = agentName(for: resolvedAgentID)
                list[idx].agentAvatar = agentAvatar(for: resolvedAgentID)
            }
        } else {
            list.append(AgentTaskTimingRecord(
                id: messageID,
                conversationID: conversationID,
                conversationTitle: conversationTitle(for: conversationID),
                conversationType: conversationTypeString(for: conversationID),
                messageID: messageID,
                taskRunID: taskRunID,
                agentID: resolvedAgentID,
                agentName: agentName(for: resolvedAgentID),
                agentAvatar: agentAvatar(for: resolvedAgentID),
                roundID: roundID,
                startedAt: safeStart,
                finishedAt: nil,
                reportedLatencyMS: nil,
                status: .running,
                currentActivity: "思考中…",
                outputChars: 0,
                toolStepCount: 0,
                completedToolSteps: 0,
                errorMessage: nil
            ))
        }
        taskTimingsByConversationID[conversationID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskDeltaChars(conversationID: String, messageID: String, agentID: String?, addedChars: Int) {
        guard addedChars > 0 else { return }
        guard var list = taskTimingsByConversationID[conversationID],
              let idx = list.firstIndex(where: { $0.messageID == messageID }) else {
            return
        }
        bufferedDeltaCharsByMessageID[messageID, default: 0] += addedChars
        let needsStatusUpdate = list[idx].status == .pending
            || list[idx].currentActivity == nil
            || list[idx].currentActivity == "排队等待…"
            || list[idx].currentActivity == "等待上一成员回答中"
            || list[idx].currentActivity == "思考中…"
        let now = Date()
        let lastPublish = lastDeltaCharsPublishByMessageID[messageID] ?? .distantPast
        // Throttle outputChars-only @Published mutations to avoid thrashing SwiftUI views on every 50ms background delta.
        guard needsStatusUpdate || now.timeIntervalSince(lastPublish) >= 0.5 else {
            return
        }
        let pendingChars = bufferedDeltaCharsByMessageID.removeValue(forKey: messageID) ?? 0
        lastDeltaCharsPublishByMessageID[messageID] = now
        list[idx].outputChars += pendingChars
        if list[idx].status == .pending {
            list[idx].status = .running
        }
        if list[idx].currentActivity == nil || list[idx].currentActivity == "排队等待…" || list[idx].currentActivity == "等待上一成员回答中" || list[idx].currentActivity == "思考中…" {
            list[idx].currentActivity = "正在输出…"
        }
        taskTimingsByConversationID[conversationID] = list
    }

    private func recordTaskToolEvent(
        conversationID: String,
        messageID: String,
        agentID: String?,
        event: HarnessToolEvent
    ) {
        if taskTimingsByConversationID[conversationID]?.contains(where: { $0.messageID == messageID }) != true {
            recordTaskStart(conversationID: conversationID, messageID: messageID, agentID: agentID, taskRunID: nil, startedAt: Date())
        }
        guard var list = taskTimingsByConversationID[conversationID],
              let idx = list.firstIndex(where: { $0.messageID == messageID }) else {
            return
        }
        list[idx].toolStepCount = max(list[idx].toolStepCount, event.stepIndex)
        let st = event.status
        if st == "awaiting_approval" {
            list[idx].status = .awaitingApproval
            list[idx].currentActivity = "待确认：\(event.displayName)"
        } else if st == "running" {
            list[idx].status = .running
            list[idx].currentActivity = "工具：\(event.displayName)"
        } else {
            if st == "completed" {
                list[idx].completedToolSteps = max(list[idx].completedToolSteps, event.stepIndex)
            }
            if list[idx].status == .awaitingApproval {
                list[idx].status = .running
            }
            list[idx].currentActivity = "已完成：\(event.displayName)"
        }
        taskTimingsByConversationID[conversationID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskGovernanceEvent(
        conversationID: String,
        messageID: String,
        agentID: String?,
        event: QAGovernanceEventModel
    ) {
        if taskTimingsByConversationID[conversationID]?.contains(where: { $0.messageID == messageID }) != true {
            recordTaskStart(conversationID: conversationID, messageID: messageID, agentID: agentID, taskRunID: nil, startedAt: Date())
        }
        guard var list = taskTimingsByConversationID[conversationID],
              let idx = list.firstIndex(where: { $0.messageID == messageID }) else {
            return
        }
        if let stage = event.stageName, !stage.isEmpty {
            list[idx].currentActivity = "阶段：\(stage)"
        } else if let summary = event.summary, !summary.isEmpty {
            list[idx].currentActivity = summary
        }
        taskTimingsByConversationID[conversationID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskPending(
        conversationID: String,
        messageID: String,
        agentID: String?,
        taskRunID: String?
    ) {
        let resolvedAgentID = agentID ?? ""
        let roundID = currentOrNewRoundID(for: conversationID)
        var list = taskTimingsByConversationID[conversationID] ?? []
        let conv = (currentConversation?.id == conversationID) ? currentConversation : allConversationsByID[conversationID]
        let waitingLabel = (conv?.isGroup == true && conv?.groupMode == "round_robin")
            ? "等待上一成员回答中"
            : "排队等待…"

        if let idx = list.firstIndex(where: { $0.messageID == messageID }) {
            list[idx].status = .pending
            list[idx].currentActivity = waitingLabel
            if let taskRunID, !taskRunID.isEmpty {
                list[idx].taskRunID = taskRunID
            }
        } else {
            list.append(AgentTaskTimingRecord(
                id: messageID,
                conversationID: conversationID,
                conversationTitle: conversationTitle(for: conversationID),
                conversationType: conversationTypeString(for: conversationID),
                messageID: messageID,
                taskRunID: taskRunID,
                agentID: resolvedAgentID,
                agentName: agentName(for: resolvedAgentID),
                agentAvatar: agentAvatar(for: resolvedAgentID),
                roundID: roundID,
                startedAt: Date(),
                finishedAt: nil,
                reportedLatencyMS: nil,
                status: .pending,
                currentActivity: waitingLabel,
                outputChars: 0,
                toolStepCount: 0,
                completedToolSteps: 0,
                errorMessage: nil
            ))
        }
        taskTimingsByConversationID[conversationID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskStatusUpdate(conversationID: String, messageID: String, status: AgentTaskStatus) {
        guard var list = taskTimingsByConversationID[conversationID],
              let idx = list.firstIndex(where: { $0.messageID == messageID }) else {
            return
        }
        list[idx].status = status
        if !status.isActive && list[idx].finishedAt == nil {
            list[idx].finishedAt = Date()
        }
        taskTimingsByConversationID[conversationID] = list
        notifyGlobalTaskProgressChanged()
    }

    private func recordTaskFinished(
        conversationID: String,
        messageID: String,
        agentID: String?,
        status: AgentTaskStatus,
        latencyMS: Int64?,
        errorMessage: String?
    ) {
        let now = Date()
        let roundID: String
        let remainingChars = bufferedDeltaCharsByMessageID.removeValue(forKey: messageID) ?? 0
        lastDeltaCharsPublishByMessageID.removeValue(forKey: messageID)
        var list = taskTimingsByConversationID[conversationID] ?? []

        if let idx = list.firstIndex(where: { $0.messageID == messageID }) {
            list[idx].outputChars += remainingChars
            list[idx].status = status
            list[idx].finishedAt = now
            if let latencyMS, latencyMS > 0 {
                list[idx].reportedLatencyMS = latencyMS
            }
            list[idx].errorMessage = errorMessage
            list[idx].currentActivity = nil
            roundID = list[idx].roundID
        } else {
            let resolvedAgentID = agentID ?? ""
            let fallbackStart = (latencyMS ?? 0) > 0
                ? now.addingTimeInterval(-Double(latencyMS!) / 1000.0)
                : now
            roundID = currentOrNewRoundID(for: conversationID)
            list.append(AgentTaskTimingRecord(
                id: messageID,
                conversationID: conversationID,
                conversationTitle: conversationTitle(for: conversationID),
                conversationType: conversationTypeString(for: conversationID),
                messageID: messageID,
                taskRunID: nil,
                agentID: resolvedAgentID,
                agentName: agentName(for: resolvedAgentID),
                agentAvatar: agentAvatar(for: resolvedAgentID),
                roundID: roundID,
                startedAt: fallbackStart,
                finishedAt: now,
                reportedLatencyMS: (latencyMS ?? 0) > 0 ? latencyMS : nil,
                status: status,
                currentActivity: nil,
                outputChars: 0,
                toolStepCount: 0,
                completedToolSteps: 0,
                errorMessage: errorMessage
            ))
        }
        taskTimingsByConversationID[conversationID] = list

        // Direct 1-on-1 conversations do not emit `round.done`; complete the round right here.
        let isGroup = isGroupConversation(conversationID)
        let remainingActiveInConv = list.contains { $0.roundID == roundID && $0.status.isActive }
        if !isGroup && !remainingActiveInConv {
            activeRoundIDByConversationID.removeValue(forKey: conversationID)
            streamingConversationIDs.remove(conversationID)
            awaitingApprovalConversationIDs.remove(conversationID)
            if status != .canceled {
                emitRoundCompletionNotification(conversationID: conversationID, roundID: roundID)
            }
        }
        notifyGlobalTaskProgressChanged()
    }

    private func recordRoundDone(conversationID: String, canceled: Bool) {
        let now = Date()
        let activeRoundID = activeRoundIDByConversationID.removeValue(forKey: conversationID)
        if var list = taskTimingsByConversationID[conversationID] {
            var changed = false
            for idx in list.indices where list[idx].status.isActive {
                if activeRoundID == nil || list[idx].roundID == activeRoundID {
                    list[idx].status = canceled ? .canceled : .completed
                    list[idx].finishedAt = now
                    list[idx].currentActivity = nil
                    changed = true
                }
            }
            if changed {
                taskTimingsByConversationID[conversationID] = list
            }
        }

        let resolvedRoundID = activeRoundID ?? taskTimingsByConversationID[conversationID]?.last?.roundID
        if !canceled, let roundID = resolvedRoundID {
            emitRoundCompletionNotification(conversationID: conversationID, roundID: roundID)
        }
        notifyGlobalTaskProgressChanged()
    }

    private func markConversationTasksCanceled(conversationID: String) {
        let now = Date()
        activeRoundIDByConversationID.removeValue(forKey: conversationID)
        guard var list = taskTimingsByConversationID[conversationID] else { return }
        var changed = false
        for idx in list.indices where list[idx].status.isActive {
            list[idx].status = .canceled
            list[idx].finishedAt = now
            list[idx].currentActivity = nil
            changed = true
        }
        if changed {
            taskTimingsByConversationID[conversationID] = list
        }
    }

    private func clearTimingsForConversation(_ conversationID: String) {
        activeRoundIDByConversationID.removeValue(forKey: conversationID)
        if let existing = taskTimingsByConversationID.removeValue(forKey: conversationID) {
            for rec in existing {
                bufferedDeltaCharsByMessageID.removeValue(forKey: rec.messageID)
                lastDeltaCharsPublishByMessageID.removeValue(forKey: rec.messageID)
            }
        }
        notifyGlobalTaskProgressChanged()
    }

    private func markApprovalNotified(_ key: String) -> Bool {
        guard !key.isEmpty else { return true }
        guard notifiedApprovalKeys.insert(key).inserted else { return false }
        notifiedApprovalOrder.append(key)
        if notifiedApprovalOrder.count > 300 {
            let excess = notifiedApprovalOrder.count - 150
            for old in notifiedApprovalOrder.prefix(excess) {
                notifiedApprovalKeys.remove(old)
            }
            notifiedApprovalOrder.removeFirst(excess)
        }
        return true
    }

    private func approvalNotificationKey(for event: HarnessToolEvent) -> String? {
        let candidates = [event.approvalID, event.executionID, event.toolCallID]
        for candidate in candidates {
            if let trimmed = candidate?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
                return trimmed
            }
        }
        return nil
    }

    private func emitApprovalRequiredNotification(
        approvalID: String?,
        fallbackKey: String?,
        conversationID: String,
        agentID: String?,
        toolDisplayName: String
    ) {
        let trimmedApprovalID = approvalID?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let trimmedFallback = fallbackKey?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let dedupeKey = !trimmedApprovalID.isEmpty ? trimmedApprovalID : trimmedFallback
        guard markApprovalNotified(dedupeKey) else { return }

        let trimmedTool = toolDisplayName.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedToolLabel = trimmedTool.isEmpty ? "本机操作" : trimmedTool
        AccessibilityAnnouncer.announce("工具 \(resolvedToolLabel) 等待您的批准确认")
        notificationService.notifyApprovalRequired(
            approvalID: trimmedApprovalID.isEmpty ? nil : trimmedApprovalID,
            conversationID: conversationID,
            conversationTitle: conversationTitle(for: conversationID),
            conversationType: conversationTypeString(for: conversationID),
            agentName: agentName(for: agentID),
            toolDisplayName: resolvedToolLabel
        )
    }

    private func notifyNewlyDiscoveredApprovals(
        conversationID: String,
        previousMessages: [MessageModel],
        mergedMessages: [MessageModel]
    ) {
        var previousKeys = Set<String>()
        for msg in previousMessages where msg.isProcessing {
            for ev in msg.toolEvents where ev.status == "awaiting_approval" {
                if let key = approvalNotificationKey(for: ev) {
                    previousKeys.insert(key)
                }
            }
        }
        for msg in mergedMessages where msg.isProcessing {
            for ev in msg.toolEvents where ev.status == "awaiting_approval" {
                let key = approvalNotificationKey(for: ev)
                if let key, previousKeys.contains(key) {
                    continue
                }
                awaitingApprovalConversationIDs.insert(conversationID)
                let rawDisplay = ev.displayName.trimmingCharacters(in: .whitespacesAndNewlines)
                let rawTool = ev.toolName.trimmingCharacters(in: .whitespacesAndNewlines)
                let toolLabel = !rawDisplay.isEmpty ? rawDisplay : (!rawTool.isEmpty ? rawTool : "本机操作")
                let fallback = !ev.executionID.isEmpty ? ev.executionID : ev.toolCallID
                emitApprovalRequiredNotification(
                    approvalID: ev.approvalID,
                    fallbackKey: fallback,
                    conversationID: conversationID,
                    agentID: msg.senderAgentID,
                    toolDisplayName: toolLabel
                )
            }
        }
    }

    private func emitRoundCompletionNotification(conversationID: String, roundID: String) {
        guard !roundID.isEmpty, notifiedRoundIDs.insert(roundID).inserted else { return }
        // Keep dedupe set bounded.
        if notifiedRoundIDs.count > 200 {
            notifiedRoundIDs = Set(notifiedRoundIDs.suffix(80))
        }

        let roundRecords = (taskTimingsByConversationID[conversationID] ?? []).filter { $0.roundID == roundID }
        guard !roundRecords.isEmpty else { return }

        // If every task in the round was manually canceled, skip completion notification & chime.
        if roundRecords.allSatisfy({ $0.status == .canceled }) {
            return
        }

        let now = Date()
        let earliestStart = roundRecords.map(\.startedAt).min() ?? now
        let latestEnd = roundRecords.compactMap(\.finishedAt).max() ?? now
        let wallDuration = max(0, latestEnd.timeIntervalSince(earliestStart))
        let totalDuration: TimeInterval
        if roundRecords.count == 1, let single = roundRecords.first {
            totalDuration = single.elapsedSeconds(at: now)
        } else {
            totalDuration = max(wallDuration, roundRecords.map { $0.elapsedSeconds(at: now) }.max() ?? 0)
        }

        var uniqueAgentNames: [String] = []
        for rec in roundRecords {
            let name = rec.agentName.isEmpty ? agentName(for: rec.agentID) : rec.agentName
            if !name.isEmpty && !uniqueAgentNames.contains(name) {
                uniqueAgentNames.append(name)
            }
        }
        let failedCount = roundRecords.filter { $0.status == .failed }.count
        let succeeded = failedCount == 0

        let preview = completionPreviewText(conversationID: conversationID, roundRecords: roundRecords)
        let summary = TaskCompletionSummary(
            conversationID: conversationID,
            conversationTitle: conversationTitle(for: conversationID),
            conversationType: conversationTypeString(for: conversationID),
            agentNames: uniqueAgentNames,
            succeeded: succeeded,
            failedCount: failedCount,
            totalDurationSeconds: totalDuration,
            previewText: preview,
            completedAt: now
        )

        triggerCompletionFlash(summary)
        notificationService.notifyTaskCompleted(summary)
    }

    private func completionPreviewText(conversationID: String, roundRecords: [AgentTaskTimingRecord]) -> String {
        if let failed = roundRecords.first(where: { $0.status == .failed }),
           let err = failed.errorMessage, !err.isEmpty {
            return String(err.prefix(110))
        }
        let targetMsgIDs = Set(roundRecords.map(\.messageID))
        let candidateMessages: [MessageModel]
        if currentConversation?.id == conversationID {
            candidateMessages = messages
        } else if let cached = conversationCache.memoryEntry(for: conversationID) {
            candidateMessages = cached.latestTailMessages ?? cached.messages
        } else {
            candidateMessages = []
        }
        if let lastMsg = candidateMessages.last(where: { targetMsgIDs.contains($0.id) }) {
            let snippet = lastMsg.collapsedPreviewText
                .replacingOccurrences(of: "\n", with: " ")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if !snippet.isEmpty && snippet != "(无文本内容)" {
                return String(snippet.prefix(110))
            }
        }
        return ""
    }

    private func triggerCompletionFlash(_ summary: TaskCompletionSummary) {
        completionFlashClearTask?.cancel()
        latestCompletionFlash = summary
        notifyGlobalTaskProgressChanged()
        completionFlashClearTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(5))
            guard !Task.isCancelled, let self, self.latestCompletionFlash?.id == summary.id else { return }
            self.latestCompletionFlash = nil
            self.notifyGlobalTaskProgressChanged()
        }
    }

    private func notifyGlobalTaskProgressChanged() {
        onGlobalTaskProgressDidChange?()
    }

    func timingRecord(for messageID: String, in conversationID: String) -> AgentTaskTimingRecord? {
        taskTimingsByConversationID[conversationID]?.last(where: { $0.messageID == messageID })
    }

    func conversationAgentTimingItems(for conversation: ConversationModel) -> [ConversationAgentTimingItem] {
        let records = taskTimingsByConversationID[conversation.id] ?? []
        let activeRoundID = activeRoundIDByConversationID[conversation.id]

        // Collect all member agent IDs in stable display order, plus any agent seen in timing records.
        var orderedAgentIDs: [String] = []
        var seen = Set<String>()
        for memberID in conversation.memberAgentIDs {
            if !memberID.isEmpty && seen.insert(memberID).inserted {
                orderedAgentIDs.append(memberID)
            }
        }
        if orderedAgentIDs.isEmpty && !conversation.isGroup, let fallbackID = selectedAgentID, !fallbackID.isEmpty {
            if seen.insert(fallbackID).inserted {
                orderedAgentIDs.append(fallbackID)
            }
        }
        for rec in records where !rec.agentID.isEmpty {
            if seen.insert(rec.agentID).inserted {
                orderedAgentIDs.append(rec.agentID)
            }
        }

        return orderedAgentIDs.map { aid in
            let agentRecords = records.filter { $0.agentID == aid }
            // Prefer an active record, then any record in the active round, then most recent record.
            let latest: AgentTaskTimingRecord?
            if let active = agentRecords.last(where: { $0.status.isActive }) {
                latest = active
            } else if let activeRoundID, let inRound = agentRecords.last(where: { $0.roundID == activeRoundID }) {
                latest = inRound
            } else {
                latest = agentRecords.last
            }

            let completedRuns = agentRecords.filter { !$0.status.isActive && $0.status != .canceled }
            let avgDuration: TimeInterval?
            if !completedRuns.isEmpty {
                let sum = completedRuns.reduce(0.0) { $0 + $1.elapsedSeconds() }
                avgDuration = sum / Double(completedRuns.count)
            } else {
                avgDuration = nil
            }

            return ConversationAgentTimingItem(
                agentID: aid,
                agentName: agentName(for: aid),
                agentAvatar: agentAvatar(for: aid),
                isOrchestrator: agentIsOrchestrator(for: aid),
                latestRecord: latest,
                completedRunCount: completedRuns.count,
                averageDurationSeconds: avgDuration
            )
        }
    }

    func activeRoundSummary(for conversationID: String) -> (completed: Int, total: Int, earliestStart: Date, isActive: Bool)? {
        let records = taskTimingsByConversationID[conversationID] ?? []
        guard !records.isEmpty else { return nil }
        if let activeRoundID = activeRoundIDByConversationID[conversationID] {
            let roundItems = records.filter { $0.roundID == activeRoundID }
            guard !roundItems.isEmpty else { return nil }
            let done = roundItems.filter { !$0.status.isActive }.count
            let start = roundItems.map(\.startedAt).min() ?? Date()
            return (done, roundItems.count, start, roundItems.contains { $0.status.isActive })
        }
        // If no active round, summarize the latest multi-agent round if it had >1 agent.
        guard let lastRoundID = records.last?.roundID else { return nil }
        let lastRoundItems = records.filter { $0.roundID == lastRoundID }
        guard lastRoundItems.count > 1 else { return nil }
        let done = lastRoundItems.filter { !$0.status.isActive }.count
        let start = lastRoundItems.map(\.startedAt).min() ?? Date()
        return (done, lastRoundItems.count, start, false)
    }

    func globalTaskProgressSnapshot() -> GlobalTaskProgressSnapshot {
        var activeTasks: [AgentTaskTimingRecord] = []
        var activeRoundTasks: [AgentTaskTimingRecord] = []
        var runningCount = 0
        var awaitingCount = 0
        var completedInActiveRounds = 0

        for (convID, records) in taskTimingsByConversationID {
            let activeInConv = records.filter { $0.status.isActive }
            guard !activeInConv.isEmpty else { continue }
            activeTasks.append(contentsOf: activeInConv)
            for t in activeInConv {
                if t.status == .awaitingApproval {
                    awaitingCount += 1
                } else {
                    runningCount += 1
                }
            }
            let roundIDs = Set(activeInConv.map(\.roundID))
            if let explicitRound = activeRoundIDByConversationID[convID] {
                let allInRound = records.filter { $0.roundID == explicitRound || roundIDs.contains($0.roundID) }
                activeRoundTasks.append(contentsOf: allInRound)
                completedInActiveRounds += allInRound.filter { !$0.status.isActive }.count
            } else {
                let allInRound = records.filter { roundIDs.contains($0.roundID) }
                activeRoundTasks.append(contentsOf: allInRound)
                completedInActiveRounds += allInRound.filter { !$0.status.isActive }.count
            }
        }

        activeTasks.sort { $0.startedAt < $1.startedAt }
        activeRoundTasks.sort { $0.startedAt < $1.startedAt }

        let total = activeTasks.count + completedInActiveRounds
        let earliest = activeRoundTasks.map(\.startedAt).min() ?? activeTasks.map(\.startedAt).min()

        return GlobalTaskProgressSnapshot(
            activeTasks: activeTasks,
            activeRoundTasks: activeRoundTasks,
            runningCount: runningCount,
            awaitingApprovalCount: awaitingCount,
            completedInActiveRounds: completedInActiveRounds,
            totalInActiveRounds: total,
            earliestActiveStart: earliest
        )
    }
}
