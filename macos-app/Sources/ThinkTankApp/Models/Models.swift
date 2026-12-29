import Foundation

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
    let agentCardJSON: String
    let status: String

    enum CodingKeys: String, CodingKey {
        case id, type, role, name, avatar, description, status, skills
        case presetKey = "preset_key"
        case endpointURL = "endpoint_url"
        case systemPrompt = "system_prompt"
        case modelProvider = "model_provider"
        case modelBaseURL = "model_base_url"
        case hasModelAPIKey = "has_model_api_key"
        case modelName = "model_name"
        case harnessConfig = "harness_config"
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
        agentCardJSON = try c.decodeIfPresent(String.self, forKey: .agentCardJSON) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "active"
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

    var supportedInputModes: [String] {
        guard let data = agentCardJSON.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let modes = obj["defaultInputModes"] as? [String], !modes.isEmpty else {
            return ["text/plain"]
        }
        return modes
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
    let rollingSummary: String?
    let summaryUptoMsgID: String?
    let members: [ConversationMemberModel]?

    enum CodingKeys: String, CodingKey {
        case id, type, title, members
        case workingDir = "working_dir"
        case groupMode = "group_mode"
        case moderatorAgentID = "moderator_agent_id"
        case rollingSummary = "rolling_summary"
        case summaryUptoMsgID = "summary_upto_msg_id"
    }

    init(
        id: String,
        type: String,
        title: String,
        workingDir: String,
        groupMode: String,
        moderatorAgentID: String?,
        rollingSummary: String?,
        summaryUptoMsgID: String?,
        members: [ConversationMemberModel]?
    ) {
        self.id = id
        self.type = type
        self.title = title
        self.workingDir = workingDir
        self.groupMode = groupMode
        self.moderatorAgentID = moderatorAgentID
        self.rollingSummary = rollingSummary
        self.summaryUptoMsgID = summaryUptoMsgID
        self.members = members
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        type = try c.decode(String.self, forKey: .type)
        title = try c.decode(String.self, forKey: .title)
        workingDir = try c.decodeIfPresent(String.self, forKey: .workingDir) ?? ""
        groupMode = try c.decodeIfPresent(String.self, forKey: .groupMode) ?? "broadcast"
        moderatorAgentID = try c.decodeIfPresent(String.self, forKey: .moderatorAgentID)
        rollingSummary = try c.decodeIfPresent(String.self, forKey: .rollingSummary)
        summaryUptoMsgID = try c.decodeIfPresent(String.self, forKey: .summaryUptoMsgID)
        members = try c.decodeIfPresent([ConversationMemberModel].self, forKey: .members)
    }

    func updatingSummary(rollingSummary: String?, summaryUptoMsgID: String?) -> ConversationModel {
        ConversationModel(
            id: id,
            type: type,
            title: title,
            workingDir: workingDir,
            groupMode: groupMode,
            moderatorAgentID: moderatorAgentID,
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
        "\(agentID)-\(skill ?? "")-\(testContext?.tenantID ?? "")-\(agentName)"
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
    private var cachedParts: [MessagePart]
    private(set) var contentVersion: Int

    init(
        id: String,
        conversationID: String,
        senderType: String,
        senderAgentID: String?,
        partsJSON: String = #"[{"kind":"text","text":""}]"#,
        status: String = "streaming",
        errorMessage: String? = nil,
        latencyMS: Int64? = nil
    ) {
        self.id = id
        self.conversationID = conversationID
        self.senderType = senderType
        self.senderAgentID = senderAgentID
        self.partsJSON = partsJSON
        self.status = status
        self.errorMessage = errorMessage
        self.latencyMS = latencyMS
        self.cachedParts = Self.parseParts(from: partsJSON)
        self.contentVersion = 0
    }

    enum CodingKeys: String, CodingKey {
        case id, status
        case conversationID = "conversation_id"
        case senderType = "sender_type"
        case senderAgentID = "sender_agent_id"
        case partsJSON = "parts_json"
        case errorMessage = "error_message"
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
        latencyMS = nil
        cachedParts = Self.parseParts(from: partsJSON)
        contentVersion = 0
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
        cachedParts.compactMap { $0.kind == "text" ? $0.text : nil }.joined(separator: "\n")
    }

    var fileParts: [MessageFilePart] {
        cachedParts.compactMap { $0.kind == "file" ? $0.file : nil }
    }

    var toolEvents: [HarnessToolEvent] {
        cachedParts.flatMap { part -> [HarnessToolEvent] in
            guard part.kind == "data", part.data?.type == "tool_events" else { return [] }
            return part.data?.events ?? []
        }
    }

    var qaFindings: [QAFindingModel] {
        cachedParts.flatMap { part -> [QAFindingModel] in
            guard part.kind == "data", part.data?.type == "qa_findings" else { return [] }
            return part.data?.findings ?? []
        }
    }

    var qaGovernanceEvents: [QAGovernanceEventModel] {
        cachedParts.flatMap { part -> [QAGovernanceEventModel] in
            guard part.kind == "data", part.data?.type == "qa_governance" else { return [] }
            return part.data?.governanceEvents ?? []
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

    var collapsedPreviewText: String {
        let flat = displayText
            .replacingOccurrences(of: "\r\n", with: " ")
            .replacingOccurrences(of: "\n", with: " ")
            .replacingOccurrences(of: "\t", with: " ")
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if !flat.isEmpty {
            if flat.count <= 90 { return flat }
            return String(flat.prefix(90)) + "…"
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
            if let summary = lastGov.summary, !summary.isEmpty { return summary }
            return "QA 治理编排过程（\(qaGovernanceEvents.count) 项）"
        }
        if !fileParts.isEmpty {
            return "包含 \(fileParts.count) 个附件"
        }
        if isProcessing {
            return "正在处理中…"
        }
        return "(无文本内容)"
    }

    var processingSummaryExcerpt: String {
        let cleaned = displayText
            .replacingOccurrences(of: "\r\n", with: "\n")
            .split(separator: "\n", omittingEmptySubsequences: true)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
            .joined(separator: " ")
        guard !cleaned.isEmpty else { return "" }
        if cleaned.count <= 180 {
            return cleaned
        }
        let head = String(cleaned.prefix(75)).trimmingCharacters(in: .whitespaces)
        let tail = String(cleaned.suffix(95)).trimmingCharacters(in: .whitespaces)
        return "\(head) … \(tail)"
    }

    mutating func appendDelta(_ delta: String) {
        if let lastTextIdx = cachedParts.lastIndex(where: { $0.kind == "text" }) {
            let current = cachedParts[lastTextIdx].text ?? ""
            cachedParts[lastTextIdx] = MessagePart(kind: "text", text: current + delta)
        } else {
            cachedParts.append(MessagePart(kind: "text", text: delta))
        }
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
        contentVersion &+= 1
        if let data = try? JSONEncoder().encode(parts),
           let str = String(data: data, encoding: .utf8) {
            partsJSON = str
        }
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
    let contextSummaryThreshold: Int?
    let contextCharThreshold: Int?
    let contextKeepRecentWindow: Int?

    enum CodingKeys: String, CodingKey {
        case llmProvider = "llm_provider"
        case llmBaseURL = "llm_base_url"
        case llmModel = "llm_model"
        case hasAPIKey = "has_api_key"
        case contextSummaryThreshold = "context_summary_threshold"
        case contextCharThreshold = "context_char_threshold"
        case contextKeepRecentWindow = "context_keep_recent_window"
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

    var rawRatio: Double {
        max(messageRatio, charRatio)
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
        keepRecentWindow: Int
    ) -> ConversationContextMetrics {
        let safeMsgLimit = max(4, summaryThreshold)
        let safeCharLimit = max(2000, charThreshold)
        let safeKeep = max(2, min(keepRecentWindow, safeMsgLimit - 1))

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

        func countText(_ text: String) {
            for scalar in text.unicodeScalars {
                activeChars += 1
                let v = scalar.value
                if (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3000...0x303F).contains(v) || (0xFF00...0xFFEF).contains(v) {
                    cjkCount += 1
                } else {
                    otherCount += 1
                }
            }
        }

        for msg in activeMessages {
            countText(msg.displayText)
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

    enum CodingKeys: String, CodingKey {
        case delta, status, error, kind, summary, output, finding, reason, mode
        case latencyMS = "latency_ms"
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
    let data: WSEventPayload?

    enum CodingKeys: String, CodingKey {
        case event, timestamp, data
        case conversationID = "conversation_id"
        case messageID = "message_id"
        case agentID = "agent_id"
        case taskRunID = "task_run_id"
    }
}
