import Foundation

/// Persisted scroll anchor so returning to a conversation puts the reader right back where they left off.
struct ConversationScrollSnapshot: Codable, Equatable, Sendable {
    var wasAtBottom: Bool = true
    var distanceFromBottom: Double = 0
    var topVisibleMessageID: String? = nil
}

/// Complete cached context for a single conversation (metadata, loaded window, pagination flags, live tail, scroll state).
struct ConversationCacheEntry: Codable, Sendable {
    static let schemaVersion: Int = 1

    var schemaVersion: Int = Self.schemaVersion
    var conversation: ConversationModel
    /// Currently displayed contiguous message window (chronological ASC).
    var messages: [MessageModel]
    /// When the user jumps deep into history (e.g. via search), `messages` holds the around-window
    /// while `latestTailMessages` keeps the live tail updated so "回到最新对话" is instantaneous.
    var latestTailMessages: [MessageModel]?
    var totalMessageCount: Int
    var hasMoreBefore: Bool
    var hasMoreAfter: Bool
    var sessionAutoApprove: Bool
    var scrollSnapshot: ConversationScrollSnapshot
    var lastSyncedAt: Date
    var lastAccessedAt: Date

    /// True when the entry was hydrated from cold disk or WebSocket reconnected and should silently revalidate.
    var needsRevalidation: Bool

    var isDetachedHistoryWindow: Bool {
        hasMoreAfter
    }

    var newestMessageID: String? {
        messages.last?.id
    }

    var oldestMessageID: String? {
        messages.first?.id
    }
}

/// Background actor responsible for persisting and loading lightweight conversation cache snapshots on disk
/// under `~/Library/Caches/ThinkTank/conversation-cache/v1/` without ever blocking `@MainActor`.
private actor ConversationDiskCacheActor {
    private let cacheDir: URL
    private let maxDiskFiles = 30
    private let maxMessagesPerDiskSnapshot = 80
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder
    /// Latest generation written per conversation; older detached writes arriving late are dropped.
    private var latestGeneration: [String: Int] = [:]

    init() {
        let baseCaches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        self.cacheDir = baseCaches
            .appendingPathComponent("ThinkTank", isDirectory: true)
            .appendingPathComponent("conversation-cache", isDirectory: true)
            .appendingPathComponent("v\(ConversationCacheEntry.schemaVersion)", isDirectory: true)

        let enc = JSONEncoder()
        enc.dateEncodingStrategy = .iso8601
        self.encoder = enc

        let dec = JSONDecoder()
        dec.dateDecodingStrategy = .iso8601
        self.decoder = dec
    }

    private func fileURL(for conversationID: String) -> URL {
        let safe = conversationID.map { ch -> Character in
            (ch.isLetter || ch.isNumber || ch == "_" || ch == "-") ? ch : "_"
        }
        return cacheDir.appendingPathComponent(String(safe) + ".json")
    }

    func load(conversationID: String) -> ConversationCacheEntry? {
        let url = fileURL(for: conversationID)
        guard let data = try? Data(contentsOf: url),
              var entry = try? decoder.decode(ConversationCacheEntry.self, from: data),
              entry.schemaVersion == ConversationCacheEntry.schemaVersion else {
            return nil
        }
        // Any entry hydrated from cold disk should silently revalidate against the live backend.
        entry.needsRevalidation = true
        entry.lastAccessedAt = Date()
        return entry
    }

    func save(_ entry: ConversationCacheEntry, generation: Int = 0) {
        let convID = entry.conversation.id
        if generation > 0 {
            if generation < (latestGeneration[convID] ?? 0) { return }
            latestGeneration[convID] = generation
        }
        do {
            try FileManager.default.createDirectory(at: cacheDir, withIntermediateDirectories: true)
        } catch {
            return
        }

        // Persist the live tail (most recent N messages) so disk snapshots stay small and fast to decode.
        var compact = entry
        let sourceTail = entry.latestTailMessages ?? entry.messages
        if sourceTail.count > maxMessagesPerDiskSnapshot {
            let trimmed = Array(sourceTail.suffix(maxMessagesPerDiskSnapshot))
            compact.messages = trimmed
            compact.hasMoreBefore = true
            compact.hasMoreAfter = false
            compact.latestTailMessages = nil
        } else if entry.latestTailMessages != nil {
            compact.messages = sourceTail
            compact.hasMoreAfter = false
            compact.latestTailMessages = nil
        }
        compact.needsRevalidation = true

        guard let data = try? encoder.encode(compact) else { return }
        let url = fileURL(for: entry.conversation.id)
        try? data.write(to: url, options: .atomic)
        pruneIfNeeded()
    }

    func remove(conversationID: String) {
        let url = fileURL(for: conversationID)
        try? FileManager.default.removeItem(at: url)
    }

    func stats() -> (path: String, fileCount: Int, totalBytes: Int64) {
        guard let files = try? FileManager.default.contentsOfDirectory(
            at: cacheDir,
            includingPropertiesForKeys: [.fileSizeKey],
            options: [.skipsHiddenFiles]
        ) else {
            return (cacheDir.path, 0, 0)
        }
        var total: Int64 = 0
        for file in files {
            if let size = try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize {
                total += Int64(size)
            }
        }
        return (cacheDir.path, files.count, total)
    }

    func removeAll() -> (removedFiles: Int, bytesFreed: Int64) {
        guard let files = try? FileManager.default.contentsOfDirectory(
            at: cacheDir,
            includingPropertiesForKeys: [.fileSizeKey],
            options: [.skipsHiddenFiles]
        ) else {
            return (0, 0)
        }
        var removed = 0
        var freed: Int64 = 0
        for file in files {
            let size = Int64((try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
            if (try? FileManager.default.removeItem(at: file)) != nil {
                removed += 1
                freed += size
            }
        }
        return (removed, freed)
    }

    private func pruneIfNeeded() {
        guard let files = try? FileManager.default.contentsOfDirectory(
            at: cacheDir,
            includingPropertiesForKeys: [.contentModificationDateKey],
            options: [.skipsHiddenFiles]
        ), files.count > maxDiskFiles else {
            return
        }
        let sorted = files.sorted { a, b in
            let da = (try? a.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast
            let db = (try? b.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast
            return da > db
        }
        for stale in sorted.dropFirst(maxDiskFiles) {
            try? FileManager.default.removeItem(at: stale)
        }
    }
}

/// Two-tier (L1 in-memory LRU + L2 debounced disk snapshots) client cache for conversation context & history.
///
/// Key guarantees:
/// 1. Switching to any recently visited conversation is 0ms synchronous from L1 RAM (zero loading spinner).
/// 2. Background WebSocket events continue updating non-active cached conversations in-place so switching
///    back to an executing agent never loses streamed progress.
/// 3. Disk persistence runs off-main-thread with debouncing so scrolling and streaming stay uninterrupted.
@MainActor
final class ConversationCacheStore {
    let maxMemoryConversations: Int
    let maxBackgroundMessagesPerConversation: Int
    let staleAfterSeconds: TimeInterval

    private var entries: [String: ConversationCacheEntry] = [:]
    private let disk = ConversationDiskCacheActor()
    private var pendingDiskWriteTasks: [String: Task<Void, Never>] = [:]
    private var diskWriteGenerationByConversationID: [String: Int] = [:]

    init(
        maxMemoryConversations: Int = 40,
        maxBackgroundMessagesPerConversation: Int = 260,
        staleAfterSeconds: TimeInterval = 15
    ) {
        self.maxMemoryConversations = maxMemoryConversations
        self.maxBackgroundMessagesPerConversation = maxBackgroundMessagesPerConversation
        self.staleAfterSeconds = staleAfterSeconds
    }

    func memoryEntry(for conversationID: String) -> ConversationCacheEntry? {
        guard var entry = entries[conversationID] else { return nil }
        entry.lastAccessedAt = Date()
        entries[conversationID] = entry
        return entry
    }

    func loadEntry(for conversationID: String) async -> ConversationCacheEntry? {
        if let hit = memoryEntry(for: conversationID) {
            return hit
        }
        if let fromDisk = await disk.load(conversationID: conversationID) {
            // Re-check RAM in case a live fetch populated while disk load was awaiting.
            if let fresh = memoryEntry(for: conversationID) {
                return fresh
            }
            entries[conversationID] = fromDisk
            evictIfNeeded(protecting: conversationID)
            return fromDisk
        }
        return nil
    }

    func isStale(_ entry: ConversationCacheEntry, now: Date = Date()) -> Bool {
        entry.needsRevalidation || now.timeIntervalSince(entry.lastSyncedAt) >= staleAfterSeconds
    }

    func upsert(
        _ entry: ConversationCacheEntry,
        protecting activeConversationID: String? = nil,
        persistToDisk: Bool = true
    ) {
        var next = entry
        next.lastAccessedAt = Date()
        entries[entry.conversation.id] = next
        evictIfNeeded(protecting: activeConversationID ?? entry.conversation.id)
        if persistToDisk {
            scheduleDiskWrite(for: entry.conversation.id)
        }
    }

    func updateConversationMetadata(_ conv: ConversationModel, persistToDisk: Bool = true) {
        guard var entry = entries[conv.id] else { return }
        entry.conversation = conv
        entry.lastAccessedAt = Date()
        entries[conv.id] = entry
        if persistToDisk {
            scheduleDiskWrite(for: conv.id)
        }
    }

    func updateScrollSnapshot(for conversationID: String, snapshot: ConversationScrollSnapshot) {
        guard var entry = entries[conversationID] else { return }
        guard entry.scrollSnapshot != snapshot else { return }
        entry.scrollSnapshot = snapshot
        entries[conversationID] = entry
    }

    func updateSessionAutoApprove(for conversationID: String, autoApprove: Bool) {
        guard var entry = entries[conversationID] else { return }
        entry.sessionAutoApprove = autoApprove
        entries[conversationID] = entry
    }

    /// Trims very large message arrays when a conversation moves to background so memory stays bounded.
    func trimBackgroundConversation(_ conversationID: String) {
        guard var entry = entries[conversationID],
              !entry.isDetachedHistoryWindow,
              entry.messages.count > maxBackgroundMessagesPerConversation else {
            return
        }
        let trimmed = Array(entry.messages.suffix(maxBackgroundMessagesPerConversation))
        entry.messages = trimmed
        entry.hasMoreBefore = true
        entries[conversationID] = entry
    }

    /// Marks every cached conversation as needing background revalidation (e.g. after WebSocket reconnect).
    func markAllNeedsRevalidation() {
        for key in entries.keys {
            entries[key]?.needsRevalidation = true
        }
    }

    func markNeedsRevalidation(conversationID: String) {
        entries[conversationID]?.needsRevalidation = true
    }

    func remove(conversationID: String) {
        pendingDiskWriteTasks[conversationID]?.cancel()
        pendingDiskWriteTasks.removeValue(forKey: conversationID)
        entries.removeValue(forKey: conversationID)
        Task.detached(priority: .utility) { [disk] in
            await disk.remove(conversationID: conversationID)
        }
    }

    func clientCacheStats() async -> LocalClientCacheStats {
        let memCount = entries.count
        let diskStats = await disk.stats()
        return LocalClientCacheStats(
            cacheDirPath: diskStats.path,
            diskFileCount: diskStats.fileCount,
            diskBytes: diskStats.totalBytes,
            memoryConversationCount: memCount
        )
    }

    func clearAll(keepingConversationID activeID: String?) async -> (removedFiles: Int, bytesFreed: Int64) {
        for (_, task) in pendingDiskWriteTasks {
            task.cancel()
        }
        pendingDiskWriteTasks.removeAll()
        if let activeID, let kept = entries[activeID] {
            entries = [activeID: kept]
        } else {
            entries.removeAll()
        }
        return await disk.removeAll()
    }

    /// Applies coalesced text deltas directly into a cached conversation without allocating an envelope
    /// or triggering any SwiftUI view invalidations on the currently displayed conversation.
    func applyBackgroundDelta(
        conversationID: String,
        messageID: String,
        agentID: String?,
        delta: String
    ) {
        guard !delta.isEmpty, var entry = entries[conversationID] else { return }
        var targetList = entry.isDetachedHistoryWindow
            ? (entry.latestTailMessages ?? [])
            : entry.messages

        if let idx = targetList.firstIndex(where: { $0.id == messageID }) {
            targetList[idx].appendDelta(delta)
        } else {
            var dynamicMsg = MessageModel(
                id: messageID,
                conversationID: conversationID,
                senderType: "agent",
                senderAgentID: agentID,
                status: "streaming"
            )
            dynamicMsg.appendDelta(delta)
            targetList.append(dynamicMsg)
            entry.totalMessageCount = max(entry.totalMessageCount + 1, targetList.count)
        }

        if entry.isDetachedHistoryWindow {
            entry.latestTailMessages = targetList
        } else {
            entry.messages = targetList
        }
        entry.lastSyncedAt = Date()
        entries[conversationID] = entry
    }

    /// Applies an incoming WebSocket stream event directly into a cached conversation (even while it is
    /// NOT the active conversation on screen), ensuring lossless live state on switch-back.
    func applyBackgroundStreamEvent(_ env: StreamEnvelope, activeStreamingConvIDs: Set<String>) {
        guard let convID = env.conversationID,
              var entry = entries[convID] else {
            return
        }

        if env.event == "context.compressed" {
            let updatedSummary = env.data?.summary ?? entry.conversation.rollingSummary
            let updatedUpto = env.data?.summaryUptoMsgID ?? entry.conversation.summaryUptoMsgID
            entry.conversation = entry.conversation.updatingSummary(
                rollingSummary: updatedSummary,
                summaryUptoMsgID: updatedUpto
            )
            entry.lastSyncedAt = Date()
            entries[convID] = entry
            scheduleDiskWrite(for: convID)
            return
        }

        guard let msgID = env.messageID else { return }

        // Mutate the live tail list (either latestTailMessages if detached, or messages directly).
        var targetList = entry.isDetachedHistoryWindow
            ? (entry.latestTailMessages ?? [])
            : entry.messages

        let isPendingStatusTrigger = env.event == "message.status" && env.data?.status == "pending"
        let isCreateTrigger = env.event == "message.start"
            || env.event == "message.delta"
            || env.event == "harness.tool_event"
            || env.event == "qa.finding"
            || env.event == "qa.governance"
            || isPendingStatusTrigger

        var idx = targetList.firstIndex(where: { $0.id == msgID })
        if idx == nil && isCreateTrigger {
            let dynamicMsg = MessageModel(
                id: msgID,
                conversationID: convID,
                senderType: "agent",
                senderAgentID: env.agentID,
                status: isPendingStatusTrigger ? "pending" : "streaming"
            )
            targetList.append(dynamicMsg)
            entry.totalMessageCount = max(entry.totalMessageCount + 1, targetList.count)
            idx = targetList.count - 1
        }
        guard let messageIdx = idx else { return }

        var shouldPersist = false
        switch env.event {
        case "message.start":
            targetList[messageIdx].status = "streaming"
        case "message.delta":
            if let delta = env.data?.delta, !delta.isEmpty {
                targetList[messageIdx].appendDelta(delta)
            }
        case "harness.tool_event":
            if let toolEvent = env.data?.asHarnessToolEvent() {
                targetList[messageIdx].upsertToolEvent(toolEvent)
            }
        case "qa.finding":
            if let finding = env.data?.finding {
                targetList[messageIdx].upsertQAFinding(finding)
            }
        case "qa.governance":
            if let govEv = env.data?.asQAGovernanceEvent() {
                targetList[messageIdx].appendQAGovernanceEvent(govEv)
            }
        case "message.status":
            if let st = env.data?.status {
                targetList[messageIdx].status = st
            }
            shouldPersist = true
        case "message.done":
            targetList[messageIdx].status = env.data?.status ?? "completed"
            targetList[messageIdx].latencyMS = env.data?.latencyMS
            shouldPersist = true
        case "message.error":
            targetList[messageIdx].status = "failed"
            targetList[messageIdx].errorMessage = env.data?.error ?? "执行失败"
            shouldPersist = true
        default:
            return
        }

        if entry.isDetachedHistoryWindow {
            entry.latestTailMessages = targetList
        } else {
            entry.messages = targetList
        }
        entry.lastSyncedAt = Date()
        entries[convID] = entry

        if shouldPersist || !activeStreamingConvIDs.contains(convID) {
            scheduleDiskWrite(for: convID)
        }
    }

    /// Appends a completed message (e.g. from a scheduled background agent run) directly into a cached conversation.
    func appendBackgroundCompletedMessage(_ msg: MessageModel) {
        let convID = msg.conversationID
        guard var entry = entries[convID] else { return }
        var targetList = entry.isDetachedHistoryWindow
            ? (entry.latestTailMessages ?? [])
            : entry.messages
        if !targetList.contains(where: { $0.id == msg.id }) {
            targetList.append(msg)
            entry.totalMessageCount = max(entry.totalMessageCount + 1, targetList.count)
        }
        if entry.isDetachedHistoryWindow {
            entry.latestTailMessages = targetList
        } else {
            entry.messages = targetList
        }
        entry.lastSyncedAt = Date()
        entries[convID] = entry
        scheduleDiskWrite(for: convID)
    }

    /// Merges newly fetched messages (from `after_id` or `latest`) into a cached entry without losing
    /// already-loaded older history or clobbering newer in-flight local deltas.
    static func mergeTailSync(
        existing: [MessageModel],
        fetchedTail: [MessageModel]
    ) -> [MessageModel] {
        guard !fetchedTail.isEmpty else { return existing }
        if existing.isEmpty { return fetchedTail }

        var byID: [String: Int] = [:]
        byID.reserveCapacity(existing.count + fetchedTail.count)
        var merged = existing
        for (i, m) in merged.enumerated() {
            byID[m.id] = i
        }

        for remote in fetchedTail {
            if let idx = byID[remote.id] {
                let local = merged[idx]
                // If local is actively streaming with MORE text/events than the remote snapshot,
                // keep local until remote reports a terminal status or equal/longer content.
                if local.isProcessing && remote.isProcessing &&
                    local.displayText.count > remote.displayText.count &&
                    local.processItemCount >= remote.processItemCount {
                    continue
                }
                if local.partsJSON == remote.partsJSON &&
                    local.status == remote.status &&
                    local.errorMessage == remote.errorMessage {
                    // Exact match: keep local instance so contentVersion & render cache stay warm!
                    continue
                }
                var updated = remote
                updated.bumpVersionBeyond(local.contentVersion)
                merged[idx] = updated
            } else {
                byID[remote.id] = merged.count
                merged.append(remote)
            }
        }
        return merged
    }

    private func scheduleDiskWrite(for conversationID: String) {
        pendingDiskWriteTasks[conversationID]?.cancel()
        pendingDiskWriteTasks[conversationID] = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(900))
            guard !Task.isCancelled, let self, let snapshot = self.entries[conversationID] else { return }
            self.pendingDiskWriteTasks.removeValue(forKey: conversationID)
            let diskActor = self.disk
            let generation = (self.diskWriteGenerationByConversationID[conversationID] ?? 0) + 1
            self.diskWriteGenerationByConversationID[conversationID] = generation
            Task.detached(priority: .utility) {
                await diskActor.save(snapshot, generation: generation)
            }
        }
    }

    private func evictIfNeeded(protecting protectedID: String?) {
        while entries.count > maxMemoryConversations {
            let victim = entries.values
                .filter { $0.conversation.id != protectedID }
                .min(by: { $0.lastAccessedAt < $1.lastAccessedAt })
            guard let victim else { break }
            entries.removeValue(forKey: victim.conversation.id)
        }
    }
}
