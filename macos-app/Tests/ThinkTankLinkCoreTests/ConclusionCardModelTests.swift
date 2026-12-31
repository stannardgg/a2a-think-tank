import Foundation
import Testing
@testable import ThinkTankLinkCore

@Suite("ConclusionCardModel Decoding")
struct ConclusionCardModelTests {

    private func decodeCard(_ json: String) throws -> ConclusionCardModel {
        let data = Data(json.utf8)
        return try JSONDecoder().decode(ConclusionCardModel.self, from: data)
    }

    private func decodeTimeline(_ json: String) throws -> ReplayTimelineModel {
        let data = Data(json.utf8)
        return try JSONDecoder().decode(ReplayTimelineModel.self, from: data)
    }

    @Test("Full backend JSON contract decodes and resolves citation index")
    func decodesFullBackendContract() throws {
        let json = #"""
        {
          "id": "card_abc123",
          "workspace_id": "ws_personal",
          "conversation_id": "conv_1",
          "round_anchor_msg_id": "msg_u1",
          "from_msg_id": "msg_u1",
          "to_msg_id": "msg_a3",
          "version": 2,
          "title": "支付网关重构方案评审结论",
          "executive_summary": "团队建议分阶段迁移并保留双写回滚能力。",
          "status": "completed",
          "confidence_level": "high",
          "model_used": "deepseek-chat",
          "created_by": "usr_local_owner",
          "created_at": "2026-12-31T10:00:00Z",
          "updated_at": "2026-12-31T10:02:30Z",
          "conclusions": [
            {
              "id": "c1",
              "statement": "采用双写 + 灰度切流完成迁移",
              "rationale": "可随时回滚到旧链路",
              "consensus_agents": ["架构师", "后端专家"],
              "confidence": "high",
              "citation_ids": ["cite_1", "cite_missing", "cite_1"]
            }
          ],
          "divergences": [
            {
              "id": "d1",
              "topic": "是否直接切换至新网关",
              "positions": [
                {"agent_id": "a1", "agent_name": "架构师", "stance": "反对直接切换", "argument": "回滚成本高", "citation_ids": ["cite_1"]},
                {"agent_id": "a2", "agent_name": "后端专家", "stance": "支持直接切换", "argument": "双写复杂度高"}
              ],
              "resolution_status": "deferred",
              "suggested_tiebreaker": "用压测数据评估"
            }
          ],
          "evidences": [
            {"id": "e1", "claim": "旧网关 P99 为 320ms", "kind": "metric", "strength": "verified", "citation_ids": ["cite_1"], "verified_by_server": true},
            {"id": "e2", "claim": "双写延迟可忽略", "strength": "inferred", "citation_ids": ["cite_missing"], "verified_by_server": false}
          ],
          "hypotheses": [
            {"id": "h1", "hypothesis": "双写峰值延迟低于 20ms", "risk_if_false": "high", "verification_method": "全链路压测", "owner_suggestion": "SRE", "status": "open", "citation_ids": ["cite_2"]},
            {"id": "h2", "hypothesis": "新网关已支持幂等", "risk_if_false": "bogus", "status": "unknown-status"}
          ],
          "action_items": [
            {"id": "act1", "title": "补充双写回滚演练", "description": "覆盖 3 个核心支付场景", "priority": "P0", "owner": "后端专家", "due_hint": "本周五", "status": "in_progress", "citation_ids": ["cite_2"]},
            {"id": "act2", "title": "整理压测脚本", "priority": "PX", "status": "weird"}
          ],
          "citations": [
            {"cite_id": "cite_1", "source_type": "message", "message_id": "msg_a1", "agent_id": "a1", "agent_name": "架构师", "quote": "建议保留双写回滚", "char_start": 12, "char_end": 20, "verified": true, "verify_note": "精确匹配定位引文"},
            {"cite_id": "cite_2", "source_type": "tool_execution", "tool_execution_id": "tool_1", "verified": true},
            {"cite_id": "cite_3", "source_type": "attachment", "attachment_id": "att_1", "verified": false, "verify_note": "附件不存在"},
            {"cite_id": "cite_4", "source_type": "qa_finding", "qa_finding_id": "qa_f1", "verified": true},
            {"cite_id": "cite_5", "source_type": "message", "message_id": "msg_forged", "quote": "伪造内容", "verified": false, "verify_note": "引文未出现在原消息中"},
            {"cite_id": "cite_6", "source_type": "message", "message_id": "msg_other_conv", "verified": false, "verify_note": "消息不属于当前会话"}
          ],
          "metrics": {
            "participating_agents": 3,
            "message_count": 8,
            "tool_call_count": 2,
            "total_duration_ms": 183000,
            "total_tokens": 42150
          }
        }
        """#

        let card = try decodeCard(json)
        #expect(card.id == "card_abc123")
        #expect(card.workspaceID == "ws_personal")
        #expect(card.conversationID == "conv_1")
        #expect(card.version == 2)
        #expect(card.isCompleted)
        #expect(!card.isFailed)
        #expect(!card.isGenerating)
        #expect(card.displayTitle == "支付网关重构方案评审结论")
        #expect(card.confidenceLabel == "高置信")
        #expect(card.modelUsed == "deepseek-chat")

        #expect(card.conclusions.count == 1)
        #expect(card.divergences.count == 1)
        #expect(card.divergences[0].resolutionLabel == "暂缓决定")
        #expect(card.divergences[0].positions?.count == 2)
        #expect(card.divergences[0].positions?[0].displayName == "架构师")
        #expect(card.evidences.count == 2)
        #expect(card.evidences[0].verifiedByServer)
        #expect(card.evidences[1].strengthLabel == "推测")
        #expect(card.hypotheses.count == 2)
        #expect(card.hypotheses[0].statusEnum == .open)
        #expect(card.hypotheses[0].riskLabel == "高风险")
        #expect(card.hypotheses[1].riskIfFalse == "medium")
        #expect(card.hypotheses[1].status == "open")
        #expect(card.actionItems.count == 2)
        #expect(card.actionItems[0].statusEnum == .inProgress)
        #expect(card.actionItems[0].isDone == false)
        #expect(card.actionItems[1].priority == "P1")
        #expect(card.actionItems[1].status == "todo")
        #expect(card.pendingActionCount == 2)
        #expect(card.openHypothesisCount == 2)
        #expect(card.metrics.participatingAgents == 3)
        #expect(card.metrics.totalDurationMS == 183000)
        #expect(card.metrics.totalTokens == 42150)

        // Citation index & verification aggregation
        #expect(card.totalCitationCount == 6)
        #expect(card.verifiedCitationCount == 3)
        #expect(card.unverifiedCitationCount == 3)
        #expect(card.citationByID.count == 6)

        // Resolves ids in caller order, drops unknown & duplicate ids
        let resolved = card.citations(for: ["cite_1", "cite_missing", "cite_1", " cite_2 "])
        #expect(resolved.map(\.citeID) == ["cite_1", "cite_2"])
        #expect(card.citations(for: nil).isEmpty)
        #expect(card.citations(for: ["nope"]).isEmpty)

        let grounded = card.citations(for: ["cite_1"])[0]
        #expect(grounded.verified)
        #expect(grounded.sourceLabel == "消息")
        #expect(grounded.targetLabel == "架构师 的发言")
        #expect(grounded.locationLabel == "字符 12–20")
        #expect(grounded.verificationLabel == "已核验")
        #expect(grounded.canJumpToMessage)
        #expect(!grounded.canJumpToToolExecution)

        let toolCite = card.citations(for: ["cite_2"])[0]
        #expect(toolCite.sourceLabel == "工具执行")
        #expect(toolCite.canJumpToToolExecution)
        #expect(!toolCite.canJumpToMessage)
        #expect(toolCite.locationLabel == nil)

        let forged = card.citations(for: ["cite_5"])[0]
        #expect(!forged.verified)
        #expect(forged.verificationLabel == "未核验")
        #expect(!forged.canJumpToMessage)

        let qaCite = card.citations(for: ["cite_4"])[0]
        #expect(qaCite.sourceLabel == "QA 发现")
        #expect(qaCite.canJumpToMessage == false)
    }

    @Test("Sparse, generating and failed payloads decode with safe defaults")
    func decodesSparseAndDegradedPayloads() throws {
        let generating = try decodeCard(#"""
        {"id": "card_gen", "conversation_id": "conv_9", "status": "generating", "version": 1}
        """#)
        #expect(generating.isGenerating)
        #expect(generating.displayTitle == "结论卡 V1")
        #expect(generating.conclusions.isEmpty)
        #expect(generating.divergences.isEmpty)
        #expect(generating.evidences.isEmpty)
        #expect(generating.hypotheses.isEmpty)
        #expect(generating.actionItems.isEmpty)
        #expect(generating.citations.isEmpty)
        #expect(generating.metrics == .empty)
        #expect(generating.createdBy == "usr_local_owner")
        #expect(generating.workspaceID == "ws_personal")
        #expect(generating.confidenceLabel == "置信度待评估")
        #expect(generating.verifiedCitationCount == 0)

        let failed = try decodeCard(#"""
        {"id": "card_fail", "conversation_id": "conv_9", "status": "failed", "error_message": "模型调用超时", "version": 3}
        """#)
        #expect(failed.isFailed)
        #expect(failed.errorMessage == "模型调用超时")
        #expect(failed.displayTitle == "结论卡 V3")

        // Completely empty object should still decode without throwing.
        let empty = try decodeCard("{}")
        #expect(empty.id == "")
        #expect(empty.version == 1)
        #expect(empty.isCompleted)
        #expect(empty.totalCitationCount == 0)

        // Unknown status falls back to completed; nulls in arrays are dropped by decodeIfPresent semantics.
        let fallback = try decodeCard(#"""
        {"id": "card_x", "conversation_id": "conv_9", "status": "archived", "conclusions": null, "citations": null}
        """#)
        #expect(fallback.isCompleted)
        #expect(fallback.conclusions.isEmpty)
        #expect(fallback.citations.isEmpty)

        // Citation with missing optional fields must remain decodable.
        let degradedCitation = try JSONDecoder().decode(CitationRefModel.self, from: Data(#"{"cite_id": "cite_raw", "source_type": "attachment"}"#.utf8))
        #expect(degradedCitation.citeID == "cite_raw")
        #expect(!degradedCitation.verified)
        #expect(degradedCitation.charStart == 0)
        #expect(degradedCitation.charEnd == 0)
        #expect(degradedCitation.locationLabel == nil)
        #expect(degradedCitation.messageID == nil)
        #expect(degradedCitation.targetLabel == "附件")
    }

    @Test("Citations resolve ids with duplicate entries keeping the first seen id")
    func citationIndexDuplicateIDs() throws {
        let card = try decodeCard(#"""
        {
          "id": "card_dup", "conversation_id": "c", "status": "completed",
          "citations": [
            {"cite_id": "c1", "source_type": "message", "message_id": "m1", "verified": true, "quote": "旧引用"},
            {"cite_id": "c1", "source_type": "message", "message_id": "m2", "verified": true, "quote": "新引用"}
          ],
          "conclusions": [{"id": "k1", "statement": "s", "citation_ids": ["c1"]}]
        }
        """#)
        // Last write wins for dictionary; resolved list must still only contain one entry.
        let resolved = card.citations(for: ["c1"])
        #expect(resolved.count == 1)
        #expect(resolved[0].citeID == "c1")
        #expect(card.totalCitationCount == 2)
    }

    @Test("Replay timeline decodes mixed metadata, sorts steps, derives duration, and filters")
    func decodesAndFiltersReplayTimeline() throws {
        let json = #"""
        {
          "conversation_id": "conv_1",
          "card_id": "card_abc123",
          "from_msg_id": "msg_u1",
          "to_msg_id": "msg_a3",
          "steps": [
            {
              "step_index": 3, "timestamp_ms": 1767175503000, "offset_ms": 3000,
              "event_type": "tool_call", "agent_id": "a1", "agent_name": "架构师",
              "tool_execution_id": "tool_1", "title": "读取网关配置",
              "summary": "cat gateway.yaml", "content": "timeout: 300ms",
              "status": "completed", "duration_ms": 1200,
              "metadata": {"risk_level": "read", "step": 2, "approved": true, "ratio": 0.5, "tags": ["cfg", "gateway"]}
            },
            {
              "step_index": 0, "timestamp_ms": 1767175500000, "offset_ms": 0,
              "event_type": "user_prompt", "message_id": "msg_u1",
              "title": "请评估支付网关迁移方案", "content": "请评估支付网关迁移方案"
            },
            {
              "step_index": 1, "timestamp_ms": 1767175501000, "offset_ms": 1000,
              "event_type": "agent_turn_start", "agent_id": "a1", "agent_name": "架构师",
              "message_id": "msg_a1", "task_run_id": "run_1", "title": "架构师开始分析"
            },
            {
              "step_index": 2, "timestamp_ms": 1767175502000, "offset_ms": 2000,
              "event_type": "qa_finding", "title": "缺少回滚预案",
              "metadata": {"severity": "high", "qa_finding_id": "f1", "run_id": "qa_run_1"}
            },
            {
              "step_index": 4, "timestamp_ms": 1767175504000, "offset_ms": 4000,
              "event_type": "agent_turn_complete", "agent_id": "a1", "agent_name": "架构师",
              "message_id": "msg_a2", "task_run_id": "run_1", "title": "架构师完成分析",
              "summary": "建议保留双写回滚", "duration_ms": 2800, "tokens": 1850,
              "status": "completed"
            },
            {
              "step_index": 5, "timestamp_ms": 1767175505000, "offset_ms": 5000,
              "event_type": "conclusion_card", "title": "结论卡 V1",
              "content": "支付网关重构方案评审结论", "status": "completed",
              "metadata": {"card_id": "card_abc123", "version": 1}
            }
          ],
          "total_duration_ms": 6200
        }
        """#

        let timeline = try decodeTimeline(json)
        #expect(timeline.conversationID == "conv_1")
        #expect(timeline.cardID == "card_abc123")
        #expect(timeline.steps.count == 6)
        // Declared total_duration_ms is 6200, but the last tool/turn ends at offset 4000 + 2800ms,
        // so the effective duration must cover the latest step for the playback slider.
        #expect(timeline.totalDurationMS == 6800)
        // Steps arrive out of order in payload but must be decoded in chronological order.
        #expect(timeline.steps.map(\.stepIndex) == [0, 1, 2, 3, 4, 5])
        #expect(timeline.steps.map(\.eventType) == [
            "user_prompt", "agent_turn_start", "qa_finding", "tool_call", "agent_turn_complete", "conclusion_card"
        ])

        let toolStep = timeline.steps[3]
        #expect(toolStep.isToolCall)
        #expect(toolStep.metadataString("risk_level") == "read")
        #expect(toolStep.metadataString("step") == "2")
        #expect(toolStep.metadataString("approved") == "是")
        #expect(toolStep.metadataString("missing") == nil)
        #expect(toolStep.detailText == "timeout: 300ms")
        #expect(toolStep.durationMS == 1200)
        #expect(toolStep.eventLabel == "工具调用")

        let cardStep = timeline.steps[5]
        #expect(cardStep.isConclusionCard)
        #expect(cardStep.metadataString("version") == "1")
        #expect(cardStep.detailText == "支付网关重构方案评审结论")

        let turnStart = timeline.steps[1]
        #expect(turnStart.detailText == "架构师开始分析")

        // Participants: user + 架构师 + system (qa_finding / conclusion_card have no agent)
        let participantNames = timeline.participants.map(\.name)
        #expect(participantNames.contains("我"))
        #expect(participantNames.contains("架构师"))
        #expect(timeline.participants.first?.id == "user")

        // Member filter
        let architectSteps = timeline.filteredSteps(memberID: "a1", category: nil)
        #expect(architectSteps.map(\.eventType) == ["agent_turn_start", "tool_call", "agent_turn_complete"])
        let userSteps = timeline.filteredSteps(memberID: "user", category: "all")
        #expect(userSteps.count == 1)
        #expect(timeline.filteredSteps(memberID: "all", category: "all").count == 6)

        // Category filters
        #expect(timeline.filteredSteps(memberID: nil, category: "agent_turn").map(\.eventType) == [
            "user_prompt", "agent_turn_start", "agent_turn_complete"
        ])
        #expect(timeline.filteredSteps(memberID: nil, category: "tool_call").count == 1)
        #expect(timeline.filteredSteps(memberID: nil, category: "qa_finding").count == 1)
        #expect(timeline.filteredSteps(memberID: nil, category: "conclusion_card").count == 1)

        // Playback cursor
        #expect(timeline.steps(upTo: 0).count == 1)
        #expect(timeline.steps(upTo: 2).map(\.stepIndex) == [0, 1, 2])
        #expect(timeline.steps(upTo: 999).count == 6)
        #expect(timeline.steps(upTo: -5).count == 1)
    }

    @Test("Replay timeline derives duration and tolerates empty or partial steps")
    func replayTimelineDegradedCases() throws {
        let empty = try decodeTimeline(#"{"conversation_id": "conv_empty", "steps": []}"#)
        #expect(empty.isEmpty)
        #expect(empty.totalDurationMS == 0)
        #expect(empty.participants.isEmpty)
        #expect(empty.filteredSteps(memberID: "a1", category: "tool_call").isEmpty)

        let missingFields = try decodeTimeline(#"""
        {
          "conversation_id": "conv_partial",
          "steps": [
            {"event_type": "tool_call", "offset_ms": 1500, "duration_ms": 700, "title": "t"},
            {"event_type": "agent_turn_complete", "offset_ms": 3000, "duration_ms": 500, "title": "done", "metadata": null}
          ]
        }
        """#)
        // total_duration_ms missing -> derived from max(offset + duration)
        #expect(missingFields.totalDurationMS == 3500)
        #expect(missingFields.steps.allSatisfy { $0.timestampMS == 0 })
        #expect(missingFields.steps[0].metadataString("anything") == nil)
        #expect(missingFields.steps[1].metadata == nil)
        #expect(missingFields.steps[1].participantKey == "system")

        // Metadata values decode all JSON shapes deterministically.
        let metadata: [String: ReplayJSONValue] = [
            "s": .string("hello"),
            "i": .int(42),
            "d": .double(3.5),
            "b": .bool(false),
            "n": .null,
            "a": .array([.string("x"), .int(1)]),
            "o": .object(["k": .string("v")])
        ]
        #expect(metadata["s"]?.displayText == "hello")
        #expect(metadata["i"]?.displayText == "42")
        #expect(metadata["b"]?.displayText == "否")
        #expect(metadata["n"]?.displayText == "")
        #expect(metadata["a"]?.stringValue == nil)
        #expect(metadata["o"]?.displayText.contains("k: v") == true)
    }
}
