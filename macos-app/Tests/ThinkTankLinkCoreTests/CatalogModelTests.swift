import Foundation
import Testing
@testable import ThinkTankLinkCore

@Suite("Catalog Models & Filter State")
struct CatalogModelTests {

    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    @Test("Catalog source decodes full backend contract and labels")
    func decodesCatalogSource() throws {
        let json = #"""
        {
          "id": "catsrc_acme",
          "workspace_id": "ws_personal",
          "name": "Acme 企业 Registry",
          "source_type": "remote_url",
          "url": "https://registry.acme.internal/catalog.json",
          "trust_level": "verified",
          "enabled": true,
          "sync_interval_minutes": 30,
          "last_synced_at": "2026-12-31T10:00:00Z",
          "last_error": "tls: handshake timeout",
          "created_by": "usr_local_owner",
          "created_at": "2026-12-30T08:00:00Z",
          "updated_at": "2026-12-31T10:00:00Z",
          "has_auth_header": true,
          "entry_count": 6
        }
        """#
        let src = try decode(CatalogSourceModel.self, json)
        #expect(src.id == "catsrc_acme")
        #expect(src.isBuiltin == false)
        #expect(src.sourceTypeLabel == "远程 Registry")
        #expect(src.trustLabel == "已认证")
        #expect(src.hasAuthHeader == true)
        #expect(src.entryCount == 6)
        #expect(src.hasSyncError == true)
        #expect(CatalogDateText.syncTime(src.lastSyncedAt) != "尚未同步")
    }

    @Test("Catalog source tolerates missing optional fields and builtin detection")
    func decodesCatalogSourceDefaults() throws {
        let src = try decode(CatalogSourceModel.self, #"{"id":"catsrc_builtin","name":"内置精选","source_type":"builtin"}"#)
        #expect(src.isBuiltin)
        #expect(src.sourceTypeLabel == "内置官方源")
        #expect(src.enabled)
        #expect(src.syncIntervalMinutes == 60)
        #expect(src.lastSyncedAt == nil)
        #expect(src.hasSyncError == false)
        #expect(src.url == "")
        #expect(CatalogDateText.syncTime(src.lastSyncedAt) == "尚未同步")
    }

    @Test("Catalog entry decodes skills, tags, health and installed linkage")
    func decodesCatalogEntry() throws {
        let json = #"""
        {
          "id": "catent_123",
          "workspace_id": "ws_personal",
          "source_id": "catsrc_builtin",
          "slug": "code-auditor",
          "name": "代码审计专家",
          "vendor": "ThinkTank Labs",
          "category": "security",
          "tags": ["a2a", "audit", "sast"],
          "avatar": "shield.lefthalf.filled",
          "summary": "静态扫描与漏洞复核",
          "endpoint_url": "https://agents.example.com/audit",
          "card_url": "https://agents.example.com/audit/.well-known/agent.json",
          "auth_scheme": "bearer",
          "auth_hint": "请填写 Bearer 令牌",
          "capabilities": ["streaming", "pushNotifications"],
          "skills": [
            {"id": "sast_scan", "name": "静态扫描", "description": "扫描代码仓库", "tags": ["sec"], "examples": ["扫描 main 分支"]},
            {"id": "patch_review", "name": ""}
          ],
          "protocol_version": "0.3.0",
          "trust_level": "verified",
          "health_status": "healthy",
          "latency_ms": 182,
          "last_checked_at": "2026-12-31T11:20:00Z",
          "installed_agent_id": "agent_installed",
          "created_at": "2026-12-30T08:00:00Z",
          "updated_at": "2026-12-31T11:20:00Z"
        }
        """#
        let entry = try decode(CatalogEntryModel.self, json)
        #expect(entry.id == "catent_123")
        #expect(entry.name == "代码审计专家")
        #expect(entry.tags == ["a2a", "audit", "sast"])
        #expect(entry.skills.count == 2)
        #expect(entry.skills[0].displayName == "静态扫描")
        #expect(entry.skills[1].displayName == "patch_review")
        #expect(entry.requiresAuth)
        #expect(entry.authLabel == "Bearer 令牌")
        #expect(entry.trustLabel == "已认证")
        #expect(entry.healthLabel == "健康")
        #expect(entry.displayCategory == "安全合规")
        #expect(entry.latencyText == "182 ms")
        #expect(entry.isInstalled)
        #expect(entry.installedAgentID == "agent_installed")
        #expect(entry.displayVendor == "ThinkTank Labs")
        // Searchable haystack covers name, vendor, tags, skills.
        #expect(entry.searchableText.contains("sast_scan"))
        #expect(entry.searchableText.contains("thinktank labs"))
    }

    @Test("Catalog entry tolerates null arrays, unknown auth and missing fields")
    func decodesCatalogEntryDefaults() throws {
        let json = #"""
        {
          "id": "catent_min",
          "name": "极简条目",
          "tags": null,
          "skills": null,
          "capabilities": null,
          "auth_scheme": "",
          "health_status": "weird",
          "trust_level": "bogus",
          "latency_ms": 0,
          "installed_agent_id": ""
        }
        """#
        let entry = try decode(CatalogEntryModel.self, json)
        #expect(entry.tags.isEmpty)
        #expect(entry.skills.isEmpty)
        #expect(entry.capabilities.isEmpty)
        #expect(entry.requiresAuth == false)
        #expect(entry.authLabel == "无需鉴权")
        #expect(entry.isInstalled == false)
        #expect(entry.trustLevel == "bogus")
        #expect(entry.trustLabel == "bogus")
        #expect(entry.healthStatus == "weird")
        #expect(entry.latencyText == "—")
        #expect(entry.displayCategory == "未分类")
        #expect(entry.displayVendor == "未知发布方")
    }

    @Test("Probe result decodes healthy and failure payloads")
    func decodesProbeResult() throws {
        let ok = try decode(CatalogProbeResult.self, #"""
        {
          "entry_id": "catent_1",
          "healthy": true,
          "health_status": "healthy",
          "latency_ms": 45,
          "protocol_version": "0.3.0",
          "card_name": "Audit Agent",
          "card_url": "https://a.example.com/.well-known/agent.json",
          "streaming": true,
          "input_modes": ["text/plain"],
          "output_modes": ["text/plain", "application/json"],
          "checked_at": "2026-12-31T11:20:00Z"
        }
        """#)
        #expect(ok.healthy)
        #expect(ok.entryID == "catent_1")
        #expect(ok.statusLabel == "健康")
        #expect(ok.summaryText.contains("连接正常"))
        #expect(ok.summaryText.contains("支持流式"))
        #expect(ok.inputModes == ["text/plain"])
        #expect(ok.outputModes.count == 2)

        let fail = try decode(CatalogProbeResult.self, #"{"entry_id":"catent_2","healthy":false,"health_status":"unreachable","latency_ms":5001,"error":"dial tcp: i/o timeout"}"#)
        #expect(!fail.healthy)
        #expect(fail.summaryText.contains("连接失败"))
        #expect(fail.summaryText.contains("i/o timeout"))
        #expect(fail.cardName == nil)
    }

    @Test("Install response resolves agent id and tolerates quick-connect payload without entry")
    func decodesInstallResponse() throws {
        let install = try decode(CatalogInstallResponse.self, #"""
        {
          "agent": {"id": "agent_new", "name": "代码审计专家", "type": "remote", "avatar": "shield.lefthalf.filled", "description": "desc", "endpoint_url": "https://a.example.com", "catalog_entry_id": "catent_123"},
          "entry": {"id": "catent_123", "name": "代码审计专家", "installed_agent_id": "agent_new"},
          "reused": false,
          "installed_agent_id": "agent_new",
          "added_to_conversation_id": "conv_group_1"
        }
        """#)
        #expect(install.reused == false)
        #expect(install.resolvedAgentID == "agent_new")
        #expect(install.resolvedAgentName == "代码审计专家")
        #expect(install.addedToConversationID == "conv_group_1")
        #expect(install.agent?.catalogEntryID == "catent_123")

        let quick = try decode(CatalogInstallResponse.self, #"""
        {"agent": {"id": "agent_qc", "name": "快速接入"}, "reused": true}
        """#)
        #expect(quick.reused)
        #expect(quick.entry == nil)
        #expect(quick.resolvedAgentID == "agent_qc")
        #expect(quick.installedAgentID == "agent_qc")
        #expect(quick.addedToConversationID == nil)
    }

    @Test("Publish response decodes entry and manifest summary")
    func decodesPublishResponse() throws {
        let res = try decode(CatalogPublishResponse.self, #"""
        {
          "entry": {"id": "catent_pub", "slug": "architect", "name": "架构师", "installed_agent_id": "agent_hosted"},
          "manifest": {"schema_version": "1.0", "catalog_name": "内置精选目录", "updated_at": "2026-12-31T12:00:00Z", "agents": [{"slug": "architect", "name": "架构师", "endpoint_url": "http://127.0.0.1:8080"}]}
        }
        """#)
        #expect(res.entry?.slug == "architect")
        #expect(res.entry?.isInstalled == true)
        #expect(res.manifest?.catalogName == "内置精选目录")
        #expect(res.manifest?.agents.count == 1)
        #expect(res.manifest?.agents.first?.slug == "architect")
    }

    @Test("Filter matches query tokens, category, trust, health and source")
    func filterMatchesEntries() {
        let a = CatalogEntryModel(
            id: "e1", sourceID: "catsrc_builtin", name: "Code Auditor", vendor: "ThinkTank",
            category: "security", tags: ["audit", "sast"], summary: "静态扫描与漏洞复核",
            skills: [CatalogSkillModel(id: "sast_scan", name: "静态扫描")],
            trustLevel: "verified", healthStatus: "healthy", latencyMS: 40,
            installedAgentID: "agent_1"
        )
        let b = CatalogEntryModel(
            id: "e2", sourceID: "catsrc_acme", name: "Data Analyst", vendor: "Acme",
            category: "data", tags: ["sql"], summary: "BI 报表",
            trustLevel: "community", healthStatus: "unreachable", latencyMS: 0
        )
        let c = CatalogEntryModel(
            id: "e3", sourceID: "catsrc_builtin", name: "文档写作助手", vendor: "Acme",
            category: "writing", tags: ["docs"], summary: "周报与方案",
            trustLevel: "unverified", healthStatus: "degraded"
        )
        let all = [a, b, c]

        #expect(CatalogFilter().filtered(all).map(\.id) == ["e1", "e2", "e3"])
        #expect(CatalogFilter().isDefault)

        // Single token matches name/summary/skills case-insensitively.
        #expect(CatalogFilter(query: "auditor").filtered(all).map(\.id) == ["e1"])
        #expect(CatalogFilter(query: "静态").filtered(all).map(\.id) == ["e1"])
        #expect(CatalogFilter(query: "SAST_SCAN").filtered(all).map(\.id) == ["e1"])

        // Multi-token AND semantics.
        #expect(CatalogFilter(query: "acme 报表").filtered(all).map(\.id) == ["e2"])
        #expect(CatalogFilter(query: "acme 不存在").filtered(all).isEmpty)

        // Facet filters.
        #expect(CatalogFilter(category: "data").filtered(all).map(\.id) == ["e2"])
        #expect(CatalogFilter(category: "security").filtered(all).map(\.id) == ["e1"])
        #expect(CatalogFilter(trustLevel: "verified").filtered(all).map(\.id) == ["e1"])
        #expect(CatalogFilter(health: "unreachable").filtered(all).map(\.id) == ["e2"])
        #expect(CatalogFilter(sourceID: "catsrc_builtin").filtered(all).map(\.id) == ["e1", "e3"])

        // Combined query + facet.
        let combined = CatalogFilter(query: "acme", category: "writing", trustLevel: "unverified", health: "degraded", sourceID: "catsrc_builtin")
        #expect(combined.filtered(all).map(\.id) == ["e3"])
        #expect(combined.activeFilterCount == 5)
        #expect(!combined.isDefault)

        // `all` values are treated as inactive.
        let neutral = CatalogFilter(query: "   ", category: "all", trustLevel: "all", health: "all", sourceID: "all")
        #expect(neutral.isDefault)
        #expect(neutral.activeFilterCount == 0)
        #expect(neutral.filtered(all).count == 3)

        var mutable = combined
        mutable.reset()
        #expect(mutable == CatalogFilter())
    }

    @Test("Category derivation sorts by count then name and skips empty buckets")
    func derivesCategoriesAndHealthCounts() {
        let entries = [
            CatalogEntryModel(id: "1", sourceID: "s", name: "A", category: "security", healthStatus: "healthy"),
            CatalogEntryModel(id: "2", sourceID: "s", name: "B", category: "data", healthStatus: "healthy"),
            CatalogEntryModel(id: "3", sourceID: "s", name: "C", category: "security", healthStatus: "degraded"),
            CatalogEntryModel(id: "4", sourceID: "s", name: "D", category: "Security ", healthStatus: "unknown"),
            CatalogEntryModel(id: "5", sourceID: "s", name: "E", category: "", healthStatus: "unreachable")
        ]
        let buckets = CatalogFilter.categories(from: entries)
        #expect(buckets.map(\.category) == ["security", "data"])
        #expect(buckets.map(\.count) == [3, 1])
        #expect(CatalogLabels.categoryLabel("security") == "安全合规")

        let health = CatalogFilter.healthCounts(from: entries)
        #expect(health["healthy"] == 2)
        #expect(health["degraded"] == 1)
        #expect(health["unknown"] == 1)
        #expect(health["unreachable"] == 1)
    }

    @Test("Labels and latency formatting cover unknown values")
    func labelsAndLatency() {
        #expect(CatalogLabels.trustLabel("community") == "社区")
        #expect(CatalogLabels.trustLabel("") == "未验证")
        #expect(CatalogLabels.healthLabel("degraded") == "降级")
        #expect(CatalogLabels.healthLabel("unreachable") == "不可达")
        #expect(CatalogLabels.authLabel("api_key_header") == "API Key 请求头")
        #expect(CatalogLabels.authLabel("oauth2") == "OAuth2")
        #expect(CatalogLabels.categoryLabel("coding") == "研发编码")
        #expect(CatalogLabels.categoryLabel("custom-topic") == "custom-topic")
        #expect(CatalogLabels.latencyText(0) == "—")
        #expect(CatalogLabels.latencyText(999) == "999 ms")
        #expect(CatalogLabels.latencyText(1500) == "1.50 s")
        #expect(CatalogDateText.syncTime(nil) == "尚未同步")
        #expect(CatalogDateText.syncTime("not-a-date") == "not-a-date")
    }

    @Test("Entry copies reflect probe and install updates without losing fields")
    func entryUpdateCopies() {
        let entry = CatalogEntryModel(
            id: "e1", sourceID: "s1", slug: "auditor", name: "审计专家",
            category: "security", tags: ["audit"], summary: "desc",
            endpointURL: "https://a.example.com", trustLevel: "verified",
            healthStatus: "unknown", latencyMS: 0
        )
        let probe = CatalogProbeResult(entryID: "e1", healthy: true, healthStatus: "healthy", latencyMS: 66, checkedAt: "2026-12-31T12:00:00Z")
        let probed = entry.applyingProbe(probe)
        #expect(probed.id == "e1")
        #expect(probed.name == "审计专家")
        #expect(probed.tags == ["audit"])
        #expect(probed.endpointURL == "https://a.example.com")
        #expect(probed.healthStatus == "healthy")
        #expect(probed.latencyText == "66 ms")
        #expect(probed.lastCheckedAt == "2026-12-31T12:00:00Z")
        #expect(probed.isInstalled == false)

        let installed = probed.applyingInstalled(agentID: "agent_9")
        #expect(installed.isInstalled)
        #expect(installed.installedAgentID == "agent_9")
        #expect(installed.healthStatus == "healthy")
        #expect(installed.latencyText == "66 ms")
        #expect(installed.tags == ["audit"])
    }
}
