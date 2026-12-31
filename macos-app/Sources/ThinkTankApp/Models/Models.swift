import Foundation
import ThinkTankLinkCore

// MARK: - Conclusion Card & Replay Models (shared implementation in ThinkTankLinkCore for unit testing)
typealias CitationRefModel = ThinkTankLinkCore.CitationRefModel
typealias ConclusionItemModel = ThinkTankLinkCore.ConclusionItemModel
typealias DivergencePositionModel = ThinkTankLinkCore.DivergencePositionModel
typealias DivergenceItemModel = ThinkTankLinkCore.DivergenceItemModel
typealias EvidenceEntryModel = ThinkTankLinkCore.EvidenceEntryModel
typealias HypothesisItemModel = ThinkTankLinkCore.HypothesisItemModel
typealias ActionItemModel = ThinkTankLinkCore.ActionItemModel
typealias ConclusionMetricsModel = ThinkTankLinkCore.ConclusionMetricsModel
typealias ConclusionCardModel = ThinkTankLinkCore.ConclusionCardModel
typealias ReplayJSONValue = ThinkTankLinkCore.ReplayJSONValue
typealias ReplayStepModel = ThinkTankLinkCore.ReplayStepModel
typealias ReplayParticipantModel = ThinkTankLinkCore.ReplayParticipantModel
typealias ReplayTimelineModel = ThinkTankLinkCore.ReplayTimelineModel

// MARK: - Remote Agent Catalog Models (shared implementation in ThinkTankLinkCore for unit testing)
typealias CatalogSkillModel = ThinkTankLinkCore.CatalogSkillModel
typealias CatalogSourceModel = ThinkTankLinkCore.CatalogSourceModel
typealias CatalogEntryModel = ThinkTankLinkCore.CatalogEntryModel
typealias CatalogProbeResult = ThinkTankLinkCore.CatalogProbeResult
typealias CatalogSyncResultModel = ThinkTankLinkCore.CatalogSyncResultModel
typealias CatalogInstalledAgent = ThinkTankLinkCore.CatalogInstalledAgent
typealias CatalogInstallResponse = ThinkTankLinkCore.CatalogInstallResponse
typealias CatalogManifestModel = ThinkTankLinkCore.CatalogManifestModel
typealias CatalogPublishResponse = ThinkTankLinkCore.CatalogPublishResponse
typealias CatalogCategoryCount = ThinkTankLinkCore.CatalogCategoryCount
typealias CatalogFilter = ThinkTankLinkCore.CatalogFilter
typealias CatalogSelectOption = ThinkTankLinkCore.CatalogSelectOption
typealias CatalogLabels = ThinkTankLinkCore.CatalogLabels
typealias CatalogDateText = ThinkTankLinkCore.CatalogDateText

struct LLMProviderPreset: Identifiable, Sendable {
    let id: String
    let displayName: String
    let shortName: String
    let defaultBaseURL: String
    let defaultModel: String
    let suggestedModels: [String]
    let hint: String?

    static let all: [LLMProviderPreset] = [
        LLMProviderPreset(
            id: "deepseek",
            displayName: "DeepSeek",
            shortName: "DeepSeek",
            defaultBaseURL: "https://api.deepseek.com/v1",
            defaultModel: "deepseek-chat",
            suggestedModels: ["deepseek-chat", "deepseek-reasoner"],
            hint: nil
        ),
        LLMProviderPreset(
            id: "qwen",
            displayName: "通义千问 (Qwen)",
            shortName: "Qwen",
            defaultBaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
            defaultModel: "qwen-plus",
            suggestedModels: ["qwen-plus", "qwen-max", "qwen-vl-max"],
            hint: nil
        ),
        LLMProviderPreset(
            id: "doubao",
            displayName: "豆包 (Doubao / Ark)",
            shortName: "Doubao",
            defaultBaseURL: "https://ark.cn-beijing.volces.com/api/v3",
            defaultModel: "doubao-1-5-pro-32k-250115",
            suggestedModels: ["doubao-1-5-pro-32k-250115"],
            hint: nil
        ),
        LLMProviderPreset(
            id: "gemini",
            displayName: "Google Gemini (原生 API)",
            shortName: "Gemini",
            defaultBaseURL: "https://generativelanguage.googleapis.com/v1beta",
            defaultModel: "gemini-4-hydrogen",
            suggestedModels: ["gemini-4-hydrogen", "gemini-4-neon", "gemini-4-carbon", "gemini-3.5-flash-lite"],
            hint: "直连 Google AI Studio 原生 REST API（x-goog-api-key），原生支持图片、PDF、音频与工具调用；若填写 /v1beta/openai 端点会自动切换 OpenAI 兼容协议。"
        ),
        LLMProviderPreset(
            id: "gemini-openai",
            displayName: "Google Gemini (OpenAI 兼容)",
            shortName: "Gemini",
            defaultBaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
            defaultModel: "gemini-4-hydrogen",
            suggestedModels: ["gemini-4-hydrogen", "gemini-4-neon", "gemini-4-carbon", "gemini-3.5-flash-lite"],
            hint: "通过 Gemini OpenAI 兼容协议（Bearer Token）调用，适合 Google 兼容端点或 OneAPI / OpenRouter 等兼容中转。"
        ),
        LLMProviderPreset(
            id: "openai",
            displayName: "OpenAI / 兼容中转",
            shortName: "OpenAI",
            defaultBaseURL: "https://api.openai.com/v1",
            defaultModel: "gpt-4o-mini",
            suggestedModels: ["gpt-4o-mini", "gpt-4o"],
            hint: nil
        ),
        LLMProviderPreset(
            id: "custom",
            displayName: "自定义 OpenAI 兼容 API",
            shortName: "自定义",
            defaultBaseURL: "",
            defaultModel: "",
            suggestedModels: [],
            hint: nil
        ),
        LLMProviderPreset(
            id: "mock",
            displayName: "Mock 本地离线测试",
            shortName: "Mock",
            defaultBaseURL: "",
            defaultModel: "",
            suggestedModels: [],
            hint: nil
        )
    ]

    static func find(_ id: String) -> LLMProviderPreset? {
        all.first { $0.id.caseInsensitiveCompare(id) == .orderedSame }
    }
}

struct HealthResponse: Codable, Sendable {
    let status: String
    let service: String
    let version: String
    let database: String
    let timestamp: String
}

struct DiscoverAgentResponse: Codable, Sendable {
    let name: String
    let description: String
    let endpointURL: String
    let streaming: Bool
    let inputModes: [String]?
    let agentCardJSON: String

    enum CodingKeys: String, CodingKey {
        case name, description, streaming
        case endpointURL = "endpoint_url"
        case inputModes = "input_modes"
        case agentCardJSON = "agent_card_json"
    }
}

struct AgentListResponse: Codable, Sendable {
    let items: [AgentModel]
}

struct HarnessConfigModel: Codable, Equatable, Sendable {
    var enabled: Bool
    var approvalPolicy: String // "ask_writes" | "always_ask" | "auto"
    var workingDir: String
    var maxSteps: Int
    var commandTimeoutSec: Int
    var toolGroups: [String]

    enum CodingKeys: String, CodingKey {
        case enabled
        case approvalPolicy = "approval_policy"
        case workingDir = "working_dir"
        case maxSteps = "max_steps"
        case commandTimeoutSec = "command_timeout_sec"
        case toolGroups = "tool_groups"
    }

    static let defaultConfig = HarnessConfigModel(
        enabled: false,
        approvalPolicy: "ask_writes",
        workingDir: "",
        maxSteps: 15,
        commandTimeoutSec: 60,
        toolGroups: ["shell", "filesystem", "macos", "gui"]
    )

    var policyDisplayName: String {
        switch approvalPolicy {
        case "always_ask": return "严格确认"
        case "auto": return "全自动"
        default: return "分级确认"
        }
    }
}

struct AgentSkillModel: Codable, Identifiable, Equatable, Sendable {
    var id: String
    var name: String
    var description: String
    var tags: [String]?
    var examples: [String]?
}

struct GlobalSkillModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let name: String
    let description: String
    let dirPath: String
    let skillMDPath: String
    let license: String?
    let fileCount: Int
    let hasScripts: Bool
    let hasReferences: Bool
    let sizeBytes: Int64
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case id, name, description, license
        case dirPath = "dir_path"
        case skillMDPath = "skill_md_path"
        case fileCount = "file_count"
        case hasScripts = "has_scripts"
        case hasReferences = "has_references"
        case sizeBytes = "size_bytes"
        case updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        dirPath = try c.decodeIfPresent(String.self, forKey: .dirPath) ?? ""
        skillMDPath = try c.decodeIfPresent(String.self, forKey: .skillMDPath) ?? ""
        license = try c.decodeIfPresent(String.self, forKey: .license)
        fileCount = try c.decodeIfPresent(Int.self, forKey: .fileCount) ?? 0
        hasScripts = try c.decodeIfPresent(Bool.self, forKey: .hasScripts) ?? false
        hasReferences = try c.decodeIfPresent(Bool.self, forKey: .hasReferences) ?? false
        sizeBytes = try c.decodeIfPresent(Int64.self, forKey: .sizeBytes) ?? 0
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
    }
}

struct GlobalSkillDetailModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let name: String
    let description: String
    let dirPath: String
    let skillMDPath: String
    let license: String?
    let fileCount: Int
    let hasScripts: Bool
    let hasReferences: Bool
    let sizeBytes: Int64
    let updatedAt: String
    let content: String
    let files: [String]

    enum CodingKeys: String, CodingKey {
        case id, name, description, license, content, files
        case dirPath = "dir_path"
        case skillMDPath = "skill_md_path"
        case fileCount = "file_count"
        case hasScripts = "has_scripts"
        case hasReferences = "has_references"
        case sizeBytes = "size_bytes"
        case updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        dirPath = try c.decodeIfPresent(String.self, forKey: .dirPath) ?? ""
        skillMDPath = try c.decodeIfPresent(String.self, forKey: .skillMDPath) ?? ""
        license = try c.decodeIfPresent(String.self, forKey: .license)
        fileCount = try c.decodeIfPresent(Int.self, forKey: .fileCount) ?? 0
        hasScripts = try c.decodeIfPresent(Bool.self, forKey: .hasScripts) ?? false
        hasReferences = try c.decodeIfPresent(Bool.self, forKey: .hasReferences) ?? false
        sizeBytes = try c.decodeIfPresent(Int64.self, forKey: .sizeBytes) ?? 0
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
        content = try c.decodeIfPresent(String.self, forKey: .content) ?? ""
        files = try c.decodeIfPresent([String].self, forKey: .files) ?? []
    }
}

struct GlobalSkillsSyncResultModel: Codable, Equatable, Sendable {
    let sourceDir: String
    let targetDir: String
    let imported: [String]
    let skipped: [String]
    let excluded: [String]
    let total: Int

    enum CodingKeys: String, CodingKey {
        case imported, skipped, excluded, total
        case sourceDir = "source_dir"
        case targetDir = "target_dir"
    }
}

struct GlobalSkillsListResponse: Codable, Sendable {
    let skillsDir: String
    let defaultSkillsDir: String
    let antigravitySkillsDir: String
    let antigravityAvailable: Bool
    let count: Int
    let items: [GlobalSkillModel]

    enum CodingKeys: String, CodingKey {
        case count, items
        case skillsDir = "skills_dir"
        case defaultSkillsDir = "default_skills_dir"
        case antigravitySkillsDir = "antigravity_skills_dir"
        case antigravityAvailable = "antigravity_available"
    }
}

struct GlobalSkillsSyncResponse: Codable, Sendable {
    let skillsDir: String
    let defaultSkillsDir: String
    let antigravitySkillsDir: String
    let antigravityAvailable: Bool
    let count: Int
    let items: [GlobalSkillModel]
    let result: GlobalSkillsSyncResultModel

    enum CodingKeys: String, CodingKey {
        case count, items, result
        case skillsDir = "skills_dir"
        case defaultSkillsDir = "default_skills_dir"
        case antigravitySkillsDir = "antigravity_skills_dir"
        case antigravityAvailable = "antigravity_available"
    }
}

struct QAPresetItem: Codable, Identifiable, Equatable, Sendable {
    let presetKey: String
    let name: String
    let role: String
    let avatar: String
    let optional: Bool
    let focus: String
    let description: String
    let skills: [AgentSkillModel]
    let recommendedTools: [String]
    let outputArtifacts: [String]
    let inputModes: [String]

    var id: String { presetKey }

    enum CodingKeys: String, CodingKey {
        case name, role, avatar, optional, focus, description, skills
        case presetKey = "preset_key"
        case recommendedTools = "recommended_tools"
        case outputArtifacts = "output_artifacts"
        case inputModes = "input_modes"
    }
}

struct QAPresetListResponse: Codable, Sendable {
    let items: [QAPresetItem]
}

struct QASuiteEnsureResponse: Codable, Sendable {
    let orchestrator: AgentModel?
    let specialists: [AgentModel]
    let group: ConversationModel?
    let createdIDs: [String]
    let existingIDs: [String]

    enum CodingKeys: String, CodingKey {
        case orchestrator, specialists, group
        case createdIDs = "created_ids"
        case existingIDs = "existing_ids"
    }
}

struct AgentModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let type: String
    let role: String
    let presetKey: String
    let name: String
    let avatar: String
    let description: String
    let endpointURL: String
    let systemPrompt: String
    let modelProvider: String
    let modelBaseURL: String
    let hasModelAPIKey: Bool
    let modelName: String
    let harnessConfig: HarnessConfigModel?
    let skills: [AgentSkillModel]
    let globalSkills: [String]
    let agentCardJSON: String
    let status: String
    /// Parsed once at decode time instead of re-parsing agentCardJSON on every view evaluation.
    let supportedInputModes: [String]

    enum CodingKeys: String, CodingKey {
        case id, type, role, name, avatar, description, status, skills, supportedInputModes
        case presetKey = "preset_key"
        case endpointURL = "endpoint_url"
        case systemPrompt = "system_prompt"
        case modelProvider = "model_provider"
        case modelBaseURL = "model_base_url"
        case hasModelAPIKey = "has_model_api_key"
        case modelName = "model_name"
        case harnessConfig = "harness_config"
        case globalSkills = "global_skills"
        case agentCardJSON = "agent_card_json"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        type = try c.decode(String.self, forKey: .type)
        role = try c.decodeIfPresent(String.self, forKey: .role) ?? "specialist"
        presetKey = try c.decodeIfPresent(String.self, forKey: .presetKey) ?? ""
        name = try c.decode(String.self, forKey: .name)
        avatar = try c.decodeIfPresent(String.self, forKey: .avatar) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        endpointURL = try c.decodeIfPresent(String.self, forKey: .endpointURL) ?? ""
        systemPrompt = try c.decodeIfPresent(String.self, forKey: .systemPrompt) ?? ""
        modelProvider = try c.decodeIfPresent(String.self, forKey: .modelProvider) ?? ""
        modelBaseURL = try c.decodeIfPresent(String.self, forKey: .modelBaseURL) ?? ""
        hasModelAPIKey = try c.decodeIfPresent(Bool.self, forKey: .hasModelAPIKey) ?? false
        modelName = try c.decodeIfPresent(String.self, forKey: .modelName) ?? ""
        harnessConfig = try c.decodeIfPresent(HarnessConfigModel.self, forKey: .harnessConfig)
        skills = try c.decodeIfPresent([AgentSkillModel].self, forKey: .skills) ?? []
        globalSkills = try c.decodeIfPresent([String].self, forKey: .globalSkills) ?? []
        agentCardJSON = try c.decodeIfPresent(String.self, forKey: .agentCardJSON) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "active"
        supportedInputModes = Self.parseInputModes(from: agentCardJSON)
    }

    private static func parseInputModes(from cardJSON: String) -> [String] {
        guard let data = cardJSON.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let modes = obj["defaultInputModes"] as? [String], !modes.isEmpty else {
            return ["text/plain"]
        }
        return modes
    }

    var isOrchestrator: Bool {
        role == "orchestrator"
    }

    var isHarnessEnabled: Bool {
        type == "hosted" && (harnessConfig?.enabled ?? false)
    }

    var hasA2AToolsEnabled: Bool {
        isHarnessEnabled && (harnessConfig?.toolGroups.contains("a2a") ?? false)
    }

    var hasCustomLLMConfig: Bool {
        !modelProvider.isEmpty || !modelBaseURL.isEmpty || hasModelAPIKey || !modelName.isEmpty
    }

    var modelBadgeText: String? {
        guard type == "hosted" else { return nil }
        let providerLabel = LLMProviderPreset.find(modelProvider)?.shortName ?? modelProvider
        if !providerLabel.isEmpty && !modelName.isEmpty {
            return "\(providerLabel) · \(modelName)"
        }
        if !modelName.isEmpty {
            return modelName
        }
        if !providerLabel.isEmpty {
            return providerLabel
        }
        if !modelBaseURL.isEmpty || hasModelAPIKey {
            return "独立 API"
        }
        return nil
    }

    var supportsImages: Bool {
        supportedInputModes.contains { $0.hasPrefix("image/") || $0 == "*/*" }
    }

    var supportsDocuments: Bool {
        supportedInputModes.contains { $0 == "application/pdf" || $0 == "text/*" || $0 == "*/*" }
    }
}

struct ConversationListResponse: Codable, Sendable {
    let items: [ConversationModel]
}

struct ConversationMemberModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let conversationID: String
    let agentID: String
    let a2aContextID: String
    let sortOrder: Int

    enum CodingKeys: String, CodingKey {
        case id
        case conversationID = "conversation_id"
        case agentID = "agent_id"
        case a2aContextID = "a2a_context_id"
        case sortOrder = "sort_order"
    }
}

struct ConversationModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let type: String
    let title: String
    let workingDir: String
    let groupMode: String
    let moderatorAgentID: String?
    let groupPolicy: String?
    let rollingSummary: String?
    let summaryUptoMsgID: String?
    let parentConversationID: String?
    let members: [ConversationMemberModel]?
    /// Parsed once at decode/init time instead of re-parsing groupPolicy on every view evaluation.
    let maxRounds: Int
    /// Parsed from groupPolicy (`auto_generate_conclusion_card`), controls auto generation after each round.
    let autoGenerateConclusionCard: Bool

    enum CodingKeys: String, CodingKey {
        case id, type, title, members, maxRounds
        case workingDir = "working_dir"
        case groupMode = "group_mode"
        case moderatorAgentID = "moderator_agent_id"
        case groupPolicy = "group_policy"
        case rollingSummary = "rolling_summary"
        case summaryUptoMsgID = "summary_upto_msg_id"
        case parentConversationID = "parent_conversation_id"
    }

    init(
        id: String,
        type: String,
        title: String,
        workingDir: String,
        groupMode: String,
        moderatorAgentID: String?,
        groupPolicy: String? = nil,
        rollingSummary: String?,
        summaryUptoMsgID: String?,
        parentConversationID: String? = nil,
        members: [ConversationMemberModel]?
    ) {
        self.id = id
        self.type = type
        self.title = title
        self.workingDir = workingDir
        self.groupMode = groupMode
        self.moderatorAgentID = moderatorAgentID
        self.groupPolicy = groupPolicy
        self.rollingSummary = rollingSummary
        self.summaryUptoMsgID = summaryUptoMsgID
        self.parentConversationID = parentConversationID
        self.members = members
        self.maxRounds = Self.parseMaxRounds(from: groupPolicy)
        self.autoGenerateConclusionCard = Self.parseAutoGenerateConclusionCard(from: groupPolicy)
    }

    private static func parseGroupPolicyObject(from groupPolicy: String?) -> [String: Any]? {
        guard let raw = groupPolicy, !raw.isEmpty,
              let data = raw.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            return nil
        }
        return obj
    }

    private static func parseMaxRounds(from groupPolicy: String?) -> Int {
        guard let rounds = parseGroupPolicyObject(from: groupPolicy)?["max_rounds"] as? Int else {
            return 1
        }
        return min(max(rounds, 1), 5)
    }

    private static func parseAutoGenerateConclusionCard(from groupPolicy: String?) -> Bool {
        guard let obj = parseGroupPolicyObject(from: groupPolicy) else { return false }
        if let flag = obj["auto_generate_conclusion_card"] as? Bool { return flag }
        if let num = obj["auto_generate_conclusion_card"] as? NSNumber { return num.boolValue }
        return false
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        type = try c.decode(String.self, forKey: .type)
        title = try c.decode(String.self, forKey: .title)
        workingDir = try c.decodeIfPresent(String.self, forKey: .workingDir) ?? ""
        groupMode = try c.decodeIfPresent(String.self, forKey: .groupMode) ?? "broadcast"
        moderatorAgentID = try c.decodeIfPresent(String.self, forKey: .moderatorAgentID)
        groupPolicy = try c.decodeIfPresent(String.self, forKey: .groupPolicy)
        rollingSummary = try c.decodeIfPresent(String.self, forKey: .rollingSummary)
        summaryUptoMsgID = try c.decodeIfPresent(String.self, forKey: .summaryUptoMsgID)
        parentConversationID = try c.decodeIfPresent(String.self, forKey: .parentConversationID)
        members = try c.decodeIfPresent([ConversationMemberModel].self, forKey: .members)
        maxRounds = Self.parseMaxRounds(from: groupPolicy)
        autoGenerateConclusionCard = Self.parseAutoGenerateConclusionCard(from: groupPolicy)
    }

    func updatingSummary(rollingSummary: String?, summaryUptoMsgID: String?) -> ConversationModel {
        ConversationModel(
            id: id,
            type: type,
            title: title,
            workingDir: workingDir,
            groupMode: groupMode,
            moderatorAgentID: moderatorAgentID,
            groupPolicy: groupPolicy,
            rollingSummary: rollingSummary,
            summaryUptoMsgID: summaryUptoMsgID,
            members: members
        )
    }

    var isGroup: Bool {
        type == "group"
    }

    var memberAgentIDs: [String] {
        (members ?? []).map(\.agentID)
    }
}

struct MessageFilePart: Codable, Equatable, Sendable {
    let name: String?
    let mimeType: String?
    let uri: String?

    var attachmentID: String? {
        guard let uri, uri.hasPrefix("attachment://") else { return nil }
        return String(uri.dropFirst("attachment://".count))
    }

    var isImage: Bool {
        (mimeType ?? "").lowercased().hasPrefix("image/")
    }
}

struct HarnessToolEvent: Codable, Identifiable, Equatable, Sendable {
    let executionID: String
    let approvalID: String?
    let toolCallID: String
    let stepIndex: Int
    let toolName: String
    let displayName: String
    let toolGroup: String
    let riskLevel: String
    let summary: String
    let argumentsJSON: String
    var status: String
    var output: String?
    var error: String?
    var attachmentID: String?
    var durationMS: Int64?

    var id: String {
        executionID.isEmpty ? toolCallID : executionID
    }

    enum CodingKeys: String, CodingKey {
        case status, output, error, summary
        case executionID = "execution_id"
        case approvalID = "approval_id"
        case toolCallID = "tool_call_id"
        case stepIndex = "step_index"
        case toolName = "tool_name"
        case displayName = "display_name"
        case toolGroup = "tool_group"
        case riskLevel = "risk_level"
        case argumentsJSON = "arguments_json"
        case attachmentID = "attachment_id"
        case durationMS = "duration_ms"
    }

    init(
        executionID: String,
        approvalID: String?,
        toolCallID: String,
        stepIndex: Int,
        toolName: String,
        displayName: String,
        toolGroup: String,
        riskLevel: String,
        summary: String,
        argumentsJSON: String,
        status: String,
        output: String?,
        error: String?,
        attachmentID: String?,
        durationMS: Int64?
    ) {
        self.executionID = executionID
        self.approvalID = approvalID
        self.toolCallID = toolCallID
        self.stepIndex = stepIndex
        self.toolName = toolName
        self.displayName = displayName
        self.toolGroup = toolGroup
        self.riskLevel = riskLevel
        self.summary = summary
        self.argumentsJSON = argumentsJSON
        self.status = status
        self.output = output
        self.error = error
        self.attachmentID = attachmentID
        self.durationMS = durationMS
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        executionID = try c.decodeIfPresent(String.self, forKey: .executionID) ?? ""
        approvalID = try c.decodeIfPresent(String.self, forKey: .approvalID)
        toolCallID = try c.decodeIfPresent(String.self, forKey: .toolCallID) ?? ""
        stepIndex = try c.decodeIfPresent(Int.self, forKey: .stepIndex) ?? 1
        toolName = try c.decodeIfPresent(String.self, forKey: .toolName) ?? "tool"
        displayName = try c.decodeIfPresent(String.self, forKey: .displayName) ?? toolName
        toolGroup = try c.decodeIfPresent(String.self, forKey: .toolGroup) ?? "shell"
        riskLevel = try c.decodeIfPresent(String.self, forKey: .riskLevel) ?? "exec"
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        argumentsJSON = try c.decodeIfPresent(String.self, forKey: .argumentsJSON) ?? "{}"
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "running"
        output = try c.decodeIfPresent(String.self, forKey: .output)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        attachmentID = try c.decodeIfPresent(String.self, forKey: .attachmentID)
        durationMS = try c.decodeIfPresent(Int64.self, forKey: .durationMS)
    }
}

// MARK: - QA Governance (Isolation, Evidence Chain, Scope Whitelist & 5xx Circuit Breaker)

struct ScopePolicyModel: Codable, Equatable, Sendable {
    var enforceScope: Bool
    var allowedDomains: [String]
    var allowedCIDRs: [String]

    enum CodingKeys: String, CodingKey {
        case enforceScope = "enforce_scope"
        case allowedDomains = "allowed_domains"
        case allowedCIDRs = "allowed_cidrs"
    }

    init(enforceScope: Bool = true, allowedDomains: [String] = ["localhost", "127.0.0.1", "*.local", "*.test"], allowedCIDRs: [String] = ["127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"]) {
        self.enforceScope = enforceScope
        self.allowedDomains = allowedDomains
        self.allowedCIDRs = allowedCIDRs
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enforceScope = try c.decodeIfPresent(Bool.self, forKey: .enforceScope) ?? true
        allowedDomains = try c.decodeIfPresent([String].self, forKey: .allowedDomains) ?? []
        allowedCIDRs = try c.decodeIfPresent([String].self, forKey: .allowedCIDRs) ?? []
    }
}

struct CircuitBreakerConfigModel: Codable, Equatable, Sendable {
    var enabled: Bool
    var max5xxRate: Double
    var minSamples: Int
    var max5xxCount: Int
    var probeIntervalSec: Int
    var probeTimeoutSec: Int
    var probePath: String

    enum CodingKeys: String, CodingKey {
        case enabled
        case max5xxRate = "max_5xx_rate"
        case minSamples = "min_samples"
        case max5xxCount = "max_5xx_count"
        case probeIntervalSec = "probe_interval_sec"
        case probeTimeoutSec = "probe_timeout_sec"
        case probePath = "probe_path"
    }

    init(enabled: Bool = true, max5xxRate: Double = 0.20, minSamples: Int = 5, max5xxCount: Int = 5, probeIntervalSec: Int = 3, probeTimeoutSec: Int = 3, probePath: String = "") {
        self.enabled = enabled
        self.max5xxRate = max5xxRate
        self.minSamples = minSamples
        self.max5xxCount = max5xxCount
        self.probeIntervalSec = probeIntervalSec
        self.probeTimeoutSec = probeTimeoutSec
        self.probePath = probePath
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        max5xxRate = try c.decodeIfPresent(Double.self, forKey: .max5xxRate) ?? 0.20
        minSamples = try c.decodeIfPresent(Int.self, forKey: .minSamples) ?? 5
        max5xxCount = try c.decodeIfPresent(Int.self, forKey: .max5xxCount) ?? 5
        probeIntervalSec = try c.decodeIfPresent(Int.self, forKey: .probeIntervalSec) ?? 3
        probeTimeoutSec = try c.decodeIfPresent(Int.self, forKey: .probeTimeoutSec) ?? 3
        probePath = try c.decodeIfPresent(String.self, forKey: .probePath) ?? ""
    }
}

struct QAGuardrailPolicyModel: Codable, Equatable, Sendable {
    var stagedExecution: Bool
    var isolateHeavySequential: Bool
    var requireEvidenceChain: Bool
    var tenantPool: [String]
    var scope: ScopePolicyModel
    var circuitBreaker: CircuitBreakerConfigModel

    enum CodingKeys: String, CodingKey {
        case scope
        case stagedExecution = "staged_execution"
        case isolateHeavySequential = "isolate_heavy_sequential"
        case requireEvidenceChain = "require_evidence_chain"
        case tenantPool = "tenant_pool"
        case circuitBreaker = "circuit_breaker"
    }

    static let defaultPolicy = QAGuardrailPolicyModel(
        stagedExecution: true,
        isolateHeavySequential: true,
        requireEvidenceChain: true,
        tenantPool: ["qa-tenant-alpha", "qa-tenant-beta", "qa-tenant-gamma", "qa-tenant-delta"],
        scope: ScopePolicyModel(),
        circuitBreaker: CircuitBreakerConfigModel()
    )

    init(
        stagedExecution: Bool = true,
        isolateHeavySequential: Bool = true,
        requireEvidenceChain: Bool = true,
        tenantPool: [String] = ["qa-tenant-alpha", "qa-tenant-beta", "qa-tenant-gamma", "qa-tenant-delta"],
        scope: ScopePolicyModel = ScopePolicyModel(),
        circuitBreaker: CircuitBreakerConfigModel = CircuitBreakerConfigModel()
    ) {
        self.stagedExecution = stagedExecution
        self.isolateHeavySequential = isolateHeavySequential
        self.requireEvidenceChain = requireEvidenceChain
        self.tenantPool = tenantPool
        self.scope = scope
        self.circuitBreaker = circuitBreaker
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        stagedExecution = try c.decodeIfPresent(Bool.self, forKey: .stagedExecution) ?? true
        isolateHeavySequential = try c.decodeIfPresent(Bool.self, forKey: .isolateHeavySequential) ?? true
        requireEvidenceChain = try c.decodeIfPresent(Bool.self, forKey: .requireEvidenceChain) ?? true
        tenantPool = try c.decodeIfPresent([String].self, forKey: .tenantPool) ?? []
        scope = try c.decodeIfPresent(ScopePolicyModel.self, forKey: .scope) ?? ScopePolicyModel()
        circuitBreaker = try c.decodeIfPresent(CircuitBreakerConfigModel.self, forKey: .circuitBreaker) ?? CircuitBreakerConfigModel()
    }
}

struct ScopeCheckResponse: Codable, Equatable, Sendable {
    let allowed: Bool
    let url: String
    let reason: String
}

struct TestContextModel: Codable, Equatable, Sendable {
    let runID: String
    let stageName: String
    let stageKind: String
    let targetURL: String?
    let tenantID: String
    let accountID: String
    let dataPrefix: String
    let sandboxDir: String
    let requireEvidenceChain: Bool

    enum CodingKeys: String, CodingKey {
        case runID = "run_id"
        case stageName = "stage_name"
        case stageKind = "stage_kind"
        case targetURL = "target_url"
        case tenantID = "tenant_id"
        case accountID = "account_id"
        case dataPrefix = "data_prefix"
        case sandboxDir = "sandbox_dir"
        case requireEvidenceChain = "require_evidence_chain"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        runID = try c.decodeIfPresent(String.self, forKey: .runID) ?? ""
        stageName = try c.decodeIfPresent(String.self, forKey: .stageName) ?? ""
        stageKind = try c.decodeIfPresent(String.self, forKey: .stageKind) ?? ""
        targetURL = try c.decodeIfPresent(String.self, forKey: .targetURL)
        tenantID = try c.decodeIfPresent(String.self, forKey: .tenantID) ?? ""
        accountID = try c.decodeIfPresent(String.self, forKey: .accountID) ?? ""
        dataPrefix = try c.decodeIfPresent(String.self, forKey: .dataPrefix) ?? ""
        sandboxDir = try c.decodeIfPresent(String.self, forKey: .sandboxDir) ?? ""
        requireEvidenceChain = try c.decodeIfPresent(Bool.self, forKey: .requireEvidenceChain) ?? true
    }
}

struct EvidenceItemModel: Codable, Equatable, Sendable {
    let type: String
    let title: String?
    let artifactPath: String?
    let toolExecutionID: String?
    let httpRequest: String?
    let httpResponse: String?
    let reproScript: String?
    let consoleErrors: [String]?
    let domSnapshot: String?
    let verified: Bool
    let verifyNote: String?

    enum CodingKeys: String, CodingKey {
        case type, title, verified
        case artifactPath = "artifact_path"
        case toolExecutionID = "tool_execution_id"
        case httpRequest = "http_request"
        case httpResponse = "http_response"
        case reproScript = "repro_script"
        case consoleErrors = "console_errors"
        case domSnapshot = "dom_snapshot"
        case verifyNote = "verify_note"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? "tool_output"
        title = try c.decodeIfPresent(String.self, forKey: .title)
        artifactPath = try c.decodeIfPresent(String.self, forKey: .artifactPath)
        toolExecutionID = try c.decodeIfPresent(String.self, forKey: .toolExecutionID)
        httpRequest = try c.decodeIfPresent(String.self, forKey: .httpRequest)
        httpResponse = try c.decodeIfPresent(String.self, forKey: .httpResponse)
        reproScript = try c.decodeIfPresent(String.self, forKey: .reproScript)
        consoleErrors = try c.decodeIfPresent([String].self, forKey: .consoleErrors)
        domSnapshot = try c.decodeIfPresent(String.self, forKey: .domSnapshot)
        verified = try c.decodeIfPresent(Bool.self, forKey: .verified) ?? false
        verifyNote = try c.decodeIfPresent(String.self, forKey: .verifyNote)
    }
}

struct QAFindingModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let runID: String?
    let agentID: String?
    let agentName: String?
    let stage: String?
    let skill: String?
    let title: String
    let severity: String
    let description: String
    let classification: String // confirmed_defect | suspected_alert
    let evidence: [EvidenceItemModel]
    let downgradeReason: String?
    let recommendation: String?

    var isConfirmedDefect: Bool {
        classification == "confirmed_defect"
    }

    enum CodingKeys: String, CodingKey {
        case id, stage, skill, title, severity, description, classification, evidence, recommendation
        case runID = "run_id"
        case agentID = "agent_id"
        case agentName = "agent_name"
        case downgradeReason = "downgrade_reason"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        runID = try c.decodeIfPresent(String.self, forKey: .runID)
        agentID = try c.decodeIfPresent(String.self, forKey: .agentID)
        agentName = try c.decodeIfPresent(String.self, forKey: .agentName)
        stage = try c.decodeIfPresent(String.self, forKey: .stage)
        skill = try c.decodeIfPresent(String.self, forKey: .skill)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? "未命名测试发现"
        severity = try c.decodeIfPresent(String.self, forKey: .severity) ?? "P2"
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        classification = try c.decodeIfPresent(String.self, forKey: .classification) ?? "suspected_alert"
        evidence = try c.decodeIfPresent([EvidenceItemModel].self, forKey: .evidence) ?? []
        downgradeReason = try c.decodeIfPresent(String.self, forKey: .downgradeReason)
        recommendation = try c.decodeIfPresent(String.self, forKey: .recommendation)
    }
}

struct CircuitBreakerStateModel: Codable, Equatable, Sendable {
    let enabled: Bool
    let tripped: Bool
    let reason: String?
    let observedTotal: Int
    let observed5xx: Int
    let observed5xxRate: Double
    let max5xxRate: Double
    let max5xxCount: Int
    let canceledTasksCount: Int

    enum CodingKeys: String, CodingKey {
        case enabled, tripped, reason
        case observedTotal = "observed_total"
        case observed5xx = "observed_5xx"
        case observed5xxRate = "observed_5xx_rate"
        case max5xxRate = "max_5xx_rate"
        case max5xxCount = "max_5xx_count"
        case canceledTasksCount = "canceled_tasks_count"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        tripped = try c.decodeIfPresent(Bool.self, forKey: .tripped) ?? false
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        observedTotal = try c.decodeIfPresent(Int.self, forKey: .observedTotal) ?? 0
        observed5xx = try c.decodeIfPresent(Int.self, forKey: .observed5xx) ?? 0
        observed5xxRate = try c.decodeIfPresent(Double.self, forKey: .observed5xxRate) ?? 0
        max5xxRate = try c.decodeIfPresent(Double.self, forKey: .max5xxRate) ?? 0.20
        max5xxCount = try c.decodeIfPresent(Int.self, forKey: .max5xxCount) ?? 5
        canceledTasksCount = try c.decodeIfPresent(Int.self, forKey: .canceledTasksCount) ?? 0
    }
}

struct QAStageTaskResultModel: Codable, Identifiable, Equatable, Sendable {
    let agentID: String
    let agentName: String
    let skill: String?
    let taskID: String?
    let status: String
    let durationMS: Int64
    let error: String?
    let testContext: TestContextModel?
    let confirmedCount: Int
    let suspectedCount: Int

    var id: String {
        // taskID is unique per stage task; fall back to a composite key including agent/skill/tenant.
        if let taskID, !taskID.isEmpty {
            return "\(taskID)-\(agentID)-\(skill ?? "")"
        }
        return "\(agentID)-\(skill ?? "")-\(testContext?.tenantID ?? "")-\(agentName)"
    }

    enum CodingKeys: String, CodingKey {
        case skill, status, error
        case agentID = "agent_id"
        case agentName = "agent_name"
        case taskID = "task_id"
        case durationMS = "duration_ms"
        case testContext = "test_context"
        case confirmedCount = "confirmed_count"
        case suspectedCount = "suspected_count"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agentID = try c.decodeIfPresent(String.self, forKey: .agentID) ?? ""
        agentName = try c.decodeIfPresent(String.self, forKey: .agentName) ?? ""
        skill = try c.decodeIfPresent(String.self, forKey: .skill)
        taskID = try c.decodeIfPresent(String.self, forKey: .taskID)
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "pending"
        durationMS = try c.decodeIfPresent(Int64.self, forKey: .durationMS) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
        testContext = try c.decodeIfPresent(TestContextModel.self, forKey: .testContext)
        confirmedCount = try c.decodeIfPresent(Int.self, forKey: .confirmedCount) ?? 0
        suspectedCount = try c.decodeIfPresent(Int.self, forKey: .suspectedCount) ?? 0
    }
}

struct QAStageSummaryModel: Codable, Identifiable, Equatable, Sendable {
    let stageIndex: Int
    let name: String
    let kind: String
    let mode: String
    let status: String
    let durationMS: Int64
    let tasks: [QAStageTaskResultModel]

    var id: Int { stageIndex }

    enum CodingKeys: String, CodingKey {
        case name, kind, mode, status, tasks
        case stageIndex = "stage_index"
        case durationMS = "duration_ms"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        stageIndex = try c.decodeIfPresent(Int.self, forKey: .stageIndex) ?? 1
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? "readonly_light"
        mode = try c.decodeIfPresent(String.self, forKey: .mode) ?? "parallel"
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "pending"
        durationMS = try c.decodeIfPresent(Int64.self, forKey: .durationMS) ?? 0
        tasks = try c.decodeIfPresent([QAStageTaskResultModel].self, forKey: .tasks) ?? []
    }
}

struct QARunRecordModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let conversationID: String
    let targetURL: String
    let status: String
    let summary: String
    let scope: ScopePolicyModel
    let circuitBreaker: CircuitBreakerStateModel
    let stages: [QAStageSummaryModel]
    let findings: [QAFindingModel]
    let confirmedDefects: Int
    let suspectedAlerts: Int
    let startedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, status, summary, scope, stages, findings
        case conversationID = "conversation_id"
        case targetURL = "target_url"
        case circuitBreaker = "circuit_breaker"
        case confirmedDefects = "confirmed_defects"
        case suspectedAlerts = "suspected_alerts"
        case startedAt = "started_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID) ?? ""
        targetURL = try c.decodeIfPresent(String.self, forKey: .targetURL) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? ""
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        scope = try c.decodeIfPresent(ScopePolicyModel.self, forKey: .scope) ?? ScopePolicyModel()
        circuitBreaker = try c.decodeIfPresent(CircuitBreakerStateModel.self, forKey: .circuitBreaker) ?? (try JSONDecoder().decode(CircuitBreakerStateModel.self, from: Data("{}".utf8)))
        stages = try c.decodeIfPresent([QAStageSummaryModel].self, forKey: .stages) ?? []
        findings = try c.decodeIfPresent([QAFindingModel].self, forKey: .findings) ?? []
        confirmedDefects = try c.decodeIfPresent(Int.self, forKey: .confirmedDefects) ?? 0
        suspectedAlerts = try c.decodeIfPresent(Int.self, forKey: .suspectedAlerts) ?? 0
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
    }
}

struct QARunListResponse: Codable, Sendable {
    let items: [QARunRecordModel]
}

struct QAGovernanceEventModel: Codable, Identifiable, Equatable, Sendable {
    let eventType: String
    let runID: String
    let targetURL: String?
    let status: String?
    let reason: String?
    let summary: String?
    let stageIndex: Int?
    let stageName: String?
    let stageKind: String?
    let mode: String?
    let confirmedDefects: Int?
    let suspectedAlerts: Int?
    let circuitBreaker: CircuitBreakerStateModel?

    var id: String {
        "\(runID)-\(eventType)-\(stageIndex ?? 0)-\(status ?? "")"
    }

    enum CodingKeys: String, CodingKey {
        case status, reason, summary, mode
        case eventType = "event_type"
        case runID = "run_id"
        case targetURL = "target_url"
        case stageIndex = "stage_index"
        case stageName = "stage_name"
        case stageKind = "stage_kind"
        case confirmedDefects = "confirmed_defects"
        case suspectedAlerts = "suspected_alerts"
        case circuitBreaker = "circuit_breaker"
    }

    init(
        eventType: String,
        runID: String,
        targetURL: String? = nil,
        status: String? = nil,
        reason: String? = nil,
        summary: String? = nil,
        stageIndex: Int? = nil,
        stageName: String? = nil,
        stageKind: String? = nil,
        mode: String? = nil,
        confirmedDefects: Int? = nil,
        suspectedAlerts: Int? = nil,
        circuitBreaker: CircuitBreakerStateModel? = nil
    ) {
        self.eventType = eventType
        self.runID = runID
        self.targetURL = targetURL
        self.status = status
        self.reason = reason
        self.summary = summary
        self.stageIndex = stageIndex
        self.stageName = stageName
        self.stageKind = stageKind
        self.mode = mode
        self.confirmedDefects = confirmedDefects
        self.suspectedAlerts = suspectedAlerts
        self.circuitBreaker = circuitBreaker
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        eventType = try c.decodeIfPresent(String.self, forKey: .eventType) ?? "update"
        runID = try c.decodeIfPresent(String.self, forKey: .runID) ?? ""
        targetURL = try c.decodeIfPresent(String.self, forKey: .targetURL)
        status = try c.decodeIfPresent(String.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        summary = try c.decodeIfPresent(String.self, forKey: .summary)
        stageIndex = try c.decodeIfPresent(Int.self, forKey: .stageIndex)
        stageName = try c.decodeIfPresent(String.self, forKey: .stageName)
        stageKind = try c.decodeIfPresent(String.self, forKey: .stageKind)
        mode = try c.decodeIfPresent(String.self, forKey: .mode)
        confirmedDefects = try c.decodeIfPresent(Int.self, forKey: .confirmedDefects)
        suspectedAlerts = try c.decodeIfPresent(Int.self, forKey: .suspectedAlerts)
        circuitBreaker = try c.decodeIfPresent(CircuitBreakerStateModel.self, forKey: .circuitBreaker)
    }
}

struct MessageDataPart: Codable, Equatable, Sendable {
    let type: String?
    var events: [HarnessToolEvent]?
    var findings: [QAFindingModel]?
    var governanceEvents: [QAGovernanceEventModel]?

    enum CodingKeys: String, CodingKey {
        case type, events, findings
        case governanceEvents = "governance_events"
    }

    init(
        type: String? = nil,
        events: [HarnessToolEvent]? = nil,
        findings: [QAFindingModel]? = nil,
        governanceEvents: [QAGovernanceEventModel]? = nil
    ) {
        self.type = type
        self.events = events
        self.findings = findings
        self.governanceEvents = governanceEvents
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decodeIfPresent(String.self, forKey: .type)
        if type == "qa_governance" {
            events = nil
            findings = nil
            if let ge = try? c.decodeIfPresent([QAGovernanceEventModel].self, forKey: .governanceEvents) {
                governanceEvents = ge
            } else {
                governanceEvents = try? c.decodeIfPresent([QAGovernanceEventModel].self, forKey: .events)
            }
        } else if type == "qa_findings" {
            events = nil
            governanceEvents = nil
            findings = try? c.decodeIfPresent([QAFindingModel].self, forKey: .findings)
        } else if type == "task_checkpoint" {
            events = nil
            findings = nil
            governanceEvents = nil
        } else {
            events = try? c.decodeIfPresent([HarnessToolEvent].self, forKey: .events)
            findings = try? c.decodeIfPresent([QAFindingModel].self, forKey: .findings)
            governanceEvents = try? c.decodeIfPresent([QAGovernanceEventModel].self, forKey: .governanceEvents)
        }
    }
}

struct MessagePart: Codable, Equatable, Sendable {
    let kind: String
    let text: String?
    let file: MessageFilePart?
    let data: MessageDataPart?

    init(kind: String, text: String? = nil, file: MessageFilePart? = nil, data: MessageDataPart? = nil) {
        self.kind = kind
        self.text = text
        self.file = file
        self.data = data
    }
}

struct MessageListResponse: Codable, Sendable {
    let items: [MessageModel]
    let total: Int
    let hasMoreBefore: Bool
    let hasMoreAfter: Bool
    let oldestID: String?
    let newestID: String?
    let cacheHit: Bool

    enum CodingKeys: String, CodingKey {
        case items, total
        case hasMoreBefore = "has_more_before"
        case hasMoreAfter = "has_more_after"
        case oldestID = "oldest_id"
        case newestID = "newest_id"
        case cacheHit = "cache_hit"
    }

    init(
        items: [MessageModel],
        total: Int? = nil,
        hasMoreBefore: Bool = false,
        hasMoreAfter: Bool = false,
        oldestID: String? = nil,
        newestID: String? = nil,
        cacheHit: Bool = false
    ) {
        self.items = items
        self.total = total ?? items.count
        self.hasMoreBefore = hasMoreBefore
        self.hasMoreAfter = hasMoreAfter
        self.oldestID = oldestID ?? items.first?.id
        self.newestID = newestID ?? items.last?.id
        self.cacheHit = cacheHit
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.decodeIfPresent([MessageModel].self, forKey: .items) ?? []
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? items.count
        hasMoreBefore = try c.decodeIfPresent(Bool.self, forKey: .hasMoreBefore) ?? false
        hasMoreAfter = try c.decodeIfPresent(Bool.self, forKey: .hasMoreAfter) ?? false
        oldestID = try c.decodeIfPresent(String.self, forKey: .oldestID) ?? items.first?.id
        newestID = try c.decodeIfPresent(String.self, forKey: .newestID) ?? items.last?.id
        cacheHit = try c.decodeIfPresent(Bool.self, forKey: .cacheHit) ?? false
    }
}

struct MessageSearchHitModel: Codable, Identifiable, Equatable, Sendable {
    let messageID: String
    let conversationID: String
    let conversationTitle: String
    let conversationType: String
    let senderType: String
    let senderAgentID: String?
    let snippet: String
    let createdAt: String

    var id: String { messageID }

    enum CodingKeys: String, CodingKey {
        case messageID = "message_id"
        case conversationID = "conversation_id"
        case conversationTitle = "conversation_title"
        case conversationType = "conversation_type"
        case senderType = "sender_type"
        case senderAgentID = "sender_agent_id"
        case snippet
        case createdAt = "created_at"
    }
}

struct MessageSearchResponse: Codable, Sendable {
    let items: [MessageSearchHitModel]
    let total: Int
}

struct MessageModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let conversationID: String
    let senderType: String
    let senderAgentID: String?
    var partsJSON: String
    var status: String
    var errorMessage: String?
    var latencyMS: Int64?
    var createdAt: String?
    private var cachedParts: [MessagePart]
    private var cachedDisplayText: String
    private var cachedFileParts: [MessageFilePart]
    private var cachedToolEvents: [HarnessToolEvent]
    private var cachedQAFindings: [QAFindingModel]
    private var cachedQAGovernanceEvents: [QAGovernanceEventModel]
    private var cachedCharCount: Int
    private var cachedCJKScalarCount: Int
    private var cachedOtherScalarCount: Int
    private(set) var contentVersion: Int

    init(
        id: String,
        conversationID: String,
        senderType: String,
        senderAgentID: String?,
        partsJSON: String = #"[{"kind":"text","text":""}]"#,
        status: String = "streaming",
        errorMessage: String? = nil,
        latencyMS: Int64? = nil,
        createdAt: String? = nil
    ) {
        self.id = id
        self.conversationID = conversationID
        self.senderType = senderType
        self.senderAgentID = senderAgentID
        self.partsJSON = partsJSON
        self.status = status
        self.errorMessage = errorMessage
        self.latencyMS = latencyMS
        self.createdAt = createdAt
        let parsed = Self.parseParts(from: partsJSON)
        self.cachedParts = parsed
        let derived = Self.deriveCaches(from: parsed)
        self.cachedDisplayText = derived.displayText
        self.cachedFileParts = derived.fileParts
        self.cachedToolEvents = derived.toolEvents
        self.cachedQAFindings = derived.qaFindings
        self.cachedQAGovernanceEvents = derived.qaGovernanceEvents
        self.cachedCharCount = derived.charCount
        self.cachedCJKScalarCount = derived.cjkCount
        self.cachedOtherScalarCount = derived.otherCount
        self.contentVersion = 0
    }

    enum CodingKeys: String, CodingKey {
        case id, status
        case conversationID = "conversation_id"
        case senderType = "sender_type"
        case senderAgentID = "sender_agent_id"
        case partsJSON = "parts_json"
        case errorMessage = "error_message"
        case latencyMS = "latency_ms"
        case createdAt = "created_at"
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decode(String.self, forKey: .id)
        conversationID = try container.decode(String.self, forKey: .conversationID)
        senderType = try container.decode(String.self, forKey: .senderType)
        senderAgentID = try container.decodeIfPresent(String.self, forKey: .senderAgentID)
        partsJSON = try container.decode(String.self, forKey: .partsJSON)
        status = try container.decode(String.self, forKey: .status)
        errorMessage = try container.decodeIfPresent(String.self, forKey: .errorMessage)
        latencyMS = try container.decodeIfPresent(Int64.self, forKey: .latencyMS)
        createdAt = try container.decodeIfPresent(String.self, forKey: .createdAt)
        let parsed = Self.parseParts(from: partsJSON)
        cachedParts = parsed
        let derived = Self.deriveCaches(from: parsed)
        cachedDisplayText = derived.displayText
        cachedFileParts = derived.fileParts
        cachedToolEvents = derived.toolEvents
        cachedQAFindings = derived.qaFindings
        cachedQAGovernanceEvents = derived.qaGovernanceEvents
        cachedCharCount = derived.charCount
        cachedCJKScalarCount = derived.cjkCount
        cachedOtherScalarCount = derived.otherCount
        contentVersion = 0
    }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(id, forKey: .id)
        try container.encode(conversationID, forKey: .conversationID)
        try container.encode(senderType, forKey: .senderType)
        try container.encodeIfPresent(senderAgentID, forKey: .senderAgentID)
        // Ensure streamed deltas are reflected in serialized partsJSON for disk cache persistence.
        let serializedPartsJSON: String
        if contentVersion > 0,
           let data = try? JSONEncoder().encode(cachedParts),
           let str = String(data: data, encoding: .utf8) {
            serializedPartsJSON = str
        } else {
            serializedPartsJSON = partsJSON
        }
        try container.encode(serializedPartsJSON, forKey: .partsJSON)
        try container.encode(status, forKey: .status)
        try container.encodeIfPresent(errorMessage, forKey: .errorMessage)
        try container.encodeIfPresent(latencyMS, forKey: .latencyMS)
        try container.encodeIfPresent(createdAt, forKey: .createdAt)
    }

    private struct DerivedPartsCache {
        let displayText: String
        let fileParts: [MessageFilePart]
        let toolEvents: [HarnessToolEvent]
        let qaFindings: [QAFindingModel]
        let qaGovernanceEvents: [QAGovernanceEventModel]
        let charCount: Int
        let cjkCount: Int
        let otherCount: Int
    }

    private static func deriveCaches(from parts: [MessagePart]) -> DerivedPartsCache {
        var textSegments: [String] = []
        var files: [MessageFilePart] = []
        var tools: [HarnessToolEvent] = []
        var findings: [QAFindingModel] = []
        var govEvents: [QAGovernanceEventModel] = []

        for part in parts {
            switch part.kind {
            case "text":
                if let t = part.text {
                    textSegments.append(t)
                }
            case "file":
                if let f = part.file {
                    files.append(f)
                }
            case "data":
                if let data = part.data {
                    switch data.type {
                    case "tool_events":
                        if let evs = data.events { tools.append(contentsOf: evs) }
                    case "qa_findings":
                        if let fs = data.findings { findings.append(contentsOf: fs) }
                    case "qa_governance":
                        if let gs = data.governanceEvents { govEvents.append(contentsOf: gs) }
                    default:
                        break
                    }
                }
            default:
                break
            }
        }

        let joined = textSegments.count == 1 ? textSegments[0] : textSegments.joined(separator: "\n")
        let counts = Self.countScalars(in: joined)
        return DerivedPartsCache(
            displayText: joined,
            fileParts: files,
            toolEvents: tools,
            qaFindings: findings,
            qaGovernanceEvents: govEvents,
            charCount: counts.total,
            cjkCount: counts.cjk,
            otherCount: counts.other
        )
    }

    private static func countScalars(in text: String) -> (total: Int, cjk: Int, other: Int) {
        var total = 0
        var cjk = 0
        var other = 0
        for scalar in text.unicodeScalars {
            total += 1
            let v = scalar.value
            if (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3000...0x303F).contains(v) || (0xFF00...0xFFEF).contains(v) {
                cjk += 1
            } else {
                other += 1
            }
        }
        return (total, cjk, other)
    }

    private static func parseParts(from raw: String) -> [MessagePart] {
        guard let data = raw.data(using: .utf8),
              let parts = try? JSONDecoder().decode([MessagePart].self, from: data) else {
            return [MessagePart(kind: "text", text: raw)]
        }
        return parts
    }

    var decodedParts: [MessagePart] {
        cachedParts
    }

    var displayText: String {
        cachedDisplayText
    }

    var fileParts: [MessageFilePart] {
        cachedFileParts
    }

    var toolEvents: [HarnessToolEvent] {
        cachedToolEvents
    }

    var qaFindings: [QAFindingModel] {
        cachedQAFindings
    }

    var qaGovernanceEvents: [QAGovernanceEventModel] {
        cachedQAGovernanceEvents
    }

    var cachedTextScalarMetrics: (total: Int, cjk: Int, other: Int) {
        (cachedCharCount, cachedCJKScalarCount, cachedOtherScalarCount)
    }

    mutating func bumpVersionBeyond(_ previousVersion: Int) {
        if contentVersion <= previousVersion {
            contentVersion = previousVersion &+ 1
        }
    }

    var isProcessing: Bool {
        status == "streaming" || status == "pending"
    }

    var processItemCount: Int {
        toolEvents.count + qaGovernanceEvents.count + qaFindings.count
    }

    var textLineCount: Int {
        let text = displayText
        guard !text.isEmpty else { return 0 }
        return text.reduce(1) { count, ch in
            ch == "\n" ? count + 1 : count
        }
    }

    /// Whether the message output is considered long enough to auto-compress into a live summary while processing.
    var isLongOutput: Bool {
        let charCount = displayText.count
        let procCount = processItemCount
        if procCount >= 3 { return true }
        if charCount >= 450 { return true }
        if textLineCount >= 10 { return true }
        if procCount >= 1 && charCount >= 240 { return true }
        if procCount >= 2 && charCount >= 120 { return true }
        return false
    }

    /// Structured compressed summary extracted from this message (memoized via MessageRenderCache).
    var messageSummary: AgentMessageSummary {
        MessageRenderCache.shared.summary(for: self)
    }

    var collapsedPreviewText: String {
        let summary = messageSummary
        if !summary.headline.isEmpty {
            return summary.headline
        }
        if status == "failed" {
            return errorMessage ?? "执行失败"
        }
        if !toolEvents.isEmpty {
            if let last = toolEvents.last {
                let tail = last.summary.isEmpty ? last.displayName : "\(last.displayName)：\(last.summary)"
                return "共 \(toolEvents.count) 步工具操作（\(tail)）"
            }
            return "共 \(toolEvents.count) 步工具操作"
        }
        if !qaFindings.isEmpty {
            return "共发现 \(qaFindings.count) 项测试结果"
        }
        if let lastGov = qaGovernanceEvents.last {
            if let name = lastGov.stageName, !name.isEmpty { return name }
            if let summaryText = lastGov.summary, !summaryText.isEmpty { return summaryText }
            return "QA 治理编排过程（\(qaGovernanceEvents.count) 项）"
        }
        if !fileParts.isEmpty {
            return "包含 \(fileParts.count) 个附件"
        }
        if status == "pending" {
            return "等待上一成员回答中"
        }
        if isProcessing {
            return "正在生成摘要…"
        }
        return "(无文本内容)"
    }

    var processingSummaryExcerpt: String {
        messageSummary.liveExcerpt
    }

    mutating func appendDelta(_ delta: String) {
        guard !delta.isEmpty else { return }
        if let lastTextIdx = cachedParts.lastIndex(where: { $0.kind == "text" }) {
            let current = cachedParts[lastTextIdx].text ?? ""
            cachedParts[lastTextIdx] = MessagePart(kind: "text", text: current + delta)
            cachedDisplayText += delta
        } else {
            cachedParts.append(MessagePart(kind: "text", text: delta))
            if cachedDisplayText.isEmpty {
                cachedDisplayText = delta
            } else {
                cachedDisplayText += "\n" + delta
            }
        }
        let deltaCounts = Self.countScalars(in: delta)
        cachedCharCount += deltaCounts.total
        cachedCJKScalarCount += deltaCounts.cjk
        cachedOtherScalarCount += deltaCounts.other
        contentVersion &+= 1
    }

    mutating func upsertToolEvent(_ event: HarnessToolEvent) {
        var events = toolEvents
        if let idx = events.firstIndex(where: { $0.id == event.id }) {
            events[idx] = event
        } else {
            events.append(event)
        }
        rebuildParts(text: displayText, files: fileParts, tools: events, findings: qaFindings, govEvents: qaGovernanceEvents)
    }

    mutating func cancelActiveToolEvents(reason: String = "用户已停止回复") {
        var events = toolEvents
        var changed = false
        for idx in events.indices where events[idx].status == "awaiting_approval" || events[idx].status == "running" {
            events[idx].status = "canceled"
            if (events[idx].error ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                events[idx].error = reason
            }
            changed = true
        }
        if changed {
            rebuildParts(text: displayText, files: fileParts, tools: events, findings: qaFindings, govEvents: qaGovernanceEvents)
        }
    }

    mutating func upsertQAFinding(_ finding: QAFindingModel) {
        var list = qaFindings
        if let idx = list.firstIndex(where: { $0.id == finding.id }) {
            list[idx] = finding
        } else {
            list.append(finding)
        }
        rebuildParts(text: displayText, files: fileParts, tools: toolEvents, findings: list, govEvents: qaGovernanceEvents)
    }

    mutating func appendQAGovernanceEvent(_ event: QAGovernanceEventModel) {
        var list = qaGovernanceEvents
        if let idx = list.firstIndex(where: { $0.id == event.id }) {
            list[idx] = event
        } else {
            list.append(event)
        }
        rebuildParts(text: displayText, files: fileParts, tools: toolEvents, findings: qaFindings, govEvents: list)
    }

    private mutating func rebuildParts(
        text: String,
        files: [MessageFilePart],
        tools: [HarnessToolEvent],
        findings: [QAFindingModel],
        govEvents: [QAGovernanceEventModel]
    ) {
        var parts: [MessagePart] = []
        if !govEvents.isEmpty {
            parts.append(MessagePart(kind: "data", data: MessageDataPart(type: "qa_governance", governanceEvents: govEvents)))
        }
        if !tools.isEmpty {
            parts.append(MessagePart(kind: "data", data: MessageDataPart(type: "tool_events", events: tools)))
        }
        if !findings.isEmpty {
            parts.append(MessagePart(kind: "data", data: MessageDataPart(type: "qa_findings", findings: findings)))
        }
        for f in files {
            parts.append(MessagePart(kind: "file", file: f))
        }
        parts.append(MessagePart(kind: "text", text: text))
        cachedParts = parts
        let derived = Self.deriveCaches(from: parts)
        cachedDisplayText = derived.displayText
        cachedFileParts = derived.fileParts
        cachedToolEvents = derived.toolEvents
        cachedQAFindings = derived.qaFindings
        cachedQAGovernanceEvents = derived.qaGovernanceEvents
        cachedCharCount = derived.charCount
        cachedCJKScalarCount = derived.cjkCount
        cachedOtherScalarCount = derived.otherCount
        contentVersion &+= 1
        if let data = try? JSONEncoder().encode(parts),
           let str = String(data: data, encoding: .utf8) {
            partsJSON = str
        }
    }
}

struct AgentMessageSummary: Equatable, Sendable {
    let headline: String
    let keyPoints: [String]
    let liveExcerpt: String
    let charCount: Int
    let summaryCharCount: Int
    let codeBlockCount: Int
    let codeLanguages: [String]
    let totalTools: Int
    let completedTools: Int
    let runningTools: Int
    let awaitingTools: Int
    let failedTools: Int
    let governanceCount: Int
    let totalFindings: Int
    let confirmedFindings: Int
    let suspectedFindings: Int
    let attachmentCount: Int

    var hasSubstantiveContent: Bool {
        charCount > 0 || totalTools > 0 || totalFindings > 0 || governanceCount > 0 || attachmentCount > 0
    }

    var compressionRatioLabel: String? {
        if charCount > 0 && summaryCharCount > 0 && charCount > summaryCharCount + 20 {
            return "原文 \(charCount) 字 → 摘要 \(summaryCharCount) 字"
        }
        if charCount > 0 {
            return "原文 \(charCount) 字"
        }
        if totalTools > 0 {
            return "工具操作 \(totalTools) 步"
        }
        if totalFindings > 0 {
            return "测试发现 \(totalFindings) 项"
        }
        return nil
    }

    var copyableSummaryText: String {
        var lines: [String] = []
        if !keyPoints.isEmpty {
            for point in keyPoints {
                lines.append("- \(point)")
            }
        } else if !headline.isEmpty {
            lines.append(headline)
        }
        var meta: [String] = []
        if totalTools > 0 {
            meta.append("工具 \(completedTools)/\(totalTools)")
        }
        if totalFindings > 0 {
            meta.append("确认缺陷 \(confirmedFindings) / 疑似 \(suspectedFindings)")
        }
        if codeBlockCount > 0 {
            meta.append("代码段 \(codeBlockCount)")
        }
        if !meta.isEmpty {
            lines.append("（\(meta.joined(separator: " · "))）")
        }
        return lines.joined(separator: "\n")
    }

    private enum ExtractedKind {
        case heading
        case bullet
        case paragraph
    }

    private struct ExtractedUnit {
        let kind: ExtractedKind
        let text: String
    }

    private static let priorityKeywords: [String] = [
        "结论", "总结", "核心", "建议", "关键", "综上", "总而言之", "最终",
        "方案", "原因", "修复", "风险", "注意", "结果", "decision", "summary", "conclusion", "recommend"
    ]

    static func build(from message: MessageModel) -> AgentMessageSummary {
        let rawText = message.displayText
        let charCount = rawText.count

        let tools = message.toolEvents
        let completedTools = tools.filter { $0.status == "completed" }.count
        let runningTools = tools.filter { $0.status == "running" }.count
        let awaitingTools = tools.filter { $0.status == "awaiting_approval" }.count
        let failedTools = tools.filter { $0.status == "failed" || $0.status == "blocked" }.count

        let findings = message.qaFindings
        let confirmedFindings = findings.filter(\.isConfirmedDefect).count
        let suspectedFindings = findings.count - confirmedFindings

        let govCount = message.qaGovernanceEvents.count
        let attCount = message.fileParts.count

        // Cap scanning window so live streaming of very long outputs remains O(1) fast.
        let scanText: String
        if charCount > 8000 {
            scanText = String(rawText.prefix(5000)) + "\n\n" + String(rawText.suffix(3000))
        } else {
            scanText = rawText
        }

        let normalized = scanText.replacingOccurrences(of: "\r\n", with: "\n")
        let lines = normalized.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)

        var codeBlockCount = 0
        var codeLanguages: [String] = []
        var inCodeFence = false
        var fencePrefix = "```"
        var units: [ExtractedUnit] = []
        var proseFragments: [String] = []

        for line in lines {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if inCodeFence {
                if trimmed.hasPrefix(fencePrefix),
                   let fenceChar = fencePrefix.first,
                   trimmed.allSatisfy({ $0 == fenceChar }) {
                    inCodeFence = false
                }
                continue
            }

            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                let fenceChar = trimmed.first!
                fencePrefix = String(repeating: fenceChar, count: 3)
                inCodeFence = true
                codeBlockCount += 1
                let lang = String(trimmed.drop(while: { $0 == fenceChar }))
                    .trimmingCharacters(in: .whitespaces)
                    .lowercased()
                if !lang.isEmpty && !codeLanguages.contains(lang) && codeLanguages.count < 3 {
                    codeLanguages.append(lang)
                }
                continue
            }

            if trimmed.isEmpty || isSeparatorLine(trimmed) {
                continue
            }

            // Skip raw Markdown table rows so summaries stay readable.
            if trimmed.hasPrefix("|") && trimmed.hasSuffix("|") && trimmed.filter({ $0 == "|" }).count >= 3 {
                continue
            }

            if let heading = parseHeadingText(trimmed) {
                let cleaned = stripInlineMarkdown(heading)
                if !cleaned.isEmpty {
                    units.append(ExtractedUnit(kind: .heading, text: cleaned))
                    proseFragments.append(cleaned)
                }
                continue
            }

            if let bullet = parseListItemText(trimmed) {
                let cleaned = stripInlineMarkdown(bullet)
                if !cleaned.isEmpty {
                    units.append(ExtractedUnit(kind: .bullet, text: cleaned))
                    proseFragments.append(cleaned)
                }
                continue
            }

            var plainLine = trimmed
            while plainLine.hasPrefix(">") {
                plainLine = String(plainLine.dropFirst()).trimmingCharacters(in: .whitespaces)
            }
            let cleaned = stripInlineMarkdown(plainLine)
            if !cleaned.isEmpty {
                units.append(ExtractedUnit(kind: .paragraph, text: cleaned))
                proseFragments.append(cleaned)
            }
        }

        // Synthesize up to 4 concise, deduplicated key points.
        var keyPoints: [String] = []
        func appendPoint(_ raw: String) {
            guard keyPoints.count < 4 else { return }
            let clipped = truncateSummaryText(raw, limit: 92)
            guard !clipped.isEmpty else { return }
            let probe = clipped.lowercased()
            if keyPoints.contains(where: { existing in
                let ex = existing.lowercased()
                return ex == probe || ex.contains(probe) || probe.contains(ex)
            }) {
                return
            }
            keyPoints.append(clipped)
        }

        // 1. Pair headings with immediately following concise detail when helpful, and capture priority conclusions first.
        var pairedItems: [String] = []
        var idx = 0
        while idx < units.count {
            let u = units[idx]
            if u.kind == .heading {
                if idx + 1 < units.count && units[idx + 1].kind != .heading {
                    let nextText = firstSentence(of: units[idx + 1].text, maxLength: 72)
                    if u.text.count <= 24 && !nextText.isEmpty {
                        pairedItems.append("\(u.text)：\(nextText)")
                        idx += 2
                        continue
                    }
                }
                pairedItems.append(u.text)
            } else {
                pairedItems.append(firstSentence(of: u.text, maxLength: 92))
            }
            idx += 1
        }

        let flatProse = proseFragments.joined(separator: " ")

        // Prefer first lead point to anchor context.
        if let lead = pairedItems.first {
            appendPoint(lead)
        }

        // Pull high-signal conclusion/recommendation/decision statements.
        for item in pairedItems.dropFirst() {
            let lower = item.lowercased()
            if priorityKeywords.contains(where: { lower.contains($0) }) {
                appendPoint(item)
            }
            if keyPoints.count >= 3 { break }
        }

        // Fill remaining slots with structural headings & list items.
        for u in units where keyPoints.count < 4 {
            if u.kind == .heading || u.kind == .bullet {
                appendPoint(firstSentence(of: u.text, maxLength: 92))
            }
        }

        // If pure prose with few points (e.g., 1-2 long paragraphs), split into sentences to capture key conclusions & closing points.
        if keyPoints.count < 3 {
            for item in pairedItems.dropFirst() where keyPoints.count < 3 {
                appendPoint(item)
            }
            if keyPoints.count < 3 && units.count <= 2 && flatProse.count > 120 {
                let sentences = splitSentences(flatProse)
                for sentence in sentences.dropFirst() where keyPoints.count < 3 {
                    let lower = sentence.lowercased()
                    if priorityKeywords.contains(where: { lower.contains($0) }) {
                        appendPoint(sentence)
                    }
                }
                if let lastSentence = sentences.last, keyPoints.count < 4 {
                    appendPoint(lastSentence)
                }
            }
            if let last = pairedItems.last, keyPoints.count < 4 {
                appendPoint(last)
            }
        }

        // Synthetic points when text has code/tools/findings only.
        if keyPoints.isEmpty {
            if codeBlockCount > 0 {
                let langSuffix = codeLanguages.isEmpty ? "" : "（\(codeLanguages.joined(separator: " / "))）"
                appendPoint("输出 \(codeBlockCount) 段代码\(langSuffix)")
            }
            if !findings.isEmpty {
                for f in findings.prefix(2) {
                    appendPoint("[\(f.severity)] \(f.title)")
                }
            }
            if !tools.isEmpty {
                var toolNames: [String] = []
                for t in tools where !toolNames.contains(t.displayName) && toolNames.count < 3 {
                    toolNames.append(t.displayName)
                }
                let detail = toolNames.isEmpty ? "" : "（\(toolNames.joined(separator: "、"))）"
                appendPoint("执行 \(tools.count) 步工具操作\(detail)")
            }
            if let lastGov = message.qaGovernanceEvents.last,
               let stage = lastGov.stageName ?? lastGov.summary,
               !stage.isEmpty {
                appendPoint(stage)
            }
            if attCount > 0 {
                appendPoint("包含 \(attCount) 个附件")
            }
        }

        // Build clean live streaming excerpt (head + latest tail so streaming progress is always visible).
        let liveExcerpt: String
        if flatProse.isEmpty {
            if codeBlockCount > 0 {
                let langSuffix = codeLanguages.isEmpty ? "" : "（\(codeLanguages.joined(separator: " / "))）"
                liveExcerpt = "正在生成代码片段\(langSuffix)…"
            } else {
                liveExcerpt = ""
            }
        } else if flatProse.count <= 170 {
            liveExcerpt = flatProse
        } else {
            let head = String(flatProse.prefix(68)).trimmingCharacters(in: .whitespaces)
            let tail = String(flatProse.suffix(92)).trimmingCharacters(in: .whitespaces)
            liveExcerpt = "\(head) … \(tail)"
        }

        let headline = keyPoints.first ?? truncateSummaryText(liveExcerpt, limit: 88)
        let summaryCharCount = keyPoints.reduce(0) { $0 + $1.count }

        return AgentMessageSummary(
            headline: headline,
            keyPoints: keyPoints,
            liveExcerpt: liveExcerpt,
            charCount: charCount,
            summaryCharCount: summaryCharCount > 0 ? summaryCharCount : headline.count,
            codeBlockCount: codeBlockCount,
            codeLanguages: codeLanguages,
            totalTools: tools.count,
            completedTools: completedTools,
            runningTools: runningTools,
            awaitingTools: awaitingTools,
            failedTools: failedTools,
            governanceCount: govCount,
            totalFindings: findings.count,
            confirmedFindings: confirmedFindings,
            suspectedFindings: suspectedFindings,
            attachmentCount: attCount
        )
    }

    private static func isSeparatorLine(_ trimmed: String) -> Bool {
        let stripped = trimmed.replacingOccurrences(of: " ", with: "")
        guard stripped.count >= 3 else { return false }
        if let first = stripped.first, (first == "-" || first == "*" || first == "_"),
           stripped.allSatisfy({ $0 == first }) {
            return true
        }
        // Markdown table divider like | --- | :---: |
        let tableChars = CharacterSet(charactersIn: "|-:")
        return stripped.contains("-") && stripped.unicodeScalars.allSatisfy { tableChars.contains($0) }
    }

    private static func parseHeadingText(_ trimmed: String) -> String? {
        var hashes = 0
        for ch in trimmed {
            if ch == "#" { hashes += 1 } else { break }
        }
        guard (1...6).contains(hashes) else { return nil }
        let rest = trimmed.dropFirst(hashes)
        guard rest.first == " " else { return nil }
        return rest.trimmingCharacters(in: .whitespaces)
    }

    private static func parseListItemText(_ trimmed: String) -> String? {
        if trimmed.hasPrefix("- ") || trimmed.hasPrefix("* ") || trimmed.hasPrefix("+ ") || trimmed.hasPrefix("• ") {
            return String(trimmed.dropFirst(2)).trimmingCharacters(in: .whitespaces)
        }
        var digits = 0
        for ch in trimmed {
            if ch.isNumber { digits += 1 } else { break }
        }
        if digits > 0 {
            let rest = trimmed.dropFirst(digits)
            if rest.hasPrefix(". ") || rest.hasPrefix(") ") {
                return String(rest.dropFirst(2)).trimmingCharacters(in: .whitespaces)
            }
        }
        return nil
    }

    private static func stripInlineMarkdown(_ input: String) -> String {
        // Convert markdown links [label](url) -> label without regex overhead.
        var linkStripped = ""
        linkStripped.reserveCapacity(input.count)
        let chars = Array(input)
        var i = 0
        while i < chars.count {
            if chars[i] == "[" {
                var closeBracket = i + 1
                while closeBracket < chars.count && chars[closeBracket] != "]" {
                    closeBracket += 1
                }
                if closeBracket + 1 < chars.count && chars[closeBracket + 1] == "(" {
                    var closeParen = closeBracket + 2
                    while closeParen < chars.count && chars[closeParen] != ")" {
                        closeParen += 1
                    }
                    if closeParen < chars.count {
                        linkStripped.append(contentsOf: chars[(i + 1)..<closeBracket])
                        i = closeParen + 1
                        continue
                    }
                }
            }
            linkStripped.append(chars[i])
            i += 1
        }

        let cleaned = linkStripped
            .replacingOccurrences(of: "**", with: "")
            .replacingOccurrences(of: "__", with: "")
            .replacingOccurrences(of: "~~", with: "")
            .replacingOccurrences(of: "`", with: "")
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return cleaned
    }

    private static func firstSentence(of text: String, maxLength: Int) -> String {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count > maxLength else { return trimmed }

        let chars = Array(trimmed)
        let searchLimit = min(chars.count, maxLength)
        if searchLimit > 12 {
            for i in 12..<searchLimit {
                let ch = chars[i]
                if ch == "。" || ch == "！" || ch == "？" || ch == "；" {
                    return String(chars[0...i])
                }
                if (ch == "." || ch == "!" || ch == "?") && (i + 1 == chars.count || chars[i + 1] == " ") {
                    return String(chars[0...i])
                }
            }
        }
        return truncateSummaryText(trimmed, limit: maxLength)
    }

    private static func splitSentences(_ text: String) -> [String] {
        var result: [String] = []
        let chars = Array(text)
        var start = 0
        var i = 0
        while i < chars.count {
            let ch = chars[i]
            let isCJKBoundary = ch == "。" || ch == "！" || ch == "？"
            let isLatinBoundary = (ch == "." || ch == "!" || ch == "?") && (i + 1 == chars.count || chars[i + 1] == " ")
            if isCJKBoundary || isLatinBoundary {
                let seg = String(chars[start...i]).trimmingCharacters(in: .whitespacesAndNewlines)
                if seg.count >= 6 {
                    result.append(seg)
                }
                start = i + 1
            }
            i += 1
        }
        if start < chars.count {
            let tail = String(chars[start..<chars.count]).trimmingCharacters(in: .whitespacesAndNewlines)
            if tail.count >= 6 {
                result.append(tail)
            }
        }
        return result
    }

    private static func truncateSummaryText(_ text: String, limit: Int) -> String {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count > limit else { return trimmed }
        return String(trimmed.prefix(max(1, limit - 1))).trimmingCharacters(in: .whitespaces) + "…"
    }
}

struct AttachmentModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let fileName: String
    let mimeType: String
    let sizeBytes: Int64

    enum CodingKeys: String, CodingKey {
        case id
        case fileName = "file_name"
        case mimeType = "mime_type"
        case sizeBytes = "size_bytes"
    }

    var isImage: Bool {
        mimeType.lowercased().hasPrefix("image/")
    }

    var formattedSize: String {
        ByteCountFormatter.string(fromByteCount: sizeBytes, countStyle: .file)
    }

    var symbolName: String {
        let lower = mimeType.lowercased()
        if lower.hasPrefix("image/") {
            return "photo.fill"
        }
        if lower == "application/pdf" {
            return "doc.richtext.fill"
        }
        if lower.hasPrefix("audio/") {
            return "waveform"
        }
        if lower.hasPrefix("text/") || lower == "application/json" || lower == "application/markdown" {
            return "doc.text.fill"
        }
        return "doc.fill"
    }
}

struct MemoryListResponse: Codable, Sendable {
    let items: [MemoryModel]
}

struct MemoryModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let scope: String
    let agentID: String?
    let conversationID: String?
    let category: String
    let content: String
    let importance: Double

    enum CodingKeys: String, CodingKey {
        case id, scope, category, content, importance
        case agentID = "agent_id"
        case conversationID = "conversation_id"
    }
}

struct AgentRunRef: Codable, Sendable {
    let message: MessageModel
    let taskRunID: String

    enum CodingKeys: String, CodingKey {
        case message
        case taskRunID = "task_run_id"
    }
}

struct SendMessageResult: Codable, Sendable {
    let userMessage: MessageModel
    let agentMessages: [AgentRunRef]
    let recalledMemories: [MemoryModel]?

    enum CodingKeys: String, CodingKey {
        case userMessage = "user_message"
        case agentMessages = "agent_messages"
        case recalledMemories = "recalled_memories"
    }
}

struct AppSettingsResponse: Codable, Sendable {
    let llmProvider: String
    let llmBaseURL: String
    let llmModel: String
    let hasAPIKey: Bool
    let contextMaxTokens: Int?
    let contextSummaryThreshold: Int?
    let contextCharThreshold: Int?
    let contextKeepRecentWindow: Int?
    let agentWaitTimeoutSec: Int?

    enum CodingKeys: String, CodingKey {
        case llmProvider = "llm_provider"
        case llmBaseURL = "llm_base_url"
        case llmModel = "llm_model"
        case hasAPIKey = "has_api_key"
        case contextMaxTokens = "context_max_tokens"
        case contextSummaryThreshold = "context_summary_threshold"
        case contextCharThreshold = "context_char_threshold"
        case contextKeepRecentWindow = "context_keep_recent_window"
        case agentWaitTimeoutSec = "agent_wait_timeout_sec"
    }
}

struct CompactConversationResponse: Codable, Sendable {
    let compressed: Bool
    let compressedCount: Int
    let beforeRunes: Int
    let afterRunes: Int
    let rollingSummary: String
    let summaryUptoMsgID: String?

    enum CodingKeys: String, CodingKey {
        case compressed
        case compressedCount = "compressed_count"
        case beforeRunes = "before_runes"
        case afterRunes = "after_runes"
        case rollingSummary = "rolling_summary"
        case summaryUptoMsgID = "summary_upto_msg_id"
    }
}

// MARK: - Storage GC Policy & Usage Models

struct StorageGCPolicyModel: Codable, Equatable, Sendable {
    var enabled: Bool
    var intervalMinutes: Int
    var unboundAttachmentMaxAgeHours: Int
    var sandboxMaxAgeDays: Int
    var cleanDeletedConversationAttachments: Bool
    var cleanOrphanTempFiles: Bool

    static let defaultPolicy = StorageGCPolicyModel(
        enabled: true,
        intervalMinutes: 60,
        unboundAttachmentMaxAgeHours: 24,
        sandboxMaxAgeDays: 7,
        cleanDeletedConversationAttachments: true,
        cleanOrphanTempFiles: true
    )

    enum CodingKeys: String, CodingKey {
        case enabled
        case intervalMinutes = "interval_minutes"
        case unboundAttachmentMaxAgeHours = "unbound_attachment_max_age_hours"
        case sandboxMaxAgeDays = "sandbox_max_age_days"
        case cleanDeletedConversationAttachments = "clean_deleted_conversation_attachments"
        case cleanOrphanTempFiles = "clean_orphan_temp_files"
    }
}

struct StorageUsageSummaryModel: Codable, Equatable, Sendable {
    let dataDir: String
    let attachmentsDir: String
    let qaSandboxesDir: String
    let databaseBytes: Int64
    let attachmentsBytes: Int64
    let attachmentsFileCount: Int
    let unboundAttachmentCount: Int64
    let deletedConvAttachmentCount: Int64
    let sandboxesBytes: Int64
    let sandboxDirCount: Int
    let orphanTempFileCount: Int
    let totalManagedBytes: Int64

    enum CodingKeys: String, CodingKey {
        case dataDir = "data_dir"
        case attachmentsDir = "attachments_dir"
        case qaSandboxesDir = "qa_sandboxes_dir"
        case databaseBytes = "database_bytes"
        case attachmentsBytes = "attachments_bytes"
        case attachmentsFileCount = "attachments_file_count"
        case unboundAttachmentCount = "unbound_attachment_count"
        case deletedConvAttachmentCount = "deleted_conv_attachment_count"
        case sandboxesBytes = "sandboxes_bytes"
        case sandboxDirCount = "sandbox_dir_count"
        case orphanTempFileCount = "orphan_temp_file_count"
        case totalManagedBytes = "total_managed_bytes"
    }
}

struct StorageGCStatsModel: Codable, Equatable, Sendable {
    let unboundAttachments: Int
    let deletedConversationAttachments: Int
    let sandboxDirsRemoved: Int
    let orphanTempFilesRemoved: Int
    let emptyDirsRemoved: Int
    let bytesFreed: Int64
    let durationMS: Int64
    let trigger: String?
    let ranAt: String

    var totalItemsRemoved: Int {
        unboundAttachments + deletedConversationAttachments + sandboxDirsRemoved + orphanTempFilesRemoved
    }

    enum CodingKeys: String, CodingKey {
        case unboundAttachments = "unbound_attachments"
        case deletedConversationAttachments = "deleted_conversation_attachments"
        case sandboxDirsRemoved = "sandbox_dirs_removed"
        case orphanTempFilesRemoved = "orphan_temp_files_removed"
        case emptyDirsRemoved = "empty_dirs_removed"
        case bytesFreed = "bytes_freed"
        case durationMS = "duration_ms"
        case trigger
        case ranAt = "ran_at"
    }
}

struct StorageGCStatusModel: Codable, Equatable, Sendable {
    let policy: StorageGCPolicyModel
    let usage: StorageUsageSummaryModel
    let lastRun: StorageGCStatsModel?
    let lastError: String?
    let nextRunAt: String?
    let running: Bool

    enum CodingKeys: String, CodingKey {
        case policy
        case usage
        case lastRun = "last_run"
        case lastError = "last_error"
        case nextRunAt = "next_run_at"
        case running
    }
}

struct StorageGCRunRequestModel: Encodable, Sendable {
    var cleanUnboundAttachments: Bool?
    var cleanDeletedConversationAttachments: Bool?
    var cleanSandboxes: Bool?
    var cleanOrphanTempFiles: Bool?
    var forceAll: Bool

    enum CodingKeys: String, CodingKey {
        case cleanUnboundAttachments = "clean_unbound_attachments"
        case cleanDeletedConversationAttachments = "clean_deleted_conversation_attachments"
        case cleanSandboxes = "clean_sandboxes"
        case cleanOrphanTempFiles = "clean_orphan_temp_files"
        case forceAll = "force_all"
    }
}

struct StorageGCRunResponseModel: Codable, Sendable {
    let stats: StorageGCStatsModel
    let usage: StorageUsageSummaryModel
}

struct LocalClientCacheStats: Equatable, Sendable {
    let cacheDirPath: String
    let diskFileCount: Int
    let diskBytes: Int64
    let memoryConversationCount: Int
}

enum ContextStrengthLevel: Sendable {
    case low
    case medium
    case high

    var label: String {
        switch self {
        case .low: return "充裕"
        case .medium: return "偏高"
        case .high: return "接近上限"
        }
    }
}

struct ConversationContextMetrics: Sendable {
    let totalMessageCount: Int
    let uncompressedMessageCount: Int
    let compressedMessageCount: Int
    let activeCharCount: Int
    let summaryCharCount: Int
    let draftCharCount: Int
    let estimatedTokens: Int
    let maxContextTokens: Int
    let summaryThreshold: Int
    let charThreshold: Int
    let keepRecentWindow: Int
    let hasRollingSummary: Bool

    var messageRatio: Double {
        guard summaryThreshold > 0 else { return 0 }
        return Double(uncompressedMessageCount) / Double(summaryThreshold)
    }

    var charRatio: Double {
        guard charThreshold > 0 else { return 0 }
        return Double(activeCharCount + draftCharCount) / Double(charThreshold)
    }

    /// Token-budget ratio against the global 300K baseline (primary control metric).
    var tokenRatio: Double {
        guard maxContextTokens > 0 else { return 0 }
        return Double(estimatedTokens) / Double(maxContextTokens)
    }

    var rawRatio: Double {
        max(messageRatio, max(charRatio, tokenRatio))
    }

    var clampedRatio: Double {
        min(max(rawRatio, 0), 1)
    }

    var percent: Int {
        Int((rawRatio * 100).rounded())
    }

    var level: ContextStrengthLevel {
        if rawRatio >= 0.85 { return .high }
        if rawRatio >= 0.60 { return .medium }
        return .low
    }

    var canCompactNow: Bool {
        uncompressedMessageCount > 2
    }

    static func compute(
        messages: [MessageModel],
        conversation: ConversationModel?,
        draftText: String,
        summaryThreshold: Int,
        charThreshold: Int,
        keepRecentWindow: Int,
        maxContextTokens: Int = 300_000
    ) -> ConversationContextMetrics {
        let safeMsgLimit = max(4, summaryThreshold)
        let safeCharLimit = max(2000, charThreshold)
        let safeKeep = max(2, min(keepRecentWindow, safeMsgLimit - 1))
        let safeMaxTokens = max(16000, maxContextTokens)

        var startIndex = 0
        if let uptoID = conversation?.summaryUptoMsgID, !uptoID.isEmpty,
           let idx = messages.firstIndex(where: { $0.id == uptoID }) {
            startIndex = idx + 1
        }
        let compressedCount = min(startIndex, messages.count)
        let activeMessages = startIndex < messages.count ? Array(messages[startIndex...]) : []

        var activeChars = 0
        var cjkCount = 0
        var otherCount = 0

        // Use O(1) precomputed scalar metrics cached on each MessageModel instead of rescanning all text.
        for msg in activeMessages {
            let stats = msg.cachedTextScalarMetrics
            activeChars += stats.total
            cjkCount += stats.cjk
            otherCount += stats.other
        }

        let summaryText = (conversation?.rollingSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let summaryChars = summaryText.count
        var summaryTokens = 0
        if !summaryText.isEmpty {
            var sCJK = 0
            var sOther = 0
            for scalar in summaryText.unicodeScalars {
                let v = scalar.value
                if (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3000...0x303F).contains(v) || (0xFF00...0xFFEF).contains(v) {
                    sCJK += 1
                } else {
                    sOther += 1
                }
            }
            summaryTokens = Int((Double(sCJK) * 0.65 + Double(sOther) * 0.25).rounded())
        }

        let trimmedDraft = draftText.trimmingCharacters(in: .whitespacesAndNewlines)
        let draftChars = trimmedDraft.count
        var draftTokens = 0
        if !trimmedDraft.isEmpty {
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
            draftTokens = Int((Double(dCJK) * 0.65 + Double(dOther) * 0.25).rounded())
        }

        let activeTokens = Int((Double(cjkCount) * 0.65 + Double(otherCount) * 0.25).rounded())
        return ConversationContextMetrics(
            totalMessageCount: messages.count,
            uncompressedMessageCount: activeMessages.count,
            compressedMessageCount: compressedCount,
            activeCharCount: activeChars,
            summaryCharCount: summaryChars,
            draftCharCount: draftChars,
            estimatedTokens: activeTokens + summaryTokens + draftTokens,
            maxContextTokens: safeMaxTokens,
            summaryThreshold: safeMsgLimit,
            charThreshold: safeCharLimit,
            keepRecentWindow: safeKeep,
            hasRollingSummary: !summaryText.isEmpty
        )
    }
}

struct WSEventPayload: Codable, Sendable {
    let delta: String?
    let status: String?
    let error: String?
    let latencyMS: Int64?
    let startedAtMS: Int64?
    let canceled: Bool?

    // Harness tool event fields
    let kind: String?
    let eventType: String?
    let executionID: String?
    let approvalID: String?
    let toolCallID: String?
    let stepIndex: Int?
    let toolName: String?
    let displayName: String?
    let toolGroup: String?
    let riskLevel: String?
    let summary: String?
    let argumentsJSON: String?
    let output: String?
    let attachmentID: String?
    let durationMS: Int64?

    // QA Governance & Finding event fields
    let finding: QAFindingModel?
    let runID: String?
    let targetURL: String?
    let reason: String?
    let stageIndex: Int?
    let stageName: String?
    let stageKind: String?
    let mode: String?
    let confirmedDefects: Int?
    let suspectedAlerts: Int?
    let circuitBreaker: CircuitBreakerStateModel?

    // Context compression event fields
    let compressedCount: Int?
    let beforeRunes: Int?
    let afterRunes: Int?
    let summaryUptoMsgID: String?

    // Token usage real-time event fields
    let recordID: String?
    let callID: String?
    let source: String?
    let provider: String?
    let model: String?
    let estimated: Bool?
    let dayKey: String?
    let deltaInputTokens: Int64?
    let deltaOutputTokens: Int64?
    let deltaTotalTokens: Int64?
    let liveInputTokens: Int64?
    let liveOutputTokens: Int64?
    let liveTotalTokens: Int64?
    let conversationUsage: ConversationTokenStatsModel?
    let todayUsage: DailyTokenStatsModel?
    let allTimeUsage: TokenUsageTotalsModel?

    // Conclusion card & group round events
    let cardID: String?
    let canGenerateConclusionCard: Bool?

    // Scheduled agent run completion event fields
    let scheduledTask: ScheduledAgentTaskModel?
    let scheduledRun: ScheduledAgentRunModel?
    let scheduledMessage: MessageModel?

    enum CodingKeys: String, CodingKey {
        case delta, status, error, kind, summary, output, finding, reason, mode, canceled
        case source, provider, model, estimated
        case cardID = "card_id"
        case canGenerateConclusionCard = "can_generate_conclusion_card"
        case scheduledTask = "task"
        case scheduledRun = "run"
        case scheduledMessage = "message"
        case latencyMS = "latency_ms"
        case startedAtMS = "started_at_ms"
        case eventType = "event_type"
        case executionID = "execution_id"
        case approvalID = "approval_id"
        case toolCallID = "tool_call_id"
        case stepIndex = "step_index"
        case toolName = "tool_name"
        case displayName = "display_name"
        case toolGroup = "tool_group"
        case riskLevel = "risk_level"
        case argumentsJSON = "arguments_json"
        case attachmentID = "attachment_id"
        case durationMS = "duration_ms"
        case runID = "run_id"
        case targetURL = "target_url"
        case stageIndex = "stage_index"
        case stageName = "stage_name"
        case stageKind = "stage_kind"
        case confirmedDefects = "confirmed_defects"
        case suspectedAlerts = "suspected_alerts"
        case circuitBreaker = "circuit_breaker"
        case compressedCount = "compressed_count"
        case beforeRunes = "before_runes"
        case afterRunes = "after_runes"
        case summaryUptoMsgID = "summary_upto_msg_id"
        case recordID = "record_id"
        case callID = "call_id"
        case dayKey = "day_key"
        case deltaInputTokens = "delta_input_tokens"
        case deltaOutputTokens = "delta_output_tokens"
        case deltaTotalTokens = "delta_total_tokens"
        case liveInputTokens = "live_input_tokens"
        case liveOutputTokens = "live_output_tokens"
        case liveTotalTokens = "live_total_tokens"
        case conversationUsage = "conversation_usage"
        case todayUsage = "today_usage"
        case allTimeUsage = "all_time_usage"
    }

    func asQAGovernanceEvent() -> QAGovernanceEventModel? {
        guard let eventType else { return nil }
        return QAGovernanceEventModel(
            eventType: eventType,
            runID: runID ?? "",
            targetURL: targetURL,
            status: status,
            reason: reason,
            summary: summary,
            stageIndex: stageIndex,
            stageName: stageName,
            stageKind: stageKind,
            mode: mode,
            confirmedDefects: confirmedDefects,
            suspectedAlerts: suspectedAlerts,
            circuitBreaker: circuitBreaker
        )
    }

    func asHarnessToolEvent() -> HarnessToolEvent? {
        guard let toolName else { return nil }
        return HarnessToolEvent(
            executionID: executionID ?? "",
            approvalID: approvalID,
            toolCallID: toolCallID ?? executionID ?? UUID().uuidString,
            stepIndex: stepIndex ?? 1,
            toolName: toolName,
            displayName: displayName ?? toolName,
            toolGroup: toolGroup ?? "shell",
            riskLevel: riskLevel ?? "exec",
            summary: summary ?? "",
            argumentsJSON: argumentsJSON ?? "{}",
            status: status ?? "running",
            output: output,
            error: error,
            attachmentID: attachmentID,
            durationMS: durationMS
        )
    }
}

struct HarnessPermissionsModel: Codable, Equatable, Sendable {
    let platform: String
    let accessibility: Bool
    let screenRecording: Bool
    let screenWidth: Int
    let screenHeight: Int
    let scaleFactor: Double

    enum CodingKeys: String, CodingKey {
        case platform, accessibility
        case screenRecording = "screen_recording"
        case screenWidth = "screen_width"
        case screenHeight = "screen_height"
        case scaleFactor = "scale_factor"
    }
}

struct HarnessToolCatalogItem: Codable, Identifiable, Equatable, Sendable {
    let name: String
    let displayName: String
    let group: String
    let baseRisk: String
    let description: String

    var id: String { name }

    enum CodingKeys: String, CodingKey {
        case name, group, description
        case displayName = "display_name"
        case baseRisk = "base_risk"
    }
}

struct HarnessStatusResponse: Codable, Sendable {
    let permissions: HarnessPermissionsModel
    let defaultWorkingDir: String
    let tools: [HarnessToolCatalogItem]

    enum CodingKeys: String, CodingKey {
        case permissions, tools
        case defaultWorkingDir = "default_working_dir"
    }
}

struct ToolExecutionModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let conversationID: String
    let messageID: String
    let agentID: String
    let stepIndex: Int
    let toolName: String
    let toolGroup: String
    let riskLevel: String
    let summary: String
    let argumentsJSON: String
    let status: String
    let output: String
    let errorMessage: String?
    let attachmentID: String?
    let durationMS: Int64

    enum CodingKeys: String, CodingKey {
        case id, summary, status, output
        case conversationID = "conversation_id"
        case messageID = "message_id"
        case agentID = "agent_id"
        case stepIndex = "step_index"
        case toolName = "tool_name"
        case toolGroup = "tool_group"
        case riskLevel = "risk_level"
        case argumentsJSON = "arguments_json"
        case errorMessage = "error_message"
        case attachmentID = "attachment_id"
        case durationMS = "duration_ms"
    }
}

struct ToolExecutionListResponse: Codable, Sendable {
    let items: [ToolExecutionModel]
}

struct HarnessModeResponse: Codable, Sendable {
    let conversationID: String
    let sessionAutoApprove: Bool

    enum CodingKeys: String, CodingKey {
        case conversationID = "conversation_id"
        case sessionAutoApprove = "session_auto_approve"
    }
}

struct StreamEnvelope: Codable, Sendable {
    let event: String
    let conversationID: String?
    let messageID: String?
    let agentID: String?
    let taskRunID: String?
    let timestamp: Int64
    let seq: Int64?
    let data: WSEventPayload?

    enum CodingKeys: String, CodingKey {
        case event, timestamp, data, seq
        case conversationID = "conversation_id"
        case messageID = "message_id"
        case agentID = "agent_id"
        case taskRunID = "task_run_id"
    }
}

// MARK: - Token Usage Models

struct TokenUsageTotalsModel: Codable, Equatable, Sendable {
    var inputTokens: Int64
    var outputTokens: Int64
    var totalTokens: Int64
    var callCount: Int64
    var estimatedCalls: Int64

    enum CodingKeys: String, CodingKey {
        case inputTokens = "input_tokens"
        case outputTokens = "output_tokens"
        case totalTokens = "total_tokens"
        case callCount = "call_count"
        case estimatedCalls = "estimated_calls"
    }

    static let zero = TokenUsageTotalsModel(inputTokens: 0, outputTokens: 0, totalTokens: 0, callCount: 0, estimatedCalls: 0)
}

struct ConversationTokenStatsModel: Codable, Identifiable, Equatable, Sendable {
    let conversationID: String
    var conversationTitle: String
    var conversationType: String
    var inputTokens: Int64
    var outputTokens: Int64
    var totalTokens: Int64
    var callCount: Int64
    var estimatedCalls: Int64
    var lastUsedAt: String?

    var id: String { conversationID }

    enum CodingKeys: String, CodingKey {
        case conversationID = "conversation_id"
        case conversationTitle = "conversation_title"
        case conversationType = "conversation_type"
        case inputTokens = "input_tokens"
        case outputTokens = "output_tokens"
        case totalTokens = "total_tokens"
        case callCount = "call_count"
        case estimatedCalls = "estimated_calls"
        case lastUsedAt = "last_used_at"
    }
}

struct DailyTokenStatsModel: Codable, Identifiable, Equatable, Sendable {
    let date: String
    var inputTokens: Int64
    var outputTokens: Int64
    var totalTokens: Int64
    var callCount: Int64
    var estimatedCalls: Int64

    var id: String { date }

    enum CodingKeys: String, CodingKey {
        case date
        case inputTokens = "input_tokens"
        case outputTokens = "output_tokens"
        case totalTokens = "total_tokens"
        case callCount = "call_count"
        case estimatedCalls = "estimated_calls"
    }

    static func emptyToday() -> DailyTokenStatsModel {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = .current
        formatter.dateFormat = "yyyy-MM-dd"
        return DailyTokenStatsModel(
            date: formatter.string(from: Date()),
            inputTokens: 0,
            outputTokens: 0,
            totalTokens: 0,
            callCount: 0,
            estimatedCalls: 0
        )
    }
}

struct TokenUsageOverviewModel: Codable, Equatable, Sendable {
    var today: DailyTokenStatsModel
    var allTime: TokenUsageTotalsModel
    var daily: [DailyTokenStatsModel]
    var conversations: [ConversationTokenStatsModel]

    enum CodingKeys: String, CodingKey {
        case today, daily, conversations
        case allTime = "all_time"
    }

    static func empty() -> TokenUsageOverviewModel {
        TokenUsageOverviewModel(
            today: .emptyToday(),
            allTime: .zero,
            daily: [],
            conversations: []
        )
    }
}

struct TokenUsageRecordModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let conversationID: String
    let messageID: String?
    let taskRunID: String?
    let agentID: String?
    let source: String
    let provider: String?
    let model: String?
    let inputTokens: Int64
    let outputTokens: Int64
    let totalTokens: Int64
    let estimated: Bool
    let dayKey: String
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, source, provider, model, estimated
        case conversationID = "conversation_id"
        case messageID = "message_id"
        case taskRunID = "task_run_id"
        case agentID = "agent_id"
        case inputTokens = "input_tokens"
        case outputTokens = "output_tokens"
        case totalTokens = "total_tokens"
        case dayKey = "day_key"
        case createdAt = "created_at"
    }
}

struct TokenUsageRecordListResponse: Codable, Sendable {
    let items: [TokenUsageRecordModel]
}

struct LiveTokenCallModel: Equatable, Sendable {
    let callID: String
    let conversationID: String
    let messageID: String
    var inputTokens: Int64
    var outputTokens: Int64
    var totalTokens: Int64
    var estimated: Bool
}

struct EffectiveTokenUsage: Equatable, Sendable {
    let inputTokens: Int64
    let outputTokens: Int64
    let totalTokens: Int64
    let callCount: Int64
    let estimatedCalls: Int64
    let isLive: Bool
    let liveInputDelta: Int64
    let liveOutputDelta: Int64

    var hasAnyUsage: Bool {
        totalTokens > 0 || callCount > 0 || isLive
    }
}

enum TokenNumberFormatter {
    private static let groupedFormatter: NumberFormatter = {
        let f = NumberFormatter()
        f.numberStyle = .decimal
        f.groupingSeparator = ","
        return f
    }()

    static func exact(_ n: Int64) -> String {
        groupedFormatter.string(from: NSNumber(value: n)) ?? "\(n)"
    }

    static func compact(_ n: Int64) -> String {
        if n >= 1_000_000 {
            return String(format: "%.2fM", Double(n) / 1_000_000.0)
        }
        if n >= 10_000 {
            return String(format: "%.1fk", Double(n) / 1_000.0)
        }
        if n >= 1_000 {
            return String(format: "%.2fk", Double(n) / 1_000.0)
        }
        return "\(n)"
    }

    static func sourceLabel(_ source: String) -> String {
        switch source {
        case "chat": return "对话回复"
        case "harness": return "工具执行步"
        case "round_robin_prep": return "轮流辩论预研"
        case "summary": return "上下文压缩"
        case "memory_extract": return "记忆提炼"
        case "moderator_route": return "主持人分诊"
        case "remote_a2a": return "远程 A2A"
        default: return source.isEmpty ? "对话" : source
        }
    }
}

// MARK: - Scheduled Agent Models (定时 Agent)

struct SandboxCleanupTaskConfigModel: Codable, Equatable, Sendable {
    var sandboxMaxAgeHours: Int
    var cleanTempSandboxes: Bool
    var cleanOrphanTempFiles: Bool
    var cleanUnboundAttachments: Bool
    var cleanDeletedConversationAttachments: Bool
    var unboundAttachmentMaxAgeHours: Int
    var forceAll: Bool

    static let defaultConfig = SandboxCleanupTaskConfigModel(
        sandboxMaxAgeHours: 24,
        cleanTempSandboxes: true,
        cleanOrphanTempFiles: true,
        cleanUnboundAttachments: true,
        cleanDeletedConversationAttachments: true,
        unboundAttachmentMaxAgeHours: 24,
        forceAll: false
    )

    enum CodingKeys: String, CodingKey {
        case sandboxMaxAgeHours = "sandbox_max_age_hours"
        case cleanTempSandboxes = "clean_temp_sandboxes"
        case cleanOrphanTempFiles = "clean_orphan_temp_files"
        case cleanUnboundAttachments = "clean_unbound_attachments"
        case cleanDeletedConversationAttachments = "clean_deleted_conversation_attachments"
        case unboundAttachmentMaxAgeHours = "unbound_attachment_max_age_hours"
        case forceAll = "force_all"
    }

    init(
        sandboxMaxAgeHours: Int = 24,
        cleanTempSandboxes: Bool = true,
        cleanOrphanTempFiles: Bool = true,
        cleanUnboundAttachments: Bool = true,
        cleanDeletedConversationAttachments: Bool = true,
        unboundAttachmentMaxAgeHours: Int = 24,
        forceAll: Bool = false
    ) {
        self.sandboxMaxAgeHours = sandboxMaxAgeHours
        self.cleanTempSandboxes = cleanTempSandboxes
        self.cleanOrphanTempFiles = cleanOrphanTempFiles
        self.cleanUnboundAttachments = cleanUnboundAttachments
        self.cleanDeletedConversationAttachments = cleanDeletedConversationAttachments
        self.unboundAttachmentMaxAgeHours = unboundAttachmentMaxAgeHours
        self.forceAll = forceAll
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sandboxMaxAgeHours = try c.decodeIfPresent(Int.self, forKey: .sandboxMaxAgeHours) ?? 24
        cleanTempSandboxes = try c.decodeIfPresent(Bool.self, forKey: .cleanTempSandboxes) ?? true
        cleanOrphanTempFiles = try c.decodeIfPresent(Bool.self, forKey: .cleanOrphanTempFiles) ?? true
        cleanUnboundAttachments = try c.decodeIfPresent(Bool.self, forKey: .cleanUnboundAttachments) ?? true
        cleanDeletedConversationAttachments = try c.decodeIfPresent(Bool.self, forKey: .cleanDeletedConversationAttachments) ?? true
        unboundAttachmentMaxAgeHours = try c.decodeIfPresent(Int.self, forKey: .unboundAttachmentMaxAgeHours) ?? 24
        forceAll = try c.decodeIfPresent(Bool.self, forKey: .forceAll) ?? false
    }
}

struct ScheduledAgentTaskModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let presetKey: String
    var name: String
    var description: String
    var agentID: String
    var conversationID: String
    var taskKind: String // sandbox_cache_cleanup | agent_prompt
    var enabled: Bool
    var scheduleType: String // interval | daily
    var intervalMinutes: Int
    var dailyTime: String
    var prompt: String
    var configJSON: String
    var postToChat: Bool
    var lastRunAt: String?
    var nextRunAt: String?
    var lastStatus: String?
    var lastSummary: String?
    var lastError: String?
    var lastBytesFreed: Int64
    var totalRuns: Int64
    var totalBytesFreed: Int64

    var isSandboxCleanup: Bool {
        taskKind == "sandbox_cache_cleanup"
    }

    var parsedSandboxConfig: SandboxCleanupTaskConfigModel {
        guard !configJSON.isEmpty,
              let data = configJSON.data(using: .utf8),
              let cfg = try? JSONDecoder().decode(SandboxCleanupTaskConfigModel.self, from: data) else {
            return .defaultConfig
        }
        return cfg
    }

    var scheduleDisplayLabel: String {
        if scheduleType == "daily" {
            return "每天 \(dailyTime.isEmpty ? "03:00" : dailyTime)"
        }
        if intervalMinutes >= 1440 && intervalMinutes % 1440 == 0 {
            return "每 \(intervalMinutes / 1440) 天"
        }
        if intervalMinutes >= 60 && intervalMinutes % 60 == 0 {
            return "每 \(intervalMinutes / 60) 小时"
        }
        return "每 \(intervalMinutes) 分钟"
    }

    enum CodingKeys: String, CodingKey {
        case id, name, description, enabled, prompt
        case presetKey = "preset_key"
        case agentID = "agent_id"
        case conversationID = "conversation_id"
        case taskKind = "task_kind"
        case scheduleType = "schedule_type"
        case intervalMinutes = "interval_minutes"
        case dailyTime = "daily_time"
        case configJSON = "config_json"
        case postToChat = "post_to_chat"
        case lastRunAt = "last_run_at"
        case nextRunAt = "next_run_at"
        case lastStatus = "last_status"
        case lastSummary = "last_summary"
        case lastError = "last_error"
        case lastBytesFreed = "last_bytes_freed"
        case totalRuns = "total_runs"
        case totalBytesFreed = "total_bytes_freed"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        presetKey = try c.decodeIfPresent(String.self, forKey: .presetKey) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        agentID = try c.decodeIfPresent(String.self, forKey: .agentID) ?? ""
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID) ?? ""
        taskKind = try c.decodeIfPresent(String.self, forKey: .taskKind) ?? "sandbox_cache_cleanup"
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        scheduleType = try c.decodeIfPresent(String.self, forKey: .scheduleType) ?? "interval"
        intervalMinutes = try c.decodeIfPresent(Int.self, forKey: .intervalMinutes) ?? 60
        dailyTime = try c.decodeIfPresent(String.self, forKey: .dailyTime) ?? "03:00"
        prompt = try c.decodeIfPresent(String.self, forKey: .prompt) ?? ""
        configJSON = try c.decodeIfPresent(String.self, forKey: .configJSON) ?? ""
        postToChat = try c.decodeIfPresent(Bool.self, forKey: .postToChat) ?? true
        lastRunAt = try c.decodeIfPresent(String.self, forKey: .lastRunAt)
        nextRunAt = try c.decodeIfPresent(String.self, forKey: .nextRunAt)
        lastStatus = try c.decodeIfPresent(String.self, forKey: .lastStatus)
        lastSummary = try c.decodeIfPresent(String.self, forKey: .lastSummary)
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
        lastBytesFreed = try c.decodeIfPresent(Int64.self, forKey: .lastBytesFreed) ?? 0
        totalRuns = try c.decodeIfPresent(Int64.self, forKey: .totalRuns) ?? 0
        totalBytesFreed = try c.decodeIfPresent(Int64.self, forKey: .totalBytesFreed) ?? 0
    }
}

struct ScheduledAgentRunModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let taskID: String
    let agentID: String
    let conversationID: String
    let trigger: String
    let status: String
    let summary: String
    let errorMessage: String?
    let bytesFreed: Int64
    let itemsRemoved: Int
    let durationMS: Int64
    let startedAt: String
    let finishedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, trigger, status, summary
        case taskID = "task_id"
        case agentID = "agent_id"
        case conversationID = "conversation_id"
        case errorMessage = "error_message"
        case bytesFreed = "bytes_freed"
        case itemsRemoved = "items_removed"
        case durationMS = "duration_ms"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        taskID = try c.decodeIfPresent(String.self, forKey: .taskID) ?? ""
        agentID = try c.decodeIfPresent(String.self, forKey: .agentID) ?? ""
        conversationID = try c.decodeIfPresent(String.self, forKey: .conversationID) ?? ""
        trigger = try c.decodeIfPresent(String.self, forKey: .trigger) ?? "scheduled"
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "completed"
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        errorMessage = try c.decodeIfPresent(String.self, forKey: .errorMessage)
        bytesFreed = try c.decodeIfPresent(Int64.self, forKey: .bytesFreed) ?? 0
        itemsRemoved = try c.decodeIfPresent(Int.self, forKey: .itemsRemoved) ?? 0
        durationMS = try c.decodeIfPresent(Int64.self, forKey: .durationMS) ?? 0
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt) ?? ""
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
    }
}

struct ScheduledAgentListResponseModel: Codable, Sendable {
    let items: [ScheduledAgentTaskModel]
    let runningIDs: [String]

    enum CodingKeys: String, CodingKey {
        case items
        case runningIDs = "running_ids"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.decodeIfPresent([ScheduledAgentTaskModel].self, forKey: .items) ?? []
        runningIDs = try c.decodeIfPresent([String].self, forKey: .runningIDs) ?? []
    }
}

struct ScheduledAgentRunListResponseModel: Codable, Sendable {
    let items: [ScheduledAgentRunModel]
}

struct ScheduledAgentRunResponseModel: Codable, Sendable {
    let task: ScheduledAgentTaskModel
    let run: ScheduledAgentRunModel
}

struct EnsureSandboxCleanerResponseModel: Codable, Sendable {
    let agent: AgentModel?
    let task: ScheduledAgentTaskModel?
    let conversation: ConversationModel?
    let createdAgent: Bool
    let createdTask: Bool

    enum CodingKeys: String, CodingKey {
        case agent, task, conversation
        case createdAgent = "created_agent"
        case createdTask = "created_task"
    }
}

struct CreateScheduledAgentTaskRequestModel: Encodable, Sendable {
    let name: String
    let description: String
    let agentID: String
    let taskKind: String
    let enabled: Bool
    let scheduleType: String
    let intervalMinutes: Int
    let dailyTime: String
    let prompt: String
    let sandboxConfig: SandboxCleanupTaskConfigModel?
    let postToChat: Bool

    enum CodingKeys: String, CodingKey {
        case name, description, enabled, prompt
        case agentID = "agent_id"
        case taskKind = "task_kind"
        case scheduleType = "schedule_type"
        case intervalMinutes = "interval_minutes"
        case dailyTime = "daily_time"
        case sandboxConfig = "sandbox_config"
        case postToChat = "post_to_chat"
    }
}

struct UpdateScheduledAgentTaskRequestModel: Encodable, Sendable {
    var name: String?
    var description: String?
    var agentID: String?
    var enabled: Bool?
    var scheduleType: String?
    var intervalMinutes: Int?
    var dailyTime: String?
    var prompt: String?
    var sandboxConfig: SandboxCleanupTaskConfigModel?
    var postToChat: Bool?

    enum CodingKeys: String, CodingKey {
        case name, description, enabled, prompt
        case agentID = "agent_id"
        case scheduleType = "schedule_type"
        case intervalMinutes = "interval_minutes"
        case dailyTime = "daily_time"
        case sandboxConfig = "sandbox_config"
        case postToChat = "post_to_chat"
    }
}
