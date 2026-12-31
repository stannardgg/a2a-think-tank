import Foundation

// MARK: - Conclusion Card Models (shared with backend JSON contract)

/// A single grounded reference emitted by the backend conclusion card engine.
/// `verified` is decided deterministically on the server; the client only renders it.
public struct CitationRefModel: Codable, Identifiable, Equatable, Sendable {
    public let citeID: String
    public let sourceType: String
    public let messageID: String?
    public let agentID: String?
    public let agentName: String?
    public let toolExecutionID: String?
    public let attachmentID: String?
    public let qaFindingID: String?
    public let quote: String?
    public let charStart: Int
    public let charEnd: Int
    public let verified: Bool
    public let verifyNote: String?

    public var id: String { citeID }

    public enum SourceType {
        public static let message = "message"
        public static let toolExecution = "tool_execution"
        public static let attachment = "attachment"
        public static let qaFinding = "qa_finding"
    }

    public init(
        citeID: String,
        sourceType: String,
        messageID: String? = nil,
        agentID: String? = nil,
        agentName: String? = nil,
        toolExecutionID: String? = nil,
        attachmentID: String? = nil,
        qaFindingID: String? = nil,
        quote: String? = nil,
        charStart: Int = 0,
        charEnd: Int = 0,
        verified: Bool = false,
        verifyNote: String? = nil
    ) {
        self.citeID = citeID
        self.sourceType = sourceType
        self.messageID = messageID
        self.agentID = agentID
        self.agentName = agentName
        self.toolExecutionID = toolExecutionID
        self.attachmentID = attachmentID
        self.qaFindingID = qaFindingID
        self.quote = quote
        self.charStart = charStart
        self.charEnd = charEnd
        self.verified = verified
        self.verifyNote = verifyNote
    }

    enum CodingKeys: String, CodingKey {
        case citeID = "cite_id"
        case sourceType = "source_type"
        case messageID = "message_id"
        case agentID = "agent_id"
        case agentName = "agent_name"
        case toolExecutionID = "tool_execution_id"
        case attachmentID = "attachment_id"
        case qaFindingID = "qa_finding_id"
        case quote
        case charStart = "char_start"
        case charEnd = "char_end"
        case verified
        case verifyNote = "verify_note"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        citeID = try c.decodeIfPresent(String.self, forKey: .citeID) ?? ""
        sourceType = try c.decodeIfPresent(String.self, forKey: .sourceType) ?? ""
        messageID = c.nonEmptyString(forKey: .messageID)
        agentID = c.nonEmptyString(forKey: .agentID)
        agentName = c.nonEmptyString(forKey: .agentName)
        toolExecutionID = c.nonEmptyString(forKey: .toolExecutionID)
        attachmentID = c.nonEmptyString(forKey: .attachmentID)
        qaFindingID = c.nonEmptyString(forKey: .qaFindingID)
        quote = c.nonEmptyString(forKey: .quote)
        charStart = try c.decodeIfPresent(Int.self, forKey: .charStart) ?? 0
        charEnd = try c.decodeIfPresent(Int.self, forKey: .charEnd) ?? 0
        verified = try c.decodeIfPresent(Bool.self, forKey: .verified) ?? false
        verifyNote = c.nonEmptyString(forKey: .verifyNote)
    }

    public var sourceLabel: String {
        switch sourceType {
        case SourceType.message: return "消息"
        case SourceType.toolExecution: return "工具执行"
        case SourceType.attachment: return "附件"
        case SourceType.qaFinding: return "QA 发现"
        default: return sourceType.isEmpty ? "来源" : sourceType
        }
    }

    public var sourceSymbolName: String {
        switch sourceType {
        case SourceType.message: return "text.bubble"
        case SourceType.toolExecution: return "wrench.and.screwdriver"
        case SourceType.attachment: return "paperclip"
        case SourceType.qaFinding: return "checkmark.shield"
        default: return "link"
        }
    }

    /// Human-readable target description used in citation rows and accessibility labels.
    public var targetLabel: String {
        switch sourceType {
        case SourceType.message:
            let name = (agentName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return name.isEmpty ? "对话消息" : "\(name) 的发言"
        case SourceType.toolExecution:
            return toolExecutionID.map { "工具执行 \($0)" } ?? "工具执行"
        case SourceType.attachment:
            return attachmentID.map { "附件 \($0)" } ?? "附件"
        case SourceType.qaFinding:
            return qaFindingID.map { "QA 发现 \($0)" } ?? "QA 发现"
        default:
            return "引用对象"
        }
    }

    /// Rune offsets reported by the server (closed-open range), when a quote was located.
    public var locationLabel: String? {
        guard charEnd > charStart, charStart >= 0 else { return nil }
        return "字符 \(charStart)–\(charEnd)"
    }

    public var verificationLabel: String {
        verified ? "已核验" : "未核验"
    }

    public var canJumpToMessage: Bool {
        verified && sourceType == SourceType.message && !(messageID ?? "").isEmpty
    }

    public var canJumpToToolExecution: Bool {
        verified && sourceType == SourceType.toolExecution && !(toolExecutionID ?? "").isEmpty
    }
}

public struct ConclusionItemModel: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var statement: String
    public var rationale: String?
    public var consensusAgents: [String]?
    public var confidence: String?
    public var citationIDs: [String]?

    public init(
        id: String,
        statement: String,
        rationale: String? = nil,
        consensusAgents: [String]? = nil,
        confidence: String? = nil,
        citationIDs: [String]? = nil
    ) {
        self.id = id
        self.statement = statement
        self.rationale = rationale
        self.consensusAgents = consensusAgents
        self.confidence = confidence
        self.citationIDs = citationIDs
    }

    enum CodingKeys: String, CodingKey {
        case id, statement, rationale, confidence
        case consensusAgents = "consensus_agents"
        case citationIDs = "citation_ids"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        statement = try c.decodeIfPresent(String.self, forKey: .statement) ?? ""
        rationale = c.nonEmptyString(forKey: .rationale)
        consensusAgents = try c.decodeIfPresent([String].self, forKey: .consensusAgents)
        confidence = c.nonEmptyString(forKey: .confidence)
        citationIDs = try c.decodeIfPresent([String].self, forKey: .citationIDs)
    }
}

public struct DivergencePositionModel: Codable, Equatable, Sendable {
    public var agentID: String?
    public var agentName: String?
    public var stance: String
    public var argument: String?
    public var citationIDs: [String]?

    public init(
        agentID: String? = nil,
        agentName: String? = nil,
        stance: String,
        argument: String? = nil,
        citationIDs: [String]? = nil
    ) {
        self.agentID = agentID
        self.agentName = agentName
        self.stance = stance
        self.argument = argument
        self.citationIDs = citationIDs
    }

    enum CodingKeys: String, CodingKey {
        case agentID = "agent_id"
        case agentName = "agent_name"
        case stance, argument
        case citationIDs = "citation_ids"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agentID = c.nonEmptyString(forKey: .agentID)
        agentName = c.nonEmptyString(forKey: .agentName)
        stance = try c.decodeIfPresent(String.self, forKey: .stance) ?? ""
        argument = c.nonEmptyString(forKey: .argument)
        citationIDs = try c.decodeIfPresent([String].self, forKey: .citationIDs)
    }

    public var displayName: String {
        let n = (agentName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? "专家" : n
    }
}

public struct DivergenceItemModel: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var topic: String
    public var positions: [DivergencePositionModel]?
    public var resolutionStatus: String
    public var suggestedTiebreaker: String?

    public init(
        id: String,
        topic: String,
        positions: [DivergencePositionModel]? = nil,
        resolutionStatus: String = "unresolved",
        suggestedTiebreaker: String? = nil
    ) {
        self.id = id
        self.topic = topic
        self.positions = positions
        self.resolutionStatus = resolutionStatus
        self.suggestedTiebreaker = suggestedTiebreaker
    }

    enum CodingKeys: String, CodingKey {
        case id, topic, positions
        case resolutionStatus = "resolution_status"
        case suggestedTiebreaker = "suggested_tiebreaker"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        topic = try c.decodeIfPresent(String.self, forKey: .topic) ?? ""
        positions = try c.decodeIfPresent([DivergencePositionModel].self, forKey: .positions)
        resolutionStatus = try c.decodeIfPresent(String.self, forKey: .resolutionStatus) ?? "unresolved"
        suggestedTiebreaker = c.nonEmptyString(forKey: .suggestedTiebreaker)
    }

    public var resolutionLabel: String {
        switch resolutionStatus {
        case "deferred": return "暂缓决定"
        case "conditional": return "有条件共识"
        case "unresolved": return "未决分歧"
        default: return resolutionStatus.isEmpty ? "未决分歧" : resolutionStatus
        }
    }
}

public struct EvidenceEntryModel: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var claim: String
    public var kind: String?
    public var strength: String
    public var citationIDs: [String]?
    public var verifiedByServer: Bool

    public init(
        id: String,
        claim: String,
        kind: String? = nil,
        strength: String = "inferred",
        citationIDs: [String]? = nil,
        verifiedByServer: Bool = false
    ) {
        self.id = id
        self.claim = claim
        self.kind = kind
        self.strength = strength
        self.citationIDs = citationIDs
        self.verifiedByServer = verifiedByServer
    }

    enum CodingKeys: String, CodingKey {
        case id, claim, kind, strength
        case citationIDs = "citation_ids"
        case verifiedByServer = "verified_by_server"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        claim = try c.decodeIfPresent(String.self, forKey: .claim) ?? ""
        kind = c.nonEmptyString(forKey: .kind)
        strength = try c.decodeIfPresent(String.self, forKey: .strength) ?? "inferred"
        citationIDs = try c.decodeIfPresent([String].self, forKey: .citationIDs)
        verifiedByServer = try c.decodeIfPresent(Bool.self, forKey: .verifiedByServer) ?? false
    }

    public var strengthLabel: String {
        switch strength {
        case "verified": return "已核验"
        case "observed": return "可观察"
        case "inferred": return "推测"
        default: return strength.isEmpty ? "推测" : strength
        }
    }
}

public struct HypothesisItemModel: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var hypothesis: String
    public var riskIfFalse: String
    public var verificationMethod: String?
    public var ownerSuggestion: String?
    public var status: String
    public var citationIDs: [String]?

    public init(
        id: String,
        hypothesis: String,
        riskIfFalse: String = "medium",
        verificationMethod: String? = nil,
        ownerSuggestion: String? = nil,
        status: String = "open",
        citationIDs: [String]? = nil
    ) {
        self.id = id
        self.hypothesis = hypothesis
        self.riskIfFalse = riskIfFalse
        self.verificationMethod = verificationMethod
        self.ownerSuggestion = ownerSuggestion
        self.status = status
        self.citationIDs = citationIDs
    }

    public enum Status: String, CaseIterable, Sendable {
        case open
        case verified
        case falsified

        public var label: String {
            switch self {
            case .open: return "待验证"
            case .verified: return "已验证"
            case .falsified: return "已证伪"
            }
        }
    }

    public var statusEnum: Status { Status(rawValue: status) ?? .open }

    public var statusLabel: String { statusEnum.label }

    public var riskLabel: String {
        switch riskIfFalse {
        case "high": return "高风险"
        case "low": return "低风险"
        default: return "中风险"
        }
    }

    enum CodingKeys: String, CodingKey {
        case id, hypothesis, status
        case riskIfFalse = "risk_if_false"
        case verificationMethod = "verification_method"
        case ownerSuggestion = "owner_suggestion"
        case citationIDs = "citation_ids"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        hypothesis = try c.decodeIfPresent(String.self, forKey: .hypothesis) ?? ""
        let decodedRisk = try c.decodeIfPresent(String.self, forKey: .riskIfFalse) ?? "medium"
        riskIfFalse = ["high", "medium", "low"].contains(decodedRisk) ? decodedRisk : "medium"
        verificationMethod = c.nonEmptyString(forKey: .verificationMethod)
        ownerSuggestion = c.nonEmptyString(forKey: .ownerSuggestion)
        let decodedStatus = try c.decodeIfPresent(String.self, forKey: .status) ?? "open"
        status = Status(rawValue: decodedStatus)?.rawValue ?? "open"
        citationIDs = try c.decodeIfPresent([String].self, forKey: .citationIDs)
    }
}

public struct ActionItemModel: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var title: String
    public var description: String?
    public var priority: String
    public var owner: String?
    public var dueHint: String?
    public var status: String
    public var citationIDs: [String]?

    public init(
        id: String,
        title: String,
        description: String? = nil,
        priority: String = "P1",
        owner: String? = nil,
        dueHint: String? = nil,
        status: String = "todo",
        citationIDs: [String]? = nil
    ) {
        self.id = id
        self.title = title
        self.description = description
        self.priority = priority
        self.owner = owner
        self.dueHint = dueHint
        self.status = status
        self.citationIDs = citationIDs
    }

    public enum Status: String, CaseIterable, Sendable {
        case todo
        case inProgress = "in_progress"
        case done

        public var label: String {
            switch self {
            case .todo: return "待办"
            case .inProgress: return "进行中"
            case .done: return "已完成"
            }
        }
    }

    public var statusEnum: Status { Status(rawValue: status) ?? .todo }

    public var isDone: Bool { status == Status.done.rawValue }

    public var statusLabel: String { statusEnum.label }

    enum CodingKeys: String, CodingKey {
        case id, title, description, priority, owner, status
        case dueHint = "due_hint"
        case citationIDs = "citation_ids"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        description = c.nonEmptyString(forKey: .description)
        let p = try c.decodeIfPresent(String.self, forKey: .priority) ?? "P1"
        priority = ["P0", "P1", "P2"].contains(p) ? p : "P1"
        owner = c.nonEmptyString(forKey: .owner)
        dueHint = c.nonEmptyString(forKey: .dueHint)
        let s = try c.decodeIfPresent(String.self, forKey: .status) ?? "todo"
        status = Status(rawValue: s)?.rawValue ?? "todo"
        citationIDs = try c.decodeIfPresent([String].self, forKey: .citationIDs)
    }
}

public struct ConclusionMetricsModel: Codable, Equatable, Sendable {
    public var participatingAgents: Int
    public var messageCount: Int
    public var toolCallCount: Int
    public var totalDurationMS: Int64
    public var totalTokens: Int64

    public init(
        participatingAgents: Int = 0,
        messageCount: Int = 0,
        toolCallCount: Int = 0,
        totalDurationMS: Int64 = 0,
        totalTokens: Int64 = 0
    ) {
        self.participatingAgents = participatingAgents
        self.messageCount = messageCount
        self.toolCallCount = toolCallCount
        self.totalDurationMS = totalDurationMS
        self.totalTokens = totalTokens
    }

    public static let empty = ConclusionMetricsModel()

    enum CodingKeys: String, CodingKey {
        case participatingAgents = "participating_agents"
        case messageCount = "message_count"
        case toolCallCount = "tool_call_count"
        case totalDurationMS = "total_duration_ms"
        case totalTokens = "total_tokens"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        participatingAgents = try c.decodeIfPresent(Int.self, forKey: .participatingAgents) ?? 0
        messageCount = try c.decodeIfPresent(Int.self, forKey: .messageCount) ?? 0
        toolCallCount = try c.decodeIfPresent(Int.self, forKey: .toolCallCount) ?? 0
        totalDurationMS = try c.decodeIfPresent(Int64.self, forKey: .totalDurationMS) ?? 0
        totalTokens = try c.decodeIfPresent(Int64.self, forKey: .totalTokens) ?? 0
    }
}

public struct ConclusionCardModel: Codable, Identifiable, Equatable, Sendable {
    public let id: String
    public let workspaceID: String
    public let conversationID: String
    public let roundAnchorMsgID: String?
    public let fromMsgID: String?
    public let toMsgID: String?
    public let version: Int
    public var title: String
    public var executiveSummary: String
    public var status: String
    public var confidenceLevel: String
    public var modelUsed: String?
    public var errorMessage: String?
    public let createdBy: String
    public let createdAt: String
    public var updatedAt: String

    public var conclusions: [ConclusionItemModel]
    public var divergences: [DivergenceItemModel]
    public var evidences: [EvidenceEntryModel]
    public var hypotheses: [HypothesisItemModel]
    public var actionItems: [ActionItemModel]
    public var citations: [CitationRefModel]
    public var metrics: ConclusionMetricsModel

    public enum Status {
        public static let generating = "generating"
        public static let completed = "completed"
        public static let failed = "failed"
    }

    public init(
        id: String,
        workspaceID: String = "ws_personal",
        conversationID: String,
        roundAnchorMsgID: String? = nil,
        fromMsgID: String? = nil,
        toMsgID: String? = nil,
        version: Int = 1,
        title: String = "",
        executiveSummary: String = "",
        status: String = Status.completed,
        confidenceLevel: String = "low",
        modelUsed: String? = nil,
        errorMessage: String? = nil,
        createdBy: String = "usr_local_owner",
        createdAt: String = "",
        updatedAt: String = "",
        conclusions: [ConclusionItemModel] = [],
        divergences: [DivergenceItemModel] = [],
        evidences: [EvidenceEntryModel] = [],
        hypotheses: [HypothesisItemModel] = [],
        actionItems: [ActionItemModel] = [],
        citations: [CitationRefModel] = [],
        metrics: ConclusionMetricsModel = .empty
    ) {
        self.id = id
        self.workspaceID = workspaceID
        self.conversationID = conversationID
        self.roundAnchorMsgID = roundAnchorMsgID
        self.fromMsgID = fromMsgID
        self.toMsgID = toMsgID
        self.version = version
        self.title = title
        self.executiveSummary = executiveSummary
        self.status = status
        self.confidenceLevel = confidenceLevel
        self.modelUsed = modelUsed
        self.errorMessage = errorMessage
        self.createdBy = createdBy
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.conclusions = conclusions
        self.divergences = divergences
        self.evidences = evidences
        self.hypotheses = hypotheses
        self.actionItems = actionItems
        self.citations = citations
        self.metrics = metrics
    }

    enum CodingKeys: String, CodingKey {
        case id, title, status, version, conclusions, divergences, evidences, hypotheses, citations, metrics
        case workspaceID = "workspace_id"
        case conversationID = "conversation_id"
        case roundAnchorMsgID = "round_anchor_msg_id"
        case fromMsgID = "from_msg_id"
        case toMsgID = "to_msg_id"
        case executiveSummary = "executive_summary"
        case confidenceLevel = "confidence_level"
        case modelUsed = "model_used"
        case errorMessage = "error_message"
        case createdBy = "created_by"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case actionItems = "action_items"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        workspaceID = try c.decodeIfPresent(String.self, forKey: .workspaceID) ?? "ws_personal"
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID) ?? ""
        roundAnchorMsgID = c.nonEmptyString(forKey: .roundAnchorMsgID)
        fromMsgID = c.nonEmptyString(forKey: .fromMsgID)
        toMsgID = c.nonEmptyString(forKey: .toMsgID)
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 1
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        executiveSummary = try c.decodeIfPresent(String.self, forKey: .executiveSummary) ?? ""
        let decodedStatus = try c.decodeIfPresent(String.self, forKey: .status) ?? Status.completed
        status = [Status.generating, Status.completed, Status.failed].contains(decodedStatus) ? decodedStatus : Status.completed
        confidenceLevel = try c.decodeIfPresent(String.self, forKey: .confidenceLevel) ?? ""
        modelUsed = c.nonEmptyString(forKey: .modelUsed)
        errorMessage = c.nonEmptyString(forKey: .errorMessage)
        createdBy = try c.decodeIfPresent(String.self, forKey: .createdBy) ?? "usr_local_owner"
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
        conclusions = try c.decodeIfPresent([ConclusionItemModel].self, forKey: .conclusions) ?? []
        divergences = try c.decodeIfPresent([DivergenceItemModel].self, forKey: .divergences) ?? []
        evidences = try c.decodeIfPresent([EvidenceEntryModel].self, forKey: .evidences) ?? []
        hypotheses = try c.decodeIfPresent([HypothesisItemModel].self, forKey: .hypotheses) ?? []
        actionItems = try c.decodeIfPresent([ActionItemModel].self, forKey: .actionItems) ?? []
        citations = try c.decodeIfPresent([CitationRefModel].self, forKey: .citations) ?? []
        metrics = try c.decodeIfPresent(ConclusionMetricsModel.self, forKey: .metrics) ?? .empty
    }

    // MARK: Derived helpers

    public var isGenerating: Bool { status == Status.generating }
    public var isFailed: Bool { status == Status.failed }
    public var isCompleted: Bool { status == Status.completed }

    public var displayTitle: String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? "结论卡 V\(version)" : t
    }

    public var confidenceLabel: String {
        switch confidenceLevel {
        case "high": return "高置信"
        case "medium": return "中置信"
        case "low": return "低置信"
        default: return "置信度待评估"
        }
    }

    public var totalCitationCount: Int { citations.count }
    public var verifiedCitationCount: Int { citations.filter(\.verified).count }
    public var unverifiedCitationCount: Int { citations.count - verifiedCitationCount }

    /// Citation index used by all card sections to resolve `citation_ids`.
    public var citationByID: [String: CitationRefModel] {
        Dictionary(citations.map { ($0.citeID, $0) }, uniquingKeysWith: { _, latest in latest })
    }

    /// Resolves ids preserving caller order, dropping unknown/duplicate ids.
    public func citations(for ids: [String]?) -> [CitationRefModel] {
        guard let ids, !ids.isEmpty else { return [] }
        let index = citationByID
        var seen = Set<String>()
        var result: [CitationRefModel] = []
        for raw in ids {
            let key = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, seen.insert(key).inserted, let found = index[key] else { continue }
            result.append(found)
        }
        return result
    }

    public var pendingActionCount: Int { actionItems.filter { !$0.isDone }.count }
    public var openHypothesisCount: Int { hypotheses.filter { $0.statusEnum == .open }.count }
}

// MARK: - Replay Timeline Models

/// Minimal type-erased JSON value for `ReplayStep.metadata` (backend emits `map[string]any`).
public enum ReplayJSONValue: Codable, Equatable, Sendable {
    case string(String)
    case int(Int)
    case double(Double)
    case bool(Bool)
    case array([ReplayJSONValue])
    case object([String: ReplayJSONValue])
    case null

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .null
        } else if let b = try? c.decode(Bool.self) {
            self = .bool(b)
        } else if let i = try? c.decode(Int.self) {
            self = .int(i)
        } else if let d = try? c.decode(Double.self) {
            self = .double(d)
        } else if let s = try? c.decode(String.self) {
            self = .string(s)
        } else if let a = try? c.decode([ReplayJSONValue].self) {
            self = .array(a)
        } else if let o = try? c.decode([String: ReplayJSONValue].self) {
            self = .object(o)
        } else {
            throw DecodingError.dataCorruptedError(in: c, debugDescription: "Unsupported JSON value in replay metadata")
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .string(let s): try c.encode(s)
        case .int(let i): try c.encode(i)
        case .double(let d): try c.encode(d)
        case .bool(let b): try c.encode(b)
        case .array(let a): try c.encode(a)
        case .object(let o): try c.encode(o)
        case .null: try c.encodeNil()
        }
    }

    public var stringValue: String? {
        switch self {
        case .string(let s): return s
        case .int(let i): return String(i)
        case .double(let d): return String(d)
        case .bool(let b): return b ? "true" : "false"
        case .array, .object, .null: return nil
        }
    }

    public var displayText: String {
        switch self {
        case .string(let s): return s
        case .int(let i): return String(i)
        case .double(let d): return String(d)
        case .bool(let b): return b ? "是" : "否"
        case .array(let a): return "[" + a.map(\.displayText).joined(separator: ", ") + "]"
        case .object(let o): return "{" + o.keys.sorted().map { "\($0): \(o[$0]?.displayText ?? "")" }.joined(separator: ", ") + "}"
        case .null: return ""
        }
    }
}

public struct ReplayStepModel: Codable, Identifiable, Equatable, Sendable {
    public let stepIndex: Int
    public let timestampMS: Int64
    public let offsetMS: Int64
    public let eventType: String
    public let agentID: String?
    public let agentName: String?
    public let messageID: String?
    public let taskRunID: String?
    public let toolExecutionID: String?
    public let title: String
    public let summary: String?
    public let content: String?
    public let status: String?
    public let durationMS: Int64
    public let tokens: Int64
    public let metadata: [String: ReplayJSONValue]?

    public var id: String {
        "\(stepIndex)|\(eventType)|\(timestampMS)|\(messageID ?? toolExecutionID ?? "")"
    }

    public enum EventType {
        public static let userPrompt = "user_prompt"
        public static let agentTurnStart = "agent_turn_start"
        public static let agentTurnComplete = "agent_turn_complete"
        public static let toolCall = "tool_call"
        public static let qaFinding = "qa_finding"
        public static let conclusionCard = "conclusion_card"
        public static let roundDone = "round_done"
    }

    public init(
        stepIndex: Int,
        timestampMS: Int64,
        offsetMS: Int64 = 0,
        eventType: String,
        agentID: String? = nil,
        agentName: String? = nil,
        messageID: String? = nil,
        taskRunID: String? = nil,
        toolExecutionID: String? = nil,
        title: String = "",
        summary: String? = nil,
        content: String? = nil,
        status: String? = nil,
        durationMS: Int64 = 0,
        tokens: Int64 = 0,
        metadata: [String: ReplayJSONValue]? = nil
    ) {
        self.stepIndex = stepIndex
        self.timestampMS = timestampMS
        self.offsetMS = offsetMS
        self.eventType = eventType
        self.agentID = agentID
        self.agentName = agentName
        self.messageID = messageID
        self.taskRunID = taskRunID
        self.toolExecutionID = toolExecutionID
        self.title = title
        self.summary = summary
        self.content = content
        self.status = status
        self.durationMS = durationMS
        self.tokens = tokens
        self.metadata = metadata
    }

    enum CodingKeys: String, CodingKey {
        case title, summary, content, status, metadata
        case stepIndex = "step_index"
        case timestampMS = "timestamp_ms"
        case offsetMS = "offset_ms"
        case eventType = "event_type"
        case agentID = "agent_id"
        case agentName = "agent_name"
        case messageID = "message_id"
        case taskRunID = "task_run_id"
        case toolExecutionID = "tool_execution_id"
        case durationMS = "duration_ms"
        case tokens
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        stepIndex = try c.decodeIfPresent(Int.self, forKey: .stepIndex) ?? 0
        timestampMS = try c.decodeIfPresent(Int64.self, forKey: .timestampMS) ?? 0
        offsetMS = try c.decodeIfPresent(Int64.self, forKey: .offsetMS) ?? 0
        eventType = try c.decodeIfPresent(String.self, forKey: .eventType) ?? ""
        agentID = c.nonEmptyString(forKey: .agentID)
        agentName = c.nonEmptyString(forKey: .agentName)
        messageID = c.nonEmptyString(forKey: .messageID)
        taskRunID = c.nonEmptyString(forKey: .taskRunID)
        toolExecutionID = c.nonEmptyString(forKey: .toolExecutionID)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        summary = c.nonEmptyString(forKey: .summary)
        content = c.nonEmptyString(forKey: .content)
        status = c.nonEmptyString(forKey: .status)
        durationMS = try c.decodeIfPresent(Int64.self, forKey: .durationMS) ?? 0
        tokens = try c.decodeIfPresent(Int64.self, forKey: .tokens) ?? 0
        metadata = try c.decodeIfPresent([String: ReplayJSONValue].self, forKey: .metadata)
    }

    public var eventLabel: String {
        switch eventType {
        case EventType.userPrompt: return "用户提问"
        case EventType.agentTurnStart: return "专家开始"
        case EventType.agentTurnComplete: return "专家完成"
        case EventType.toolCall: return "工具调用"
        case EventType.qaFinding: return "QA 发现"
        case EventType.conclusionCard: return "结论卡"
        case EventType.roundDone: return "本轮结束"
        default: return eventType.isEmpty ? "事件" : eventType
        }
    }

    public var symbolName: String {
        switch eventType {
        case EventType.userPrompt: return "person.fill"
        case EventType.agentTurnStart: return "play.circle.fill"
        case EventType.agentTurnComplete: return "checkmark.circle.fill"
        case EventType.toolCall: return "wrench.and.screwdriver.fill"
        case EventType.qaFinding: return "exclamationmark.shield.fill"
        case EventType.conclusionCard: return "doc.text.fill"
        case EventType.roundDone: return "flag.checkered"
        default: return "circle.fill"
        }
    }

    public var isToolCall: Bool { eventType == EventType.toolCall }
    public var isConclusionCard: Bool { eventType == EventType.conclusionCard }
    public var isQAFinding: Bool { eventType == EventType.qaFinding }
    public var isConversationTurn: Bool {
        eventType == EventType.userPrompt || eventType == EventType.agentTurnStart || eventType == EventType.agentTurnComplete
    }

    /// Stable key grouping events by participant (agent id or `user`).
    public var participantKey: String {
        if eventType == EventType.userPrompt { return "user" }
        if let aid = agentID, !aid.isEmpty { return aid }
        return "system"
    }

    public var displayName: String {
        if eventType == EventType.userPrompt { return "我" }
        let n = (agentName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !n.isEmpty { return n }
        if let aid = agentID, !aid.isEmpty { return aid }
        return "系统"
    }

    public func metadataString(_ key: String) -> String? {
        guard let value = metadata?[key] else { return nil }
        let text = value.displayText.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? nil : text
    }

    /// Detail body shown in the step inspector: prefer full content over summary/title.
    public var detailText: String {
        if let content, !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return content
        }
        if let summary, !summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return summary
        }
        return title
    }
}

public struct ReplayParticipantModel: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let agentID: String?

    public init(id: String, name: String, agentID: String? = nil) {
        self.id = id
        self.name = name
        self.agentID = agentID
    }
}

public struct ReplayTimelineModel: Codable, Equatable, Sendable {
    public let conversationID: String
    public let cardID: String?
    public let fromMsgID: String?
    public let toMsgID: String?
    public let steps: [ReplayStepModel]
    public let totalDurationMS: Int64

    public init(
        conversationID: String,
        cardID: String? = nil,
        fromMsgID: String? = nil,
        toMsgID: String? = nil,
        steps: [ReplayStepModel] = [],
        totalDurationMS: Int64? = nil
    ) {
        self.conversationID = conversationID
        self.cardID = cardID
        self.fromMsgID = fromMsgID
        self.toMsgID = toMsgID
        self.steps = steps
        let derived = steps.map { max(0, $0.offsetMS) + max(0, $0.durationMS) }.max() ?? 0
        self.totalDurationMS = max(totalDurationMS ?? 0, derived)
    }

    enum CodingKeys: String, CodingKey {
        case conversationID = "conversation_id"
        case cardID = "card_id"
        case fromMsgID = "from_msg_id"
        case toMsgID = "to_msg_id"
        case steps
        case totalDurationMS = "total_duration_ms"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID) ?? ""
        cardID = c.nonEmptyString(forKey: .cardID)
        fromMsgID = c.nonEmptyString(forKey: .fromMsgID)
        toMsgID = c.nonEmptyString(forKey: .toMsgID)
        let decodedSteps = try c.decodeIfPresent([ReplayStepModel].self, forKey: .steps) ?? []
        steps = decodedSteps.sorted { lhs, rhs in
            if lhs.timestampMS != rhs.timestampMS { return lhs.timestampMS < rhs.timestampMS }
            if lhs.stepIndex != rhs.stepIndex { return lhs.stepIndex < rhs.stepIndex }
            return lhs.id < rhs.id
        }
        let decodedDuration = try c.decodeIfPresent(Int64.self, forKey: .totalDurationMS) ?? 0
        let derived = steps.map { max(0, $0.offsetMS) + max(0, $0.durationMS) }.max() ?? 0
        totalDurationMS = max(decodedDuration, derived)
    }

    public var isEmpty: Bool { steps.isEmpty }

    public var participants: [ReplayParticipantModel] {
        var order: [String] = []
        var map: [String: ReplayParticipantModel] = [:]
        for step in steps {
            let key = step.participantKey
            if map[key] == nil {
                order.append(key)
                map[key] = ReplayParticipantModel(
                    id: key,
                    name: step.displayName,
                    agentID: key == "user" ? nil : step.agentID
                )
            }
        }
        return order.compactMap { map[$0] }
    }

    /// Filters steps by participant key and event category.
    /// `category`: nil / "" / "all" = all events; "agent_turn" = turns only;
    /// "tool_call"; "qa_finding"; "conclusion_card".
    public func filteredSteps(memberID: String?, category: String?) -> [ReplayStepModel] {
        steps.filter { step in
            if let memberID, !memberID.isEmpty, memberID != "all", step.participantKey != memberID {
                return false
            }
            guard let category, !category.isEmpty, category != "all" else { return true }
            switch category {
            case "agent_turn": return step.isConversationTurn
            case ReplayStepModel.EventType.toolCall: return step.isToolCall
            case ReplayStepModel.EventType.qaFinding: return step.isQAFinding
            case ReplayStepModel.EventType.conclusionCard: return step.isConclusionCard
            default: return step.eventType == category
            }
        }
    }

    /// Returns the steps visible at playback cursor `index` (inclusive).
    public func steps(upTo index: Int) -> [ReplayStepModel] {
        guard !steps.isEmpty else { return [] }
        let clamped = min(max(index, 0), steps.count - 1)
        return Array(steps[0...clamped])
    }
}

// MARK: - Private decoding helpers

private extension KeyedDecodingContainer {
    /// Decodes an optional string and normalizes empty strings to nil.
    func nonEmptyString(forKey key: Key) -> String? {
        guard let value = try? decodeIfPresent(String.self, forKey: key) else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : value
    }
}
