import Foundation

// MARK: - Remote Agent Catalog Models (shared with backend JSON contract)
//
// These models mirror the backend JSON contract of `/api/v1/catalog/*` (Manifest v1).
// They live in ThinkTankLinkCore so decoding and filter logic can be unit tested
// without launching the SwiftUI app target.

/// A catalog-level description of an A2A AgentSkill.
public struct CatalogSkillModel: Codable, Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let description: String?
    public let tags: [String]
    public let examples: [String]

    public init(
        id: String,
        name: String = "",
        description: String? = nil,
        tags: [String] = [],
        examples: [String] = []
    ) {
        self.id = id
        self.name = name
        self.description = description
        self.tags = tags
        self.examples = examples
    }

    enum CodingKeys: String, CodingKey {
        case id, name, description, tags, examples
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        description = c.catalogNonEmptyString(forKey: .description)
        tags = (try? c.decodeIfPresent([String].self, forKey: .tags)) ?? []
        examples = (try? c.decodeIfPresent([String].self, forKey: .examples)) ?? []
    }

    /// Trimmed display name that falls back to the skill id.
    public var displayName: String {
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !n.isEmpty { return n }
        let i = id.trimmingCharacters(in: .whitespacesAndNewlines)
        return i.isEmpty ? "未命名技能" : i
    }
}

/// A catalog subscription source: built-in curated feed, remote registry URL or local JSON file.
public struct CatalogSourceModel: Codable, Identifiable, Equatable, Sendable {
    public let id: String
    public let workspaceID: String
    public let name: String
    public let sourceType: String
    public let url: String
    public let trustLevel: String
    public let enabled: Bool
    public let syncIntervalMinutes: Int
    public let lastSyncedAt: String?
    public let lastError: String?
    public let createdBy: String?
    public let createdAt: String?
    public let updatedAt: String?
    public let hasAuthHeader: Bool
    public let entryCount: Int

    enum CodingKeys: String, CodingKey {
        case id, name, url, enabled
        case workspaceID = "workspace_id"
        case sourceType = "source_type"
        case trustLevel = "trust_level"
        case syncIntervalMinutes = "sync_interval_minutes"
        case lastSyncedAt = "last_synced_at"
        case lastError = "last_error"
        case createdBy = "created_by"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case hasAuthHeader = "has_auth_header"
        case entryCount = "entry_count"
    }

    public init(
        id: String,
        workspaceID: String = "ws_personal",
        name: String,
        sourceType: String = "remote_url",
        url: String = "",
        trustLevel: String = "community",
        enabled: Bool = true,
        syncIntervalMinutes: Int = 60,
        lastSyncedAt: String? = nil,
        lastError: String? = nil,
        createdBy: String? = nil,
        createdAt: String? = nil,
        updatedAt: String? = nil,
        hasAuthHeader: Bool = false,
        entryCount: Int = 0
    ) {
        self.id = id
        self.workspaceID = workspaceID
        self.name = name
        self.sourceType = sourceType
        self.url = url
        self.trustLevel = trustLevel
        self.enabled = enabled
        self.syncIntervalMinutes = syncIntervalMinutes
        self.lastSyncedAt = lastSyncedAt
        self.lastError = lastError
        self.createdBy = createdBy
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.hasAuthHeader = hasAuthHeader
        self.entryCount = entryCount
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        workspaceID = try c.decodeIfPresent(String.self, forKey: .workspaceID) ?? "ws_personal"
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        sourceType = try c.decodeIfPresent(String.self, forKey: .sourceType) ?? "remote_url"
        url = try c.decodeIfPresent(String.self, forKey: .url) ?? ""
        trustLevel = try c.decodeIfPresent(String.self, forKey: .trustLevel) ?? "community"
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        syncIntervalMinutes = try c.decodeIfPresent(Int.self, forKey: .syncIntervalMinutes) ?? 60
        lastSyncedAt = c.catalogNonEmptyString(forKey: .lastSyncedAt)
        lastError = c.catalogNonEmptyString(forKey: .lastError)
        createdBy = c.catalogNonEmptyString(forKey: .createdBy)
        createdAt = c.catalogNonEmptyString(forKey: .createdAt)
        updatedAt = c.catalogNonEmptyString(forKey: .updatedAt)
        hasAuthHeader = try c.decodeIfPresent(Bool.self, forKey: .hasAuthHeader) ?? false
        entryCount = try c.decodeIfPresent(Int.self, forKey: .entryCount) ?? 0
    }

    public var isBuiltin: Bool {
        sourceType == "builtin" || id == "catsrc_builtin"
    }

    public var sourceTypeLabel: String {
        switch sourceType {
        case "builtin": return "内置官方源"
        case "remote_url": return "远程 Registry"
        case "local_file": return "本地清单文件"
        default: return sourceType.isEmpty ? "目录源" : sourceType
        }
    }

    public var trustLabel: String { CatalogLabels.trustLabel(trustLevel) }

    /// True when the source has a recorded sync error.
    public var hasSyncError: Bool {
        guard let lastError else { return false }
        return !lastError.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

/// One installable remote A2A agent in the catalog.
public struct CatalogEntryModel: Codable, Identifiable, Equatable, Sendable {
    public let id: String
    public let workspaceID: String
    public let sourceID: String
    public let slug: String
    public let name: String
    public let vendor: String
    public let category: String
    public let tags: [String]
    public let avatar: String
    public let summary: String
    public let endpointURL: String
    public let cardURL: String
    public let authScheme: String
    public let authHint: String
    public let capabilities: [String]
    public let skills: [CatalogSkillModel]
    public let protocolVersion: String
    public let trustLevel: String
    public let healthStatus: String
    public let latencyMS: Int64
    public let lastCheckedAt: String?
    public let createdAt: String?
    public let updatedAt: String?
    public let installedAgentID: String?

    enum CodingKeys: String, CodingKey {
        case id, slug, name, vendor, category, tags, avatar, summary, skills, capabilities
        case workspaceID = "workspace_id"
        case sourceID = "source_id"
        case endpointURL = "endpoint_url"
        case cardURL = "card_url"
        case authScheme = "auth_scheme"
        case authHint = "auth_hint"
        case protocolVersion = "protocol_version"
        case trustLevel = "trust_level"
        case healthStatus = "health_status"
        case latencyMS = "latency_ms"
        case lastCheckedAt = "last_checked_at"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case installedAgentID = "installed_agent_id"
    }

    public init(
        id: String,
        workspaceID: String = "ws_personal",
        sourceID: String = "",
        slug: String = "",
        name: String,
        vendor: String = "",
        category: String = "",
        tags: [String] = [],
        avatar: String = "",
        summary: String = "",
        endpointURL: String = "",
        cardURL: String = "",
        authScheme: String = "none",
        authHint: String = "",
        capabilities: [String] = [],
        skills: [CatalogSkillModel] = [],
        protocolVersion: String = "",
        trustLevel: String = "community",
        healthStatus: String = "unknown",
        latencyMS: Int64 = 0,
        lastCheckedAt: String? = nil,
        createdAt: String? = nil,
        updatedAt: String? = nil,
        installedAgentID: String? = nil
    ) {
        self.id = id
        self.workspaceID = workspaceID
        self.sourceID = sourceID
        self.slug = slug
        self.name = name
        self.vendor = vendor
        self.category = category
        self.tags = tags
        self.avatar = avatar
        self.summary = summary
        self.endpointURL = endpointURL
        self.cardURL = cardURL
        self.authScheme = authScheme
        self.authHint = authHint
        self.capabilities = capabilities
        self.skills = skills
        self.protocolVersion = protocolVersion
        self.trustLevel = trustLevel
        self.healthStatus = healthStatus
        self.latencyMS = latencyMS
        self.lastCheckedAt = lastCheckedAt
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.installedAgentID = installedAgentID
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        workspaceID = try c.decodeIfPresent(String.self, forKey: .workspaceID) ?? "ws_personal"
        sourceID = try c.decodeIfPresent(String.self, forKey: .sourceID) ?? ""
        slug = try c.decodeIfPresent(String.self, forKey: .slug) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        vendor = try c.decodeIfPresent(String.self, forKey: .vendor) ?? ""
        category = try c.decodeIfPresent(String.self, forKey: .category) ?? ""
        tags = (try? c.decodeIfPresent([String].self, forKey: .tags)) ?? []
        avatar = try c.decodeIfPresent(String.self, forKey: .avatar) ?? ""
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        endpointURL = try c.decodeIfPresent(String.self, forKey: .endpointURL) ?? ""
        cardURL = try c.decodeIfPresent(String.self, forKey: .cardURL) ?? ""
        authScheme = try c.decodeIfPresent(String.self, forKey: .authScheme) ?? "none"
        authHint = try c.decodeIfPresent(String.self, forKey: .authHint) ?? ""
        capabilities = (try? c.decodeIfPresent([String].self, forKey: .capabilities)) ?? []
        skills = (try? c.decodeIfPresent([CatalogSkillModel].self, forKey: .skills)) ?? []
        protocolVersion = try c.decodeIfPresent(String.self, forKey: .protocolVersion) ?? ""
        trustLevel = try c.decodeIfPresent(String.self, forKey: .trustLevel) ?? "unverified"
        healthStatus = try c.decodeIfPresent(String.self, forKey: .healthStatus) ?? "unknown"
        latencyMS = try c.decodeIfPresent(Int64.self, forKey: .latencyMS) ?? 0
        lastCheckedAt = c.catalogNonEmptyString(forKey: .lastCheckedAt)
        createdAt = c.catalogNonEmptyString(forKey: .createdAt)
        updatedAt = c.catalogNonEmptyString(forKey: .updatedAt)
        installedAgentID = c.catalogNonEmptyString(forKey: .installedAgentID)
    }

    public var isInstalled: Bool {
        guard let installedAgentID else { return false }
        return !installedAgentID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Auth scheme normalized to a non-empty token, defaulting to `none`.
    public var normalizedAuthScheme: String {
        let s = authScheme.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return s.isEmpty ? "none" : s
    }

    public var requiresAuth: Bool {
        normalizedAuthScheme != "none"
    }

    public var authLabel: String { CatalogLabels.authLabel(normalizedAuthScheme) }
    public var trustLabel: String { CatalogLabels.trustLabel(trustLevel) }
    public var healthLabel: String { CatalogLabels.healthLabel(healthStatus) }

    public var displayCategory: String { CatalogLabels.categoryLabel(category) }

    public var latencyText: String { CatalogLabels.latencyText(latencyMS) }

    public var displayVendor: String {
        let v = vendor.trimmingCharacters(in: .whitespacesAndNewlines)
        return v.isEmpty ? "未知发布方" : v
    }

    /// Lowercased haystack used by client-side filtering.
    public var searchableText: String {
        var parts: [String] = [name, vendor, slug, summary, category, protocolVersion, endpointURL]
        parts.append(contentsOf: tags)
        parts.append(contentsOf: capabilities)
        for skill in skills {
            parts.append(skill.id)
            parts.append(skill.name)
            if let d = skill.description { parts.append(d) }
        }
        return parts.joined(separator: " ").lowercased()
    }

    /// Returns a copy updated with the latest probe outcome (used to refresh cards in place).
    public func applyingProbe(_ result: CatalogProbeResult) -> CatalogEntryModel {
        CatalogEntryModel(
            id: id, workspaceID: workspaceID, sourceID: sourceID, slug: slug, name: name,
            vendor: vendor, category: category, tags: tags, avatar: avatar, summary: summary,
            endpointURL: endpointURL, cardURL: cardURL, authScheme: authScheme, authHint: authHint,
            capabilities: capabilities, skills: skills, protocolVersion: protocolVersion,
            trustLevel: trustLevel, healthStatus: result.healthStatus, latencyMS: result.latencyMS,
            lastCheckedAt: result.checkedAt ?? lastCheckedAt,
            createdAt: createdAt, updatedAt: updatedAt, installedAgentID: installedAgentID
        )
    }

    /// Returns a copy marked as installed into the local Agent list.
    public func applyingInstalled(agentID: String) -> CatalogEntryModel {
        CatalogEntryModel(
            id: id, workspaceID: workspaceID, sourceID: sourceID, slug: slug, name: name,
            vendor: vendor, category: category, tags: tags, avatar: avatar, summary: summary,
            endpointURL: endpointURL, cardURL: cardURL, authScheme: authScheme, authHint: authHint,
            capabilities: capabilities, skills: skills, protocolVersion: protocolVersion,
            trustLevel: trustLevel, healthStatus: healthStatus, latencyMS: latencyMS,
            lastCheckedAt: lastCheckedAt, createdAt: createdAt, updatedAt: updatedAt,
            installedAgentID: agentID
        )
    }
}

/// Outcome of probing an entry's remote AgentCard.
public struct CatalogProbeResult: Codable, Identifiable, Equatable, Sendable {
    public let entryID: String
    public let healthy: Bool
    public let healthStatus: String
    public let latencyMS: Int64
    public let protocolVersion: String?
    public let cardName: String?
    public let cardURL: String?
    public let streaming: Bool
    public let inputModes: [String]
    public let outputModes: [String]
    public let error: String?
    public let checkedAt: String?

    public var id: String { entryID }

    enum CodingKeys: String, CodingKey {
        case healthy, streaming, error
        case entryID = "entry_id"
        case healthStatus = "health_status"
        case latencyMS = "latency_ms"
        case protocolVersion = "protocol_version"
        case cardName = "card_name"
        case cardURL = "card_url"
        case inputModes = "input_modes"
        case outputModes = "output_modes"
        case checkedAt = "checked_at"
    }

    public init(
        entryID: String,
        healthy: Bool,
        healthStatus: String,
        latencyMS: Int64 = 0,
        protocolVersion: String? = nil,
        cardName: String? = nil,
        cardURL: String? = nil,
        streaming: Bool = false,
        inputModes: [String] = [],
        outputModes: [String] = [],
        error: String? = nil,
        checkedAt: String? = nil
    ) {
        self.entryID = entryID
        self.healthy = healthy
        self.healthStatus = healthStatus
        self.latencyMS = latencyMS
        self.protocolVersion = protocolVersion
        self.cardName = cardName
        self.cardURL = cardURL
        self.streaming = streaming
        self.inputModes = inputModes
        self.outputModes = outputModes
        self.error = error
        self.checkedAt = checkedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entryID = try c.decodeIfPresent(String.self, forKey: .entryID) ?? ""
        healthy = try c.decodeIfPresent(Bool.self, forKey: .healthy) ?? false
        healthStatus = try c.decodeIfPresent(String.self, forKey: .healthStatus) ?? (healthy ? "healthy" : "unreachable")
        latencyMS = try c.decodeIfPresent(Int64.self, forKey: .latencyMS) ?? 0
        protocolVersion = c.catalogNonEmptyString(forKey: .protocolVersion)
        cardName = c.catalogNonEmptyString(forKey: .cardName)
        cardURL = c.catalogNonEmptyString(forKey: .cardURL)
        streaming = try c.decodeIfPresent(Bool.self, forKey: .streaming) ?? false
        inputModes = (try? c.decodeIfPresent([String].self, forKey: .inputModes)) ?? []
        outputModes = (try? c.decodeIfPresent([String].self, forKey: .outputModes)) ?? []
        error = c.catalogNonEmptyString(forKey: .error)
        checkedAt = c.catalogNonEmptyString(forKey: .checkedAt)
    }

    public var statusLabel: String { CatalogLabels.healthLabel(healthStatus) }
    public var latencyText: String { CatalogLabels.latencyText(latencyMS) }

    /// One-line summary rendered in the install sheet's connection test row.
    public var summaryText: String {
        if healthy {
            var parts: [String] = ["连接正常", latencyText]
            if let version = protocolVersion, !version.isEmpty { parts.append("A2A \(version)") }
            parts.append(streaming ? "支持流式" : "非流式")
            return parts.joined(separator: " · ")
        }
        if let error, !error.isEmpty {
            return "连接失败：\(error)"
        }
        return "连接失败（\(statusLabel)）"
    }
}

/// Outcome of synchronizing a catalog source.
public struct CatalogSyncResultModel: Codable, Equatable, Sendable {
    public let sourceID: String
    public let synced: Int
    public let entryCount: Int
    public let syncedAt: String?

    enum CodingKeys: String, CodingKey {
        case synced
        case sourceID = "source_id"
        case entryCount = "entry_count"
        case syncedAt = "synced_at"
    }

    public init(sourceID: String, synced: Int, entryCount: Int, syncedAt: String? = nil) {
        self.sourceID = sourceID
        self.synced = synced
        self.entryCount = entryCount
        self.syncedAt = syncedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sourceID = try c.decodeIfPresent(String.self, forKey: .sourceID) ?? ""
        synced = try c.decodeIfPresent(Int.self, forKey: .synced) ?? 0
        entryCount = try c.decodeIfPresent(Int.self, forKey: .entryCount) ?? 0
        syncedAt = c.catalogNonEmptyString(forKey: .syncedAt)
    }
}

/// Minimal agent payload embedded in a catalog install response.
public struct CatalogInstalledAgent: Codable, Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let type: String
    public let avatar: String
    public let description: String
    public let endpointURL: String
    public let catalogEntryID: String?

    enum CodingKeys: String, CodingKey {
        case id, name, type, avatar, description
        case endpointURL = "endpoint_url"
        case catalogEntryID = "catalog_entry_id"
    }

    public init(
        id: String,
        name: String = "",
        type: String = "remote",
        avatar: String = "",
        description: String = "",
        endpointURL: String = "",
        catalogEntryID: String? = nil
    ) {
        self.id = id
        self.name = name
        self.type = type
        self.avatar = avatar
        self.description = description
        self.endpointURL = endpointURL
        self.catalogEntryID = catalogEntryID
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? "remote"
        avatar = try c.decodeIfPresent(String.self, forKey: .avatar) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        endpointURL = try c.decodeIfPresent(String.self, forKey: .endpointURL) ?? ""
        catalogEntryID = c.catalogNonEmptyString(forKey: .catalogEntryID)
    }
}

/// Returned by one-click install and quick connect.
public struct CatalogInstallResponse: Codable, Equatable, Sendable {
    public let agent: CatalogInstalledAgent?
    public let entry: CatalogEntryModel?
    public let reused: Bool
    public let installedAgentID: String
    public let addedToConversationID: String?

    enum CodingKeys: String, CodingKey {
        case agent, entry, reused
        case installedAgentID = "installed_agent_id"
        case addedToConversationID = "added_to_conversation_id"
    }

    public init(
        agent: CatalogInstalledAgent? = nil,
        entry: CatalogEntryModel? = nil,
        reused: Bool = false,
        installedAgentID: String,
        addedToConversationID: String? = nil
    ) {
        self.agent = agent
        self.entry = entry
        self.reused = reused
        self.installedAgentID = installedAgentID
        self.addedToConversationID = addedToConversationID
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agent = try? c.decodeIfPresent(CatalogInstalledAgent.self, forKey: .agent)
        entry = try? c.decodeIfPresent(CatalogEntryModel.self, forKey: .entry)
        reused = try c.decodeIfPresent(Bool.self, forKey: .reused) ?? false
        let explicitID = c.catalogNonEmptyString(forKey: .installedAgentID)
        installedAgentID = explicitID ?? (agent?.id ?? "")
        addedToConversationID = c.catalogNonEmptyString(forKey: .addedToConversationID)
    }

    /// Best-effort agent identifier for navigation after install.
    public var resolvedAgentID: String {
        if !installedAgentID.isEmpty { return installedAgentID }
        return agent?.id ?? ""
    }

    public var resolvedAgentName: String {
        if let name = agent?.name, !name.isEmpty { return name }
        if let name = entry?.name, !name.isEmpty { return name }
        return "Agent"
    }
}

/// Minimal Manifest v1 summary embedded in a publish response.
public struct CatalogManifestModel: Codable, Equatable, Sendable {
    public struct AgentSummary: Codable, Equatable, Sendable {
        public let slug: String
        public let name: String
        public let endpointURL: String?

        enum CodingKeys: String, CodingKey {
            case slug, name
            case endpointURL = "endpoint_url"
        }

        public init(slug: String = "", name: String = "", endpointURL: String? = nil) {
            self.slug = slug
            self.name = name
            self.endpointURL = endpointURL
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            slug = try c.decodeIfPresent(String.self, forKey: .slug) ?? ""
            name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
            endpointURL = c.catalogNonEmptyString(forKey: .endpointURL)
        }
    }

    public let schemaVersion: String
    public let catalogName: String
    public let updatedAt: String?
    public let agents: [AgentSummary]

    enum CodingKeys: String, CodingKey {
        case agents
        case schemaVersion = "schema_version"
        case catalogName = "catalog_name"
        case updatedAt = "updated_at"
    }

    public init(schemaVersion: String = "1.0", catalogName: String = "", updatedAt: String? = nil, agents: [AgentSummary] = []) {
        self.schemaVersion = schemaVersion
        self.catalogName = catalogName
        self.updatedAt = updatedAt
        self.agents = agents
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        schemaVersion = try c.decodeIfPresent(String.self, forKey: .schemaVersion) ?? "1.0"
        catalogName = try c.decodeIfPresent(String.self, forKey: .catalogName) ?? ""
        updatedAt = c.catalogNonEmptyString(forKey: .updatedAt)
        agents = (try? c.decodeIfPresent([AgentSummary].self, forKey: .agents)) ?? []
    }
}

/// Returned when publishing a hosted agent to a catalog source.
public struct CatalogPublishResponse: Codable, Equatable, Sendable {
    public let entry: CatalogEntryModel?
    public let manifest: CatalogManifestModel?

    public init(entry: CatalogEntryModel? = nil, manifest: CatalogManifestModel? = nil) {
        self.entry = entry
        self.manifest = manifest
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entry = try? c.decodeIfPresent(CatalogEntryModel.self, forKey: .entry)
        manifest = try? c.decodeIfPresent(CatalogManifestModel.self, forKey: .manifest)
    }
}

// MARK: - Filter State

/// A category bucket with its entry count for the left-side category filter.
public struct CatalogCategoryCount: Identifiable, Equatable, Sendable {
    public let category: String
    public let count: Int

    public var id: String { category }

    public init(category: String, count: Int) {
        self.category = category
        self.count = count
    }
}

/// Pure, testable catalog filter state shared by the marketplace view and view model.
public struct CatalogFilter: Equatable, Sendable {
    public static let allValue = "all"

    public var query: String
    public var category: String
    public var trustLevel: String
    public var health: String
    public var sourceID: String

    public init(
        query: String = "",
        category: String = CatalogFilter.allValue,
        trustLevel: String = CatalogFilter.allValue,
        health: String = CatalogFilter.allValue,
        sourceID: String = CatalogFilter.allValue
    ) {
        self.query = query
        self.category = category
        self.trustLevel = trustLevel
        self.health = health
        self.sourceID = sourceID
    }

    public var normalizedQuery: String {
        query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    public var queryTokens: [String] {
        normalizedQuery.split(whereSeparator: { $0.isWhitespace }).map(String.init)
    }

    private func isActive(_ value: String) -> Bool {
        let v = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return !v.isEmpty && v != CatalogFilter.allValue
    }

    public var hasActiveQuery: Bool { !queryTokens.isEmpty }

    public var activeFilterCount: Int {
        var n = 0
        if hasActiveQuery { n += 1 }
        if isActive(category) { n += 1 }
        if isActive(trustLevel) { n += 1 }
        if isActive(health) { n += 1 }
        if isActive(sourceID) { n += 1 }
        return n
    }

    public var isDefault: Bool { activeFilterCount == 0 }

    public mutating func reset() {
        query = ""
        category = CatalogFilter.allValue
        trustLevel = CatalogFilter.allValue
        health = CatalogFilter.allValue
        sourceID = CatalogFilter.allValue
    }

    public func matches(_ entry: CatalogEntryModel) -> Bool {
        if isActive(category), entry.category.lowercased() != category.lowercased() {
            return false
        }
        if isActive(trustLevel), entry.trustLevel.lowercased() != trustLevel.lowercased() {
            return false
        }
        if isActive(health), entry.healthStatus.lowercased() != health.lowercased() {
            return false
        }
        if isActive(sourceID), entry.sourceID != sourceID {
            return false
        }
        let tokens = queryTokens
        if !tokens.isEmpty {
            let haystack = entry.searchableText
            for token in tokens where !haystack.contains(token) {
                return false
            }
        }
        return true
    }

    public func filtered(_ entries: [CatalogEntryModel]) -> [CatalogEntryModel] {
        entries.filter { matches($0) }
    }

    /// Derives sorted category buckets (count descending, then name ascending) from loaded entries.
    public static func categories(from entries: [CatalogEntryModel]) -> [CatalogCategoryCount] {
        var counts: [String: Int] = [:]
        for entry in entries {
            let key = entry.category.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !key.isEmpty else { continue }
            counts[key, default: 0] += 1
        }
        return counts
            .map { CatalogCategoryCount(category: $0.key, count: $0.value) }
            .sorted { lhs, rhs in
                if lhs.count != rhs.count { return lhs.count > rhs.count }
                return lhs.category < rhs.category
            }
    }

    /// Number of entries per health status, used for filter menu badges.
    public static func healthCounts(from entries: [CatalogEntryModel]) -> [String: Int] {
        var counts: [String: Int] = [:]
        for entry in entries {
            let key = entry.healthStatus.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            counts[key.isEmpty ? "unknown" : key, default: 0] += 1
        }
        return counts
    }
}

// MARK: - Display Labels & Formatting

/// A selectable filter option (value + localized label) for pickers and menus.
public struct CatalogSelectOption: Identifiable, Equatable, Sendable {
    public let value: String
    public let label: String

    public var id: String { value }

    public init(value: String, label: String) {
        self.value = value
        self.label = label
    }
}

public enum CatalogLabels {
    public static let trustOptions: [CatalogSelectOption] = [
        CatalogSelectOption(value: "all", label: "全部信任级别"),
        CatalogSelectOption(value: "verified", label: "已认证"),
        CatalogSelectOption(value: "community", label: "社区"),
        CatalogSelectOption(value: "unverified", label: "未验证")
    ]

    public static let healthOptions: [CatalogSelectOption] = [
        CatalogSelectOption(value: "all", label: "全部健康状态"),
        CatalogSelectOption(value: "healthy", label: "健康"),
        CatalogSelectOption(value: "degraded", label: "降级"),
        CatalogSelectOption(value: "unreachable", label: "不可达"),
        CatalogSelectOption(value: "unknown", label: "未探测")
    ]

    public static func trustLabel(_ raw: String) -> String {
        switch raw.lowercased() {
        case "verified": return "已认证"
        case "community": return "社区"
        case "unverified": return "未验证"
        default: return raw.isEmpty ? "未验证" : raw
        }
    }

    public static func healthLabel(_ raw: String) -> String {
        switch raw.lowercased() {
        case "healthy": return "健康"
        case "degraded": return "降级"
        case "unreachable": return "不可达"
        case "unknown": return "未探测"
        default: return raw.isEmpty ? "未探测" : raw
        }
    }

    public static func authLabel(_ raw: String) -> String {
        switch raw.lowercased() {
        case "none": return "无需鉴权"
        case "bearer": return "Bearer 令牌"
        case "api_key_header": return "API Key 请求头"
        case "oauth2": return "OAuth2"
        default: return raw.isEmpty ? "无需鉴权" : raw
        }
    }

    public static func categoryLabel(_ raw: String) -> String {
        switch raw.lowercased() {
        case "": return "未分类"
        case "general": return "通用"
        case "coding", "development", "engineering": return "研发编码"
        case "data", "analytics": return "数据分析"
        case "writing", "content": return "内容写作"
        case "research", "search": return "研究检索"
        case "security", "compliance": return "安全合规"
        case "qa", "testing": return "测试质量"
        case "ops", "devops": return "运维交付"
        case "design", "creative": return "设计创意"
        case "productivity", "office": return "效率办公"
        case "finance": return "金融财务"
        case "legal": return "法务合规"
        case "education": return "教育学习"
        default: return raw
        }
    }

    public static func latencyText(_ ms: Int64) -> String {
        if ms <= 0 { return "—" }
        if ms < 1000 { return "\(ms) ms" }
        return String(format: "%.2f s", Double(ms) / 1000.0)
    }
}

/// Date formatting helpers for catalog sync / probe timestamps.
public enum CatalogDateText {
    /// Formats an RFC3339 timestamp for display; returns "尚未同步" for nil/empty and the
    /// raw value when it cannot be parsed.
    public static func syncTime(_ raw: String?) -> String {
        guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return "尚未同步"
        }
        guard let date = parseISO8601(raw) else { return raw }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.dateFormat = "yyyy-MM-dd HH:mm"
        return formatter.string(from: date)
    }

    static func parseISO8601(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let withFraction = ISO8601DateFormatter()
        withFraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = withFraction.date(from: trimmed) { return d }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        return plain.date(from: trimmed)
    }
}

private extension KeyedDecodingContainer {
    /// Decodes an optional string and normalizes empty strings to nil.
    func catalogNonEmptyString(forKey key: Key) -> String? {
        guard let value = try? decodeIfPresent(String.self, forKey: key) else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : value
    }
}
