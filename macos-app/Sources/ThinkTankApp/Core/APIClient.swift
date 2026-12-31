import Foundation
import UniformTypeIdentifiers

private struct CreateAgentRequest: Encodable {
    let type: String
    let role: String
    let name: String
    let avatar: String
    let description: String
    let systemPrompt: String
    let modelProvider: String
    let modelBaseURL: String
    let modelAPIKey: String
    let modelName: String
    let harnessConfig: HarnessConfigModel?
    let skills: [AgentSkillModel]?
    let globalSkills: [String]?
    let endpointURL: String
    let authHeader: String
    let inputModes: [String]

    enum CodingKeys: String, CodingKey {
        case type, role, name, avatar, description, skills
        case systemPrompt = "system_prompt"
        case modelProvider = "model_provider"
        case modelBaseURL = "model_base_url"
        case modelAPIKey = "model_api_key"
        case modelName = "model_name"
        case harnessConfig = "harness_config"
        case globalSkills = "global_skills"
        case endpointURL = "endpoint_url"
        case authHeader = "auth_header"
        case inputModes = "input_modes"
    }
}

private struct UpdateAgentRequest: Encodable {
    let name: String
    let role: String
    let avatar: String
    let description: String
    let systemPrompt: String
    let modelProvider: String
    let modelBaseURL: String
    let modelAPIKey: String
    let clearModelAPIKey: Bool
    let modelName: String
    let harnessConfig: HarnessConfigModel?
    let skills: [AgentSkillModel]?
    let globalSkills: [String]?
    let authHeader: String
    let inputModes: [String]

    enum CodingKeys: String, CodingKey {
        case name, role, avatar, description, skills
        case systemPrompt = "system_prompt"
        case modelProvider = "model_provider"
        case modelBaseURL = "model_base_url"
        case modelAPIKey = "model_api_key"
        case clearModelAPIKey = "clear_model_api_key"
        case modelName = "model_name"
        case harnessConfig = "harness_config"
        case globalSkills = "global_skills"
        case authHeader = "auth_header"
        case inputModes = "input_modes"
    }
}

private struct UpdateGlobalSkillsConfigRequest: Encodable {
    let skillsDir: String

    enum CodingKeys: String, CodingKey {
        case skillsDir = "skills_dir"
    }
}

private struct SyncGlobalSkillsRequest: Encodable {
    let sourceDir: String
    let overwrite: Bool
    let exclude: [String]

    enum CodingKeys: String, CodingKey {
        case overwrite, exclude
        case sourceDir = "source_dir"
    }
}

private struct EnsureQASuiteRequest: Encodable {
    let includeOptional: Bool
    let createGroup: Bool
    let presetKeys: [String]?

    enum CodingKeys: String, CodingKey {
        case includeOptional = "include_optional"
        case createGroup = "create_group"
        case presetKeys = "preset_keys"
    }
}

private struct HarnessApprovalRequest: Encodable {
    let decision: String
    let reason: String
}

private struct HarnessModeUpdateRequest: Encodable {
    let sessionAutoApprove: Bool

    enum CodingKeys: String, CodingKey {
        case sessionAutoApprove = "session_auto_approve"
    }
}

private struct DiscoverAgentRequest: Encodable {
    let endpointURL: String
    let authHeader: String

    enum CodingKeys: String, CodingKey {
        case endpointURL = "endpoint_url"
        case authHeader = "auth_header"
    }
}

private struct SendMessageRequest: Encodable {
    let text: String
    let attachmentIDs: [String]
    let mentionAgentIDs: [String]

    enum CodingKeys: String, CodingKey {
        case text
        case attachmentIDs = "attachment_ids"
        case mentionAgentIDs = "mention_agent_ids"
    }
}

private struct BranchConversationRequest: Encodable {
    let messageID: String
    let targetAgentID: String?

    enum CodingKeys: String, CodingKey {
        case messageID = "message_id"
        case targetAgentID = "target_agent_id"
    }
}

private struct CreateGroupRequest: Encodable {
    let title: String
    let groupMode: String
    let moderatorAgentID: String?
    let maxRounds: Int
    let memberIDs: [String]
    let autoGenerateConclusionCard: Bool?

    enum CodingKeys: String, CodingKey {
        case title
        case groupMode = "group_mode"
        case moderatorAgentID = "moderator_agent_id"
        case maxRounds = "max_rounds"
        case memberIDs = "member_ids"
        case autoGenerateConclusionCard = "auto_generate_conclusion_card"
    }
}

private struct UpdateGroupRequest: Encodable {
    let title: String?
    let workingDir: String?
    let groupMode: String?
    let moderatorAgentID: String?
    let maxRounds: Int?
    let memberIDs: [String]?
    let autoGenerateConclusionCard: Bool?

    enum CodingKeys: String, CodingKey {
        case title
        case workingDir = "working_dir"
        case groupMode = "group_mode"
        case moderatorAgentID = "moderator_agent_id"
        case maxRounds = "max_rounds"
        case memberIDs = "member_ids"
        case autoGenerateConclusionCard = "auto_generate_conclusion_card"
    }
}

// MARK: - Conclusion Card & Replay Request Models

private struct GenerateConclusionCardRequest: Encodable {
    let scope: String
    let fromMsgID: String?
    let toMsgID: String?
    let runAsync: Bool?

    enum CodingKeys: String, CodingKey {
        case scope
        case fromMsgID = "from_msg_id"
        case toMsgID = "to_msg_id"
        case runAsync = "async"
    }
}

private struct UpdateConclusionCardRequest: Encodable {
    let title: String?
    let executiveSummary: String?
    let actionItems: [ActionItemModel]?
    let hypotheses: [HypothesisItemModel]?

    enum CodingKeys: String, CodingKey {
        case title, hypotheses
        case executiveSummary = "executive_summary"
        case actionItems = "action_items"
    }
}

private struct PromoteConclusionMemoriesRequest: Encodable {
    let conclusionIDs: [String]?
    let actionItemIDs: [String]?
    let hypothesisIDs: [String]?
    let includeExecutiveSummary: Bool?

    enum CodingKeys: String, CodingKey {
        case conclusionIDs = "conclusion_ids"
        case actionItemIDs = "action_item_ids"
        case hypothesisIDs = "hypothesis_ids"
        case includeExecutiveSummary = "include_executive_summary"
    }
}

private struct ConclusionCardListResponse: Decodable {
    let items: [ConclusionCardModel]
}

private struct PromoteMemoriesResponse: Decodable {
    let items: [MemoryModel]
}

struct ConclusionCardExportFile: Sendable {
    let data: Data
    let filename: String
    let contentType: String
}

private struct CreateMemoryRequest: Encodable {
    let scope: String
    let agentID: String?
    let category: String
    let content: String
    let importance: Double

    enum CodingKeys: String, CodingKey {
        case scope, category, content, importance
        case agentID = "agent_id"
    }
}

private struct UpdateMemoryRequest: Encodable {
    let content: String
    let category: String
    let importance: Double
}

private struct CreateCatalogSourceRequest: Encodable {
    let name: String
    let sourceType: String
    let url: String
    let authHeader: String
    let trustLevel: String
    let syncIntervalMinutes: Int
    let syncNow: Bool

    enum CodingKeys: String, CodingKey {
        case name, url
        case sourceType = "source_type"
        case authHeader = "auth_header"
        case trustLevel = "trust_level"
        case syncIntervalMinutes = "sync_interval_minutes"
        case syncNow = "sync_now"
    }
}

private struct ProbeCatalogEntryRequest: Encodable {
    let authHeader: String

    enum CodingKeys: String, CodingKey {
        case authHeader = "auth_header"
    }
}

private struct InstallCatalogEntryRequest: Encodable {
    let authHeader: String
    let customName: String
    let duplicatePolicy: String
    let addToConversationID: String

    enum CodingKeys: String, CodingKey {
        case authHeader = "auth_header"
        case customName = "custom_name"
        case duplicatePolicy = "duplicate_policy"
        case addToConversationID = "add_to_conversation_id"
    }
}

private struct QuickConnectCatalogRequest: Encodable {
    let endpointURL: String
    let authHeader: String
    let customName: String
    let duplicatePolicy: String
    let addToConversationID: String

    enum CodingKeys: String, CodingKey {
        case endpointURL = "endpoint_url"
        case authHeader = "auth_header"
        case customName = "custom_name"
        case duplicatePolicy = "duplicate_policy"
        case addToConversationID = "add_to_conversation_id"
    }
}

private struct PublishCatalogAgentRequest: Encodable {
    let sourceID: String
    let slug: String
    let category: String
    let tags: [String]
    let vendor: String
    let trustLevel: String

    enum CodingKeys: String, CodingKey {
        case slug, category, tags, vendor
        case sourceID = "source_id"
        case trustLevel = "trust_level"
    }
}

private struct CatalogSourceListResponse: Decodable {
    let items: [CatalogSourceModel]
}

private struct CatalogEntryListResponse: Decodable {
    let items: [CatalogEntryModel]
}

final class APIClient: Sendable {
    let baseURL: URL
    let authToken: String

    init(port: Int, authToken: String = "") {
        self.baseURL = URL(string: "http://127.0.0.1:\(port)/api/v1")!
        self.authToken = authToken
    }

    private func makeRequest(url: URL, method: String = "GET") -> URLRequest {
        var req = URLRequest(url: url)
        req.httpMethod = method
        if !authToken.isEmpty {
            req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }
        return req
    }

    func fetchHealth() async throws -> HealthResponse {
        try await request("GET", path: "health", body: Optional<String>.none)
    }

    func listAgents() async throws -> [AgentModel] {
        let resp: AgentListResponse = try await request("GET", path: "agents", body: Optional<String>.none)
        return resp.items
    }

    func discoverRemoteAgent(endpointURL: String, authHeader: String) async throws -> DiscoverAgentResponse {
        try await request(
            "POST",
            path: "agents/discover",
            body: DiscoverAgentRequest(endpointURL: endpointURL, authHeader: authHeader)
        )
    }

    func refreshRemoteCard(id: String) async throws -> AgentModel {
        try await request("POST", path: "agents/\(id)/refresh-card", body: Optional<String>.none)
    }

    func createAgent(
        type: String = "hosted",
        role: String = "specialist",
        name: String,
        avatar: String,
        description: String,
        systemPrompt: String,
        modelProvider: String,
        modelBaseURL: String,
        modelAPIKey: String,
        modelName: String,
        harnessConfig: HarnessConfigModel? = nil,
        skills: [AgentSkillModel]? = nil,
        globalSkills: [String]? = nil,
        endpointURL: String = "",
        authHeader: String = "",
        inputModes: [String]
    ) async throws -> AgentModel {
        let payload = CreateAgentRequest(
            type: type,
            role: role,
            name: name,
            avatar: avatar,
            description: description,
            systemPrompt: systemPrompt,
            modelProvider: modelProvider,
            modelBaseURL: modelBaseURL,
            modelAPIKey: modelAPIKey,
            modelName: modelName,
            harnessConfig: harnessConfig,
            skills: skills,
            globalSkills: globalSkills,
            endpointURL: endpointURL,
            authHeader: authHeader,
            inputModes: inputModes
        )
        return try await request("POST", path: "agents", body: payload)
    }

    func updateAgent(
        id: String,
        role: String,
        name: String,
        avatar: String,
        description: String,
        systemPrompt: String,
        modelProvider: String,
        modelBaseURL: String,
        modelAPIKey: String,
        clearModelAPIKey: Bool,
        modelName: String,
        harnessConfig: HarnessConfigModel? = nil,
        skills: [AgentSkillModel]? = nil,
        globalSkills: [String]? = nil,
        authHeader: String = "",
        inputModes: [String]
    ) async throws -> AgentModel {
        let payload = UpdateAgentRequest(
            name: name,
            role: role,
            avatar: avatar,
            description: description,
            systemPrompt: systemPrompt,
            modelProvider: modelProvider,
            modelBaseURL: modelBaseURL,
            modelAPIKey: modelAPIKey,
            clearModelAPIKey: clearModelAPIKey,
            modelName: modelName,
            harnessConfig: harnessConfig,
            skills: skills,
            globalSkills: globalSkills,
            authHeader: authHeader,
            inputModes: inputModes
        )
        return try await request("PUT", path: "agents/\(id)", body: payload)
    }

    // MARK: - QA Presets Suite & Governance Guardrails

    func listQAPresets() async throws -> [QAPresetItem] {
        let resp: QAPresetListResponse = try await request("GET", path: "presets/qa-suite", body: Optional<String>.none)
        return resp.items
    }

    func ensureQASuite(includeOptional: Bool = true, createGroup: Bool = true, presetKeys: [String]? = nil) async throws -> QASuiteEnsureResponse {
        try await request(
            "POST",
            path: "presets/qa-suite",
            body: EnsureQASuiteRequest(includeOptional: includeOptional, createGroup: createGroup, presetKeys: presetKeys)
        )
    }

    func getQAGuardrails() async throws -> QAGuardrailPolicyModel {
        try await request("GET", path: "qa/guardrails", body: Optional<String>.none)
    }

    func updateQAGuardrails(_ policy: QAGuardrailPolicyModel) async throws -> QAGuardrailPolicyModel {
        try await request("PUT", path: "qa/guardrails", body: policy)
    }

    func checkQAScope(url: String) async throws -> ScopeCheckResponse {
        try await request("POST", path: "qa/scope/check", body: ["url": url])
    }

    func listQARuns(conversationID: String? = nil, limit: Int = 30) async throws -> [QARunRecordModel] {
        var comps = URLComponents(url: baseURL.appendingPathComponent("qa/runs"), resolvingAgainstBaseURL: false)!
        var items = [URLQueryItem(name: "limit", value: String(limit))]
        if let conversationID, !conversationID.isEmpty {
            items.append(URLQueryItem(name: "conversation_id", value: conversationID))
        }
        comps.queryItems = items
        let req = makeRequest(url: comps.url!)
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        return try JSONDecoder().decode(QARunListResponse.self, from: data).items
    }

    func abortQARun(id: String, reason: String = "用户手动触发紧急熔断") async throws {
        var req = makeRequest(url: baseURL.appendingPathComponent("qa/runs/\(id)/abort"), method: "POST")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(["reason": reason])
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
    }

    // MARK: - Harness (Laptop Operation)

    func fetchHarnessStatus() async throws -> HarnessStatusResponse {
        try await request("GET", path: "harness/status", body: Optional<String>.none)
    }

    func createMacOperatorPreset() async throws -> AgentModel {
        try await request("POST", path: "harness/preset-agent", body: Optional<String>.none)
    }

    func respondHarnessApproval(id: String, decision: String, reason: String = "") async throws {
        var req = makeRequest(url: baseURL.appendingPathComponent("harness/approvals/\(id)"), method: "POST")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(HarnessApprovalRequest(decision: decision, reason: reason))
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
    }

    func listToolExecutions(conversationID: String? = nil, limit: Int = 50) async throws -> [ToolExecutionModel] {
        var comps = URLComponents(url: baseURL.appendingPathComponent("harness/executions"), resolvingAgainstBaseURL: false)!
        var items = [URLQueryItem(name: "limit", value: String(limit))]
        if let conversationID, !conversationID.isEmpty {
            items.append(URLQueryItem(name: "conversation_id", value: conversationID))
        }
        comps.queryItems = items
        let req = makeRequest(url: comps.url!)
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        return try JSONDecoder().decode(ToolExecutionListResponse.self, from: data).items
    }

    func getSessionHarnessMode(conversationID: String) async throws -> Bool {
        let resp: HarnessModeResponse = try await request("GET", path: "conversations/\(conversationID)/harness-mode", body: Optional<String>.none)
        return resp.sessionAutoApprove
    }

    func setSessionHarnessMode(conversationID: String, autoApprove: Bool) async throws -> Bool {
        let resp: HarnessModeResponse = try await request(
            "PUT",
            path: "conversations/\(conversationID)/harness-mode",
            body: HarnessModeUpdateRequest(sessionAutoApprove: autoApprove)
        )
        return resp.sessionAutoApprove
    }

    func deleteAgent(id: String) async throws {
        try await requestNoContent("DELETE", path: "agents/\(id)")
    }

    func listConversations() async throws -> [ConversationModel] {
        let resp: ConversationListResponse = try await request("GET", path: "conversations", body: Optional<String>.none)
        return resp.items
    }

    func createGroup(title: String, groupMode: String, moderatorAgentID: String? = nil, maxRounds: Int = 1, memberIDs: [String], autoGenerateConclusionCard: Bool? = nil) async throws -> ConversationModel {
        try await request(
            "POST",
            path: "conversations",
            body: CreateGroupRequest(
                title: title,
                groupMode: groupMode,
                moderatorAgentID: moderatorAgentID,
                maxRounds: maxRounds,
                memberIDs: memberIDs,
                autoGenerateConclusionCard: autoGenerateConclusionCard
            )
        )
    }

    func updateGroup(id: String, title: String? = nil, workingDir: String? = nil, groupMode: String? = nil, moderatorAgentID: String? = nil, maxRounds: Int? = nil, memberIDs: [String]? = nil, autoGenerateConclusionCard: Bool? = nil) async throws -> ConversationModel {
        try await request(
            "PATCH",
            path: "conversations/\(id)",
            body: UpdateGroupRequest(
                title: title,
                workingDir: workingDir,
                groupMode: groupMode,
                moderatorAgentID: moderatorAgentID,
                maxRounds: maxRounds,
                memberIDs: memberIDs,
                autoGenerateConclusionCard: autoGenerateConclusionCard
            )
        )
    }

    func updateConversationWorkingDir(id: String, workingDir: String) async throws -> ConversationModel {
        try await updateGroup(id: id, workingDir: workingDir)
    }

    func deleteConversation(id: String) async throws {
        try await requestNoContent("DELETE", path: "conversations/\(id)")
    }

    func getOrCreateDirectConversation(agentID: String) async throws -> ConversationModel {
        try await request("POST", path: "conversations/direct", body: ["agent_id": agentID])
    }

    func branchConversation(conversationID: String, messageID: String, targetAgentID: String? = nil) async throws -> ConversationModel {
        try await request(
            "POST",
            path: "conversations/\(conversationID)/branch",
            body: BranchConversationRequest(messageID: messageID, targetAgentID: targetAgentID)
        )
    }

    func listMessagesPage(
        conversationID: String,
        limit: Int = 50,
        latest: Bool = false,
        beforeID: String? = nil,
        afterID: String? = nil,
        aroundMessageID: String? = nil
    ) async throws -> MessageListResponse {
        var queryItems = [URLQueryItem(name: "limit", value: String(limit))]
        if let aroundMessageID, !aroundMessageID.isEmpty {
            queryItems.append(URLQueryItem(name: "around_message_id", value: aroundMessageID))
        } else if let beforeID, !beforeID.isEmpty {
            queryItems.append(URLQueryItem(name: "before_id", value: beforeID))
        } else if let afterID, !afterID.isEmpty {
            queryItems.append(URLQueryItem(name: "after_id", value: afterID))
        } else if latest {
            queryItems.append(URLQueryItem(name: "latest", value: "true"))
        }
        return try await request(
            "GET",
            path: "conversations/\(conversationID)/messages",
            queryItems: queryItems,
            body: Optional<String>.none
        )
    }

    func listMessages(conversationID: String, limit: Int = 200, aroundMessageID: String? = nil) async throws -> [MessageModel] {
        let resp = try await listMessagesPage(
            conversationID: conversationID,
            limit: limit,
            latest: aroundMessageID == nil,
            aroundMessageID: aroundMessageID
        )
        return resp.items
    }

    func searchMessages(query: String, conversationID: String? = nil, limit: Int = 50, offset: Int = 0) async throws -> MessageSearchResponse {
        var queryItems = [
            URLQueryItem(name: "q", value: query),
            URLQueryItem(name: "limit", value: String(limit)),
            URLQueryItem(name: "offset", value: String(offset)),
        ]
        if let conversationID, !conversationID.isEmpty {
            queryItems.append(URLQueryItem(name: "conversation_id", value: conversationID))
        }
        return try await request(
            "GET",
            path: "messages/search",
            queryItems: queryItems,
            body: Optional<String>.none
        )
    }

    func sendMessage(conversationID: String, text: String, attachmentIDs: [String], mentionAgentIDs: [String] = []) async throws -> SendMessageResult {
        try await request(
            "POST",
            path: "conversations/\(conversationID)/messages",
            body: SendMessageRequest(text: text, attachmentIDs: attachmentIDs, mentionAgentIDs: mentionAgentIDs)
        )
    }

    func cancelAll(conversationID: String) async throws {
        let _: [String: String] = try await request(
            "POST",
            path: "conversations/\(conversationID)/cancel-all",
            body: Optional<String>.none
        )
    }

    func clearConversationMessages(id: String) async throws -> ConversationModel {
        try await request(
            "DELETE",
            path: "conversations/\(id)/messages",
            body: Optional<String>.none
        )
    }

    func listTaskRuns(conversationID: String, limit: Int = 60) async throws -> [TaskRunModel] {
        let resp: TaskRunListResponse = try await request(
            "GET",
            path: "conversations/\(conversationID)/runs",
            queryItems: [URLQueryItem(name: "limit", value: String(limit))],
            body: Optional<String>.none
        )
        return resp.items
    }

    static let maxAttachmentSizeBytes: Int64 = 20 * 1024 * 1024

    func uploadAttachment(fileURL: URL) async throws -> AttachmentModel {
        let resolvedURL = (fileURL as NSURL).filePathURL?.standardizedFileURL ?? fileURL.standardizedFileURL
        let fileName = resolvedURL.lastPathComponent.isEmpty ? "attachment" : resolvedURL.lastPathComponent

        let values = try? resolvedURL.resourceValues(forKeys: [.isDirectoryKey, .fileSizeKey])
        if values?.isDirectory == true {
            throw NSError(
                domain: "ThinkTankAPI",
                code: 400,
                userInfo: [NSLocalizedDescriptionKey: "暂不支持直接拖拽文件夹「\(fileName)」，请拖拽具体文件"]
            )
        }
        if let fileSize = values?.fileSize, Int64(fileSize) > Self.maxAttachmentSizeBytes {
            throw NSError(
                domain: "ThinkTankAPI",
                code: 413,
                userInfo: [NSLocalizedDescriptionKey: "「\(fileName)」超过 20MB 上限"]
            )
        }

        let fileData = try Data(contentsOf: resolvedURL)
        let mimeType = Self.inferMIMEType(for: resolvedURL)
        return try await uploadAttachment(data: fileData, fileName: fileName, mimeType: mimeType)
    }

    func uploadAttachment(data fileData: Data, fileName: String, mimeType: String) async throws -> AttachmentModel {
        let cleanName = Self.sanitizeMultipartFileName(fileName)
        if Int64(fileData.count) > Self.maxAttachmentSizeBytes {
            throw NSError(
                domain: "ThinkTankAPI",
                code: 413,
                userInfo: [NSLocalizedDescriptionKey: "「\(cleanName)」超过 20MB 上限"]
            )
        }

        let boundary = "Boundary-\(UUID().uuidString)"
        var body = Data()
        body.append("--\(boundary)\r\n".data(using: .utf8)!)
        body.append("Content-Disposition: form-data; name=\"file\"; filename=\"\(cleanName)\"\r\n".data(using: .utf8)!)
        body.append("Content-Type: \(mimeType)\r\n\r\n".data(using: .utf8)!)
        body.append(fileData)
        body.append("\r\n--\(boundary)--\r\n".data(using: .utf8)!)

        var req = makeRequest(url: baseURL.appendingPathComponent("attachments"), method: "POST")
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        req.httpBody = body

        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        return try JSONDecoder().decode(AttachmentModel.self, from: data)
    }

    static func inferMIMEType(for fileURL: URL) -> String {
        let ext = fileURL.pathExtension.lowercased()
        let explicitMap: [String: String] = [
            // Images
            "png": "image/png",
            "jpg": "image/jpeg",
            "jpeg": "image/jpeg",
            "gif": "image/gif",
            "webp": "image/webp",
            "heic": "image/heic",
            "heif": "image/heif",
            "bmp": "image/bmp",
            "svg": "image/svg+xml",
            "tiff": "image/tiff",
            "tif": "image/tiff",
            // Documents & structured text
            "pdf": "application/pdf",
            "json": "application/json",
            "md": "text/markdown",
            "markdown": "text/markdown",
            "txt": "text/plain",
            "log": "text/plain",
            "env": "text/plain",
            "ini": "text/plain",
            "cfg": "text/plain",
            "conf": "text/plain",
            "toml": "text/plain",
            "csv": "text/csv",
            "tsv": "text/tab-separated-values",
            "html": "text/html",
            "htm": "text/html",
            "css": "text/css",
            "xml": "text/xml",
            "yaml": "text/yaml",
            "yml": "text/yaml",
            // Source code (normalized to text/plain for consistent A2A & LLM compatibility)
            "go": "text/plain",
            "swift": "text/plain",
            "py": "text/plain",
            "js": "text/plain",
            "mjs": "text/plain",
            "cjs": "text/plain",
            "jsx": "text/plain",
            "ts": "text/plain",
            "tsx": "text/plain",
            "java": "text/plain",
            "kt": "text/plain",
            "kts": "text/plain",
            "rs": "text/plain",
            "c": "text/plain",
            "h": "text/plain",
            "cpp": "text/plain",
            "cc": "text/plain",
            "hpp": "text/plain",
            "cs": "text/plain",
            "rb": "text/plain",
            "php": "text/plain",
            "sh": "text/plain",
            "bash": "text/plain",
            "zsh": "text/plain",
            "sql": "text/plain",
            "vue": "text/plain",
            "svelte": "text/plain",
            "proto": "text/plain",
            "gradle": "text/plain",
            "r": "text/plain",
            "m": "text/plain",
            "mm": "text/plain",
            "lua": "text/plain",
            "pl": "text/plain",
            "scala": "text/plain",
            "dart": "text/plain",
            "zig": "text/plain",
            // Audio
            "mp3": "audio/mpeg",
            "wav": "audio/wav",
            "m4a": "audio/mp4",
            "ogg": "audio/ogg",
            "flac": "audio/flac",
            "aac": "audio/aac"
        ]
        if let mapped = explicitMap[ext] {
            return mapped
        }

        let lowerName = fileURL.lastPathComponent.lowercased()
        if ["dockerfile", "makefile", "procfile", "gemfile", "podfile", "readme", "license"].contains(lowerName) {
            return "text/plain"
        }

        if let utType = UTType(filenameExtension: ext) {
            if let preferred = utType.preferredMIMEType {
                let lower = preferred.lowercased()
                if lower.hasPrefix("image/") || lower.hasPrefix("text/") || lower.hasPrefix("audio/") ||
                    lower == "application/pdf" || lower == "application/json" || lower == "application/markdown" {
                    return preferred
                }
            }
            if utType.conforms(to: .sourceCode) || utType.conforms(to: .text) {
                return "text/plain"
            }
            if let preferred = utType.preferredMIMEType {
                return preferred
            }
        }
        return "application/octet-stream"
    }

    static func sanitizeMultipartFileName(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "\r", with: "")
            .replacingOccurrences(of: "\n", with: "")
            .replacingOccurrences(of: "\"", with: "_")
            .replacingOccurrences(of: "/", with: "_")
        return trimmed.isEmpty ? "attachment" : trimmed
    }

    func listMemories(scope: String? = nil, agentID: String? = nil, query: String = "") async throws -> [MemoryModel] {
        var comps = URLComponents(url: baseURL.appendingPathComponent("memories"), resolvingAgainstBaseURL: false)!
        var items: [URLQueryItem] = []
        if let scope, !scope.isEmpty { items.append(URLQueryItem(name: "scope", value: scope)) }
        if let agentID, !agentID.isEmpty { items.append(URLQueryItem(name: "agent_id", value: agentID)) }
        if !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }
        if !items.isEmpty { comps.queryItems = items }

        let req = makeRequest(url: comps.url!)
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        return try JSONDecoder().decode(MemoryListResponse.self, from: data).items
    }

    func createMemory(scope: String, agentID: String?, category: String, content: String, importance: Double) async throws -> MemoryModel {
        try await request(
            "POST",
            path: "memories",
            body: CreateMemoryRequest(scope: scope, agentID: agentID, category: category, content: content, importance: importance)
        )
    }

    func updateMemory(id: String, content: String, category: String, importance: Double) async throws -> MemoryModel {
        try await request(
            "PUT",
            path: "memories/\(id)",
            body: UpdateMemoryRequest(content: content, category: category, importance: importance)
        )
    }

    func deleteMemory(id: String) async throws {
        try await requestNoContent("DELETE", path: "memories/\(id)")
    }

    func getSettings() async throws -> AppSettingsResponse {
        try await request("GET", path: "settings", body: Optional<String>.none)
    }

    func updateSettings(provider: String, baseURL: String, model: String, apiKey: String, contextMaxTokens: Int? = nil) async throws {
        var payload: [String: String] = [
            "llm_provider": provider,
            "llm_base_url": baseURL,
            "llm_model": model,
            "llm_api_key": apiKey
        ]
        if let contextMaxTokens {
            payload["context_max_tokens"] = String(contextMaxTokens)
        }
        let _: [String: String] = try await request("PUT", path: "settings", body: payload)
    }

    func updateContextPolicy(maxContextTokens: Int? = nil, summaryThreshold: Int, charThreshold: Int, keepRecentWindow: Int, agentWaitTimeoutSec: Int? = nil) async throws {
        var payload: [String: String] = [
            "context_summary_threshold": String(summaryThreshold),
            "context_char_threshold": String(charThreshold),
            "context_keep_recent_window": String(keepRecentWindow)
        ]
        if let maxContextTokens {
            payload["context_max_tokens"] = String(maxContextTokens)
        }
        if let agentWaitTimeoutSec {
            payload["agent_wait_timeout_sec"] = String(agentWaitTimeoutSec)
        }
        let _: [String: String] = try await request("PUT", path: "settings", body: payload)
    }

    func compactConversation(id: String) async throws -> CompactConversationResponse {
        try await request("POST", path: "conversations/\(id)/compact", body: Optional<String>.none)
    }

    func clearConversationSummary(id: String) async throws -> ConversationModel {
        try await request("DELETE", path: "conversations/\(id)/summary", body: Optional<String>.none)
    }

    // MARK: - Storage GC Policy & Manual Cleanup

    func getStorageGCStatus() async throws -> StorageGCStatusModel {
        try await request("GET", path: "storage/gc/status", body: Optional<String>.none)
    }

    func updateStorageGCPolicy(_ policy: StorageGCPolicyModel) async throws -> StorageGCPolicyModel {
        try await request("PUT", path: "storage/gc/policy", body: policy)
    }

    func runStorageGC(_ payload: StorageGCRunRequestModel) async throws -> StorageGCRunResponseModel {
        try await request("POST", path: "storage/gc/run", body: payload)
    }

    // MARK: - Scheduled Agents (定时 Agent)

    func listScheduledAgentTasks() async throws -> ScheduledAgentListResponseModel {
        try await request("GET", path: "scheduled-agents", body: Optional<String>.none)
    }

    func ensureSandboxCleanerScheduledAgent() async throws -> EnsureSandboxCleanerResponseModel {
        try await request("POST", path: "scheduled-agents/ensure-sandbox-cleaner", body: Optional<String>.none)
    }

    func createScheduledAgentTask(_ payload: CreateScheduledAgentTaskRequestModel) async throws -> ScheduledAgentTaskModel {
        try await request("POST", path: "scheduled-agents", body: payload)
    }

    func updateScheduledAgentTask(id: String, _ payload: UpdateScheduledAgentTaskRequestModel) async throws -> ScheduledAgentTaskModel {
        try await request("PUT", path: "scheduled-agents/\(id)", body: payload)
    }

    func deleteScheduledAgentTask(id: String) async throws {
        try await requestNoContent("DELETE", path: "scheduled-agents/\(id)")
    }

    func runScheduledAgentTaskNow(id: String) async throws -> ScheduledAgentRunResponseModel {
        try await request("POST", path: "scheduled-agents/\(id)/run", body: Optional<String>.none)
    }

    func listScheduledAgentRuns(taskID: String? = nil, limit: Int = 40) async throws -> [ScheduledAgentRunModel] {
        var queryItems = [URLQueryItem(name: "limit", value: String(limit))]
        if let taskID, !taskID.isEmpty {
            queryItems.append(URLQueryItem(name: "task_id", value: taskID))
        }
        let resp: ScheduledAgentRunListResponseModel = try await request(
            "GET",
            path: "scheduled-agents/runs",
            queryItems: queryItems,
            body: Optional<String>.none
        )
        return resp.items
    }

    // MARK: - Global Skills

    func listGlobalSkills() async throws -> GlobalSkillsListResponse {
        try await request("GET", path: "skills", body: Optional<String>.none)
    }

    func refreshGlobalSkills() async throws -> GlobalSkillsListResponse {
        try await request("POST", path: "skills/refresh", body: Optional<String>.none)
    }

    func getGlobalSkillDetail(id: String) async throws -> GlobalSkillDetailModel {
        let encoded = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        return try await request("GET", path: "skills/\(encoded)", body: Optional<String>.none)
    }

    func updateGlobalSkillsDir(_ skillsDir: String) async throws -> GlobalSkillsListResponse {
        try await request("PUT", path: "skills/config", body: UpdateGlobalSkillsConfigRequest(skillsDir: skillsDir))
    }

    func syncGlobalSkills(sourceDir: String = "", overwrite: Bool = false, exclude: [String] = ["design-taste-frontend"]) async throws -> GlobalSkillsSyncResponse {
        try await request(
            "POST",
            path: "skills/sync",
            body: SyncGlobalSkillsRequest(sourceDir: sourceDir, overwrite: overwrite, exclude: exclude)
        )
    }

    // MARK: - Token Usage Analytics

    func fetchTokenUsageOverview(days: Int = 30) async throws -> TokenUsageOverviewModel {
        try await request(
            "GET",
            path: "usage/overview",
            queryItems: [URLQueryItem(name: "days", value: String(days))],
            body: Optional<String>.none
        )
    }

    func fetchConversationTokenUsage(conversationID: String) async throws -> ConversationTokenStatsModel {
        try await request("GET", path: "usage/conversations/\(conversationID)", body: Optional<String>.none)
    }

    func listTokenUsageRecords(conversationID: String? = nil, limit: Int = 60) async throws -> [TokenUsageRecordModel] {
        var queryItems = [URLQueryItem(name: "limit", value: String(limit))]
        if let conversationID, !conversationID.isEmpty {
            queryItems.append(URLQueryItem(name: "conversation_id", value: conversationID))
        }
        let resp: TokenUsageRecordListResponse = try await request(
            "GET",
            path: "usage/records",
            queryItems: queryItems,
            body: Optional<String>.none
        )
        return resp.items
    }

    // MARK: - Remote Agent Catalog

    func listCatalogSources() async throws -> [CatalogSourceModel] {
        let resp: CatalogSourceListResponse = try await request(
            "GET",
            path: "catalog/sources",
            body: Optional<String>.none
        )
        return resp.items
    }

    func createCatalogSource(
        name: String,
        sourceType: String = "remote_url",
        url: String = "",
        authHeader: String = "",
        trustLevel: String = "community",
        syncIntervalMinutes: Int = 60,
        syncNow: Bool = true
    ) async throws -> CatalogSourceModel {
        try await request(
            "POST",
            path: "catalog/sources",
            body: CreateCatalogSourceRequest(
                name: name,
                sourceType: sourceType,
                url: url,
                authHeader: authHeader,
                trustLevel: trustLevel,
                syncIntervalMinutes: syncIntervalMinutes,
                syncNow: syncNow
            )
        )
    }

    func deleteCatalogSource(id: String) async throws {
        try await requestNoContent("DELETE", path: "catalog/sources/\(id)")
    }

    func syncCatalogSource(id: String) async throws -> CatalogSyncResultModel {
        try await request("POST", path: "catalog/sources/\(id)/sync", body: Optional<String>.none)
    }

    func listCatalogEntries(
        q: String = "",
        category: String = "",
        tag: String = "",
        trustLevel: String = "",
        health: String = "",
        sourceID: String = "",
        limit: Int = 100
    ) async throws -> [CatalogEntryModel] {
        var queryItems: [URLQueryItem] = [URLQueryItem(name: "limit", value: String(limit))]
        if !q.isEmpty { queryItems.append(URLQueryItem(name: "q", value: q)) }
        if !category.isEmpty { queryItems.append(URLQueryItem(name: "category", value: category)) }
        if !tag.isEmpty { queryItems.append(URLQueryItem(name: "tag", value: tag)) }
        if !trustLevel.isEmpty { queryItems.append(URLQueryItem(name: "trust_level", value: trustLevel)) }
        if !health.isEmpty { queryItems.append(URLQueryItem(name: "health", value: health)) }
        if !sourceID.isEmpty { queryItems.append(URLQueryItem(name: "source_id", value: sourceID)) }
        let resp: CatalogEntryListResponse = try await request(
            "GET",
            path: "catalog/entries",
            queryItems: queryItems,
            body: Optional<String>.none
        )
        return resp.items
    }

    func probeCatalogEntry(entryID: String, authHeader: String = "") async throws -> CatalogProbeResult {
        try await request(
            "POST",
            path: "catalog/entries/\(entryID)/probe",
            body: ProbeCatalogEntryRequest(authHeader: authHeader)
        )
    }

    func installCatalogEntry(
        entryID: String,
        authHeader: String = "",
        customName: String = "",
        duplicatePolicy: String = "reuse",
        addToConversationID: String = ""
    ) async throws -> CatalogInstallResponse {
        try await request(
            "POST",
            path: "catalog/entries/\(entryID)/install",
            body: InstallCatalogEntryRequest(
                authHeader: authHeader,
                customName: customName,
                duplicatePolicy: duplicatePolicy,
                addToConversationID: addToConversationID
            )
        )
    }

    func quickConnectCatalog(
        endpointURL: String,
        authHeader: String = "",
        customName: String = "",
        duplicatePolicy: String = "reuse",
        addToConversationID: String = ""
    ) async throws -> CatalogInstallResponse {
        try await request(
            "POST",
            path: "catalog/quick-connect",
            body: QuickConnectCatalogRequest(
                endpointURL: endpointURL,
                authHeader: authHeader,
                customName: customName,
                duplicatePolicy: duplicatePolicy,
                addToConversationID: addToConversationID
            )
        )
    }

    func publishAgentToCatalog(
        agentID: String,
        sourceID: String = "",
        slug: String = "",
        category: String = "",
        tags: [String] = [],
        vendor: String = "",
        trustLevel: String = "verified"
    ) async throws -> CatalogPublishResponse {
        try await request(
            "POST",
            path: "agents/\(agentID)/publish-catalog",
            body: PublishCatalogAgentRequest(
                sourceID: sourceID,
                slug: slug,
                category: category,
                tags: tags,
                vendor: vendor,
                trustLevel: trustLevel
            )
        )
    }

    // MARK: - Conclusion Cards & Process Replay

    /// Generates a structured conclusion card. When `runAsync` is true the backend returns HTTP 202
    /// with a `generating` card and pushes `conclusion_card.ready` / `.failed` over WebSocket.
    func generateConclusionCard(
        conversationID: String,
        scope: String = "latest_round",
        fromMsgID: String? = nil,
        toMsgID: String? = nil,
        runAsync: Bool = false
    ) async throws -> ConclusionCardModel {
        try await request(
            "POST",
            path: "conversations/\(conversationID)/conclusion-cards",
            body: GenerateConclusionCardRequest(
                scope: scope,
                fromMsgID: fromMsgID,
                toMsgID: toMsgID,
                runAsync: runAsync
            )
        )
    }

    func listConclusionCards(conversationID: String, limit: Int = 50) async throws -> [ConclusionCardModel] {
        let resp: ConclusionCardListResponse = try await request(
            "GET",
            path: "conversations/\(conversationID)/conclusion-cards",
            queryItems: [URLQueryItem(name: "limit", value: String(limit))],
            body: Optional<String>.none
        )
        return resp.items
    }

    func getConclusionCard(cardID: String) async throws -> ConclusionCardModel {
        try await request("GET", path: "conclusion-cards/\(cardID)", body: Optional<String>.none)
    }

    func updateConclusionCard(
        cardID: String,
        title: String? = nil,
        executiveSummary: String? = nil,
        actionItems: [ActionItemModel]? = nil,
        hypotheses: [HypothesisItemModel]? = nil
    ) async throws -> ConclusionCardModel {
        try await request(
            "PATCH",
            path: "conclusion-cards/\(cardID)",
            body: UpdateConclusionCardRequest(
                title: title,
                executiveSummary: executiveSummary,
                actionItems: actionItems,
                hypotheses: hypotheses
            )
        )
    }

    func deleteConclusionCard(cardID: String) async throws {
        try await requestNoContent("DELETE", path: "conclusion-cards/\(cardID)")
    }

    /// Downloads the exported card as raw bytes (markdown / json / html) together with the server filename.
    func exportConclusionCard(cardID: String, format: String) async throws -> ConclusionCardExportFile {
        let url = makeURL(
            path: "conclusion-cards/\(cardID)/export",
            queryItems: [URLQueryItem(name: "format", value: format)]
        )
        let req = makeRequest(url: url, method: "GET")
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        let http = response as? HTTPURLResponse
        let contentType = http?.value(forHTTPHeaderField: "Content-Type") ?? ""
        let filename = Self.parseAttachmentFilename(http?.value(forHTTPHeaderField: "Content-Disposition"))
            ?? "conclusion-card-\(cardID).\(Self.exportFileExtension(for: format))"
        return ConclusionCardExportFile(data: data, filename: filename, contentType: contentType)
    }

    func promoteConclusionCardMemories(
        cardID: String,
        conclusionIDs: [String]? = nil,
        actionItemIDs: [String]? = nil,
        hypothesisIDs: [String]? = nil,
        includeExecutiveSummary: Bool? = nil
    ) async throws -> [MemoryModel] {
        let resp: PromoteMemoriesResponse = try await request(
            "POST",
            path: "conclusion-cards/\(cardID)/promote-memories",
            body: PromoteConclusionMemoriesRequest(
                conclusionIDs: conclusionIDs,
                actionItemIDs: actionItemIDs,
                hypothesisIDs: hypothesisIDs,
                includeExecutiveSummary: includeExecutiveSummary
            )
        )
        return resp.items
    }

    func fetchConversationReplay(
        conversationID: String,
        cardID: String? = nil,
        fromMsgID: String? = nil,
        toMsgID: String? = nil
    ) async throws -> ReplayTimelineModel {
        var queryItems: [URLQueryItem] = []
        if let cardID, !cardID.isEmpty {
            queryItems.append(URLQueryItem(name: "card_id", value: cardID))
        }
        if let fromMsgID, !fromMsgID.isEmpty {
            queryItems.append(URLQueryItem(name: "from_msg_id", value: fromMsgID))
        }
        if let toMsgID, !toMsgID.isEmpty {
            queryItems.append(URLQueryItem(name: "to_msg_id", value: toMsgID))
        }
        return try await request(
            "GET",
            path: "conversations/\(conversationID)/replay",
            queryItems: queryItems,
            body: Optional<String>.none
        )
    }

    private static func exportFileExtension(for format: String) -> String {
        switch format.lowercased() {
        case "markdown", "md": return "md"
        case "html": return "html"
        default: return "json"
        }
    }

    /// Parses RFC 5987 (`filename*=UTF-8''...`) and quoted `filename="..."` from Content-Disposition.
    private static func parseAttachmentFilename(_ header: String?) -> String? {
        guard let header, !header.isEmpty else { return nil }
        if let starRange = header.range(of: "filename*=UTF-8''", options: .caseInsensitive) {
            let rest = header[starRange.upperBound...]
            let token = rest.prefix { $0 != ";" && !$0.isWhitespace }
            if !token.isEmpty, let decoded = String(token).removingPercentEncoding, !decoded.isEmpty {
                return decoded
            }
        }
        if let range = header.range(of: "filename=", options: .caseInsensitive) {
            let rest = header[range.upperBound...].trimmingCharacters(in: .whitespaces)
            if rest.hasPrefix("\"") {
                let inner = rest.dropFirst()
                let name = inner.prefix { $0 != "\"" }
                return name.isEmpty ? nil : String(name)
            }
            let token = rest.prefix { $0 != ";" && !$0.isWhitespace }
            return token.isEmpty ? nil : String(token)
        }
        return nil
    }

    private func requestNoContent(_ method: String, path: String) async throws {
        let req = makeRequest(url: baseURL.appendingPathComponent(path), method: method)
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
    }

    private func makeURL(path: String, queryItems: [URLQueryItem] = []) -> URL {
        let base = baseURL.appendingPathComponent(path)
        guard !queryItems.isEmpty,
              var comps = URLComponents(url: base, resolvingAgainstBaseURL: false) else {
            return base
        }
        comps.queryItems = queryItems
        return comps.url ?? base
    }

    private func request<Body: Encodable, Output: Decodable>(
        _ method: String,
        path: String,
        queryItems: [URLQueryItem] = [],
        body: Body?
    ) async throws -> Output {
        let url = makeURL(path: path, queryItems: queryItems)
        var req = makeRequest(url: url, method: method)
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONEncoder().encode(body)
        }
        let (data, response) = try await URLSession.shared.data(for: req)
        try validateHTTP(response: response, data: data)
        return try JSONDecoder().decode(Output.self, from: data)
    }

    private func validateHTTP(response: URLResponse, data: Data) throws {
        guard let http = response as? HTTPURLResponse else {
            throw URLError(.badServerResponse)
        }
        if !(200..<300).contains(http.statusCode) {
            if let errObj = try? JSONDecoder().decode([String: String].self, from: data),
               let msg = errObj["error"] {
                throw NSError(domain: "ThinkTankAPI", code: http.statusCode, userInfo: [NSLocalizedDescriptionKey: msg])
            }
            throw URLError(.badServerResponse)
        }
    }
}
