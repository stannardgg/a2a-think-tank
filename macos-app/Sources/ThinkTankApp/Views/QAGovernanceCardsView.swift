import SwiftUI

struct QAGovernanceEventsView: View {
    let events: [QAGovernanceEventModel]

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(events) { ev in
                governanceCard(ev)
            }
        }
        .frame(maxWidth: 540, alignment: .leading)
    }

    @ViewBuilder
    private func governanceCard(_ ev: QAGovernanceEventModel) -> some View {
        let style = cardStyle(for: ev.eventType)
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 7) {
                Image(systemName: style.icon)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(style.color)
                Text(style.title)
                    .font(.caption.bold())
                    .foregroundStyle(style.color)
                if !ev.runID.isEmpty {
                    Text(ev.runID)
                        .font(.system(.caption2, design: .monospaced))
                        .foregroundStyle(.secondary)
                }
                if let stageIdx = ev.stageIndex {
                    Text("Stage \(stageIdx)")
                        .font(.caption2.bold())
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(style.color.opacity(0.14))
                        .foregroundStyle(style.color)
                        .clipShape(Capsule())
                }
                if let mode = ev.mode, !mode.isEmpty {
                    Text(mode == "sequential" ? "串行隔离" : "并行隔离")
                        .font(.caption2)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Color.secondary.opacity(0.14))
                        .clipShape(Capsule())
                }
                Spacer(minLength: 4)
                if let confirmed = ev.confirmedDefects, let suspected = ev.suspectedAlerts {
                    HStack(spacing: 4) {
                        Text("确认缺陷 \(confirmed)")
                            .font(.caption2.bold())
                            .foregroundStyle(.red)
                        Text("·")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                        Text("疑似告警 \(suspected)")
                            .font(.caption2.bold())
                            .foregroundStyle(.orange)
                    }
                }
            }

            if let stageName = ev.stageName, !stageName.isEmpty {
                Text(stageName)
                    .font(.caption)
                    .foregroundStyle(.primary)
            }

            if let reason = ev.reason, !reason.isEmpty {
                Text(reason)
                    .font(.caption)
                    .foregroundStyle(ev.eventType == "scope_blocked" || ev.eventType == "circuit_breaker_tripped" ? .red : .secondary)
            } else if let summary = ev.summary, !summary.isEmpty {
                Text(summary)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            if let cb = ev.circuitBreaker, cb.observedTotal > 0 || cb.tripped {
                HStack(spacing: 10) {
                    Label("5xx: \(cb.observed5xx)/\(cb.observedTotal) (\(String(format: "%.1f%%", cb.observed5xxRate * 100)))", systemImage: "waveform.path.ecg")
                    if cb.canceledTasksCount > 0 {
                        Label("已发送 A2A Cancel: \(cb.canceledTasksCount)", systemImage: "bolt.slash.fill")
                            .foregroundStyle(.red)
                    }
                }
                .font(.caption2)
                .foregroundStyle(.secondary)
            }
        }
        .padding(9)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(style.color.opacity(0.08))
        .overlay(
            RoundedRectangle(cornerRadius: 9)
                .strokeBorder(style.color.opacity(0.35), lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 9))
    }

    private func cardStyle(for eventType: String) -> (title: String, icon: String, color: Color) {
        switch eventType {
        case "scope_blocked":
            return ("Scope 白名单拦截", "shield.slash.fill", .red)
        case "circuit_breaker_tripped":
            return ("5xx 全局熔断触发", "bolt.trianglebadge.exclamationmark.fill", .red)
        case "run_started":
            return ("分阶段隔离编排启动", "layers.fill", .purple)
        case "stage_started":
            return ("隔离阶段开始", "arrow.triangle.branch", .indigo)
        case "stage_completed":
            return ("隔离阶段完成", "checkmark.seal.fill", .teal)
        case "run_completed":
            return ("治理编排完成", "checkmark.shield.fill", .green)
        default:
            return ("QA 治理事件", "shield.lefthalf.filled", .blue)
        }
    }
}

@MainActor
final class QAFindingCardUIState: ObservableObject {
    @Published var isExpanded: Bool = false
}

struct QAFindingCardView: View {
    let finding: QAFindingModel
    @StateObject private var ui = QAFindingCardUIState()

    private var accentColor: Color {
        finding.isConfirmedDefect ? .red : .orange
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: finding.isConfirmedDefect ? "checkmark.shield.fill" : "exclamationmark.triangle.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(accentColor)
                    .frame(width: 22, height: 22)
                    .background(accentColor.opacity(0.14))
                    .clipShape(RoundedRectangle(cornerRadius: 6))

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(finding.isConfirmedDefect ? "确认缺陷" : "疑似告警")
                            .font(.caption2.bold())
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(accentColor.opacity(0.16))
                            .foregroundStyle(accentColor)
                            .clipShape(Capsule())

                        Text(finding.severity)
                            .font(.caption2.bold())
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(severityColor.opacity(0.16))
                            .foregroundStyle(severityColor)
                            .clipShape(Capsule())

                        if let agentName = finding.agentName, !agentName.isEmpty {
                            Text(agentName)
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                        if let skill = finding.skill, !skill.isEmpty {
                            Text(skill)
                                .font(.system(.caption2, design: .monospaced))
                                .foregroundStyle(.indigo)
                        }
                    }

                    Text(finding.title)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.primary)
                }

                Spacer(minLength: 6)

                Button {
                    withAnimation(.easeInOut(duration: 0.15)) {
                        ui.isExpanded.toggle()
                    }
                } label: {
                    HStack(spacing: 3) {
                        Text("证据 \(finding.evidence.count)")
                            .font(.caption2)
                        Image(systemName: ui.isExpanded ? "chevron.up" : "chevron.down")
                            .font(.caption2)
                    }
                    .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(ui.isExpanded ? "收起证据列表（共 \(finding.evidence.count) 条）" : "展开证据列表（共 \(finding.evidence.count) 条）")
            }

            if !finding.description.isEmpty {
                Text(finding.description)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(ui.isExpanded ? nil : 2)
            }

            if let downgrade = finding.downgradeReason, !downgrade.isEmpty {
                HStack(alignment: .top, spacing: 5) {
                    Image(systemName: "info.circle.fill")
                        .font(.caption2)
                        .foregroundStyle(.orange)
                    Text(downgrade)
                        .font(.caption2)
                        .foregroundStyle(.orange)
                }
                .padding(7)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.1))
                .clipShape(RoundedRectangle(cornerRadius: 6))
            }

            if ui.isExpanded {
                VStack(alignment: .leading, spacing: 6) {
                    if finding.evidence.isEmpty {
                        Text("未附带任何证据项")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    } else {
                        ForEach(Array(finding.evidence.enumerated()), id: \.offset) { _, ev in
                            evidenceItemView(ev)
                        }
                    }

                    if let rec = finding.recommendation, !rec.isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("修复建议")
                                .font(.caption2.bold())
                                .foregroundStyle(.secondary)
                            Text(rec)
                                .font(.caption2)
                                .textSelection(.enabled)
                        }
                    }
                }
            }
        }
        .padding(10)
        .frame(maxWidth: 540, alignment: .leading)
        .background(accentColor.opacity(0.06))
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(accentColor.opacity(0.35), lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private func evidenceItemView(_ ev: EvidenceItemModel) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Image(systemName: ev.verified ? "checkmark.circle.fill" : "xmark.circle.fill")
                    .font(.caption2)
                    .foregroundStyle(ev.verified ? .green : .orange)
                Text(ev.type)
                    .font(.system(.caption2, design: .monospaced).bold())
                if let title = ev.title, !title.isEmpty {
                    Text(title)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Text(ev.verified ? "已核验" : "未通过")
                    .font(.caption2.bold())
                    .foregroundStyle(ev.verified ? .green : .orange)
            }

            if let note = ev.verifyNote, !note.isEmpty {
                Text(note)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }

            if let path = ev.artifactPath, !path.isEmpty {
                Text("Artifact: \(path)")
                    .font(.system(.caption2, design: .monospaced))
                    .textSelection(.enabled)
            }
            if let eid = ev.toolExecutionID, !eid.isEmpty {
                Text("ToolExecutionID: \(eid)")
                    .font(.system(.caption2, design: .monospaced))
                    .textSelection(.enabled)
            }
            if let req = ev.httpRequest, !req.isEmpty {
                Text("REQ: \(req)")
                    .font(.system(.caption2, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(3)
            }
            if let resp = ev.httpResponse, !resp.isEmpty {
                Text("RESP: \(resp)")
                    .font(.system(.caption2, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(3)
            }
            if let script = ev.reproScript, !script.isEmpty {
                Text("REPRO: \(script)")
                    .font(.system(.caption2, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(4)
            }
        }
        .padding(7)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(nsColor: .textBackgroundColor).opacity(0.7))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }

    private var severityColor: Color {
        switch finding.severity.uppercased() {
        case "P0": return .red
        case "P1": return .orange
        case "P2": return .blue
        default: return .secondary
        }
    }
}
